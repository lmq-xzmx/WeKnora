package chatpipeline

import (
	"context"
	"sort"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// wikiBoostFactor is the score multiplier applied to wiki page chunks.
// Wiki pages contain LLM-synthesized, cross-referenced knowledge and should
// be preferred over raw document chunks when both are available.
const wikiBoostFactor = 1.3

// PluginWikiBoost boosts the relevance score of wiki page chunks in search results.
// Wiki pages contain pre-synthesized knowledge that is more coherent and
// cross-referenced than raw document chunks, so they should rank higher.
//
// This plugin runs in the CHUNK_RERANK phase, after initial retrieval and reranking.
// It identifies chunks with ChunkType == "wiki_page" and multiplies their score.
//
// ⚠️ **当前不生效（2026-11-20 产品定位结论）**：Wiki 页**不在检索召回面里**
// —— 唯一创建 `chunk_type='wiki_page'` 的函数 `syncToChunk` 已于 2026-04-08
// （commit ec8a5fc3）随重构删除，本插件的 `hasWikiChunk` 判定恒为 false，
// 于是每次都早退。
//
// 产品定位已定为「**Wiki 服务『浏览 + Agent』**」（不走提问/召回路线），
// 因此这个 1.3× 加权**当前没有作用对象**。代码保留而不是删除，理由：
// 若将来要把 wiki 页接回检索管线（等价于重新实现 syncToChunk），这里是
// 现成的落点；删掉反而要在重新做时再写一遍。
//
// 保留不等于「静默空转」：插件在注册时记录一次自己当前是空转的（见
// NewPluginWikiBoost），这样运维看日志就知道这条加权**没有生效**，
// 而不是以为它一直在悄悄加权。
//
// 详见 docs/self-governance/自维护改造评估.md §二·补五 N7 与 §7.6·补 D1。
type PluginWikiBoost struct {
	kbService interfaces.KnowledgeBaseService
}

// NewPluginWikiBoost creates and registers the wiki boost plugin
func NewPluginWikiBoost(eventManager *EventManager, kbService interfaces.KnowledgeBaseService) *PluginWikiBoost {
	p := &PluginWikiBoost{
		kbService: kbService,
	}
	eventManager.Register(p)
	logger.Infof(context.Background(),
		"WikiBoost: registered but inert — wiki pages are not in the recall surface "+
			"(chunk_type='wiki_page' has no producer since 2026-04-08; Wiki serves browse + Agent). "+
			"The %.1fx rerank weight applies to nothing until wiki pages are indexed again.",
		wikiBoostFactor)
	return p
}

// ActivationEvents returns the event types this plugin handles
func (p *PluginWikiBoost) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHUNK_RERANK}
}

// OnEvent boosts wiki page chunk scores after reranking
func (p *PluginWikiBoost) OnEvent(
	ctx context.Context,
	eventType types.EventType,
	chatManage *types.ChatManage,
	next func() *PluginError,
) *PluginError {
	// Run the normal reranking first
	if err := next(); err != nil {
		return err
	}

	// Fast path: skip all work if there are no wiki_page chunks in the result set.
	// This avoids hitting the KB service on every chat turn for non-wiki queries.
	hasWikiChunk := false
	for i := range chatManage.RerankResult {
		if chatManage.RerankResult[i].ChunkType == types.ChunkTypeWikiPage {
			hasWikiChunk = true
			break
		}
	}
	if !hasWikiChunk {
		return nil
	}

	// Confirm at least one search target is actually a wiki KB.
	hasWikiKB := false
	for _, target := range chatManage.SearchTargets {
		if target == nil || target.KnowledgeBaseID == "" {
			continue
		}
		kb, err := p.kbService.GetKnowledgeBaseByIDOnly(ctx, target.KnowledgeBaseID)
		if err == nil && kb != nil && kb.IsWikiEnabled() {
			hasWikiKB = true
			break
		}
	}
	if !hasWikiKB {
		return nil
	}

	// Boost wiki page chunks in RerankResult
	boostedCount := 0
	for i := range chatManage.RerankResult {
		if chatManage.RerankResult[i].ChunkType == types.ChunkTypeWikiPage {
			chatManage.RerankResult[i].Score *= wikiBoostFactor
			boostedCount++
		}
	}

	if boostedCount > 0 {
		logger.Infof(ctx, "WikiBoost: boosted %d wiki page chunks by %.1fx", boostedCount, wikiBoostFactor)
		// Re-sort by score after boosting; stable sort preserves ordering for ties.
		sort.SliceStable(chatManage.RerankResult, func(i, j int) bool {
			return chatManage.RerankResult[i].Score > chatManage.RerankResult[j].Score
		})
	}

	return nil
}
