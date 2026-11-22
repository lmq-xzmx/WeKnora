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

// WikiReviewService implements the publication gate for UPDATES of already
// published pages (P1-5).
//
// Why this service exists
// -----------------------
// The gate as originally built covers new pages only: a freshly generated
// page is created in draft and waits for a human. But a page that already
// exists gets its content overwritten in place — so with the gate on, the
// new text went live unreviewed. Measured on the dev machine with a real
// ingest: the gate logged "4 page(s) held in draft for human approval"
// while the whole database had zero draft rows — those four pages were
// published pages whose content had just been replaced.
//
// The fix is a third option between "publish unreviewed" and "hide the
// page from readers": keep the live content, stage the new one.
//
//	live page (approved text)  ← readers see this
//	pending version (new text)  ← waits here
//	approve → swap, and the superseded text becomes a revision snapshot
//
// The superseded content is not lost: the swap goes through the normal page
// update path, which snapshots the previous version into
// wiki_page_revisions.
type WikiReviewService struct {
	pendingRepo interfaces.WikiPendingPageVersionRepository
	wikiService interfaces.WikiPageService
}

// NewWikiReviewService builds the review service.
func NewWikiReviewService(
	pendingRepo interfaces.WikiPendingPageVersionRepository,
	wikiService interfaces.WikiPageService,
) *WikiReviewService {
	return &WikiReviewService{
		pendingRepo: pendingRepo,
		wikiService: wikiService,
	}
}

// StageUpdate parks a generated version of a page for review.
//
// The live page is left untouched — readers keep seeing the approved text.
func (s *WikiReviewService) StageUpdate(
	ctx context.Context, kbID string, page *types.WikiPage, note string,
) (*types.WikiPendingPageVersion, error) {
	if kbID == "" || page == nil {
		return nil, fmt.Errorf("knowledge base id and page must not be empty")
	}
	if page.Slug == "" {
		return nil, fmt.Errorf("page slug must not be empty")
	}
	if s.pendingRepo == nil {
		return nil, fmt.Errorf("pending version store is not available")
	}
	pending := &types.WikiPendingPageVersion{
		TenantID:        page.TenantID,
		KnowledgeBaseID: kbID,
		PageID:          page.ID,
		Slug:            page.Slug,
		BaseVersion:     page.Version,
		Title:           page.Title,
		Content:         page.Content,
		Summary:         page.Summary,
		PageType:        page.PageType,
		SourceRefs:      page.SourceRefs,
		ChunkRefs:       page.ChunkRefs,
		Note:            note,
		Status:          types.WikiPendingVersionPending,
	}
	staged, err := s.pendingRepo.Stage(ctx, pending)
	if err != nil {
		return nil, fmt.Errorf("stage pending version for %s: %w", page.Slug, err)
	}
	logger.Infof(ctx, "wiki review: staged a pending version for %s (page %s)", page.Slug, kbID)
	return staged, nil
}

// ListPending returns the versions waiting for review in a KB.
func (s *WikiReviewService) ListPending(
	ctx context.Context, kbID string, limit int,
) ([]*types.WikiPendingPageVersion, error) {
	if s.pendingRepo == nil {
		return []*types.WikiPendingPageVersion{}, nil
	}
	return s.pendingRepo.List(ctx, kbID, types.WikiPendingVersionPending, limit)
}

// CountPending returns how many versions are waiting for review.
func (s *WikiReviewService) CountPending(ctx context.Context, kbID string) (int64, error) {
	if s.pendingRepo == nil {
		return 0, nil
	}
	return s.pendingRepo.CountPending(ctx, kbID)
}

// Approve merges a pending version into the live page.
//
// The swap goes through the normal update path, so the superseded text
// becomes a revision snapshot (history intact) and the version counter
// advances by one.
func (s *WikiReviewService) Approve(ctx context.Context, kbID string, id string) error {
	pending, err := s.pendingRepo.Get(ctx, kbID, id)
	if err != nil {
		return err
	}
	if pending.Status != types.WikiPendingVersionPending {
		return fmt.Errorf("pending version %s is already %s", id, pending.Status)
	}

	live, err := s.wikiService.GetPageBySlug(ctx, kbID, pending.Slug)
	if err != nil {
		return fmt.Errorf("load live page %s: %w", pending.Slug, err)
	}
	if live == nil {
		return fmt.Errorf("live page %s no longer exists — reject this version instead", pending.Slug)
	}

	if pending.BaseVersion != live.Version {
		// The live page changed again while this version waited. Approving
		// still applies the approved text (the human decided), but the
		// reviewer should know the base moved.
		logger.Infof(ctx,
			"wiki review: approving %s whose base version was %d but live is now %d",
			pending.Slug, pending.BaseVersion, live.Version)
	}

	live.Title = pending.Title
	live.Content = pending.Content
	live.Summary = pending.Summary
	live.PageType = pending.PageType
	live.SourceRefs = pending.SourceRefs
	live.ChunkRefs = pending.ChunkRefs

	if _, err := s.wikiService.UpdatePage(ctx, live); err != nil {
		return fmt.Errorf("publish approved version of %s: %w", pending.Slug, err)
	}
	if err := s.pendingRepo.MarkStatus(ctx, kbID, id, types.WikiPendingVersionApproved); err != nil {
		return fmt.Errorf("mark pending version %s approved: %w", id, err)
	}
	logger.Infof(ctx, "wiki review: approved pending version %s for page %s", id, pending.Slug)
	return nil
}

// Reject discards a pending version. The live page is untouched.
func (s *WikiReviewService) Reject(ctx context.Context, kbID string, id string) error {
	if err := s.pendingRepo.MarkStatus(ctx, kbID, id, types.WikiPendingVersionRejected); err != nil {
		return fmt.Errorf("reject pending version %s: %w", id, err)
	}
	logger.Infof(ctx, "wiki review: rejected pending version %s", id)
	return nil
}

// pendingNote builds the human-readable note attached to a staged version.
func pendingNote(source string) string {
	source = strings.TrimSpace(source)
	if source == "" {
		return "自动生成的新版本，等待人工复核"
	}
	return source
}

// pendingVersionAge renders how long a version has been waiting, for the
// review list.
func pendingVersionAge(createdAt time.Time) string {
	if createdAt.IsZero() {
		return ""
	}
	return time.Since(createdAt).Truncate(time.Minute).String()
}
