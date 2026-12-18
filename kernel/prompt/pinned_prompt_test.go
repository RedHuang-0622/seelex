package prompt_layer_test

// pinned_prompt_test.go —— 会话钉住提示词的单测（缺陷 D4，里程碑 M2）。
//
// 钉住提示词（角色 wiring / Dot master / Dot 人设棒）归提示词协调器所有：
// SystemPromptForActiveTaskLockedFor 对它原样返回，默认合成（identity + 插件 base +
// instructions + 技能目录）永不覆盖它；按会话隔离，取消钉住后回到默认合成。

import (
	"strings"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/application/prompt"
	"github.com/RedHuang-0622/seelex/contract"
	pl "github.com/RedHuang-0622/seelex/kernel/prompt"
	"github.com/RedHuang-0622/seelex/kernel/state"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

// pinnedPromptEngine 记录按会话与默认两条写路径最后一次写入的内容。
type pinnedPromptEngine struct {
	contract.SessionChatEngine
	mu            sync.Mutex
	defaultPrompt string
	perSession    map[string]string
}

func (e *pinnedPromptEngine) SetSystemPrompt(promptText string) {
	e.mu.Lock()
	e.defaultPrompt = promptText
	e.mu.Unlock()
}

func (e *pinnedPromptEngine) SetSystemPromptFor(sessionID, promptText string) {
	e.mu.Lock()
	if e.perSession == nil {
		e.perSession = make(map[string]string)
	}
	e.perSession[sessionID] = promptText
	e.mu.Unlock()
}

func (e *pinnedPromptEngine) SetMaxLoops(int) {}

func (e *pinnedPromptEngine) sessionPrompt(sessionID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.perSession[sessionID]
}

func (e *pinnedPromptEngine) defaultSystemPrompt() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.defaultPrompt
}

// pinnedTasksStub 按会话返回任务状态（缺省返回同一个 default 状态）。
type pinnedTasksStub struct {
	bySession map[string]*task_context.TaskExecutionState
	fallback  *task_context.TaskExecutionState
}

func (s pinnedTasksStub) CurrentTaskExecution() *task_context.TaskExecutionState {
	return s.fallback
}

func (s pinnedTasksStub) CurrentTaskExecutionFor(sessionID string) *task_context.TaskExecutionState {
	if state, ok := s.bySession[sessionID]; ok {
		return state
	}
	return s.fallback
}

func (pinnedTasksStub) ActivePlanID() string          { return "" }
func (pinnedTasksStub) ActivePlanIDFor(string) string { return "" }
func (pinnedTasksStub) PlanSequence() uint64          { return 0 }
func (pinnedTasksStub) PlanSequenceFor(string) uint64 { return 0 }

// newPinnedCoordinator 起一套带假引擎的协调器：tasks 按会话给出同一请求号的活跃状态。
func newPinnedCoordinator(t *testing.T, activeSession string) (*pl.Coordinator, *pinnedPromptEngine) {
	t.Helper()
	engine := &pinnedPromptEngine{}
	tasks := pinnedTasksStub{fallback: &task_context.TaskExecutionState{RequestID: "req-1"}}
	core := state.New(contract.Dependencies{Engine: engine, Plugins: environmentPluginStub{}})
	core.Snapshot.Session.ID = activeSession
	ps := prompt.NewPromptStack()
	coordinator := pl.NewCoordinator(pl.Deps{
		Core: core, PromptStack: ps, Tasks: tasks,
		EffortManager: prompt.NewEffortManager(ps, engine),
		SkillSigil:    "$",
	})
	return coordinator, engine
}

const pinnedPrompt = "你是角色子代理。\n\n## Available Skills\n- vivid-illustration: 画图"

// TestPinnedSessionPromptSurvivesPerTurnApply 钉住核心不变式：钉住之后，
// 每回合的 ApplyActiveTaskSystemPromptFor（默认合成路径）与读取点都返回钉住文本，
// 引擎槽保持钉住文本，不被进程默认 identity 提示词覆盖。
func TestPinnedSessionPromptSurvivesPerTurnApply(t *testing.T) {
	coordinator, engine := newPinnedCoordinator(t, "sub-1")
	coordinator.BuildSystemPrompt()
	if got := engine.defaultSystemPrompt(); got == "" {
		t.Fatal("BuildSystemPrompt 应把默认合成写入引擎（前置条件）")
	}

	coordinator.PinSessionSystemPrompt("sub-1", pinnedPrompt)
	if got := engine.sessionPrompt("sub-1"); got != pinnedPrompt {
		t.Fatalf("钉住应立即写入该会话引擎槽：got %q", got)
	}

	// 模拟回合起步：应用层按活跃任务刷新提示词（默认合成路径）。
	coordinator.ApplyActiveTaskSystemPromptFor("sub-1", "req-1")
	if got := engine.sessionPrompt("sub-1"); got != pinnedPrompt {
		t.Fatalf("回合起步的 ApplyActiveTaskSystemPromptFor 覆盖了钉住提示词：got %q", got)
	}
	if got := coordinator.SystemPromptForActiveTaskLockedFor("sub-1"); got != pinnedPrompt {
		t.Fatalf("SystemPromptForActiveTaskLockedFor 应返回钉住提示词：got %q", got)
	}

	// 另一会话没有被钉过：仍是默认合成（按会话隔离，不串到别人）。
	other := coordinator.SystemPromptForActiveTaskLockedFor("sub-2")
	if other == pinnedPrompt {
		t.Fatal("钉住提示词不应串到未钉住的会话")
	}
	if !strings.Contains(other, "<identity>") {
		t.Fatalf("未钉住会话应返回默认合成（含 identity）：got %q", other)
	}
}

// TestPinSurvivesBuildSystemPromptReapply 钉住：全局重建提示词（BuildSystemPrompt，
// 1 参 SetSystemPrompt 同时写当前会话槽）后，当前会话若钉住过，钉住文本必须被补回。
func TestPinSurvivesBuildSystemPromptReapply(t *testing.T) {
	coordinator, engine := newPinnedCoordinator(t, "sub-1")
	coordinator.PinSessionSystemPrompt("sub-1", pinnedPrompt)
	coordinator.BuildSystemPrompt()
	if got := engine.defaultSystemPrompt(); got == "" {
		t.Fatal("BuildSystemPrompt 应写入进程默认合成")
	}
	if got := engine.sessionPrompt("sub-1"); got != pinnedPrompt {
		t.Fatalf("BuildSystemPrompt 之后当前会话的钉住提示词被默认合成覆盖：got %q", got)
	}
}

// TestUnpinRevertsToDefaultComposition 钉住：取消钉住（空串）后回到默认合成。
func TestUnpinRevertsToDefaultComposition(t *testing.T) {
	coordinator, engine := newPinnedCoordinator(t, "sub-1")
	coordinator.BuildSystemPrompt()
	coordinator.PinSessionSystemPrompt("sub-1", pinnedPrompt)
	coordinator.PinSessionSystemPrompt("sub-1", "")

	got := coordinator.SystemPromptForActiveTaskLockedFor("sub-1")
	if got == pinnedPrompt || !strings.Contains(got, "<identity>") {
		t.Fatalf("取消钉住后应回到默认合成：got %q", got)
	}
	coordinator.ApplyActiveTaskSystemPromptFor("sub-1", "req-1")
	if engine.sessionPrompt("sub-1") == pinnedPrompt {
		t.Fatal("取消钉住后引擎槽不应还留着旧钉住文本")
	}
}
