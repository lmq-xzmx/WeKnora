package tools

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// wikiReadIssueMaxRows caps the KB-wide conflict listing. A KB with more
// unresolved conflicts than this is a KB whose register needs a human anyway;
// the agent gets the highest-priority slice instead of an unbounded dump.
const wikiReadIssueMaxRows = 50

type wikiReadIssueTool struct {
	BaseTool
	wikiService interfaces.WikiPageService
	kbIDs       []string
}

func NewWikiReadIssueTool(wikiService interfaces.WikiPageService, kbIDs []string) types.Tool {
	return &wikiReadIssueTool{
		BaseTool: NewBaseTool(
			ToolWikiReadIssue,
			"Read a specific wiki page issue, the pending issues of one page, or the whole "+
				"knowledge base's unresolved conflict register.",
			json.RawMessage(`{
  "type": "object",
  "properties": {
    "issue_id": {
      "type": "string",
      "description": "Optional: The short iN ID of a specific issue from an earlier wiki_read_issue result."
    },
    "slug": {
      "type": "string",
      "description": "Optional: The slug of the wiki page to list pending issues for."
    }
  },
  "description": "Provide issue_id for one issue, slug for one page's pending issues, or nothing "+
    "for every unresolved conflict in the knowledge bases in scope."
}`),
		),
		wikiService: wikiService,
		kbIDs:       kbIDs,
	}
}

func (t *wikiReadIssueTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	var params struct {
		IssueID string `json:"issue_id"`
		Slug    string `json:"slug"`
	}
	if err := json.Unmarshal(args, &params); err != nil {
		return &types.ToolResult{Success: false, Error: "Invalid parameters: " + err.Error()}, nil
	}

	issueID := strings.TrimSpace(params.IssueID)
	slug := strings.TrimSpace(params.Slug)

	if len(t.kbIDs) == 0 {
		return &types.ToolResult{Success: false, Error: "No knowledge bases available"}, nil
	}

	if issueID != "" {
		issue, err := resolveWikiIssue(ctx, t.wikiService, issueID, t.kbIDs)
		if err != nil {
			return &types.ToolResult{Success: false, Error: err.Error()}, nil
		}
		out, _ := json.MarshalIndent(issue, "", "  ")
		return &types.ToolResult{Success: true, Output: string(out)}, nil
	}

	var issues []*types.WikiPageIssue
	for _, kbID := range dedupNonEmptyStrings(t.kbIDs) {
		kbIssues, err := t.wikiService.ListIssues(ctx, kbID, slug, "pending")
		if err != nil {
			return &types.ToolResult{Success: false, Error: "Failed to list issues: " + err.Error()}, nil
		}
		for _, issue := range kbIssues {
			if issue != nil && issue.KnowledgeBaseID != "" && issue.KnowledgeBaseID != kbID {
				return &types.ToolResult{
					Success: false,
					Error: "Issue result returned knowledge base " + issue.KnowledgeBaseID +
						" while resolving allowed scope " + kbID,
				}, nil
			}
		}
		issues = append(issues, kbIssues...)
	}

	if len(issues) == 0 {
		if slug == "" {
			return &types.ToolResult{
				Success: true,
				Output:  "No pending issues found in the knowledge bases in scope.",
			}, nil
		}
		return &types.ToolResult{Success: true, Output: "No pending issues found for slug: " + slug}, nil
	}

	// 全库视图（没给 slug）要能直接回答「这个库里哪些页有分歧」，所以按裁决
	// 优先级排序并截断：未裁决的冲突没有权威方，优先级越高越该先看。
	if slug == "" {
		sort.SliceStable(issues, func(i, j int) bool {
			if issues[i].AuthorityPriority != issues[j].AuthorityPriority {
				return issues[i].AuthorityPriority > issues[j].AuthorityPriority
			}
			return issues[i].CreatedAt.Before(issues[j].CreatedAt)
		})
		if len(issues) > wikiReadIssueMaxRows {
			issues = issues[:wikiReadIssueMaxRows]
		}
	}

	out, _ := json.MarshalIndent(issues, "", "  ")
	return &types.ToolResult{Success: true, Output: string(out)}, nil
}
