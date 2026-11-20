package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDecodeLLMJSONEscapes 断言「模型吐了 JSON 转义文本」时能被还原。
//
// 现象（开发机实测）：某次入库的生成问题在推荐位显示为
// "现代文内容概括题的..." 这种转义形式，而不是可读的中文，
// 根因是模型把问题按 JSON 字符串体（非 ASCII 转义）返回，
// 而逐行解析器不做 JSON 解码，转义原样进了 chunk metadata 与向量索引。
func TestDecodeLLMJSONEscapes(t *testing.T) {
	// 真实样本：开发机 dev 库里那三条被污染的生成问题。
	escaped := "\\u73b0\\u4ee3\\u6587\\u5185\\u5bb9\\u6982\\u62ec\\u9898" +
		"\\u7684\\u201c\\u4e09\\u6bb5\\u5f0f\\u201d\\u7b54\\u9898\\u7ed3\\u6784" +
		"\\u662f\\u4ec0\\u4e48\\uff1f"
	require.Equal(t,
		"现代文内容概括题的“三段式”答题结构是什么？",
		decodeLLMJSONEscapes(escaped),
		"JSON 转义的非 ASCII 必须还原成原文",
	)

	// 普通文本原样返回。
	require.Equal(t, "环境描写有什么作用？", decodeLLMJSONEscapes("环境描写有什么作用？"))

	// 含反斜杠的合法内容不能被改坏（Windows 路径 / 正则）。
	require.Equal(t, `C:\users\test`, decodeLLMJSONEscapes(`C:\users\test`))

	// 非法的转义序列保持原样，不吞字符。
	require.Equal(t, `\uZZZZ`, decodeLLMJSONEscapes(`\uZZZZ`))

	// 混合：正常文字 + 转义片段。
	mixed := "考法35：\\u73b0\\u4ee3\\u6587\\u9605\\u8bfb\\u662f\\u4ec0\\u4e48\\uff1f"
	require.Equal(t, "考法35：现代文阅读是什么？", decodeLLMJSONEscapes(mixed))
}
