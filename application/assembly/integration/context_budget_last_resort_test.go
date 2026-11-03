package integration

import (
	"context"
	"fmt"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/context"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/kernel/task"
	"strings"
	"testing"
)

// pinMechanismCompactionRatios 把压缩阈值钉回 75/90/60：这组用例验证的是
// "达峰装配 / 主动压缩 / 同批进展不重复压"的**机制**，不验证出厂默认档
// （默认档由 seelexctx/limits_test.go 钉住）。显式注入后，默认档从
// 95/98/80 调整不会再让机制用例随阈值漂移而红。

func pinMechanismCompactionRatios(t *testing.T) {
	t.Helper()
	previous := limit.Get()
	limit.Apply(limit.Limits{
		ContextSafetyReserveDivisor: 8,
		ContextSoftPercent:          75,
		ContextHardPercent:          90,
		ContextTargetPercent:        60,
		ContextSingleItemPercent:    50,
	})
	t.Cleanup(func() { limit.Apply(previous) })
}

// effectiveContextBudget 用**同源口径**现算生效预算（用户口径 2026-10-31）：
//
//	可用   = Window − OutputReserve − fixedTokens（引擎级 system 前缀 + 工具 schema）
//	Budget = 可用；Hard = 可用 × context_hard_percent；Target = 可用 × context_target_percent
//
// 固定装配走生产同一把尺子（CountFixedTokens × 装配面 system prompt × 可见工具）。
// 判据线、压缩目标、装配 target 全部从这一份预算现算，不在用例里钉旧公式的常数
// ——口径重定标（或 system 提示词变厚）时用例跟着同源数字走，而不是各说各话。
func effectiveContextBudget(t *testing.T, service *legacyTestService, sessionID string) task_context.ContextBudget {
	t.Helper()
	budget := task_context.ContextBudgetFor(service.Deps.Runtime)
	fixed := service.components.tasks.CountFixedTokens(
		service.components.prompts.SystemPromptForActiveTaskLockedFor(sessionID),
		service.Deps.Runtime.VisibleTools(context.Background()),
	)
	effective := budget.ForFixed(fixed)
	if effective.Budget <= 0 || effective.HardThreshold <= 0 || effective.TargetAfterCompaction <= 0 {
		t.Fatalf("生效预算不成立（口径：可用 = 窗口 − 输出预留 − 固定装配）：%+v", effective)
	}
	return effective
}

// foldTriggeringRounds 给出「每轮 charsPerRound 个 ASCII 字符的种子、够压过生效
// 硬线」的最小轮数（+2 轮余量，避免估算尾差把夹具留在硬线下面）。ASCII 正文
// 约 4 字符/token——与 seelexctx 的脚本感知估算一致。
func foldTriggeringRounds(budget task_context.ContextBudget, charsPerRound int) int {
	perRound := charsPerRound / 4
	if perRound <= 0 {
		perRound = 1
	}
	return budget.HardThreshold/perRound + 2
}

// TestContextBudgetOvershootKeepsNewestSettledRound：达峰装配时单个已定稿
// 轮次估算大于压缩目标但仍低于硬阈值（预算 90%），属于正常有界窗口——此时
// 必须保留最新轮继续（旧缺陷：引擎历史被替换为空，请求带空历史照发）。
// 真正逼近/超过硬阈值时才由 TestContextBudgetProactivelyCompactsAtHardThreshold
// 与 TestContextBudgetOvershootCompactsWhenNewestExceedsFullBudget 覆盖。
func TestContextBudgetOvershootKeepsNewestSettledRound(t *testing.T) {
	runtime := runtimeWithContextLimits{
		fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192,
	}
	engine := &fakeEngine{}
	service := newLegacyTestService(t, engine, withTestRuntime(runtime))
	defer service.components.lifecycleApplication.Shutdown()

	service.ViewMu.Lock()
	service.Core.Snapshot.Chat = model.ChatState{Running: true, RequestID: "task-budget-1"}
	service.components.tasks.BeginTask("task-budget-1", "inspect", "high", nil, model.TaskCheckpoint{})
	// 3 个已定稿轮：assistant 正文约 52 万 ASCII 字符（≈130k tokens，介于
	// 压缩目标 100084 与硬阈值 150127 之间）。
	huge := strings.Repeat("A", 520_000)
	for round := 0; round < 3; round++ {
		service.components.tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
			TaskID: "task-budget", Role: "user", Content: fmt.Sprintf("request-%d", round),
		})
		service.components.tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
			TaskID: "task-budget", Role: "assistant", Content: huge,
		})
	}
	service.ViewMu.Unlock()

	if _, err := service.components.context.PrepareExecutionContext("task-budget-1", "next"); err != nil {
		t.Fatal(err)
	}
	history := engine.History()
	if len(history) == 0 {
		t.Fatal("newest settled round silently dropped: engine history is empty after context assembly")
	}
	foundNewest := false
	for _, message := range history {
		if strings.Contains(message.Content, huge) {
			foundNewest = true
			break
		}
	}
	if !foundNewest {
		t.Fatalf("newest settled round missing from engine history (len=%d)", len(history))
	}
}

// TestContextBudgetProactivelyCompactsAtHardThreshold：装配结果落在硬阈值
// （生效预算 × context_hard_percent）与全量预算（生效预算）之间时，必须
// **探测即主动压缩**——压缩为有界 checkpoint 帧，而不是把贴着上限的历史发出去、
// 等超过全量预算再被动兜底（旧行为：这种请求会照发，下一次超限才报错）。
//
// 强度标定（口径 2026-10-31）：阀门只判**对话流**，固定装配（system 前缀 +
// 工具 schema）不再帮着顶线，所以这一轮必须靠自己的内容越过硬线——夹具因此
// 塞约 176k tokens 的单一已定稿轮（硬线现算：≈167k）。数字从生效预算推导，
// 不写死在用例里。
func TestContextBudgetProactivelyCompactsAtHardThreshold(t *testing.T) {
	pinMechanismCompactionRatios(t)
	runtime := runtimeWithContextLimits{
		fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192,
	}
	engine := &fakeEngine{}
	service := newLegacyTestService(t, engine, withTestRuntime(runtime))
	defer service.components.lifecycleApplication.Shutdown()

	service.ViewMu.Lock()
	service.Core.Snapshot.Chat = model.ChatState{Running: true, RequestID: "task-budget-3"}
	service.components.tasks.BeginTask("task-budget-3", "inspect", "high", nil, model.TaskCheckpoint{})
	service.ViewMu.Unlock()
	sessionID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if sessionID == "" {
		sessionID = service.components.tasks.SessionIDForRequest("task-budget-3")
	}
	budget := effectiveContextBudget(t, service, sessionID)
	// 对话流目标取「硬线与全量预算的中点」：既越过硬线（必压），又不超全量预算
	// （仍是主动压缩那条带，而不是"装不下"）。按 4 字符 ≈ 1 token 折算成正文。
	streamTarget := (budget.HardThreshold + budget.Budget) / 2
	huge := strings.Repeat("A", 4*streamTarget)

	service.ViewMu.Lock()
	service.components.tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
		TaskID: "task-budget", Role: "user", Content: "last request",
	})
	service.components.tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
		TaskID: "task-budget", Role: "assistant", Content: huge,
	})
	service.ViewMu.Unlock()

	if _, err := service.components.context.PrepareExecutionContext("task-budget-3", "next"); err != nil {
		t.Fatalf("prepare error = %v, want proactive autonomous compaction", err)
	}
	history := engine.History()
	frameIndex := -1
	for index, message := range history {
		if strings.HasPrefix(message.Content, context_runtime.AutonomousCompactionPrefix) {
			frameIndex = index
		}
		if strings.Contains(message.Content, huge) {
			t.Fatal("round above the hard threshold must be compacted proactively, not sent near the budget edge")
		}
	}
	if frameIndex < 0 {
		t.Fatalf("proactive compaction frame missing from engine history: %#v", history)
	}
	service.ViewMu.RLock()
	compactions := service.components.tasks.CurrentTaskExecution().ContextCompactions
	service.ViewMu.RUnlock()
	if len(compactions) != 1 || compactions[0].Reason != "context_budget_autonomous" {
		t.Fatalf("context compactions = %#v, want one context_budget_autonomous record", compactions)
	}
}

// TestContextBudgetOvershootCompactsWhenNewestExceedsFullBudget：最新轮自身
// 就大于全量预算时，装配不得直接拒绝发送，而应自主压缩——把可变 transcript
// 压缩为有界 checkpoint 帧（原始超限轮次不再进入 provider 历史），并留下
// 一条自主压缩记录。
func TestContextBudgetOvershootCompactsWhenNewestExceedsFullBudget(t *testing.T) {
	runtime := runtimeWithContextLimits{
		fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192,
	}
	engine := &fakeEngine{}
	service := newLegacyTestService(t, engine, withTestRuntime(runtime))
	defer service.components.lifecycleApplication.Shutdown()

	service.ViewMu.Lock()
	service.Core.Snapshot.Chat = model.ChatState{Running: true, RequestID: "task-budget-2"}
	service.components.tasks.BeginTask("task-budget-2", "inspect", "high", nil, model.TaskCheckpoint{})
	huge := strings.Repeat("A", 1_000_000) // ≈250k tokens，大于全量预算 166808
	service.components.tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
		TaskID: "task-budget", Role: "user", Content: "last request",
	})
	service.components.tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
		TaskID: "task-budget", Role: "assistant", Content: huge,
	})
	service.ViewMu.Unlock()

	if _, err := service.components.context.PrepareExecutionContext("task-budget-2", "next"); err != nil {
		t.Fatalf("prepare error = %v, want autonomous compaction instead of refusal", err)
	}
	history := engine.History()
	frameIndex := -1
	for index, message := range history {
		if strings.HasPrefix(message.Content, context_runtime.AutonomousCompactionPrefix) {
			frameIndex = index
		}
		if strings.Contains(message.Content, huge) {
			t.Fatal("oversized settled round must be replaced by the bounded checkpoint, not replayed")
		}
	}
	if frameIndex < 0 {
		t.Fatalf("autonomous compaction frame missing from engine history: %#v", history)
	}
	service.ViewMu.RLock()
	compactions := service.components.tasks.CurrentTaskExecution().ContextCompactions
	service.ViewMu.RUnlock()
	if len(compactions) != 1 || compactions[0].Reason != "context_budget_autonomous" {
		t.Fatalf("context compactions = %#v, want one context_budget_autonomous record", compactions)
	}
}
