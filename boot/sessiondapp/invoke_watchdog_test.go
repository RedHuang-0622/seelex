package sessiondapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
)

// replyRecorder 是 invokeReply 的测试替身：只记录 watchdog 写了什么、写了几次。
type replyRecorder struct {
	results []any
	errors  []struct {
		code, message, remedy string
	}
}

func (recorder *replyRecorder) reply() invokeReply {
	return invokeReply{
		Done: func() <-chan struct{} { return nil },
		Result: func(result any) error {
			recorder.results = append(recorder.results, result)
			return nil
		},
		Error: func(code, message, remedy string) error {
			recorder.errors = append(recorder.errors, struct{ code, message, remedy string }{code, message, remedy})
			return nil
		},
	}
}

// TestHostInvokeWatchdogTimeoutDoesNotBlockLoop 钉住收件循环看门狗：
// handler 睡过预算时，调用方在预算附近拿到 HOST_TIMEOUT，紧接着的下一条读面
// 仍能正常执行并回结果；超时 handler 的迟到结果不得写回。
func TestHostInvokeWatchdogTimeoutDoesNotBlockLoop(t *testing.T) {
	slowStarted := make(chan struct{})
	slowExited := make(chan struct{})
	releaseLate := make(chan struct{})
	slow := func(ctx context.Context, _ json.RawMessage) (any, error) {
		close(slowStarted)
		<-ctx.Done() // 尊重 ctx：预算到期即收工（goroutine 有退出路径）
		<-releaseLate
		close(slowExited)
		return "late-result", nil
	}

	recorder := &replyRecorder{}
	start := time.Now()
	runInvokeWithWatchdog(context.Background(), apphub.UnitMethodSessionSnapshot,
		100*time.Millisecond, slow, json.RawMessage(`{}`), recorder.reply())
	elapsed := time.Since(start)

	if elapsed > 500*time.Millisecond {
		t.Fatalf("watchdog 用了 %s 才返回，预算 100ms 没有生效", elapsed)
	}
	if len(recorder.errors) != 1 || recorder.errors[0].code != "HOST_TIMEOUT" {
		t.Fatalf("超时应回一条 HOST_TIMEOUT，实际 errors=%+v results=%+v", recorder.errors, recorder.results)
	}
	if len(recorder.results) != 0 {
		t.Fatalf("超时前不该有结果回执：%+v", recorder.results)
	}

	// 迟到结果不得写回已超时的响应。
	close(releaseLate)
	select {
	case <-slowExited:
	case <-time.After(time.Second):
		t.Fatal("handler 在 ctx 取消后仍未退出")
	}
	time.Sleep(50 * time.Millisecond)
	if len(recorder.results) != 0 || len(recorder.errors) != 1 {
		t.Fatalf("超时 handler 的迟到结果被写回：results=%+v errors=%+v", recorder.results, recorder.errors)
	}

	// 同一个收件循环紧接着服务下一条读面。
	fast := func(context.Context, json.RawMessage) (any, error) { return "snapshot-ok", nil }
	next := &replyRecorder{}
	runInvokeWithWatchdog(context.Background(), apphub.UnitMethodSessionHistory,
		invokeBudgetFor(apphub.UnitMethodSessionHistory), fast, json.RawMessage(`{}`), next.reply())
	if len(next.errors) != 0 || len(next.results) != 1 || next.results[0] != "snapshot-ok" {
		t.Fatalf("超时后的下一条请求没有正常返回：results=%+v errors=%+v", next.results, next.errors)
	}
}

// TestHostInvokeBudgetTableIsCentralized 钉住预算表：读 1–2s、写 5s，
// 且两类方法的取值只从表里来；脱离收件循环的派发跟随调用方，不被读/写表误切。
func TestHostInvokeBudgetTableIsCentralized(t *testing.T) {
	if got := invokeBudgetFor(apphub.UnitMethodSessionSnapshot); got != invokeReadBudget {
		t.Fatalf("session.snapshot 预算 = %s, want %s", got, invokeReadBudget)
	}
	if got := invokeBudgetFor(apphub.UnitMethodWorkspaceWrite); got != invokeWriteBudget {
		t.Fatalf("workspace.write 预算 = %s, want %s", got, invokeWriteBudget)
	}
	if invokeReadBudget < time.Second || invokeReadBudget > 2*time.Second {
		t.Fatalf("读预算 = %s，应在 1–2s", invokeReadBudget)
	}
	if invokeWriteBudget != 5*time.Second {
		t.Fatalf("写预算 = %s，应为 5s", invokeWriteBudget)
	}
	if got := invokeBudgetFor("unknown.method"); got != invokeWriteBudget {
		t.Fatalf("未分类方法预算 = %s, want 写面 %s", got, invokeWriteBudget)
	}
	if got := invokeBudgetFor(apphub.UnitMethodPromptOptimize); got != invokeLongBudget {
		t.Fatalf("prompt.optimize 预算 = %s, want 长任务 %s", got, invokeLongBudget)
	}
	// 收件循环上：板子预算只能收紧。
	if got := effectiveInvokeBudget(apphub.UnitMethodSessionSnapshot, true, 100); got != 100*time.Millisecond {
		t.Fatalf("循环上 + 板子 100ms 预算 = %s, want 100ms", got)
	}
	if got := effectiveInvokeBudget(apphub.UnitMethodSessionSnapshot, true, 60000); got != invokeReadBudget {
		t.Fatalf("循环上 + 板子超大预算 = %s, want 读面 %s", got, invokeReadBudget)
	}
	// 已脱离收件循环：跟随调用方，不被读/写表切。
	if got := effectiveInvokeBudget(apphub.UnitMethodWorkspaceRead, false, 15000); got != 15*time.Second {
		t.Fatalf("off-loop 预算 = %s, want 调用方 15s", got)
	}
	if got := effectiveInvokeBudget(apphub.UnitMethodWorkspaceWrite, false, 0); got != invokeLongBudget {
		t.Fatalf("off-loop 无调用方预算 = %s, want %s", got, invokeLongBudget)
	}
}
