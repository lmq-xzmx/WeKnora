package repository

import (
	"context"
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
