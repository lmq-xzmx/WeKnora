package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// WikiLintIssueType defines the type of lint issue
type WikiLintIssueType string

const (
	LintIssueOrphanPage      WikiLintIssueType = "orphan_page"
	LintIssueBrokenLink      WikiLintIssueType = "broken_link"
	LintIssueStaleRef        WikiLintIssueType = "stale_ref"
	LintIssueMissingCrossRef WikiLintIssueType = "missing_cross_ref"
	LintIssueEmptyContent    WikiLintIssueType = "empty_content"
	LintIssueDuplicateSlug   WikiLintIssueType = "duplicate_slug"
)

// WikiLintIssueSeverity defines the severity of a lint issue
type WikiLintIssueSeverity string

const (
	SeverityInfo    WikiLintIssueSeverity = "info"
	SeverityWarning WikiLintIssueSeverity = "warning"
	SeverityError   WikiLintIssueSeverity = "error"
)

// WikiLintIssue represents a single lint finding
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

// WikiLintReport is the complete lint report for a wiki KB
type WikiLintReport struct {
	KnowledgeBaseID string           `json:"knowledge_base_id"`
	Issues          []WikiLintIssue  `json:"issues"`
	HealthScore     int              `json:"health_score"` // 0-100
	Stats           *types.WikiStats `json:"stats"`
	Summary         string           `json:"summary"`
	// CheckedTypes lists the issue types this pass actually evaluated.
	// A shallow pass (the scheduled one) skips the O(N×M) cross-reference
	// check, and the ledger needs to know that so it does not close the
	// findings of the type that was not looked at.
	CheckedTypes []string `json:"checked_types,omitempty"`
}

// WikiLintOptions controls the depth of one lint pass.
//
// The two knobs the design settled on after measuring the lint cost at
// 4w-page scale:
//
//   - **scan depth**: the O(N×M) missing_cross_ref check is skipped by
//     the scheduled pass (it is a full-text substring match of every
//     entity title against every page body — by far the most expensive
//     check, and the only one that needs page content at all);
//   - **cadence**: who runs the pass and how often (see the scheduler).
type WikiLintOptions struct {
	// SkipMissingCrossRef skips the O(N×M) cross-reference check.
	SkipMissingCrossRef bool
}

// LedgerTypes returns the issue types that go into the findings ledger.
//
// It is CheckedTypes minus the issue types whose findings are NOT
// persisted (see lintLedgerSeverities). The ledger uses it to decide
// which open findings may be closed by this pass — closing the findings
// of a type that was not checked would silently forget real problems.
//
// missing_cross_ref is excluded on purpose: it is info-level and not
// auto-fixable, and the dev-machine measurement on a 5,371-page wiki
// produced **49,209** of them (≈9 per page) in one pass — the ledger
// would drown the 712 actionable findings. It stays in the lint report
// (where a human asked for it) and out of the ledger (where it would
// only be noise).
func (o WikiLintOptions) LedgerTypes() []string {
	checked := o.CheckedTypes()
	out := make([]string, 0, len(checked))
	for _, t := range checked {
		if t == string(LintIssueMissingCrossRef) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// lintLedgerSeverities are the severities that go into the findings
// ledger.
//
// Everything actionable is error or warning. The only info-level check
// is missing_cross_ref, which is neither auto-fixable nor rare (see
// LedgerTypes for the measurement), so it is reported but not ledgered.
var lintLedgerSeverities = map[WikiLintIssueSeverity]bool{
	SeverityError:   true,
	SeverityWarning: true,
}

// CheckedTypes returns the issue types a pass with these options
// evaluates. The ledger uses it to decide which open findings may be
// closed by this pass — closing the findings of a type that was not
// checked would silently forget real problems.
func (o WikiLintOptions) CheckedTypes() []string {
	types := []string{
		string(LintIssueOrphanPage),
		string(LintIssueBrokenLink),
		string(LintIssueStaleRef),
		string(LintIssueEmptyContent),
	}
	if !o.SkipMissingCrossRef {
		types = append(types, string(LintIssueMissingCrossRef))
	}
	return types
}

// Deep returns options for a thorough pass (every check).
func DeepLintOptions() WikiLintOptions { return WikiLintOptions{} }

// ShallowLintOptions returns options for the scheduled pass: every
// check except the O(N×M) cross-reference one.
func ShallowLintOptions() WikiLintOptions { return WikiLintOptions{SkipMissingCrossRef: true} }

// WikiLintService provides wiki health checking capabilities
type WikiLintService struct {
	wikiService      interfaces.WikiPageService
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
	// findingRepo persists the lint results. Until P1-2b it was nil —
	// the lint service detected problems and threw them away, so the
	// "lint drives rebuild" loop the design assumes had no data to
	// drive it with. A nil repo degrades to detect-and-report (the old
	// behaviour) instead of failing.
	findingRepo interfaces.WikiLintFindingRepository
}

// NewWikiLintService creates a new wiki lint service
func NewWikiLintService(
	wikiService interfaces.WikiPageService,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	findingRepo interfaces.WikiLintFindingRepository,
) *WikiLintService {
	return &WikiLintService{
		wikiService:      wikiService,
		kbService:        kbService,
		knowledgeService: knowledgeService,
		findingRepo:      findingRepo,
	}
}

// lintCursorBatch is the per-batch limit for the streaming page walk.
// Picked at 200 because wiki pages can carry multi-KB content blobs
// and 200 rows × ~20KB ≈ 4MB resident at a time, which is well within
// what we want to hold while running per-page checks.
const lintCursorBatch = 200

// RunLint performs a comprehensive health check on a wiki knowledge base.
//
// This is the read-only form: it detects and reports, it never writes.
// Use RunLintAndPersist to also record the findings in the ledger.
//
// At 4w-document scale the legacy "load every page in one shot"
// approach was the dominant tail in this method (and intermittently
// caused OOM in production). We now walk the page set via a column
// projection in lintCursorBatch-sized windows, accumulating
// issues incrementally — memory stays bounded regardless of KB size.
//
// We also drop the GetGraph(Limit:0) call that the legacy path used
// to compute the live-slug set. ListAllSlugs is a one-column projection
// over the same predicate (kbID + status<>archived), so it gives the
// same answer at a fraction of the cost.
func (s *WikiLintService) RunLint(ctx context.Context, kbID string) (*WikiLintReport, error) {
	return s.RunLintWithOptions(ctx, kbID, DeepLintOptions())
}

// RunLintWithOptions runs the lint with an explicit scan depth.
func (s *WikiLintService) RunLintWithOptions(
	ctx context.Context, kbID string, opts WikiLintOptions,
) (*WikiLintReport, error) {
	// Validate KB
	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		return nil, fmt.Errorf("get KB: %w", err)
	}
	if !kb.IsWikiEnabled() {
		return nil, fmt.Errorf("KB %s is not a wiki type", kbID)
	}

	// Get stats
	stats, err := s.wikiService.GetStats(ctx, kbID)
	if err != nil {
		return nil, fmt.Errorf("get stats: %w", err)
	}

	// Compute the live-slug set from the cheap one-column projection.
	// This replaces a full GetGraph call (which materialized every node
	// + edge) with a single Pluck("slug") query.
	liveSlugs, err := s.wikiService.ListAllSlugs(ctx, kbID)
	if err != nil {
		return nil, fmt.Errorf("list all slugs: %w", err)
	}
	slugSet := make(map[string]bool, len(liveSlugs))
	for _, slug := range liveSlugs {
		slugSet[slug] = true
	}

	var issues []WikiLintIssue
	healthScore := 100
	knowledgeLive := make(map[string]bool) // kid -> exists; cached across pages

	// First-pass walk: orphan / broken-link / empty / stale-ref
	// detection. Each check is independent of order; we accumulate
	// issues per-batch and the cursor walk keeps memory bounded.
	//
	// We collect entity / concept titles in this pass too so the
	// missing-cross-ref check (which is intrinsically O(N×M) in
	// distinct entities × pages) doesn't need a second walk to find
	// candidates. The check itself runs in a second walk because it
	// needs the full entity-title set to compare against any page.
	entitySlugs := make(map[string]string) // slug -> title

	cursor := ""
	for {
		pages, next, err := s.wikiService.ListPagesForLint(
			ctx, kbID, cursor, lintCursorBatch, false)
		if err != nil {
			return nil, fmt.Errorf("list pages for lint: %w", err)
		}
		if len(pages) == 0 {
			break
		}
		for _, page := range pages {
			// Track entity/concept titles for the second pass.
			if page.PageType == types.WikiPageTypeEntity || page.PageType == types.WikiPageTypeConcept {
				entitySlugs[page.Slug] = page.Title
			}

			// Check 1: Orphan pages (no inbound links, excluding system pages).
			if page.PageType != types.WikiPageTypeIndex {
				if len(page.InLinks) == 0 {
					issues = append(issues, WikiLintIssue{
						Type:        LintIssueOrphanPage,
						Severity:    SeverityWarning,
						PageSlug:    page.Slug,
						PageID:      page.ID,
						Description: fmt.Sprintf("Page '%s' has no inbound links — it's disconnected from the wiki", page.Title),
						AutoFixable: false,
					})
				}
			}

			// Check 2: Broken links — outlinks pointing at slugs that
			// don't exist in the live set.
			for _, outLink := range page.OutLinks {
				if !slugSet[outLink] {
					issues = append(issues, WikiLintIssue{
						Type:        LintIssueBrokenLink,
						Severity:    SeverityError,
						PageSlug:    page.Slug,
						PageID:      page.ID,
						TargetSlug:  outLink,
						Description: fmt.Sprintf("Page '%s' links to [[%s]] which does not exist", page.Title, outLink),
						AutoFixable: true,
					})
				}
			}

			// Check 3: Empty content.
			//
			// The projection carries the content LENGTH, not the content
			// (N3): four of the five checks never look at the text, and
			// moving every page body through the process is what made a
			// lint pass expensive at 4w pages. The length is computed
			// with BTRIM in SQL, matching the old TrimSpace semantics
			// closely enough for a 50-character threshold.
			if page.ContentLength < 50 {
				issues = append(issues, WikiLintIssue{
					Type:        LintIssueEmptyContent,
					Severity:    SeverityWarning,
					PageSlug:    page.Slug,
					PageID:      page.ID,
					Description: fmt.Sprintf("Page '%s' has very little content (%d chars)", page.Title, page.ContentLength),
					AutoFixable: true,
				})
			}

			// Check 4: Stale source refs — source_refs pointing at
			// soft-deleted knowledge. Cached knowledgeLive lookup keeps
			// per-kid checks O(1) after the first batch encounters
			// each id.
			if s.knowledgeService != nil && page.PageType != types.WikiPageTypeIndex {
				for _, ref := range page.SourceRefs {
					kid := types.WikiSourceKnowledgeID(ref)
					if kid == "" {
						continue
					}
					live, seen := knowledgeLive[kid]
					if !seen {
						kn, err := s.knowledgeService.GetKnowledgeByIDOnly(ctx, kid)
						live = err == nil && kn != nil
						knowledgeLive[kid] = live
					}
					if !live {
						issues = append(issues, WikiLintIssue{
							Type:        LintIssueStaleRef,
							Severity:    SeverityError,
							PageSlug:    page.Slug,
							PageID:      page.ID,
							TargetSlug:  kid,
							Description: fmt.Sprintf("Page '%s' references deleted knowledge %s", page.Title, kid),
							AutoFixable: true,
						})
					}
				}
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}

	// Second-pass walk: missing-cross-ref check. This needs the full
	// entitySlugs map (built in pass 1), so it has to be a separate
	// pass — but it is still streaming.
	//
	// This is the O(N×M) check and the only one that needs page
	// CONTENT, so it is the one the scheduled pass skips.
	if !opts.SkipMissingCrossRef {
		cursor = ""
		for {
			pages, next, err := s.wikiService.ListPagesForLint(
				ctx, kbID, cursor, lintCursorBatch, true)
			if err != nil {
				return nil, fmt.Errorf("list pages for lint (pass 2): %w", err)
			}
			if len(pages) == 0 {
				break
			}
			for _, page := range pages {
				lowerContent := strings.ToLower(page.Content)
				outLinkSet := make(map[string]struct{}, len(page.OutLinks))
				for _, l := range page.OutLinks {
					outLinkSet[l] = struct{}{}
				}
				for slug, title := range entitySlugs {
					if slug == page.Slug || title == "" {
						continue
					}
					if !strings.Contains(lowerContent, strings.ToLower(title)) {
						continue
					}
					if _, linked := outLinkSet[slug]; linked {
						continue
					}
					issues = append(issues, WikiLintIssue{
						Type:        LintIssueMissingCrossRef,
						Severity:    SeverityInfo,
						PageSlug:    page.Slug,
						PageID:      page.ID,
						TargetSlug:  slug,
						Description: fmt.Sprintf("Page '%s' mentions '%s' but doesn't link to [[%s]]", page.Title, title, slug),
						AutoFixable: false,
					})
				}
			}
			if next == "" {
				break
			}
			cursor = next
		}
	}

	// Calculate health score
	if stats.TotalPages > 0 {
		// Penalize for orphans
		orphanPct := float64(stats.OrphanCount) / float64(stats.TotalPages) * 100
		if orphanPct > 50 {
			healthScore -= 25
		} else if orphanPct > 25 {
			healthScore -= 10
		}

		// Penalize for broken links
		brokenCount := 0
		for _, issue := range issues {
			if issue.Type == LintIssueBrokenLink {
				brokenCount++
			}
		}
		healthScore -= brokenCount * 5

		// Penalize for no links at all
		if stats.TotalLinks == 0 && stats.TotalPages > 2 {
			healthScore -= 15
		}

		// Penalize for empty pages
		emptyCount := 0
		for _, issue := range issues {
			if issue.Type == LintIssueEmptyContent {
				emptyCount++
			}
		}
		healthScore -= emptyCount * 3
	}

	if healthScore < 0 {
		healthScore = 0
	}

	// Generate summary
	var summary strings.Builder
	errorCount := 0
	warningCount := 0
	infoCount := 0
	for _, issue := range issues {
		switch issue.Severity {
		case SeverityError:
			errorCount++
		case SeverityWarning:
			warningCount++
		case SeverityInfo:
			infoCount++
		}
	}

	if len(issues) == 0 {
		summary.WriteString("Wiki is healthy! No issues found.")
	} else {
		fmt.Fprintf(&summary, "Found %d issues: %d errors, %d warnings, %d suggestions.",
			len(issues), errorCount, warningCount, infoCount)
	}

	report := &WikiLintReport{
		KnowledgeBaseID: kbID,
		Issues:          issues,
		HealthScore:     healthScore,
		Stats:           stats,
		Summary:         summary.String(),
		CheckedTypes:    opts.CheckedTypes(),
	}

	logger.Infof(ctx, "wiki lint: KB %s — health score %d/100, %d issues (checked: %v)",
		kbID, healthScore, len(issues), report.CheckedTypes)

	return report, nil
}

// RunLintAndPersist runs the lint and records the findings in the
// ledger (P1-2b).
//
// This is the missing write side of the "lint drives rebuild" loop: the
// findings used to be detected and dropped on the floor, so nothing
// downstream could act on them.
//
// Ledger semantics:
//
//   - a finding that is still detected is refreshed (last_seen_at
//     moves, the row stays open);
//   - a finding that is no longer detected is closed — but only if its
//     issue type was actually checked by this pass. A shallow pass must
//     not close the missing_cross_ref findings it never looked at;
//   - findings a human marked 'ignored' are left alone.
func (s *WikiLintService) RunLintAndPersist(ctx context.Context, kbID string) (*WikiLintReport, error) {
	return s.RunLintAndPersistWithOptions(ctx, kbID, DeepLintOptions())
}

// RunLintAndPersistWithOptions runs the lint at the given depth and
// records the findings in the ledger.
func (s *WikiLintService) RunLintAndPersistWithOptions(
	ctx context.Context, kbID string, opts WikiLintOptions,
) (*WikiLintReport, error) {
	report, err := s.RunLintWithOptions(ctx, kbID, opts)
	if err != nil {
		return nil, err
	}
	if s.findingRepo == nil {
		logger.Warnf(ctx, "wiki lint: no findings repository wired — results are not persisted")
		return report, nil
	}

	allFindings := lintIssuesToFindings(ctx, kbID, report.Issues)
	findings := make([]*types.WikiLintFinding, 0, len(allFindings))
	for _, f := range allFindings {
		if lintLedgerSeverities[WikiLintIssueSeverity(f.Severity)] {
			findings = append(findings, f)
		}
	}
	fingerprints := make([]string, 0, len(findings))
	for _, f := range findings {
		fingerprints = append(fingerprints, f.Fingerprint)
	}

	inserted, refreshed, err := s.findingRepo.UpsertFindings(ctx, findings)
	if err != nil {
		return report, fmt.Errorf("persist lint findings: %w", err)
	}

	closed, err := s.findingRepo.ResolveMissing(
		ctx, kbID, opts.LedgerTypes(), fingerprints, time.Now())
	if err != nil {
		return report, fmt.Errorf("resolve stale lint findings: %w", err)
	}

	logger.Infof(ctx,
		"wiki lint ledger: KB %s — %d findings (%d new, %d refreshed, %d closed); %d not ledgered (info-level)",
		kbID, len(findings), inserted, refreshed, closed, len(allFindings)-len(findings))
	return report, nil
}

// lintIssuesToFindings converts lint issues into ledger rows.
func lintIssuesToFindings(ctx context.Context, kbID string, issues []WikiLintIssue) []*types.WikiLintFinding {
	findings := make([]*types.WikiLintFinding, 0, len(issues))
	for _, issue := range issues {
		findings = append(findings, &types.WikiLintFinding{
			TenantID:        types.MustTenantIDFromContext(ctx),
			KnowledgeBaseID: kbID,
			PageID:          issue.PageID,
			Slug:            issue.PageSlug,
			TargetSlug:      issue.TargetSlug,
			IssueType:       string(issue.Type),
			Severity:        string(issue.Severity),
			Status:          types.WikiLintFindingOpen,
			Description:     issue.Description,
			AutoFixable:     issue.AutoFixable,
			Fingerprint:     types.WikiLintFingerprint(string(issue.Type), issue.PageSlug, issue.TargetSlug),
		})
	}
	return findings
}

// MarkFindingsResolved closes the given findings in the ledger.
//
// AutoFix calls this after a successful fix so the ledger reflects
// reality immediately instead of waiting for the next lint pass —
// otherwise a fixed page would keep showing up as an open finding and
// (worse) keep being fed back into the ingest prompts.
func (s *WikiLintService) MarkFindingsResolved(
	ctx context.Context, kbID string, fingerprints []string,
) error {
	if s.findingRepo == nil || len(fingerprints) == 0 {
		return nil
	}
	if _, err := s.findingRepo.MarkResolved(ctx, kbID, fingerprints, time.Now()); err != nil {
		return fmt.Errorf("mark lint findings resolved: %w", err)
	}
	return nil
}

// ListFindings returns the ledger rows of a KB.
func (s *WikiLintService) ListFindings(
	ctx context.Context, filter types.WikiLintFindingFilter,
) (*types.WikiLintFindingList, error) {
	if s.findingRepo == nil {
		return &types.WikiLintFindingList{Items: []*types.WikiLintFinding{}}, nil
	}
	return s.findingRepo.List(ctx, filter)
}

// IgnoreFindings marks findings as deliberately not handled and records why.
//
// This is the escape hatch the ledger needs: lint is a heuristic checker,
// so some findings are false positives or intentional. Without a way to
// say so, those findings sit in the ledger forever AND — because P1-3
// feeds the open findings back into the ingest prompts — they keep
// polluting every future compilation. Ignoring them is not cosmetic: it
// is what stops the loop from feeding on its own noise.
//
// The note is the point: the next lint run detects the same finding
// again, so the reasoning has to live with the row.
func (s *WikiLintService) IgnoreFindings(
	ctx context.Context, kbID string, fingerprints []string, note string,
) (int, error) {
	if s.findingRepo == nil {
		return 0, fmt.Errorf("lint findings ledger is not available")
	}
	if kbID == "" {
		return 0, fmt.Errorf("knowledge base id must not be empty")
	}
	if len(fingerprints) == 0 {
		return 0, fmt.Errorf("no findings given")
	}
	ignored, err := s.findingRepo.MarkIgnored(ctx, kbID, fingerprints, note)
	if err != nil {
		return 0, fmt.Errorf("ignore lint findings: %w", err)
	}
	return ignored, nil
}

// UnignoreFindings reopens previously ignored findings.
func (s *WikiLintService) UnignoreFindings(
	ctx context.Context, kbID string, fingerprints []string,
) (int, error) {
	if s.findingRepo == nil {
		return 0, fmt.Errorf("lint findings ledger is not available")
	}
	if kbID == "" {
		return 0, fmt.Errorf("knowledge base id must not be empty")
	}
	if len(fingerprints) == 0 {
		return 0, fmt.Errorf("no findings given")
	}
	reopened, err := s.findingRepo.Unignore(ctx, kbID, fingerprints)
	if err != nil {
		return 0, fmt.Errorf("unignore lint findings: %w", err)
	}
	return reopened, nil
}

// FindingSummary counts the open findings of a KB per type / severity.
func (s *WikiLintService) FindingSummary(
	ctx context.Context, kbID string,
) (*types.WikiLintFindingSummary, error) {
	if s.findingRepo == nil {
		return &types.WikiLintFindingSummary{
			KnowledgeBaseID: kbID,
			ByType:          map[string]int64{},
			BySeverity:      map[string]int64{},
		}, nil
	}
	return s.findingRepo.Summary(ctx, kbID)
}

// AutoFixOptions 控制 AutoFix 的行为。
//
// DryRun 是 P1-4a 引入的安全阀：AutoFix 的 stale_ref 分支会走到 DeletePage,
// 而 DeletePage 会连带删除该页的全部 revisions（见 wikiPageService.DeletePage
// 的 DeleteRevisionsByPage 调用）——也就是说，一次误判就会造成**不可逆**的
// 内容丢失（页面行是软删、可经 SQL 捞回，但版本历史被删除且全仓无
// Unscoped/Restore 路径）。
//
// 生产实测（43410253）显示这条路径确实在跑：450 个软删页说明 AutoFix 删过页。
// 因此在护栏到位之前，dry-run 让操作者能先看到「将会做什么」再决定是否执行。
type AutoFixOptions struct {
	// DryRun 为 true 时只做检测与计划，不产生任何写操作。
	DryRun bool
}

// AutoFixResult 描述一次 AutoFix 的执行结果。
type AutoFixResult struct {
	// Fixed 是实际执行的修复条数。
	Fixed int
	// Planned 是在 DryRun 下「将会执行」的修复条数。
	Planned int
	// Actions 按顺序列出将要执行/已执行的动作，供人工复核。
	Actions []string
	// DryRun 标记本次结果是否来自演练。
	DryRun bool
}

// AutoFix attempts to automatically fix fixable issues.
//
// opts 为 nil 时等价于 AutoFixOptions{}（直接执行，不演练）。
//
// A dry run writes NOTHING — not even the findings ledger — so that
// "what would this do" can be answered without side effects. A real run
// records the findings first (so the ledger sees what was detected),
// applies the fixes, and then closes the findings it actually fixed.
func (s *WikiLintService) AutoFix(ctx context.Context, kbID string, opts *AutoFixOptions) (*AutoFixResult, error) {
	effective := AutoFixOptions{}
	if opts != nil {
		effective = *opts
	}

	// AutoFix always runs the SHALLOW scan.
	//
	// The one check the deep scan adds (missing_cross_ref) is info-level
	// and not auto-fixable, so the deep scan buys AutoFix nothing while
	// costing ~78× the time (measured on a 5,371-page wiki: 1.3s vs
	// 100s). Everything AutoFix can act on — broken_link, empty_content,
	// stale_ref — is in the shallow set.
	var report *WikiLintReport
	var err error
	if effective.DryRun {
		report, err = s.RunLintWithOptions(ctx, kbID, ShallowLintOptions())
	} else {
		report, err = s.RunLintAndPersistWithOptions(ctx, kbID, ShallowLintOptions())
	}
	if err != nil {
		return nil, err
	}

	result := &AutoFixResult{DryRun: effective.DryRun}

	fixed := 0
	// Fingerprints of the findings this run actually fixed — closed in
	// the ledger at the end so the ledger and the pages agree.
	fixedFingerprints := make([]string, 0, len(report.Issues))

	for _, issue := range report.Issues {
		if !issue.AutoFixable {
			continue
		}

		switch issue.Type {
		case LintIssueBrokenLink:
			// Replace [[broken-slug]] with plain text so the reference text is
			// preserved but no longer renders as a dangling wiki link.
			if issue.TargetSlug == "" {
				continue
			}
			page, err := s.wikiService.GetPageBySlug(ctx, kbID, issue.PageSlug)
			if err != nil {
				continue
			}
			if effective.DryRun {
				result.Planned++
				result.Actions = append(result.Actions,
					fmt.Sprintf("would strip [[%s]] from page %s", issue.TargetSlug, issue.PageSlug))
				continue
			}
			target := issue.TargetSlug
			page.Content = strings.ReplaceAll(page.Content, "[["+target+"]]", target)
			if err := s.wikiService.UpdateAutoLinkedContent(ctx, page); err == nil {
				fixed++
				fixedFingerprints = append(fixedFingerprints,
					types.WikiLintFingerprint(string(issue.Type), issue.PageSlug, issue.TargetSlug))
			}

		case LintIssueEmptyContent:
			// Archive pages with very little content instead of deleting.
			page, err := s.wikiService.GetPageBySlug(ctx, kbID, issue.PageSlug)
			if err != nil {
				continue
			}
			// Don't archive the index page.
			if page.PageType == types.WikiPageTypeIndex {
				continue
			}
			if effective.DryRun {
				result.Planned++
				result.Actions = append(result.Actions,
					fmt.Sprintf("would archive empty page %s (slug released, history kept)", issue.PageSlug))
				continue
			}
			// ArchivePage (not a plain status='archived' write) — the slug
			// must be released, otherwise re-ingesting the source document
			// collides with the partial unique index on (kb_id, slug).
			if err := s.wikiService.ArchivePage(ctx, kbID, issue.PageSlug); err == nil {
				fixed++
				fixedFingerprints = append(fixedFingerprints,
					types.WikiLintFingerprint(string(issue.Type), issue.PageSlug, issue.TargetSlug))
			}

		case LintIssueStaleRef:
			// Strip source_refs that point at soft-deleted knowledge. If the
			// page has no other live sources, delete it outright — leaving
			// an orphan summary page is worse than removing it, because the
			// model would still link to it from other pages and the
			// wiki_read_source_doc drill-down would always fail.
			//
			// ⚠️ 这条分支会走 DeletePage，而 DeletePage 会连带处理该页的
			// 全部 revisions（P1-4a 后改为软删归档）。dry-run 下只报告，不执行。
			if issue.TargetSlug == "" {
				continue
			}
			page, err := s.wikiService.GetPageBySlug(ctx, kbID, issue.PageSlug)
			if err != nil || page == nil {
				continue
			}
			if page.PageType == types.WikiPageTypeIndex {
				continue
			}
			remaining := removeSourceRef(page.SourceRefs, issue.TargetSlug)
			if len(remaining) == 0 {
				if effective.DryRun {
					result.Planned++
					result.Actions = append(result.Actions,
						fmt.Sprintf("would DELETE page %s (no live source left; its revisions would be archived, recoverable)", issue.PageSlug))
					continue
				}
				if err := s.wikiService.DeletePage(ctx, kbID, page.Slug); err == nil {
					fixed++
					fixedFingerprints = append(fixedFingerprints,
						types.WikiLintFingerprint(string(issue.Type), issue.PageSlug, issue.TargetSlug))
				}
			} else if len(remaining) != len(page.SourceRefs) {
				if effective.DryRun {
					result.Planned++
					result.Actions = append(result.Actions,
						fmt.Sprintf("would drop stale source ref %s from page %s", issue.TargetSlug, issue.PageSlug))
					continue
				}
				page.SourceRefs = remaining
				if err := s.wikiService.UpdatePageMeta(ctx, page); err == nil {
					fixed++
					fixedFingerprints = append(fixedFingerprints,
						types.WikiLintFingerprint(string(issue.Type), issue.PageSlug, issue.TargetSlug))
				}
			}
		}
	}

	// Rebuild links after fixes
	if fixed > 0 {
		_ = s.wikiService.RebuildLinks(ctx, kbID)
	}

	// Close the findings this run fixed, so the ledger and the pages
	// agree immediately (rather than after the next lint pass).
	if len(fixedFingerprints) > 0 {
		if err := s.MarkFindingsResolved(ctx, kbID, fixedFingerprints); err != nil {
			logger.Warnf(ctx, "wiki auto-fix: failed to close fixed findings for KB %s: %v", kbID, err)
		}
	}

	result.Fixed = fixed
	if effective.DryRun {
		logger.Infof(ctx, "wiki auto-fix (dry-run): KB %s — would fix %d issues", kbID, result.Planned)
		return result, nil
	}
	logger.Infof(ctx, "wiki auto-fix: KB %s — fixed %d issues", kbID, fixed)
	return result, nil
}
