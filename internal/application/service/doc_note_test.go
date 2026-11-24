package service

import (
	"context"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// ── 测试替身 ─────────────────────────────────────────────

type docNoteKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *docNoteKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb := s.kbs[id]; kb != nil {
		return kb, nil
	}
	return nil, apperrors.NewNotFoundError("知识库不存在")
}

type docNoteUserService struct {
	interfaces.UserService
	users map[string]*types.User
}

func (s *docNoteUserService) GetUserByID(_ context.Context, id string) (*types.User, error) {
	if u := s.users[id]; u != nil {
		return u, nil
	}
	return nil, apperrors.NewNotFoundError("用户不存在")
}

type docNoteShareService struct {
	interfaces.KBShareService
}

// CheckTenantKBPermission reports no share — the test KBs are either
// owned by the caller's tenant or unreachable, never shared.
func (s *docNoteShareService) CheckTenantKBPermission(
	_ context.Context,
	_ string,
	_ uint64,
	_ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return "", false, nil
}

// docNoteKnowledgeService 记录转正时创建的手工文档。
type docNoteKnowledgeService struct {
	interfaces.KnowledgeService
	created []*types.ManualKnowledgePayload
}

func (s *docNoteKnowledgeService) CreateKnowledgeFromManual(
	_ context.Context,
	_ string,
	payload *types.ManualKnowledgePayload,
	_ string,
) (*types.Knowledge, error) {
	s.created = append(s.created, payload)
	return &types.Knowledge{ID: "knowledge-1", Title: payload.Title}, nil
}

// docNoteWikiPageService 记录转正时对页面的改动。
type docNoteWikiPageService struct {
	interfaces.WikiPageService
	pages      map[string]*types.WikiPage
	sourceRefs []types.StringArray
	staleCalls []string
}

func (s *docNoteWikiPageService) GetPageByID(_ context.Context, id string) (*types.WikiPage, error) {
	if p := s.pages[id]; p != nil {
		return p, nil
	}
	return nil, apperrors.NewNotFoundError("页面不存在")
}

func (s *docNoteWikiPageService) GetPageBySlug(_ context.Context, _ string, slug string) (*types.WikiPage, error) {
	for _, p := range s.pages {
		if p.Slug == slug {
			return p, nil
		}
	}
	return nil, apperrors.NewNotFoundError("页面不存在")
}

func (s *docNoteWikiPageService) UpdatePageMeta(_ context.Context, page *types.WikiPage) error {
	s.sourceRefs = append(s.sourceRefs, page.SourceRefs)
	return nil
}

func (s *docNoteWikiPageService) MarkPageStale(_ context.Context, _ string, slug string, _ bool) (int64, error) {
	s.staleCalls = append(s.staleCalls, slug)
	return 1, nil
}

type docNoteRepo struct {
	interfaces.DocNoteRepository
	notes     []*types.DocNote
	created   []*types.DocNote
	recentCnt int64
}

func (r *docNoteRepo) ListThreads(_ context.Context, _ uint64, _ string, _ string, _ string) ([]*types.DocNoteThread, error) {
	threads := make([]*types.DocNoteThread, 0)
	for _, n := range r.notes {
		if n.ParentID == "" {
			threads = append(threads, &types.DocNoteThread{DocNote: *n, Replies: []*types.DocNote{}})
		}
	}
	return threads, nil
}

func (r *docNoteRepo) Create(_ context.Context, note *types.DocNote) error {
	if note.ID == "" {
		note.ID = "generated"
	}
	r.created = append(r.created, note)
	return nil
}

func (r *docNoteRepo) GetByID(_ context.Context, _ uint64, id string) (*types.DocNote, error) {
	for _, n := range r.notes {
		if n.ID == id {
			return n, nil
		}
	}
	return nil, apperrors.NewNotFoundError("批注不存在")
}

func (r *docNoteRepo) DeleteRoot(_ context.Context, _ uint64, id string) (int64, error) {
	kept := r.notes[:0]
	for _, n := range r.notes {
		if n.ID != id && n.ParentID != id {
			kept = append(kept, n)
		}
	}
	r.notes = kept
	return 1, nil
}

func (r *docNoteRepo) CountCreatedSince(_ context.Context, _ uint64, _ string, _ int64) (int64, error) {
	return r.recentCnt, nil
}

// ── 测试脚手架 ───────────────────────────────────────────

func newDocNoteService(t *testing.T, repo *docNoteRepo) (interfaces.DocNoteService, string) {
	t.Helper()
	kbID := "kb-1"
	kbService := &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
		kbID: {ID: kbID, TenantID: 7},
	}}
	userService := &docNoteUserService{users: map[string]*types.User{
		"user-1": {ID: "user-1", Username: "alice"},
	}}
	svc, err := NewDocNoteService(
		kbService,
		repo,
		userService,
		&docNoteShareService{},
		&docNoteKnowledgeService{},
		&docNoteWikiPageService{pages: map[string]*types.WikiPage{}},
	)
	require.NoError(t, err)
	return svc, kbID
}

// docNoteCtx builds a context that looks like an authenticated call from
// tenant 7, user-1.
func docNoteCtx() context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "user-1")
	ctx = types.WithCaller(ctx, types.Caller{
		TenantID: 7,
		UserID:   "user-1",
		Role:     types.TenantRoleOwner,
	})
	return ctx
}

// ── 用例 ─────────────────────────────────────────────────

// A note must record the author's display name from the account record,
// not from whatever the client claimed.
func TestCreateNoteTakesAuthorNameFromAccount(t *testing.T) {
	repo := &docNoteRepo{}
	svc, kbID := newDocNoteService(t, repo)

	note, err := svc.CreateNote(docNoteCtx(), kbID, &types.DocNoteInput{
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1", BlockID: "h:abc",
		Quote: "quote", StartOffset: 0, EndOffset: 5, Content: "hello",
	})
	require.NoError(t, err)
	require.Equal(t, "alice", note.UserName)
	require.Equal(t, "user-1", note.UserID)
	require.Equal(t, uint64(7), note.TenantID)
	require.Equal(t, "h:abc", note.BlockID)
	require.Empty(t, note.ParentID)
}

// An anonymous caller must not be able to write a note.
func TestCreateNoteRejectsAnonymousCaller(t *testing.T) {
	repo := &docNoteRepo{}
	svc, kbID := newDocNoteService(t, repo)

	ctx := context.Background()
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 7, Role: types.TenantRoleOwner})

	_, err := svc.CreateNote(ctx, kbID, &types.DocNoteInput{
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1", BlockID: "h:abc", Content: "hello",
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrUnauthorized, appErr.Code)
}

// An empty note body is not a note.
func TestCreateNoteRejectsEmptyContent(t *testing.T) {
	repo := &docNoteRepo{}
	svc, kbID := newDocNoteService(t, repo)

	_, err := svc.CreateNote(docNoteCtx(), kbID, &types.DocNoteInput{
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1", BlockID: "h:abc", Content: "   ",
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrBadRequest, appErr.Code)
}

// An unknown target type must be rejected before anything is written.
func TestCreateNoteRejectsUnknownTargetType(t *testing.T) {
	repo := &docNoteRepo{}
	svc, kbID := newDocNoteService(t, repo)

	_, err := svc.CreateNote(docNoteCtx(), kbID, &types.DocNoteInput{
		TargetType: "chat_message", TargetID: "msg-1", BlockID: "h:abc", Content: "hello",
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrBadRequest, appErr.Code)
	require.Empty(t, repo.created)
}

// A reply must inherit the root's anchor, so the whole thread stays next
// to the block it discusses.
func TestReplyToNoteInheritsRootAnchor(t *testing.T) {
	root := &types.DocNote{
		ID:               "root-1",
		TenantID:         7,
		KnowledgeBaseID:  "kb-1",
		TargetType:       types.DocNoteTargetKnowledge,
		TargetID:         "doc-1",
		BlockID:          "h:abc",
		Quote:            "quoted text",
		StartOffset:      3,
		EndOffset:        9,
		UserID:           "user-2",
	}
	repo := &docNoteRepo{notes: []*types.DocNote{root}}
	svc, kbID := newDocNoteService(t, repo)

	reply, err := svc.ReplyToNote(docNoteCtx(), kbID, "root-1", "I agree")
	require.NoError(t, err)
	require.Equal(t, "root-1", reply.ParentID)
	require.Equal(t, "h:abc", reply.BlockID)
	require.Equal(t, "quoted text", reply.Quote)
	require.Equal(t, 3, reply.StartOffset)
	require.Equal(t, 9, reply.EndOffset)
	require.Equal(t, "doc-1", reply.TargetID)
}

// Replying to a reply would create a second nesting level the UI does not
// render, so it must be refused.
func TestReplyToNoteRejectsReplyingToAReply(t *testing.T) {
	reply := &types.DocNote{ID: "reply-1", ParentID: "root-1", TenantID: 7}
	repo := &docNoteRepo{notes: []*types.DocNote{reply}}
	svc, kbID := newDocNoteService(t, repo)

	_, err := svc.ReplyToNote(docNoteCtx(), kbID, "reply-1", "nested")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrBadRequest, appErr.Code)
}

// Only the author may delete their own note.
func TestDeleteNoteRejectsDeletingSomeoneElsesNote(t *testing.T) {
	note := &types.DocNote{ID: "note-1", UserID: "user-2", TenantID: 7}
	repo := &docNoteRepo{notes: []*types.DocNote{note}}
	svc, kbID := newDocNoteService(t, repo)

	err := svc.DeleteNote(docNoteCtx(), kbID, "note-1")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrForbidden, appErr.Code)
	require.Len(t, repo.notes, 1)
}

// The author may delete their own note.
func TestDeleteNoteAllowsDeletingOwnNote(t *testing.T) {
	note := &types.DocNote{ID: "note-1", UserID: "user-1", TenantID: 7}
	repo := &docNoteRepo{notes: []*types.DocNote{note}}
	svc, kbID := newDocNoteService(t, repo)

	err := svc.DeleteNote(docNoteCtx(), kbID, "note-1")
	require.NoError(t, err)
	require.Empty(t, repo.notes)
}

// A user who floods the document must be slowed down, but a single normal
// write must never be blocked.
func TestCreateNoteEnforcesRateLimit(t *testing.T) {
	repo := &docNoteRepo{recentCnt: docNoteRateLimit}
	svc, kbID := newDocNoteService(t, repo)

	_, err := svc.CreateNote(docNoteCtx(), kbID, &types.DocNoteInput{
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1", BlockID: "h:abc", Content: "hello",
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrTooManyRequests, appErr.Code)
}

// A note longer than the limit is rejected rather than truncated — a
// silently shortened note is a lie about what the author wrote.
func TestCreateNoteRejectsOverlongContent(t *testing.T) {
	repo := &docNoteRepo{}
	svc, kbID := newDocNoteService(t, repo)

	long := make([]byte, docNoteMaxContent+1)
	for i := range long {
		long[i] = 'a'
	}

	_, err := svc.CreateNote(docNoteCtx(), kbID, &types.DocNoteInput{
		TargetType: types.DocNoteTargetKnowledge, TargetID: "doc-1", BlockID: "h:abc", Content: string(long),
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrBadRequest, appErr.Code)
}

// A knowledge base owned by another workspace, with no share to the
// caller, must not yield its notes. Without this the annotation endpoint
// would be a cross-tenant read.
func TestListThreadsRejectsUnreachableKnowledgeBase(t *testing.T) {
	repo := &docNoteRepo{}
	_, kbID := newDocNoteService(t, repo)
	foreign := &docNoteKBService{kbs: map[string]*types.KnowledgeBase{
		kbID: {ID: kbID, TenantID: 99},
	}}
	svc2, err := NewDocNoteService(
		foreign, repo, &docNoteUserService{}, &docNoteShareService{},
		&docNoteKnowledgeService{}, &docNoteWikiPageService{pages: map[string]*types.WikiPage{}},
	)
	require.NoError(t, err)

	_, err = svc2.ListThreads(docNoteCtx(), kbID, types.DocNoteTargetKnowledge, "doc-1")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrForbidden, appErr.Code)
}
