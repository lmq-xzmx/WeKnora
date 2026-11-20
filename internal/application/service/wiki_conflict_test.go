package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/testutil"
	"github.com/Tencent/WeKnora/internal/types"
)

// TestConflictRegisterJoinsLintFindings 断言冲突登记簿把「语义分歧」和
// 「同页未裁决的结构性发现」按 kb_id + page_id 关联起来。
//
// 关联的意义是操作性的：一页可能同时有「两句话对不上」（语义冲突）和
// 「其中一条链接指向不存在的页」（结构损伤）。只看其中一半就裁决，等于
// 把一页标成「已解决」而它其实还坏着。
func TestConflictRegisterJoinsLintFindings(t *testing.T) {
	db := testutil.OpenTestDB(t, &types.WikiPage{}, &types.WikiPageIssue{}, &types.WikiLintFinding{})
	require.NoError(t, db.Exec(`DROP INDEX IF EXISTS idx_wiki_lint_findings_open_fingerprint`).Error)
	require.NoError(t, db.Exec(
		`CREATE UNIQUE INDEX idx_wiki_lint_findings_open_fingerprint
		 ON wiki_lint_findings (knowledge_base_id, fingerprint) WHERE status = 'open'`).Error)

	pageRepo := repository.NewWikiPageRepository(db)
	findingRepo := repository.NewWikiLintFindingRepository(db)
	wikiSvc := NewWikiPageService(pageRepo, nil, nil, nil, nil)
	svc := NewWikiConflictService(wikiSvc, findingRepo)
	ctx := context.Background()

	const kbID = "kb-conflict"
	now := time.Now()

	// 两页：a 有语义冲突 + 结构损伤，b 只有语义冲突。
	require.NoError(t, pageRepo.Create(ctx, &types.WikiPage{
		ID: "page-a", TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/a",
		Title: "A", PageType: types.WikiPageTypeConcept,
		Status: types.WikiPageStatusPublished, Content: "内容", Summary: "内容",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, pageRepo.Create(ctx, &types.WikiPage{
		ID: "page-b", TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/b",
		Title: "B", PageType: types.WikiPageTypeConcept,
		Status: types.WikiPageStatusPublished, Content: "内容", Summary: "内容",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))

	_, err := wikiSvc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/a",
		IssueType: "contradictory_facts", Description: "两处说法冲突",
		AuthorityPriority: 3,
	})
	require.NoError(t, err)
	_, err = wikiSvc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/b",
		IssueType: "out_of_date", Description: "与源文档不符",
	})
	require.NoError(t, err)

	inserted, _, err := findingRepo.UpsertFindings(ctx, []*types.WikiLintFinding{
		{
			KnowledgeBaseID: kbID, PageID: "page-a", Slug: "concept/a",
			TargetSlug: "concept/missing", IssueType: string(LintIssueBrokenLink),
			Severity: string(SeverityError), Description: "断链",
			Fingerprint: types.WikiLintFingerprint(string(LintIssueBrokenLink), "concept/a", "concept/missing"),
		},
		{
			KnowledgeBaseID: kbID, PageID: "page-a", Slug: "concept/a",
			TargetSlug: "concept/gone", IssueType: string(LintIssueBrokenLink),
			Severity: string(SeverityError), Description: "断链",
			Fingerprint: types.WikiLintFingerprint(string(LintIssueBrokenLink), "concept/a", "concept/gone"),
		},
	})
	require.NoError(t, err)
	require.Equal(t, 2, inserted)

	list, err := svc.ListConflicts(ctx, kbID, "pending", 100)
	require.NoError(t, err)
	require.Equal(t, 2, list.Total)

	bySlug := map[string]types.WikiConflictEntry{}
	for _, e := range list.Items {
		bySlug[e.Slug] = e
	}

	a := bySlug["concept/a"]
	require.Equal(t, "page-a", a.PageID)
	require.Equal(t, 2, a.OpenFindings, "同页的两条断链都要算进来")
	require.Equal(t, []string{"broken_link"}, a.FindingTypes, "同一种类型只列一次")
	require.Equal(t, 3, a.AuthorityPriority)

	b := bySlug["concept/b"]
	require.Equal(t, 0, b.OpenFindings, "没有结构损伤的页不该被挂上发现数")
}

// TestConflictRegisterOrdersUnresolvedFirst 断言未裁决的冲突排在前面，
// 同一状态内按权威优先级排 —— 登记簿的第一行就该是下一件该处理的事。
func TestConflictRegisterOrdersUnresolvedFirst(t *testing.T) {
	db := testutil.OpenTestDB(t, &types.WikiPage{}, &types.WikiPageIssue{}, &types.WikiLintFinding{})
	pageRepo := repository.NewWikiPageRepository(db)
	findingRepo := repository.NewWikiLintFindingRepository(db)
	wikiSvc := NewWikiPageService(pageRepo, nil, nil, nil, nil)
	svc := NewWikiConflictService(wikiSvc, findingRepo)
	ctx := context.Background()

	const kbID = "kb-order"
	now := time.Now()
	for _, slug := range []string{"concept/low", "concept/high", "concept/done"} {
		require.NoError(t, pageRepo.Create(ctx, &types.WikiPage{
			ID: "page-" + slug, TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
			Title: slug, PageType: types.WikiPageTypeConcept,
			Status: types.WikiPageStatusPublished, Content: "c", Summary: "c",
			Version: 1, CreatedAt: now, UpdatedAt: now,
		}))
	}
	_, err := wikiSvc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/low",
		IssueType: "other", Description: "低优先级", AuthorityPriority: 1,
	})
	require.NoError(t, err)
	_, err = wikiSvc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/high",
		IssueType: "other", Description: "高优先级", AuthorityPriority: 9,
	})
	require.NoError(t, err)
	done, err := wikiSvc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: kbID, Slug: "concept/done",
		IssueType: "other", Description: "已裁决", AuthorityPriority: 99,
	})
	require.NoError(t, err)
	require.NoError(t, svc.AdjudicateIssue(ctx, kbID, done.ID, strPtr("resolved"), nil, nil))

	list, err := svc.ListConflicts(ctx, kbID, "", 100)
	require.NoError(t, err)
	require.Len(t, list.Items, 3)
	require.Equal(t, "concept/high", list.Items[0].Slug, "未裁决 + 高优先级应排最前")
	require.Equal(t, "concept/low", list.Items[1].Slug)
	require.Equal(t, "concept/done", list.Items[2].Slug, "已裁决的排最后")
}

func strPtr(s string) *string { return &s }
