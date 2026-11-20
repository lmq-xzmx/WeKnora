package service

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/robfig/cron/v3"
)

// P1-1：Lint 常态化。
//
// 现状是**只有 HTTP 手动调用**（GET /knowledgebase/:kb_id/wiki/lint），
// 没有调度 —— 而设计文档里「Lint 驱动 Rebuild」整套闭环的前提就是
// lint 会周期性地自己跑起来。
//
// ## 两个旋钮（不照搬 housekeeping 的 5 分钟）
//
// 1. **周期**：按库的规模分级。试点库每天、中库每周、大库每两周。
//    阈值（1 万 / 10 万页）**是占位值** —— 上线后要用 lint report 的
//    单次耗时实测校准，不先定死。housekeeping 的 5 分钟是给「知识卡在
//    processing」这种需要秒级恢复的场景用的；lint 是重扫描，拿它当
//    频率会把数据库拖垮。
//
// 2. **扫描深度**：定时扫描用**浅扫**（跳过 missing_cross_ref 那个
//    O(N×M) 的全文子串匹配）。四类检查走列投影，不搬页面正文。
//
// ## 边界
//
// - 扫描是**只读 + 落台账**：只写 wiki_lint_findings，不碰页面内容。
//   结构性修复交给 AutoFix（人工触发，有 dry-run 护栏）。
// - 单个 KB 扫描失败不影响其他 KB。
// - 调度器**不重试**：下一轮自然会覆盖。失败的 KB 会记录日志，下次
//   到期时再试。

// lintCadenceThresholds 是按页数分级的门槛（占位值，上线后按实测校准）。
const (
	// lintDailyPageThreshold 以下页数的库每天扫一次。
	lintDailyPageThreshold = 10000
	// lintWeeklyPageThreshold 以下页数的库每周扫一次。
	lintWeeklyPageThreshold = 100000
)

// wikiLintSchedulerEnabled reports whether the periodic lint scan runs.
func wikiLintSchedulerEnabled() bool {
	v := strings.TrimSpace(os.Getenv("WEKNORA_WIKI_LINT_SCHEDULER_ENABLED"))
	if v == "" {
		return true
	}
	return !strings.EqualFold(v, "false") && v != "0"
}

// lintCadenceForPages 按库的页数决定扫描周期。
//
// 页数是唯一能代表「扫一次有多贵」的指标（N3 实测：lint 的成本随页数
// 线性增长，其中 missing_cross_ref 一项是 O(N×M)）。
func lintCadenceForPages(pageCount int64) time.Duration {
	switch {
	case pageCount < lintDailyPageThreshold:
		return 24 * time.Hour
	case pageCount < lintWeeklyPageThreshold:
		return 7 * 24 * time.Hour
	default:
		return 14 * 24 * time.Hour
	}
}

// WikiLintScheduler 周期性地对开了 wiki 的知识库跑 lint，把结果写进
// 台账。
type WikiLintScheduler struct {
	kbRepo      interfaces.KnowledgeBaseRepository
	lintService *WikiLintService
	pageService interfaces.WikiPageService

	cron *cron.Cron

	mu sync.Mutex
	// nextDue 记录每个 KB 的下次到期时间。进程内状态：调度器重启后
	// 全部重新排队（第一次 tick 就会扫一遍），这是可接受的 —— 台账是
	// 幂等的，重扫不会产生重复行。
	nextDue map[string]time.Time
	started bool
}

// NewWikiLintScheduler creates the lint scheduler.
func NewWikiLintScheduler(
	kbRepo interfaces.KnowledgeBaseRepository,
	lintService *WikiLintService,
	pageService interfaces.WikiPageService,
) *WikiLintScheduler {
	return &WikiLintScheduler{
		kbRepo:      kbRepo,
		lintService: lintService,
		pageService: pageService,
		cron: cron.New(cron.WithSeconds(), cron.WithChain(
			cron.Recover(cron.DefaultLogger),
		)),
		nextDue: map[string]time.Time{},
	}
}

// Start registers the schedule and begins the background runner.
// Idempotent — repeated calls are a no-op.
func (s *WikiLintScheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}
	// 开关：与 housekeeping 同一套约定（WEKNORA_HOUSEKEEPING_ENABLED）。
	// 开发机上常同时跑着旧实例与新实例，关掉它可以避免两个实例扫同一个库。
	if !wikiLintSchedulerEnabled() {
		logger.Infof(ctx, "[WikiLint] disabled via WEKNORA_WIKI_LINT_SCHEDULER_ENABLED=false")
		return nil
	}
	// 每小时醒一次，决定哪些库到期了。用「小时」而不是「分钟」是因为
	// 最短的周期也是每天 —— 每分钟醒一次只是白跑。
	//
	// 唤醒频率可用 WEKNORA_WIKI_LINT_TICK 覆盖（cron 表达式）：开发机上
	// 想几分钟内看到一轮扫描时用它把它调快，生产保持默认。
	tick := strings.TrimSpace(os.Getenv("WEKNORA_WIKI_LINT_TICK"))
	if tick == "" {
		tick = "0 0 * * * *"
	}
	if _, err := s.cron.AddFunc(tick, func() {
		s.runDue(context.Background())
	}); err != nil {
		return fmt.Errorf("register wiki lint tick %q: %w", tick, err)
	}
	s.cron.Start()
	s.started = true
	logger.Infof(ctx, "[WikiLint] scheduler started (tick=%s)", tick)
	return nil
}

// Stop halts the cron and waits for in-flight scans to finish.
func (s *WikiLintScheduler) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		return
	}
	c := s.cron.Stop()
	<-c.Done()
	s.started = false
}

// runDue scans every wiki knowledge base whose cadence has elapsed.
//
// Exported on the type for testability — tests drive a single sweep
// without waiting for the cron tick.
func (s *WikiLintScheduler) runDue(ctx context.Context) {
	kbs, err := s.kbRepo.ListKnowledgeBases(ctx)
	if err != nil {
		logger.Warnf(ctx, "[WikiLint] list knowledge bases failed: %v", err)
		return
	}

	now := time.Now()
	for _, kb := range kbs {
		if kb == nil || !kb.IsWikiEnabled() {
			continue
		}
		if !s.isDue(kb.ID, now) {
			continue
		}
		s.scanKB(ctx, kb, now)
	}
}

// isDue reports whether the KB is due for a scan, and reserves the slot
// when it is.
//
// The reservation happens under the same lock as the check, so two
// concurrent sweeps cannot both decide the same KB is due.
func (s *WikiLintScheduler) isDue(kbID string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	due, ok := s.nextDue[kbID]
	if ok && now.Before(due) {
		return false
	}
	// Reserve with a default cadence; the real cadence (which depends on
	// the page count) is applied after the scan.
	s.nextDue[kbID] = now.Add(24 * time.Hour)
	return true
}

// scanKB runs one lint pass over a KB and reschedules it.
func (s *WikiLintScheduler) scanKB(ctx context.Context, kb *types.KnowledgeBase, now time.Time) {
	// The lint pass writes rows whose tenant_id comes from the context,
	// so the scan has to run in the KB's tenant scope.
	scanCtx := ctx
	if kb.TenantID != 0 {
		scanCtx = context.WithValue(ctx, types.TenantIDContextKey, kb.TenantID)
	}

	pageCount, err := s.pageService.CountPages(scanCtx, kb.ID)
	if err != nil {
		logger.Warnf(ctx, "[WikiLint] count pages for KB %s failed: %v", kb.ID, err)
	}
	cadence := lintCadenceForPages(pageCount)

	start := time.Now()
	report, err := s.lintService.RunLintAndPersistWithOptions(
		scanCtx, kb.ID, ShallowLintOptions())
	if err != nil {
		logger.Warnf(ctx, "[WikiLint] scan KB %s failed: %v", kb.ID, err)
		// 失败时按同样的周期重排 —— 不放弃，也不加密集度。
		s.reschedule(kb.ID, now.Add(cadence))
		return
	}

	logger.Infof(ctx,
		"[WikiLint] KB %s (%s): %d pages, %d findings, health %d, took %s, next scan in %s",
		kb.ID, kb.Name, pageCount, len(report.Issues), report.HealthScore,
		time.Since(start).Round(time.Millisecond), cadence)

	s.reschedule(kb.ID, now.Add(cadence))
}

// reschedule sets the next scan time for a KB.
func (s *WikiLintScheduler) reschedule(kbID string, due time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextDue[kbID] = due
}
