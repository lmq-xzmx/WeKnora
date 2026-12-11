package types

// WikiLintIssueType defines the type of lint issue.
type WikiLintIssueType string

const (
	LintIssueOrphanPage      WikiLintIssueType = "orphan_page"
	LintIssueBrokenLink      WikiLintIssueType = "broken_link"
	LintIssueStaleRef        WikiLintIssueType = "stale_ref"
	LintIssueMissingCrossRef WikiLintIssueType = "missing_cross_ref"
	LintIssueEmptyContent    WikiLintIssueType = "empty_content"
	LintIssueDuplicateSlug   WikiLintIssueType = "duplicate_slug"
)

// WikiLintIssueSeverity defines the severity of a lint issue.
type WikiLintIssueSeverity string

const (
	SeverityInfo    WikiLintIssueSeverity = "info"
	SeverityWarning WikiLintIssueSeverity = "warning"
	SeverityError   WikiLintIssueSeverity = "error"
)

// WikiLintIssue represents a single lint finding.
//
// It lives in the types package (rather than beside the lint service) so
// that the agent tools can consume a lint pass without importing the
// service package, which would create an import cycle.
type WikiLintIssue struct {
	Type     WikiLintIssueType     `json:"type"`
	Severity WikiLintIssueSeverity `json:"severity"`
	PageSlug string                `json:"page_slug"`
	// PageID identifies the page the issue is about. It is carried
	// alongside the slug so the findings ledger can reference the page
	// by id (P1-2a) — the slug is a human-readable label, the id is the
	// join key.
	PageID string `json:"page_id,omitempty"`
	// TargetSlug identifies the other page involved in the issue (e.g. the
	// broken link target, or the entity slug for a missing cross-ref). It is
	// the structured field used by AutoFix instead of parsing Description.
	TargetSlug  string `json:"target_slug,omitempty"`
	Description string `json:"description"`
	AutoFixable bool   `json:"auto_fixable"`
}

// WikiLintReport is the complete lint report for a wiki KB.
type WikiLintReport struct {
	KnowledgeBaseID string           `json:"knowledge_base_id"`
	Issues          []WikiLintIssue  `json:"issues"`
	HealthScore     int              `json:"health_score"` // 0-100
	Stats           *WikiStats       `json:"stats"`
	Summary         string           `json:"summary"`
	// CheckedTypes lists the issue types this pass actually evaluated.
	// A shallow pass (the scheduled one) skips the O(N×M) cross-reference
	// check, and the ledger needs to know that so it does not close the
	// findings of the type that was not looked at.
	CheckedTypes []string `json:"checked_types,omitempty"`
}
