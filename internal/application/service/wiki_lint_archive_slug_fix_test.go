package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// P1-4b 的回归测试：AutoFix 的 empty_content 分支必须**释放 slug**。
//
// 背景（见 docs/self-governance/自维护改造评估.md §二·补二 V2 与 §二·补四）：
//
// 生产唯一索引是 partial 的：
//
//	CREATE UNIQUE INDEX idx_wiki_pages_kb_slug
//	    ON wiki_pages (knowledge_base_id, slug)
//	    WHERE deleted_at IS NULL;
//
// 原来的归档只改 status='archived'、不动 deleted_at，于是归档行**仍然占着
// (kb_id, slug) 唯一约束**。而 wiki 的 slug 是内容派生的确定性标识
// （summary/<knowledgeID>），源文档重新入库必然要重建同 slug 的页 ——
// 撞 `duplicate key`。
//
// 修法：归档 = 软删（置 deleted_at，释放 slug 并让 GORM 把它从所有读路径
// 里过滤掉）+ 在 status 列上留一个人类可读的标记。
//
// **触发条件已在生产实测到**：43410253 的「语文大师（精品资料）」KB 有 5 个
// 空内容页（content 长度 0~49 < 50），下一次 AutoFix 就会走这条分支。

// TestArchivePageReleasesSlug 断言归档页释放 slug，且同 slug 可重建。
func TestArchivePageReleasesSlug(t *testing.T) {
	repo, db := newArchiveSlugTestRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-archive-fix"
	const slug = "summary/knowledge-1"

	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-1", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Knowledge 1", PageType: types.WikiPageTypeSummary,
		Status:  types.WikiPageStatusPublished,
		Content: "x", Summary: "s",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))

	require.NoError(t, svc.ArchivePage(ctx, kbID, slug))

	// (1) 默认读路径看不到它了（GORM 自动加 deleted_at IS NULL）。
	_, err := repo.GetBySlug(ctx, kbID, slug)
	require.Error(t, err, "归档后 GetBySlug 应不可见")

	// (2) 但行还在，且 status 记着归档原因（人类可读标记）。
	var row types.WikiPage
	require.NoError(t, db.Unscoped().
		Where("knowledge_base_id = ? AND slug = ?", kbID, slug).First(&row).Error)
	require.Equal(t, types.WikiPageStatusArchived, row.Status,
		"归档应在 status 列留下可读标记")
	require.True(t, row.DeletedAt.Valid,
		"归档必须置 deleted_at —— 否则仍占 slug 唯一约束")

	// (3) 列表口径也不含它（重建之前查 —— 重建后同 slug 又会有活页）。
	slugs, err := repo.ListAllSlugs(ctx, kbID)
	require.NoError(t, err)
	require.NotContains(t, slugs, slug)

	// (4) 核心后果：同 slug 重建成功（原来会撞 duplicate key）。
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-2", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Knowledge 1 (rebuilt)", PageType: types.WikiPageTypeSummary,
		Status:  types.WikiPageStatusPublished,
		Content: "y", Summary: "s2",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}), "归档应释放 slug 唯一约束，同 slug 重建必须成功")
}

// TestArchivePageKeepsHistory 断言归档不销毁内容历史。
//
// 归档是自动化判断，可能误判 —— 所以它必须可恢复。
func TestArchivePageKeepsHistory(t *testing.T) {
	repo, db := newArchiveSlugTestRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-archive-history"
	const slug = "entity/acme"

	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-1", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Acme", PageType: types.WikiPageTypeEntity,
		Status:  types.WikiPageStatusPublished,
		Content: "v1", Summary: "s",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, db.Create(&types.WikiPageRevision{
		ID: "page-1-rev1", TenantID: 1, KnowledgeBaseID: kbID, PageID: "page-1",
		Slug: slug, Version: 1, Title: "Acme", PageType: types.WikiPageTypeEntity,
		Status: types.WikiPageStatusPublished, Content: "v1", Summary: "s",
		EditSource: "pipeline", EditedAt: now, CreatedAt: now,
	}).Error)

	require.NoError(t, svc.ArchivePage(ctx, kbID, slug))

	var visible int64
	require.NoError(t, db.Model(&types.WikiPageRevision{}).
		Where("page_id = ?", "page-1").Count(&visible).Error)
	require.Zero(t, visible, "归档页的快照不应出现在默认查询里")

	var archived int64
	require.NoError(t, db.Unscoped().Model(&types.WikiPageRevision{}).
		Where("page_id = ?", "page-1").Count(&archived).Error)
	require.Equal(t, int64(1), archived,
		"归档不得销毁内容历史 —— 自动化归档可能误判，必须可恢复")
}

// TestAutoFixEmptyContentArchivesAndReleasesSlug 端到端断言 AutoFix 的
// empty_content 分支走的是「归档 + 释放 slug」，而不是只改 status。
//
// 这条测试对应生产上真实存在的触发条件：43410253 有 5 个空内容页
// （content 长度 < 50），下次 AutoFix 就会处理它们。
func TestAutoFixEmptyContentArchivesAndReleasesSlug(t *testing.T) {
	repo, db := newArchiveSlugTestRepo(t)
	pageSvc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-autofix-empty"

	// 一页内容极短（< 50 字符）→ 触发 empty_content。
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-empty", TenantID: 1, KnowledgeBaseID: kbID, Slug: "entity/empty",
		Title: "Empty", PageType: types.WikiPageTypeEntity,
		Status:  types.WikiPageStatusPublished,
		Content: "太短了", Summary: "s",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))

	lint := NewWikiLintService(
		pageSvc,
		&dryRunKBService{kb: &types.KnowledgeBase{
			ID: kbID, TenantID: 1, Type: "document",
			IndexingStrategy: types.IndexingStrategy{
				VectorEnabled: true, KeywordEnabled: true, WikiEnabled: true,
			},
		}},
		&dryRunKnowledgeService{live: map[string]bool{}},
		nil, // no findings repository — this test exercises the fix path
	)

	result, err := lint.AutoFix(ctx, kbID, nil)
	require.NoError(t, err)
	require.Equal(t, 1, result.Fixed)

	// 归档生效：status 标记 + deleted_at 置位（两者都要）。
	var row types.WikiPage
	require.NoError(t, db.Unscoped().
		Where("knowledge_base_id = ? AND slug = ?", kbID, "entity/empty").First(&row).Error)
	require.Equal(t, types.WikiPageStatusArchived, row.Status)
	require.True(t, row.DeletedAt.Valid,
		"AutoFix 归档必须释放 slug；只改 status 会让源文档重新入库时撞 duplicate key")

	// 同 slug 重建成功。
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-empty-2", TenantID: 1, KnowledgeBaseID: kbID, Slug: "entity/empty",
		Title: "Empty (rebuilt)", PageType: types.WikiPageTypeEntity,
		Status:  types.WikiPageStatusPublished,
		Content: "重建后的内容", Summary: "s",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}), "AutoFix 归档后同 slug 必须能重建")
}
