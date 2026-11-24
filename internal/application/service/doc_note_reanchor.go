package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// 批注的重挂载 —— 正文被改写之后，把批注重新接回它的落点。
//
// # 问题
//
// 批注的锚点是块正文的哈希。哈希有个不便的性质：那段话一旦被改写，
// 哈希就变了，锚点失效。批注没有丢，但失去了落点——页面上不再显示它的
// 角标，人也看不出它曾经说过什么。
//
// 这不是假设。源文档一改，引用它的页面就会重编译（这是知识库本来就有的
// 闭环），正文一重写，锚点就失效一次。批注越多，掉得越多，而且掉得
// 悄无声息——没有报错，没有异常，只是东西不见了。
//
// # 职责划分
//
// 后端不做「精确贴位」，只回答两个问题：
//
//	这段话还在不在？—— 在，就更新它的快照；不在，标成「待复核」。
//
// 精确贴位由前端做，因为前端的「块」是 DOM 节点，后端的「块」是
// Markdown 段落，两边的切分标准根本不同。后端硬算一个哈希出来，
// 前端永远匹配不上。
//
// 前端的贴位顺序是：先按块 id 精确匹配，失败再按快照做文本相似匹配，
// 都失败就把这条批注列进「待复核」——**它永远不会悄悄消失**。

// reanchorTargetResult 是一次重挂载的结果。
type reanchorTargetResult struct {
	// Reanchored 是找到了新落点、快照已更新的批注数。
	Reanchored int
	// Staled 是判定为「段落已不在」的批注数。
	Staled int
}

// reanchorNotesForTarget 在正文改写后重新判断批注的落点。
//
// repo 是注解仓储；这个函数刻意不挂在某个 service 上，因为写页面和写
// 文档是两条路径，它们都要用它，而它们互不依赖。
func reanchorNotesForTarget(
	ctx context.Context,
	repo interfaces.DocNoteRepository,
	tenantID uint64,
	kbID string,
	targetType string,
	targetID string,
	newBody string,
	threshold float64,
) (reanchorTargetResult, error) {
	var result reanchorTargetResult
	if repo == nil || strings.TrimSpace(targetID) == "" || strings.TrimSpace(newBody) == "" {
		return result, nil
	}

	notes, err := repo.ListOpenByTargetForReanchor(ctx, tenantID, kbID, targetType, targetID, 200)
	if err != nil {
		return result, err
	}
	if len(notes) == 0 {
		return result, nil
	}

	for _, note := range notes {
		snapshot := strings.TrimSpace(note.AnchorText)
		if snapshot == "" {
			// 没有快照就没有找回的依据。旧数据在迁移前写入，可能没有。
			// 这种批注保持原状，不去动它。
			continue
		}

		blockText, score, ok := types.DocNoteLocateBlockText(newBody, snapshot, threshold)
		if !ok {
			// 这段话已经不在正文里了。标成「待复核」而不是删掉：
			// 它记着的也许仍然重要，只是失去了上下文，需要人来看一眼。
			if err := repo.SetStatus(ctx, tenantID, note.ID, types.DocNoteStatusStale, ""); err != nil {
				logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": note.ID})
				continue
			}
			result.Staled++
			continue
		}

		if blockText == note.AnchorText {
			// 落点没变，只是正文里别的地方变了。不用动。
			continue
		}
		if err := repo.SetAnchorText(ctx, tenantID, note.ID, blockText); err != nil {
			logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": note.ID})
			continue
		}
		result.Reanchored++
		logger.Infof(ctx,
			"[doc-note] re-anchored note %s on %s/%s (similarity %.2f)",
			note.ID, targetType, targetID, score)
	}

	return result, nil
}

// reanchorNotesForPage is the wiki-page flavour of the re-anchoring pass.
//
// It is called after a page's body is rewritten, which happens on every
// recompilation and on every manual edit. Those are exactly the moments
// when a content-hash anchor stops pointing at anything.
func (s *wikiPageService) reanchorNotesForPage(
	ctx context.Context,
	page *types.WikiPage,
	newContent string,
) {
	if s.docNoteRepo == nil || page == nil {
		return
	}
	threshold := s.docNoteReanchorThreshold(ctx, page.KnowledgeBaseID)
	res, err := reanchorNotesForTarget(
		ctx,
		s.docNoteRepo,
		page.TenantID,
		page.KnowledgeBaseID,
		types.DocNoteTargetWikiPage,
		page.ID,
		newContent,
		threshold,
	)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"kb_id": page.KnowledgeBaseID, "slug": page.Slug,
		})
		return
	}
	if res.Reanchored > 0 || res.Staled > 0 {
		logger.Infof(ctx,
			"[doc-note] page %s re-anchored: %d moved, %d stale",
			page.Slug, res.Reanchored, res.Staled)
	}
}

// docNoteReanchorThreshold reads the similarity threshold from the
// knowledge base's annotation switches.
func (s *wikiPageService) docNoteReanchorThreshold(ctx context.Context, kbID string) float64 {
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil || kb == nil || kb.WikiConfig == nil {
		return types.DocNoteMatchThreshold
	}
	cfg := types.NormalizeDocNoteConfig(kb.WikiConfig.DocNoteConfig)
	if !cfg.ReanchorEnabled {
		return types.DocNoteMatchThreshold
	}
	if cfg.ReanchorSimilarity > 0 {
		return cfg.ReanchorSimilarity
	}
	return types.DocNoteMatchThreshold
}

// applyRevisionToSource writes a human revision into the source document
// the annotation was written on.
//
// # 形状
//
// The original text stays exactly where it was. A signed, dated revision
// line goes below it:
//
//	费用约 4000 元。
//
//	> **[修订 2026-11-24 · 张工]** 费用区间应为 4500–8000
//
// # 为什么不是直接替换
//
// 直接替换也能消除矛盾，但改了就看不出原来是什么、为什么改。一旦有人
// 质疑这条数据，没有任何东西可以回溯——批注是唯一的说理，而批注是可以
// 被删的。保留原文 + 挂一条修订，两件事同时做到：模型在同一段里读到
// 「原文 + 明确标注了谁在何时改的修订」，不会把两个说法当两个独立来源
// 来摇摆；人也能一眼看出谁改过、改错了还能手工去掉那一行。
//
// # 适用范围
//
// Only manual documents. An uploaded file's body lives in object storage;
// rewriting it means regenerating the file, re-parsing and re-embedding
// it. The manual path is the one where the body is a field we can edit.
//
// # 后续
//
// Saving the document re-chunks and re-embeds it, and the knowledge
// pipeline re-queues it for wiki ingestion. Pages that cite it are marked
// stale and recompiled by the existing closed loop. Nothing extra is
// needed to make the revision reach the pages: the document itself
// changed, and the rest follows from that.
func (s *docNoteService) applyRevisionToSource(
	ctx context.Context,
	kbID string,
	note *types.DocNote,
	authorName string,
) error {
	if note.TargetType != types.DocNoteTargetKnowledge {
		return apperrors.NewBadRequestError("只能把批注修订到知识库文档上")
	}
	// 写回原文要过写权限这一关。
	//
	// 路由上只有读 guard —— 「转正要不要写权限」是知识库级的开关，路由
	// 注册时还不知道它。但真正改写源文档是写操作，必须有写 grant。
	//
	// 所以这里在已经通过 canWriteKB 授权之后，补一个只针对这一个知识库
	// 的执行 grant：它是「一次已准入操作的继续」，不是给请求的授权。
	kb, kbErr := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if kbErr != nil || kb == nil {
		return apperrors.NewForbiddenError("无权修改该知识库")
	}
	writeCtx, grantErr := access.WithKBTaskWrite(ctx, kb, kb.TenantID)
	if grantErr != nil {
		return apperrors.NewForbiddenError("无权修改该知识库")
	}
	ctx = writeCtx

	source, err := s.knowledgeService.GetKnowledgeByID(ctx, note.TargetID)
	if err != nil || source == nil {
		return apperrors.NewBadRequestError("被批注的文档不存在")
	}
	if !source.IsManual() {
		return apperrors.NewBadRequestError(
			"该文档是上传的文件，正文不支持在线修订。请上传修订版，或改用「转正为独立文档」")
	}
	meta, err := source.ManualMetadata()
	if err != nil || meta == nil || strings.TrimSpace(meta.Content) == "" {
		return apperrors.NewBadRequestError("该文档没有可修订的正文")
	}

	body := meta.Content
	snapshot := strings.TrimSpace(note.AnchorText)
	if snapshot == "" {
		snapshot = strings.TrimSpace(note.Quote)
	}
	if snapshot == "" {
		return apperrors.NewBadRequestError("这条批注没有记录原文，无法定位修订位置")
	}

	threshold := s.reanchorThreshold(ctx, kbID)
	idx, score, ok := types.DocNoteLocateBlock(body, snapshot, threshold)
	if !ok {
		return apperrors.NewBadRequestError(
			"在原文中找不到被批注的那一段（相似度 " +
				formatSimilarity(score) + "）。它可能已被改写，请重新选中要修订的段落。")
	}
	blocks := types.DocNoteSplitBlocks(body)
	block := blocks[idx]

	revisionText := strings.TrimSpace(note.Content)
	if revisionText == "" {
		return apperrors.NewBadRequestError("批注内容为空，无法作为修订意见写入")
	}

	// 修订意见里如果带了引文，去掉——引文已经在正文里了，重复一遍会让
	// 原文和修订读起来像两段各说各话的话。
	revisionText = stripQuoteEcho(revisionText, note.Quote)

	now := time.Now()
	revisionLine := types.FormatDocRevisionLine(now, authorName, revisionText)

	// 修订行插在原块**之后**，原文一字不动。
	//
	// 这一点是整个设计的支点：原文还在，读者看到的是「这段话被谁在
	// 什么时候改成什么了」，而不是一段被抹去痕迹的新文字。模型在同一段
	// 里读到原文和修订，也不会把两个说法当成两个独立来源来摇摆。
	newBody := body[:block.End] + "\n\n" + revisionLine + body[block.End:]

	payload := &types.ManualKnowledgePayload{
		Title:   source.Title,
		Content: newBody,
		Status:  types.ManualKnowledgeStatusPublish,
	}
	if _, err := s.knowledgeService.UpdateManualKnowledge(ctx, source.ID, payload); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": note.ID})
		return apperrors.NewBadRequestError("写入修订失败：" + err.Error())
	}

	// 记下修订落到了哪里：将来原文再被改写，还能顺着这个 id 找回来。
	if err := s.repo.SetApplied(ctx, note.TenantID, note.ID, now, note.BlockID); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"note_id": note.ID})
	}
	// 批注的落点也更新成修订后那段的文本——它现在描述的是同一段。
	_ = s.repo.SetAnchorText(ctx, note.TenantID, note.ID, block.Text)

	logger.Infof(ctx,
		"[doc-note] applied revision from note %s to knowledge %s (similarity %.2f)",
		note.ID, source.ID, score)
	return nil
}

// stripQuoteEcho removes the quoted passage from the revision text.
//
// The note usually repeats the passage it is about ("4000 is wrong, it
// should be 4500-8000"). Writing that quote into the revision line would
// make the document read as two paragraphs arguing with each other,
// when the revision is meant to be the corrected statement.
func stripQuoteEcho(revision string, quote string) string {
	quote = strings.TrimSpace(quote)
	if quote == "" {
		return revision
	}
	revision = strings.ReplaceAll(revision, quote, "")
	revision = strings.TrimSpace(revision)
	// 去掉因为删掉引文而留下的空括号与多余标点。
	revision = strings.ReplaceAll(revision, "（  ）", "")
	revision = strings.ReplaceAll(revision, "()", "")
	revision = strings.TrimSpace(revision)
	if revision == "" {
		return "（修订说明见批注）"
	}
	return revision
}

// formatSimilarity renders a similarity score for a human-facing message.
func formatSimilarity(score float64) string {
	return strconv.FormatFloat(score, 'f', 2, 64)
}
