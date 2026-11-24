package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterDocNoteRoutes registers the document annotation routes.
//
// Annotations are a discussion side-channel attached to a document, not
// document content: writing a note does not change the document, and the
// document's own content is governed by the KB write guards. So both read
// and write are gated at KBAccessRead (Viewer) — a member who can read a
// shared knowledge base can take part in the discussion about it.
//
// The write path is still safe:
//   - the handler requires an authenticated principal (the service rejects
//     an anonymous write with 401),
//   - every note is stored under the KB's owning tenant, so a note written
//     by a reader of a shared KB stays visible to every other reader,
//   - deletion is restricted to the note's own author.
//
// The target (which document the note belongs to) is addressed by
// target_type + target_id in the query or body rather than by a URL
// segment. That keeps one route family serving every carrier: a knowledge
// document today, a wiki page today, and a chat message later without a
// new URL space.
func RegisterDocNoteRoutes(r *gin.RouterGroup, noteHandler *handler.DocNoteHandler, g *rbacGuards) {
	if noteHandler == nil {
		return
	}
	docNotes := g.apiKeyGroup(r.Group("/knowledge-bases/:id/doc-notes"), apiKeyIngest(apiKeyFullAccess()))
	docNotesRead := docNotes.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		docNotesRead.GET("", g.Viewer(), g.KBAccessRead("id"), noteHandler.ListDocNotes)
		docNotes.POST("", g.Viewer(), g.KBAccessRead("id"), noteHandler.CreateDocNote)
		docNotes.POST("/:note_id/replies", g.Viewer(), g.KBAccessRead("id"), noteHandler.ReplyDocNote)
		docNotes.DELETE("/:note_id", g.Viewer(), g.KBAccessRead("id"), noteHandler.DeleteDocNote)

		// The work queue is a cross-page view: "what still needs
		// attention in this knowledge base". It reads the same rows the
		// per-target list reads, so it carries the same read guard.
		docNotesRead.GET("/queue", g.Viewer(), g.KBAccessRead("id"), noteHandler.ListKBDocNotes)
		// The switches decide which actions the UI offers, so the UI needs
		// to read them.
		docNotesRead.GET("/config", g.Viewer(), g.KBAccessRead("id"), noteHandler.GetDocNoteConfig)
		// 缺口报告：把「一堆批注」读成「几处系统性缺陷」。
		docNotesRead.GET("/gaps", g.Viewer(), g.KBAccessRead("id"), noteHandler.ListDocNoteGaps)

		// Closing a note is a reviewer's judgement, not a content change:
		// it keeps the discussion and stops it being work. Viewer-level
		// access is therefore enough.
		docNotes.PUT("/:note_id/status", g.Viewer(), g.KBAccessRead("id"), noteHandler.UpdateDocNoteStatus)

		// Promotion turns a note into shared knowledge, so it needs write
		// access — but whether it needs it is a per-knowledge-base switch
		// (PromoteRequireWrite), so the check lives in the service rather
		// than in a static route guard.
		docNotes.POST("/:note_id/promote", g.Viewer(), g.KBAccessRead("id"), noteHandler.PromoteDocNote)
	}
}
