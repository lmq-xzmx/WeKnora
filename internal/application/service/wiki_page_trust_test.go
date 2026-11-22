package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// These tests cover the trust model added in P2-1 / P2-2 / P2-3:
//
//	P2-1  stale / contested marks are surfaced on the browse surface
//	P2-2  the conflict register keys pages, de-duplicates, and records
//	      the adjudication
//	P2-3  a changed source document marks the pages that cite it

const (
	trustKBID      = "kb-trust"
	trustOtherKBID = "kb-trust-other"
)

// seedTrustPage writes a page that cites the given source documents.
//
// source_refs entries are stored as "<knowledge_id>|<doc_title>" — the
// format every writer in the pipeline uses — so the test data has to use
// it too, otherwise the "which pages cite this document" lookup would
// never match.
func seedTrustPage(
	t *testing.T, repo interfaces.WikiPageRepository, db *gorm.DB,
	kbID, slug, pageID string, sourceRefs []string,
) {
	t.Helper()
	now := time.Now()
	refs := types.StringArray{}
	for _, r := range sourceRefs {
		refs = append(refs, r)
	}
	require.NoError(t, repo.Create(context.Background(), &types.WikiPage{
		ID: pageID, TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: slug, PageType: types.WikiPageTypeConcept,
		Status:  types.WikiPageStatusPublished,
		Content: "原始内容", Summary: "原始内容",
		SourceRefs: refs, Version: 1, CreatedAt: now, UpdatedAt: now,
	}))
}

// TestMarkStaleByKnowledgeIDMarksOnlyCitingPages 断言「源变了 → 依赖它的页
// 标 stale」这条规则（P2-3）。
//
// 只标记**引用了该文档**的页；引用别的文档的页不受影响 —— 否则一次文档
// 改动会把整个库的页面都标成过期，这个标记也就失去了意义。
func TestMarkStaleByKnowledgeIDMarksOnlyCitingPages(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a",
		[]string{"doc-1|甲文档", "doc-2|乙文档"})
	seedTrustPage(t, repo, db, trustKBID, "concept/b", "page-b",
		[]string{"doc-2|乙文档"})
	seedTrustPage(t, repo, db, trustOtherKBID, "concept/c", "page-c",
		[]string{"doc-1|甲文档"})

	marked, err := svc.MarkPagesStaleByKnowledge(ctx, trustKBID, "doc-1", WikiStaleReasonSourceUpdated)
	require.NoError(t, err)
	require.Equal(t, int64(1), marked, "只有引用了 doc-1 的本页被标记")

	pageA, err := svc.GetPageBySlug(ctx, trustKBID, "concept/a")
	require.NoError(t, err)
	require.NotNil(t, pageA.StaleAt, "引用了变更文档的页必须被标记为过期")
	require.Equal(t, WikiStaleReasonSourceUpdated, pageA.StaleReason)

	pageB, err := svc.GetPageBySlug(ctx, trustKBID, "concept/b")
	require.NoError(t, err)
	require.Nil(t, pageB.StaleAt, "没引用变更文档的页不该被标记")

	// 另一个知识库里的同 id 文档不受影响。
	pageC, err := svc.GetPageBySlug(ctx, trustOtherKBID, "concept/c")
	require.NoError(t, err)
	require.Nil(t, pageC.StaleAt, "标记必须限定在知识库内")
}

// TestUpdatePageClearsStaleMark 断言「页被重写 → 过期标记消失」。
//
// 这是 P2-3 的另一半：标记是「源变了但页没跟上」，所以只要页跟上了
// （被重新生成），标记就必须撤销，否则每次入库都会留下一片假警报。
func TestUpdatePageClearsStaleMark(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a", []string{"doc-1|甲文档"})

	_, err := svc.MarkPagesStaleByKnowledge(ctx, trustKBID, "doc-1", WikiStaleReasonSourceUpdated)
	require.NoError(t, err)

	page, err := svc.GetPageBySlug(ctx, trustKBID, "concept/a")
	require.NoError(t, err)
	require.NotNil(t, page.StaleAt)

	page.Content = "重新生成的内容"
	page.Summary = "重新生成的内容"
	updated, err := svc.UpdatePage(ctx, page)
	require.NoError(t, err)
	require.Nil(t, updated.StaleAt, "重写过的页不该还挂着过期标记")
	require.Empty(t, updated.StaleReason)

	// 落库确认：不是只在内存里清了。
	reloaded, err := svc.GetPageBySlug(ctx, trustKBID, "concept/a")
	require.NoError(t, err)
	require.Nil(t, reloaded.StaleAt, "过期标记必须真的从库里清掉")
}

// TestMarkPageStaleManualOverride 断言人工可以手动标记/撤销过期
// —— 有时人比系统更清楚（源文件其实没变）。
func TestMarkPageStaleManualOverride(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a", []string{"doc-1|甲文档"})

	marked, err := svc.MarkPageStale(ctx, trustKBID, "concept/a", true)
	require.NoError(t, err)
	require.EqualValues(t, 1, marked, "标记过期必须真的改到一行")
	page, err := svc.GetPageBySlug(ctx, trustKBID, "concept/a")
	require.NoError(t, err)
	require.NotNil(t, page.StaleAt)
	require.Equal(t, WikiStaleReasonManual, page.StaleReason)

	marked, err = svc.MarkPageStale(ctx, trustKBID, "concept/a", false)
	require.NoError(t, err)
	require.EqualValues(t, 0, marked)
	page, err = svc.GetPageBySlug(ctx, trustKBID, "concept/a")
	require.NoError(t, err)
	require.Nil(t, page.StaleAt, "人工撤销必须真的生效")
}

// TestCreateIssueFillsPageIDAndDeduplicates 断言冲突登记簿的两个关键行为
// （P2-2）：
//
//  1. 只给 slug 也要补上 page_id —— 没有这个关联键，冲突登记簿和 lint
//     台账就只能靠 slug 硬凑，页面一改名就对不上。
//  2. 同一个页、同一种冲突重复登记时**刷新原行**而不是堆新行 ——
//     Agent 会反复扫同一个页，登记簿要能看出「有分歧」，不是「被发现了
//     四十次」。
func TestCreateIssueFillsPageIDAndDeduplicates(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a", []string{"doc-1|甲文档"})

	first, err := svc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: trustKBID, Slug: "concept/a",
		IssueType: "out_of_date", Description: "内容与源文档不符",
	})
	require.NoError(t, err)
	require.Equal(t, "page-a", first.PageID, "登记冲突时必须补上 page_id")
	require.Equal(t, "pending", first.Status)

	second, err := svc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: trustKBID, Slug: "concept/a",
		IssueType: "out_of_date", Description: "内容与源文档仍然不符",
	})
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID, "同一页同一冲突必须复用同一行")

	var count int64
	require.NoError(t, db.Model(&types.WikiPageIssue{}).
		Where("knowledge_base_id = ?", trustKBID).Count(&count).Error)
	require.Equal(t, int64(1), count, "重复登记不得堆行")
	require.Equal(t, "内容与源文档仍然不符", second.Description, "复用时应当刷新描述")
}

// TestAdjudicateIssueRecordsAuthority 断言裁决字段落库（P2-2）。
func TestAdjudicateIssueRecordsAuthority(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a", []string{"doc-1|甲文档"})

	issue, err := svc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: trustKBID, Slug: "concept/a",
		IssueType: "contradictory_facts", Description: "两处说法冲突",
	})
	require.NoError(t, err)

	priority := 7
	note := "以新文档为准，旧文档已被替换"
	status := "resolved"
	require.NoError(t, svc.AdjudicateIssue(ctx, trustKBID, issue.ID, &status, &priority, &note))

	var stored types.WikiPageIssue
	require.NoError(t, db.Where("id = ?", issue.ID).First(&stored).Error)
	require.Equal(t, "resolved", stored.Status)
	require.Equal(t, 7, stored.AuthorityPriority)
	require.Equal(t, note, stored.AuthorityNote)
}

// TestContestedSlugsReflectPendingIssues 断言「有争议」的判定只看未裁决的
// 冲突 —— 裁决过的分歧不该继续把页面标成有争议。
func TestContestedSlugsReflectPendingIssues(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a", []string{"doc-1|甲文档"})
	seedTrustPage(t, repo, db, trustKBID, "concept/b", "page-b", []string{"doc-1|甲文档"})

	issue, err := svc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: trustKBID, Slug: "concept/a",
		IssueType: "mixed_entities", Description: "混了两个实体",
	})
	require.NoError(t, err)

	contested, err := svc.ListContestedSlugs(ctx, trustKBID,
		[]string{"concept/a", "concept/b"})
	require.NoError(t, err)
	require.True(t, contested["concept/a"], "有未裁决冲突的页算有争议")
	require.False(t, contested["concept/b"], "没有冲突的页不算有争议")

	// 裁决之后就不再是有争议。
	status := "resolved"
	require.NoError(t, svc.AdjudicateIssue(ctx, trustKBID, issue.ID, &status, nil, nil))
	contested, err = svc.ListContestedSlugs(ctx, trustKBID,
		[]string{"concept/a", "concept/b"})
	require.NoError(t, err)
	require.False(t, contested["concept/a"], "裁决之后不该再算有争议")
}

// TestIndexViewCarriesTrustFlags 断言浏览面的目录视图带着信任标记 ——
// 「可能过期」「有争议」必须在目录里就看得见，否则读者只有点进页面才知道。
func TestIndexViewCarriesTrustFlags(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a", []string{"doc-1|甲文档"})

	_, err := svc.MarkPagesStaleByKnowledge(ctx, trustKBID, "doc-1", WikiStaleReasonSourceUpdated)
	require.NoError(t, err)

	_, err = svc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: trustKBID, Slug: "concept/a",
		IssueType: "out_of_date", Description: "与源文档冲突",
	})
	require.NoError(t, err)

	// The index view reads the KB index page; seed it so the service does not
	// try to create a default one (which needs the full service graph).
	seedTrustPage(t, repo, db, trustKBID, "index", "page-index", nil)

	view, err := svc.GetIndexView(ctx, trustKBID, []string{types.WikiPageTypeConcept}, 50, "")
	require.NoError(t, err)
	require.Len(t, view.Groups, 1)

	var entry *types.WikiIndexEntry
	for i := range view.Groups[0].Items {
		if view.Groups[0].Items[i].Slug == "concept/a" {
			entry = &view.Groups[0].Items[i]
			break
		}
	}
	require.NotNil(t, entry, "目录里必须能找回这一页")
	require.True(t, entry.Stale, "过期标记要出现在目录里")
	require.True(t, entry.Contested, "争议标记要出现在目录里")
	require.NotNil(t, entry.StaleAt)
}

// TestPageReadCarriesContestedFlag 断言「有争议」的标记会跟着页一起读出来 ——
// 浏览面与 Agent 都靠这个字段判断「这页有未裁决的分歧」。
func TestPageReadCarriesContestedFlag(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	seedTrustPage(t, repo, db, trustKBID, "concept/a", "page-a", []string{"doc-1|甲文档"})
	seedTrustPage(t, repo, db, trustKBID, "concept/b", "page-b", []string{"doc-1|甲文档"})

	_, err := svc.CreateIssue(ctx, &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: trustKBID, Slug: "concept/a",
		IssueType: "mixed_entities", Description: "混了两个实体",
	})
	require.NoError(t, err)

	pageA, err := svc.GetPageBySlug(ctx, trustKBID, "concept/a")
	require.NoError(t, err)
	require.True(t, pageA.Contested, "有未裁决冲突的页，读出来必须带 contested")

	pageB, err := svc.GetPageBySlug(ctx, trustKBID, "concept/b")
	require.NoError(t, err)
	require.False(t, pageB.Contested, "没有冲突的页不该带 contested")
}
