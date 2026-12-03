package assemble

// runtime_role_cancel_test.go — 急停 C5：进程内 role/teammate 回合的取消登记
// （docs/arch/goal-auto-continue.md §2.8.8）。
//
// 行为级整链（不是只测 CancelRunningTurns）：真实跑一轮 role 回合 → 会话域活登记
// 表能枚举到它 → 走 push 通道（PauseAndInterrupt → InterruptInFlight →
// LiveRoleTurnIDs + CancelRunningTurns）→ 该回合的 turnCtx 当场被 cancel；
// 空闲角色不登记、不被枚举、也不被报告成"停掉了"。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/Seele/types"

	"github.com/RedHuang-0622/seelex/application/execution"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// roleCancelBlockingEngine 是"一轮跑到一半、只有 ctx 被取消才结束"的角色引擎。
type roleCancelBlockingEngine struct {
	id      string
	started chan struct{}
	done    chan struct{}
	once    sync.Once
}

func newRoleCancelBlockingEngine(id string) *roleCancelBlockingEngine {
	return &roleCancelBlockingEngine{id: id, started: make(chan struct{}), done: make(chan struct{})}
}

func (e *roleCancelBlockingEngine) SessionID() string        { return e.id }
func (e *roleCancelBlockingEngine) SetSystemPrompt(string)   {}
func (e *roleCancelBlockingEngine) SetMaxLoops(int)          {}
func (e *roleCancelBlockingEngine) ClearHistory()            {}
func (e *roleCancelBlockingEngine) History() []types.Message { return nil }

func (e *roleCancelBlockingEngine) ChatStream(ctx context.Context, _ string, _ func(string)) (string, error) {
	e.once.Do(func() {
		close(e.started)
		<-ctx.Done()
		close(e.done)
	})
	return "", ctx.Err()
}

// roleCancelDoneEngine 是一轮立即跑完的角色引擎（用于"空闲角色"那一半）。
type roleCancelDoneEngine struct{ id string }

func (e *roleCancelDoneEngine) SessionID() string        { return e.id }
func (e *roleCancelDoneEngine) SetSystemPrompt(string)   {}
func (e *roleCancelDoneEngine) SetMaxLoops(int)          {}
func (e *roleCancelDoneEngine) ClearHistory()            {}
func (e *roleCancelDoneEngine) History() []types.Message { return nil }
func (e *roleCancelDoneEngine) ChatStream(context.Context, string, func(string)) (string, error) {
	return "done", nil
}

// roleCancelPushGate 组一条**与装配件同形**的 push 通道：子会话来源 = 会话域活登记
// 表，取消 = CancelRunningTurns（唯一判据）。
func roleCancelPushGate(domain *sessionstate.Domain) *execution.ContinuationApplication {
	return execution.NewContinuation(execution.ContinuationDeps{
		Facts: func(string) execution.ContinuationFacts { return execution.ContinuationFacts{} },
		InterruptInFlight: func(sessionID string) []string {
			return sessionstate.CancelRunningTurns(domain, domain.LiveRoleTurnIDs(sessionID))
		},
		Limits: func() limit.ContinuationLimits {
			return limit.ContinuationLimits{Enabled: true, MaxAttemptsPerGoal: 3}
		},
	})
}

// TestInterruptInFlightCancelsRunningRoleTurn 是 C5 的主判据：在飞 role 回合
// 在急停调用返回时已被 cancel，且回合返回后注销干净。
func TestInterruptInFlightCancelsRunningRoleTurn(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	domain := sessionstate.NewDomain()
	defer domain.Close()
	runtime.SetRoleTurnCancelRegistrar(domain.RegisterRoleTurn)

	engine := newRoleCancelBlockingEngine("role-c5")
	runtime.SetRoleEngineFactory(func(string) (roleEngine, error) { return engine, nil })

	const mainSessionID = "main-c5"
	const roleSessionID = "role-c5"
	roundDone := make(chan error, 1)
	go func() {
		_, err := runtime.runRoleRound(context.Background(), roleRoundSpec{
			MainSessionID: mainSessionID,
			RoleName:      "exec",
			RoleSessionID: roleSessionID,
			SystemPrompt:  "ROLE PROMPT",
			Input:         "go",
		})
		roundDone <- err
	}()

	select {
	case <-engine.started:
	case <-time.After(10 * time.Second):
		t.Fatal("role 回合没有开始")
	}
	if got := domain.LiveRoleTurnIDs(mainSessionID); len(got) != 1 || got[0] != roleSessionID {
		t.Fatalf("在飞 role 回合没有登记到会话域：%v", got)
	}

	status := roleCancelPushGate(domain).PauseAndInterrupt(mainSessionID)
	if len(status.Interrupted) != 1 || status.Interrupted[0] != roleSessionID {
		t.Fatalf("急停没有报告停掉了 role 回合：%v", status.Interrupted)
	}
	select {
	case <-engine.done:
	case <-time.After(10 * time.Second):
		t.Fatal("role 回合的 turnCtx 没有被取消")
	}
	select {
	case err := <-roundDone:
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("role 回合返回 = %v，want context canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("runRoleRound 没有返回")
	}
	if got := domain.LiveRoleTurnIDs(mainSessionID); len(got) != 0 {
		t.Fatalf("回合结束后登记没有注销：%v", got)
	}
}

// TestInterruptInFlightLeavesIdleRoleAlone 是另一半：正常结束的 role 回合不残留
// 登记，急停不把它报告成"停掉了"，也不误杀从未跑过的角色。
func TestInterruptInFlightLeavesIdleRoleAlone(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	domain := sessionstate.NewDomain()
	defer domain.Close()
	runtime.SetRoleTurnCancelRegistrar(domain.RegisterRoleTurn)
	runtime.SetRoleEngineFactory(func(id string) (roleEngine, error) {
		return &roleCancelDoneEngine{id: id}, nil
	})

	const mainSessionID = "main-c5-idle"
	const roleSessionID = "role-c5-idle"
	if _, err := runtime.runRoleRound(context.Background(), roleRoundSpec{
		MainSessionID: mainSessionID,
		RoleName:      "exec",
		RoleSessionID: roleSessionID,
		SystemPrompt:  "ROLE PROMPT",
		Input:         "go",
	}); err != nil {
		t.Fatalf("空闲 role 回合失败：%v", err)
	}

	if got := domain.LiveRoleTurnIDs(mainSessionID); len(got) != 0 {
		t.Fatalf("回合已结束却仍有活登记：%v", got)
	}
	status := roleCancelPushGate(domain).PauseAndInterrupt(mainSessionID)
	if len(status.Interrupted) != 0 {
		t.Fatalf("空闲角色被急停误杀：%v", status.Interrupted)
	}
	if got := sessionstate.CancelRunningTurns(domain, []string{"role-never-ran"}); len(got) != 0 {
		t.Fatalf("从未跑过的角色被报告成已中断：%v", got)
	}
	// 角色回合没有变成聊天会话：会话单元表仍为空。
	if got := domain.UnitIDs(); len(got) != 0 {
		t.Fatalf("role 回合登记进了会话单元表：%v", got)
	}
}
