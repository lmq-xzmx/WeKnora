package service

import (
	"context"
	"fmt"
	"sort"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// conflictFindingScanLimit bounds how many open lint findings the register
// reads for one KB.
//
// The join is in memory, so this bounds the memory too. A KB with more open
// findings than this is a KB whose lint ledger needs attention anyway — the
// register shows the first slice rather than loading everything.
const conflictFindingScanLimit = 500

// WikiConflictService is the conflict register (P2-2).
//
// It is a separate service rather than a method on the page service because
// it joins two ledgers that live in different repositories: the semantic
// conflicts (wiki_page_issues) and the structural findings
// (wiki_lint_findings). The join key is (knowledge_base_id, page_id).
type WikiConflictService struct {
	wikiService interfaces.WikiPageService
	findingRepo interfaces.WikiLintFindingRepository
}

// NewWikiConflictService builds the conflict register service.
func NewWikiConflictService(
	wikiService interfaces.WikiPageService,
	findingRepo interfaces.WikiLintFindingRepository,
) *WikiConflictService {
	return &WikiConflictService{
		wikiService: wikiService,
		findingRepo: findingRepo,
	}
}

// ListConflicts returns the register of a KB, joined with the structural
// findings still open on the same pages.
//
// Ordering: unresolved conflicts first, then by authority priority (higher
// first), then oldest first. The point of the order is that the conflict a
// human should look at next is at the top of the list.
func (s *WikiConflictService) ListConflicts(
	ctx context.Context,
	kbID string,
	status string,
	limit int,
) (*types.WikiConflictList, error) {
	if kbID == "" {
		return nil, fmt.Errorf("knowledge base id must not be empty")
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	issues, err := s.wikiService.ListIssues(ctx, kbID, "", status)
	if err != nil {
		return nil, fmt.Errorf("list wiki issues: %w", err)
	}

	openByPage, openBySlug := s.openFindingsByPage(ctx, kbID)

	entries := make([]types.WikiConflictEntry, 0, len(issues))
	for _, issue := range issues {
		if issue == nil {
			continue
		}
		entry := types.WikiConflictEntry{
			IssueID:               issue.ID,
			PageID:                issue.PageID,
			Slug:                  issue.Slug,
			IssueType:             issue.IssueType,
			Description:           issue.Description,
			Status:                issue.Status,
			AuthorityPriority:     issue.AuthorityPriority,
			AuthorityNote:         issue.AuthorityNote,
			ReportedBy:            issue.ReportedBy,
			SuspectedKnowledgeIDs: issue.SuspectedKnowledgeIDs,
			CreatedAt:             issue.CreatedAt,
			UpdatedAt:             issue.UpdatedAt,
		}
		if types, ok := openByPage[issue.PageID]; ok && issue.PageID != "" {
			entry.OpenFindings = types.count
			entry.FindingTypes = types.kinds
		} else if types, ok := openBySlug[issue.Slug]; ok {
			// Legacy conflicts (written before the page_id column) can only
			// be matched by slug. Slug is unique per KB, so this is still
			// an unambiguous match.
			entry.OpenFindings = types.count
			entry.FindingTypes = types.kinds
		}
		entries = append(entries, entry)
	}

	sort.SliceStable(entries, func(i, j int) bool {
		pi, pj := conflictStatusRank(entries[i].Status), conflictStatusRank(entries[j].Status)
		if pi != pj {
			return pi < pj
		}
		if entries[i].AuthorityPriority != entries[j].AuthorityPriority {
			return entries[i].AuthorityPriority > entries[j].AuthorityPriority
		}
		return entries[i].CreatedAt.Before(entries[j].CreatedAt)
	})

	total := len(entries)
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return &types.WikiConflictList{Items: entries, Total: total}, nil
}

// AdjudicateIssue closes a conflict and records why one side won.
//
// It is the write side of the register: a conflict is not "handled" when it
// is merely seen — it is handled when a human (or an agent with the facts)
// says which side is authoritative and why.
func (s *WikiConflictService) AdjudicateIssue(
	ctx context.Context,
	kbID string,
	issueID string,
	status *string,
	priority *int,
	note *string,
) error {
	return s.wikiService.AdjudicateIssue(ctx, kbID, issueID, status, priority, note)
}

// conflictStatusRank orders the register: unresolved first.
func conflictStatusRank(status string) int {
	switch status {
	case "pending":
		return 0
	case "resolved":
		return 1
	default:
		return 2
	}
}

type openFindingTally struct {
	count int
	kinds []string
}

// openFindingsByPage groups the KB's open lint findings by page id and by
// slug, so the register can join them onto the conflicts.
func (s *WikiConflictService) openFindingsByPage(
	ctx context.Context,
	kbID string,
) (map[string]openFindingTally, map[string]openFindingTally) {
	byPage := map[string]openFindingTally{}
	bySlug := map[string]openFindingTally{}
	if s.findingRepo == nil {
		return byPage, bySlug
	}
	list, err := s.findingRepo.List(ctx, types.WikiLintFindingFilter{
		KnowledgeBaseID: kbID,
		Status:          "open",
		Limit:           conflictFindingScanLimit,
	})
	if err != nil || list == nil {
		return byPage, bySlug
	}
	for _, f := range list.Items {
		if f == nil {
			continue
		}
		if f.PageID != "" {
			tally := byPage[f.PageID]
			tally.count++
			tally.kinds = appendConflictKind(tally.kinds, f.IssueType)
			byPage[f.PageID] = tally
		}
		if f.Slug != "" {
			tally := bySlug[f.Slug]
			tally.count++
			tally.kinds = appendConflictKind(tally.kinds, f.IssueType)
			bySlug[f.Slug] = tally
		}
	}
	return byPage, bySlug
}

// appendConflictKind appends a kind once — the register shows "断链" once, not
// once per broken link.
func appendConflictKind(list []string, kind string) []string {
	for _, v := range list {
		if v == kind {
			return list
		}
	}
	return append(list, kind)
}
