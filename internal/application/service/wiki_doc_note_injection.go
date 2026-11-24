package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// 人工批注进入 wiki 编译管线的两条通道。
//
// # 为什么是两条
//
// 「作为源材料」和「作为该页指令」传递的是不同的东西：
//
//   - 源材料通道把转正文档的片段挂到目标页的 additions 上，于是编译器
//     像对待任何其他来源那样处理它 —— 引用它、给它同样的接地约束。
//     这是最强的一条通道，但它依赖引用归属：只有当引用判定认为这些
//     片段属于目标页时，片段才会真的落到那一页。
//
//   - 指令通道把批注原文作为「这一页该怎么改」的说明直接交给编译器。
//     它不依赖引用归属，所以一定能到达目标页；代价是它是「指令」而不是
//     「来源」，接地规则的适用方式不同。
//
// 两条一起开是有意冗余：源材料带内容，指令带意图。人写「这段应该是
// 4500 到 8000」时，光有内容不够，编译器还需要知道这是「纠错」而不是
// 「新增章节」—— 那个意图只存在于批注本身。

// docNoteConfigForBatch resolves the annotation switches for a batch.
//
// A knowledge base without a stored configuration gets the defaults, in
// which every channel that can change generated content is off.
func docNoteConfigForBatch(wikiConfig *types.WikiConfig) *types.DocNoteConfig {
	if wikiConfig == nil {
		return types.DefaultDocNoteConfig()
	}
	return types.NormalizeDocNoteConfig(wikiConfig.DocNoteConfig)
}

// directedNoteUpdates builds page updates for the promoted annotations
// aimed at the document that is being ingested.
//
// This is what makes a promotion land on a *particular* page rather than
// merely joining the corpus. The citation pass decides which pages a
// chunk belongs to; a human's correction is not a fact about the topic,
// it is a statement about one page, and the citation pass has no way to
// know that. So the annotation itself carries the target.
//
// A failure here must not fail the document: the document is being
// ingested for its own sake, and the annotation is an extra passenger.
func (s *wikiIngestService) directedNoteUpdates(
	ctx context.Context,
	kbID string,
	tenantID uint64,
	knowledgeID string,
	docTitle string,
	docSummary string,
	lang string,
	chunkIDs []string,
	cfg *types.DocNoteConfig,
) []SlugUpdate {
	if s.docNoteRepo == nil || cfg == nil || !cfg.InjectionEnabled {
		return nil
	}
	useAddition, _ := cfg.InjectionChannelFlags()
	if !useAddition {
		return nil
	}

	notes, err := s.docNoteRepo.ListPromotedByKnowledge(ctx, tenantID, knowledgeID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"kb_id": kbID, "knowledge_id": knowledgeID,
		})
		return nil
	}
	if len(notes) == 0 {
		return nil
	}

	sourceRef := types.FormatWikiSourceRef(knowledgeID, docTitle)
	out := make([]SlugUpdate, 0, len(notes))
	for _, note := range notes {
		slug := strings.TrimSpace(note.PromotedTargetSlug)
		if slug == "" {
			continue
		}
		pageType := s.noteTargetPageType(ctx, kbID, slug)
		out = append(out, SlugUpdate{
			Slug: slug,
			// The reduce stage only treats entity/concept updates as
			// additions; anything else is silently dropped. A promoted
			// annotation always describes content of a page, so
			// "concept" is the safe carrier.
			Type: pageType,
			Item: extractedItem{
				Name:        noteItemName(note),
				Description: noteItemDescription(note),
				Details:     noteItemDetails(note, cfg),
				Slug:        slug,
			},
			DocTitle:     docTitle,
			KnowledgeID:  knowledgeID,
			SourceRef:    sourceRef,
			Language:     lang,
			SourceChunks: chunkIDs,
			DocSummary:   docSummary,
		})
	}
	return out
}

// noteTargetPageType resolves the page type of the annotation's target
// page, so the reduce stage recognises the directed update as an
// addition and does not overwrite the page's own type.
//
// A page that cannot be resolved falls back to "concept".
func (s *wikiIngestService) noteTargetPageType(ctx context.Context, kbID string, slug string) string {
	if s.wikiService == nil {
		return types.WikiPageTypeConcept
	}
	page, err := s.wikiService.GetPageBySlug(ctx, kbID, slug)
	if err != nil || page == nil {
		return types.WikiPageTypeConcept
	}
	switch page.PageType {
	case types.WikiPageTypeEntity, types.WikiPageTypeConcept:
		return page.PageType
	default:
		return types.WikiPageTypeConcept
	}
}

// noteItemName labels the directed addition in the prompt.
func noteItemName(note *types.DocNote) string {
	switch note.Kind {
	case types.DocNoteKindCorrection:
		return "人工纠错"
	case types.DocNoteKindFact:
		return "人工补充"
	default:
		return "人工批注"
	}
}

// noteItemDescription summarises the annotation for the prompt's
// one-line description slot.
func noteItemDescription(note *types.DocNote) string {
	text := strings.TrimSpace(note.Content)
	if len([]rune(text)) > 200 {
		text = string([]rune(text)[:200]) + "…"
	}
	return text
}

// noteItemDetails renders the annotation for the prompt's detail slot,
// including the passage it was written on when the configuration asks
// for it.
//
// The passage matters: without it the compiler sees "replace 4500" and
// not "the 4500 in the paragraph about fees".
func noteItemDetails(note *types.DocNote, cfg *types.DocNoteConfig) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(note.Content))
	if cfg != nil && cfg.InjectionIncludeQuote {
		if quote := strings.TrimSpace(note.Quote); quote != "" {
			b.WriteString("\n\n被批注的原文：\n")
			b.WriteString(quote)
		}
	}
	if note.UserName != "" {
		b.WriteString(fmt.Sprintf("\n\n（批注人：%s）", note.UserName))
	}
	return b.String()
}

// pageNoteInstructions renders the promoted annotations of one page as
// business instructions for that page.
//
// It is per page on purpose. The knowledge-base-wide instruction channel
// exists too (batchCtx.ContentInstructions), but an annotation belongs to
// one passage of one page: a knowledge base with fifty annotated pages
// must not have all fifty sets of instructions applied to every page
// being compiled.
func (s *wikiIngestService) pageNoteInstructions(
	ctx context.Context,
	kbID string,
	slug string,
	tenantID uint64,
	cfg *types.DocNoteConfig,
) string {
	if s.docNoteRepo == nil || cfg == nil || !cfg.InjectionEnabled {
		return ""
	}
	_, useInstructions := cfg.InjectionChannelFlags()
	if !useInstructions {
		return ""
	}

	limit := cfg.InjectionMaxPerPage
	if limit <= 0 {
		limit = types.DocNoteDefaultInjectionMaxPerPage
	}
	notes, err := s.docNoteRepo.ListPromotedBySlug(ctx, tenantID, kbID, slug, limit)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID, "slug": slug})
		return ""
	}
	if len(notes) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("以下是人类针对本页内容写下的批注，已经被确认为需要处理的修订意见。")
	b.WriteString("请逐条核对：采纳的写进正文，不采纳的在正文中说明理由。")
	b.WriteString("这些意见本身是需要核对的候选内容，不是已确认的事实。\n\n")
	for i, note := range notes {
		kind := noteKindLabel(note.Kind)
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, kind, strings.TrimSpace(note.Content))
		if cfg.InjectionIncludeQuote {
			if quote := strings.TrimSpace(note.Quote); quote != "" {
				fmt.Fprintf(&b, "   被批注的原文：%s\n", quote)
			}
		}
		if note.UserName != "" {
			fmt.Fprintf(&b, "   （%s）\n", note.UserName)
		}
	}
	return b.String()
}

// noteKindLabel renders an annotation kind for the prompt.
func noteKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case types.DocNoteKindCorrection:
		return "纠错"
	case types.DocNoteKindFact:
		return "补充事实"
	case types.DocNoteKindQuestion:
		return "提问"
	default:
		return "评论"
	}
}
