package types

import "time"

// WikiConflictEntry is one row of the conflict register: a disagreement
// about a wiki page, joined with the structural findings still open on that
// same page.
//
// The two ledgers are joined on (knowledge_base_id, page_id). That join key
// is why P1-2 stored page_id as a first-class column in wiki_lint_findings
// and why P2-2 added it to wiki_page_issues: without it the register could
// only be matched by slug, which breaks the moment a page is renamed.
//
// The point of the join is operational, not decorative: a page can carry a
// semantic conflict ("these two statements disagree") AND structural damage
// ("one of them links nowhere"). Adjudicating the conflict without seeing
// the structural damage is how a page gets "resolved" while still broken.
type WikiConflictEntry struct {
	// IssueID identifies the conflict row in wiki_page_issues.
	IssueID string `json:"issue_id"`
	// PageID is the page the conflict is about ("" for legacy rows that
	// predate the page_id column).
	PageID string `json:"page_id"`
	// Slug is the page's slug — the human-readable handle.
	Slug string `json:"slug"`
	// IssueType is the conflict kind (mixed_entities / contradictory_facts /
	// out_of_date / other).
	IssueType string `json:"issue_type"`
	// Description is what the reporter said is wrong.
	Description string `json:"description"`
	// Status: pending / resolved / ignored.
	Status string `json:"status"`
	// AuthorityPriority ranks conflicts on one page: higher is adjudicated
	// first. 0 = unranked.
	AuthorityPriority int `json:"authority_priority"`
	// AuthorityNote records why one side is considered authoritative.
	AuthorityNote string `json:"authority_note"`
	// ReportedBy is who raised the conflict (agent name or "human").
	ReportedBy string `json:"reported_by"`
	// SuspectedKnowledgeIDs are the documents the reporter suspected.
	SuspectedKnowledgeIDs StringArray `json:"suspected_knowledge_ids,omitempty"`
	CreatedAt             time.Time   `json:"created_at"`
	UpdatedAt             time.Time   `json:"updated_at"`

	// OpenFindings counts the structural (lint) findings still open on the
	// same page.
	OpenFindings int `json:"open_findings"`
	// FindingTypes lists those findings' issue types, so a reader sees
	// what kind of damage is waiting there.
	FindingTypes []string `json:"finding_types,omitempty"`
}

// WikiConflictList is the register's paginated response.
type WikiConflictList struct {
	Items []WikiConflictEntry `json:"items"`
	Total int                 `json:"total"`
}
