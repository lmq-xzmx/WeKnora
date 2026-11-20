package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// 开发机端到端验证（P1-1 / P1-2b / P1-3 的真实数据跑批）。
//
// 这个测试**默认跳过** —— 它连的是开发机正在跑的那个应用库（weknora），
// 会写 wiki_lint_findings 表、也会读真实的知识库数据。CI 里不该跑。
//
// 打开方式：
//
//	WEKNORA_DEV_WIKI_E2E=1 go test ./internal/application/service/ \
//	    -run TestDevWikiLintE2E -v
//
// 它回答三个问题：
//  1. 列投影扫描在**真实规模**（4w+ 页的镜像库）上要多久 —— N3 说 lint
//     的 DB 成本在 4w 页规模上不可忽略，这条要拿实测说话；
//  2. 检出的问题是不是真的落进了台账；
//  3. 台账里的问题能不能被翻译成回灌指令（P1-3 的最后一环）。
func TestDevWikiLintE2E(t *testing.T) {
	if os.Getenv("WEKNORA_DEV_WIKI_E2E") != "1" {
		t.Skip("开发机 E2E：设置 WEKNORA_DEV_WIKI_E2E=1 才运行")
	}

	dsn := os.Getenv("WEKNORA_DEV_WIKI_E2E_DSN")
	if dsn == "" {
		dsn = "postgres://postgres:postgres123%21%40%23@127.0.0.1:15432/weknora?sslmode=disable"
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err, "连不上开发机数据库")

	// 建台账表（000117）。这里直接执行 migration 的 SQL 而不是跑
	// migrate 工具：工具用的是相对路径（file://migrations/versioned），
	// 只有在仓库根目录跑才行，而测试的工作目录是包目录。
	migrationSQL, err := os.ReadFile("../../../migrations/versioned/000117_wiki_lint_findings.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migrationSQL)).Error, "应用 migration 000117")

	ctx := context.Background()
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	pageRepo := repository.NewWikiPageRepository(db)
	findingRepo := repository.NewWikiLintFindingRepository(db)

	// 找出开发库里开了 wiki 的知识库（按页数从大到小）。
	kbs, err := kbRepo.ListKnowledgeBases(ctx)
	require.NoError(t, err)

	type target struct {
		kb    *types.KnowledgeBase
		pages int64
	}
	var targets []target
	for _, kb := range kbs {
		if kb == nil || !kb.IsWikiEnabled() {
			continue
		}
		n, err := pageRepo.CountPages(ctx, kb.ID)
		require.NoError(t, err)
		if n == 0 {
			continue
		}
		targets = append(targets, target{kb: kb, pages: n})
	}
	require.NotEmpty(t, targets, "开发库里没有开 wiki 的知识库")

	// 页数最多的那个就是规模最大的样本。
	var biggest target
	for _, t2 := range targets {
		if t2.pages > biggest.pages {
			biggest = t2
		}
	}

	pageSvc := NewWikiPageService(pageRepo, nil, nil, nil, nil)
	lintSvc := NewWikiLintService(pageSvc, &devKBStub{kb: biggest.kb}, nil, findingRepo)

	// ---- 浅扫（定时扫描用的深度） ----
	scanCtx := context.WithValue(ctx, types.TenantIDContextKey, biggest.kb.TenantID)
	start := time.Now()
	report, err := lintSvc.RunLintAndPersistWithOptions(scanCtx, biggest.kb.ID, ShallowLintOptions())
	require.NoError(t, err)
	shallowElapsed := time.Since(start)

	fmt.Printf("\n=== 浅扫（定时扫描）===\nKB: %s (%s)\n页数: %d\n问题: %d\n健康分: %d\n耗时: %s\n检查类型: %v\n\n",
		biggest.kb.Name, biggest.kb.ID, biggest.pages, len(report.Issues), report.HealthScore,
		shallowElapsed.Round(time.Millisecond), report.CheckedTypes)

	// ---- 深扫（含 O(N×M) 的 missing_cross_ref）：量化「扫描深度」这个旋钮 ----
	//
	// 这一步是**落库**的深扫：它同时验证「info 级不进台账」这条设计 ——
	// 深扫会多检出 4.9 万条 info 级 missing_cross_ref，台账不应该被它们
	// 淹没。
	deepStart := time.Now()
	deepReport, err := lintSvc.RunLintAndPersistWithOptions(scanCtx, biggest.kb.ID, DeepLintOptions())
	require.NoError(t, err)
	deepElapsed := time.Since(deepStart)
	fmt.Printf("\n=== 深扫（含 missing_cross_ref）===\n问题: %d（比浅扫多 %d 条）\n耗时: %s（浅扫的 %.1f 倍）\n\n",
		len(deepReport.Issues), len(deepReport.Issues)-len(report.Issues),
		deepElapsed.Round(time.Millisecond), float64(deepElapsed)/float64(shallowElapsed))

	// ---- 台账落库核对 ----
	var total int64
	require.NoError(t, db.Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ?", biggest.kb.ID).Count(&total).Error)
	fmt.Printf("=== 台账 ===\n写入条数: %d\n", total)
	require.Equal(t, int64(len(report.Issues)), total,
		"台账里的条数必须等于本轮检出的条数")

	var byType []struct {
		IssueType string
		Count     int64
	}
	require.NoError(t, db.Model(&types.WikiLintFinding{}).
		Select("issue_type, COUNT(*) as count").
		Where("knowledge_base_id = ? AND status = ?", biggest.kb.ID, types.WikiLintFindingOpen).
		Group("issue_type").Scan(&byType).Error)
	for _, row := range byType {
		fmt.Printf("  %-20s %d\n", row.IssueType, row.Count)
	}

	// ---- 回灌（P1-3）：台账 → 提示词指令 ----
	open, err := findingRepo.ListOpen(ctx, biggest.kb.ID, 200)
	require.NoError(t, err)
	backfill := buildWikiLintBackfill(open)
	fmt.Printf("\n=== 回灌 ===\n采用 %d / %d 条\n", backfill.Used, backfill.Total)
	if backfill.ExtractionInstructions != "" {
		fmt.Printf("--- 抽取侧 ---\n%s\n", backfill.ExtractionInstructions)
	}
	if backfill.ContentInstructions != "" {
		fmt.Printf("--- 撰写侧 ---\n%s\n", backfill.ContentInstructions)
	}
	require.False(t, backfill.Empty(), "台账里有问题时必须能翻译成回灌指令")

	// 深扫之后台账条数不应暴涨（info 级不进台账）。
	var totalAfterDeep int64
	require.NoError(t, db.Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ?", biggest.kb.ID).Count(&totalAfterDeep).Error)
	fmt.Printf("深扫后台账条数: %d（深扫共检出 %d 条问题）\n", totalAfterDeep, len(deepReport.Issues))
	require.Less(t, totalAfterDeep, int64(len(deepReport.Issues)),
		"info 级问题不得进台账")

	// ---- 幂等：再扫一次，条数不应增长 ----
	_, err = lintSvc.RunLintAndPersistWithOptions(scanCtx, biggest.kb.ID, ShallowLintOptions())
	require.NoError(t, err)
	var total2 int64
	require.NoError(t, db.Model(&types.WikiLintFinding{}).
		Where("knowledge_base_id = ?", biggest.kb.ID).Count(&total2).Error)
	require.Equal(t, total, total2, "重复扫描不得让台账增长")
}

// devKBStub 只实现 lint 需要的那一个 KB 查询（其余方法由内嵌接口兜底）。
type devKBStub struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s *devKBStub) GetKnowledgeBaseByIDOnly(_ context.Context, _ string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}
