package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
)

// This file is the conflict-register side of the wiki (P2-2).
//
// The register is wiki_page_issues: one row per unresolved disagreement
// about a page. Before this file it was write-only in practice — the agent
// could flag an issue, but nothing could answer "which conflicts are open
// on this page?" efficiently, and nothing could record who is supposed to
// be believed. That is what the two methods below add.

// FindPendingIssue returns the open issue of (kb, slug, issueType), if any.
//
// It is the idempotency key of the register: the agent's flag tool can be
// run repeatedly over the same page, and each run must not pile up a new
// row for a disagreement that is already on record. The existing row is
// refreshed instead (description, priority, timestamps).
func (r *wikiPageRepository) FindPendingIssue(
	ctx context.Context, kbID string, slug string, issueType string,
) (*types.WikiPageIssue, error) {
	if kbID == "" || slug == "" || issueType == "" {
		return nil, nil
	}
	var issue types.WikiPageIssue
	err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND slug = ? AND issue_type = ? AND status = ?",
			kbID, slug, issueType, "pending").
		Order("created_at ASC").
		First(&issue).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("find pending wiki issue: %w", err)
	}
	return &issue, nil
}

// UpdateIssueAdjudication updates the resolution state of an issue.
//
// `status`, `priority` and `note` are optional: a caller may only close an
// issue, only rank it, or only record why one side won. Passing a nil
// pointer leaves that field untouched.
//
// Scoped to the knowledge base: issue IDs are handed out to readers, so an
// ID alone must never reach another KB's register.
func (r *wikiPageRepository) UpdateIssueAdjudication(
	ctx context.Context,
	kbID string,
	issueID string,
	status *string,
	priority *int,
	note *string,
) error {
	updates := map[string]any{}
	if status != nil {
		updates["status"] = *status
	}
	if priority != nil {
		updates["authority_priority"] = *priority
	}
	if note != nil {
		updates["authority_note"] = *note
	}
	if len(updates) == 0 {
		return nil
	}
	updates["updated_at"] = time.Now().UTC()

	res := r.db.WithContext(ctx).Model(&types.WikiPageIssue{}).
		Where("id = ? AND knowledge_base_id = ?", issueID, kbID).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWikiIssueNotFound
	}
	return nil
}
