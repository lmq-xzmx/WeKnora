package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// This file holds the storage for the P1-5 publication gate's "pending
// version" rows: page content that the pipeline generated but that no
// reader may see until a human approves it.

// wikiPendingPageVersionRepository stores pending page versions.
type wikiPendingPageVersionRepository struct {
	db *gorm.DB
}

// NewWikiPendingPageVersionRepository builds the pending-version repository.
func NewWikiPendingPageVersionRepository(db *gorm.DB) interfaces.WikiPendingPageVersionRepository {
	return &wikiPendingPageVersionRepository{db: db}
}

// Stage stores a generated version as pending.
//
// One page has at most one pending version: a newer generation supersedes the
// older pending row instead of piling up. Otherwise repeated ingests would
// bury the review list under several versions of the same page, and the
// reviewer would have to work out which one is current.
func (r *wikiPendingPageVersionRepository) Stage(
	ctx context.Context, pending *types.WikiPendingPageVersion,
) (*types.WikiPendingPageVersion, error) {
	if pending == nil {
		return nil, errors.New("pending version must not be nil")
	}
	if pending.KnowledgeBaseID == "" || pending.Slug == "" {
		return nil, errors.New("knowledge base id and slug must not be empty")
	}
	if pending.ID == "" {
		pending.ID = newLintFindingID()
	}
	if pending.Status == "" {
		pending.Status = types.WikiPendingVersionPending
	}
	now := time.Now()
	pending.CreatedAt = now
	pending.UpdatedAt = now

	// The newest generation replaces the pending row that was waiting for the
	// same page.
	//
	// Done as update-then-insert rather than ON CONFLICT ... WHERE: the
	// conflict target is a **partial** unique index (one pending row per
	// slug), and ON CONFLICT with a WHERE clause only works when that exact
	// index exists. On a database that never ran the migration (Lite mode
	// creates tables by AutoMigrate, without the index) it fails outright —
	// "there is no unique or exclusion constraint matching the ON CONFLICT
	// specification". Update-then-insert works everywhere.
	assignments := map[string]any{
		"page_id":      pending.PageID,
		"base_version": pending.BaseVersion,
		"title":        pending.Title,
		"content":      pending.Content,
		"summary":      pending.Summary,
		"page_type":    pending.PageType,
		"source_refs":  pending.SourceRefs,
		"chunk_refs":   pending.ChunkRefs,
		"note":         pending.Note,
		"updated_at":   now,
	}

	updated := r.db.WithContext(ctx).Model(&types.WikiPendingPageVersion{}).
		Where("knowledge_base_id = ? AND slug = ? AND status = ?",
			pending.KnowledgeBaseID, pending.Slug, types.WikiPendingVersionPending).
		Updates(assignments)
	if updated.Error != nil {
		return nil, fmt.Errorf("stage pending page version for %s: %w", pending.Slug, updated.Error)
	}
	if updated.RowsAffected > 0 {
		var row types.WikiPendingPageVersion
		if err := r.db.WithContext(ctx).
			Where("knowledge_base_id = ? AND slug = ? AND status = ?",
				pending.KnowledgeBaseID, pending.Slug, types.WikiPendingVersionPending).
			First(&row).Error; err == nil {
			return &row, nil
		}
	}

	if err := r.db.WithContext(ctx).Create(pending).Error; err != nil {
		// A concurrent staging of the same page won the race: the partial
		// unique index rejects the second insert. Retry as an update.
		if updated := r.db.WithContext(ctx).Model(&types.WikiPendingPageVersion{}).
			Where("knowledge_base_id = ? AND slug = ? AND status = ?",
				pending.KnowledgeBaseID, pending.Slug, types.WikiPendingVersionPending).
			Updates(assignments); updated.Error == nil && updated.RowsAffected > 0 {
			return pending, nil
		}
		return nil, fmt.Errorf("stage pending page version for %s: %w", pending.Slug, err)
	}
	return pending, nil
}

// List returns the pending versions of a KB, newest first.
func (r *wikiPendingPageVersionRepository) List(
	ctx context.Context, kbID string, status string, limit int,
) ([]*types.WikiPendingPageVersion, error) {
	if kbID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	q := r.db.WithContext(ctx).Model(&types.WikiPendingPageVersion{}).
		Where("knowledge_base_id = ?", kbID)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var rows []*types.WikiPendingPageVersion
	if err := q.Order("updated_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list pending page versions for %s: %w", kbID, err)
	}
	return rows, nil
}

// Get returns one pending version of a KB.
func (r *wikiPendingPageVersionRepository) Get(
	ctx context.Context, kbID string, id string,
) (*types.WikiPendingPageVersion, error) {
	if kbID == "" || id == "" {
		return nil, errors.New("knowledge base id and version id must not be empty")
	}
	var row types.WikiPendingPageVersion
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND id = ?", kbID, id).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWikiPendingVersionNotFound
		}
		return nil, fmt.Errorf("get pending page version %s: %w", id, err)
	}
	return &row, nil
}

// MarkStatus closes a pending version (approved / rejected).
func (r *wikiPendingPageVersionRepository) MarkStatus(
	ctx context.Context, kbID string, id string, status string,
) error {
	if kbID == "" || id == "" {
		return errors.New("knowledge base id and version id must not be empty")
	}
	res := r.db.WithContext(ctx).Model(&types.WikiPendingPageVersion{}).
		Where("knowledge_base_id = ? AND id = ? AND status = ?", kbID, id, types.WikiPendingVersionPending).
		Update("status", status)
	if res.Error != nil {
		return fmt.Errorf("mark pending page version %s: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrWikiPendingVersionNotFound
	}
	return nil
}

// CountPending counts the versions waiting for review in a KB.
func (r *wikiPendingPageVersionRepository) CountPending(
	ctx context.Context, kbID string,
) (int64, error) {
	if kbID == "" {
		return 0, nil
	}
	var count int64
	if err := r.db.WithContext(ctx).Model(&types.WikiPendingPageVersion{}).
		Where("knowledge_base_id = ? AND status = ?", kbID, types.WikiPendingVersionPending).
		Count(&count).Error; err != nil {
		return 0, fmt.Errorf("count pending page versions for %s: %w", kbID, err)
	}
	return count, nil
}
