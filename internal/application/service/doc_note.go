package service

import (
	"context"
	"strings"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// docNoteService implements DocNoteService.
type docNoteService struct {
	kbService      interfaces.KnowledgeBaseService
	repo           interfaces.DocNoteRepository
	userService    interfaces.UserService
	kbShareService interfaces.KBShareService
	// knowledgeService creates the source document an annotation is
	// promoted into. It is only used on the promotion path; ordinary
	// annotations never touch it.
	knowledgeService interfaces.KnowledgeService
	// wikiPageService attaches a promoted annotation to the wiki page it
	// was written on, so the next compilation of that page sees it.
	wikiPageService interfaces.WikiPageService
}

// NewDocNoteService creates a new annotation service.
func NewDocNoteService(
	kbService interfaces.KnowledgeBaseService,
	repo interfaces.DocNoteRepository,
	userService interfaces.UserService,
	kbShareService interfaces.KBShareService,
	knowledgeService interfaces.KnowledgeService,
	wikiPageService interfaces.WikiPageService,
) (interfaces.DocNoteService, error) {
	return &docNoteService{
		kbService:        kbService,
		repo:             repo,
		userService:      userService,
		kbShareService:   kbShareService,
		knowledgeService: knowledgeService,
		wikiPageService:  wikiPageService,
	}, nil
}

// Annotation payload limits.
//
// They exist so a single note cannot become an unbounded blob of text:
// annotations are read in lists and rendered next to the block they
// annotate, so anything longer than this is a misuse, not a long note.
const (
	docNoteMaxContent = 4000
	docNoteMaxQuote   = 500
	docNoteMaxBlockID = 64
	// docNoteMaxAnchorText caps the stored snapshot of the annotated
	// block. The snapshot exists only so a note can be re-attached after
	// the text is rewritten; a full paragraph is plenty, and an unbounded
	// snapshot would duplicate the document inside every note.
	docNoteMaxAnchorText = 2000
)

// docNoteRateWindow is the sliding window used by the write rate limit.
const docNoteRateWindow = time.Minute

// docNoteRateLimit is the number of notes one user may write per window.
//
// The limit is generous enough that a fast discussion is never blocked,
// and tight enough that a runaway client cannot flood a shared document.
const docNoteRateLimit = 30

// resolveTarget validates the annotated content and returns the effective
// tenant that owns it.
//
// The KB is the scope of every annotation: a note can only exist against a
// knowledge base the caller can reach. The effective tenant comes from the
// KB itself, so a shared KB's notes are stored under the owning tenant
// rather than the reader's — that way the notes stay visible to everyone
// who can read the document, which is the whole point of annotating a
// shared document.
func (s *docNoteService) resolveTarget(
	ctx context.Context,
	kbID string,
	targetType string,
	targetID string,
) (uint64, error) {
	if kbID == "" {
		return 0, apperrors.NewBadRequestError("知识库ID不能为空")
	}
	switch targetType {
	case types.DocNoteTargetKnowledge, types.DocNoteTargetWikiPage:
	default:
		return 0, apperrors.NewBadRequestError("不支持的批注目标类型")
	}
	if strings.TrimSpace(targetID) == "" {
		return 0, apperrors.NewBadRequestError("批注目标不能为空")
	}

	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		return 0, apperrors.NewNotFoundError("知识库不存在")
	}
	return resolveKBReadTenant(ctx, kb, s.kbShareService)
}

// ListThreads returns the annotation threads of one target.
func (s *docNoteService) ListThreads(
	ctx context.Context,
	kbID string,
	targetType string,
	targetID string,
) ([]*types.DocNoteThread, error) {
	tenantID, err := s.resolveTarget(ctx, kbID, targetType, targetID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListThreads(ctx, tenantID, kbID, targetType, targetID)
}

// CreateNote records a new root note.
func (s *docNoteService) CreateNote(
	ctx context.Context,
	kbID string,
	input *types.DocNoteInput,
) (*types.DocNote, error) {
	if input == nil {
		return nil, apperrors.NewBadRequestError("批注内容不能为空")
	}
	tenantID, err := s.resolveTarget(ctx, kbID, input.TargetType, input.TargetID)
	if err != nil {
		return nil, err
	}

	cfg, err := s.Config(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, apperrors.NewForbiddenError("该知识库未启用批注")
	}

	content := strings.TrimSpace(input.Content)
	if content == "" {
		return nil, apperrors.NewBadRequestError("批注内容不能为空")
	}
	if len(content) > docNoteMaxContent {
		return nil, apperrors.NewBadRequestError("批注内容过长")
	}

	kind := strings.ToLower(strings.TrimSpace(input.Kind))
	if kind == "" {
		kind = types.DocNoteKindComment
	}
	if !cfg.IsKindAllowed(kind) {
		return nil, apperrors.NewBadRequestError("该知识库不允许这类批注")
	}

	quote := input.Quote
	if len(quote) > docNoteMaxQuote {
		quote = quote[:docNoteMaxQuote]
	}
	blockID := strings.TrimSpace(input.BlockID)
	if len(blockID) > docNoteMaxBlockID {
		blockID = blockID[:docNoteMaxBlockID]
	}
	anchorText := input.AnchorText
	if len(anchorText) > docNoteMaxAnchorText {
		anchorText = anchorText[:docNoteMaxAnchorText]
	}

	userID, ok := types.UserIDFromContext(ctx)
	if !ok {
		return nil, apperrors.NewUnauthorizedError("请先登录")
	}
	if err := s.checkRateLimit(ctx, tenantID, userID, cfg.RateLimitPerMinute); err != nil {
		return nil, err
	}

	note := &types.DocNote{
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		TargetType:      input.TargetType,
		TargetID:        input.TargetID,
		BlockID:         blockID,
		Quote:           quote,
		AnchorText:      anchorText,
		StartOffset:     input.StartOffset,
		EndOffset:       input.EndOffset,
		Content:         content,
		Kind:            kind,
		Status:          types.DocNoteStatusOpen,
		UserID:          userID,
		UserName:        s.displayName(ctx, userID),
	}
	if err := s.repo.Create(ctx, note); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		return nil, apperrors.NewInternalServerError("批注保存失败")
	}
	return note, nil
}

// ReplyToNote records a reply under an existing root note.
//
// The reply inherits the root's anchor. Copying the anchor at write time
// (rather than resolving it at read time) means a thread always stays
// attached to the block it was started on, even if the root is later
// deleted — and it keeps the read path a single query.
func (s *docNoteService) ReplyToNote(
	ctx context.Context,
	kbID string,
	rootID string,
	content string,
) (*types.DocNote, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, apperrors.NewBadRequestError("回复内容不能为空")
	}
	if len(content) > docNoteMaxContent {
		return nil, apperrors.NewBadRequestError("回复内容过长")
	}

	userID, ok := types.UserIDFromContext(ctx)
	if !ok {
		return nil, apperrors.NewUnauthorizedError("请先登录")
	}

	root, err := s.repo.GetByID(ctx, s.effectiveTenant(ctx, kbID), rootID)
	if err != nil {
		return nil, apperrors.NewNotFoundError("批注不存在")
	}
	if root.ParentID != "" {
		// Replying to a reply would create a second level of nesting the
		// UI does not render. Point the caller at the thread root instead.
		return nil, apperrors.NewBadRequestError("请回复到主题批注")
	}
	if err := s.checkRateLimit(ctx, root.TenantID, userID, 0); err != nil {
		return nil, err
	}

	reply := &types.DocNote{
		TenantID:        root.TenantID,
		KnowledgeBaseID: root.KnowledgeBaseID,
		TargetType:      root.TargetType,
		TargetID:        root.TargetID,
		BlockID:         root.BlockID,
		Quote:           root.Quote,
		AnchorText:      root.AnchorText,
		StartOffset:     root.StartOffset,
		EndOffset:       root.EndOffset,
		Content:         content,
		Kind:            types.DocNoteKindComment,
		Status:          types.DocNoteStatusOpen,
		ParentID:        root.ID,
		UserID:          userID,
		UserName:        s.displayName(ctx, userID),
	}
	if err := s.repo.Create(ctx, reply); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"root_id": rootID})
		return nil, apperrors.NewInternalServerError("回复保存失败")
	}
	return reply, nil
}

// DeleteNote removes a root note and its replies.
//
// Only the author may delete their own note. An administrator can remove
// a note by other means (moderation), but that is a tenant-level decision
// and not something this endpoint grants.
func (s *docNoteService) DeleteNote(ctx context.Context, kbID string, id string) error {
	userID, ok := types.UserIDFromContext(ctx)
	if !ok {
		return apperrors.NewUnauthorizedError("请先登录")
	}
	tenantID := s.effectiveTenant(ctx, kbID)
	note, err := s.repo.GetByID(ctx, tenantID, id)
	if err != nil {
		return apperrors.NewNotFoundError("批注不存在")
	}
	if note.ParentID != "" {
		return apperrors.NewBadRequestError("请删除主题批注")
	}
	if note.UserID != userID {
		return apperrors.NewForbiddenError("只能删除自己写的批注")
	}
	if _, err := s.repo.DeleteRoot(ctx, tenantID, id); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": id})
		return apperrors.NewInternalServerError("批注删除失败")
	}
	return nil
}

// effectiveTenant returns the tenant that owns the notes of a knowledge
// base. Used on paths that do not resolve a target first.
func (s *docNoteService) effectiveTenant(ctx context.Context, kbID string) uint64 {
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return 0
	}
	return kb.TenantID
}

// checkRateLimit rejects a write when the user has been writing too fast.
//
// limit is the per-window allowance; a non-positive value falls back to
// the built-in default so a misconfigured knowledge base cannot end up
// with an unlimited budget.
func (s *docNoteService) checkRateLimit(
	ctx context.Context,
	tenantID uint64,
	userID string,
	limit int,
) error {
	if limit <= 0 {
		limit = docNoteRateLimit
	}
	since := time.Now().Add(-docNoteRateWindow).Unix()
	count, err := s.repo.CountCreatedSince(ctx, tenantID, userID, since)
	if err != nil {
		// A failing counter must not block writing. Log and let it through.
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"user_id": userID})
		return nil
	}
	if count >= int64(limit) {
		return apperrors.NewTooManyRequestsError("写得太快了，歇一下再写")
	}
	return nil
}

// displayName resolves the author's display name.
//
// A missing user record is not an error: the note is still valid, it just
// shows the id. Failing to render a name must never cost the author their
// annotation.
func (s *docNoteService) displayName(ctx context.Context, userID string) string {
	user, err := s.userService.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		return ""
	}
	if name := strings.TrimSpace(user.Username); name != "" {
		return name
	}
	return strings.TrimSpace(user.Email)
}
