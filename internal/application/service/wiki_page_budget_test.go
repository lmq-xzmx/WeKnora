package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// P1-6 的回归测试：`max_pages_per_ingest` 此前是**空旋钮**（配置存在、
// 后端零消费者，见 docs/self-governance/自维护改造评估.md §二·补四 N4）。
// 这些测试锁住补上消费者之后的语义。

func items(slugs ...string) []extractedItem {
	out := make([]extractedItem, 0, len(slugs))
	for _, s := range slugs {
		out = append(out, extractedItem{Slug: s, Name: s})
	}
	return out
}

// TestCapExtractedPagesNoLimit 断言 0（默认）= 不限，历史行为不变。
func TestCapExtractedPagesNoLimit(t *testing.T) {
	e := items("entity/a", "entity/b")
	c := items("concept/x")
	ke, kc, dropped := capExtractedPages(e, c, 0)
	require.Len(t, ke, 2)
	require.Len(t, kc, 1)
	require.Zero(t, dropped)
}

// TestCapExtractedPagesNegativeIsUnlimited 负数同样视为不限（防御性）。
func TestCapExtractedPagesNegativeIsUnlimited(t *testing.T) {
	ke, kc, dropped := capExtractedPages(items("entity/a"), items("concept/x"), -5)
	require.Len(t, ke, 1)
	require.Len(t, kc, 1)
	require.Zero(t, dropped)
}

// TestCapExtractedPagesReservesSummarySlot 断言 summary 页占 1 个名额。
//
// 上限 = 1 时只剩 summary 页 —— 文档进了库必须有 summary 页，否则
// entity/concept 挂在一个不存在的根节点下（半摄入）。
func TestCapExtractedPagesReservesSummarySlot(t *testing.T) {
	ke, kc, dropped := capExtractedPages(
		items("entity/a", "entity/b"), items("concept/x"), 1)
	require.Empty(t, ke)
	require.Empty(t, kc)
	require.Equal(t, 3, dropped)
}

// TestCapExtractedPagesAlternatesEntityAndConcept 断言保留策略是交替取用。
//
// Pass 0 分两个列表返回候选，彼此没有全局优先级；若先把一个列表取满，
// 长文档会退化成「只有实体、没有概念」。
func TestCapExtractedPagesAlternatesEntityAndConcept(t *testing.T) {
	ke, kc, dropped := capExtractedPages(
		items("entity/a", "entity/b", "entity/c"),
		items("concept/x", "concept/y", "concept/z"),
		4, // 1 个名额给 summary → 候选预算 3
	)
	require.Len(t, ke, 2, "entity 应保留 2 个")
	require.Len(t, kc, 1, "concept 应保留 1 个")
	require.Equal(t, 3, dropped)

	// 顺序确定：entity, concept, entity —— 不是「先取满 entity」。
	require.Equal(t, "entity/a", ke[0].Slug)
	require.Equal(t, "concept/x", kc[0].Slug)
	require.Equal(t, "entity/b", ke[1].Slug)
}

// TestCapExtractedPagesUnderBudgetKeepsAll 上限够大时不砍任何东西。
func TestCapExtractedPagesUnderBudgetKeepsAll(t *testing.T) {
	ke, kc, dropped := capExtractedPages(
		items("entity/a", "entity/b"), items("concept/x"), 10)
	require.Len(t, ke, 2)
	require.Len(t, kc, 1)
	require.Zero(t, dropped)
}

// TestCapExtractedPagesIsDeterministic 同输入必得同输出（可复现的截断）。
func TestCapExtractedPagesIsDeterministic(t *testing.T) {
	e := items("entity/a", "entity/b", "entity/c", "entity/d")
	c := items("concept/x", "concept/y")
	ke1, kc1, d1 := capExtractedPages(e, c, 4)
	ke2, kc2, d2 := capExtractedPages(e, c, 4)
	require.Equal(t, ke1, ke2)
	require.Equal(t, kc1, kc2)
	require.Equal(t, d1, d2)
}

// TestPruneSlugItemsRemovesDroppedSlugs 断言被砍掉的候选不会留在
// summary 的链接清单里 —— 否则每次 ingest 都留下一批死链
// （正是 Lint 要查的 broken_link）。
func TestPruneSlugItemsRemovesDroppedSlugs(t *testing.T) {
	all := map[string]extractedItem{
		"entity/a":  {Slug: "entity/a", Name: "a"},
		"entity/b":  {Slug: "entity/b", Name: "b"},
		"concept/x": {Slug: "concept/x", Name: "x"},
	}
	pruned := pruneSlugItems(all, items("entity/a"), items("concept/x"))
	require.Len(t, pruned, 2)
	require.Contains(t, pruned, "entity/a")
	require.Contains(t, pruned, "concept/x")
	require.NotContains(t, pruned, "entity/b")
}
