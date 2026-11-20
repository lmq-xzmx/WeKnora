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
)

// dryRunKBService 是嵌入式 stub：只实现 lint 用到的那一个方法，
// 其余方法从嵌入的 nil 接口继承（调用会 panic，但 lint 不会调到）。
type dryRunKBService struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s *dryRunKBService) GetKnowledgeBaseByIDOnly(_ context.Context, _ string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

// dryRunKnowledgeService 是 lint 的 stale_ref 检查用到的 knowledge 查找。
type dryRunKnowledgeService struct {
	interfaces.KnowledgeService
	live map[string]bool
}

func (s *dryRunKnowledgeService) GetKnowledgeByIDOnly(_ context.Context, id string) (*types.Knowledge, error) {
	if s.live[id] {
		return &types.Knowledge{ID: id}, nil
	}
	return nil, repository.ErrWikiPageNotFound
}

// TestAutoFixDryRunDoesNotWrite 断言 dry-run 模式下 AutoFix 报告将要做的动作，
// 但**不产生任何写操作**。
//
// 这条护栏的存在理由：AutoFix 的 stale_ref 分支会删页，而删页在 P1-4a 之前
// 会物理销毁该页的全部 revisions（不可逆）。操作者在执行前必须能先看到
// 「将会做什么」。
func TestAutoFixDryRunDoesNotWrite(t *testing.T) {
	db := testutil.OpenTestDB(t, &types.WikiFolder{}, &types.WikiPage{}, &types.WikiPageRevision{})
	for _, stmt := range []string{
		`ALTER TABLE wiki_pages ALTER COLUMN source_refs TYPE JSONB USING source_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN chunk_refs TYPE JSONB USING chunk_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN in_links TYPE JSONB USING in_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN out_links TYPE JSONB USING out_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN aliases TYPE JSONB USING aliases::jsonb`,
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	repo := repository.NewWikiPageRepository(db)
	pageSvc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-dry-run"

	// 一页：内容够长（避开 empty_content 检查）、引用一个已死的 knowledge。
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-1", TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/orphan",
		Title: "Orphan", PageType: types.WikiPageTypeConcept,
		Status: types.WikiPageStatusPublished,
		Content: "这段正文刻意写得很长，超过 empty_content 检查的五十字符阈值，" +
			"这样它就不会被 empty_content 分支捕获，只剩 stale_ref 一个动作。",
		Summary:    "s",
		SourceRefs: types.StringArray{"knowledge-dead"},
		Version:    1, CreatedAt: now, UpdatedAt: now,
	}))

	kbSvc := &dryRunKBService{kb: &types.KnowledgeBase{
		ID: kbID, TenantID: 1, Type: "document",
		IndexingStrategy: types.IndexingStrategy{
			VectorEnabled: true, KeywordEnabled: true, WikiEnabled: true,
		},
	}}
	knowledgeSvc := &dryRunKnowledgeService{live: map[string]bool{}}
	lint := NewWikiLintService(pageSvc, kbSvc, knowledgeSvc, nil)

	// dry-run。
	result, err := lint.AutoFix(ctx, kbID, &AutoFixOptions{DryRun: true})
	require.NoError(t, err)
	require.True(t, result.DryRun)
	require.Equal(t, 0, result.Fixed, "dry-run 不得执行任何修复")
	require.Greater(t, result.Planned, 0, "dry-run 应当报告将要执行的动作")
	require.NotEmpty(t, result.Actions, "dry-run 应当给出可读的动作清单")

	// 关键断言：页还在、状态没变。
	page, err := repo.GetBySlug(ctx, kbID, "concept/orphan")
	require.NoError(t, err, "dry-run 不得删页")
	require.Equal(t, types.WikiPageStatusPublished, page.Status,
		"dry-run 不得改页面状态")
	require.Len(t, page.SourceRefs, 1, "dry-run 不得改 source_refs")
}

// TestAutoFixDryRunAndRealRunProduceSamePlan 断言 dry-run 报告的动作条数
// 与真实执行时修复的条数一致 —— 否则 dry-run 就失去意义（操作者看到的
// 计划与实际发生的事对不上）。
func TestAutoFixDryRunAndRealRunProduceSamePlan(t *testing.T) {
	db := testutil.OpenTestDB(t, &types.WikiFolder{}, &types.WikiPage{}, &types.WikiPageRevision{})
	for _, stmt := range []string{
		`ALTER TABLE wiki_pages ALTER COLUMN source_refs TYPE JSONB USING source_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN chunk_refs TYPE JSONB USING chunk_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN in_links TYPE JSONB USING in_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN out_links TYPE JSONB USING out_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN aliases TYPE JSONB USING aliases::jsonb`,
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	repo := repository.NewWikiPageRepository(db)
	pageSvc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-dry-run-parity"
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-1", TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/orphan",
		Title: "Orphan", PageType: types.WikiPageTypeConcept,
		Status: types.WikiPageStatusPublished,
		Content: "这段正文刻意写得很长，超过 empty_content 检查的五十字符阈值，" +
			"这样它就不会被 empty_content 分支捕获，只剩 stale_ref 一个动作。",
		Summary:    "s",
		SourceRefs: types.StringArray{"knowledge-dead"},
		Version:    1, CreatedAt: now, UpdatedAt: now,
	}))

	kbSvc := &dryRunKBService{kb: &types.KnowledgeBase{
		ID: kbID, TenantID: 1, Type: "document",
		IndexingStrategy: types.IndexingStrategy{
			VectorEnabled: true, KeywordEnabled: true, WikiEnabled: true,
		},
	}}
	knowledgeSvc := &dryRunKnowledgeService{live: map[string]bool{}}

	// 先 dry-run（同一状态）。
	lintDry := NewWikiLintService(pageSvc, kbSvc, knowledgeSvc, nil)
	dry, err := lintDry.AutoFix(ctx, kbID, &AutoFixOptions{DryRun: true})
	require.NoError(t, err)

	// 再真跑（状态未被 dry-run 改动）。
	lintReal := NewWikiLintService(pageSvc, kbSvc, knowledgeSvc, nil)
	real, err := lintReal.AutoFix(ctx, kbID, &AutoFixOptions{})
	require.NoError(t, err)

	require.Equal(t, dry.Planned, real.Fixed,
		"dry-run 报告的计划条数必须等于真实执行的修复条数")
	require.Positive(t, real.Fixed)
}
