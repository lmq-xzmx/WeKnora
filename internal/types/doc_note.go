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
	// Kind of annotation (see DocNoteKind*). A remark, a correction, a
	// fact, or a question. The kind decides whether the note may be
	// promoted into the corpus: only corrections and facts carry an
	// assertion, so only they can become knowledge.
	Kind string `json:"kind" gorm:"type:varchar(16);not null;default:'comment';index"`
	// Lifecycle state (see DocNoteStatus*). Open by default; a note
	// becomes promoted / resolved / stale as it is dealt with.
	Status string `json:"status" gorm:"type:varchar(16);not null;default:'open';index"`
	// AnchorText is a snapshot of the annotated block's plain text at the
	// moment the note was written.
	//
	// The BlockID is a hash and cannot be matched back to text. When the
	// passage is rewritten the hash changes and the note would silently
	// lose its subject. Keeping the text lets the system re-attach the
	// note to the rewritten block by similarity, and lets it tell the
	// user "the paragraph you commented on was changed" instead of
	// silently dropping the comment.
	AnchorText string `json:"anchor_text" gorm:"type:text;not null;default:''"`
	// PromotedKnowledgeID is the knowledge id of the source document this
	// note was promoted into. Empty until promoted.
	PromotedKnowledgeID string `json:"promoted_knowledge_id" gorm:"type:varchar(36);not null;default:'';index"`
	// PromotedTargetSlug is the wiki page slug the promotion was aimed
	// at. Empty for notes on plain documents.
	PromotedTargetSlug string `json:"promoted_target_slug" gorm:"type:varchar(255);not null;default:''"`
	// ReanchoredFrom records the block id the note used to point at, when
	// re-anchoring moved it to a different block. Empty when the note has
	// never moved.
	ReanchoredFrom string `json:"reanchored_from" gorm:"type:varchar(64);not null;default:''"`
	// ResolvedBy / ResolvedAt record who closed the note and when.
	ResolvedBy string `json:"resolved_by" gorm:"type:varchar(64);not null;default:''"`
	ResolvedAt *time.Time `json:"resolved_at"`
	// AppliedAt records when this note was written into the source
	// document as a revision. Empty for notes that were never applied.
	AppliedAt *time.Time `json:"applied_at"`
	// AppliedBlockID is the block the revision landed on, so the note can
	// be found again after the source has been rewritten.
	AppliedBlockID string `json:"applied_block_id" gorm:"type:varchar(64);not null;default:''"`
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

// DocNoteInput carries the fields of a newly written annotation.
//
// A struct rather than a long parameter list: the set grew when kind and
// the anchor-text snapshot were added, and a dozen positional strings is
// the kind of signature that gets its arguments transposed without any
// compiler help.
type DocNoteInput struct {
	// Kind of annotation (see DocNoteKind*). Empty means a plain comment.
	Kind string `json:"kind"`
	// TargetType and TargetID identify the annotated content.
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	// BlockID is the content hash of the annotated block.
	BlockID string `json:"block_id"`
	// Quote is the excerpt of the selected text.
	Quote string `json:"quote"`
	// AnchorText is the plain text of the whole annotated block.
	//
	// It is what makes re-anchoring possible: the block id is a hash and
	// cannot be turned back into text, so without a snapshot a note whose
	// block was rewritten would silently stop pointing at anything.
	AnchorText string `json:"anchor_text"`
	// StartOffset / EndOffset locate the selection inside the block.
	StartOffset int `json:"start_offset"`
	EndOffset   int `json:"end_offset"`
	// Content is the annotation body.
	Content string `json:"content"`
}

// DocNoteGap 是一处被多人独立指出的问题。
//
// 一条批注是边缘情况：可能是某个人对某段文字的个人偏好。三个人各自
// 在同一处留下批注，是另一回事——那说明语料本身在那里有缺陷，而且
// 缺陷让不止一个人察觉到了。
//
// 把这类信号从「一堆批注」里挑出来，是让批注从讨论变成洞察的关键。
type DocNoteGap struct {
	// TargetType / TargetID 指出问题出在哪个内容的哪个对象上。
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	// BlockID 是被指出问题的那个块；没有锚点时为空。
	BlockID string `json:"block_id"`
	// Quote 是被指出问题的原文摘录。
	Quote string `json:"quote"`
	// Count 是有多少条独立批注指向这里。
	Count int `json:"count"`
	// Kinds 是这些批注的种类分布。
	Kinds map[string]int `json:"kinds"`
	// Notes 是这些批注本身，最早的在前。
	Notes []*DocNote `json:"notes"`
}
