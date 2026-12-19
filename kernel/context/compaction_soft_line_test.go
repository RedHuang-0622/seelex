package context_runtime

import (
	"testing"

	"github.com/RedHuang-0622/seelex/kernel/limit"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

// TestCompactionSoftLineUsesEffectiveBudget：软线必须按 ForFixed 后的有效预算
// 计算（与硬线同一基数），否则固定装配（system + 工具 schema）一变厚，异步压缩
// 的触发线就会与硬线错位，甚至高于硬线——异步压缩等到「到顶」才触发。
func TestCompactionSoftLineUsesEffectiveBudget(t *testing.T) {
	previous := limit.Get()
	limit.Apply(limit.Limits{
		ContextSafetyReserveDivisor: 8,
		ContextSoftPercent:          95,
		ContextHardPercent:          98,
		ContextTargetPercent:        80,
		ContextSingleItemPercent:    50,
	})
	t.Cleanup(func() { limit.Apply(previous) })

	for _, fixedTokens := range []int{0, 5_000, 20_000, 40_000} {
		budget := task_context.ContextBudget{Window: 200_000, OutputReserve: 8_192}.ForFixed(fixedTokens)
		want := budget.Budget * 95 / 100
		if got := compactionSoftLine(budget); got != want {
			t.Fatalf("fixed=%d: compactionSoftLine = %d, want %d (Budget=%d HardThreshold=%d)",
				fixedTokens, got, want, budget.Budget, budget.HardThreshold)
		}
		if soft := compactionSoftLine(budget); soft >= budget.HardThreshold {
			t.Fatalf("fixed=%d: soft line %d must stay below hard threshold %d",
				fixedTokens, soft, budget.HardThreshold)
		}
	}
}
