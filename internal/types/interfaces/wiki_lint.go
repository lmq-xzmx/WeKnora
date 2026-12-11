package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// WikiLintService exposes the wiki health ledger to the agent tools.
//
// The lint findings ledger is a pure table check — no model call, no LLM —
// that detects five classes of structural problem on a wiki knowledge base:
// orphan pages, broken links, stale source references, missing cross
// references and empty content.
//
// Until this interface existed the ledger was write-only for the agent: the
// agent could flag a semantic conflict (wiki_flag_issue) and read the
// conflict register (wiki_read_issue), but it could not see the structural
// health report. An agent that repairs a wiki therefore had no way to learn
// that the page it just wrote left a broken link behind — it could only be
// told by a human reading the health panel.
type WikiLintService interface {
	// ListFindings returns the ledger rows of a knowledge base.
	ListFindings(ctx context.Context, filter types.WikiLintFindingFilter) (*types.WikiLintFindingList, error)

	// FindingSummary returns the per-type and per-severity counts of the
	// open findings — the "is the wiki rotting?" dashboard number.
	FindingSummary(ctx context.Context, kbID string) (*types.WikiLintFindingSummary, error)

	// RunLintAndPersist performs a lint pass and writes the findings to the
	// ledger, returning the report of that pass.
	RunLintAndPersist(ctx context.Context, kbID string) (*types.WikiLintReport, error)
}
