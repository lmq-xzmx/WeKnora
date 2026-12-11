package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// wikiReadLintTool lets the agent read the wiki health ledger.
//
// The lint ledger is a pure table check — no model call — that detects five
// classes of structural problem on a wiki knowledge base: orphan pages,
// broken links, stale source references, missing cross references and empty
// content.
//
// Before this tool existed, the ledger was readable only by a human opening
// the health panel. An agent that repaired a wiki had no way to learn that
// the page it had just written left a broken link behind, so it could not
// notice its own damage — it had to be told.
type wikiReadLintTool struct {
	BaseTool
	lintService interfaces.WikiLintService
	kbIDs       []string
}

// NewWikiReadLintTool creates the wiki health ledger reader.
func NewWikiReadLintTool(lintService interfaces.WikiLintService, kbIDs []string) types.Tool {
	return &wikiReadLintTool{
		BaseTool: NewBaseTool(
			ToolWikiReadLint,
			"Read the wiki health ledger: structural problems detected on the wiki pages "+
				"(orphan pages, broken links, stale source references, missing cross references, "+
				"empty content). Use it after writing or repairing a page to check whether the "+
				"edit left a structural problem behind.",
			json.RawMessage(`{
  "type": "object",
  "properties": {
    "kb_id": {
      "type": "string",
      "description": "Knowledge base to read. Defaults to every wiki knowledge base in scope."
    },
    "slug": {
      "type": "string",
      "description": "Only findings about this page. Optional."
    },
    "issue_type": {
      "type": "string",
      "enum": ["orphan_page", "broken_link", "stale_ref", "missing_cross_ref", "empty_content", "duplicate_slug"],
      "description": "Only findings of this class. Optional."
    },
    "status": {
      "type": "string",
      "enum": ["open", "resolved", "ignored"],
      "description": "Only findings in this state. Defaults to 'open'."
    },
    "run_lint": {
      "type": "boolean",
      "description": "Run a fresh lint pass before reading. Use when you need current findings "+
        "rather than the last recorded pass. Defaults to false."
    }
  }
}`),
		),
		lintService: lintService,
		kbIDs:       kbIDs,
	}
}

func (t *wikiReadLintTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	var params struct {
		KBID     string `json:"kb_id"`
		Slug     string `json:"slug"`
		IssueType string `json:"issue_type"`
		Status   string `json:"status"`
		RunLint  bool   `json:"run_lint"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &params); err != nil {
			return &types.ToolResult{Success: false, Error: "Invalid parameters: " + err.Error()}, nil
		}
	}
	if t.lintService == nil {
		return &types.ToolResult{Success: false, Error: "Wiki health ledger is not available"}, nil
	}

	kbIDs := t.targetKBs(params.KBID)
	if len(kbIDs) == 0 {
		return &types.ToolResult{
			Success: false,
			Error:   "No knowledge bases available for the wiki health ledger",
		}, nil
	}

	status := strings.TrimSpace(params.Status)
	if status == "" {
		status = types.WikiLintFindingOpen
	}

	var sections []string
	for _, kbID := range kbIDs {
		if params.RunLint {
			if _, err := t.lintService.RunLintAndPersist(ctx, kbID); err != nil {
				// A failed lint pass must not hide the previously recorded
				// findings: they are still the best information available.
				sections = append(sections, fmt.Sprintf(
					"## %s\n\nLint pass failed: %v\n\n(Ledger below is the previous pass.)",
					kbID, err))
			}
		}

		filter := types.WikiLintFindingFilter{
			KnowledgeBaseID: kbID,
			IssueType:       strings.TrimSpace(params.IssueType),
			Status:          status,
			Limit:           wikiLintReadLimit,
		}
		list, err := t.lintService.ListFindings(ctx, filter)
		if err != nil {
			return &types.ToolResult{
				Success: false,
				Error:   "Failed to read the wiki health ledger: " + err.Error(),
			}, nil
		}
		if list == nil {
			continue
		}
		sections = append(sections, renderWikiLintFindings(kbID, list))
	}

	if len(sections) == 0 {
		return &types.ToolResult{
			Success: true,
			Output:  "No wiki health findings found in the knowledge bases in scope.",
		}, nil
	}
	return &types.ToolResult{
		Success: true,
		Output:  strings.Join(sections, "\n\n"),
	}, nil
}

// wikiLintReadLimit bounds how many findings one read returns. The ledger
// can hold thousands of rows on a large wiki, and they all have to fit in
// the model's context.
const wikiLintReadLimit = 50

// targetKBs resolves which knowledge bases to read, rejecting any the caller
// is not allowed to see.
func (t *wikiReadLintTool) targetKBs(requested string) []string {
	requested = strings.TrimSpace(requested)
	if requested != "" {
		for _, id := range t.kbIDs {
			if id == requested {
				return []string{id}
			}
		}
		return nil
	}
	return dedupNonEmptyStrings(t.kbIDs)
}

// renderWikiLintFindings renders the ledger rows of one knowledge base.
func renderWikiLintFindings(kbID string, list *types.WikiLintFindingList) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Wiki health ledger — %s\n\n", kbID)
	if len(list.Items) == 0 {
		fmt.Fprintf(&b, "No %s findings.", types.WikiLintFindingOpen)
		return b.String()
	}
	fmt.Fprintf(&b, "%d finding(s):\n\n", list.Total)
	for _, f := range list.Items {
		if f == nil {
			continue
		}
		page := f.Slug
		if page == "" {
			page = "(page unknown)"
		}
		fmt.Fprintf(&b, "- [%s] %s on %s: %s", f.Severity, f.IssueType, page, f.Description)
		if f.TargetSlug != "" {
			fmt.Fprintf(&b, " (target: %s)", f.TargetSlug)
		}
		if f.AutoFixable {
			b.WriteString(" [auto-fixable]")
		}
		b.WriteString("\n")
	}
	return b.String()
}
