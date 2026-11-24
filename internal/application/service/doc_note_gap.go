package service

import (
	"context"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// 批注的缺口聚合 —— 把「一堆批注」读成「几处系统性的缺陷」。
//
// # 为什么值得单独做
//
// 一条批注是一个人的一次表达：可能是对某段文字的个人偏好，也可能指出了
// 一个真问题。从单条批注里看不出区别。
//
// 但如果三个人在**同一处**各自留下了批注，那是另一回事：那说明语料在
// 那里确实有缺陷，而且缺陷让不止一个人察觉到了。这条信号只有在聚合
// 之后才看得见，单看任何一条都看不到。
//
// # 怎么判断「同一处」
//
// 优先用块 id —— 那是块正文的哈希，天然把同一段文字归到一起。
//
// 块 id 不可用时（批注写在正文之外，或正文被改写导致锚点失效）退到
// 内容快照的前若干字符。快照是纯文本，比较时要归一化，否则同一段话
// 因为空白差异会被算成两处。

// docNoteGapKeyLength 是用内容快照归组时取的前缀长度。
//
// 取前缀而不是全文：正文被改写之后，同一段话的快照会变长或变短，但
// 开头通常还在。取一个足够长、又不至于要求全文相同的窗口。
const docNoteGapKeyLength = 40

// ListGaps returns the places where several people independently pointed at
// the same thing.
//
// threshold is the number of annotations that make a group a gap; a
// non-positive value uses the knowledge base's configured threshold.
func (s *docNoteService) ListGaps(
	ctx context.Context,
	kbID string,
	threshold int,
) ([]*types.DocNoteGap, error) {
	tenantID, err := s.resolveKBTenant(ctx, kbID)
	if err != nil {
		return nil, err
	}

	if threshold <= 0 {
		cfg, cfgErr := s.Config(ctx, kbID)
		if cfgErr == nil && cfg != nil {
			threshold = cfg.GapReportThreshold
		}
	}
	if threshold <= 0 {
		threshold = types.DocNoteDefaultGapReportThreshold
	}

	notes, err := s.repo.ListByKB(ctx, tenantID, kbID, "", 1000)
	if err != nil {
		return nil, err
	}

	// 只把还没处理掉的算进来：一条已经解决的批注不再代表「这里有问题」。
	groups := make(map[string]*types.DocNoteGap)
	for _, note := range notes {
		if note.ParentID != "" {
			continue
		}
		switch note.Status {
		case types.DocNoteStatusOpen, types.DocNoteStatusStale, types.DocNoteStatusPromoted:
		default:
			continue
		}
		key := docNoteGapKey(note)
		gap, ok := groups[key]
		if !ok {
			gap = &types.DocNoteGap{
				TargetType: note.TargetType,
				TargetID:   note.TargetID,
				BlockID:    note.BlockID,
				Quote:      note.Quote,
				Kinds:      map[string]int{},
			}
			groups[key] = gap
		}
		gap.Count++
		gap.Kinds[note.Kind]++
		gap.Notes = append(gap.Notes, note)
		if gap.Quote == "" {
			gap.Quote = note.Quote
		}
	}

	out := make([]*types.DocNoteGap, 0, len(groups))
	for _, gap := range groups {
		if gap.Count < threshold {
			continue
		}
		// 最早的批注在前：它往往最接近问题第一次被看见的时刻。
		sort.Slice(gap.Notes, func(i, j int) bool {
			if gap.Notes[i].CreatedAt.Equal(gap.Notes[j].CreatedAt) {
				return gap.Notes[i].ID < gap.Notes[j].ID
			}
			return gap.Notes[i].CreatedAt.Before(gap.Notes[j].CreatedAt)
		})
		out = append(out, gap)
	}

	// 缺口多的排前面：那是更需要先看的。
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].TargetID < out[j].TargetID
	})

	logger.Infof(ctx, "[doc-note] gap report for kb %s: %d gaps from %d groups",
		kbID, len(out), len(groups))
	return out, nil
}

// docNoteGapKey 返回一条批注的归组键。
//
// 块 id 在手时用它 —— 那是块正文的哈希，同一段文字天然归到一起。
// 没有块 id 时退到归一化后的内容快照前缀。
func docNoteGapKey(note *types.DocNote) string {
	if blockID := strings.TrimSpace(note.BlockID); blockID != "" {
		return note.TargetType + "|" + note.TargetID + "|" + blockID
	}
	snapshot := types.DocNoteNormalizeForMatch(note.AnchorText)
	if snapshot == "" {
		snapshot = types.DocNoteNormalizeForMatch(note.Quote)
	}
	if len([]rune(snapshot)) > docNoteGapKeyLength {
		snapshot = string([]rune(snapshot)[:docNoteGapKeyLength])
	}
	return note.TargetType + "|" + note.TargetID + "|~" + snapshot
}
