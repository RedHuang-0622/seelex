//go:build !gui

package test

// tui_hub_wire_test.go 是 wi-p4-tui-swap 的端到端判据：**真 hub（不注入假端口）
// + 真 store + 生产拨号路径**，把一个真的 `tui.Model` 跑起来，六条交互各贴一条帧。
//
// 为什么驱动在这里被"按键驱动"而不是在终端里手敲：判据要的是"哪一次交互落在哪条
// method 帧上"。bubbletea 的模型是纯函数（Update 收 Msg 出 Cmd/Msg），在测试里送
// KeyMsg 与在终端里按键走的是同一段代码，帧日志因此可复核、可回归。
//
// 分工：`test/driver_read_store_test.go` 钉的是**读面数据来源**（板子读盘上的行），
// 本文件钉的是**驱动装配**（六个端口真的接在板上，且 TUI 的界面语义没被压平）。

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/tui"
)

// TestTUIDriverPortsEndToEnd 一次跑完六条：列会话 → 进会话 → 发消息 → 翻历史 →
// 收推送 → 批一张卡（外加中止回执）。
func TestTUIDriverPortsEndToEnd(t *testing.T) {
	window := limit.Get().HistoryWindow
	const sessionID = "sess-tui"
	total := window * 2

	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "TUI 盘上会话", total)

	pipePath := driverPipePath(t)
	// **不注入 Index、不注入 Reads**：索引靠冷启动重建，行由宿主经 host.invoke 读出（W4）。
	hubApp, err := boot.RunHub(boot.HubOptions{
		Version: "tui-hub-wire-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		HistoryWindow: window, BootID: "boot-tui-hub-wire-test", Now: time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- hubApp.Serve() }()
	t.Cleanup(func() {
		if err := hubApp.Shutdown(); err != nil {
			t.Errorf("hub Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("hub Serve: %v", err)
		}
	})

	// 宿主侧（走真协议，与 seelex-sessiond 同一条路）：conversation.chat 的
	// host.invoke 与审批路由都要它。
	// 读面也从这里过（W4）：注册表就是生产那个 `boot.SessionReadInvocations`，
	// 板子把 session.snapshot / session.history 经 host.invoke 转给它执行。
	host := dialFakeHost(t, pipePath, stateDir)
	invocations := hostReadInvocations(t, dataRoot, storePath)
	chatRequests := make(chan dto.ConversationChatRequest, 1)
	invocations[apphub.UnitMethodConversationChat] = func(_ context.Context, raw json.RawMessage) (any, error) {
		var params contracthub.ConversationChatParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		chatRequests <- params.Request
		return dto.ChatReceipt{Accepted: true, SessionID: params.Ref.SessionID, State: dto.RecoveryLive}, nil
	}
	host.serveInvocations(invocations)
	upid := host.register(sessionID)

	// ---- 驱动：生产拨号路径（endpoint 发现 + 拆双工 + hello）----
	//
	// `boot.TUIDriverModel` 是驱动形态**唯一**的装配入口（W8 第二步之后不再有
	// 第二条：TUI 的 mono 装配表已删除，`-topology=split` 的入口走同一个
	// `attachSplitTUI`）：判据里的帧与用户按键落到的帧出自同一条装配。
	var frames bytes.Buffer
	model, driver, err := boot.TUIDriverModel(stateDir, &frames)
	if err != nil {
		t.Fatalf("TUIDriverModel（驱动形态装配）: %v", err)
	}

	// ---- 判据 1：启动即"列会话 → 进会话 → 读快照"（三次帧都在日志里）----
	if got := driver.SessionID(); got != sessionID {
		t.Fatalf("进会话选中的是 %q，期望 %q（板上唯一的会话）", got, sessionID)
	}
	snapshot, hubSnapshotErr := driver.Snapshot(context.Background())
	if hubSnapshotErr != nil {
		t.Fatalf("session.snapshot 失败: %v", hubSnapshotErr)
	}
	if len(snapshot.Conversation) != window {
		t.Fatalf("快照 %d 行，期望一圈窗口 %d 行", len(snapshot.Conversation), window)
	}
	if last := snapshot.Conversation[len(snapshot.Conversation)-1].EventSeq; last != uint64(total) {
		t.Fatalf("快照末行 seq=%d，期望 %d（盘上最后一行）", last, total)
	}

	// ---- 判据 2a：发一条消息（conversation.chat → host.invoke）----
	model, _ = send(t, model, tea.WindowSizeMsg{Width: 120, Height: 40})
	model = typeText(t, model, "你好，板子")
	time.Sleep(80 * time.Millisecond) // TUI 的粘贴合流判据：按键间隔 <50ms 视为粘贴
	model, command := send(t, model, tea.KeyMsg{Type: tea.KeyEnter})
	model = deliver(t, model, command)
	select {
	case request := <-chatRequests:
		if request.Message != "你好，板子" {
			t.Fatalf("conversation.chat 正文 = %q，期望 你好，板子", request.Message)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("宿主没有收到 conversation.chat（提交绕过了 Application owner）")
	}

	// ---- 判据 3：翻历史，相邻页重叠 1 行（接缝行只留一份）----
	tailFirst := uint64(total - window + 1)
	model, command = send(t, model, tea.KeyMsg{Type: tea.KeyHome})
	model = deliver(t, model, command)
	page, pageErr := driver.Snapshot(context.Background())
	if pageErr != nil {
		t.Fatalf("session.snapshot 失败: %v", pageErr)
	}
	step := window / 4
	if want := window + step - 1; len(page.Conversation) != want {
		t.Fatalf("翻页后窗口 %d 行，期望 %d 行（旧窗 %d + 页 %d - 接缝 1）",
			len(page.Conversation), want, window, step)
	}
	if got := page.Conversation[0].EventSeq; got != tailFirst-uint64(step-1) {
		t.Fatalf("翻页后首行 seq=%d，期望 %d", got, tailFirst-uint64(step-1))
	}
	seamHits := 0
	for index, message := range page.Conversation {
		if message.EventSeq == tailFirst {
			seamHits++
		}
		if index > 0 && message.EventSeq != page.Conversation[index-1].EventSeq+1 {
			t.Fatalf("窗口内有空洞/重复：%d → %d",
				page.Conversation[index-1].EventSeq, message.EventSeq)
		}
	}
	if seamHits != 1 {
		t.Fatalf("接缝行 %d 在窗口里出现 %d 次，期望恰好 1 次", tailFirst, seamHits)
	}
	if page.HistoryOffset == 0 || !page.HasMoreHistory {
		t.Fatalf("翻页后 offset=%d has_more=%v，期望 offset>0 且 has_more=true",
			page.HistoryOffset, page.HasMoreHistory)
	}

	// ---- 判据 2b：推送 → 事件 → 回合运行态 → 重取快照 ----
	// `turn.started` 是**唯一**让 TUI 进入运行态的事实来源（D16）；板的快照只给
	// 会话进程级状态。这一步也把 `turn.off` 从"接了但按不到"变成可按下。
	host.publishEvents(upid, contracthub.HostEvent{
		Kind: contracthub.HostEventTurnStarted, At: time.Now().UTC(),
		Payload: []byte(`{"turn_id":"turn-1"}`),
	})
	model = awaitEvent(t, model)
	runningSnapshot, runningErr := driver.Snapshot(context.Background())
	if runningErr != nil {
		t.Fatalf("session.snapshot 失败: %v", runningErr)
	}
	if running := runningSnapshot.Chat; !running.Running || running.RequestID != "turn-1" {
		t.Fatalf("回合运行态投影 = %+v，期望 running=true request_id=turn-1（turn.started 之后）", running)
	}

	// ---- 判据 2c：中止（ctrl+c → Lifecycle → turn.off），宿主收到 host.interrupt ----
	model, _ = send(t, model, tea.KeyMsg{Type: tea.KeyCtrlC})
	interrupted, ok := host.nextInbound(5 * time.Second)
	if !ok || interrupted.Method != contracthub.MethodHostInterrupt {
		t.Fatalf("宿主没有收到 host.interrupt（got %q ok=%v）", interrupted.Method, ok)
	}
	// 回合结束也以事件为准：`turn.interrupted` 之后运行态必须落回 false。
	host.publishEvents(upid, contracthub.HostEvent{
		Kind: contracthub.HostEventTurnInterrupted, At: time.Now().UTC(),
		Payload: []byte(`{"turn_id":"turn-1","reason":"interrupt"}`),
	})
	model = awaitEvent(t, model)
	idleSnapshot, idleErr := driver.Snapshot(context.Background())
	if idleErr != nil {
		t.Fatalf("session.snapshot 失败: %v", idleErr)
	}
	if running := idleSnapshot.Chat; running.Running {
		t.Fatalf("回合运行态 = %+v，期望 running=false（turn.interrupted 之后）", running)
	}

	// ---- 判据 2d：板上的待批卡 → TUI 看到它 → 按键裁决（interaction.answer）----
	broker := approval.NewApprovalBroker(nil)
	decided := make(chan approval.ApprovalDecision, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() {
		decision, err := broker.Request(ctx, approval.ApprovalRequest{
			ID: "dec-tui-1", SessionID: sessionID, Question: "允许写主工作区吗？",
			Options: []approval.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
			Risk:    "high", ToolName: "bash", Preview: "git commit -m x",
		})
		if err == nil {
			decided <- decision
		}
	}()
	pending := waitPendingApproval(t, broker, sessionID)
	view := boot.ApprovalInteractionView(pending)
	if _, err := host.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upid, "decision_id": view.ID, "interaction": view,
	}); err != nil {
		t.Fatalf("host.approval.open: %v", err)
	}
	// 板不推审批事实（P5 遗留），所以这里推一条通知叫醒驱动重取快照——
	// 这正是"事件到达只做叫醒"的那条纪律。
	host.publishEvents(upid, contracthub.HostEvent{
		Kind: contracthub.HostEventNotice, At: time.Now().UTC(),
		Payload: []byte(`{"text":"待批"}`),
	})
	model = awaitEvent(t, model)
	interactionSnapshot, interactionErr := driver.Snapshot(context.Background())
	if interactionErr != nil {
		t.Fatalf("session.snapshot 失败: %v", interactionErr)
	}
	if interactionSnapshot.Interaction == nil {
		t.Fatalf("板的待批卡没有进快照投影（interaction=nil）")
	}
	model, command = send(t, model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	model = deliver(t, model, command)
	resolved, ok := host.nextInbound(5 * time.Second)
	if !ok || resolved.Method != contracthub.MethodHostResolve {
		t.Fatalf("宿主没有收到 host.resolve（got %q ok=%v）", resolved.Method, ok)
	}
	var resolve contracthub.HostResolveParams
	if err := resolved.DecodeParams(&resolve); err != nil {
		t.Fatalf("解 host.resolve: %v", err)
	}
	if resolve.DecisionID != pending.ID || resolve.OptionID != "approve" {
		t.Fatalf("下行裁决 = %+v，期望 decision=%s option=approve", resolve, pending.ID)
	}
	if err := broker.Resolve(resolve.DecisionID, approval.ApprovalDecision{OptionID: resolve.OptionID}); err != nil {
		t.Fatalf("broker.Resolve: %v", err)
	}
	select {
	case decision := <-decided:
		if decision.OptionID != "approve" {
			t.Fatalf("broker 收到的裁决 = %+v，期望 approve", decision)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("broker 5s 内没有收到裁决")
	}
	_ = model

	// ---- 判据 2 的帧级证据：每次交互一条 method 帧 ----
	log := strings.Join(driver.FrameLog(), "\n")
	t.Logf("驱动帧日志（%d 行）：\n%s", len(driver.FrameLog()), log)
	for _, want := range []string{
		"→ session.list", "← session.list",
		"← session.snapshot",
		"→ conversation.chat", "← conversation.chat",
		"→ session.history", "← session.history",
		"← synced", "← event",
		"→ interaction.answer", "← interaction.answer",
		"→ turn.off", "← turn.off",
		"回合运行态 ← turn.started",
		"回合运行态 ← turn.interrupted",
		"合并后窗口=",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("帧日志里没有 %q（判据 2 缺一条线上帧来源）", want)
		}
	}
	if driver.Err() != nil {
		t.Fatalf("驱动最后一次取数失败: %v", driver.Err())
	}
	if _, err := hubsrv.Dial(context.Background(), pipePath, 5*time.Second); err != nil {
		t.Fatalf("板子已不可连: %v", err)
	}
}

// send 送一条 Msg 进模型，交回模型与 Update 出的命令。
func send(t *testing.T, model tui.Model, message tea.Msg) (tui.Model, tea.Cmd) {
	t.Helper()
	updated, command := model.Update(message)
	typed, ok := updated.(tui.Model)
	if !ok {
		t.Fatalf("Update 返回的不是 tui.Model: %T", updated)
	}
	return typed, command
}

// deliver 执行命令并把结果消息送回模型（等价于运行时的事件循环转一圈）。
func deliver(t *testing.T, model tui.Model, command tea.Cmd) tui.Model {
	t.Helper()
	if command == nil {
		return model
	}
	message := command()
	if message == nil {
		return model
	}
	updated, _ := send(t, model, message)
	return updated
}

// typeText 逐字符打进输入框（走 textarea 的真实路径，不是直接改字段）。
func typeText(t *testing.T, model tui.Model, text string) tui.Model {
	t.Helper()
	for _, char := range text {
		model, _ = send(t, model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{char}})
	}
	return model
}

// awaitEvent 等驱动把一条推送翻成事件，并让 TUI 因此重取一次快照。
//
// 事件类型在 tui 包里是私有的（`applicationEventMsg`），因此这里只要求"有一条事件
// 到达并被 Update 消化"；具体是哪个 kind，由驱动帧日志里的 `← event` 行佐证。
func awaitEvent(t *testing.T, model tui.Model) tui.Model {
	t.Helper()
	command := model.Init()
	done := make(chan tea.Msg, 1)
	go func() { done <- command() }()
	select {
	case message := <-done:
		updated, _ := send(t, model, message)
		return updated
	case <-time.After(10 * time.Second):
		t.Fatalf("10s 内没有收到推送事件")
	}
	return model
}
