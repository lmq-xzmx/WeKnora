package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// P1-5 的回归测试：人工发布闸门。
//
// 闸门有两个方向，两个都要锁：
//
//   - **开着**：ingest 生成的页停在 draft，不自动发布；
//   - **关着**（默认）：ingest 生成的页照旧自动发布 —— 这是**所有存量
//     知识库的行为**，弄错就是全站回归。
type gateKBStub struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s *gateKBStub) GetKnowledgeBaseByIDOnly(_ context.Context, _ string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

// gateWikiStub 记录 publishDraftPages 到底动了哪些页。
type gateWikiStub struct {
	interfaces.WikiPageService
	pages map[string]*types.WikiPage
}

func (s *gateWikiStub) GetPageBySlug(_ context.Context, _ string, slug string) (*types.WikiPage, error) {
	p, ok := s.pages[slug]
	if !ok {
		return nil, nil
	}
	return p, nil
}

func (s *gateWikiStub) UpdatePageMeta(_ context.Context, page *types.WikiPage) error {
	page.Status = types.WikiPageStatusPublished
	s.pages[page.Slug] = page
	return nil
}

func newGateSvc(requireReview bool) (*wikiIngestService, *gateWikiStub) {
	kb := &types.KnowledgeBase{
		ID: "kb-gate", TenantID: 1,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
		WikiConfig:       &types.WikiConfig{RequireReview: requireReview},
	}
	stub := &gateWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {Slug: "entity/a", Status: types.WikiPageStatusDraft},
		"entity/b": {Slug: "entity/b", Status: types.WikiPageStatusDraft},
	}}
	svc := &wikiIngestService{
		kbService:   &gateKBStub{kb: kb},
		wikiService: stub,
	}
	return svc, stub
}

// TestPublishGateHoldsDraftPages 断言闸门开着时页面停在 draft。
func TestPublishGateHoldsDraftPages(t *testing.T) {
	svc, stub := newGateSvc(true)
	svc.publishDraftPages(context.Background(), "kb-gate", []string{"entity/a", "entity/b"})

	for slug, p := range stub.pages {
		require.Equal(t, types.WikiPageStatusDraft, p.Status,
			"闸门开着时 %s 必须留在 draft", slug)
	}
}

// TestPublishGateOffPublishesAutomatically 断言闸门关着时照旧自动发布。
//
// 这是所有存量知识库的默认行为 —— 闸门实现不能改变它。
func TestPublishGateOffPublishesAutomatically(t *testing.T) {
	svc, stub := newGateSvc(false)
	svc.publishDraftPages(context.Background(), "kb-gate", []string{"entity/a", "entity/b"})

	for slug, p := range stub.pages {
		require.Equal(t, types.WikiPageStatusPublished, p.Status,
			"闸门关着时 %s 必须自动发布", slug)
	}
}

// TestPublishGateDefaultsToOff 断言未配 wiki_config 的 KB 不受闸门影响。
func TestPublishGateDefaultsToOff(t *testing.T) {
	kb := &types.KnowledgeBase{
		ID: "kb-gate", TenantID: 1,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
	}
	stub := &gateWikiStub{pages: map[string]*types.WikiPage{
		"entity/a": {Slug: "entity/a", Status: types.WikiPageStatusDraft},
	}}
	svc := &wikiIngestService{kbService: &gateKBStub{kb: kb}, wikiService: stub}
	svc.publishDraftPages(context.Background(), "kb-gate", []string{"entity/a"})
	require.Equal(t, types.WikiPageStatusPublished, stub.pages["entity/a"].Status)
}
