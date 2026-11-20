package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// P1-1 的回归测试：扫描周期按库规模分级。
//
// 这条规则的依据是实测（N3 + 开发机 E2E）：
//
//	5,371 页浅扫 ≈ 1.1~2.3 秒
//	5,371 页深扫 ≈ 100 秒（missing_cross_ref 一项就是 90 多倍）
//
// 按页数线性外推，4 万页的库深扫要 12 分钟以上 —— 那不能天天跑。
func TestLintCadenceScalesWithPageCount(t *testing.T) {
	// 小库：每天。
	require.Equal(t, 24*time.Hour, lintCadenceForPages(100))
	require.Equal(t, 24*time.Hour, lintCadenceForPages(lintDailyPageThreshold-1))

	// 中库（1 万 ~ 10 万）：每周。
	require.Equal(t, 7*24*time.Hour, lintCadenceForPages(lintDailyPageThreshold))
	require.Equal(t, 7*24*time.Hour, lintCadenceForPages(lintWeeklyPageThreshold-1))

	// 大库（≥ 10 万）：每两周。
	require.Equal(t, 14*24*time.Hour, lintCadenceForPages(lintWeeklyPageThreshold))
	require.Equal(t, 14*24*time.Hour, lintCadenceForPages(400000))
}

// TestLintCadenceIsMonotonic 断言库越大、扫得越不频繁 ——
// 否则一个超大库会把调度拖垮。
func TestLintCadenceIsMonotonic(t *testing.T) {
	prev := lintCadenceForPages(0)
	for _, pages := range []int64{1000, 20000, 200000} {
		c := lintCadenceForPages(pages)
		require.GreaterOrEqual(t, c, prev, "页数增加时周期不得变短")
		prev = c
	}
}

// TestLintSchedulerRespectsDueTime 断言同一个 KB 在到期前不会被重复扫。
func TestLintSchedulerRespectsDueTime(t *testing.T) {
	s := &WikiLintScheduler{nextDue: map[string]time.Time{}}
	now := time.Now()

	require.True(t, s.isDue("kb-1", now), "从未扫过的库应当立即到期")
	require.False(t, s.isDue("kb-1", now.Add(time.Hour)), "刚扫过的库在一个小时内不该再到期")
	require.True(t, s.isDue("kb-1", now.Add(25*time.Hour)), "超过一天后应当再次到期")
}

// TestLintSchedulerRescheduleOverridesDueTime 断言显式重排会覆盖到期时间。
func TestLintSchedulerRescheduleOverridesDueTime(t *testing.T) {
	s := &WikiLintScheduler{nextDue: map[string]time.Time{}}
	now := time.Now()
	s.reschedule("kb-1", now.Add(48*time.Hour))
	require.False(t, s.isDue("kb-1", now.Add(time.Hour)))
	require.True(t, s.isDue("kb-1", now.Add(49*time.Hour)))
}
