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

// 复现用例：归档页占用 slug 唯一约束，导致同 slug 重建失败。
//
// 背景（见 docs/self-governance/自维护改造评估.md §二·补二 V2）：
//
// 生产唯一索引是 partial 的：
//
//	CREATE UNIQUE INDEX idx_wiki_pages_kb_slug
//	    ON wiki_pages (knowledge_base_id, slug)
//	    WHERE deleted_at IS NULL;
//
// 归档（status='archived'）只改 status、不动 deleted_at，所以归档行**仍然
// 占着 (kb_id, slug) 唯一约束**；而所有列表查询都按 status <> 'archived'
// 过滤，唯一不过滤的 GetBySlug 又能查到它。于是形成三重不一致：
//
//	对列表不可见 / 对 GetBySlug 可见 / 仍占 slug
//
// 而 wiki 的 slug 是内容派生的确定性标识（summary/<knowledgeID>、
// entity/<slug>），源文档重新入库必然要重建同 slug 的页 —— 撞唯一约束。
//
// AutoFix 的 empty_content 分支（wiki_lint.go:385）已经在生产路径上做归档，
// 所以这是**现存缺陷**，不是 P1-4 引入的新风险。
//
// 本文件先证明缺陷存在；修复方案与回归测试见 wiki_lint_archive_slug_fix_test.go。

// newArchiveSlugTestRepo 建一个带生产口径 partial 唯一索引的 repo。
//
// repository 包的 setupWikiPagesTestDB 已经做过同样的索引对齐
// （见 internal/application/repository/wiki_page_test.go:44-46），
// 但那是 repository 包的私有 helper，service 包用不了，这里复刻一份。
func newArchiveSlugTestRepo(t *testing.T) (interfaces.WikiPageRepository, *gorm.DB) {
	t.Helper()
	db := testutil.OpenTestDB(t,
		&types.WikiPage{}, &types.WikiFolder{},
		&types.WikiPageIssue{}, &types.WikiPageRevision{})

	// 与生产一致的 schema 口径：JSON 列用 JSONB（仓库查询写死了 jsonb 语义）。
	for _, stmt := range []string{
		`ALTER TABLE wiki_pages ALTER COLUMN category_path TYPE JSONB USING category_path::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN source_refs TYPE JSONB USING source_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN chunk_refs TYPE JSONB USING chunk_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN in_links TYPE JSONB USING in_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN out_links TYPE JSONB USING out_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN page_metadata TYPE JSONB USING page_metadata::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN aliases TYPE JSONB USING aliases::jsonb`,
		// 生产是 UNIQUE(knowledge_base_id, slug) WHERE deleted_at IS NULL，
		// AutoMigrate 按 gorm tag 建出来的是 UNIQUE(slug) —— 口径必须一致。
		`DROP INDEX IF EXISTS idx_kb_slug`,
		`CREATE UNIQUE INDEX idx_wiki_pages_kb_slug ON wiki_pages (knowledge_base_id, slug) WHERE deleted_at IS NULL`,
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	return repository.NewWikiPageRepository(db), db
}

// TestArchivedPageStillOccupiesSlugUniqueIndex 复现缺陷本体。
//
// 断言链（每一条都对应 V2 里的一条事实）：
//  1. 归档后 deleted_at 仍为 NULL —— 所以行还在 partial 索引覆盖范围内；
//  2. 归档后 ListAllSlugs 不含该 slug —— 所以列表查询看不到它；
//  3. 归档后 GetBySlug 仍能查到 —— 所以它「存在但隐形」；
//  4. 用同一个 slug 重建 —— **撞唯一约束失败**。
func TestArchivedPageStillOccupiesSlugUniqueIndex(t *testing.T) {
	repo, _ := newArchiveSlugTestRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-archive-slug"
	const slug = "summary/knowledge-1"

	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-1", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Knowledge 1", PageType: types.WikiPageTypeSummary,
		Status:  types.WikiPageStatusPublished,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))

	// 模拟 AutoFix 的 empty_content 分支：只改 status，不动 deleted_at。
	page, err := repo.GetBySlug(ctx, kbID, slug)
	require.NoError(t, err)
	page.Status = types.WikiPageStatusArchived
	_, err = svc.UpdatePage(ctx, page)
	require.NoError(t, err)

	// (1) 归档不置 deleted_at —— 这是整个缺陷的根因。
	stored, err := repo.GetBySlug(ctx, kbID, slug)
	require.NoError(t, err)
	require.True(t, stored.DeletedAt.Valid == false,
		"归档只应改 status；若这条断言失败说明 deleted_at 被意外置位，V2 的分析需重做")

	// (2) 列表口径看不到它。
	slugs, err := repo.ListAllSlugs(ctx, kbID)
	require.NoError(t, err)
	require.NotContains(t, slugs, slug,
		"ListAllSlugs 应过滤 archived —— 归档页不在 lint 的 live-slug 集合里")

	// (3) 但 GetBySlug 仍能查到 —— 「存在但隐形」的不一致。
	_, err = repo.GetBySlug(ctx, kbID, slug)
	require.NoError(t, err, "GetBySlug 不按 status 过滤，归档页仍可被直接读到")

	// (4) 核心后果：同 slug 重建失败。
	//
	// wiki 的 slug 是内容派生的确定性标识，源文档重新入库必然重建同 slug。
	err = repo.Create(ctx, &types.WikiPage{
		ID: "page-2", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Knowledge 1 (rebuilt)", PageType: types.WikiPageTypeSummary,
		Status:  types.WikiPageStatusPublished,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	})
	require.Error(t, err, "BUG 复现失败：归档页未占用 slug 唯一约束，同 slug 重建应当成功——若如此请更新 docs/self-governance/自维护改造评估.md §二·补二 V2")
	require.Contains(t, err.Error(), "duplicate key",
		"预期是唯一约束冲突，实际错误为: %v", err)
}

// TestSoftDeletedPageFreesSlugForRebuild 是对照组：软删（deleted_at 置位）
// 与归档的差别 —— 软删释放唯一约束，归档不释放。
//
// 这条对照很重要：它证明缺陷来自「归档不置 deleted_at」，而不是
// 「wiki 的 slug 设计本身有冲突」。
func TestSoftDeletedPageFreesSlugForRebuild(t *testing.T) {
	repo, _ := newArchiveSlugTestRepo(t)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-soft-delete"
	const slug = "entity/acme"

	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-1", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Acme", PageType: types.WikiPageTypeEntity,
		Status:  types.WikiPageStatusPublished,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))

	// 软删（repo.Delete → GORM 置 deleted_at）。
	require.NoError(t, repo.Delete(ctx, kbID, slug))

	// 软删后 GetBySlug 不可见（GORM 自动加 deleted_at IS NULL 过滤）。
	_, err := repo.GetBySlug(ctx, kbID, slug)
	require.Error(t, err, "软删后 GetBySlug 应不可见")

	// 同 slug 重建成功 —— 唯一约束已释放。
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-2", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Acme (rebuilt)", PageType: types.WikiPageTypeEntity,
		Status:  types.WikiPageStatusPublished,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}), "软删应释放 slug 唯一约束")
}

// TestArchivedPageInvisibleToGetBySlugWhenDeletedAtSet 是 P1-4 方案 A 的
// 前置假设验证：把归档改成「归档 + 同时置 deleted_at」后，归档页应当
// 对 GetBySlug 也不可见，且释放 slug 唯一约束。
//
// 这是 §7.7 检查点第 1 项（GORM 是否自动加 deleted_at IS NULL 过滤）
// 的实测答案 —— 不靠推断。
func TestArchivedPageInvisibleToGetBySlugWhenDeletedAtSet(t *testing.T) {
	repo, db := newArchiveSlugTestRepo(t)
	ctx := context.Background()
	now := time.Now()

	const kbID = "kb-archive-plus-delete"
	const slug = "entity/globex"

	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-1", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Globex", PageType: types.WikiPageTypeEntity,
		Status:  types.WikiPageStatusPublished,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))

	// 模拟方案 A：status='archived' 且 deleted_at 置位。
	require.NoError(t, db.Exec(
		`UPDATE wiki_pages SET status = ?, deleted_at = NOW() WHERE knowledge_base_id = ? AND slug = ?`,
		types.WikiPageStatusArchived, kbID, slug).Error)

	// GetBySlug 应不可见 —— 证实 GORM 自动追加 deleted_at IS NULL 过滤。
	_, err := repo.GetBySlug(ctx, kbID, slug)
	require.Error(t, err, "GORM 未自动过滤 deleted_at 非空的行 —— §7.7 检查点第 1 项的答案是否定的，P1-4 方案 A 需改设计")

	// 且 slug 已释放，同 slug 可重建。
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: "page-2", TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: "Globex (rebuilt)", PageType: types.WikiPageTypeEntity,
		Status:  types.WikiPageStatusPublished,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}), "归档+软删应同时做到不可见与释放 slug")
}
