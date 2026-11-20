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

// P1-4a 的回归测试：AutoFix 的护栏。
//
// 背景（见 docs/self-governance/自维护改造评估.md §二·补二 V2 与 §7.6）：
//
//  1. AutoFix 的 stale_ref 分支会走到 DeletePage，而 DeletePage 曾经物理删除
//     该页的全部 revisions —— 一次误判就造成不可逆的内容丢失。生产 43410253
//     有 450 个这样被软删的页，说明这条路径确实在跑。
//  2. AutoFix 之前没有 dry-run：调用方无法在写入前看到「将会做什么」。
//
// 两条护栏：
//   - dry_run=true → 只报告，不产生任何写操作；
//   - revisions 改为软删 → 误删后可恢复。

// newAutoFixGuardRepo 建一个带生产口径索引的 repo。
func newAutoFixGuardRepo(t *testing.T) (interfaces.WikiPageRepository, *gorm.DB) {
	t.Helper()
	db := testutil.OpenTestDB(t,
		&types.WikiPage{}, &types.WikiFolder{},
		&types.WikiPageIssue{}, &types.WikiPageRevision{})

	for _, stmt := range []string{
		`ALTER TABLE wiki_pages ALTER COLUMN source_refs TYPE JSONB USING source_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN chunk_refs TYPE JSONB USING chunk_refs::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN in_links TYPE JSONB USING in_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN out_links TYPE JSONB USING out_links::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN aliases TYPE JSONB USING aliases::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN category_path TYPE JSONB USING category_path::jsonb`,
		`ALTER TABLE wiki_pages ALTER COLUMN page_metadata TYPE JSONB USING page_metadata::jsonb`,
		`DROP INDEX IF EXISTS idx_kb_slug`,
		`CREATE UNIQUE INDEX idx_wiki_pages_kb_slug ON wiki_pages (knowledge_base_id, slug) WHERE deleted_at IS NULL`,
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	return repository.NewWikiPageRepository(db), db
}

// seedPageWithRevision 建一页并给它写一条 revision 快照。
func seedPageWithRevision(t *testing.T, repo interfaces.WikiPageRepository, db *gorm.DB,
	kbID, slug, pageID, content string,
) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	require.NoError(t, repo.Create(ctx, &types.WikiPage{
		ID: pageID, TenantID: 1, KnowledgeBaseID: kbID, Slug: slug,
		Title: slug, PageType: types.WikiPageTypeConcept,
		Status:  types.WikiPageStatusPublished,
		Content: content, Summary: content,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, db.Create(&types.WikiPageRevision{
		ID: pageID + "-rev1", TenantID: 1, KnowledgeBaseID: kbID, PageID: pageID,
		Slug: slug, Version: 1, Title: slug, PageType: types.WikiPageTypeConcept,
		Status: types.WikiPageStatusPublished, Content: content, Summary: content,
		EditSource: "pipeline", EditedAt: now, CreatedAt: now,
	}).Error)
}

// TestDeletePageArchivesRevisionsInsteadOfDestroyingThem 是本次改造的核心断言：
// 删页后 revision 必须仍然存在于库里（软删），而不是被物理删除。
//
// 改造前这条断言会失败 —— DeleteRevisionsByPage 是硬删。
func TestDeletePageArchivesRevisionsInsteadOfDestroyingThem(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	const kbID = "kb-rev-soft-delete"
	const slug = "concept/acme"
	const pageID = "page-1"

	seedPageWithRevision(t, repo, db, kbID, slug, pageID, "原始内容")

	// 删页。
	require.NoError(t, svc.DeletePage(ctx, kbID, slug))

	// 页面不可见了。
	_, err := repo.GetBySlug(ctx, kbID, slug)
	require.Error(t, err, "软删后 GetBySlug 应不可见")

	// 关键断言：revision 仍在（软删），内容可取回。
	var total int64
	require.NoError(t, db.Model(&types.WikiPageRevision{}).
		Unscoped().Where("page_id = ?", pageID).Count(&total).Error)
	require.Equal(t, int64(1), total,
		"删页后 revision 必须保留（软删），不能被物理删除 —— 这是 P1-4a 的核心护栏")

	// 内容确实还在。
	var rev types.WikiPageRevision
	require.NoError(t, db.Unscoped().Where("page_id = ?", pageID).First(&rev).Error)
	require.Equal(t, "原始内容", rev.Content)

	// 但正常读取路径看不到它（软删语义生效）。
	var visible int64
	require.NoError(t, db.Model(&types.WikiPageRevision{}).
		Where("page_id = ?", pageID).Count(&visible).Error)
	require.Equal(t, int64(0), visible, "软删的 revision 不应出现在默认查询里")
}

// TestDeletePageRevisionSoftDeleteKeepsStorageBounded 确认两层保留策略：
// 硬上限把快照**软删**（离开可见历史），物理回收只能走**手动**路径。
//
// 2026-11-20 的产品决定：「先软删，等一切安全再物理删」—— 于是硬上限
// （原 200 版/页）也改成了软删，wiki 里唯一保留的物理删除路径是
// PurgeSoftDeletedRevisions（手动触发、不挂定时任务）。
func TestDeletePageRevisionSoftDeleteKeepsStorageBounded(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	const kbID = "kb-rev-hard-cap"
	const slug = "concept/beta"
	const pageID = "page-h"

	seedPageWithRevision(t, repo, db, kbID, slug, pageID, "内容")
	require.NoError(t, svc.DeletePage(ctx, kbID, slug))

	// 硬上限 prune：软删（不再物理删）。
	require.NoError(t, repo.PruneRevisions(ctx, types.WikiRevisionPruneRequest{
		PageID:              pageID,
		HardKeepFromVersion: 1, // version < 1 → 没有行被删
	}))
	var after int64
	require.NoError(t, db.Unscoped().Model(&types.WikiPageRevision{}).
		Where("page_id = ?", pageID).Count(&after).Error)
	require.Equal(t, int64(1), after, "硬上限未触发时行仍在")

	// 硬上限设成 version < 2 → 这一行被**软删**：行还在磁盘上，
	// 但已离开可见历史（deleted_at 置位）。
	require.NoError(t, repo.PruneRevisions(ctx, types.WikiRevisionPruneRequest{
		PageID:              pageID,
		HardKeepFromVersion: 2,
	}))
	require.NoError(t, db.Unscoped().Model(&types.WikiPageRevision{}).
		Where("page_id = ?", pageID).Count(&after).Error)
	require.Equal(t, int64(1), after, "硬上限不得物理删除快照（先软删）")

	var softDeleted int64
	require.NoError(t, db.Unscoped().Model(&types.WikiPageRevision{}).
		Where("page_id = ? AND deleted_at IS NOT NULL", pageID).Count(&softDeleted).Error)
	require.Equal(t, int64(1), softDeleted, "硬上限之后这一行应当是软删状态")

	// 物理回收只能走手动路径，且必须给出明确的 cutoff。
	// 先用「昨天的 cutoff」试一次：刚刚软删的行还在保留期内，不该被回收。
	purged, err := repo.PurgeSoftDeletedRevisions(ctx, kbID, time.Now().AddDate(0, 0, -1))
	require.NoError(t, err)
	require.Equal(t, int64(0), purged, "保留期内的软删行不得被回收")

	// cutoff 放到现在 → 这一行才回收。
	purged, err = repo.PurgeSoftDeletedRevisions(ctx, kbID, time.Now())
	require.NoError(t, err)
	require.Equal(t, int64(1), purged, "保留期外的软删行由手动路径回收")

	require.NoError(t, db.Unscoped().Model(&types.WikiPageRevision{}).
		Where("page_id = ?", pageID).Count(&after).Error)
	require.Equal(t, int64(0), after, "手动清理之后行才真正消失")
}

// TestDeleteKnowledgeBaseRevisionsIsHardDelete 确认「删整个知识库」仍然真的
// 物理删除 revisions —— 软删语义是给单页归档用的，不该把删 KB 变成「藏起来」。
//
// 删 KB 是用户显式的「全部丢弃」动作，预期要回收存储（revisions 是 wiki 里
// 最占空间的行）。
func TestDeleteKnowledgeBaseRevisionsIsHardDelete(t *testing.T) {
	repo, db := newAutoFixGuardRepo(t)
	svc := NewWikiPageService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	const kbID = "kb-rev-hard-kb"
	const slug = "concept/gamma"
	const pageID = "page-k"

	seedPageWithRevision(t, repo, db, kbID, slug, pageID, "内容")
	require.NoError(t, svc.DeletePage(ctx, kbID, slug))

	// 删 KB。
	require.NoError(t, repo.DeleteRevisionsByKnowledgeBaseID(ctx, 1, kbID))

	var left int64
	require.NoError(t, db.Unscoped().Model(&types.WikiPageRevision{}).
		Where("knowledge_base_id = ?", kbID).Count(&left).Error)
	require.Equal(t, int64(0), left,
		"删知识库必须物理删除 revisions —— 否则存储不回收")
}
