package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// DocNoteRepository persists annotations.
//
// Every query is tenant-scoped: a note is only ever visible to the
// workspace that owns the content it annotates.
type DocNoteRepository interface {
	// Create inserts a note and returns it with its assigned id.
	Create(ctx context.Context, note *types.DocNote) error
	// ListThreads returns the root notes of one target together with their
	// replies, oldest root first and oldest reply first within a thread.
	ListThreads(ctx context.Context, tenantID uint64, kbID string, targetType string, targetID string) ([]*types.DocNoteThread, error)
	// GetByID loads a single note.
	GetByID(ctx context.Context, tenantID uint64, id string) (*types.DocNote, error)
	// DeleteRoot removes a root note and every reply under it.
	//
	// Deleting the whole thread in one statement is deliberate: leaving
	// replies behind would orphan them from any anchor.
	DeleteRoot(ctx context.Context, tenantID uint64, id string) (int64, error)
	// CountCreatedSince counts the notes a user created since a point in
	// time. Backs the write rate limit.
	CountCreatedSince(ctx context.Context, tenantID uint64, userID string, sinceUnix int64) (int64, error)
	// ListByKB returns the root notes of a whole knowledge base, newest
	// first. status may be empty to list every status. Backs the work
	// queue.
	ListByKB(ctx context.Context, tenantID uint64, kbID string, status string, limit int) ([]*types.DocNote, error)
	// ListOpenByTarget returns the still-open root notes of one target.
	// Backs the compilation pipeline's view of a page's annotations.
	ListOpenByTarget(
		ctx context.Context,
		tenantID uint64,
		kbID string,
		targetType string,
		targetID string,
		limit int,
	) ([]*types.DocNote, error)
	// SetStatus moves a note through its lifecycle.
	SetStatus(ctx context.Context, tenantID uint64, id string, status string, resolvedBy string) error
	// SetPromoted records the outcome of promoting a note into the corpus.
	SetPromoted(ctx context.Context, tenantID uint64, id string, knowledgeID string, targetSlug string) error
	// SetAnchor re-points a note at a different block after the annotated
	// text was rewritten.
	SetAnchor(ctx context.Context, tenantID uint64, id string, blockID string, reanchoredFrom string) error
	// CountOpenByKB counts the notes of a knowledge base that are still
	// open. Backs the work queue's header badge.
	CountOpenByKB(ctx context.Context, tenantID uint64, kbID string) (int64, error)
	// ListPromotedByKnowledge returns the annotations that were promoted
	// into a given source document.
	ListPromotedByKnowledge(
		ctx context.Context,
		tenantID uint64,
		knowledgeID string,
	) ([]*types.DocNote, error)
	// ListPromotedBySlug returns the promoted annotations aimed at one
	// wiki page.
	ListPromotedBySlug(
		ctx context.Context,
		tenantID uint64,
		kbID string,
		slug string,
		limit int,
	) ([]*types.DocNote, error)
	// SetAnchorText refreshes the snapshot of the block a note points at.
	SetAnchorText(ctx context.Context, tenantID uint64, id string, anchorText string) error
	// SetApplied records that a note was applied to its source document.
	SetApplied(
		ctx context.Context,
		tenantID uint64,
		id string,
		appliedAt time.Time,
		appliedBlockID string,
	) error
	// ListOpenByTargetForReanchor returns the notes of one target that
	// still need a position.
	ListOpenByTargetForReanchor(
		ctx context.Context,
		tenantID uint64,
		kbID string,
		targetType string,
		targetID string,
		limit int,
	) ([]*types.DocNote, error)
	// CountPromotedSince counts the annotations a user promoted since a
	// point in time. Backs the promotion rate limit.
	CountPromotedSince(
		ctx context.Context,
		tenantID uint64,
		userID string,
		sinceUnix int64,
	) (int64, error)
}

// DocNoteService is the business API for annotations.
type DocNoteService interface {
	// ListThreads returns the annotation threads of one target.
	ListThreads(ctx context.Context, kbID string, targetType string, targetID string) ([]*types.DocNoteThread, error)
	// CreateNote records a new root note.
	CreateNote(ctx context.Context, kbID string, input *types.DocNoteInput) (*types.DocNote, error)
	// ReplyToNote records a reply under an existing root note.
	ReplyToNote(ctx context.Context, kbID string, rootID string, content string) (*types.DocNote, error)
	// DeleteNote removes a root note and its replies. Only the author may
	// delete their own note.
	DeleteNote(ctx context.Context, kbID string, id string) error
	// ListKBNotes returns the annotation work queue of a knowledge base.
	ListKBNotes(ctx context.Context, kbID string, status string, limit int) ([]*types.DocNote, error)
	// UpdateNoteStatus closes or re-opens a note.
	UpdateNoteStatus(ctx context.Context, kbID string, id string, status string) (*types.DocNote, error)
	// PromoteNote turns an annotation into a source document and records
	// where it went.
	PromoteNote(ctx context.Context, kbID string, id string) (*types.DocNote, error)
	// Config returns the annotation switches of a knowledge base.
	Config(ctx context.Context, kbID string) (*types.DocNoteConfig, error)
	// ListGaps returns the places where several annotations independently
	// pointed at the same thing.
	ListGaps(ctx context.Context, kbID string, threshold int) ([]*types.DocNoteGap, error)
}
