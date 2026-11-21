package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// stubIssueService serves a fixed set of issues, filtered the way the real
// repository filters them (by slug and status).
type stubIssueService struct {
	interfaces.WikiPageService

	issues []*types.WikiPageIssue
	calls  []string
}

func (s *stubIssueService) ListIssues(
	_ context.Context, kbID string, slug string, status string,
) ([]*types.WikiPageIssue, error) {
	s.calls = append(s.calls, kbID+"|"+slug+"|"+status)
	var out []*types.WikiPageIssue
	for _, issue := range s.issues {
		if issue == nil || issue.KnowledgeBaseID != kbID {
			continue
		}
		if slug != "" && issue.Slug != slug {
			continue
		}
		if status != "" && issue.Status != status {
			continue
		}
		out = append(out, issue)
	}
	return out, nil
}

func issueFixture(id, kbID, slug string, priority int, note string, created time.Time) *types.WikiPageIssue {
	return &types.WikiPageIssue{
		ID:                id,
		KnowledgeBaseID:   kbID,
		Slug:              slug,
		IssueType:         "contradictory_facts",
		Description:       "两种说法口径不一致",
		Status:            "pending",
		AuthorityPriority: priority,
		AuthorityNote:     note,
		CreatedAt:         created,
	}
}

// TestWikiReadIssueListsWholeRegister 断言「不带参数」能列出作用域内的全部
// 未裁决冲突，并按裁决优先级排序 —— 这正是 P2-2 登记簿对 Agent 的意义：
// 模型能主动问「这个库里哪些页有分歧」，而不是只在自己读到某页时才知道。
func TestWikiReadIssueListsWholeRegister(t *testing.T) {
	base := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	svc := &stubIssueService{issues: []*types.WikiPageIssue{
		issueFixture("i1", "kb1", "concept/a", 1, "以旧文档为准", base),
		issueFixture("i2", "kb1", "concept/b", 9, "以新文档为准", base.Add(time.Hour)),
		issueFixture("i3", "kb2", "concept/c", 5, "待查", base.Add(2*time.Hour)),
		{
			ID:                "i4",
			KnowledgeBaseID:   "kb1",
			Slug:              "concept/d",
			IssueType:         "contradictory_facts",
			Description:       "已裁决",
			Status:            "resolved",
			AuthorityPriority: 99,
			AuthorityNote:     "已处理",
			CreatedAt:         base,
		},
	}}

	tool := NewWikiReadIssueTool(svc, []string{"kb1", "kb2"})
	result, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !result.Success {
		t.Fatalf("tool failed: %s", result.Error)
	}

	var listed []*types.WikiPageIssue
	if err := json.Unmarshal([]byte(result.Output), &listed); err != nil {
		t.Fatalf("output is not a JSON array: %v (%s)", err, result.Output)
	}
	if len(listed) != 3 {
		t.Fatalf("expected 3 pending issues across scope, got %d: %s", len(listed), result.Output)
	}
	// 未裁决的按优先级降序；已裁决的不该混进来。
	if listed[0].Slug != "concept/b" || listed[1].Slug != "concept/c" || listed[2].Slug != "concept/a" {
		t.Fatalf("unexpected order: %s, %s, %s", listed[0].Slug, listed[1].Slug, listed[2].Slug)
	}
	if listed[0].AuthorityNote != "以新文档为准" {
		t.Fatalf("authority note lost: %#v", listed[0])
	}
}

// TestWikiReadIssueKeepsSlugScope 断言给了 slug 时只返回该页的问题 ——
// 全库视图不能顺带把别的页塞进来。
func TestWikiReadIssueKeepsSlugScope(t *testing.T) {
	svc := &stubIssueService{issues: []*types.WikiPageIssue{
		issueFixture("i1", "kb1", "concept/a", 1, "", time.Now()),
		issueFixture("i2", "kb1", "concept/b", 1, "", time.Now()),
	}}

	tool := NewWikiReadIssueTool(svc, []string{"kb1"})
	result, err := tool.Execute(context.Background(), json.RawMessage(`{"slug":"concept/a"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !result.Success {
		t.Fatalf("tool failed: %s", result.Error)
	}
	var listed []*types.WikiPageIssue
	if err := json.Unmarshal([]byte(result.Output), &listed); err != nil {
		t.Fatalf("output is not a JSON array: %v", err)
	}
	if len(listed) != 1 || listed[0].Slug != "concept/a" {
		t.Fatalf("expected only concept/a, got %s", result.Output)
	}
}

// TestWikiReadIssueEmptyRegister 断言空登记簿是一句人话，不是空数组。
func TestWikiReadIssueEmptyRegister(t *testing.T) {
	svc := &stubIssueService{}
	tool := NewWikiReadIssueTool(svc, []string{"kb1"})
	result, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !result.Success {
		t.Fatalf("tool failed: %s", result.Error)
	}
	if result.Output == "" || result.Output == "[]" || result.Output == "null" {
		t.Fatalf("empty register should read as a sentence, got %q", result.Output)
	}
}
