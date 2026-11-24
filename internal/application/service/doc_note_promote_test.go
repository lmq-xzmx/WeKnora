package service

import (
	"context"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// ── 转正相关测试替身 ────────────────────────────────────

// docNotePromoteRepo 记录转正过程中发生的写入。
type docNotePromoteRepo struct {
	interfaces.DocNoteRepository
	notes      []*types.DocNote
	promoted   map[string]string // note id -> knowledge id
	statuses   map[string]string // note id -> status
	promoteCnt int64
}

func (r *docNotePromoteRepo) GetByID(_ context.Context, _ uint64, id string) (*types.DocNote, error) {
	for _, n := range r.notes {
		if n.ID == id {
			return n, nil
		}
	}
	return nil, apperrors.NewNotFoundError("批注不存在")
}

func (r *docNotePromoteRepo) SetPromoted(_ context.Context, _ uint64, id string, knowledgeID string, targetSlug string) error {
	if r.promoted == nil {
		r.promoted = map[string]string{}
	}
	r.promoted[id] = knowledgeID
	for _, n := range r.notes {
		if n.ID == id {
			n.PromotedKnowledgeID = knowledgeID
			n.PromotedTargetSlug = targetSlug
			n.Status = types.DocNoteStatusPromoted
		}
	}
	return nil
}

func (r *docNotePromoteRepo) SetStatus(_ context.Context, _ uint64, id string, status string, _ string) error {
	if r.statuses == nil {
		r.statuses = map[string]string{}
	}
	r.statuses[id] = status
	for _, n := range r.notes {
		if n.ID == id {
			n.Status = status
		}
	}
	return nil
}

func (r *docNotePromoteRepo) CountCreatedSince(_ context.Context, _ uint64, _ string, _ int64) (int64, error) {
	return 0, nil
}

func (r *docNotePromoteRepo) CountPromotedSince(_ context.Context, _ uint64, _ string, _ int64) (int64, error) {
	return r.promoteCnt, nil
}

// ── 脚手架 ───────────────────────────────────────────────

// newPromoteService builds a service whose knowledge base carries the
// given annotation configuration.
func newPromoteService(
	t *testing.T,
	cfg *types.DocNoteConfig,
	note *types.DocNote,
	page *types.WikiPage,
) (interfaces.DocNoteService, *docNoteKnowledgeService, *docNoteWikiPageService, *docNotePromoteRepo, string) {
	t.Helper()
	kbID := "kb-promote"
	repo := &docNotePromoteRepo{notes: []*types.DocNote{note}}
	kbService := &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
		kbID: {ID: kbID, TenantID: 7, WikiConfig: &types.WikiConfig{DocNoteConfig: cfg}},
	}}
	knowledgeSvc := &docNoteKnowledgeService{}
	pages := map[string]*types.WikiPage{}
	if page != nil {
		pages[page.ID] = page
	}
	wikiSvc := &docNoteWikiPageService{pages: pages}
	userService := &docNoteUserService{users: map[string]*types.User{
		"user-1": {ID: "user-1", Username: "alice"},
	}}
	svc, err := NewDocNoteService(
		kbService, repo, userService, &docNoteShareService{}, knowledgeSvc, wikiSvc,
	)
	require.NoError(t, err)
	return svc, knowledgeSvc, wikiSvc, repo, kbID
}

// promoteCfg returns a configuration with promotion switched on.
func promoteCfg() *types.DocNoteConfig {
	return &types.DocNoteConfig{
		Enabled:                   true,
		AllowViewerWrite:          true,
		PromoteEnabled:            true,
		PromoteRequireWrite:       true,
		PromoteAllowedKinds:       []string{types.DocNoteKindCorrection, types.DocNoteKindFact},
		PromoteTargets:            []string{types.DocNoteTargetKnowledge, types.DocNoteTargetWikiPage},
		PromoteAsFirstClassSource: true,
		PromoteDirectToPage:       true,
		AutoRecompile:             true,
	}
}

// ── 用例 ─────────────────────────────────────────────────

// 转正开关关着时，转正必须被拒绝 —— 现有的知识库不该因为有人点了按钮
// 就多出一篇文档。
func TestPromoteNoteRefusedWhenPromotionDisabled(t *testing.T) {
	cfg := promoteCfg()
	cfg.PromoteEnabled = false
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-promote",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
	}
	svc, knowledgeSvc, _, _, kbID := newPromoteService(t, cfg, note, nil)

	_, err := svc.PromoteNote(docNoteCtx(), kbID, "note-1")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrForbidden, appErr.Code)
	require.Empty(t, knowledgeSvc.created, "不应创建源文档")
}

// 评论不是断言，不能被转正 —— 只有「纠错」和「补充事实」能进语料。
func TestPromoteNoteRefusesNonAssertionKind(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-promote",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		Kind: types.DocNoteKindComment, Status: types.DocNoteStatusOpen,
	}
	svc, knowledgeSvc, _, _, kbID := newPromoteService(t, promoteCfg(), note, nil)

	_, err := svc.PromoteNote(docNoteCtx(), kbID, "note-1")
	require.Error(t, err)
	require.Empty(t, knowledgeSvc.created, "评论不应被转正")
}

// 转正的核心行为：批注变成一篇源文档，内容里带上原文和批注人。
func TestPromoteNoteCreatesSourceDocument(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-promote",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
		Content: "费用区间应该是 4500 到 8000。",
		Quote:   "费用约 4000 元。",
		UserID:  "user-1", UserName: "alice",
	}
	svc, knowledgeSvc, _, repo, kbID := newPromoteService(t, promoteCfg(), note, nil)

	updated, err := svc.PromoteNote(docNoteCtx(), kbID, "note-1")
	require.NoError(t, err)
	require.Equal(t, types.DocNoteStatusPromoted, updated.Status)
	require.Equal(t, "knowledge-1", updated.PromotedKnowledgeID)
	require.Equal(t, "knowledge-1", repo.promoted["note-1"])

	require.Len(t, knowledgeSvc.created, 1)
	doc := knowledgeSvc.created[0]
	require.Contains(t, doc.Content, "费用区间应该是 4500 到 8000")
	require.Contains(t, doc.Content, "费用约 4000 元")
	require.Contains(t, doc.Content, "alice")
	// 生成的文档必须声明自己是人工修订意见，而不是原始资料。
	require.Contains(t, doc.Content, "人工批注")
	require.Contains(t, doc.Content, "需要核对")
}

// 转正到 wiki 页时，文档要挂到那一页的来源上，并把页面标记为待重编译 ——
// 否则这条修正永远到不了编译器。
func TestPromoteNoteAttachesSourceToTargetPage(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-promote",
		TargetType: types.DocNoteTargetWikiPage, TargetID: "page-1",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
		Content: "这一段说反了。",
	}
	page := &types.WikiPage{ID: "page-1", Slug: "concept/fee", Title: "费用", TenantID: 7}
	svc, _, wikiSvc, _, kbID := newPromoteService(t, promoteCfg(), note, page)

	updated, err := svc.PromoteNote(docNoteCtx(), kbID, "note-1")
	require.NoError(t, err)
	require.Equal(t, "concept/fee", updated.PromotedTargetSlug)

	require.Len(t, wikiSvc.sourceRefs, 1)
	found := false
	for _, ref := range wikiSvc.sourceRefs[0] {
		if types.WikiSourceKnowledgeID(ref) == "knowledge-1" {
			found = true
		}
	}
	require.True(t, found, "转正的文档应出现在页面的 source_refs 里")
	require.Contains(t, wikiSvc.staleCalls, "concept/fee", "页面应被标记为待重编译")
}

// 转正必须幂等：点两次不能产生第二篇文档。
func TestPromoteNoteIsIdempotent(t *testing.T) {
	note := &types.DocNote{
		ID: "note-1", TenantID: 7, KnowledgeBaseID: "kb-promote",
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1",
		Kind: types.DocNoteKindCorrection, Status: types.DocNoteStatusOpen,
		Content: "改一下",
	}
	svc, knowledgeSvc, _, _, kbID := newPromoteService(t, promoteCfg(), note, nil)

	_, err := svc.PromoteNote(docNoteCtx(), kbID, "note-1")
	require.NoError(t, err)
	_, err = svc.PromoteNote(docNoteCtx(), kbID, "note-1")
	require.NoError(t, err)
	require.Len(t, knowledgeSvc.created, 1, "重复转正不应再创建文档")
}

// ── 配置归一化 ───────────────────────────────────────────

// 没有存过配置的知识库拿到的是默认值，且默认状态下不会改任何生成内容。
func TestNormalizeDocNoteConfigDefaultsAreSafe(t *testing.T) {
	cfg := types.NormalizeDocNoteConfig(nil)
	require.True(t, cfg.Enabled)
	require.False(t, cfg.PromoteEnabled, "默认不得开转正")
	require.False(t, cfg.InjectionEnabled, "默认不得开注入")
	require.True(t, cfg.ReanchorEnabled, "重挂载不改内容，默认开")
	require.Equal(t, types.DocNoteDefaultInjectionMaxPerPage, cfg.InjectionMaxPerPage)
}

// 存了配置的知识库保留它自己的选择，未知值回退到默认。
func TestNormalizeDocNoteConfigKeepsStoredChoices(t *testing.T) {
	cfg := types.NormalizeDocNoteConfig(&types.DocNoteConfig{
		Enabled:            true,
		PromoteEnabled:     true,
		InjectionEnabled:   true,
		InjectionChannel:   "not-a-channel",
		PanelScope:         "not-a-scope",
		AllowedKinds:       []string{"comment", "not-a-kind"},
		PromoteAllowedKinds: []string{"not-a-kind"},
	})
	require.True(t, cfg.PromoteEnabled)
	require.True(t, cfg.InjectionEnabled)
	require.Equal(t, types.DocNoteInjectionBoth, cfg.InjectionChannel)
	require.Equal(t, types.DocNotePanelScopePage, cfg.PanelScope)
	require.Equal(t, []string{"comment"}, cfg.AllowedKinds)
	require.Equal(t, []string{types.DocNoteKindCorrection, types.DocNoteKindFact}, cfg.PromoteAllowedKinds)
}
