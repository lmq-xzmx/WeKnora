package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// P1-3：台账 → 编译的回灌。
//
// 这是整个「越用越自整理」闭环的最后一环，也是价值最高的一条改造：
// 台账（P1-2）把 lint 检出的问题**存下来**，回灌（P1-3）把它们**喂回
// 编译管道**，让下一次 ingest 顺手把问题改掉。
//
// 注入点是现成的：`WikiBatchContext.ContentInstructions` 与
// `ExtractionInstructions` 最终经 `types.AppendCustomPromptInstructions`
// 拼进提示词（wiki_ingest.go:2699-2710），所以回灌不需要改任何提示词
// 模板。
//
// ## 为什么要分类
//
// 五类问题对管道的含义完全不同，混在一起说等于没说：
//
//   - broken_link（页面指向了不存在的页）→ **抽取侧**的机会：让 Pass 0
//     优先把「被引用但缺失」的 slug 抽出来，缺失页就被补上了；
//   - orphan_page（页面没有任何入链）→ **撰写侧**的机会：让 Reduce 在
//     写到相关页面时补上 [[slug]]；
//   - missing_cross_ref（提到了实体却没链接）→ **撰写侧**：补链接；
//   - empty_content（页面几乎是空的）→ **撰写侧**：写实质内容；
//   - stale_ref（引用了已删除的源文档）→ **撰写侧**：只引用活着的来源。
//
// ## 边界（为什么必须有上限）
//
// 回灌指令是要塞进 LLM 提示词的，成本与注意力都是有限的：
//
//   - 每类最多 lintBackfillPerTypeLimit 条；
//   - 总量最多 lintBackfillTotalLimit 条；
//   - 超出部分**不静默丢弃**：数量会写进日志，台账里仍然是全量。
//
// 一个 5,000 个断链的库不可能靠提示词修好 —— 那种规模要靠 AutoFix
// （确定性、结构性的修复），回灌只负责「顺手改一点」。

// lintBackfillPerTypeLimit 是每一类问题注入提示词的最大条数。
const lintBackfillPerTypeLimit = 12

// lintBackfillTotalLimit 是注入提示词的总条数上限。
const lintBackfillTotalLimit = 40

// lintBackfillScanLimit 是每次摄入从台账读取的 open finding 条数上限。
//
// 比注入上限大，是为了在「台账里有很多问题」时仍然能按类型公平取样
// （ListOpen 按严重度排序，前 N 条可能全是一个类型）。
const lintBackfillScanLimit = 200

// WikiLintBackfill 是从台账翻译出来的回灌指令。
type WikiLintBackfill struct {
	// ExtractionInstructions 注入 Pass 0（候选页抽取）。
	ExtractionInstructions string
	// ContentInstructions 注入 Reduce / Summary（页面撰写）。
	ContentInstructions string
	// Used 是被采用的 finding 条数（超出上限的没有进来）。
	Used int
	// Total 是台账里 open finding 的总条数。
	Total int
}

// Empty 报告回灌指令是否为空。
func (b WikiLintBackfill) Empty() bool {
	return strings.TrimSpace(b.ExtractionInstructions) == "" &&
		strings.TrimSpace(b.ContentInstructions) == ""
}

// buildWikiLintBackfill 把 open findings 翻译成提示词指令。
//
// 结果是确定的：findings 先按 (issue_type, slug, target_slug) 排序，
// 再按类取前 N 条 —— 同样的台账永远产出同样的提示词，便于复现与对比。
func buildWikiLintBackfill(findings []*types.WikiLintFinding) WikiLintBackfill {
	if len(findings) == 0 {
		return WikiLintBackfill{}
	}

	sorted := make([]*types.WikiLintFinding, 0, len(findings))
	for _, f := range findings {
		if f != nil && f.IsOpen() {
			sorted = append(sorted, f)
		}
	}
	if len(sorted) == 0 {
		return WikiLintBackfill{}
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].IssueType != sorted[j].IssueType {
			return sorted[i].IssueType < sorted[j].IssueType
		}
		if sorted[i].Slug != sorted[j].Slug {
			return sorted[i].Slug < sorted[j].Slug
		}
		return sorted[i].TargetSlug < sorted[j].TargetSlug
	})

	byType := map[string][]*types.WikiLintFinding{}
	for _, f := range sorted {
		byType[f.IssueType] = append(byType[f.IssueType], f)
	}

	budget := lintBackfillTotalLimit
	used := 0
	take := func(issueType string) []*types.WikiLintFinding {
		list := byType[issueType]
		if len(list) == 0 {
			return nil
		}
		if len(list) > lintBackfillPerTypeLimit {
			list = list[:lintBackfillPerTypeLimit]
		}
		if len(list) > budget {
			list = list[:budget]
		}
		budget -= len(list)
		used += len(list)
		return list
	}

	var extraction, content []string

	// ---- 抽取侧：补齐「被引用但缺失」的页面 ----
	if list := take(string(LintIssueBrokenLink)); len(list) > 0 {
		targets := make([]string, 0, len(list))
		seen := map[string]bool{}
		for _, f := range list {
			if f.TargetSlug == "" || seen[f.TargetSlug] {
				continue
			}
			seen[f.TargetSlug] = true
			targets = append(targets, f.TargetSlug)
		}
		if len(targets) > 0 {
			extraction = append(extraction, fmt.Sprintf(
				"以下 slug 已被知识库中的其他页面引用，但当前并不存在：%s。\n"+
					"如果本文档确实涉及对应概念，请以**完全相同的 slug** 将其抽取为候选页（用于补齐这些缺失页）；"+
					"若本文档并未涉及，则不要提及。",
				strings.Join(targets, ", ")))
		}
	}

	// ---- 撰写侧：给孤儿页补入链 ----
	if list := take(string(LintIssueOrphanPage)); len(list) > 0 {
		slugs := backfillSlugs(list)
		if len(slugs) > 0 {
			content = append(content, fmt.Sprintf(
				"以下页面目前没有任何入链（是知识库里的孤岛）：%s。\n"+
					"当你写到与之相关的页面时，请用 [[slug]] 引用它们，为它们建立入链。",
				strings.Join(slugs, ", ")))
		}
	}

	// ---- 撰写侧：补上缺失的交叉引用 ----
	if list := take(string(LintIssueMissingCrossRef)); len(list) > 0 {
		pairs := make([]string, 0, len(list))
		for _, f := range list {
			if f.TargetSlug == "" {
				continue
			}
			pairs = append(pairs, fmt.Sprintf("%s → %s", f.Slug, f.TargetSlug))
		}
		if len(pairs) > 0 {
			content = append(content, fmt.Sprintf(
				"以下页面提到了某个实体却没有链接过去：%s。\n"+
					"在撰写时补上对应的 [[slug]] 链接。",
				strings.Join(pairs, ", ")))
		}
	}

	// ---- 撰写侧：内容过短的页面 ----
	if list := take(string(LintIssueEmptyContent)); len(list) > 0 {
		slugs := backfillSlugs(list)
		if len(slugs) > 0 {
			content = append(content, fmt.Sprintf(
				"以下页面的内容几乎为空（是空壳）：%s。\n"+
					"如果你本次要写这些页面，请写出有实质内容的正文（至少几百字），不要留下空壳。",
				strings.Join(slugs, ", ")))
		}
	}

	// ---- 撰写侧：来源已失效的页面 ----
	if list := take(string(LintIssueStaleRef)); len(list) > 0 {
		slugs := backfillSlugs(list)
		if len(slugs) > 0 {
			content = append(content, fmt.Sprintf(
				"以下页面的来源文档已被删除：%s。\n"+
					"改写这些页面时只引用仍然存在的来源，不要复述已删除文档的内容。",
				strings.Join(slugs, ", ")))
		}
	}

	return WikiLintBackfill{
		ExtractionInstructions: strings.Join(extraction, "\n\n"),
		ContentInstructions:    strings.Join(content, "\n\n"),
		Used:                   used,
		Total:                  len(sorted),
	}
}

// backfillSlugs 抽出 finding 的页面 slug（去重、保序）。
func backfillSlugs(findings []*types.WikiLintFinding) []string {
	out := make([]string, 0, len(findings))
	seen := map[string]bool{}
	for _, f := range findings {
		if f.Slug == "" || seen[f.Slug] {
			continue
		}
		seen[f.Slug] = true
		out = append(out, f.Slug)
	}
	return out
}

// mergeBackfillInstructions 把回灌指令接在 KB 自定义指令之后。
//
// 顺序是有意的：KB 自定义指令是「业务口径」，回灌指令是「本次要顺手
// 修的东西」。回灌放在后面，避免业务指令把回灌顶掉（模型对提示词
// 末尾的指令更敏感），但两者用不同的标签，模型能分辨来源。
func mergeBackfillInstructions(kbInstructions string, backfill string) string {
	kbInstructions = strings.TrimSpace(kbInstructions)
	backfill = strings.TrimSpace(backfill)
	switch {
	case backfill == "":
		return kbInstructions
	case kbInstructions == "":
		return backfill
	default:
		return kbInstructions + "\n\n" + backfill
	}
}

// lintBackfill 读取台账里的 open findings 并翻译成回灌指令。
//
// 台账读不出来时返回空回灌（不阻断摄入）—— 回灌是增强项，管道在没有
// 台账时也必须照常工作。
func (s *wikiIngestService) lintBackfill(ctx context.Context, kbID string) WikiLintBackfill {
	if s.lintFindingRepo == nil {
		return WikiLintBackfill{}
	}
	findings, err := s.lintFindingRepo.ListOpen(ctx, kbID, lintBackfillScanLimit)
	if err != nil {
		logger.Warnf(ctx, "wiki ingest: read lint findings for %s failed: %v", kbID, err)
		return WikiLintBackfill{}
	}
	backfill := buildWikiLintBackfill(findings)
	if backfill.Used > 0 {
		logger.Infof(ctx, "wiki ingest: backfilling %d/%d lint findings into prompts for KB %s",
			backfill.Used, backfill.Total, kbID)
	}
	return backfill
}
