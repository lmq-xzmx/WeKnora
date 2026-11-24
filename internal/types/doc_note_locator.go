package types

import (
	"strings"
	"unicode"
)

// 批注的段落定位 —— 按内容快照在正文里找回「被批注的那一段」。
//
// # 为什么需要它
//
// 批注的锚点是块正文的哈希。哈希有个尴尬的性质：一旦那段话被改写，
// 哈希就变了，锚点失效。批注不是丢了，而是「失去了落点」——页面上不再
// 显示它的角标，人也看不出它曾经说过什么。
//
// 要救它，就得能按内容找回那段话。这里提供的就是一个「按快照找块」的能力：
//
//   - 判定 stale：正文改写后，这段话还在吗？
//   - 原地修订：把这段话改掉时，先得找到它。
//
// # 为什么不用哈希做这件事
//
// 前端的「块」是 DOM 节点（p / li / td / h2 …），后端的「块」是 Markdown
// 段落。两边的切分标准本来就不一样，硬在后端复刻前端那套哈希，结果只
// 会是「算出一个前端永远匹配不上的 id」。
//
// 所以分工是：后端只回答「这段内容还在不在、变成了什么」，前端负责最终
// 把批注贴到最贴近的那块上。后端不需要和前端在哈希上保持一致。

// DocNoteMatchThreshold 是「算命中」的默认相似度下限。
//
// 0.8 意味着两块文字有八成的字符二元组重合。这个值偏严：宁可判成
// 「待复核」让人看一眼，也不要把批注贴到一段只是碰巧相似的文字上——
// 错贴比不贴更糟，因为人看不出它贴错了。
const DocNoteMatchThreshold = 0.8

// DocNoteNormalizeForMatch 归一化一段文字，供相似度比较使用。
//
// 只折叠空白、去掉 markdown 的强调与引用标记。**不改任何实质内容**：
// 比较的目的是判断「是不是同一段话」，任何"善意"的清洗都可能把两段
// 本该不同的文字算成相同。
func DocNoteNormalizeForMatch(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch r {
		case '*', '_', '`', '#', '>', '~':
			// markdown 装饰符：不参与比较
			continue
		}
		if unicode.IsSpace(r) {
			// 空白直接丢掉，不折叠成单个空格。
			//
			// 「费用约 4000 元」和「费用约4000元」是同一句话，折叠成单空格
			// 仍然不等；全部丢掉则两边归一化后完全一致。比较的目的是判断
			// 「是不是同一段话」，而空格的有无在这件事上不携带信息。
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// DocNoteBigrams 把一段归一化文字切成字符二元组集合。
//
// 用二元组而不是词：中文没有空格分词，而二元组对中文和英文都能给出
// 稳定的相关度，不需要引入分词依赖。
func DocNoteBigrams(text string) map[string]struct{} {
	out := make(map[string]struct{})
	runes := []rune(text)
	if len(runes) == 0 {
		return out
	}
	if len(runes) == 1 {
		out[string(runes)] = struct{}{}
		return out
	}
	for i := 0; i+1 < len(runes); i++ {
		out[string(runes[i:i+2])] = struct{}{}
	}
	return out
}

// DocNoteSimilarity 计算两段文字的相似度，返回 0 到 1 之间的值。
//
// 用 Dice 系数（二元组集合的 2|A∩B| / (|A|+|B|)）：它对长度差异不像
// Jaccard 那么敏感，所以一段原文被扩写了一句之后，相似度不会骤降。
func DocNoteSimilarity(a string, b string) float64 {
	na := DocNoteNormalizeForMatch(a)
	nb := DocNoteNormalizeForMatch(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1
	}
	ga := DocNoteBigrams(na)
	gb := DocNoteBigrams(nb)
	if len(ga) == 0 || len(gb) == 0 {
		return 0
	}
	inter := 0
	for g := range ga {
		if _, ok := gb[g]; ok {
			inter++
		}
	}
	return 2 * float64(inter) / float64(len(ga)+len(gb))
}

// DocNoteBlock 是一段正文块及其在原文中的位置。
type DocNoteBlock struct {
	// Text 是块的纯文本内容。
	Text string
	// Start / End 是这块在原文中的字符区间（半开区间）。
	Start int
	End   int
}

// DocNoteSplitBlocks 把 Markdown 正文切成可比较的块。
//
// 切分规则刻意宽松：空行分段，行内连续的列表项各自成块。目的是得到
// 「语义上的段落」，不是复刻前端的 DOM 切分——那不是后端该做的事。
func DocNoteSplitBlocks(body string) []DocNoteBlock {
	lines := strings.Split(body, "\n")
	blocks := make([]DocNoteBlock, 0, len(lines))

	offset := 0
	curStart := -1
	curEnd := 0
	curText := strings.Builder{}

	flush := func() {
		if curStart < 0 {
			return
		}
		text := strings.TrimSpace(curText.String())
		if text != "" {
			blocks = append(blocks, DocNoteBlock{Text: text, Start: curStart, End: curEnd})
		}
		curStart = -1
		curText.Reset()
	}

	for _, line := range lines {
		lineStart := offset
		lineEnd := offset + len(line)
		offset = lineEnd + 1 // +1 for the newline

		trimmed := strings.TrimSpace(line)
		isListItem := strings.HasPrefix(trimmed, "- ") ||
			strings.HasPrefix(trimmed, "* ") ||
			strings.HasPrefix(trimmed, "+ ")

		switch {
		case trimmed == "":
			flush()
		case isListItem:
			// 列表项各自成块：一条批注通常针对某一条，不是整个列表。
			flush()
			curStart = lineStart
			curEnd = lineEnd
			curText.WriteString(trimmed)
		default:
			if curStart < 0 {
				curStart = lineStart
			}
			curEnd = lineEnd
			if curText.Len() > 0 {
				curText.WriteString("\n")
			}
			curText.WriteString(trimmed)
		}
	}
	flush()

	return blocks
}

// DocNoteLocateBlock 在正文里找出与快照最相似的那一块。
//
// 返回块的索引、相似度和是否命中。threshold 小于等于 0 时用默认阈值。
//
// 找不到就返回 ok=false —— 调用方据此把批注标成「待复核」，而不是把它
// 贴到一段只是碰巧相似的文字上。
func DocNoteLocateBlock(body string, snapshot string, threshold float64) (index int, score float64, ok bool) {
	if threshold <= 0 {
		threshold = DocNoteMatchThreshold
	}
	snapshot = strings.TrimSpace(snapshot)
	if snapshot == "" {
		return -1, 0, false
	}
	blocks := DocNoteSplitBlocks(body)
	if len(blocks) == 0 {
		return -1, 0, false
	}
	bestIdx := -1
	bestScore := 0.0
	for i, b := range blocks {
		s := DocNoteSimilarity(snapshot, b.Text)
		if s > bestScore {
			bestScore = s
			bestIdx = i
		}
	}
	if bestIdx < 0 || bestScore < threshold {
		return -1, bestScore, false
	}
	return bestIdx, bestScore, true
}

// DocNoteLocateBlockText 返回命中块的纯文本。
func DocNoteLocateBlockText(body string, snapshot string, threshold float64) (string, float64, bool) {
	idx, score, ok := DocNoteLocateBlock(body, snapshot, threshold)
	if !ok {
		return "", score, false
	}
	blocks := DocNoteSplitBlocks(body)
	return blocks[idx].Text, score, true
}
