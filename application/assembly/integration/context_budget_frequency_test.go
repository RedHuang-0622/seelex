package integration

import (
	"github.com/RedHuang-0622/seelex/contract/protocol"
	cc "github.com/RedHuang-0622/seelex/kernel/contextcontrol"
	"testing"
)

// TestContextBudgetDoesNotRecompactWithoutNewContent 钉住回合边界达峰判据的
// 幂等边界：一次压缩已经把保留窗口收敛到软阈值以下后，**没有新增 transcript
// 内容**的下一回合不得再压一次。
//
// 复现的真实链路（见 context_runtime.prepareExecutionContextFor）：
//  1. 回合 1 的 transcript 尾窗落在预算内、软阈值之上 → 压缩并落一条压缩记录；
//  2. 回合 2 只有新一轮的用户输入（装配前已被 excludeCurrentInputEvent 排除），
//     transcript 事实未增长；
//  3. 判据若仍从**整个 transcript 头部**重新累积，就会再次越过软阈值 → 每个
//     回合都压一次（现场表现：一发消息一条压缩记录）。

func TestContextBudgetDoesNotRecompactWithoutNewContent(t *testing.T) {
	pinMechanismCompactionRatios(t)
	applyWindowConfig(t, cc.WindowConfig{})
	service, engine, sessionID := compactTestService(t, "task-frequency-1")
	budget := effectiveContextBudget(t, service, sessionID)
	// 种子强度按**生效预算**现算（口径 2026-10-31）：阀门只判对话流，固定装配
	// （system 前缀 + 工具 schema）不再帮着顶线，所以会话自己的 transcript 必须
	// 真正越过硬线。轮数与每轮体量都从生效硬线推导，落点仍在全量预算之内
	// （主动压缩那条带，不是"装不下"）。
	const charsPerRound = 32_000
	rounds := foldTriggeringRounds(budget, charsPerRound)
	appendWindowRounds(t, service, "task-frequency-1", rounds, charsPerRound)

	if _, err := service.components.context.PrepareExecutionContextFor(sessionID, "task-frequency-1", "next"); err != nil {
		t.Fatalf("首个回合装配: %v", err)
	}
	if records := compactionRecords(service, sessionID); len(records) != 1 {
		t.Fatalf("首轮压缩记录 = %d 条, want 1（用例前提：首轮达峰压缩一次）", len(records))
	}
	// 压缩后的历史（判据/装配同款估算器）必须收口到**配置的压缩目标**，而不是
	// 停在占比保留窗口。目标从生效预算读取（可用 × context_target_percent），
	// 不在用例里写死百分比或旧公式的常数。
	if historyTokens := service.components.tasks.CountRequestTokens("", engine.History(), "", nil); historyTokens > budget.TargetAfterCompaction {
		t.Fatalf("压缩后历史 = %d tokens, want ≤ %d（context_target_percent 应决定落点）",
			historyTokens, budget.TargetAfterCompaction)
	}

	// 第二个回合：只推进请求纪元（模拟 Submit → BeginTaskFor），transcript
	// 事实一行未增。装配不得再落压缩记录。
	service.ViewMu.Lock()
	previous := service.components.tasks.CurrentTaskExecutionFor(sessionID)
	service.components.tasks.BeginTaskFor(sessionID, "task-frequency-2", "next request", "high", previous, model.TaskCheckpoint{})
	service.ViewMu.Unlock()
	if _, err := service.components.context.PrepareExecutionContextFor(sessionID, "task-frequency-2", "next request"); err != nil {
		t.Fatalf("第二个回合装配: %v", err)
	}
	if records := compactionRecords(service, sessionID); len(records) != 1 {
		t.Fatalf("无新增内容却再次压缩：压缩记录 = %d 条, want 1", len(records))
	}

	// 第三个回合：只追加一轮约 4k token 的新内容。压缩落点（≈ context_target_percent
	// × 可用）加上这点新增量仍应低于硬线——新增内容本身不等于"立刻再压一次"。
	appendWindowRounds(t, service, "task-frequency-2", 1, 16_000)
	service.ViewMu.Lock()
	previous = service.components.tasks.CurrentTaskExecutionFor(sessionID)
	service.components.tasks.BeginTaskFor(sessionID, "task-frequency-3", "next request", "high", previous, model.TaskCheckpoint{})
	service.ViewMu.Unlock()
	if _, err := service.components.context.PrepareExecutionContextFor(sessionID, "task-frequency-3", "next request"); err != nil {
		t.Fatalf("第三个回合装配: %v", err)
	}
	if records := compactionRecords(service, sessionID); len(records) != 1 {
		t.Fatalf("仅新增一轮就再次压缩：压缩记录 = %d 条, want 1", len(records))
	}
}
