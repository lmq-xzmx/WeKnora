package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// WikiRecompileService re-compiles the pages that were marked stale.
//
// Why this service exists
// -----------------------
// The stale mark is only half of a loop. The other half is "and then what?":
// a page whose source document changed is flagged, but if nothing ever
// re-generates it, the flag becomes wallpaper — the page stays flagged
// forever and the reader learns to ignore the badge.
//
// The regeneration unit is the **source document**, not the page: a page can
// cite several documents, and re-running the ingest for those documents is
// what re-derives the page content. The page's stale mark is then cleared by
// the normal update path (the content was rebuilt, so it matches its sources
// again — see wikiPageService.UpdatePage).
//
// So "recompile the stale pages" means: collect the source documents of the
// stale pages, and re-queue those documents for wiki ingest. Pages that cite
// no document at all (hand-written pages, pages whose refs were pruned) have
// nothing to recompile from — they are reported as skipped and stay stale
// for a human to decide.
//
// This is deliberately a **manual** action, like AutoFix and the publication
// gate: it costs LLM calls, and a machine re-running ingest on a large KB
// without a human deciding is exactly the kind of uncontrolled spend the
// whole work stream exists to prevent.
type WikiRecompileService struct {
	wikiRepo   interfaces.WikiPageRepository
	task       interfaces.TaskEnqueuer
	pendingOps interfaces.TaskPendingOpsRepository
}

// NewWikiRecompileService builds the recompile service.
func NewWikiRecompileService(
	wikiRepo interfaces.WikiPageRepository,
	task interfaces.TaskEnqueuer,
	pendingOps interfaces.TaskPendingOpsRepository,
) *WikiRecompileService {
	return &WikiRecompileService{
		wikiRepo:   wikiRepo,
		task:       task,
		pendingOps: pendingOps,
	}
}

// RecompileStalePages re-queues the source documents of the KB's stale pages
// for wiki ingest.
//
// It returns what it did, not just whether it succeeded: the caller (a human
// clicking a button) needs to know how many documents were re-queued, because
// that is what the ingest will cost.
func (s *WikiRecompileService) RecompileStalePages(
	ctx context.Context,
	kbID string,
	limit int,
) (*types.WikiRecompileResult, error) {
	if kbID == "" {
		return nil, fmt.Errorf("knowledge base id must not be empty")
	}
	tenantID, ok := types.TenantIDFromContext(ctx)
	if !ok || tenantID == 0 {
		return nil, fmt.Errorf("tenant id is missing from the request context")
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	pages, err := s.wikiRepo.ListStalePagesWithSources(ctx, kbID, limit)
	if err != nil {
		return nil, fmt.Errorf("list stale wiki pages: %w", err)
	}

	result := &types.WikiRecompileResult{Pages: len(pages)}
	knowledgeIDs := make([]string, 0, len(pages))
	seen := map[string]bool{}
	for _, page := range pages {
		if page == nil {
			continue
		}
		refs := knowledgeIDsFromSourceRefs(page.SourceRefs)
		if len(refs) == 0 {
			result.Skipped++
			continue
		}
		// 标记「已排队重编译」。重编译跑完之后仍然过期的页，含义就变了：
		// 不是「还没重编译」，而是「重编译了也没能重新生成这一页」——
		// 通常意味着源文档已经不再产出这个 slug，这一页该由人决定撤或留。
		if err := s.wikiRepo.SetStaleReason(ctx, kbID, page.Slug, WikiStaleReasonRecompilePending); err != nil {
			logger.Warnf(ctx, "wiki recompile: failed to mark %s recompile_pending: %v", page.Slug, err)
		}
		for _, id := range refs {
			if seen[id] {
				continue
			}
			seen[id] = true
			knowledgeIDs = append(knowledgeIDs, id)
		}
	}

	// Stable order keeps the enqueue deterministic (and the log readable).
	sort.Strings(knowledgeIDs)
	for _, knowledgeID := range knowledgeIDs {
		accepted, enqueueErr := EnqueueWikiIngest(ctx, s.task, s.pendingOps, tenantID, kbID, knowledgeID)
		if enqueueErr != nil {
			return nil, fmt.Errorf("enqueue wiki ingest for %s: %w", knowledgeID, enqueueErr)
		}
		if !accepted {
			logger.Infof(ctx, "wiki recompile: knowledge %s skipped (knowledge base not active)", knowledgeID)
		}
	}
	result.KnowledgeIDs = knowledgeIDs
	result.Documents = len(knowledgeIDs)
	return result, nil
}

// knowledgeIDsFromSourceRefs extracts the source document ids from a page's
// source references.
//
// The references are stored as "<knowledge_id>|<doc_title>"; older rows may
// carry a bare id. Both forms have to work, because a page written before
// the title was appended is still cited by its id.
func knowledgeIDsFromSourceRefs(refs types.StringArray) []string {
	if len(refs) == 0 {
		return nil
	}
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if idx := strings.Index(ref, "|"); idx >= 0 {
			ref = strings.TrimSpace(ref[:idx])
		}
		if ref == "" {
			continue
		}
		out = append(out, ref)
	}
	return out
}
