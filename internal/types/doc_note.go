package types

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DocNoteTargetType enumerates the kinds of content a note can be anchored
// to.
//
// The vocabulary is deliberately open (a plain string column, not an enum)
// so a new carrier — a chat message, an artifact, a wiki page — can be
// introduced without a schema migration. What each carrier must guarantee
// is the contract below; anything that can produce a stable per-block
// anchor id satisfies it.
const (
	// DocNoteTargetKnowledge anchors notes to a knowledge base document.
	DocNoteTargetKnowledge = "knowledge"
	// DocNoteTargetWikiPage anchors notes to a wiki page.
	DocNoteTargetWikiPage = "wiki_page"
)

// DocNote is one annotation attached to a block of a document.
//
// Anchoring model
// ---------------
// A note points at a *block* (paragraph, list item, heading, table) rather
// than at a byte range in the source text. The block is identified by
// BlockID — a hash of the block's normalized text.
//
// Why not a block index
// ---------------------
// WeKnora documents are editable: a paragraph can be inserted in the middle
// at any time. A positional anchor ("paragraph 12") silently re-points at
// whatever paragraph now occupies slot 12, so the note ends up attached to
// text its author never read. A content-derived id does not have that
// failure mode: inserting a paragraph does not change the id of any other
// paragraph, because their text did not change.
//
// StartOffset / EndOffset are kept as a secondary hint for highlighting the
// exact selected range inside the block. They are advisory only — when the
// block text has changed, the offsets may no longer be meaningful and the
// UI falls back to highlighting the whole block.
//
// Threading
// ---------
// Notes form threads through ParentID: an empty ParentID marks a root
// note, a non-empty one marks a reply to that note. Replies carry the same
// anchor as their root (copied at write time) so a thread always renders as
// one unit next to its block.
//
// Identity
// --------
// The author is the JWT principal (UserID) plus a display name snapshot
// (UserName). The snapshot is denormalized on purpose: a note must keep
// reading the way it was written even after the author renames their
// account or leaves the tenant.
type DocNote struct {
	// Unique identifier of the note (UUID)
	ID string `json:"id" gorm:"type:varchar(36);primaryKey"`
	// Workspace that owns the note.
	TenantID uint64 `json:"tenant_id" gorm:"index"`
	// Knowledge base the annotated content belongs to. Empty for carriers
	// that are not knowledge-base scoped.
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);index"`
	// Kind of content this note is anchored to (see DocNoteTarget*).
	TargetType string `json:"target_type" gorm:"type:varchar(32);not null"`
	// Identifier of the annotated content within its kind.
	TargetID string `json:"target_id" gorm:"type:varchar(128);not null;index"`
	// Stable content-derived id of the annotated block.
	BlockID string `json:"block_id" gorm:"type:varchar(64);not null;default:''"`
	// Excerpt of the annotated text, for display in the note list.
	Quote string `json:"quote" gorm:"type:text;not null;default:''"`
	// Character offsets of the selection inside the block. Advisory.
	StartOffset int `json:"start_offset" gorm:"not null;default:0"`
	EndOffset   int `json:"end_offset" gorm:"not null;default:0"`
	// The note body.
	Content string `json:"content" gorm:"type:text;not null"`
	// Thread root. Empty means this note is a root note.
	ParentID string `json:"parent_id" gorm:"type:varchar(36);not null;default:'';index"`
	// Author's user id (JWT principal).
	UserID string `json:"user_id" gorm:"type:varchar(64);not null;default:''"`
	// Author's display name at write time.
	UserName string `json:"user_name" gorm:"type:varchar(100);not null;default:''"`
	// Creation time
	CreatedAt time.Time `json:"created_at"`
	// Last update time
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName overrides the default table name.
func (DocNote) TableName() string {
	return "doc_notes"
}

// BeforeCreate assigns a UUID when the caller did not supply one.
func (n *DocNote) BeforeCreate(_ *gorm.DB) error {
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	return nil
}

// DocNoteThread is a root note with its replies attached.
//
// The API returns threads rather than a flat list because the UI renders
// them as one unit: the root carries the anchor, the replies carry the
// discussion.
type DocNoteThread struct {
	DocNote
	// Replies to this root note, oldest first.
	Replies []*DocNote `json:"replies"`
}
