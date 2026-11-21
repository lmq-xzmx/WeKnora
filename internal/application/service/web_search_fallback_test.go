package service

import (
	"context"
	"errors"
	"testing"

	infra "github.com/Tencent/WeKnora/internal/infrastructure/web_search"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// ── 测试替身 ──────────────────────────────────────────────────────

// scriptedProvider 按预设返回结果或错误。
type scriptedProvider struct {
	name    string
	results []*types.WebSearchResult
	err     error
	calls   int
}

func (p *scriptedProvider) Name() string { return p.name }
func (p *scriptedProvider) Search(context.Context, string, int, bool) ([]*types.WebSearchResult, error) {
	p.calls++
	if p.err != nil {
		return nil, p.err
	}
	return p.results, nil
}

// fallbackRepo 只实现 List（回退要用）与 GetByID（首选要用）。
type fallbackRepo struct {
	interfaces.WebSearchProviderRepository
	entities []*types.WebSearchProviderEntity
}

func (r fallbackRepo) GetByID(
	_ context.Context, tenantID uint64, id string,
) (*types.WebSearchProviderEntity, error) {
	for _, e := range r.entities {
		if e.ID == id {
			return e, nil
		}
	}
	return nil, nil
}

func (r fallbackRepo) List(context.Context, uint64) ([]*types.WebSearchProviderEntity, error) {
	return r.entities, nil
}

func result(title string) *types.WebSearchResult {
	return &types.WebSearchResult{Title: title, URL: "https://example.com/" + title}
}

// newFallbackService 搭一个带 primary / secondary 两个 provider 的服务。
func newFallbackService(
	primary, secondary *scriptedProvider, fallbackEnabled bool, maxAttempts int,
) *WebSearchService {
	r := infra.NewRegistry()
	r.Register("primary", func(types.WebSearchProviderParameters) (interfaces.WebSearchProvider, error) {
		return primary, nil
	})
	r.Register("secondary", func(types.WebSearchProviderParameters) (interfaces.WebSearchProvider, error) {
		return secondary, nil
	})
	repo := fallbackRepo{entities: []*types.WebSearchProviderEntity{
		{ID: "p1", TenantID: 7, Provider: "primary", Name: "primary"},
		{ID: "p2", TenantID: 7, Provider: "secondary", Name: "secondary"},
	}}
	return &WebSearchService{
		registry:            r,
		providerRepo:        repo,
		timeout:             5,
		fallbackEnabled:     fallbackEnabled,
		fallbackMaxAttempts: maxAttempts,
	}
}

// ── 用例 ──────────────────────────────────────────────────────────

// 首选返回 0 条 → 退到备选，并返回备选的结果。
func TestWebSearchFallsBackWhenPrimaryReturnsNoResults(t *testing.T) {
	primary := &scriptedProvider{name: "primary"}
	secondary := &scriptedProvider{name: "secondary", results: []*types.WebSearchResult{result("fallback")}}
	s := newFallbackService(primary, secondary, true, 2)

	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	results, err := s.Search(ctx, "p1", types.DefaultWebSearchConfig(), "query")

	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "fallback", results[0].Title)
	require.Equal(t, 1, primary.calls)
	require.Equal(t, 1, secondary.calls)
}

// 首选出错 → 同样退到备选。
func TestWebSearchFallsBackWhenPrimaryErrors(t *testing.T) {
	primary := &scriptedProvider{name: "primary", err: errors.New("upstream timeout")}
	secondary := &scriptedProvider{name: "secondary", results: []*types.WebSearchResult{result("fallback")}}
	s := newFallbackService(primary, secondary, true, 2)

	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	results, err := s.Search(ctx, "p1", types.DefaultWebSearchConfig(), "query")

	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "fallback", results[0].Title)
}

// 首选有结果 → **不**碰备选（不白花一次外部调用）。
func TestWebSearchDoesNotFallBackWhenPrimarySucceeds(t *testing.T) {
	primary := &scriptedProvider{name: "primary", results: []*types.WebSearchResult{result("primary")}}
	secondary := &scriptedProvider{name: "secondary", results: []*types.WebSearchResult{result("fallback")}}
	s := newFallbackService(primary, secondary, true, 2)

	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	results, err := s.Search(ctx, "p1", types.DefaultWebSearchConfig(), "query")

	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "primary", results[0].Title)
	require.Equal(t, 0, secondary.calls)
}

// 回退关闭 → 行为与从前一致：首选空结果就返回空，不碰备选。
func TestWebSearchNoFallbackWhenDisabled(t *testing.T) {
	primary := &scriptedProvider{name: "primary"}
	secondary := &scriptedProvider{name: "secondary", results: []*types.WebSearchResult{result("fallback")}}
	s := newFallbackService(primary, secondary, false, 2)

	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	results, err := s.Search(ctx, "p1", types.DefaultWebSearchConfig(), "query")

	require.NoError(t, err)
	require.Empty(t, results)
	require.Equal(t, 0, secondary.calls)
}

// 首选与备选都空 → 返回空结果而不是报错（agent 看到「没搜到」，与从前一致）。
func TestWebSearchReturnsEmptyWhenEveryProviderFails(t *testing.T) {
	primary := &scriptedProvider{name: "primary"}
	secondary := &scriptedProvider{name: "secondary"}
	s := newFallbackService(primary, secondary, true, 2)

	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	results, err := s.Search(ctx, "p1", types.DefaultWebSearchConfig(), "query")

	require.NoError(t, err)
	require.Empty(t, results)
}
