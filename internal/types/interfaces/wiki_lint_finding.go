package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// WikiLintFindingRepository persists the lint findings ledger.
//
// The ledger is the write side of the "lint drives rebuild" loop: the
// lint service detects structural problems on every pass, and this
// repository makes them durable so that (a) an operator can watch them
// over time and (b) the ingest pipeline can read them back and feed
// them into the extraction / reduction prompts.
//
// It is deliberately separate from the WikiPageIssue repository (see
// migration 000117 for why the two vocabularies must not be merged).
type WikiLintFindingRepository interface {
	// UpsertFindings writes the findings detected by one lint pass.
	//
	// Idempotent by fingerprint: a finding that is already open is
	// refreshed (last_seen_at bumped, description / severity updated),
	// a new one is inserted. Returns the number of rows inserted and the
	// number refreshed.
	UpsertFindings(ctx context.Context, findings []*types.WikiLintFinding) (inserted int, refreshed int, err error)

	// ResolveMissing closes every open finding of the KB whose issue type
	// was checked by this pass and whose fingerprint is not in
	// keepFingerprints. This is how a finding that has stopped being
	// detected gets closed: the lint pass knows the full set of
	// fingerprints it just saw, and everything else is gone.
	//
	// checkedTypes bounds the closure to the issue types the pass
	// actually evaluated — a shallow pass must not close the findings of
	// the check it skipped.
	//
	// Rows with status 'ignored' are left alone — a human explicitly
	// said "don't touch this one", and a lint pass must not undo that.
	ResolveMissing(ctx context.Context, kbID string, checkedTypes []string, keepFingerprints []string, now time.Time) (int, error)

	// MarkResolved closes the given findings by fingerprint. Used when a
	// fix lands (AutoFix or a manual edit) so the ledger reflects
	// reality without waiting for the next lint pass.
	MarkResolved(ctx context.Context, kbID string, fingerprints []string, now time.Time) (int, error)

	// MarkIgnored marks the given findings as deliberately not handled,
	// recording why. Ignored findings stay out of the backfill prompt and
	// are not resurrected by the next lint pass.
	MarkIgnored(ctx context.Context, kbID string, fingerprints []string, note string) (int, error)

	// Unignore reopens the given ignored findings (the human changed
	// their mind, or the underlying problem became worth fixing).
	Unignore(ctx context.Context, kbID string, fingerprints []string) (int, error)

	// ListOpen returns the open findings of a KB, most severe first.
	// The limit bounds the read — the backfill prompt builder must not
	// pull an unbounded set into an LLM prompt.
	ListOpen(ctx context.Context, kbID string, limit int) ([]*types.WikiLintFinding, error)

	// List returns findings matching the filter, plus the total count
	// ignoring the limit.
	List(ctx context.Context, filter types.WikiLintFindingFilter) (*types.WikiLintFindingList, error)

	// Summary counts open findings per type and per severity for a KB.
	Summary(ctx context.Context, kbID string) (*types.WikiLintFindingSummary, error)

	// DeleteByKB removes every finding of a KB. Used when a KB is
	// deleted, so the ledger does not keep rows for a KB that no longer
	// exists.
	DeleteByKB(ctx context.Context, kbID string) error
}
