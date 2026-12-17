package integration

import (
	"context"
	assemblyarchitecture "github.com/RedHuang-0622/seelex/application/assembly/architecture"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAsyncCompletionFacadeIsRetiredFromService(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试源码")
	}
	path := filepath.Join(filepath.Dir(file), "..", "async_completion.go")
	parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	forbidden := map[string]bool{
		"triggerAsyncCompletions": true,
	}
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv == nil || function.Name == nil || !assemblyarchitecture.FunctionHasReceiver(function, "Service") {
			continue
		}
		if forbidden[function.Name.Name] {
			t.Fatalf("Service.%s 纯转发仍存在；调用方应直接使用 asyncCompletionApplication", function.Name.Name)
		}
	}
}

// 后台作业终态触发对话（第五个生命周期消费者，async_completion.go）。
//
// 判据是**用户口径**（2026-10-01）：作业做完没人取回是轮询型的固有缺口，终态该自己
// 把回合起起来。这里钉住四件事：done/failed 触发、running/killed 不触发、忙会话不被
// 唤醒（铁律 §6.1）、一个句柄只触发一次。

// asyncCompletionHarness 造一个装配好该触发路径的 Service。
//
// limits 必须在**信号到达之前**改：开关是每次信号现读的（关着就一次扫描都不做），
// 因此在构造前改最省事。
func asyncCompletionHarness(t *testing.T, trigger bool, engine contract.ChatEngine) (*legacyTestService, *fakeRuntime) {
	t.Helper()
	applyTestLimits(t, func(applied *limit.Limits) {
		applied.AsyncExec.Enabled = true
		applied.AsyncExec.TriggerConversation = trigger
	})
	runtime := &fakeRuntime{asyncEvents: make(chan struct{}, 1)}
	service := newLegacyTestService(t, engine, withTestRuntime(runtime))
	return service, runtime
}

// waitForTriggeredTurn 轮询可见会话，直到出现一条含 needle 的用户行（= 触发回合开
// 起来了），返回它的正文。
func waitForTriggeredTurn(t *testing.T, service *legacyTestService, needle string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, message := range viewSnapshot(t, service.components.frontendSnapshot).Conversation {
			if message.Role == "user" && strings.Contains(message.Content, needle) {
				return message.Content
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("后台作业终态没有触发对话（找不到含 %q 的用户行）", needle)
	return ""
}

// assertNoTurn 报告可见会话里有没有含 needle 的用户行——"不该触发"的用例用它。
//
// 等待窗口是给**消费者 goroutine** 的：信号是"有事发生"的广播，判定是异步的，立刻
// 断言只能证明"还没轮到它跑"。
func assertNoTurn(t *testing.T, service *legacyTestService, needle string) {
	t.Helper()
	time.Sleep(200 * time.Millisecond)
	for _, message := range viewSnapshot(t, service.components.frontendSnapshot).Conversation {
		if strings.Contains(message.Content, needle) {
			t.Fatalf("不该触发的作业把回合起起来了：%q", message.Content)
		}
	}
}

// completedRecord 造一条已落到终态的作业投影记录。
func completedRecord(handle string, state dto.AsyncState) dto.AsyncRunRecord {
	return dto.AsyncRunRecord{
		SessionID: "session-a", Handle: handle, Kind: "process", State: state,
		ExitCode: 0, LogBytes: 128, Lines: 3, Notified: true,
		Description: "跑一遍前端用例",
		Summary:     "done · exit=0 · 3 行 · 128B · 末行: 602 pass",
	}
}

func TestAsyncCompletionTriggersIdleSessionTurn(t *testing.T) {
	service, runtime := asyncCompletionHarness(t, true, &fakeEngine{sessionID: "session-a"})

	runtime.asyncRuns = []dto.AsyncRunRecord{completedRecord("a7", dto.AsyncStateDone)}
	runtime.asyncEvents <- struct{}{}

	body := waitForTriggeredTurn(t, service, "a7")
	// 正文必须自带"去取哪一条"与"怎么取"：它是一条用户行，模型与人都只有它可读。
	for _, want := range []string{"handle: a7", "状态: done", `job_output(handle="a7")`} {
		if !strings.Contains(body, want) {
			t.Fatalf("触发回合的正文缺少 %q：%q", want, body)
		}
	}
	// 有界：进上下文的是摘要，不是日志全文/路径（与打点块同一份字段口径）。
	if strings.Contains(body, "\\AppData\\") || strings.Contains(body, "LastWriteTime") {
		t.Fatalf("触发正文泄漏了探针字段（路径/末行原文）：%q", body)
	}
}

func TestAsyncCompletionTriggersOnFailureToo(t *testing.T) {
	service, runtime := asyncCompletionHarness(t, true, &fakeEngine{sessionID: "session-a"})

	record := completedRecord("a8", dto.AsyncStateFailed)
	record.ExitCode = 1
	record.Summary = "failed · exit=1 · 12 行 · 900B · 末行: 1 failing"
	runtime.asyncRuns = []dto.AsyncRunRecord{record}
	runtime.asyncEvents <- struct{}{}

	body := waitForTriggeredTurn(t, service, "a8")
	if !strings.Contains(body, "状态: failed · exit=1") {
		t.Fatalf("失败作业的触发正文没有如实带上状态/退出码：%q", body)
	}
}

func TestAsyncCompletionIgnoresRunningAndKilled(t *testing.T) {
	if switching.AsyncCompletionTriggers(dto.AsyncStateRunning) {
		t.Fatal("running 不是终态，不该触发")
	}
	if switching.AsyncCompletionTriggers(dto.AsyncStateKilled) {
		t.Fatal("killed 是被终止而不是有了结果，不该触发")
	}
	if !switching.AsyncCompletionTriggers(dto.AsyncStateDone) || !switching.AsyncCompletionTriggers(dto.AsyncStateFailed) {
		t.Fatal("done / failed 是触发口径认的两个终态")
	}

	// 投影面上再走一遍：两类"不触发"的记录同时在册，也不该起回合。
	service, runtime := asyncCompletionHarness(t, true, &fakeEngine{sessionID: "session-a"})
	running := completedRecord("a9", dto.AsyncStateRunning)
	running.ExitCode = -1
	runtime.asyncRuns = []dto.AsyncRunRecord{running, completedRecord("a10", dto.AsyncStateKilled)}
	runtime.asyncEvents <- struct{}{}

	assertNoTurn(t, service, "a9")
	assertNoTurn(t, service, "a10")
}

// 铁律 §6.1「绝不唤醒忙会话」：正在跑的会话不被打断、也不被塞队列——条目刻意不记账，
// 于是**会话回到空闲后的下一次信号**还能把它触发起来（这就是"留待重试"）。
func TestAsyncCompletionDoesNotWakeBusySession(t *testing.T) {
	engine := &sessionBackedBlockingEngine{
		fakeEngine: &fakeEngine{sessionID: "session-a"},
		started:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	service, runtime := asyncCompletionHarness(t, true, engine)

	if err := service.components.submission.Submit(context.Background(), "先占住这个会话"); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	select {
	case <-engine.started:
	case <-time.After(5 * time.Second):
		t.Fatal("占位回合没有启动")
	}

	// 会话忙：作业终态只发信号，不起回合。
	runtime.asyncRuns = []dto.AsyncRunRecord{completedRecord("a11", dto.AsyncStateDone)}
	runtime.asyncEvents <- struct{}{}
	assertNoTurn(t, service, "a11")

	// 放行占位回合 → 会话空闲 → 再发一次信号就必须补上（被跳过的条目不记账）。
	close(engine.release)
	waitForChatCompletion(t, service)
	runtime.asyncEvents <- struct{}{}
	waitForTriggeredTurn(t, service, "a11")
}

func TestAsyncCompletionTriggersOncePerHandle(t *testing.T) {
	service, runtime := asyncCompletionHarness(t, true, &fakeEngine{sessionID: "session-a"})

	runtime.asyncRuns = []dto.AsyncRunRecord{completedRecord("a12", dto.AsyncStateDone)}
	runtime.asyncEvents <- struct{}{}
	waitForTriggeredTurn(t, service, "a12")
	waitForChatCompletion(t, service)

	// 记录还在册（还没被取回/驱逐），再发一次信号不得再起一轮。
	runtime.asyncEvents <- struct{}{}
	time.Sleep(200 * time.Millisecond)
	rounds := 0
	for _, message := range viewSnapshot(t, service.components.frontendSnapshot).Conversation {
		if message.Role == "user" && strings.Contains(message.Content, "a12") {
			rounds++
		}
	}
	if rounds != 1 {
		t.Fatalf("同一个句柄触发了 %d 轮，want 1（幂等键 = 句柄）", rounds)
	}
}

// 开关默认关：不置 trigger_conversation 时信号只驱动工作表格重投影，终态不会起任何回合。
func TestAsyncCompletionStaysOffWhenDisabled(t *testing.T) {
	service, runtime := asyncCompletionHarness(t, false, &fakeEngine{sessionID: "session-a"})

	runtime.asyncRuns = []dto.AsyncRunRecord{completedRecord("a13", dto.AsyncStateDone)}
	runtime.asyncEvents <- struct{}{}

	assertNoTurn(t, service, "a13")
}

// 下级会话（session_spawn 派出的 s-* 会话）不在本进程的后台作业表里：它的终态由
// ChildRuns 提供，自动回填同样按空闲会话触发，提示词指向统一的 job_output / job_close。
func TestAsyncCompletionTriggersChildSessionCompletion(t *testing.T) {
	service, runtime := asyncCompletionHarness(t, true, &fakeEngine{sessionID: "session-a"})

	record := dto.AsyncRunRecord{
		SessionID: "session-a", Handle: "s-child-9", Kind: "child_session",
		State: dto.AsyncStateDone, Description: "调研模块 A", Notified: true,
	}
	runtime.SetChildSessionRuns([]dto.AsyncRunRecord{record})
	runtime.asyncEvents <- struct{}{}

	body := waitForTriggeredTurn(t, service, "s-child-9")
	for _, want := range []string{
		"子代理作业已完成", "handle: s-child-9（kind=child_session）",
		"- 状态: done", "调研模块 A",
		`job_output(handle="s-child-9")`, `job_close(handle="s-child-9")`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("下级会话回填正文缺少 %q：%q", want, body)
		}
	}
	if strings.Contains(body, "exit=") {
		t.Fatalf("下级会话没有进程退出码，正文不该报 exit：%q", body)
	}
	waitForChatCompletion(t, service)

	// 同一子会话被 job_send 续跑：终态记录先消失（进行中）再出现，幂等账必须随之清零，
	// 第二次完成才能再次回填。
	runtime.SetChildSessionRuns(nil)
	runtime.asyncEvents <- struct{}{}
	time.Sleep(150 * time.Millisecond)
	runtime.SetChildSessionRuns([]dto.AsyncRunRecord{record})
	runtime.asyncEvents <- struct{}{}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rounds := 0
		for _, message := range viewSnapshot(t, service.components.frontendSnapshot).Conversation {
			if message.Role == "user" && strings.Contains(message.Content, "s-child-9") {
				rounds++
			}
		}
		if rounds >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("续跑后的第二次完成没有再次触发回填（触发轮数 = %d，want 2）", rounds)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 没有会话归属的作业（别的进程的作业归属、或会话已被删除）不该触发：没有可起的回合
// 落点，信号本身是广播，不当作错误。
func TestAsyncCompletionIgnoresJobWithoutSession(t *testing.T) {
	service, runtime := asyncCompletionHarness(t, true, &fakeEngine{sessionID: "session-a"})

	orphan := completedRecord("a14", dto.AsyncStateDone)
	orphan.SessionID = ""
	unknown := completedRecord("a15", dto.AsyncStateDone)
	unknown.SessionID = "session-not-loaded"
	runtime.asyncRuns = []dto.AsyncRunRecord{orphan, unknown}
	runtime.asyncEvents <- struct{}{}

	assertNoTurn(t, service, "a14")
	assertNoTurn(t, service, "a15")
}
