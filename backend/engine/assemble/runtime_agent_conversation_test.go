package assemble

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	frameworkSession "github.com/RedHuang-0622/Seele/session"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// 2026-10-29：用户实测「给他发消息他不收、没有及时反馈」。后半段根因是子代理这条
// 会话写面把「前端愿意等回执多久」当成了「回合能跑多久」：WaitMS 直接 context.WithTimeout
// 包住 ChatStream，于是回合跑到预算点被掐断，而回执还报 accepted+timed_out——前端只能
// 对一个已经死掉的回合轮询。
//
// 这两条用例钉住的就是那个语义：等待预算到点只代表"这次没等到"，不代表把回合杀掉。
func TestRunDetachedWithBudgetTimeoutDoesNotKillRun(t *testing.T) {
	var finished atomic.Bool
	started := make(chan struct{})

	reply, timedOut, err := runDetachedWithBudget(context.Background(), 30, func(context.Context) (string, error) {
		close(started)
		time.Sleep(120 * time.Millisecond)
		finished.Store(true)
		return "回合后续产出", nil
	})
	if err != nil {
		t.Fatalf("超时不该是错误：%v", err)
	}
	if !timedOut {
		t.Fatal("回合比等待预算慢时必须报 timedOut")
	}
	if reply != "" {
		t.Fatalf("timedOut 时不该带回复，实际 %q", reply)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("run 根本没启动")
	}
	// 关键断言：等待预算用完之后，回合必须继续跑完（不是被取消）。
	deadline := time.Now().Add(2 * time.Second)
	for !finished.Load() {
		if time.Now().After(deadline) {
			t.Fatal("等待预算到点后回合被取消了：这正是「他不收」的根因")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunDetachedWithBudgetReturnsReplyInsideBudget(t *testing.T) {
	reply, timedOut, err := runDetachedWithBudget(context.Background(), 2000, func(context.Context) (string, error) {
		return "快回合", nil
	})
	if err != nil {
		t.Fatalf("不该有错误：%v", err)
	}
	if timedOut {
		t.Fatal("预算内完成的回合不该报 timedOut")
	}
	if reply != "快回合" {
		t.Fatalf("回复丢失：%q", reply)
	}
}

func TestRunDetachedWithBudgetSurvivesRPCContextCancel(t *testing.T) {
	// 桥面 RPC 的 ctx 会随一次调用结束而取消（关闭弹窗、切页）。取消这次 RPC 不能顺手
	// 杀掉已经收下消息的回合——否则用户看到的是"发出去了，却永远没有下文"。
	var finished atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())

	// waitMS 很小：一定先返回 timedOut，此时回合仍在跑。
	_, timedOut, err := runDetachedWithBudget(ctx, 20, func(runCtx context.Context) (string, error) {
		select {
		case <-runCtx.Done():
			return "", runCtx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		finished.Store(true)
		return "拖过 RPC 的回合", nil
	})
	if err != nil || !timedOut {
		t.Fatalf("应先拿到超时回执：timedOut=%v err=%v", timedOut, err)
	}
	// 模拟这次 RPC 结束：取消外层 ctx。
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for !finished.Load() {
		if time.Now().After(deadline) {
			t.Fatal("外层 ctx 取消把回合带走了：消息收下了却永远没有下文")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ── M4：子代理详情页的**如实反馈**判据（缺陷 D6、D7）────────────────────────
//
// 旧口径把「本进程看不到它的内容」折成「已中断」：跨进程派发的子代理**从不**注册会话
// （父进程没有它的内容通道），于是「看不到」被当成「已停」——正在跑的事被误报成中断。
//
// 正确口径是活性三态（live / unobserved / dead），**唯一判据**在
// backend/multiagent/subagent/liveness.go（ResolveLiveness）；本文件只钉两件事：
//  ① 判据的输入在本层怎么读（会话可见性 / 记录说在跑 / 树与任务终态 / 子进程存活）；
//  ② 结论怎么折成 wire 的 recovery 词——**看不到 ≠ 已中断**。

// livenessTestMainSessionID 是本文件的落盘坐标系（记录按主会话分目录）。
const livenessTestMainSessionID = "sess_main"

// livenessTestRuntime 造一个带子会话记录存储的执行面（记录读写是判据的一格输入）。
func livenessTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	runtime := newTestRuntime(t)
	t.Cleanup(runtime.Shutdown)
	router, err := store.NewRouter(t.TempDir())
	if err != nil {
		t.Fatalf("new router: %v", err)
	}
	t.Cleanup(func() { _ = router.Close() })
	runtime.AttachHistoryRouter(router)
	runtime.AttachSubSessionStore(storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router)))
	if _, err := runtime.NewMainSessionWithID(livenessTestMainSessionID, nil); err != nil {
		t.Fatalf("new main session: %v", err)
	}
	return runtime
}

// saveLivenessRecord 落一条子代理会话记录（status 是"记录说自己在跑"的那一格）。
func saveLivenessRecord(t *testing.T, runtime *Runtime, nodeID, status string) {
	t.Helper()
	record := storeworkunit.Record{
		NodeID:        nodeID,
		SessionID:     nodeID,
		MainSessionID: livenessTestMainSessionID,
		Goal:          "跨进程在跑的子代理",
		Status:        status,
		UpdatedAt:     time.Now(),
	}
	projectID := runtime.nodeSessionStore.ProjectID()
	if err := runtime.nodeSessionStore.Save(projectID, livenessTestMainSessionID, record); err != nil {
		t.Fatalf("save record: %v", err)
	}
}

// viewLivenessRecovery 取子代理详情页读回的 recovery 词。
func viewLivenessRecovery(t *testing.T, runtime *Runtime, nodeID string) dto.SessionRecoveryState {
	t.Helper()
	page, err := runtime.ViewAgentConversation(context.Background(), dto.ConversationSessionRef{
		Kind: dto.ConversationSubagent, SessionID: nodeID, MainSessionID: livenessTestMainSessionID,
	}, dto.ConversationViewRequest{})
	if err != nil {
		t.Fatalf("view agent conversation: %v", err)
	}
	return page.Recovery
}

// livenessSpawner 是"起子进程端口"的测试替身；alive 决定它**结构上**是否同时
// 满足 workunit.SubsessionLivenessPort（活性窄端口）。
type livenessSpawner struct {
	workunit.SubsessionSpawner
	alive bool
}

// SubagentAlive 实现 workunit.SubsessionLivenessPort：报告子进程此刻是否仍存活。
func (s livenessSpawner) SubagentAlive(string) bool { return s.alive }

// TestSubagentRecoveryUnobservedWhenContentLivesElsewhere 是 D6 的红测：
// 跨进程在跑的子代理——本进程没有它的会话（内容通道不在这里）、记录说在跑、
// 树与任务都还没有终态、宿主没有装配存活端口——详情页必须说
// **unobserved**（在跑，内容不在本进程），绝不能说"已中断"。
func TestSubagentRecoveryUnobservedWhenContentLivesElsewhere(t *testing.T) {
	runtime := livenessTestRuntime(t)
	saveLivenessRecord(t, runtime, "sub-x", dto.SubAgentRunning.String())

	if got := viewLivenessRecovery(t, runtime, "sub-x"); got != dto.RecoveryUnobserved {
		t.Fatalf("跨进程在跑的子代理 recovery = %q，期望 %q（看不到 ≠ 已中断）", got, dto.RecoveryUnobserved)
	}
}

// TestSubagentRecoveryInterruptedOnlyWhenProcessConfirmedDead 是 D7 的另一半：
// 宿主**确认**子进程已经不在了（存活窄端口读回 false）时，才允许说"已中断"。
func TestSubagentRecoveryInterruptedOnlyWhenProcessConfirmedDead(t *testing.T) {
	runtime := livenessTestRuntime(t)
	saveLivenessRecord(t, runtime, "sub-x", dto.SubAgentRunning.String())
	runtime.SetSubsessionSpawner(livenessSpawner{alive: false})

	if got := viewLivenessRecovery(t, runtime, "sub-x"); got != dto.RecoveryInterrupted {
		t.Fatalf("子进程确认已死时 recovery = %q，期望 %q", got, dto.RecoveryInterrupted)
	}
}

// TestSubagentRecoveryUnobservedWhileProcessAlive 钉住另一侧：子进程**还活着**
// 时也不许说"已中断"（看不见内容仍然是 unobserved）。
func TestSubagentRecoveryUnobservedWhileProcessAlive(t *testing.T) {
	runtime := livenessTestRuntime(t)
	saveLivenessRecord(t, runtime, "sub-x", dto.SubAgentRunning.String())
	runtime.SetSubsessionSpawner(livenessSpawner{alive: true})

	if got := viewLivenessRecovery(t, runtime, "sub-x"); got != dto.RecoveryUnobserved {
		t.Fatalf("子进程还活着时 recovery = %q，期望 %q", got, dto.RecoveryUnobserved)
	}
}

// TestSubagentRecoveryLiveWhenSessionVisible 钉住"内容通道在本进程"这一格：
// 会话注册表里有它 → live（正常展示实时内容）。
func TestSubagentRecoveryLiveWhenSessionVisible(t *testing.T) {
	runtime := livenessTestRuntime(t)
	saveLivenessRecord(t, runtime, "sub-x", dto.SubAgentRunning.String())
	sess, err := frameworkSession.NewSession(frameworkSession.SessionComponents{
		Agent:     recoveryTestAgent{llm: recoveryTestCompleter{}},
		SessionID: "sub-x",
	})
	if err != nil {
		t.Fatalf("new subagent session: %v", err)
	}
	runtime.subagentSessions.Register("sub-x", sess, "跨进程在跑的子代理")

	if got := viewLivenessRecovery(t, runtime, "sub-x"); got != dto.RecoveryLive {
		t.Fatalf("本进程可见时 recovery = %q，期望 %q", got, dto.RecoveryLive)
	}
}

// TestSubagentRecoveryColdWhenRecordAlreadyTerminal 钉住终态那一侧：
// 记录已经是终态（不再是"说自己在跑"）→ 冷恢复（cold），不是中断。
func TestSubagentRecoveryColdWhenRecordAlreadyTerminal(t *testing.T) {
	runtime := livenessTestRuntime(t)
	saveLivenessRecord(t, runtime, "sub-x", dto.SubAgentDone.String())

	if got := viewLivenessRecovery(t, runtime, "sub-x"); got != dto.RecoveryCold {
		t.Fatalf("记录已终态时 recovery = %q，期望 %q", got, dto.RecoveryCold)
	}
}
