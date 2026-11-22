package interfaces

import (
	"context"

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
}

// DocNoteService is the business API for annotations.
type DocNoteService interface {
	// ListThreads returns the annotation threads of one target.
	ListThreads(ctx context.Context, kbID string, targetType string, targetID string) ([]*types.DocNoteThread, error)
	// CreateNote records a new root note.
	CreateNote(
		ctx context.Context,
		kbID string,
		targetType string,
		targetID string,
		blockID string,
		quote string,
		startOffset int,
		endOffset int,
		content string,
	) (*types.DocNote, error)
	// ReplyToNote records a reply under an existing root note.
	ReplyToNote(ctx context.Context, kbID string, rootID string, content string) (*types.DocNote, error)
	// DeleteNote removes a root note and its replies. Only the author may
	// delete their own note.
	DeleteNote(ctx context.Context, kbID string, id string) error
}
