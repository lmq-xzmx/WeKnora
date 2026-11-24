package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 完全相同的文字，相似度必须是 1。
func TestDocNoteSimilarityIdenticalText(t *testing.T) {
	require.Equal(t, 1.0, DocNoteSimilarity("费用约 4000 元。", "费用约 4000 元。"))
}

// 只差空白与 markdown 装饰符，应该仍然算同一段。
func TestDocNoteSimilarityIgnoresDecoration(t *testing.T) {
	require.Equal(t, 1.0, DocNoteSimilarity("**费用**约 4000 元", "费用约4000元"))
}

// 毫不相干的两段，相似度必须低到不可能被误判。
func TestDocNoteSimilarityUnrelatedText(t *testing.T) {
	s := DocNoteSimilarity("费用约 4000 元。", "本发明涉及一种碳纤维增强复合材料及其制备方法。")
	require.Less(t, s, 0.2)
}

// 改写后仍应能找回原段落——这是整个重挂载能力的立身之本。
func TestDocNoteSimilaritySurvivesRewording(t *testing.T) {
	s := DocNoteSimilarity(
		"费用约 4000 元，具体视工作量而定。",
		"费用大约 4000 元，具体视工作量而定。",
	)
	require.Greater(t, s, 0.8)
}

// 空文本不能匹配任何东西。
func TestDocNoteSimilarityEmptyIsZero(t *testing.T) {
	require.Equal(t, 0.0, DocNoteSimilarity("", "费用约 4000 元。"))
	require.Equal(t, 0.0, DocNoteSimilarity("费用约 4000 元。", "   "))
}

// 定位器要能在正文里找回被批注的那一段，即使它在中间，且前后有别的段。
func TestDocNoteLocateBlockFindsTargetParagraph(t *testing.T) {
	body := `# 专利申请费用

本节介绍专利申请涉及的费用构成。

费用约 4000 元，具体视工作量而定。

办理周期约 30 个工作日。`

	idx, score, ok := DocNoteLocateBlock(body, "费用约 4000 元，具体视工作量而定。", 0)
	require.True(t, ok, "应当找回目标段落，实际相似度 %.3f", score)
	require.Greater(t, score, 0.9)

	blocks := DocNoteSplitBlocks(body)
	require.Contains(t, blocks[idx].Text, "费用约 4000 元")
	require.NotContains(t, blocks[idx].Text, "办理周期")
}

// 找不到时必须明确说找不到 —— 宁可判成「待复核」，也不能贴错段。
func TestDocNoteLocateBlockReportsMiss(t *testing.T) {
	body := `# 专利申请费用

本节介绍专利申请涉及的费用构成。

办理周期约 30 个工作日。`

	_, score, ok := DocNoteLocateBlock(body, "交期现在是 15 天，30 天是旧政策。", 0)
	require.False(t, ok)
	require.Less(t, score, 0.8)
}

// 列表项各自成块：批注针对某一条，不该命中整个列表。
func TestDocNoteSplitBlocksSeparatesListItems(t *testing.T) {
	body := "第一项说明。\n- 列表项甲\n- 列表项乙\n- 列表项丙\n"
	blocks := DocNoteSplitBlocks(body)
	require.Len(t, blocks, 4)
	// 块保留原始的列表标记：位置信息要能切回原文。
	require.Equal(t, "- 列表项甲", blocks[1].Text)
	require.Equal(t, "- 列表项丙", blocks[3].Text)
}

// 空行分段：两个自然段不该合成一块。
func TestDocNoteSplitBlocksSeparatesParagraphs(t *testing.T) {
	body := "第一段的内容。\n\n第二段的内容。\n"
	blocks := DocNoteSplitBlocks(body)
	require.Len(t, blocks, 2)
}

// 块的位置信息要能切回原文。
func TestDocNoteSplitBlocksKeepsOffsets(t *testing.T) {
	body := "第一段的内容。\n\n第二段的内容。"
	blocks := DocNoteSplitBlocks(body)
	require.Len(t, blocks, 2)
	require.Equal(t, "第一段的内容。", body[blocks[0].Start:blocks[0].End])
	require.Equal(t, "第二段的内容。", body[blocks[1].Start:blocks[1].End])
}
