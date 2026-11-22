package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// wikiLintFindingRepository implements the WikiLintFindingRepository
// interface against the wiki_lint_findings table (migration 000117).
type wikiLintFindingRepository struct {
	db *gorm.DB
}

// NewWikiLintFindingRepository creates a new lint findings repository.
func NewWikiLintFindingRepository(db *gorm.DB) interfaces.WikiLintFindingRepository {
	return &wikiLintFindingRepository{db: db}
}

// UpsertFindings writes the findings detected by one lint pass.
//
// Idempotency is by fingerprint, enforced by the partial unique index
// (knowledge_base_id, fingerprint) WHERE status='open'. Two lint runs
// that detect the same problem must not pile up rows, and a finding
// that has been closed (resolved) and then reappears must be REOPENED
// rather than rejected by the index — which is why the upsert looks at
// the open row first and flips its status back to open.
//
// The insert path relies on ON CONFLICT DO NOTHING rather than DO
// UPDATE: a concurrent lint pass on the same KB may have inserted the
// same fingerprint between our SELECT and our INSERT. Doing nothing is
// correct there — the other pass wrote the same finding — while DO
// UPDATE would fail the whole batch on the unique violation.
func (r *wikiLintFindingRepository) UpsertFindings(
	ctx context.Context, findings []*types.WikiLintFinding,
) (inserted int, refreshed int, err error) {
	if len(findings) == 0 {
		return 0, 0, nil
	}

	db := r.db.WithContext(ctx)
	now := time.Now()

	for _, f := range findings {
		if f == nil || f.Fingerprint == "" {
			continue
		}
		if f.Status == "" {
			f.Status = types.WikiLintFindingOpen
		}
		if f.FirstSeenAt.IsZero() {
			f.FirstSeenAt = now
		}
		f.LastSeenAt = now

		// Refresh path: the finding is already open for this KB.
		res := db.Model(&types.WikiLintFinding{}).
			Where("knowledge_base_id = ? AND fingerprint = ? AND status = ?",
				f.KnowledgeBaseID, f.Fingerprint, types.WikiLintFindingOpen).
			Updates(map[string]interface{}{
				"last_seen_at": now,
				"description":  f.Description,
				"severity":     f.Severity,
				"auto_fixable": f.AutoFixable,
				"target_slug":  f.TargetSlug,
				"page_id":      f.PageID,
				"updated_at":   now,
			})
		if res.Error != nil {
			return inserted, refreshed, fmt.Errorf("refresh lint finding %s: %w", f.Fingerprint, res.Error)
		}
		if res.RowsAffected > 0 {
			refreshed++
			continue
		}

		// Ignored path: a human said "don't touch this one". The finding
		// is still being detected every run, so the row has to be
		// refreshed (the description may have changed) — but it must stay
		// ignored, or the human's decision is undone.
		//
		// This path exists because the unique index covers open AND
		// ignored rows: without it, the insert below would find no
		// conflict (the index used to cover open only) and would create a
		// SECOND row for the same finding, back in 'open' — the ignore
		// would silently expire on the next lint run, and the finding
		// would go back into the ingest backfill prompts.
		ignored := db.Model(&types.WikiLintFinding{}).
			Where("knowledge_base_id = ? AND fingerprint = ? AND status = ?",
				f.KnowledgeBaseID, f.Fingerprint, types.WikiLintFindingIgnored).
			Updates(map[string]interface{}{
				"last_seen_at": now,
				"description":  f.Description,
				"severity":     f.Severity,
				"auto_fixable": f.AutoFixable,
				"target_slug":  f.TargetSlug,
				"page_id":      f.PageID,
				"updated_at":   now,
			})
		if ignored.Error != nil {
			return inserted, refreshed, fmt.Errorf("refresh ignored lint finding %s: %w", f.Fingerprint, ignored.Error)
		}
		if ignored.RowsAffected > 0 {
			refreshed++
			continue
		}

		// Reopen path: a previously resolved finding for the same
		// fingerprint is showing up again. The partial unique index only
		// covers open rows, so re-opening the old row is legal — and
		// preferable to inserting a second row, so the ledger keeps one
		// continuous history per finding.
		reopen := db.Model(&types.WikiLintFinding{}).
			Where("knowledge_base_id = ? AND fingerprint = ? AND status = ?",
				f.KnowledgeBaseID, f.Fingerprint, types.WikiLintFindingResolved).
			Updates(map[string]interface{}{
				"status":       types.WikiLintFindingOpen,
				"resolved_at":  nil,
				"last_seen_at": now,
				"description":  f.Description,
				"severity":     f.Severity,
				"auto_fixable": f.AutoFixable,
				"target_slug":  f.TargetSlug,
				"page_id":      f.PageID,
				"updated_at":   now,
			})
		if reopen.Error != nil {
			return inserted, refreshed, fmt.Errorf("reopen lint finding %s: %w", f.Fingerprint, reopen.Error)
		}
		if reopen.RowsAffected > 0 {
			refreshed++
			continue
		}

		// Insert path.
		row := *f
		if row.ID == "" {
			row.ID = newLintFindingID()
		}
		row.CreatedAt = now
		row.UpdatedAt = now
		if row.ResolvedAt != nil {
			row.ResolvedAt = nil
		}
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&row).Error; err != nil {
			return inserted, refreshed, fmt.Errorf("insert lint finding %s: %w", f.Fingerprint, err)
		}
		inserted++
	}

	return inserted, refreshed, nil
}

// ResolveMissing closes every open finding of the KB that the latest
// lint pass did not see.
//
// keepFingerprints is the complete set of fingerprints the pass just
// detected. Everything still marked open but absent from that set has
// stopped being a problem (the page was fixed, the link was repaired,
// the source document came back) and is closed.
//
// Findings a human marked 'ignored' are left untouched: an explicit
// human decision outranks a lint pass, and silently reopening or
// closing them would undo the human's call without telling anyone.
func (r *wikiLintFindingRepository) ResolveMissing(
	ctx context.Context, kbID string, checkedTypes []string, keepFingerprints []string, now time.Time,
) (int, error) {
	q := r.db.WithContext(ctx).Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ? AND status = ?", kbID, types.WikiLintFindingOpen)
	// Only the issue types this pass actually evaluated may be closed.
	// A shallow pass (no missing_cross_ref) must not close the
	// cross-reference findings it never looked at — that would silently
	// forget real problems.
	if len(checkedTypes) > 0 {
		q = q.Where("issue_type IN ?", checkedTypes)
	}
	if len(keepFingerprints) > 0 {
		q = q.Where("fingerprint NOT IN ?", keepFingerprints)
	}
	res := q.Updates(map[string]interface{}{
		"status":      types.WikiLintFindingResolved,
		"resolved_at": now,
		"updated_at":  now,
	})
	if res.Error != nil {
		return 0, fmt.Errorf("resolve missing lint findings for %s: %w", kbID, res.Error)
	}
	return int(res.RowsAffected), nil
}

// MarkResolved closes the given findings by fingerprint. Used when a
// fix lands so the ledger reflects reality without waiting for the
// next lint pass.
func (r *wikiLintFindingRepository) MarkResolved(
	ctx context.Context, kbID string, fingerprints []string, now time.Time,
) (int, error) {
	if len(fingerprints) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ? AND fingerprint IN ? AND status = ?",
			kbID, fingerprints, types.WikiLintFindingOpen).
		Updates(map[string]interface{}{
			"status":      types.WikiLintFindingResolved,
			"resolved_at": now,
			"updated_at":  now,
		})
	if res.Error != nil {
		return 0, fmt.Errorf("mark lint findings resolved for %s: %w", kbID, res.Error)
	}
	return int(res.RowsAffected), nil
}

// MarkIgnored marks the given findings as deliberately not handled and
// records why.
//
// The reason matters: lint re-detects the same finding every run, so the
// next person to meet it needs to know that someone already judged it
// (false positive, accepted as-is, ...) — otherwise they redo the work.
func (r *wikiLintFindingRepository) MarkIgnored(
	ctx context.Context, kbID string, fingerprints []string, note string,
) (int, error) {
	if len(fingerprints) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ? AND fingerprint IN ? AND status = ?",
			kbID, fingerprints, types.WikiLintFindingOpen).
		Updates(map[string]interface{}{
			"status":      types.WikiLintFindingIgnored,
			"resolved_at": nil,
			"note":        note,
			"updated_at":  time.Now(),
		})
	if res.Error != nil {
		return 0, fmt.Errorf("mark lint findings ignored for %s: %w", kbID, res.Error)
	}
	return int(res.RowsAffected), nil
}

// Unignore reopens previously ignored findings. Used when the human
// changes their mind — or when the problem behind the finding turned
// out to be worth fixing after all.
func (r *wikiLintFindingRepository) Unignore(
	ctx context.Context, kbID string, fingerprints []string,
) (int, error) {
	if len(fingerprints) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ? AND fingerprint IN ? AND status = ?",
			kbID, fingerprints, types.WikiLintFindingIgnored).
		Updates(map[string]interface{}{
			"status":      types.WikiLintFindingOpen,
			"resolved_at": nil,
			"note":        "",
			"updated_at":  time.Now(),
		})
	if res.Error != nil {
		return 0, fmt.Errorf("unignore lint findings for %s: %w", kbID, res.Error)
	}
	return int(res.RowsAffected), nil
}

// lintFindingSeverityOrder ranks severities for the read path: errors
// first, then warnings, then info. A plain severity string sort would
// put "error" before "info" before "warning" alphabetically — which is
// the wrong order for a "worst first" list.
const lintFindingSeverityOrder = "CASE severity WHEN 'error' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END"

// ListOpen returns the open findings of a KB, worst first.
func (r *wikiLintFindingRepository) ListOpen(
	ctx context.Context, kbID string, limit int,
) ([]*types.WikiLintFinding, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	var findings []*types.WikiLintFinding
	err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND status = ?", kbID, types.WikiLintFindingOpen).
		Order(lintFindingSeverityOrder + " ASC").
		Order("last_seen_at DESC").
		Limit(limit).
		Find(&findings).Error
	if err != nil {
		return nil, fmt.Errorf("list open lint findings for %s: %w", kbID, err)
	}
	return findings, nil
}

// List returns findings matching the filter plus the total count.
func (r *wikiLintFindingRepository) List(
	ctx context.Context, filter types.WikiLintFindingFilter,
) (*types.WikiLintFindingList, error) {
	q := r.db.WithContext(ctx).Model(&types.WikiLintFinding{})
	if filter.KnowledgeBaseID != "" {
		q = q.Where("knowledge_base_id = ?", filter.KnowledgeBaseID)
	}
	if filter.IssueType != "" {
		q = q.Where("issue_type = ?", filter.IssueType)
	}
	if filter.Status != "" {
		q = q.Where("status = ?", filter.Status)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("count lint findings: %w", err)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}

	var items []*types.WikiLintFinding
	if err := q.Order(lintFindingSeverityOrder + " ASC").
		Order("last_seen_at DESC").
		Limit(limit).
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list lint findings: %w", err)
	}
	return &types.WikiLintFindingList{Items: items, Total: total}, nil
}

// Summary counts open findings per type and per severity for a KB.
func (r *wikiLintFindingRepository) Summary(
	ctx context.Context, kbID string,
) (*types.WikiLintFindingSummary, error) {
	summary := &types.WikiLintFindingSummary{
		KnowledgeBaseID: kbID,
		ByType:          map[string]int64{},
		BySeverity:      map[string]int64{},
	}

	var rows []struct {
		IssueType string
		Severity  string
		Count     int64
	}
	err := r.db.WithContext(ctx).Model(&types.WikiLintFinding{}).
		Select("issue_type, severity, COUNT(*) AS count").
		Where("knowledge_base_id = ? AND status = ?", kbID, types.WikiLintFindingOpen).
		Group("issue_type, severity").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("summarize lint findings for %s: %w", kbID, err)
	}

	for _, row := range rows {
		summary.ByType[row.IssueType] += row.Count
		summary.BySeverity[row.Severity] += row.Count
		summary.Total += row.Count
	}
	return summary, nil
}

// DeleteByKB removes every finding of a KB.
func (r *wikiLintFindingRepository) DeleteByKB(ctx context.Context, kbID string) error {
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ?", kbID).
		Delete(&types.WikiLintFinding{}).Error; err != nil {
		return fmt.Errorf("delete lint findings for %s: %w", kbID, err)
	}
	return nil
}

// ErrWikiLintFindingNotFound is returned when a finding id does not
// exist in the ledger.
var ErrWikiLintFindingNotFound = errors.New("wiki lint finding not found")

// lintFindingIDLength is the length of a generated finding id (UUID).
const lintFindingIDLength = 36

// newLintFindingID returns a random identifier for a ledger row.
//
// The repository layer has no uuid dependency in every file (some use
// github.com/google/uuid), so keep this local and dependency-free:
// a random hex string of the right length is enough for a primary key
// whose uniqueness matters, not its shape.
func newLintFindingID() string {
	buf := make([]byte, lintFindingIDLength)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failing is fatal for key uniqueness, but the
		// alternative (a timestamp-based id) risks collisions. Fall back
		// to a timestamp-derived value rather than panicking in a write
		// path; the primary key constraint still protects the table.
		return fmt.Sprintf("lf-%d", time.Now().UnixNano())
	}
	const hexDigits = "0123456789abcdef"
	out := make([]byte, lintFindingIDLength)
	for i, b := range buf {
		out[i] = hexDigits[b%16]
	}
	return string(out)
}
