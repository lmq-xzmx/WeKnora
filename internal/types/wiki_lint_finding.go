package types

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// WikiLintFinding statuses.
//
// These describe the processing state of a FINDING, not the state of the
// page it is about. A page's own state lives in WikiPage.Status
// (draft / published / archived).
const (
	// WikiLintFindingOpen — detected and not handled yet.
	WikiLintFindingOpen = "open"
	// WikiLintFindingResolved — no longer detected in the latest lint run,
	// or fixed by AutoFix / a human edit.
	WikiLintFindingResolved = "resolved"
	// WikiLintFindingIgnored — deliberately not handled by a human.
	WikiLintFindingIgnored = "ignored"
)

// WikiLintFinding is one row of the lint findings ledger.
//
// This is the write side of the "lint drives rebuild" loop that the
// design document assumes exists but the repository never implemented:
// wiki_lint.go detects five classes of structural problem and threw
// them away. The ledger makes them durable so that (a) an operator can
// see them over time and (b) the ingest pipeline can read them back and
// feed them into the extraction / reduction prompts.
//
// It is deliberately a separate table from WikiPageIssue. The two
// vocabularies are disjoint — lint speaks in structural checks
// (orphan_page / broken_link / stale_ref / missing_cross_ref /
// empty_content), the agent's flag_issue tool speaks in semantic
// judgements — and WikiPageIssue.IssueType is a free-form varchar(50)
// with no room to tell them apart. Mixing them would make "route each
// finding to the handler that fits it" impossible.
//
// See migration 000117 for the full rationale.
type WikiLintFinding struct {
	ID              string `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID        uint64 `json:"tenant_id" gorm:"index"`
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);index;not null"`
	// PageID identifies the page the finding is about. Kept as its own
	// column (rather than being derived from the slug) so this ledger can
	// be joined with wiki_page_issues later (P2-2) without re-parsing
	// slugs. Empty when the finding could not be attributed to a page.
	PageID string `json:"page_id" gorm:"type:varchar(36);index"`
	// Slug is the page slug the finding is about (human readable).
	Slug string `json:"slug" gorm:"type:varchar(255);index"`
	// TargetSlug names the OTHER page involved: the broken link target,
	// the stale knowledge id, the entity that should have been linked.
	// Empty for findings about a single page.
	TargetSlug string `json:"target_slug" gorm:"type:varchar(255);index"`
	// IssueType is one of the WikiLintIssueType values.
	IssueType string `json:"issue_type" gorm:"type:varchar(50);index;not null"`
	// Severity is one of error / warning / info.
	Severity string `json:"severity" gorm:"type:varchar(20);index"`
	// Status is one of open / resolved / ignored.
	Status string `json:"status" gorm:"type:varchar(20);index;default:'open'"`
	// Description is the human-readable explanation, copied from the
	// lint issue so the ledger row is self-contained.
	Description string `json:"description" gorm:"type:text"`
	// Note is why a human ignored this finding ("false positive",
	// "accepted as-is", ...). Empty unless the finding was ignored.
	//
	// Without it, the next person to see the finding has to re-derive the
	// judgement — and lint findings are re-detected forever, so the
	// reasoning has to live with the row, not in someone's head.
	Note string `json:"note" gorm:"type:text"`
	// AutoFixable mirrors the lint issue's auto_fixable flag.
	AutoFixable bool `json:"auto_fixable"`
	// Fingerprint is the identity of the finding within its KB. Two lint
	// runs that detect the same problem produce the same fingerprint, so
	// the ledger upsert is idempotent.
	Fingerprint string `json:"fingerprint" gorm:"type:varchar(64);index"`
	// FirstSeenAt is when the finding was first detected; LastSeenAt is
	// the last run that still saw it.
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	// ResolvedAt is when the finding stopped being detected.
	ResolvedAt *time.Time `json:"resolved_at"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// TableName specifies the database table name.
func (WikiLintFinding) TableName() string {
	return "wiki_lint_findings"
}

// WikiLintFingerprint computes the stable identity of a finding.
//
// The identity must survive a lint re-run (so the same problem updates
// its row instead of piling up duplicates) and must distinguish
// different problems on the same page (a page can have several broken
// links). That makes (issue_type, page slug, target slug) the right
// triple — the target is what separates "link to /a is broken" from
// "link to /b is broken".
//
// The KB id is deliberately NOT part of the digest: the digest is
// stored under a unique index that is already scoped by
// knowledge_base_id, and keeping the digest KB-independent makes it
// comparable across KBs when the same page shape repeats.
func WikiLintFingerprint(issueType, pageSlug, targetSlug string) string {
	sum := sha256.Sum256([]byte(issueType + "\x00" + pageSlug + "\x00" + targetSlug))
	return hex.EncodeToString(sum[:])
}

// IsOpen reports whether the finding is still pending.
func (f *WikiLintFinding) IsOpen() bool {
	return f.Status == WikiLintFindingOpen
}

// WikiLintFindingFilter selects findings from the ledger.
type WikiLintFindingFilter struct {
	// KnowledgeBaseID scopes the query. Required.
	KnowledgeBaseID string
	// IssueType filters by issue type. Empty means "any".
	IssueType string
	// Status filters by processing status. Empty means "any".
	Status string
	// Limit caps the number of rows. 0 means the repository default.
	Limit int
}

// WikiLintFindingList is a page of ledger rows plus the total count
// matching the filter (ignoring Limit), so a UI can show "N findings"
// without a second COUNT query.
type WikiLintFindingList struct {
	Items []*WikiLintFinding `json:"items"`
	Total int64              `json:"total"`
}

// WikiLintFindingSummary counts open findings per issue type for one
// knowledge base. It is the "is the wiki rotting?" dashboard number.
type WikiLintFindingSummary struct {
	KnowledgeBaseID string           `json:"knowledge_base_id"`
	Total           int64            `json:"total"`
	ByType          map[string]int64 `json:"by_type"`
	BySeverity      map[string]int64 `json:"by_severity"`
}

// WikiLintPageRow is the projection the lint scan reads.
//
// The lint scan used to load whole WikiPage rows, which carried the
// page's TEXT content. On a 40k-page KB that is the dominant cost of a
// lint pass — and four of the five checks never look at the content at
// all:
//
//   - orphan_page      needs slug + in_links
//   - broken_link      needs slug + out_links
//   - stale_ref        needs slug + source_refs
//   - empty_content    needs the LENGTH of the content, not the content
//
// Only missing_cross_ref (a substring match of entity titles inside page
// bodies) needs the text itself. So the projection carries the content
// length always and the content only when the caller asks for a deep
// scan.
type WikiLintPageRow struct {
	ID       string `json:"id"`
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	PageType string `json:"page_type"`
	// ContentLength is the character length of the page content.
	ContentLength int         `json:"content_length"`
	InLinks       StringArray `json:"in_links"`
	OutLinks      StringArray `json:"out_links"`
	SourceRefs    StringArray `json:"source_refs"`
	// Content is populated only on a deep scan (missing_cross_ref).
	Content string `json:"content,omitempty"`
}
