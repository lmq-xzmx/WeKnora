package service

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// P1-3 的回归测试：台账里的问题必须能变成提示词指令。
//
// 这是「越用越自整理」闭环的最后一环 —— 没有它，P1-2 存下来的问题只是
// 一堆没人看的行。

func bfFinding(issueType, slug, target string) *types.WikiLintFinding {
	return &types.WikiLintFinding{
		KnowledgeBaseID: "kb-1",
		Slug:            slug,
		TargetSlug:      target,
		IssueType:       issueType,
		Status:          types.WikiLintFindingOpen,
		Fingerprint:     types.WikiLintFingerprint(issueType, slug, target),
	}
}

// TestBackfillTurnsBrokenLinksIntoExtractionHints 断言「被引用但缺失」
// 的 slug 会变成抽取侧的指令。
//
// 这是回灌最有价值的一类：别的修复都是「别再犯」，这一类是「顺手把
// 缺的那页补上」—— 断链的来源页面已经在引用它了。
func TestBackfillTurnsBrokenLinksIntoExtractionHints(t *testing.T) {
	backfill := buildWikiLintBackfill([]*types.WikiLintFinding{
		bfFinding(string(LintIssueBrokenLink), "entity/a", "entity/missing"),
	})
	require.False(t, backfill.Empty())
	require.Contains(t, backfill.ExtractionInstructions, "entity/missing")
	require.Contains(t, backfill.ExtractionInstructions, "引用")
	require.Equal(t, 1, backfill.Used)
	require.Equal(t, 1, backfill.Total)
}

// TestBackfillTurnsOrphansIntoLinkHints 断言孤儿页会变成补入链的指令。
func TestBackfillTurnsOrphansIntoLinkHints(t *testing.T) {
	backfill := buildWikiLintBackfill([]*types.WikiLintFinding{
		bfFinding(string(LintIssueOrphanPage), "entity/lonely", ""),
	})
	require.Contains(t, backfill.ContentInstructions, "entity/lonely")
	require.Contains(t, backfill.ContentInstructions, "入链")
}

// TestBackfillTurnsEmptyPagesIntoContentHints 断言空壳页会变成「写出
// 实质内容」的指令。
func TestBackfillTurnsEmptyPagesIntoContentHints(t *testing.T) {
	backfill := buildWikiLintBackfill([]*types.WikiLintFinding{
		bfFinding(string(LintIssueEmptyContent), "entity/hollow", ""),
	})
	require.Contains(t, backfill.ContentInstructions, "entity/hollow")
	require.Contains(t, backfill.ContentInstructions, "空壳")
}

// TestBackfillTurnsStaleRefsIntoLiveSourceHints 断言来源失效的页面会
// 得到「只引用活着的来源」的指令。
func TestBackfillTurnsStaleRefsIntoLiveSourceHints(t *testing.T) {
	backfill := buildWikiLintBackfill([]*types.WikiLintFinding{
		bfFinding(string(LintIssueStaleRef), "entity/a", "knowledge-1"),
	})
	require.Contains(t, backfill.ContentInstructions, "entity/a")
	require.Contains(t, backfill.ContentInstructions, "仍然存在")
}

// TestBackfillIgnoresResolvedFindings 断言已关闭的 finding 不参与回灌。
func TestBackfillIgnoresResolvedFindings(t *testing.T) {
	f := bfFinding(string(LintIssueBrokenLink), "entity/a", "entity/missing")
	f.Status = types.WikiLintFindingResolved
	backfill := buildWikiLintBackfill([]*types.WikiLintFinding{f})
	require.True(t, backfill.Empty())
	require.Equal(t, 0, backfill.Used)
}

// TestBackfillIsBounded 断言回灌指令有上限。
//
// 台账里可能有几千条断链 —— 全塞进提示词既烧钱又稀释注意力。超出
// 上限的部分不进提示词（台账里仍然是全量，AutoFix 负责结构性修复）。
func TestBackfillIsBounded(t *testing.T) {
	var findings []*types.WikiLintFinding
	for i := 0; i < 200; i++ {
		findings = append(findings, bfFinding(
			string(LintIssueBrokenLink),
			"entity/a"+strings.Repeat("x", i%5),
			"entity/missing"+strings.Repeat("y", i)))
	}
	backfill := buildWikiLintBackfill(findings)
	require.LessOrEqual(t, backfill.Used, lintBackfillTotalLimit)
	require.Equal(t, 200, backfill.Total, "台账里的问题总数不受注入上限影响")
}

// TestBackfillIsDeterministic 断言同样的台账永远产出同样的指令。
func TestBackfillIsDeterministic(t *testing.T) {
	findings := []*types.WikiLintFinding{
		bfFinding(string(LintIssueBrokenLink), "entity/b", "entity/m2"),
		bfFinding(string(LintIssueBrokenLink), "entity/a", "entity/m1"),
		bfFinding(string(LintIssueOrphanPage), "entity/c", ""),
	}
	first := buildWikiLintBackfill(findings)
	second := buildWikiLintBackfill(findings)
	require.Equal(t, first.ExtractionInstructions, second.ExtractionInstructions)
	require.Equal(t, first.ContentInstructions, second.ContentInstructions)
}

// TestMergeBackfillInstructions 断言 KB 自定义指令与回灌指令共存。
func TestMergeBackfillInstructions(t *testing.T) {
	require.Equal(t, "kb", mergeBackfillInstructions("kb", ""))
	require.Equal(t, "bf", mergeBackfillInstructions("", "bf"))
	require.Equal(t, "kb\n\nbf", mergeBackfillInstructions("kb", "bf"))
	require.Equal(t, "", mergeBackfillInstructions("", ""))
}
