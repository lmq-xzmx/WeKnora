package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// TestMarkStaleByKnowledgeIDSurvivesJSONNullSourceRefs 断言「有一行
// source_refs 是 JSON null」不会让整条依赖对账失效。
//
// 这不是假想：开发机上有 3 行 wiki_pages 的 source_refs 是 JSON null。
// json_array_elements_text 对 JSON null 直接报 "cannot call
// json_array_elements_text on a scalar"，而这条 SQL 扫全表 —— 于是一行坏数据
// 就让**所有**文档的过期打标全部失败。失败是 best-effort 的，只在日志里留
// 一条 warning，于是「源文档变了 → 页被标 stale」这条链路静默失效。
func TestMarkStaleByKnowledgeIDSurvivesJSONNullSourceRefs(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	repo := &wikiPageRepository{db: db}
	ctx := context.Background()

	const kbID = "kb-stale-null"
	const knowledgeID = "doc-1"

	// 一行正常引用（"<id>|<title>" 形态），一行 JSON null。
	good := makeWikiPage(kbID, "concept/good", "concept", types.WikiPageStatusPublished)
	good.SourceRefs = types.StringArray{knowledgeID + "|标题"}
	require.NoError(t, db.Create(good).Error)

	require.NoError(t, db.Exec(
		`INSERT INTO wiki_pages (id, knowledge_base_id, slug, title, page_type, status, source_refs, created_at, updated_at)
		 VALUES (?, ?, 'concept/broken', 'broken', 'concept', ?, 'null'::jsonb, now(), now())`,
		"11111111-1111-1111-1111-111111111111", kbID, types.WikiPageStatusPublished,
	).Error)

	marked, err := repo.MarkStaleByKnowledgeID(ctx, kbID, knowledgeID, "source_updated")
	require.NoError(t, err, "一行 JSON null 的 source_refs 不该让整条依赖对账报错")
	require.EqualValues(t, 1, marked)

	var staleSlug string
	require.NoError(t, db.Raw(
		`SELECT slug FROM wiki_pages WHERE knowledge_base_id = ? AND stale_at IS NOT NULL`, kbID,
	).Scan(&staleSlug).Error)
	require.Equal(t, "concept/good", staleSlug)
}
