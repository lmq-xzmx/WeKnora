package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/testutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// P1-5 闸门（更新方向）的回归测试。
//
// 背景：闸门原本只管**新建页**（新建的页停在 draft 等批准）。但已发布页
// 被重新生成时是**原地覆盖** —— 实测（开发机，真实 ingest）：闸门开着，
// 日志还报「4 页留在草稿等人工」，而全库 draft 行数为 0，那 4 页都是已
// 发布页，内容直接上线了。也就是说闸门在最需要它的地方不生效。
//
// 这里的契约：**读者看到的内容，未经批准不许变**。

// memPendingRepo is an in-memory pending-version store.
type memPendingRepo struct {
	interfaces.WikiPendingPageVersionRepository

	rows map[string]*types.WikiPendingPageVersion
}

func newMemPendingRepo() *memPendingRepo {
	return &memPendingRepo{rows: map[string]*types.WikiPendingPageVersion{}}
}

func (r *memPendingRepo) Stage(
	_ context.Context, pending *types.WikiPendingPageVersion,
) (*types.WikiPendingPageVersion, error) {
	if pending.ID == "" {
		pending.ID = "pending-" + pending.Slug
	}
	r.rows[pending.ID] = pending
	return pending, nil
}

func (r *memPendingRepo) List(
	_ context.Context, kbID string, status string, _ int,
) ([]*types.WikiPendingPageVersion, error) {
	var out []*types.WikiPendingPageVersion
	for _, row := range r.rows {
		if row.KnowledgeBaseID != kbID {
			continue
		}
		if status != "" && row.Status != status {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

func (r *memPendingRepo) Get(
	_ context.Context, kbID string, id string,
) (*types.WikiPendingPageVersion, error) {
	row, ok := r.rows[id]
	if !ok || row.KnowledgeBaseID != kbID {
		return nil, repository.ErrWikiPendingVersionNotFound
	}
	return row, nil
}

func (r *memPendingRepo) MarkStatus(
	_ context.Context, kbID string, id string, status string,
) error {
	row, ok := r.rows[id]
	if !ok || row.KnowledgeBaseID != kbID {
		return repository.ErrWikiPendingVersionNotFound
	}
	row.Status = status
	return nil
}

func (r *memPendingRepo) CountPending(_ context.Context, kbID string) (int64, error) {
	var count int64
	for _, row := range r.rows {
		if row.KnowledgeBaseID == kbID && row.Status == types.WikiPendingVersionPending {
			count++
		}
	}
	return count, nil
}

// reviewWikiStub records what the review service did to the live page.
type reviewWikiStub struct {
	interfaces.WikiPageService

	pages    map[string]*types.WikiPage
	updates  []string
	snapshot []string
}

func (s *reviewWikiStub) GetPageBySlug(_ context.Context, _ string, slug string) (*types.WikiPage, error) {
	return s.pages[slug], nil
}

func (s *reviewWikiStub) UpdatePage(_ context.Context, page *types.WikiPage) (*types.WikiPage, error) {
	s.updates = append(s.updates, page.Slug)
	s.snapshot = append(s.snapshot, page.Content)
	page.Version++
	s.pages[page.Slug] = page
	return page, nil
}

// TestReviewStageLeavesLivePageUntouched 断言「暂存」不动线上内容。
func TestReviewStageLeavesLivePageUntouched(t *testing.T) {
	stub := &reviewWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {
			Slug: "entity/a", Status: types.WikiPageStatusPublished,
			Version: 3, Content: "已批准的正文",
		},
	}}
	svc := NewWikiReviewService(newMemPendingRepo(), stub)

	generated := &types.WikiPage{
		Slug: "entity/a", Status: types.WikiPageStatusPublished,
		Version: 3, Content: "新生成的正文",
	}
	staged, err := svc.StageUpdate(context.Background(), "kb-1", generated, "ingest 重新生成")
	require.NoError(t, err)
	require.Equal(t, types.WikiPendingVersionPending, staged.Status)
	require.Equal(t, "新生成的正文", staged.Content)

	require.Empty(t, stub.updates, "暂存不得写线上页")
	require.Equal(t, "已批准的正文", stub.pages["entity/a"].Content,
		"读者看到的正文在批准之前不许变")
	require.Equal(t, 3, stub.pages["entity/a"].Version)
}

// TestReviewApproveSwapsContent 断言批准后新内容上位、旧内容进快照。
func TestReviewApproveSwapsContent(t *testing.T) {
	stub := &reviewWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {
			Slug: "entity/a", Status: types.WikiPageStatusPublished,
			Version: 3, Content: "已批准的正文",
		},
	}}
	repo := newMemPendingRepo()
	svc := NewWikiReviewService(repo, stub)

	generated := &types.WikiPage{
		Slug: "entity/a", Status: types.WikiPageStatusPublished,
		Version: 3, Content: "新生成的正文",
	}
	staged, err := svc.StageUpdate(context.Background(), "kb-1", generated, "")
	require.NoError(t, err)

	require.NoError(t, svc.Approve(context.Background(), "kb-1", staged.ID))
	require.Equal(t, "新生成的正文", stub.pages["entity/a"].Content)
	require.Equal(t, 4, stub.pages["entity/a"].Version, "批准必须让版本号前进")
	require.Len(t, stub.updates, 1)

	pending, err := repo.Get(context.Background(), "kb-1", staged.ID)
	require.NoError(t, err)
	require.Equal(t, types.WikiPendingVersionApproved, pending.Status)
}

// TestReviewRejectKeepsLivePage 断言驳回不动线上内容。
func TestReviewRejectKeepsLivePage(t *testing.T) {
	stub := &reviewWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {
			Slug: "entity/a", Status: types.WikiPageStatusPublished,
			Version: 3, Content: "已批准的正文",
		},
	}}
	repo := newMemPendingRepo()
	svc := NewWikiReviewService(repo, stub)

	staged, err := svc.StageUpdate(context.Background(), "kb-1", &types.WikiPage{
		Slug: "entity/a", Status: types.WikiPageStatusPublished,
		Version: 3, Content: "新生成的正文",
	}, "")
	require.NoError(t, err)

	require.NoError(t, svc.Reject(context.Background(), "kb-1", staged.ID))
	require.Empty(t, stub.updates)
	require.Equal(t, "已批准的正文", stub.pages["entity/a"].Content)
	require.Equal(t, 3, stub.pages["entity/a"].Version)
}

// TestReviewStageSupersedesOlderPending 断言同一页只留一个待发布版本。
//
// 反复生成同一页时，新的应该覆盖旧的 —— 否则待审列表会被同一页的多个
// 版本淹掉，审核的人还得自己判断哪一版是当前版本。
func TestReviewStageSupersedesOlderPending(t *testing.T) {
	stub := &reviewWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {Slug: "entity/a", Status: types.WikiPageStatusPublished, Version: 1},
	}}
	svc := NewWikiReviewService(newMemPendingRepo(), stub)

	_, err := svc.StageUpdate(context.Background(), "kb-1", &types.WikiPage{
		Slug: "entity/a", Version: 1, Content: "第一版",
	}, "")
	require.NoError(t, err)
	_, err = svc.StageUpdate(context.Background(), "kb-1", &types.WikiPage{
		Slug: "entity/a", Version: 1, Content: "第二版",
	}, "")
	require.NoError(t, err)

	list, err := svc.ListPending(context.Background(), "kb-1", 50)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "第二版", list[0].Content)
}

// TestIngestStagesUpdateOfPublishedPageWhenGateOn 断言闸门开着时，ingest
// 重新生成一个**已发布页**不会覆盖线上内容，而是把新版本暂存起来。
//
// 这是闸门真正的缺口所在：新建页停在 draft 早就做到了，但已发布页是原地
// 覆盖 —— 读者看到的是没人复核过的正文。
func TestIngestStagesUpdateOfPublishedPageWhenGateOn(t *testing.T) {
	kb := &types.KnowledgeBase{
		ID: "kb-gate", TenantID: 1,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
		WikiConfig:       &types.WikiConfig{RequireReview: true},
	}
	stub := &reviewWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {
			Slug: "entity/a", Status: types.WikiPageStatusPublished,
			Version: 3, Content: "线上已批准的正文",
		},
	}}
	repo := newMemPendingRepo()
	svc := &wikiIngestService{
		kbService:     &gateKBStub{kb: kb},
		wikiService:   stub,
		reviewService: NewWikiReviewService(repo, stub),
	}

	generated := &types.WikiPage{
		Slug: "entity/a", Status: types.WikiPageStatusPublished,
		Version: 3, Content: "ingest 刚生成的新正文",
	}
	require.NoError(t, svc.writeGeneratedPage(context.Background(), "kb-gate", generated, true))

	require.Empty(t, stub.updates, "闸门开着时不得直接写线上页")
	require.Equal(t, "线上已批准的正文", stub.pages["entity/a"].Content)
	require.Equal(t, 3, stub.pages["entity/a"].Version)

	pending, err := NewWikiReviewService(repo, stub).ListPending(context.Background(), "kb-gate", 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, "ingest 刚生成的新正文", pending[0].Content)
}

// TestIngestGateOffStillOverwritesInPlace 断言闸门关着时行为不变 ——
// 这是所有存量知识库的默认行为，改动它就是全站回归。
func TestIngestGateOffStillOverwritesInPlace(t *testing.T) {
	kb := &types.KnowledgeBase{
		ID: "kb-gate", TenantID: 1,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
		WikiConfig:       &types.WikiConfig{RequireReview: false},
	}
	stub := &reviewWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {
			Slug: "entity/a", Status: types.WikiPageStatusPublished,
			Version: 3, Content: "线上正文",
		},
	}}
	repo := newMemPendingRepo()
	svc := &wikiIngestService{
		kbService:     &gateKBStub{kb: kb},
		wikiService:   stub,
		reviewService: NewWikiReviewService(repo, stub),
	}

	generated := &types.WikiPage{
		Slug: "entity/a", Status: types.WikiPageStatusPublished,
		Version: 3, Content: "ingest 刚生成的新正文",
	}
	require.NoError(t, svc.writeGeneratedPage(context.Background(), "kb-gate", generated, true))

	require.Len(t, stub.updates, 1, "闸门关着时照旧原地覆盖")
	require.Equal(t, "ingest 刚生成的新正文", stub.pages["entity/a"].Content)

	pending, err := NewWikiReviewService(repo, stub).ListPending(context.Background(), "kb-gate", 10)
	require.NoError(t, err)
	require.Empty(t, pending, "闸门关着时不该产生待发布版本")
}

// TestIngestGateOnUpdatesDraftPageInPlace 断言还在 draft 的页照旧原地更新 ——
// 它本来就没人看得见，没有东西需要保护。
func TestIngestGateOnUpdatesDraftPageInPlace(t *testing.T) {
	kb := &types.KnowledgeBase{
		ID: "kb-gate", TenantID: 1,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
		WikiConfig:       &types.WikiConfig{RequireReview: true},
	}
	stub := &reviewWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {
			Slug: "entity/a", Status: types.WikiPageStatusDraft,
			Version: 1, Content: "草稿正文",
		},
	}}
	svc := &wikiIngestService{
		kbService:     &gateKBStub{kb: kb},
		wikiService:   stub,
		reviewService: NewWikiReviewService(newMemPendingRepo(), stub),
	}

	generated := &types.WikiPage{
		Slug: "entity/a", Status: types.WikiPageStatusDraft,
		Version: 1, Content: "草稿的新正文",
	}
	require.NoError(t, svc.writeGeneratedPage(context.Background(), "kb-gate", generated, true))
	require.Len(t, stub.updates, 1)
	require.Equal(t, "草稿的新正文", stub.pages["entity/a"].Content)
}

// TestGateWithRealRepositoryKeepsLivePageIntact 断言闸门在**真实数据库**上
// 的行为：已发布页被重新生成时，线上内容与版本号都不动，新内容落进待发布
// 表；批准之后才换上去，并且旧内容进了历史快照。
//
// 为什么要有这条（前面的用例都是内存桩）：这条走的是真实的
// wikiPageService.UpdatePage 路径 —— 批准时「旧内容进快照、版本号 +1」
// 这两件事都是那条路径的语义，桩里是自己编的，不能算数。
func TestGateWithRealRepositoryKeepsLivePageIntact(t *testing.T) {
	db := testutil.OpenTestDB(t, &types.WikiPage{}, &types.WikiPageRevision{}, &types.WikiPendingPageVersion{})
	pageRepo := repository.NewWikiPageRepository(db)
	pendingRepo := repository.NewWikiPendingPageVersionRepository(db)
	wikiSvc := NewWikiPageService(pageRepo, nil, nil, nil, nil)
	reviewSvc := NewWikiReviewService(pendingRepo, wikiSvc)
	ctx := context.Background()

	const kbID = "kb-review"
	now := time.Now()
	require.NoError(t, pageRepo.Create(ctx, &types.WikiPage{
		ID: "page-a", TenantID: 1, KnowledgeBaseID: kbID, Slug: "entity/a",
		Title: "A", PageType: types.WikiPageTypeEntity,
		Status: types.WikiPageStatusPublished, Content: "线上已批准的正文", Summary: "摘要",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}))

	// 管线生成了新内容：先暂存，不动线上。
	generated := &types.WikiPage{
		ID: "page-a", TenantID: 1, KnowledgeBaseID: kbID, Slug: "entity/a",
		Title: "A", PageType: types.WikiPageTypeEntity,
		Status: types.WikiPageStatusPublished, Content: "管线刚生成的新正文", Summary: "新摘要",
		Version: 1,
	}
	staged, err := reviewSvc.StageUpdate(ctx, kbID, generated, "ingest 重新生成")
	require.NoError(t, err)

	live, err := pageRepo.GetBySlug(ctx, kbID, "entity/a")
	require.NoError(t, err)
	require.Equal(t, "线上已批准的正文", live.Content, "批准之前线上内容不许变")
	require.Equal(t, 1, live.Version)

	// 批准：新内容上位，旧内容进快照。
	require.NoError(t, reviewSvc.Approve(ctx, kbID, staged.ID))

	live, err = pageRepo.GetBySlug(ctx, kbID, "entity/a")
	require.NoError(t, err)
	require.Equal(t, "管线刚生成的新正文", live.Content)
	require.Equal(t, 2, live.Version, "批准必须让版本号前进")

	var revisions []*types.WikiPageRevision
	require.NoError(t, db.Where("page_id = ?", "page-a").Find(&revisions).Error)
	require.Len(t, revisions, 1, "被替换掉的旧内容必须留下快照")
	require.Equal(t, "线上已批准的正文", revisions[0].Content)

	pending, err := pendingRepo.Get(ctx, kbID, staged.ID)
	require.NoError(t, err)
	require.Equal(t, types.WikiPendingVersionApproved, pending.Status)
}
