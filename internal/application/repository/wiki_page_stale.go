package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// This file holds the "stale" side of the wiki trust model (P2-1) and the
// read helpers the browse surface needs to answer "is this page still
// trustworthy?" in one extra query.
//
// Why stale is a column and not a status
// -------------------------------------
// draft / published / archived answer "is the page live". stale answers
// "does the page still match its sources". The two are orthogonal: a
// published page can be stale, a draft page can be stale. Folding stale
// into Status would let publishing a stale page silently clear the warning —
// exactly the failure mode the whole work stream exists to prevent.

// MarkStaleByKnowledgeID marks every page that cites the given source
// document as possibly out of date.
//
// It is called when a source document is (re)processed. The pages that the
// ingest regenerates afterwards get their mark cleared by the update path,
// so whatever is left marked is precisely the set of pages that cite a
// changed source but were NOT rewritten — i.e. genuinely stale content.
//
// Returns the number of pages newly marked.
func (r *wikiPageRepository) MarkStaleByKnowledgeID(
	ctx context.Context,
	kbID string,
	knowledgeID string,
	reason string,
) (int64, error) {
	if kbID == "" {
		return 0, errors.New("knowledge base id must not be empty")
	}
	if knowledgeID == "" {
		return 0, errors.New("knowledge id must not be empty")
	}
	if reason == "" {
		reason = "source_updated"
	}

	// source_refs entries are stored as "<knowledge_id>|<doc_title>", so the
	// id may appear bare or as the part before the pipe. json_array_elements_text
	// unnests the json array so the match is exact rather than a substring
	// guess (a substring match would confuse id prefixes).
	res := r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND deleted_at IS NULL AND status <> ?",
			kbID, types.WikiPageStatusArchived).
		Where("stale_at IS NULL").
		// ⚠️ source_refs 必须是**数组**才能展开。少数行的 source_refs 是 JSON
		// null（历史写入留下的），对它调用 json_array_elements_text 会直接报
		// "cannot call json_array_elements_text on a scalar" —— 而这条 SQL 扫的是
		// 全表，于是**一行坏数据就让整条依赖对账失效**（开发机实测：3 行 JSON null
		// 就让所有文档的 stale 打标全部失败，只在日志里留一条 warning）。
		// 所以这里先把非数组的值换成空数组，再展开。
		Where(`EXISTS (
			SELECT 1 FROM json_array_elements_text(
				CASE WHEN json_typeof(source_refs::json) = 'array'
					THEN source_refs::json
					ELSE '[]'::json END
			) AS ref
			WHERE ref = ? OR ref LIKE ?
		)`, knowledgeID, knowledgeID+"|%").
		Updates(map[string]any{
			"stale_at":     time.Now().UTC(),
			"stale_reason": reason,
		})
	if res.Error != nil {
		return 0, fmt.Errorf("mark wiki pages stale by knowledge %s: %w", knowledgeID, res.Error)
	}
	return res.RowsAffected, nil
}

// MarkStaleBySlug marks one page stale by hand (a human decision).
func (r *wikiPageRepository) MarkStaleBySlug(
	ctx context.Context, kbID string, slug string, reason string,
) (int64, error) {
	if kbID == "" || slug == "" {
		return 0, errors.New("knowledge base id and slug must not be empty")
	}
	if reason == "" {
		reason = "manual"
	}
	res := r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND slug = ? AND deleted_at IS NULL", kbID, slug).
		Where("stale_at IS NULL").
		Updates(map[string]any{
			"stale_at":     time.Now().UTC(),
			"stale_reason": reason,
		})
	if res.Error != nil {
		return 0, fmt.Errorf("mark wiki page stale: %w", res.Error)
	}
	return res.RowsAffected, nil
}

// ClearStale clears the stale mark of one page (the page was regenerated).
func (r *wikiPageRepository) ClearStale(ctx context.Context, kbID string, slug string) error {
	if kbID == "" || slug == "" {
		return nil
	}
	return r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND slug = ?", kbID, slug).
		Updates(map[string]any{
			"stale_at":     nil,
			"stale_reason": "",
		}).Error
}

// ListContestedSlugs returns the subset of `slugs` that carries at least one
// unresolved conflict (a pending issue).
//
// It exists so the browse surface can answer "which pages are contested?"
// with ONE extra query per window instead of a per-row lookup — a 200-row
// window with a correlated subquery per row would be 200 round trips.
func (r *wikiPageRepository) ListContestedSlugs(
	ctx context.Context,
	kbID string,
	slugs []string,
) (map[string]bool, error) {
	out := map[string]bool{}
	if kbID == "" || len(slugs) == 0 {
		return out, nil
	}
	var found []string
	if err := r.db.WithContext(ctx).Model(&types.WikiPageIssue{}).
		Where("knowledge_base_id = ? AND status = ? AND deleted_at IS NULL", kbID, "pending").
		Where("slug IN ?", slugs).
		Distinct().
		Pluck("slug", &found).Error; err != nil {
		return nil, fmt.Errorf("list contested wiki slugs: %w", err)
	}
	for _, s := range found {
		out[s] = true
	}
	return out, nil
}

// ListStalePages returns the stale pages of a KB, oldest mark first.
//
// Used by the "refresh stale pages" maintenance path and by the health
// panel to show how much of the KB is out of date.
func (r *wikiPageRepository) ListStalePages(
	ctx context.Context,
	kbID string,
	limit int,
) ([]*types.WikiPageLite, error) {
	if kbID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	var pages []*types.WikiPageLite
	if err := r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Select("slug", "title", "page_type", "status", "stale_reason").
		Where("knowledge_base_id = ? AND deleted_at IS NULL AND stale_at IS NOT NULL", kbID).
		Order("stale_at ASC").
		Limit(limit).
		Scan(&pages).Error; err != nil {
		return nil, fmt.Errorf("list stale wiki pages: %w", err)
	}
	for _, p := range pages {
		p.Stale = true
	}
	return pages, nil
}

// ListStalePagesWithSources returns the stale pages of a KB together with
// their source references.
//
// Why a separate query instead of widening ListStalePages: the browse
// surface renders stale pages on every open and only needs slug/title/type;
// the source references are only needed when someone asks "recompile these",
// and they are a JSON column that is expensive to carry around.
func (r *wikiPageRepository) ListStalePagesWithSources(
	ctx context.Context,
	kbID string,
	limit int,
) ([]*types.WikiPage, error) {
	if kbID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	var pages []*types.WikiPage
	if err := r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Select("id", "slug", "title", "source_refs").
		Where("knowledge_base_id = ? AND deleted_at IS NULL AND stale_at IS NOT NULL", kbID).
		Order("stale_at ASC").
		Limit(limit).
		Scan(&pages).Error; err != nil {
		return nil, fmt.Errorf("list stale wiki pages with sources: %w", err)
	}
	return pages, nil
}

// SetStaleReason updates the reason of an already-stale page.
//
// It is used by the recompile path: after a recompile is queued the reason
// becomes "recompile_pending", so a page that is STILL stale after the
// recompile has run is visibly different from one that was never recompiled
// ("the source no longer produces this page" vs "we have not recompiled it
// yet"). Without that distinction the recompile button would look like it
// did nothing.
func (r *wikiPageRepository) SetStaleReason(
	ctx context.Context,
	kbID string,
	slug string,
	reason string,
) error {
	if kbID == "" || slug == "" {
		return errors.New("knowledge base id and slug must not be empty")
	}
	if reason == "" {
		reason = "source_updated"
	}
	res := r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND slug = ? AND deleted_at IS NULL AND stale_at IS NOT NULL",
			kbID, slug).
		Update("stale_reason", reason)
	if res.Error != nil {
		return fmt.Errorf("set stale reason for %s: %w", slug, res.Error)
	}
	return nil
}
