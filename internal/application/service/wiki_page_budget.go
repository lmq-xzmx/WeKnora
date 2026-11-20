package service

// P1-6：`max_pages_per_ingest` 硬上限。
//
// 这个旋钮在 `WikiConfig` 里定义了、前端能存能读、swagger 里有，但后端
// **从来没有消费者**（见 docs/self-governance/自维护改造评估.md §二·补四 N4）——
// 也就是说「在 KB 上把单批产出页数设成 20」此前完全不生效，管道照样一次
// 产出全部页。本文件补上这个消费者。
//
// ## 语义
//
// `WikiConfig.MaxPagesPerIngest` 的注释写的是「limits pages created/updated
// per ingest operation (0 = no limit)」。原始设计意图见
// docs/self-governance/原始对话-weknora自管理.md:804：
//
//	`max_pages_per_ingest`（默认 0 = 不限）——设一个上限，防止一份长文档
//	炸出几百个页面。
//
// 也就是说，**一次 ingest = 一份文档的摄入**，上限的作用对象是「这份文档
// 能产出多少个 wiki 页」。
//
// ## 为什么在候选页阶段截断，而不是在 Reduce 之后
//
// 每个候选页后面还跟着两次 LLM 调用：
//
//  1. 引文标注（classifyChunkCitations，把 chunk id 挂到候选 slug 上）；
//  2. Reduce（把候选页真正写出来）。
//
// 所以上限必须在**候选页阶段**生效才真的省钱 —— 等 Reduce 之后再截，
// LLM 的钱已经花掉了，而被砍掉的那一页还会留下一条 Reduce 记录。
//
// ## 截断掉的东西去了哪里
//
// 没有了 —— 被截断的候选页**不会产生任何 wiki 页**。这是刻意的：
// 这个旋钮是**成本闸门**，不是「排队器」。若改成「延后到下一批」，就必须
// 把源文档重新入队并重跑一遍 Map（又一次 LLM），既不省钱，又会引入
// 「重投」这个本项目一直在消除的成本项（§3.7 / §3.15 第 3 条）。
//
// 因此截断必须**显式可见**：条数写进 MapStats（trace 里看得到），
// 并且打一条 warning 日志。静默丢知识是不可接受的。
//
// ## summary 页的名额
//
// 文档自己的 summary 页**永远保留**，并且**占 1 个名额**。这样
// 「单次摄入产出的页数 ≤ 上限」在字面上成立，同时不会出现
// 「文档进了库却没有 summary 页」的半摄入状态（那会让 entity/concept
// 页面挂在一个不存在的根节点下）。
//
// ## 上限的作用范围（重要）
//
// 上限只约束**这份文档要创建的候选页**（entity / concept）。
//
// **重解析产生的 retract 更新不在上限内** —— 理由：retract 是把这份文档
// 之前的贡献从已有页面里**摘掉**，它减少页面内容而不是制造页面。若把
// retract 也纳入上限，被截断的 retract 就再也执行不到，页面里会留下
// 永远清不掉的陈旧内容 —— 而陈旧内容正是本项目要治理的东西
//（§四 P1-4a 的 stale_ref 分支就是为它准备的）。
//
// 代价要说清楚：一份被反复重解析的长文档，retract 侧的 Reduce 调用
// **不受这个旋钮约束**。若要连这一侧也封顶，需要另设一个「单文档
// 最大 retract 数」的旋钮 —— 那是另一个设计问题，本次不做。

// capExtractedPages 按 max_pages_per_ingest 截断候选页集合。
//
// 返回值：截断后的 entity 列表、concept 列表、以及被砍掉的条数。
//
// 保留策略是**交替取用**（entity、concept、entity、concept……）：
// Pass 0 分别返回 entity 与 concept 两个列表，彼此没有全局优先级，
// 若简单地把一个列表取满再取另一个，长文档会退化成「只有实体、没有概念」。
// 交替取用保证两类页面都留得下，且结果确定（同输入必得同输出）。
func capExtractedPages(
	entities []extractedItem,
	concepts []extractedItem,
	maxPages int,
) ([]extractedItem, []extractedItem, int) {
	// 0 / 负数 = 不限（保持历史行为不变）。
	if maxPages <= 0 {
		return entities, concepts, 0
	}

	// 1 个名额留给文档自己的 summary 页。
	budget := maxPages - 1
	if budget < 0 {
		budget = 0
	}

	total := len(entities) + len(concepts)
	if total <= budget {
		return entities, concepts, 0
	}

	keptEntities := make([]extractedItem, 0, budget)
	keptConcepts := make([]extractedItem, 0, budget)
	ei, ci := 0, 0
	takeEntity := true
	for len(keptEntities)+len(keptConcepts) < budget {
		// 交替取用：entity → concept → entity → concept……
		if takeEntity && ei < len(entities) {
			keptEntities = append(keptEntities, entities[ei])
			ei++
			takeEntity = false
			continue
		}
		if !takeEntity && ci < len(concepts) {
			keptConcepts = append(keptConcepts, concepts[ci])
			ci++
			takeEntity = true
			continue
		}
		// 其中一个列表已取完 —— 剩下的名额全给另一个。
		if ei < len(entities) {
			keptEntities = append(keptEntities, entities[ei])
			ei++
			continue
		}
		if ci < len(concepts) {
			keptConcepts = append(keptConcepts, concepts[ci])
			ci++
			continue
		}
		break
	}

	return keptEntities, keptConcepts, total - (len(keptEntities) + len(keptConcepts))
}

// pruneSlugItems 把候选全集裁剪成「截断后仍保留的候选」构成的集合。
//
// Pass 0 返回的 slugItems 是候选全集（entity + concept），而 summary 页的
// 链接清单是从它构建的。截断发生时若不同步裁剪，summary 就会链接到那些
// **根本没有被创建**的页 —— 每次 ingest 都留下一批死链，正是 Lint 要查的
// broken_link。
func pruneSlugItems(
	all map[string]extractedItem,
	keptEntities []extractedItem,
	keptConcepts []extractedItem,
) map[string]extractedItem {
	keep := make(map[string]struct{}, len(keptEntities)+len(keptConcepts))
	for _, item := range keptEntities {
		if item.Slug != "" {
			keep[item.Slug] = struct{}{}
		}
	}
	for _, item := range keptConcepts {
		if item.Slug != "" {
			keep[item.Slug] = struct{}{}
		}
	}
	out := make(map[string]extractedItem, len(keep))
	for slug, item := range all {
		if _, ok := keep[slug]; ok {
			out[slug] = item
		}
	}
	return out
}
