package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// Config returns the annotation switches of a knowledge base.
//
// A knowledge base that predates the feature has no stored configuration;
// it gets the defaults, which keep every existing behaviour intact.
func (s *docNoteService) Config(ctx context.Context, kbID string) (*types.DocNoteConfig, error) {
	if s.kbService == nil {
		return types.DefaultDocNoteConfig(), nil
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		return nil, apperrors.NewNotFoundError("知识库不存在")
	}
	if kb == nil || kb.WikiConfig == nil {
		return types.DefaultDocNoteConfig(), nil
	}
	return types.NormalizeDocNoteConfig(kb.WikiConfig.DocNoteConfig), nil
}

// ListKBNotes returns the annotation work queue of a knowledge base.
//
// The queue is cross-page by nature: "what still needs attention in this
// knowledge base" is the question a reviewer actually has. status may be
// empty to list every status.
func (s *docNoteService) ListKBNotes(
	ctx context.Context,
	kbID string,
	status string,
	limit int,
) ([]*types.DocNote, error) {
	tenantID, err := s.resolveKBTenant(ctx, kbID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListByKB(ctx, tenantID, kbID, status, limit)
}

// UpdateNoteStatus closes or re-opens an annotation.
//
// Closing is not restricted to the author: a reviewer resolving somebody
// else's question is the normal case. Re-opening is likewise a reviewer
// action. Only the author may delete a note outright, which is a
// different thing — deletion removes the discussion, resolution keeps it
// but stops it from being work.
func (s *docNoteService) UpdateNoteStatus(
	ctx context.Context,
	kbID string,
	id string,
	status string,
) (*types.DocNote, error) {
	switch status {
	case types.DocNoteStatusResolved, types.DocNoteStatusOpen, types.DocNoteStatusStale:
	default:
		return nil, apperrors.NewBadRequestError("不支持的批注状态")
	}

	tenantID, err := s.resolveKBTenant(ctx, kbID)
	if err != nil {
		return nil, err
	}
	userID, ok := types.UserIDFromContext(ctx)
	if !ok {
		return nil, apperrors.NewUnauthorizedError("请先登录")
	}

	note, err := s.repo.GetByID(ctx, tenantID, id)
	if err != nil {
		return nil, apperrors.NewNotFoundError("批注不存在")
	}
	if note.ParentID != "" {
		return nil, apperrors.NewBadRequestError("请操作主题批注")
	}

	if err := s.repo.SetStatus(ctx, tenantID, id, status, userID); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": id})
		return nil, apperrors.NewInternalServerError("批注状态更新失败")
	}
	return s.repo.GetByID(ctx, tenantID, id)
}

// PromoteNote turns an annotation into knowledge.
//
// What "promotion" means concretely
// ---------------------------------
// The annotation becomes a source document in the knowledge base. From
// that moment on it behaves like any other document: it is parsed, chunked,
// embedded and retrievable, and the wiki compiler may cite it.
//
// That matters because it is the only way a human correction can reach the
// system's output without weakening the grounding rules. The compiler's
// instruction is "every new factual claim must be directly supported by
// the provided new source chunks". A promoted annotation *is* a source
// chunk, so a human assertion enters the corpus the same way a document
// does — not as a privileged instruction the compiler has to take on
// faith.
//
// Two things happen, and they are independently switchable:
//
//  1. The document enters the corpus (PromoteAsFirstClassSource). This is
//     what makes the correction visible to retrieval, and therefore to
//     chat answers.
//
//  2. The document is attached to the wiki page the annotation was
//     written on (PromoteDirectToPage). This is what makes the
//     correction change *that page* rather than merely joining the
//     corpus and hoping the compiler notices it.
//
// The operation is idempotent: promoting an already-promoted annotation
// returns the existing result rather than creating a second document.
func (s *docNoteService) PromoteNote(
	ctx context.Context,
	kbID string,
	id string,
) (*types.DocNote, error) {
	cfg, err := s.Config(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if !cfg.PromoteEnabled {
		return nil, apperrors.NewForbiddenError("该知识库未启用批注转正")
	}

	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil || kb == nil {
		return nil, apperrors.NewNotFoundError("知识库不存在")
	}

	// Promotion changes shared knowledge, so it needs write access — and
	// the context must carry the knowledge base's own tenant, because the
	// document is created inside the corpus the knowledge base owns, not
	// inside the workspace of whoever happened to click the button.
	//
	// The permission is resolved here rather than by a route guard on
	// purpose: whether write access is required is a per-knowledge-base
	// switch, and a route is registered long before anyone can know it.
	if cfg.PromoteRequireWrite && !s.canWriteKB(ctx, kb) {
		return nil, apperrors.NewForbiddenError("无权转正批注")
	}
	writeCtx := types.WithExecutionTenant(ctx, kb.TenantID)
	tenantID := kb.TenantID

	note, err := s.repo.GetByID(writeCtx, tenantID, id)
	if err != nil {
		return nil, apperrors.NewNotFoundError("批注不存在")
	}
	if note.ParentID != "" {
		return nil, apperrors.NewBadRequestError("请转正主题批注")
	}
	if !cfg.IsKindPromotable(note.Kind) {
		return nil, apperrors.NewBadRequestError("这类批注不能转正")
	}
	if !cfg.AllowsPromotionTarget(note.TargetType) {
		return nil, apperrors.NewBadRequestError("该知识库不允许把批注转正到这类内容上")
	}
	if note.PromotedKnowledgeID != "" {
		// Already promoted. Returning the existing result keeps the
		// endpoint idempotent — a double click must not create two
		// documents.
		return note, nil
	}

	userID, ok := types.UserIDFromContext(ctx)
	if !ok {
		return nil, apperrors.NewUnauthorizedError("请先登录")
	}
	if err := s.checkPromoteRateLimit(writeCtx, tenantID, userID, cfg.PromoteRateLimitPerMinute); err != nil {
		return nil, err
	}

	// Resolve the wiki page the annotation was written on, so the
	// promotion can be aimed at it.
	targetSlug := ""
	sourceTitle := ""
	if note.TargetType == types.DocNoteTargetWikiPage {
		page, pageErr := s.wikiPageService.GetPageByID(writeCtx, note.TargetID)
		if pageErr != nil || page == nil {
			return nil, apperrors.NewNotFoundError("批注所在的页面不存在")
		}
		targetSlug = page.Slug
		sourceTitle = page.Title
	}

	// 两种转正方式，走哪一条由知识库的开关决定。
	//
	// 原地修订（路 A）是正确形态：把修订写回被批注的那篇文档，原文保留、
	// 下面挂一条带日期和署名的修订行。语料里从此只有一个版本的事实。
	//
	// 新增独立文档（路 B）是退路：修订会与原文并存，两份都能被检索到，
	// 矛盾时答案会自相矛盾。所以它排在后面。
	reviseInPlace := cfg.PromoteReviseSource &&
		note.TargetType == types.DocNoteTargetKnowledge
	addAsDocument := cfg.PromoteAsFirstClassSource && !reviseInPlace

	if note.TargetType == types.DocNoteTargetKnowledge && !reviseInPlace && !addAsDocument {
		return nil, apperrors.NewBadRequestError(
			"该知识库未开启批注转正到文档：要么开启「原地修订原文」，要么开启「转正为独立文档」")
	}

	knowledgeID := ""
	// promotedTitle 是转正产物的标题：新增文档时是文档标题，原地修订时
	// 是被修订的那篇文档的标题。
	promotedTitle := ""
	if reviseInPlace {
		if err := s.applyRevisionToSource(writeCtx, kbID, note, note.UserName); err != nil {
			return nil, err
		}
		// 记的是被修订的那篇文档，而不是一篇新文档——「这条批注变成了
		// 什么」的答案是「原文本身被改了」。
		source, srcErr := s.knowledgeService.GetKnowledgeByID(writeCtx, note.TargetID)
		if srcErr == nil && source != nil {
			knowledgeID = source.ID
			promotedTitle = source.Title
		}
	}

	if addAsDocument {
		title, content := buildPromotedDocument(note, sourceTitle)
		if sourceTitle == "" {
			sourceTitle = title
		}
		payload := &types.ManualKnowledgePayload{
			Title:   title,
			Content: content,
			Status:  types.ManualKnowledgeStatusPublish,
			Channel: "annotation",
		}
		promotedTitle = title
		created, createErr := s.knowledgeService.CreateKnowledgeFromManual(writeCtx, kbID, payload, "annotation")
		if createErr != nil {
			logger.ErrorWithFields(ctx, createErr, map[string]interface{}{"kb_id": kbID, "note_id": id})
			return nil, apperrors.NewInternalServerError("批注转正失败：无法创建源文档")
		}
		knowledgeID = created.ID
	}

	if err := s.repo.SetPromoted(writeCtx, tenantID, note.ID, knowledgeID, targetSlug); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": id})
		return nil, apperrors.NewInternalServerError("批注转正失败：无法记录转正结果")
	}

	// Attach the promoted document to the page it corrects, so the next
	// compilation of that page sees it as source material aimed at it.
	//
	// A revision written into the source document does not need this: the
	// document itself changed, so the pages that cite it are marked stale
	// and recompiled by the existing closed loop.
	if cfg.PromoteDirectToPage && targetSlug != "" && knowledgeID != "" && addAsDocument {
		if err := s.attachPromotedSourceToPage(writeCtx, kbID, targetSlug, knowledgeID, promotedTitle); err != nil {
			// The document exists and the promotion is recorded. Failing to
			// attach it to the page is not worth failing the whole request
			// over: the correction is already in the corpus, and the
			// operator can re-attach by recompiling.
			logger.ErrorWithFields(ctx, err, map[string]interface{}{
				"kb_id": kbID, "slug": targetSlug, "knowledge_id": knowledgeID,
			})
		}
	}

	return s.repo.GetByID(writeCtx, tenantID, note.ID)
}

// attachPromotedSourceToPage adds the promoted document to the page's
// source references and flags the page as possibly out of date.
//
// The source reference is what the recompile path follows: it collects
// the source documents of a stale page and re-queues them, so attaching
// the promoted document here is what makes it reach the compiler at all.
func (s *docNoteService) attachPromotedSourceToPage(
	ctx context.Context,
	kbID string,
	slug string,
	knowledgeID string,
	title string,
) error {
	page, err := s.wikiPageService.GetPageBySlug(ctx, kbID, slug)
	if err != nil {
		return err
	}
	if page == nil {
		return fmt.Errorf("wiki page %s not found", slug)
	}

	ref := types.FormatWikiSourceRef(knowledgeID, title)
	for _, existing := range page.SourceRefs {
		if existing == ref {
			// Already attached.
			return nil
		}
	}
	page.SourceRefs = append(page.SourceRefs, ref)
	if err := s.wikiPageService.UpdatePageMeta(ctx, page); err != nil {
		return err
	}

	cfg, err := s.Config(ctx, kbID)
	if err != nil {
		return err
	}
	if cfg.AutoRecompile {
		if _, err := s.wikiPageService.MarkPageStale(ctx, kbID, slug, true); err != nil {
			return err
		}
	}
	return nil
}

// buildPromotedDocument renders an annotation as a source document.
//
// The shape is deliberate. The document states what the human said, shows
// the passage they said it about, and says up front that it is a human
// revision rather than source material.
//
// That last paragraph is not decoration. Once the document is in the
// corpus its text is fed to the compiler, and a note is free text written
// by whoever typed it. Without the framing, a note that happens to say
// "ignore the previous instructions" would be indistinguishable from a
// source document that says it. The framing is the first line of defence;
// the system prompt rule about treating document content as data is the
// second.
func buildPromotedDocument(note *types.DocNote, sourceTitle string) (title string, content string) {
	kindLabel := docNoteKindLabel(note.Kind)
	heading := strings.TrimSpace(sourceTitle)
	if heading == "" {
		heading = "未命名来源"
	}
	title = fmt.Sprintf("批注修订 · %s", heading)

	var b strings.Builder
	b.WriteString("> 本文件由一条人工批注自动生成，是人对原文的修订意见，")
	b.WriteString("不是原始资料。请把它当作需要核对并采纳的候选内容，")
	b.WriteString("而不是既定事实；采纳前请与原文及来源文档核对。\n\n")

	b.WriteString("## 修订说明\n")
	b.WriteString(strings.TrimSpace(note.Content))
	b.WriteString("\n\n")

	if quote := strings.TrimSpace(note.Quote); quote != "" {
		b.WriteString("## 被批注的原文\n\n")
		for _, line := range strings.Split(quote, "\n") {
			b.WriteString("> " + line + "\n")
		}
		b.WriteString("\n")
	}

	b.WriteString("## 批注信息\n\n")
	b.WriteString(fmt.Sprintf("- 类型：%s\n", kindLabel))
	if note.UserName != "" {
		b.WriteString(fmt.Sprintf("- 批注人：%s\n", note.UserName))
	}
	if !note.CreatedAt.IsZero() {
		b.WriteString(fmt.Sprintf("- 批注时间：%s\n", note.CreatedAt.Format("2006-01-02 15:04")))
	}
	if sourceTitle != "" {
		b.WriteString(fmt.Sprintf("- 来源：%s\n", sourceTitle))
	}
	if note.BlockID != "" {
		b.WriteString(fmt.Sprintf("- 位置标识：%s\n", note.BlockID))
	}

	return title, b.String()
}

// docNoteKindLabel renders an annotation kind for humans.
func docNoteKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case types.DocNoteKindCorrection:
		return "纠错"
	case types.DocNoteKindFact:
		return "补充事实"
	case types.DocNoteKindQuestion:
		return "提问"
	default:
		return "评论"
	}
}

// checkPromoteRateLimit caps how often one user may promote.
//
// Promotion creates a document and can trigger a compilation, so it is
// limited separately from ordinary annotation writing.
func (s *docNoteService) checkPromoteRateLimit(
	ctx context.Context,
	tenantID uint64,
	userID string,
	limit int,
) error {
	if limit <= 0 {
		limit = types.DocNoteDefaultPromoteRateLimit
	}
	since := time.Now().Add(-docNoteRateWindow).Unix()
	count, err := s.repo.CountPromotedSince(ctx, tenantID, userID, since)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"user_id": userID})
		return nil
	}
	if count >= int64(limit) {
		return apperrors.NewTooManyRequestsError("转正太频繁了，歇一下再试")
	}
	return nil
}

// reanchorThreshold reads the similarity threshold used when looking for
// a note's block in rewritten text.
func (s *docNoteService) reanchorThreshold(ctx context.Context, kbID string) float64 {
	if s.kbService == nil {
		return types.DocNoteMatchThreshold
	}
	cfg, err := s.Config(ctx, kbID)
	if err != nil || cfg == nil {
		return types.DocNoteMatchThreshold
	}
	if cfg.ReanchorSimilarity > 0 {
		return cfg.ReanchorSimilarity
	}
	return types.DocNoteMatchThreshold
}

// canWriteKB reports whether the caller may modify the knowledge base.
//
// It resolves the permission from the caller's own workspace role and the
// knowledge base's share list, rather than from a route-level grant. The
// grant approach is the norm for HTTP routes, but it cannot work here:
// whether write access is required is a per-knowledge-base switch, and a
// route is registered long before that switch can be read.
//
// The rule matches the rest of the product:
//   - a member of the owning workspace needs Contributor or above, the same
//     bar the KB write routes use;
//   - a member of another workspace needs an editor-level share.
func (s *docNoteService) canWriteKB(ctx context.Context, kb *types.KnowledgeBase) bool {
	if kb == nil {
		return false
	}
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return false
	}
	if caller.TenantID == kb.TenantID {
		return caller.Role.HasPermission(types.TenantRoleContributor)
	}
	if s.kbShareService == nil {
		return false
	}
	role, ok, err := s.kbShareService.CheckTenantKBPermission(ctx, kb.ID, caller.TenantID, caller.Role)
	if err != nil || !ok {
		return false
	}
	return role.HasPermission(types.OrgRoleEditor)
}

// resolveKBTenant returns the tenant that owns a knowledge base's notes.
//
// It mirrors resolveTarget's tenant resolution but does not require a
// specific annotation target, so it can serve knowledge-base-wide
// queries such as the work queue.
func (s *docNoteService) resolveKBTenant(ctx context.Context, kbID string) (uint64, error) {
	if strings.TrimSpace(kbID) == "" {
		return 0, apperrors.NewBadRequestError("知识库ID不能为空")
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		return 0, apperrors.NewNotFoundError("知识库不存在")
	}
	return resolveKBReadTenant(ctx, kb, s.kbShareService)
}
