package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// gapRepo 是一份可按知识库列出批注的仓储替身。
type gapRepo struct {
	interfaces.DocNoteRepository
	notes []*types.DocNote
}

func (r *gapRepo) ListByKB(
	_ context.Context,
	_ uint64,
	_ string,
	_ string,
	_ int,
) ([]*types.DocNote, error) {
	return r.notes, nil
}

// gapNote 造一条批注。
func gapNote(id string, blockID string, quote string, status string, kind string, at time.Time) *types.DocNote {
	return &types.DocNote{
		ID: id, TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetWikiPage, TargetID: "page-1",
		BlockID: blockID, Quote: quote, AnchorText: quote,
		Kind: kind, Status: status,
		Content: "第 " + id + " 条意见",
		UserID:  "user-" + id, UserName: "用户" + id,
		CreatedAt: at,
	}
}

// 三个不同的人指出同一处 → 一个缺口。
func TestListGapsGroupsAnnotationsAtSamePlace(t *testing.T) {
	base := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	repo := &gapRepo{notes: []*types.DocNote{
		gapNote("n1", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
		gapNote("n2", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base.Add(time.Minute)),
		gapNote("n3", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindFact, base.Add(2*time.Minute)),
	}}

	svc := &docNoteService{
		repo:           repo,
		kbService:      &docNoteKBService{kbs: map[string]*types.KnowledgeBase{"kb-1": {ID: "kb-1", TenantID: 7}}},
		kbShareService: &docNoteShareService{},
	}

	gaps, err := svc.ListGaps(docNoteCtx(), "kb-1", 3)
	require.NoError(t, err)
	require.Len(t, gaps, 1)
	require.Equal(t, 3, gaps[0].Count)
	require.Equal(t, "h:abc", gaps[0].BlockID)
	require.Equal(t, 2, gaps[0].Kinds[types.DocNoteKindCorrection])
	require.Equal(t, 1, gaps[0].Kinds[types.DocNoteKindFact])
	require.Len(t, gaps[0].Notes, 3)
	// 最早的在前：它最接近问题第一次被看见的时刻。
	require.Equal(t, "n1", gaps[0].Notes[0].ID)
}

// 各自指认不同的地方 → 达不到阈值，不是缺口。
func TestListGapsIgnoresScatteredAnnotations(t *testing.T) {
	base := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	repo := &gapRepo{notes: []*types.DocNote{
		gapNote("n1", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
		gapNote("n2", "h:def", "办理周期约 30 天。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
		gapNote("n3", "h:ghi", "交期以合同为准。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
	}}

	svc := &docNoteService{
		repo:           repo,
		kbService:      &docNoteKBService{kbs: map[string]*types.KnowledgeBase{"kb-1": {ID: "kb-1", TenantID: 7}}},
		kbShareService: &docNoteShareService{},
	}

	gaps, err := svc.ListGaps(docNoteCtx(), "kb-1", 3)
	require.NoError(t, err)
	require.Empty(t, gaps)
}

// 已经处理掉的批注不再代表「这里有问题」。
func TestListGapsSkipsResolvedAnnotations(t *testing.T) {
	base := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	repo := &gapRepo{notes: []*types.DocNote{
		gapNote("n1", "h:abc", "费用约 4000 元。", types.DocNoteStatusResolved, types.DocNoteKindCorrection, base),
		gapNote("n2", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
		gapNote("n3", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
	}}

	svc := &docNoteService{
		repo:           repo,
		kbService:      &docNoteKBService{kbs: map[string]*types.KnowledgeBase{"kb-1": {ID: "kb-1", TenantID: 7}}},
		kbShareService: &docNoteShareService{},
	}

	gaps, err := svc.ListGaps(docNoteCtx(), "kb-1", 3)
	require.NoError(t, err)
	require.Empty(t, gaps, "两条未处理的批注达不到三条的阈值")
}

// 阈值从知识库配置里取，默认 3。
func TestListGapsUsesConfiguredThreshold(t *testing.T) {
	base := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	repo := &gapRepo{notes: []*types.DocNote{
		gapNote("n1", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
		gapNote("n2", "h:abc", "费用约 4000 元。", types.DocNoteStatusOpen, types.DocNoteKindCorrection, base),
	}}

	svc := &docNoteService{
		repo: repo,
		kbService: &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 7, WikiConfig: &types.WikiConfig{
				DocNoteConfig: &types.DocNoteConfig{GapReportThreshold: 2},
			}},
		}},
		kbShareService: &docNoteShareService{},
	}

	gaps, err := svc.ListGaps(docNoteCtx(), "kb-1", 0)
	require.NoError(t, err)
	require.Len(t, gaps, 1)
	require.Equal(t, 2, gaps[0].Count)
}
