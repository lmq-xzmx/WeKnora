package types

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// 人工修订在原文里的标记格式。
//
// # 为什么是「保留原文 + 下面加一行修订」而不是「直接替换」
//
// 直接替换能彻底消除矛盾，但代价是：改了就看不出原来是什么，也说不出
// 为什么改。一旦有人质疑这条数据，就没有任何东西可以回溯——
// 批注是唯一的说理，而批注是可以被删的。
//
// 保留原文、下面挂一条带日期和署名的修订，把两件事同时做到了：
//   - 模型在同一段里读到「原文 + 一条明确标注了谁在何时改的修订」，
//     不会把两个说法当成两个独立来源来摇摆；
//   - 人能一眼看出这一段被谁改过、依据是什么，改错了也能手工去掉那一行。
//
// # 格式
//
//	> **[修订 2026-11-24 · 张工]** 费用区间应为 4500–8000（依据：合同模板 v3）
//
// 这个前缀被问答侧与 wiki 编译侧的提示词共同引用，所以它是一个协议，
// 不是随手写的样式：改了这里，两处提示词要一起改。

const (
	// DocRevisionMarkerPrefix 是修订行的起始标记。
	DocRevisionMarkerPrefix = "[修订 "
	// DocRevisionMarkerSuffix 是修订行中标记的结束部分。
	DocRevisionMarkerSuffix = "]**"
	// DocRevisionLinePrefix 是修订行在 Markdown 里的一级前缀。
	// 保持为引用块，是为了让渲染器把它明显地区分于正文。
	DocRevisionLinePrefix = "> **"
)

// docRevisionLinePattern 匹配一行修订标记。
//
// 允许作者名里含有分隔符之外的任何字符；日期固定为 YYYY-MM-DD。
// The author part is optional: a revision without a signature is still a
// valid revision, it just does not say who made it.
var docRevisionLinePattern = regexp.MustCompile(
	`^\s*>\s*\*\*\[修订\s+(\d{4}-\d{2}-\d{2})(?:\s*·\s*([^\]]*))?\]\*\*\s*(.*)$`,
)

// DocRevisionFormatDate 是修订标记里的日期格式。
const DocRevisionFormatDate = "2006-01-02"

// FormatDocRevisionLine 生成一行修订标记。
//
// author 为空时只写日期，不写分隔符 —— 一个没有署名的修订没有意义，
// 但空着也比留个「·」好看。
func FormatDocRevisionLine(date time.Time, author string, text string) string {
	author = strings.TrimSpace(author)
	text = strings.TrimSpace(text)
	head := date.Format(DocRevisionFormatDate)
	if author != "" {
		head += " · " + author
	}
	return DocRevisionLinePrefix + DocRevisionMarkerPrefix + head + DocRevisionMarkerSuffix + " " + text
}

// ParseDocRevisionLine 解析一行修订标记。
//
// ok 为 false 表示这不是一行修订标记。
func ParseDocRevisionLine(line string) (date string, author string, text string, ok bool) {
	m := docRevisionLinePattern.FindStringSubmatch(line)
	if m == nil {
		return "", "", "", false
	}
	return m[1], strings.TrimSpace(m[2]), strings.TrimSpace(m[3]), true
}

// IsDocRevisionLine 判断一行是否是修订标记。
func IsDocRevisionLine(line string) bool {
	_, _, _, ok := ParseDocRevisionLine(line)
	return ok
}

// DocNoteRevisionPromptRule 是提示词里关于修订标记的规则。
//
// 它被两处引用：问答与 Agent 侧的共享来源边界提示，以及 wiki 编译侧的
// 系统提示词。少一处，模型就可能照抄原文里的旧数字——
// 那正是这套修订要解决的问题。
const DocNoteRevisionPromptRule = `Revision annotations:
- Source text may carry human revision markers of the form "> **[修订 YYYY-MM-DD · 作者]** 修订内容".
- A revision marker supersedes the text directly above it. When they disagree, the revision wins.
- A revision marker is a human assertion about the text, not independent evidence. Cross-check it
  against the rest of the source before treating it as established fact, and never invent revisions
  that are not present in the source.`

// DocRevisionInsert builds the text that gets inserted after the revised block.
//
// The original line stays exactly where it was; the revision is appended below it,
// separated by a blank line so it becomes its own Markdown block.
func DocRevisionInsert(originalLine string, date time.Time, author string, revisionText string) string {
	return originalLine + "\n\n" + FormatDocRevisionLine(date, author, revisionText)
}

// DocRevisionSummary renders a one-line description of a revision, used
// in audit output and in the annotation's own record.
func DocRevisionSummary(date time.Time, author string, text string) string {
	author = strings.TrimSpace(author)
	if author == "" {
		author = "未署名"
	}
	return fmt.Sprintf("%s · %s：%s", date.Format(DocRevisionFormatDate), author, strings.TrimSpace(text))
}
