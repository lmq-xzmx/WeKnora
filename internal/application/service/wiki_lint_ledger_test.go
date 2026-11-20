package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/testutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// P1-2b 的回归测试：Lint 的结果必须**落库**。
//
// 背景（见 docs/self-governance/自维护改造评估.md §7.3 N1）：lint 服务
// 检出的五类结构性问题从来没有任何写入点 —— 台账不是「无人读」，是
// **写端也断**。系统自动发现的问题一条都进不了台账，台账里只有 Agent
// 主动上报的语义问题。这些测试锁住「写端接上了」这件事。

func newLintFindingTestRepo(t *testing.T) (interfaces.WikiLintFindingRepository, *gorm.DB) {
	t.Helper()
	db := testutil.OpenTestDB(t, &types.WikiLintFinding{})
	// 与生产一致：部分唯一索引（同一 KB 下同 fingerprint 只允许一条 open）。
	require.NoError(t, db.Exec(`DROP INDEX IF EXISTS idx_wiki_lint_findings_open_fingerprint`).Error)
	require.NoError(t, db.Exec(
		`CREATE UNIQUE INDEX idx_wiki_lint_findings_open_fingerprint
		 ON wiki_lint_findings (knowledge_base_id, fingerprint) WHERE status = 'open'`).Error)
	return repository.NewWikiLintFindingRepository(db), db
}

func finding(issueType, slug, target string) *types.WikiLintFinding {
	return &types.WikiLintFinding{
		KnowledgeBaseID: "kb-1",
		Slug:            slug,
		TargetSlug:      target,
		IssueType:       issueType,
		Severity:        string(SeverityError),
		Description:     "desc",
		Fingerprint:     types.WikiLintFingerprint(issueType, slug, target),
	}
}

// TestLintLedgerUpsertIsIdempotent 断言重复检出同一问题不会堆行。
//
// 幂等是台账能用的前提：lint 会周期性地跑（每周/每天），同一个问题
// 每次都被检出。如果每次都插一行，台账会变成一个只会增长的历史堆积，
// 「当前还剩多少问题」这个问题就没法回答了。
func TestLintLedgerUpsertIsIdempotent(t *testing.T) {
	repo, _ := newLintFindingTestRepo(t)
	ctx := context.Background()

	inserted, refreshed, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{
		finding(string(LintIssueBrokenLink), "entity/a", "entity/missing"),
	})
	require.NoError(t, err)
	require.Equal(t, 1, inserted)
	require.Equal(t, 0, refreshed)

	inserted, refreshed, err = repo.UpsertFindings(ctx, []*types.WikiLintFinding{
		finding(string(LintIssueBrokenLink), "entity/a", "entity/missing"),
	})
	require.NoError(t, err)
	require.Equal(t, 0, inserted, "同 fingerprint 的 open finding 不得重复插入")
	require.Equal(t, 1, refreshed)

	open, err := repo.ListOpen(ctx, "kb-1", 100)
	require.NoError(t, err)
	require.Len(t, open, 1, "台账里只能有一条 open 记录")
}

// TestLintLedgerDistinguishesTargetsOnSamePage 断言同一页面的多个问题
// 是多条独立记录。
//
// fingerprint 里必须带 target：同一个页面可能同时有两个断链，指纹若
// 只用 (type, page)，两条会互相覆盖，台账只能记住一条。
func TestLintLedgerDistinguishesTargetsOnSamePage(t *testing.T) {
	repo, _ := newLintFindingTestRepo(t)
	ctx := context.Background()

	inserted, _, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{
		finding(string(LintIssueBrokenLink), "entity/a", "entity/missing1"),
		finding(string(LintIssueBrokenLink), "entity/a", "entity/missing2"),
	})
	require.NoError(t, err)
	require.Equal(t, 2, inserted)

	open, err := repo.ListOpen(ctx, "kb-1", 100)
	require.NoError(t, err)
	require.Len(t, open, 2)
}

// TestLintLedgerResolvesVanishedFindings 断言不再被检出的问题会被关闭。
func TestLintLedgerResolvesVanishedFindings(t *testing.T) {
	repo, _ := newLintFindingTestRepo(t)
	ctx := context.Background()

	gone := finding(string(LintIssueBrokenLink), "entity/a", "entity/missing")
	stays := finding(string(LintIssueBrokenLink), "entity/b", "entity/missing")
	_, _, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{gone, stays})
	require.NoError(t, err)

	// 第二轮只检出了 stays → gone 应当被关闭。
	closed, err := repo.ResolveMissing(ctx, "kb-1",
		[]string{string(LintIssueBrokenLink)},
		[]string{stays.Fingerprint}, time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, closed)

	open, err := repo.ListOpen(ctx, "kb-1", 100)
	require.NoError(t, err)
	require.Len(t, open, 1)
	require.Equal(t, "entity/b", open[0].Slug)
}

// TestLintLedgerShallowPassDoesNotCloseUncheckedTypes 断言浅扫不得关闭
// 它根本没检查过的那一类问题。
//
// 这是本实现最容易写错的一处：定时扫描为了省成本会跳过 O(N×M) 的
// missing_cross_ref 检查。如果「没检出就关闭」的逻辑不按类型收窄，
// 一次浅扫就会把跨库引用的历史问题全部抹掉 —— 台账会骗人。
func TestLintLedgerShallowPassDoesNotCloseUncheckedTypes(t *testing.T) {
	repo, _ := newLintFindingTestRepo(t)
	ctx := context.Background()

	crossRef := finding(string(LintIssueMissingCrossRef), "entity/a", "entity/b")
	_, _, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{crossRef})
	require.NoError(t, err)

	// 浅扫：只检查了 orphan/broken/stale/empty，没检查 missing_cross_ref。
	closed, err := repo.ResolveMissing(ctx, "kb-1",
		[]string{
			string(LintIssueOrphanPage),
			string(LintIssueBrokenLink),
			string(LintIssueStaleRef),
			string(LintIssueEmptyContent),
		},
		[]string{}, time.Now())
	require.NoError(t, err)
	require.Zero(t, closed, "浅扫不得关闭未检查类型的 finding")

	open, err := repo.ListOpen(ctx, "kb-1", 100)
	require.NoError(t, err)
	require.Len(t, open, 1, "missing_cross_ref 的 finding 必须还在")
}

// TestLintLedgerKeepsIgnoredFindings 断言人工标记为 ignored 的记录
// 不被 lint 关闭。
//
// 人说「这条别动」是一次显式决定；一次 lint 扫描不能把它撤销。
func TestLintLedgerKeepsIgnoredFindings(t *testing.T) {
	repo, db := newLintFindingTestRepo(t)
	ctx := context.Background()

	f := finding(string(LintIssueBrokenLink), "entity/a", "entity/missing")
	_, _, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{f})
	require.NoError(t, err)

	require.NoError(t, db.Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ?", "kb-1").
		Update("status", types.WikiLintFindingIgnored).Error)

	closed, err := repo.ResolveMissing(ctx, "kb-1",
		[]string{string(LintIssueBrokenLink)}, []string{}, time.Now())
	require.NoError(t, err)
	require.Zero(t, closed)

	var row types.WikiLintFinding
	require.NoError(t, db.Where("knowledge_base_id = ?", "kb-1").First(&row).Error)
	require.Equal(t, types.WikiLintFindingIgnored, row.Status)
}

// TestLintLedgerReopensVanishedThenReturningFinding 断言问题消失后又
// 复现时会被重新打开，而不是被唯一索引拒掉。
func TestLintLedgerReopensVanishedThenReturningFinding(t *testing.T) {
	repo, _ := newLintFindingTestRepo(t)
	ctx := context.Background()

	f := finding(string(LintIssueBrokenLink), "entity/a", "entity/missing")
	_, _, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{f})
	require.NoError(t, err)

	_, err = repo.ResolveMissing(ctx, "kb-1",
		[]string{string(LintIssueBrokenLink)}, []string{}, time.Now())
	require.NoError(t, err)

	// 又出现了 —— 必须重新打开（复用原行，而不是插第二条）。
	inserted, refreshed, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{f})
	require.NoError(t, err)
	require.Equal(t, 0, inserted, "复现的问题不得插出第二行")
	require.Equal(t, 1, refreshed, "复现的问题应重新打开原行")

	open, err := repo.ListOpen(ctx, "kb-1", 100)
	require.NoError(t, err)
	require.Len(t, open, 1, "复现的问题必须重新变成 open")
}

// TestLintLedgerSummaryCountsOpenByType 断言汇总数只算 open。
func TestLintLedgerSummaryCountsOpenByType(t *testing.T) {
	repo, _ := newLintFindingTestRepo(t)
	ctx := context.Background()

	_, _, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{
		finding(string(LintIssueBrokenLink), "entity/a", "entity/m1"),
		finding(string(LintIssueBrokenLink), "entity/b", "entity/m2"),
		finding(string(LintIssueEmptyContent), "entity/c", ""),
	})
	require.NoError(t, err)

	summary, err := repo.Summary(ctx, "kb-1")
	require.NoError(t, err)
	require.Equal(t, int64(3), summary.Total)
	require.Equal(t, int64(2), summary.ByType[string(LintIssueBrokenLink)])
	require.Equal(t, int64(1), summary.ByType[string(LintIssueEmptyContent)])
}

// TestLintLedgerSkipsInfoSeverity 断言 info 级问题不进台账。
//
// 实测依据（开发机 E2E，5,371 页的镜像库）：missing_cross_ref 一次深扫
// 产出 49,209 条（平均每页 9 条），而真正要处理的问题只有 712 条。
// 全部入账会把台账淹掉，而且 info 级既不可自动修复、也没人真的会逐条
// 补链接 —— 它只该出现在 lint report 里。
func TestLintLedgerSkipsInfoSeverity(t *testing.T) {
	repo, _ := newLintFindingTestRepo(t)
	ctx := context.Background()

	// 一个 warning（进台账）+ 一个 info（不进台账）。
	warn := finding(string(LintIssueEmptyContent), "entity/a", "")
	warn.Severity = string(SeverityWarning)
	info := finding(string(LintIssueMissingCrossRef), "entity/b", "entity/c")
	info.Severity = string(SeverityInfo)

	inserted, _, err := repo.UpsertFindings(ctx, []*types.WikiLintFinding{warn, info})
	require.NoError(t, err)
	require.Equal(t, 2, inserted, "仓储层本身不做严重度过滤")

	// 过滤发生在服务层 —— 这里直接验证服务的过滤规则。
	ledgered := make([]*types.WikiLintFinding, 0, 2)
	for _, f := range []*types.WikiLintFinding{warn, info} {
		if lintLedgerSeverities[WikiLintIssueSeverity(f.Severity)] {
			ledgered = append(ledgered, f)
		}
	}
	require.Len(t, ledgered, 1)
	require.Equal(t, string(LintIssueEmptyContent), ledgered[0].IssueType)
}

// TestLintLedgerTypesExcludeCrossRef 断言台账的关闭范围不含
// missing_cross_ref。
func TestLintLedgerTypesExcludeCrossRef(t *testing.T) {
	deep := DeepLintOptions()
	require.Contains(t, deep.CheckedTypes(), string(LintIssueMissingCrossRef),
		"深扫要检查 missing_cross_ref")
	require.NotContains(t, deep.LedgerTypes(), string(LintIssueMissingCrossRef),
		"但台账不收 missing_cross_ref")

	shallow := ShallowLintOptions()
	require.NotContains(t, shallow.CheckedTypes(), string(LintIssueMissingCrossRef))
	require.NotContains(t, shallow.LedgerTypes(), string(LintIssueMissingCrossRef))
	require.Contains(t, shallow.LedgerTypes(), string(LintIssueBrokenLink))
}
