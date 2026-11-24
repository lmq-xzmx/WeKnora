package handler

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// DocNoteHandler handles annotation operations.
//
// Access to the knowledge base is enforced by the route-level
// g.KBAccessRead / g.KBAccessWrite guards — the guard rewrites the request
// context to carry the effective tenant, so the handler below reads the
// tenant the same way every other handler does.
type DocNoteHandler struct {
	noteService interfaces.DocNoteService
}

// NewDocNoteHandler creates a new DocNoteHandler.
func NewDocNoteHandler(noteService interfaces.DocNoteService) *DocNoteHandler {
	return &DocNoteHandler{noteService: noteService}
}

// listDocNotesRequest is the query for reading a target's annotations.
type listDocNotesRequest struct {
	TargetType string `json:"target_type" form:"target_type"`
	TargetID   string `json:"target_id"   form:"target_id"`
}

// createDocNoteRequest is the body for creating a root note.
type createDocNoteRequest struct {
	Kind        string `json:"kind"`
	TargetType  string `json:"target_type"`
	TargetID    string `json:"target_id"`
	BlockID     string `json:"block_id"`
	Quote       string `json:"quote"`
	AnchorText  string `json:"anchor_text"`
	StartOffset int    `json:"start_offset"`
	EndOffset   int    `json:"end_offset"`
	Content     string `json:"content"`
}

// replyDocNoteRequest is the body for replying to a root note.
type replyDocNoteRequest struct {
	Content string `json:"content"`
}

// ListDocNotes godoc
// @Summary      获取批注列表
// @Description  返回某个文档（知识库文档或 wiki 页面）的批注线程列表
// @Tags         文档批注
// @Produce      json
// @Param        id          path      string  true   "知识库ID"
// @Param        target_type query     string  true   "批注目标类型(knowledge|wiki_page)"
// @Param        target_id   query     string  true   "批注目标ID"
// @Success      200        {object}  map[string]interface{}
// @Failure      400        {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes [get]
func (h *DocNoteHandler) ListDocNotes(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))

	var req listDocNotesRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		logger.Error(ctx, "Failed to bind doc note list query", err)
		c.Error(errors.NewBadRequestError("请求参数不合法").WithDetails(err.Error()))
		return
	}

	threads, err := h.noteService.ListThreads(ctx, kbID, req.TargetType, req.TargetID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"threads": threads,
		},
	})
}

// CreateDocNote godoc
// @Summary      新增批注
// @Description  在某个文档的某个段落上写一条批注
// @Tags         文档批注
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "知识库ID"
// @Param        body body      object  true  "批注内容"
// @Success      200  {object}  map[string]interface{}
// @Failure      400  {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes [post]
func (h *DocNoteHandler) CreateDocNote(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))

	var req createDocNoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to bind doc note payload", err)
		c.Error(errors.NewBadRequestError("请求参数不合法").WithDetails(err.Error()))
		return
	}

	note, err := h.noteService.CreateNote(ctx, kbID, &types.DocNoteInput{
		Kind:        secutils.SanitizeForLog(req.Kind),
		TargetType:  secutils.SanitizeForLog(req.TargetType),
		TargetID:    secutils.SanitizeForLog(req.TargetID),
		BlockID:     secutils.SanitizeForLog(req.BlockID),
		Quote:       req.Quote,
		AnchorText:  req.AnchorText,
		StartOffset: req.StartOffset,
		EndOffset:   req.EndOffset,
		Content:     req.Content,
	})
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    note,
	})
}

// ReplyDocNote godoc
// @Summary      回复批注
// @Description  在一条主题批注下追加回复
// @Tags         文档批注
// @Accept       json
// @Produce      json
// @Param        id       path      string  true  "知识库ID"
// @Param        note_id  path      string  true  "主题批注ID"
// @Param        body     body      object  true  "回复内容"
// @Success      200      {object}  map[string]interface{}
// @Failure      400      {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes/{note_id}/replies [post]
func (h *DocNoteHandler) ReplyDocNote(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))
	noteID := secutils.SanitizeForLog(c.Param("note_id"))

	var req replyDocNoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to bind doc note reply payload", err)
		c.Error(errors.NewBadRequestError("请求参数不合法").WithDetails(err.Error()))
		return
	}

	reply, err := h.noteService.ReplyToNote(ctx, kbID, noteID, req.Content)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": noteID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    reply,
	})
}

// DeleteDocNote godoc
// @Summary      删除批注
// @Description  删除自己写的主题批注及其回复
// @Tags         文档批注
// @Produce      json
// @Param        id       path  string  true  "知识库ID"
// @Param        note_id  path  string  true  "批注ID"
// @Success      200      {object}  map[string]interface{}
// @Failure      400      {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes/{note_id} [delete]
func (h *DocNoteHandler) DeleteDocNote(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))
	noteID := secutils.SanitizeForLog(c.Param("note_id"))

	if err := h.noteService.DeleteNote(ctx, kbID, noteID); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": noteID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// listKBNotesRequest is the query for the knowledge-base-wide work queue.
type listKBNotesRequest struct {
	Status string `json:"status" form:"status"`
	Limit  int    `json:"limit"  form:"limit"`
}

// updateDocNoteStatusRequest is the body for closing or re-opening a note.
type updateDocNoteStatusRequest struct {
	Status string `json:"status"`
}

// ListKBDocNotes godoc
// @Summary      批注待办清单
// @Description  返回整个知识库中尚未处理的批注（跨页面），供复核人员使用
// @Tags         文档批注
// @Produce      json
// @Param        id     path      string  true   "知识库ID"
// @Param        status query     string  false  "按状态过滤(open|stale|resolved|promoted)，空为全部"
// @Param        limit  query     int     false  "最多返回条数，默认 200"
// @Success      200    {object}  map[string]interface{}
// @Failure      400    {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes/queue [get]
func (h *DocNoteHandler) ListKBDocNotes(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))

	var req listKBNotesRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		logger.Error(ctx, "Failed to bind doc note queue query", err)
		c.Error(errors.NewBadRequestError("请求参数不合法").WithDetails(err.Error()))
		return
	}

	notes, err := h.noteService.ListKBNotes(ctx, kbID, secutils.SanitizeForLog(req.Status), req.Limit)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    gin.H{"notes": notes},
	})
}

// UpdateDocNoteStatus godoc
// @Summary      更新批注状态
// @Description  把批注标记为已解决，或重新打开
// @Tags         文档批注
// @Accept       json
// @Produce      json
// @Param        id       path  string  true  "知识库ID"
// @Param        note_id  path  string  true  "批注ID"
// @Param        body     body  object  true  "目标状态"
// @Success      200      {object}  map[string]interface{}
// @Failure      400      {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes/{note_id}/status [put]
func (h *DocNoteHandler) UpdateDocNoteStatus(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))
	noteID := secutils.SanitizeForLog(c.Param("note_id"))

	var req updateDocNoteStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to bind doc note status payload", err)
		c.Error(errors.NewBadRequestError("请求参数不合法").WithDetails(err.Error()))
		return
	}

	note, err := h.noteService.UpdateNoteStatus(ctx, kbID, noteID, secutils.SanitizeForLog(req.Status))
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": noteID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    note,
	})
}

// PromoteDocNote godoc
// @Summary      批注转正
// @Description  把一条批注转成知识库里的源文档，使其进入正常检索与编译管线
// @Tags         文档批注
// @Produce      json
// @Param        id       path  string  true  "知识库ID"
// @Param        note_id  path  string  true  "批注ID"
// @Success      200      {object}  map[string]interface{}
// @Failure      400      {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes/{note_id}/promote [post]
func (h *DocNoteHandler) PromoteDocNote(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))
	noteID := secutils.SanitizeForLog(c.Param("note_id"))

	note, err := h.noteService.PromoteNote(ctx, kbID, noteID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": noteID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    note,
	})
}

// GetDocNoteConfig godoc
// @Summary      读取批注配置
// @Description  返回该知识库的批注开关设置，前端据此显示可用的操作
// @Tags         文档批注
// @Produce      json
// @Param        id  path  string  true  "知识库ID"
// @Success      200  {object}  map[string]interface{}
// @Failure      400  {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes/config [get]
func (h *DocNoteHandler) GetDocNoteConfig(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))

	cfg, err := h.noteService.Config(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    cfg,
	})
}

// listDocNoteGapsRequest is the query for the knowledge-gap report.
type listDocNoteGapsRequest struct {
	Threshold int `json:"threshold" form:"threshold"`
}

// ListDocNoteGaps godoc
// @Summary      批注缺口报告
// @Description  聚合出「被多人独立指出的同一处问题」，区别于单条批注
// @Tags         文档批注
// @Produce      json
// @Param        id        path      string  true   "知识库ID"
// @Param        threshold query     int     false  "多少条批注算一个缺口，0 表示用知识库配置"
// @Success      200       {object}  map[string]interface{}
// @Failure      400       {object}  errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/doc-notes/gaps [get]
func (h *DocNoteHandler) ListDocNoteGaps(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))

	var req listDocNoteGapsRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		logger.Error(ctx, "Failed to bind doc note gaps query", err)
		c.Error(errors.NewBadRequestError("请求参数不合法").WithDetails(err.Error()))
		return
	}

	gaps, err := h.noteService.ListGaps(ctx, kbID, req.Threshold)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    gin.H{"gaps": gaps},
	})
}
