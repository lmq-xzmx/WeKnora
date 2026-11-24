package types

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 修订行要能被自己解析回来——否则「读原文判断哪段被改了过」无从谈起。
func TestDocRevisionLineRoundTrip(t *testing.T) {
	date := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	line := FormatDocRevisionLine(date, "张工", "费用区间应为 4500–8000")

	require.True(t, IsDocRevisionLine(line))
	gotDate, gotAuthor, gotText, ok := ParseDocRevisionLine(line)
	require.True(t, ok)
	require.Equal(t, "2026-11-24", gotDate)
	require.Equal(t, "张工", gotAuthor)
	require.Equal(t, "费用区间应为 4500–8000", gotText)
}

// 没有署名时也要能解析，只是作者为空。
func TestDocRevisionLineWithoutAuthor(t *testing.T) {
	date := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	line := FormatDocRevisionLine(date, "", "补一句说明")

	_, author, text, ok := ParseDocRevisionLine(line)
	require.True(t, ok)
	require.Equal(t, "", author)
	require.Equal(t, "补一句说明", text)
}

// 普通正文不能被误判成修订行。
func TestDocRevisionLineRejectsPlainText(t *testing.T) {
	require.False(t, IsDocRevisionLine("这是一段普通正文。"))
	require.False(t, IsDocRevisionLine("> 普通引用块"))
	require.False(t, IsDocRevisionLine("**[修订 2026-11-24]** 缺分隔符"))
}

// 修订行必须是一整块，不能和原文黏在一起。
func TestDocRevisionInsertKeepsBlockSeparated(t *testing.T) {
	date := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	out := DocRevisionInsert("费用约 4000 元。", date, "张工", "应为 4500–8000")

	require.Contains(t, out, "费用约 4000 元。")
	require.Contains(t, out, "\n\n> **[修订 2026-11-24 · 张工]** 应为 4500–8000")

	// 原文必须原样保留在第一行。
	require.True(t, strings.HasPrefix(out, "费用约 4000 元。\n\n"))
}

// 修订标记的规则必须在共享的来源边界提示里——问答侧与 Agent 侧共用它，
// 少一处模型就会照抄原文里的旧数字。
func TestRevisionRuleIsInSharedSourceBoundary(t *testing.T) {
	require.Contains(t, SourceDataBoundaryPrompt, "Revision annotations:")
	require.Contains(t, SourceDataBoundaryPrompt, "supersedes the text directly above it")
}

// 修订行在正文中要被当成独立的块，不能和上一段黏在一起。
func TestRevisionLineIsItsOwnBlock(t *testing.T) {
	date := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	body := "费用约 4000 元。\n\n" + FormatDocRevisionLine(date, "张工", "应为 4500–8000") + "\n\n下一段。"

	blocks := DocNoteSplitBlocks(body)
	require.Len(t, blocks, 3)
	require.Equal(t, "费用约 4000 元。", blocks[0].Text)
	require.True(t, IsDocRevisionLine(blocks[1].Text))
	require.Equal(t, "下一段。", blocks[2].Text)
}

// 修订之后，原文段落仍然能被定位到——这关系到「这条批注说的是哪一段」。
func TestDocNoteLocateBlockStillFindsRevisedParagraph(t *testing.T) {
	date := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	body := "费用约 4000 元。\n\n" + FormatDocRevisionLine(date, "张工", "应为 4500–8000")

	text, score, ok := DocNoteLocateBlockText(body, "费用约 4000 元。", 0)
	require.True(t, ok)
	require.Equal(t, "费用约 4000 元。", text)
	require.Greater(t, score, 0.9)
}
