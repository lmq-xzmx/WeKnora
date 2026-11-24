package service

import (
	"context"
	"testing"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// ── 替身 ─────────────────────────────────────────────────

// reanchorRepo 记录重挂载过程中的写入。
type reanchorRepo struct {
	interfaces.DocNoteRepository
	notes        []*types.DocNote
	anchorTexts  map[string]string
	statuses     map[string]string
	appliedNotes map[string]string
}

func newReanchorRepo(notes ...*types.DocNote) *reanchorRepo {
	return &reanchorRepo{
		notes:        notes,
		anchorTexts:  map[string]string{},
		statuses:     map[string]string{},
		appliedNotes: map[string]string{},
	}
}

func (r *reanchorRepo) ListOpenByTargetForReanchor(
	_ context.Context,
	_ uint64,
	_ string,
	_ string,
	_ string,
	_ int,
) ([]*types.DocNote, error) {
	out := make([]*types.DocNote, 0, len(r.notes))
	for _, n := range r.notes {
		out = append(out, n)
	}
	return out, nil
}

func (r *reanchorRepo) SetAnchorText(_ context.Context, _ uint64, id string, anchorText string) error {
	r.anchorTexts[id] = anchorText
	return nil
}

func (r *reanchorRepo) SetStatus(_ context.Context, _ uint64, id string, status string, _ string) error {
	r.statuses[id] = status
	return nil
}

func (r *reanchorRepo) SetApplied(
	_ context.Context,
	_ uint64,
	id string,
	_ time.Time,
	_ string,
) error {
	r.appliedNotes[id] = id
	return nil
}

// reanchorKnowledgeService 是一份可读可写的源文档。
type reanchorKnowledgeService struct {
	interfaces.KnowledgeService
	docs    map[string]*types.Knowledge
	updated map[string]string
	created []*types.ManualKnowledgePayload
}

func (s *reanchorKnowledgeService) GetKnowledgeByID(_ context.Context, id string) (*types.Knowledge, error) {
	if d := s.docs[id]; d != nil {
		return d, nil
	}
	return nil, apperrors.NewNotFoundError("文档不存在")
}

func (s *reanchorKnowledgeService) UpdateManualKnowledge(
	_ context.Context,
	id string,
	payload *types.ManualKnowledgePayload,
) (*types.Knowledge, error) {
	if s.updated == nil {
		s.updated = map[string]string{}
	}
	s.updated[id] = payload.Content
	return s.docs[id], nil
}

func (s *reanchorKnowledgeService) CreateKnowledgeFromManual(
	_ context.Context,
	_ string,
	payload *types.ManualKnowledgePayload,
	_ string,
) (*types.Knowledge, error) {
	s.created = append(s.created, payload)
	return &types.Knowledge{ID: "new-doc"}, nil
}

// manualDoc 造一篇手工文档。
func manualDoc(id string, title string, content string) *types.Knowledge {
	k := &types.Knowledge{ID: id, Title: title, Type: types.KnowledgeTypeManual}
	_ = k.SetManualMetadata(types.NewManualKnowledgeMetadata(content, types.ManualKnowledgeStatusPublish, 1))
	return k
}

// ── 重挂载 ───────────────────────────────────────────────

// 正文改写后，批注要跟着新落点走 —— 落点还在，只是措辞变了。
func TestReanchorMovesNoteToRewrittenParagraph(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetWikiPage, TargetID: "page-1",
		BlockID: "h:old", AnchorText: "费用约 4000 元，具体视工作量而定。",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	repo := newReanchorRepo(note)

	newBody := "# 费用\n\n本节介绍费用构成。\n\n费用大约 4000 元，具体视工作量而定。\n\n办理周期约 30 个工作日。"

	res, err := reanchorNotesForTarget(
		context.Background(), repo, 7, "kb-1",
		types.DocNoteTargetWikiPage, "page-1", newBody, 0,
	)
	require.NoError(t, err)
	require.Equal(t, 1, res.Reanchored)
	require.Equal(t, 0, res.Staled)
	require.Contains(t, repo.anchorTexts["note-1"], "费用大约 4000 元")
	require.Empty(t, repo.statuses["note-1"], "找到了落点就不该标待复核")
}

// 段落被整段删掉时，批注必须被标成「待复核」，而不是悄悄消失。
func TestReanchorMarksNoteStaleWhenParagraphGone(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetWikiPage, TargetID: "page-1",
		BlockID: "h:old", AnchorText: "交期现在是 15 天，30 天是旧政策。",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	repo := newReanchorRepo(note)

	newBody := "# 费用\n\n本节介绍费用构成。\n\n办理周期约 30 个工作日。"

	res, err := reanchorNotesForTarget(
		context.Background(), repo, 7, "kb-1",
		types.DocNoteTargetWikiPage, "page-1", newBody, 0,
	)
	require.NoError(t, err)
	require.Equal(t, 0, res.Reanchored)
	require.Equal(t, 1, res.Staled)
	require.Equal(t, types.DocNoteStatusStale, repo.statuses["note-1"])
}

// 落点没变时不要动它 —— 免得每次重编译都写一遍库。
func TestReanchorLeavesUnchangedNoteAlone(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetWikiPage, TargetID: "page-1",
		BlockID: "h:old", AnchorText: "办理周期约 30 个工作日。",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	repo := newReanchorRepo(note)

	newBody := "# 费用\n\n本节介绍费用构成。\n\n办理周期约 30 个工作日。"

	res, err := reanchorNotesForTarget(
		context.Background(), repo, 7, "kb-1",
		types.DocNoteTargetWikiPage, "page-1", newBody, 0,
	)
	require.NoError(t, err)
	require.Equal(t, 0, res.Reanchored)
	require.Equal(t, 0, res.Staled)
	require.Empty(t, repo.anchorTexts["note-1"])
}

// 没有快照的旧批注不动它 —— 它没有找回的依据。
func TestReanchorSkipsNoteWithoutSnapshot(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetWikiPage, TargetID: "page-1",
		BlockID: "h:old", AnchorText: "",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	repo := newReanchorRepo(note)

	res, err := reanchorNotesForTarget(
		context.Background(), repo, 7, "kb-1",
		types.DocNoteTargetWikiPage, "page-1", "随便一段正文。", 0,
	)
	require.NoError(t, err)
	require.Equal(t, 0, res.Reanchored)
	require.Equal(t, 0, res.Staled)
	require.Empty(t, repo.statuses["note-1"])
}

// ── 原地修订原文 ─────────────────────────────────────────

// 核心用例：转正一条纠错型批注，原文保留，下面挂一条带日期和署名的修订。
func TestApplyRevisionWritesSignedLineBelowOriginal(t *testing.T) {
	body := "# 专利申请费用\n\n本节介绍费用构成。\n\n费用约 4000 元，具体视工作量而定。\n\n办理周期约 30 个工作日。"
	doc := manualDoc("doc-1", "专利申请费用", body)

	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		BlockID: "h:old", AnchorText: "费用约 4000 元，具体视工作量而定。",
		Quote:   "费用约 4000 元，具体视工作量而定。",
		Content: "费用区间应为 4500 到 8000",
		Kind:    types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
		UserName: "alice",
	}

	knowledgeSvc := &reanchorKnowledgeService{docs: map[string]*types.Knowledge{"doc-1": doc}}
	repo := newReanchorRepo(note)

	svc := &docNoteService{
		repo:             repo,
		knowledgeService: knowledgeSvc,
		kbService: &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 7},
		}},
	}
	// 阈值走默认。
	require.NoError(t, svc.applyRevisionToSource(context.Background(), "kb-1", note, "alice"))

	updated, ok := knowledgeSvc.updated["doc-1"]
	require.True(t, ok, "源文档应当被改写")

	// 原文必须原样保留。
	require.Contains(t, updated, "费用约 4000 元，具体视工作量而定。")

	// 修订行必须存在，且带日期与署名。
	lines := types.DocNoteSplitBlocks(updated)
	var revision string
	for _, b := range lines {
		if types.IsDocRevisionLine(b.Text) {
			revision = b.Text
		}
	}
	require.NotEmpty(t, revision, "应当写入一行修订")
	date, author, text, ok := types.ParseDocRevisionLine(revision)
	require.True(t, ok)
	require.Equal(t, "alice", author)
	require.Contains(t, text, "4500 到 8000")
	require.NotEmpty(t, date)

	// 修订必须紧跟在被修订的那一段下面。
	idxOriginal := indexOfBlock(lines, "费用约 4000 元，具体视工作量而定。")
	idxRevision := indexOfBlock(lines, revision)
	require.Equal(t, idxOriginal+1, idxRevision, "修订行应紧跟在原文下面")
}

// 修订意见里重复了引文时要去掉，否则文档读起来像两段各说各话的话。
func TestApplyRevisionStripsEchoedQuote(t *testing.T) {
	body := "费用约 4000 元。"
	doc := manualDoc("doc-1", "费用", body)
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		AnchorText: "费用约 4000 元。",
		Quote:      "费用约 4000 元。",
		Content:    "费用约 4000 元。应该改成 4500 到 8000",
		Kind:       types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	knowledgeSvc := &reanchorKnowledgeService{docs: map[string]*types.Knowledge{"doc-1": doc}}
	svc := &docNoteService{
		repo:             newReanchorRepo(note),
		knowledgeService: knowledgeSvc,
		kbService: &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 7},
		}},
	}
	require.NoError(t, svc.applyRevisionToSource(context.Background(), "kb-1", note, "alice"))

	updated := knowledgeSvc.updated["doc-1"]
	for _, b := range types.DocNoteSplitBlocks(updated) {
		if types.IsDocRevisionLine(b.Text) {
			_, _, text, _ := types.ParseDocRevisionLine(b.Text)
			require.NotContains(t, text, "费用约 4000 元。")
			require.Contains(t, text, "4500 到 8000")
		}
	}
}

// 找不到原文段落时必须明确报错，不能瞎改一段。
func TestApplyRevisionRefusesWhenParagraphNotFound(t *testing.T) {
	doc := manualDoc("doc-1", "费用", "本节介绍费用构成。\n\n办理周期约 30 个工作日。")
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		AnchorText: "交期现在是 15 天，30 天是旧政策。",
		Content:    "改成 15 天",
		Kind:       types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	knowledgeSvc := &reanchorKnowledgeService{docs: map[string]*types.Knowledge{"doc-1": doc}}
	svc := &docNoteService{
		repo:             newReanchorRepo(note),
		knowledgeService: knowledgeSvc,
		kbService: &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 7},
		}},
	}
	err := svc.applyRevisionToSource(context.Background(), "kb-1", note, "alice")
	require.Error(t, err)
	require.Empty(t, knowledgeSvc.updated, "找不到就不该动原文")
}

// 上传的文件型文档不支持在线修订：正文在对象存储里，改它意味着
// 重新生成、重新解析、重新向量化。
func TestApplyRevisionRefusesNonManualDocument(t *testing.T) {
	// 上传的文件型文档：type 不是 manual。
	doc := &types.Knowledge{ID: "doc-1", Title: "上传的PDF", Type: "file"}
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		AnchorText: "费用约 4000 元。",
		Content:    "改成 4500",
		Kind:       types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	knowledgeSvc := &reanchorKnowledgeService{docs: map[string]*types.Knowledge{"doc-1": doc}}
	svc := &docNoteService{
		repo:             newReanchorRepo(note),
		knowledgeService: knowledgeSvc,
		kbService: &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 7},
		}},
	}
	err := svc.applyRevisionToSource(context.Background(), "kb-1", note, "alice")
	require.Error(t, err)
	require.Contains(t, err.Error(), "不支持在线修订")
}

// indexOfBlock 找出某段文字在块列表里的位置。
func indexOfBlock(blocks []types.DocNoteBlock, text string) int {
	for i, b := range blocks {
		if b.Text == text {
			return i
		}
	}
	return -1
}
