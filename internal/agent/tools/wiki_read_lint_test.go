package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// stubLintService serves canned lint findings.
type stubLintService struct {
	findings []*types.WikiLintFinding
	summary  *types.WikiLintFindingSummary
	runErr   error
	runCalls int
	kbsRead  []string
}

func (s *stubLintService) ListFindings(
	_ context.Context, filter types.WikiLintFindingFilter,
) (*types.WikiLintFindingList, error) {
	s.kbsRead = append(s.kbsRead, filter.KnowledgeBaseID)
	items := make([]*types.WikiLintFinding, 0, len(s.findings))
	for _, f := range s.findings {
		if f == nil {
			continue
		}
		if filter.IssueType != "" && f.IssueType != filter.IssueType {
			continue
		}
		if filter.Status != "" && f.Status != filter.Status {
			continue
		}
		items = append(items, f)
	}
	return &types.WikiLintFindingList{Items: items, Total: int64(len(items))}, nil
}

func (s *stubLintService) FindingSummary(
	context.Context, string,
) (*types.WikiLintFindingSummary, error) {
	return s.summary, nil
}

func (s *stubLintService) RunLintAndPersist(
	context.Context, string,
) (*types.WikiLintReport, error) {
	s.runCalls++
	if s.runErr != nil {
		return nil, s.runErr
	}
	return &types.WikiLintReport{KnowledgeBaseID: "kb"}, nil
}

// The health ledger must be readable by the agent: a ledger only a human can
// open tells the agent nothing about the damage its own edits caused.
func TestWikiReadLintReturnsTheLedger(t *testing.T) {
	stub := &stubLintService{findings: []*types.WikiLintFinding{{
		Slug:        "policy/refund",
		IssueType:   string(types.LintIssueBrokenLink),
		Severity:    string(types.SeverityWarning),
		Description: "链接指向不存在的页面 policy/returns",
		Status:      types.WikiLintFindingOpen,
	}}}
	tool := NewWikiReadLintTool(stub, []string{"kb"})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.Success {
		t.Fatalf("tool failed: %+v", res)
	}
	if !strings.Contains(res.Output, "policy/refund") {
		t.Fatalf("output = %q, want the finding's page slug", res.Output)
	}
	if !strings.Contains(res.Output, "broken_link") {
		t.Fatalf("output = %q, want the finding's issue type", res.Output)
	}
}

// A knowledge base the caller may not see must not be readable, even when
// the caller names it explicitly.
func TestWikiReadLintRejectsKnowledgeBaseOutOfScope(t *testing.T) {
	stub := &stubLintService{}
	tool := NewWikiReadLintTool(stub, []string{"kb-a"})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"kb_id":"kb-secret"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Success {
		t.Fatal("a knowledge base outside the scope must not be readable")
	}
	if len(stub.kbsRead) != 0 {
		t.Fatalf("read knowledge bases = %v, want none", stub.kbsRead)
	}
}

// The default read must show the open findings — those are the ones that
// still need attention.
func TestWikiReadLintDefaultsToOpenFindings(t *testing.T) {
	stub := &stubLintService{findings: []*types.WikiLintFinding{
		{Slug: "open-page", IssueType: string(types.LintIssueBrokenLink), Status: types.WikiLintFindingOpen},
		{Slug: "resolved-page", IssueType: string(types.LintIssueBrokenLink), Status: types.WikiLintFindingResolved},
	}}
	tool := NewWikiReadLintTool(stub, []string{"kb"})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.Success {
		t.Fatalf("tool failed: %+v", res)
	}
	if !strings.Contains(res.Output, "open-page") {
		t.Fatalf("output = %q, want the open finding", res.Output)
	}
	if strings.Contains(res.Output, "resolved-page") {
		t.Fatalf("output = %q, want the resolved finding filtered out", res.Output)
	}
}

// A fresh lint pass must be optional: reading the recorded ledger is cheap,
// running a pass costs a table scan.
func TestWikiReadLintRunsLintOnlyWhenAsked(t *testing.T) {
	stub := &stubLintService{}
	tool := NewWikiReadLintTool(stub, []string{"kb"})

	if _, err := tool.Execute(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if stub.runCalls != 0 {
		t.Fatalf("lint passes = %d, want 0 without run_lint", stub.runCalls)
	}

	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"run_lint":true}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if stub.runCalls != 1 {
		t.Fatalf("lint passes = %d, want 1 with run_lint", stub.runCalls)
	}
}

// A failed lint pass must not hide the findings already on record: they are
// still the best information available.
func TestWikiReadLintSurvivesAFailedLintPass(t *testing.T) {
	stub := &stubLintService{
		runErr: errors.New("db down"),
		findings: []*types.WikiLintFinding{{
			Slug: "policy/refund", IssueType: string(types.LintIssueBrokenLink),
			Severity: string(types.SeverityWarning), Status: types.WikiLintFindingOpen,
			Description: "断链",
		}},
	}
	tool := NewWikiReadLintTool(stub, []string{"kb"})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"run_lint":true}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.Success {
		t.Fatalf("tool failed: %+v", res)
	}
	if !strings.Contains(res.Output, "policy/refund") {
		t.Fatalf("output = %q, want the recorded finding to survive a failed pass", res.Output)
	}
}

// No ledger service available is a clear failure, not a silent empty result:
// an empty ledger and an unavailable ledger mean opposite things.
func TestWikiReadLintReportsUnavailableLedger(t *testing.T) {
	tool := NewWikiReadLintTool(nil, []string{"kb"})
	res, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Success {
		t.Fatal("an unavailable ledger must not read as an empty ledger")
	}
}
