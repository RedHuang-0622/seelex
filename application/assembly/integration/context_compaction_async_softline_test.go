package integration

import (
	"context"
	"testing"
	"time"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

// TestAsyncCompactionTriggersAtSoftLineBeforeHardThreshold 钉住用户口径：
// 异步上下文压缩是「过了软线就压」，不是「到硬线/到顶才压」。构造一段
// 对话流阀门介于软线与硬线之间的会话：回合收尾必须调度异步 Phase A（摘要
// readback 进入闸门），同时这段材料低于硬线，同步兜底不会替它压。
func TestAsyncCompactionTriggersAtSoftLineBeforeHardThreshold(t *testing.T) {
	previous := limit.Get()
	limit.Apply(limit.Limits{
		ContextSafetyReserveDivisor: 8,
		ContextSoftPercent:          95,
		ContextHardPercent:          98,
		ContextTargetPercent:        80,
		ContextSingleItemPercent:    50,
	})
	t.Cleanup(func() { limit.Apply(previous) })

	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			// output=512 lowers the legacy policy's un-fixed base below the
			// effective ForFixed budget so the pre-fix helper's wrong soft line
			// sits above this fixture's valve (reproducing "waits until hard/top").
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 512},
		},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestRuntime(runtime))
	const requestID = "task-async-softline"
	service.ViewMu.Lock()
	service.Core.Snapshot.Chat = model.ChatState{Running: true, RequestID: requestID}
	service.components.tasks.BeginTask(requestID, "inspect", "high", nil, model.TaskCheckpoint{})
	service.ViewMu.Unlock()
	sessionID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if sessionID == "" {
		sessionID = service.components.tasks.SessionIDForRequest(requestID)
	}

	budget := effectiveContextBudget(t, service, sessionID)
	softLine := budget.Budget * limit.Get().ContextSoftPercent / 100
	hardLine := budget.HardThreshold
	if softLine >= hardLine {
		t.Fatalf("fixture invalid: softLine %d must be below hardLine %d (Budget=%d)", softLine, hardLine, budget.Budget)
	}
	targetValve := softLine + 500
	appendWindowRounds(t, service, requestID, 1, 4*targetValve)

	service.ViewMu.Lock()
	events := service.components.tasks.TranscriptFor(sessionID)
	service.ViewMu.Unlock()
	prompt := service.components.prompts.SystemPromptForActiveTaskLockedFor(sessionID)
	tools := service.Deps.Runtime.VisibleTools(context.Background())
	fixed := service.components.tasks.CountFixedTokens(prompt, tools)
	valve := service.components.tasks.CountRequestTokens(prompt, task_context.TranscriptEventMessages(events), "", tools) - fixed
	if valve < softLine || valve >= hardLine {
		t.Fatalf("fixture valve %d not in [soft=%d, hard=%d) (fixed=%d budget=%d)",
			valve, softLine, hardLine, fixed, budget.Budget)
	}
	t.Logf("async soft-line trigger fixture: valve=%d soft=%d hard=%d fixed=%d budget=%d",
		valve, softLine, hardLine, fixed, budget.Budget)

	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	select {
	case <-runtime.entered:
	case <-time.After(5 * time.Second):
		t.Fatalf("async compaction did not trigger after crossing soft line: valve=%d soft=%d hard=%d",
			valve, softLine, hardLine)
	}
	close(runtime.release)
}
