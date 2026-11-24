package repository

import (
	"context"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// docNoteRepository persists annotations in the doc_notes table.
type docNoteRepository struct {
	db *gorm.DB
}

// NewDocNoteRepository constructs the production annotation repository
// backed by the shared GORM connection.
func NewDocNoteRepository(db *gorm.DB) interfaces.DocNoteRepository {
	return &docNoteRepository{db: db}
}

// Create inserts a single note.
func (r *docNoteRepository) Create(ctx context.Context, note *types.DocNote) error {
	return r.db.WithContext(ctx).Create(note).Error
}

// ListThreads returns the root notes of a target with their replies.
//
// Roots and replies are fetched in one round trip and stitched in memory:
// the thread shape is small (a handful of replies per root), so a second
// query per root would be a query amplification for no benefit.
func (r *docNoteRepository) ListThreads(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	targetType string,
	targetID string,
) ([]*types.DocNoteThread, error) {
	var all []*types.DocNote
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND target_type = ? AND target_id = ?",
			tenantID, kbID, targetType, targetID).
		Order("created_at ASC, id ASC").
		Find(&all).Error; err != nil {
		return nil, err
	}

	threads := make([]*types.DocNoteThread, 0, len(all))
	byID := make(map[string]*types.DocNoteThread, len(all))
	for _, n := range all {
		if n.ParentID == "" {
			thread := &types.DocNoteThread{DocNote: *n, Replies: []*types.DocNote{}}
			threads = append(threads, thread)
			byID[n.ID] = thread
		}
	}
	for _, n := range all {
		if n.ParentID == "" {
			continue
		}
		thread, ok := byID[n.ParentID]
		if !ok {
			// A reply whose root is not visible (root deleted, or the
			// caller can only see part of the thread) is dropped rather
			// than surfaced as an orphan.
			continue
		}
		thread.Replies = append(thread.Replies, n)
	}
	return threads, nil
}

// GetByID loads a single note within the tenant.
func (r *docNoteRepository) GetByID(ctx context.Context, tenantID uint64, id string) (*types.DocNote, error) {
	var note types.DocNote
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&note).Error; err != nil {
		return nil, err
	}
	return &note, nil
}

// DeleteRoot removes a root note together with its replies.
//
// The replies are deleted by a single statement on parent_id. Both
// statements are tenant-scoped so a note from another workspace can never
// be touched.
func (r *docNoteRepository) DeleteRoot(ctx context.Context, tenantID uint64, id string) (int64, error) {
	var deleted int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("tenant_id = ? AND parent_id = ?", tenantID, id).Delete(&types.DocNote{})
		if res.Error != nil {
			return res.Error
		}
		res = tx.Where("tenant_id = ? AND id = ? AND parent_id = ''", tenantID, id).Delete(&types.DocNote{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// CountCreatedSince counts the notes a user created since a point in time.
func (r *docNoteRepository) CountCreatedSince(
	ctx context.Context,
	tenantID uint64,
	userID string,
	sinceUnix int64,
) (int64, error) {
	var count int64
	since := time.Unix(sinceUnix, 0)
	if err := r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND user_id = ? AND created_at >= ?", tenantID, userID, since).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// ListByKB returns the root notes of a whole knowledge base.
//
// This backs the work queue ("which pages still have open annotations"),
// which is inherently cross-page. status may be empty to list every
// status. Replies are excluded: the queue shows threads, and a reply
// without its root has no anchor to show.
//
// The limit is applied in SQL rather than in Go so a knowledge base with a
// huge annotation history cannot pull an unbounded result set into memory.
func (r *docNoteRepository) ListByKB(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	status string,
	limit int,
) ([]*types.DocNote, error) {
	if limit <= 0 {
		limit = 200
	}
	q := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND parent_id = ''", tenantID, kbID)
	if strings.TrimSpace(status) != "" {
		q = q.Where("status = ?", strings.TrimSpace(status))
	}
	var notes []*types.DocNote
	if err := q.Order("created_at DESC, id DESC").Limit(limit).Find(&notes).Error; err != nil {
		return nil, err
	}
	return notes, nil
}

// ListOpenByTarget returns the root notes of one target that are still
// waiting to be dealt with.
//
// It exists separately from ListThreads because the compilation pipeline
// needs the open notes of a single page and nothing else — it must not see
// resolved notes, and it must not pay for replies it will not use.
func (r *docNoteRepository) ListOpenByTarget(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	targetType string,
	targetID string,
	limit int,
) ([]*types.DocNote, error) {
	if limit <= 0 {
		limit = 50
	}
	var notes []*types.DocNote
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND target_type = ? AND target_id = ?"+
			" AND parent_id = '' AND status IN ?",
			tenantID, kbID, targetType, targetID,
			[]string{types.DocNoteStatusOpen, types.DocNoteStatusStale, types.DocNoteStatusPromoted}).
		Order("created_at ASC, id ASC").
		Limit(limit).
		Find(&notes).Error; err != nil {
		return nil, err
	}
	return notes, nil
}

// SetStatus moves a note through its lifecycle.
//
// resolvedAt is set only when the note actually reaches a closed state,
// and cleared when it leaves one, so "resolved_at" always means "closed at
// this moment".
func (r *docNoteRepository) SetStatus(
	ctx context.Context,
	tenantID uint64,
	id string,
	status string,
	resolvedBy string,
) error {
	updates := map[string]any{
		"status":      status,
		"resolved_by": resolvedBy,
	}
	switch status {
	case types.DocNoteStatusResolved:
		now := time.Now()
		updates["resolved_at"] = now
	default:
		updates["resolved_at"] = nil
	}
	return r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(updates).Error
}

// SetPromoted records the outcome of promoting a note into the corpus.
func (r *docNoteRepository) SetPromoted(
	ctx context.Context,
	tenantID uint64,
	id string,
	knowledgeID string,
	targetSlug string,
) error {
	return r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(map[string]any{
			"promoted_knowledge_id": knowledgeID,
			"promoted_target_slug":  targetSlug,
			"status":                types.DocNoteStatusPromoted,
		}).Error
}

// SetAnchor re-points a note at a different block.
//
// reanchoredFrom keeps the previous id so the UI can tell the user that
// their note moved rather than silently changing which text it is about.
func (r *docNoteRepository) SetAnchor(
	ctx context.Context,
	tenantID uint64,
	id string,
	blockID string,
	reanchoredFrom string,
) error {
	return r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(map[string]any{
			"block_id":         blockID,
			"reanchored_from":  reanchoredFrom,
		}).Error
}

// CountOpenByKB counts the notes of a knowledge base that are still open.
// Backs the "N unresolved annotations" badge in the work queue header.
func (r *docNoteRepository) CountOpenByKB(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND parent_id = ''"+
			" AND status IN ?",
			tenantID, kbID,
			[]string{types.DocNoteStatusOpen, types.DocNoteStatusStale}).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}


// ListPromotedByKnowledge returns the annotations that were promoted into
// a given source document.
//
// The compilation pipeline asks this question once per ingested document:
// "did a human point any annotation at this document, and at which pages?"
// The answer is what turns a promoted annotation into a directed page
// update, instead of hoping the citation pass happens to attribute the
// chunk to the right page.
func (r *docNoteRepository) ListPromotedByKnowledge(
	ctx context.Context,
	tenantID uint64,
	knowledgeID string,
) ([]*types.DocNote, error) {
	if strings.TrimSpace(knowledgeID) == "" {
		return nil, nil
	}
	var notes []*types.DocNote
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND promoted_knowledge_id = ? AND parent_id = ''", tenantID, knowledgeID).
		Order("created_at ASC, id ASC").
		Find(&notes).Error; err != nil {
		return nil, err
	}
	return notes, nil
}

// ListPromotedBySlug returns the promoted annotations aimed at one wiki
// page.
//
// The reduce phase asks this once per page it is about to rewrite, to
// learn what the humans said should change. Only promoted notes are
// returned: a note that was never promoted is discussion, and mixing
// discussion into the compiler's instructions would let every "is this
// right?" turn into an instruction to change the text.
func (r *docNoteRepository) ListPromotedBySlug(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	slug string,
	limit int,
) ([]*types.DocNote, error) {
	if strings.TrimSpace(slug) == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = types.DocNoteDefaultInjectionMaxPerPage
	}
	var notes []*types.DocNote
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND promoted_target_slug = ?"+
			" AND parent_id = '' AND status IN ?",
			tenantID, kbID, slug,
			[]string{types.DocNoteStatusPromoted, types.DocNoteStatusOpen}).
		Order("created_at ASC, id ASC").
		Limit(limit).
		Find(&notes).Error; err != nil {
		return nil, err
	}
	return notes, nil
}

// CountPromotedSince counts the annotations a user promoted since a point
// in time. Backs the promotion rate limit.
//
// Promotion is limited separately from ordinary writing because it does
// more than store a row: it creates a source document and can trigger a
// compilation, so it spends money.
func (r *docNoteRepository) CountPromotedSince(
	ctx context.Context,
	tenantID uint64,
	userID string,
	sinceUnix int64,
) (int64, error) {
	var count int64
	since := time.Unix(sinceUnix, 0)
	if err := r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND user_id = ? AND promoted_knowledge_id <> '' AND updated_at >= ?",
			tenantID, userID, since).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// SetAnchorText refreshes the snapshot of the block a note points at.
//
// The block id is deliberately left alone: it is a hash of the block's
// text, and the backend's notion of a "block" (a Markdown paragraph) is
// not the frontend's notion of a block (a DOM node). Recomputing the id
// here would produce an id the frontend can never match. The frontend
// resolves the final position by falling back to this snapshot.
//
// A note whose snapshot changed has effectively moved: it now describes
// the rewritten paragraph rather than the one that used to be there.
func (r *docNoteRepository) SetAnchorText(
	ctx context.Context,
	tenantID uint64,
	id string,
	anchorText string,
) error {
	return r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Update("anchor_text", anchorText).Error
}

// SetApplied records that a note was applied to its source document.
//
// AppliedAt is when the revision was written into the source text;
// AppliedBlockID is the block it landed on, so the note can later be
// found again even after the source has been rewritten.
func (r *docNoteRepository) SetApplied(
	ctx context.Context,
	tenantID uint64,
	id string,
	appliedAt time.Time,
	appliedBlockID string,
) error {
	return r.db.WithContext(ctx).
		Model(&types.DocNote{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(map[string]any{
			"applied_at":       appliedAt,
			"applied_block_id": appliedBlockID,
		}).Error
}

// ListOpenByTargetForReanchor returns the notes of one target that still
// need a position.
//
// Only open and stale notes are returned: a resolved note is finished
// business, and re-anchoring it would resurrect a discussion that
// somebody deliberately closed.
func (r *docNoteRepository) ListOpenByTargetForReanchor(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	targetType string,
	targetID string,
	limit int,
) ([]*types.DocNote, error) {
	if limit <= 0 {
		limit = 100
	}
	var notes []*types.DocNote
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND target_type = ? AND target_id = ?"+
			" AND parent_id = '' AND status IN ?",
			tenantID, kbID, targetType, targetID,
			[]string{types.DocNoteStatusOpen, types.DocNoteStatusStale}).
		Order("created_at ASC, id ASC").
		Limit(limit).
		Find(&notes).Error; err != nil {
		return nil, err
	}
	return notes, nil
}
