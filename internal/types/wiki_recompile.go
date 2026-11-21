package types

// WikiRecompileResult reports what a stale-page recompile did.
//
// The unit of work is the **source document**, not the page: a page can cite
// several documents, and recompiling a page means re-running the ingest for
// the documents it cites. So the result counts both — pages picked up and
// documents actually re-queued — because "5 pages stale" that collapse to
// "2 documents" is the normal case, not an anomaly.
type WikiRecompileResult struct {
	// Pages is how many stale pages were picked up.
	Pages int `json:"pages"`
	// Documents is how many distinct source documents were re-queued.
	Documents int `json:"documents"`
	// KnowledgeIDs are the source documents that were re-queued.
	KnowledgeIDs []string `json:"knowledge_ids"`
	// Skipped is the number of stale pages with no usable source reference —
	// nothing to recompile from, so they stay stale until a human decides.
	Skipped int `json:"skipped"`
}
