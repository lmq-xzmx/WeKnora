package service

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// This file is the service side of the wiki trust model (P2-1 / P2-3):
// pages can be marked stale, and the browse surface can ask — in one extra
// query — which pages are stale and which are contested.
//
// The split of responsibility:
//
//	repository  — the SQL (mark / clear / aggregate)
//	service     — the policy (who may clear a mark, how a mark is cleared)
//	wiki ingest — the trigger (a source document changed → mark its pages)

const (
	// WikiStaleReasonSourceUpdated — the source document was re-processed
	// and the page has not been regenerated since.
	WikiStaleReasonSourceUpdated = "source_updated"
	// WikiStaleReasonManual — a human marked the page as out of date.
	WikiStaleReasonManual = "manual"
	// WikiStaleReasonRecompilePending marks a page whose recompile has been
	// queued but whose content has not been rewritten yet. A page that is
	// still stale with this reason *after* the recompile ran means the
	// source no longer produces it — a human has to decide whether it stays.
	WikiStaleReasonRecompilePending = "recompile_pending"
)

// MarkPagesStaleByKnowledge marks every page of kbID that cites knowledgeID
// as possibly out of date.
//
// The wiki ingest calls this at the start of processing a source document.
// Pages that the same ingest rewrites have their mark cleared by the
// regular update path (the regenerated content is fresh by definition), so
// what stays marked is exactly the set of pages that cite the changed
// source but were NOT rewritten.
func (s *wikiPageService) MarkPagesStaleByKnowledge(
	ctx context.Context, kbID string, knowledgeID string, reason string,
) (int64, error) {
	if kbID == "" {
		return 0, fmt.Errorf("knowledge base id must not be empty")
	}
	if knowledgeID == "" {
		return 0, fmt.Errorf("knowledge id must not be empty")
	}
	if reason == "" {
		reason = WikiStaleReasonSourceUpdated
	}
	return s.repo.MarkStaleByKnowledgeID(ctx, kbID, knowledgeID, reason)
}

// ListStalePages returns the pages of kbID currently marked stale.
func (s *wikiPageService) ListStalePages(
	ctx context.Context, kbID string, limit int,
) ([]*types.WikiPageLite, error) {
	return s.repo.ListStalePages(ctx, kbID, limit)
}

// ListContestedSlugs returns the subset of slugs carrying a pending issue.
//
// A page is "contested" when at least one conflict about it is still
// unresolved. This is deliberately derived from the issue ledger rather
// than stored on the page: the ledger is the record of who disagreed with
// what, and a page without an open conflict is not contested even if it
// once was.
func (s *wikiPageService) ListContestedSlugs(
	ctx context.Context, kbID string, slugs []string,
) (map[string]bool, error) {
	return s.repo.ListContestedSlugs(ctx, kbID, slugs)
}

// annotateContested fills the Contested flag of the given pages using ONE
// query for the whole window.
//
// A per-row lookup would be N round trips per browse window; the browse
// surface renders up to 200 rows per group and several groups, so the
// difference is the difference between a usable wiki browser and a
// crawl through the API.
func (s *wikiPageService) annotateContested(
	ctx context.Context, kbID string, slugs []string,
) (map[string]bool, error) {
	if len(slugs) == 0 {
		return map[string]bool{}, nil
	}
	return s.repo.ListContestedSlugs(ctx, kbID, slugs)
}

// annotatePagesContested marks the pages that carry an unresolved conflict.
//
// Best-effort by design: if the ledger cannot be read, the pages are
// returned without the flag rather than failing the whole listing. A
// missing "contested" badge must not make the wiki unopenable.
func (s *wikiPageService) annotatePagesContested(
	ctx context.Context, kbID string, pages []*types.WikiPage,
) {
	if kbID == "" || len(pages) == 0 {
		return
	}
	slugs := make([]string, 0, len(pages))
	for _, p := range pages {
		if p != nil {
			slugs = append(slugs, p.Slug)
		}
	}
	contested, err := s.annotateContested(ctx, kbID, slugs)
	if err != nil {
		logger.Warnf(ctx, "wiki page list: failed to read conflict ledger: %v", err)
		return
	}
	for _, p := range pages {
		if p != nil && contested[p.Slug] {
			p.Contested = true
		}
	}
}

// MarkPageStale marks or unmarks one page as possibly out of date.
//
// This is the human override: the automatic path marks pages stale when
// their source document changes, but sometimes a reader knows better (the
// source was re-uploaded unchanged, or the page was already corrected by
// hand) and the mark has to be removable without a full re-ingest.
func (s *wikiPageService) MarkPageStale(
	ctx context.Context, kbID string, slug string, stale bool,
) (int64, error) {
	if kbID == "" || slug == "" {
		return 0, fmt.Errorf("knowledge base id and slug must not be empty")
	}
	if !stale {
		return 0, s.repo.ClearStale(ctx, kbID, slug)
	}
	// 返回实际标记的行数：0 意味着这一页不存在（或已被软删 / 已经标过）。
	// 之前这里丢弃了行数，接口一律回「Stale mark updated」—— 软删页上点
	// 「标过期」会得到一句成功提示，而数据库里什么都没变。
	marked, err := s.repo.MarkStaleBySlug(ctx, kbID, slug, WikiStaleReasonManual)
	if err != nil {
		return 0, err
	}
	return marked, nil
}
