package test

// approval_truth_test.go —— wi-p5-approval-truth 的端到端判据（判据 ①、③）。
//
//	① 待批卡**不用 pull 也能到驱动侧**：宿主 `host.approval.open` 之后，一条
//	   真驱动连接（driver/hubclient 的 Observe）在推送上就能拿到
//	   `event{kind=approval.opened}`，载荷里带 question/options。
//	③ **杀掉 hub 重启后** `session.snapshot` 的 interaction 能重建出
//	   question/options：审批事实落盘（`approval.opened` 带投影），冷启动由
//	   `OpenBusyFacts` 折回来并重新挂成待决投影。
//
// 纪律：不注入假端口。hub 用 boot.RunHub（真 store、真 journal、真租约），
// 驱动走真管道，宿主走真协议帧。

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// approvalFixture 是一个"真 hub + 真 store"的现场：起板、跑 Serve、登记一条宿主。
type approvalFixture struct {
	app      *boot.HubApp
	served   chan error
	pipePath string
	stateDir string
	host     *fakeHost
	upid     contracthub.UPID
}

// startApprovalHub 起一个 hub 实例并等它能接连接（用于"重启前/重启后"两段）。
func startApprovalHub(t *testing.T, stateDir, pipePath, storePath, bootID string) (*boot.HubApp, chan error) {
	t.Helper()
	app, err := boot.RunHub(boot.HubOptions{
		Version:       "approval-truth-test",
		Out:           io.Discard,
		StateDir:      stateDir,
		PipePath:      pipePath,
		StorePath:     storePath,
		HistoryWindow: limit.Get().HistoryWindow,
		BootID:        bootID,
		Now:           time.Now,
		// 读面在这里**注入**（W4）：本文件钉的是"待批卡投影从盘面重建"，不是读的
		// 数据来源。重启段里也不能靠"再起一任宿主"来读——旧宿主的租约还在 TTL 内，
		// 新宿主的 host.register 会被 LEASE_HELD 拒掉（D10 的写权判据本身就在
		// test/sessiond_host_lease_test.go 里钉着）。读面走隧道的判据在
		// test/driver_read_store_test.go。
		Reads: newReadFixture(3),
	})
	if err != nil {
		t.Fatalf("RunHub(%s): %v", bootID, err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	return app, served
}

// dialApprovalDriver 给一条真驱动连接（hubclient）。
func dialApprovalDriver(t *testing.T, pipePath, stateDir, driverID, kind string) *hubclient.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("驱动连板失败: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分驱动连接失败: %v", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: boot.DeriveInstallID(stateDir),
		DriverID:  driverID,
		Kind:      kind,
	})
	if err != nil {
		t.Fatalf("驱动 hello 失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// waitApprovalPush 在推送流里等一条**指定 kind 的宿主事件**，返回它解出来的视图。
//
// 这不是 pull：驱动在观察者流上被动收，收到什么就是什么（收到别的帧就跳过，
// 但把跳过计数报出来，避免"什么都没收到"被误当成功）。
func waitApprovalPush(t *testing.T, pushes <-chan port.Push, wantKind string, timeout time.Duration) port.HostEventView {
	t.Helper()
	deadline := time.After(timeout)
	skipped := 0
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("推送流已关闭（跳过 %d 帧后仍在等 %s）", skipped, wantKind)
			}
			if !push.IsEvent() {
				skipped++
				continue
			}
			event, ok := push.HostEvent()
			if !ok {
				skipped++
				continue
			}
			if event.Kind != wantKind {
				skipped++
				continue
			}
			t.Logf("推送帧 method=%s session=%s seq=%d → payload.kind=%s（跳过 %d 帧非目标）",
				push.Method, push.SessionID, push.Seq, event.Kind, skipped)
			return event
		case <-deadline:
			t.Fatalf("%v 内没有等到 %s 推送（跳过 %d 帧）：审批事实只落盘不进推送流", timeout, wantKind, skipped)
		}
	}
}

// approvalViewFromPayload 把 approval.opened 的 payload 解成线上投影。
func approvalViewFromPayload(t *testing.T, payload json.RawMessage) contracthub.ApprovalEventPayload {
	t.Helper()
	var decoded contracthub.ApprovalEventPayload
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("解 approval 载荷失败: %v（payload=%s）", err, string(payload))
	}
	return decoded
}

// TestApprovalOpenedReachesDriverAsPush 是判据 ① 的端到端证据。
func TestApprovalOpenedReachesDriverAsPush(t *testing.T) {
	const sessionID = "sess-push"
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "推送待批", 3)
	pipePath := driverPipePath(t)

	app, served := startApprovalHub(t, stateDir, pipePath, storePath, "boot-push-test")
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 驱动侧：先注册观察者（这条流就是"待批卡到驱动侧"的通道）。
	driver := dialApprovalDriver(t, pipePath, stateDir, "seelex-tui", "tui")
	pushes, err := driver.Observe(ctx, port.ObservationOptions{
		ObserverID: "obs-push-1", DriverID: "seelex-tui", Kind: "tui",
		SessionIDs: []string{sessionID}, QueueCap: 32,
	})
	if err != nil {
		t.Fatalf("observer.register: %v", err)
	}

	// Host side: this mirrors the real sessiond order. The owning host writes
	// the durable fact, then publishes the live notification, and only then
	// updates the hub's derived residency state.
	host := dialFakeHost(t, pipePath, stateDir)
	upid := host.register(sessionID)
	card := contracthub.InteractionView{
		ID: "dec-push-1", Question: "允许写主工作区吗？", Risk: "high", ToolName: "bash",
		Preview: "git commit -m x",
		Options: []contracthub.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
	}
	seedApprovalFact(t, dataRoot, upid, "dec-push-1", card, time.Now().UTC())
	if _, err := host.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upid, "decision_id": "dec-push-1",
		"interaction": card, "durable": true,
	}); err != nil {
		t.Fatalf("host.approval.open: %v", err)
	}
	openPayload, err := json.Marshal(contracthub.ApprovalEventPayload{
		DecisionID: "dec-push-1", Epoch: upid.Epoch, Interaction: &card, HostUPID: &upid,
	})
	if err != nil {
		t.Fatalf("编码 approval.opened: %v", err)
	}
	if _, err := host.call(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind: contracthub.HostEventApprovalOpened, Payload: openPayload,
		}},
	}); err != nil {
		t.Fatalf("host.event.publish(approval.opened): %v", err)
	}

	event := waitApprovalPush(t, pushes, contracthub.HostEventApprovalOpened, 10*time.Second)
	payload := approvalViewFromPayload(t, event.Payload)
	if payload.DecisionID != "dec-push-1" {
		t.Fatalf("推送载荷 decision_id = %q，期望 dec-push-1", payload.DecisionID)
	}
	if payload.Interaction == nil {
		t.Fatalf("推送载荷没带投影：驱动只能画一张没有选项的卡（payload=%s）", string(event.Payload))
	}
	if payload.Interaction.Question != "允许写主工作区吗？" || payload.Interaction.Risk != "high" {
		t.Fatalf("推送的投影 = %+v", payload.Interaction)
	}
	if len(payload.Interaction.Options) != 2 || payload.Interaction.Options[0].ID != "approve" {
		t.Fatalf("推送的选项表 = %+v（顺序即界面顺序）", payload.Interaction.Options)
	}
	t.Logf("驱动侧只靠推送就拿到待批卡：decision=%s question=%q risk=%s options=[%s,%s] tool=%s",
		payload.DecisionID, payload.Interaction.Question, payload.Interaction.Risk,
		payload.Interaction.Options[0].ID, payload.Interaction.Options[1].ID, payload.Interaction.ToolName)

	// 结案也要推（否则驱动侧的卡永远不消失）：同一笔上报 closed。
	if _, err := host.call(contracthub.MethodHostApprovalClosed, map[string]any{
		"upid": upid, "decision_id": "dec-push-1", "option_id": "approve", "durable": true,
	}); err != nil {
		t.Fatalf("host.approval.closed: %v", err)
	}
	closePayload, err := json.Marshal(contracthub.ApprovalEventPayload{
		DecisionID: "dec-push-1", OptionID: "approve", Epoch: upid.Epoch,
	})
	if err != nil {
		t.Fatalf("编码 approval.closed: %v", err)
	}
	if _, err := host.call(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind: contracthub.HostEventApprovalClosed, Payload: closePayload,
		}},
	}); err != nil {
		t.Fatalf("host.event.publish(approval.closed): %v", err)
	}
	closedEvent := waitApprovalPush(t, pushes, contracthub.HostEventApprovalClosed, 10*time.Second)
	closedPayload := approvalViewFromPayload(t, closedEvent.Payload)
	if closedPayload.DecisionID != "dec-push-1" || closedPayload.OptionID != "approve" {
		t.Fatalf("结案推送载荷 = %+v", closedPayload)
	}
	t.Logf("结案也走推送：decision=%s option=%s（驱动据此撤卡，不必轮询）",
		closedPayload.DecisionID, closedPayload.OptionID)
}

// TestApprovalProjectionRebuiltAfterHubRestart 是判据 ③ 的端到端证据：
// 重启前有卡（question/options），**停掉 hub 再起一个**之后仍然是同一张卡。
func TestApprovalProjectionRebuiltAfterHubRestart(t *testing.T) {
	const sessionID = "sess-restart"
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "重启待批", 3)
	pipePath := driverPipePath(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// —— 第一段：起板、开一笔带投影的待批、留一份快照读数 ——
	first, firstServed := startApprovalHub(t, stateDir, pipePath, storePath, "boot-restart-1")
	before := dialApprovalDriver(t, pipePath, stateDir, "seelex-tui", "tui")
	host1 := dialFakeHost(t, pipePath, stateDir)
	upid1 := host1.register(sessionID)
	card := contracthub.InteractionView{
		ID: "dec-restart-1", Question: "允许删除临时目录吗？", Risk: "medium", ToolName: "bash",
		Options: []contracthub.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
	}
	seedApprovalFact(t, dataRoot, upid1, "dec-restart-1", card, time.Now().UTC())
	if _, err := host1.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upid1, "decision_id": "dec-restart-1",
		"interaction": card, "durable": true,
	}); err != nil {
		t.Fatalf("host.approval.open: %v", err)
	}
	snapshotBefore, err := before.Snapshot(ctx, sessionID, 0)
	if err != nil {
		t.Fatalf("重启前 snapshot: %v", err)
	}
	if snapshotBefore.Interaction == nil {
		t.Fatalf("重启前快照就没有待决项")
	}
	t.Logf("重启前 session.snapshot → interaction{id=%s question=%q risk=%s options=%d}",
		snapshotBefore.Interaction.ID, snapshotBefore.Interaction.Question,
		snapshotBefore.Interaction.Risk, len(snapshotBefore.Interaction.Options))

	// —— 停掉 hub（等于杀掉它：进程状态（busy 记账 + 待决投影）全部消失）——
	_ = before.Close()
	_ = host1.conn.Close()
	if err := first.Shutdown(); err != nil {
		t.Fatalf("第一次 Shutdown: %v", err)
	}
	if err := <-firstServed; err != nil {
		t.Fatalf("第一次 Serve: %v", err)
	}

	// —— 第二段：同一数据根起新板，只靠盘面重建 ——
	second, secondServed := startApprovalHub(t, stateDir, pipePath, storePath, "boot-restart-2")
	t.Cleanup(func() {
		if err := second.Shutdown(); err != nil {
			t.Errorf("第二次 Shutdown: %v", err)
		}
		if err := <-secondServed; err != nil {
			t.Errorf("第二次 Serve: %v", err)
		}
	})
	after := dialApprovalDriver(t, pipePath, stateDir, "seelex-tui", "tui")
	snapshotAfter, err := after.Snapshot(ctx, sessionID, 0)
	if err != nil {
		t.Fatalf("重启后 snapshot: %v", err)
	}
	if snapshotAfter.Interaction == nil {
		t.Fatalf("重启后 session.snapshot 的 interaction 为空：待批投影重建不出来（缺口 ③ 未修）")
	}
	got := snapshotAfter.Interaction
	if got.ID != "dec-restart-1" || got.Question != "允许删除临时目录吗？" || got.Risk != "medium" {
		t.Fatalf("重启后重建的投影 = %+v（重启前是 %+v）", got, snapshotBefore.Interaction)
	}
	if len(got.Options) != 2 || got.Options[0].ID != "approve" || got.Options[1].ID != "deny" {
		t.Fatalf("重启后重建的选项表 = %+v", got.Options)
	}
	t.Logf("重启后 session.snapshot → interaction{id=%s question=%q risk=%s options=[%s,%s]}（与重启前逐字一致）",
		got.ID, got.Question, got.Risk, got.Options[0].ID, got.Options[1].ID)

	// 冷启动重建的读数（board.state.busy_restore）：审批几笔、其中几笔带投影。
	restore := readBusyRestore(t, pipePath, stateDir)
	if restore.Approvals < 1 || restore.Prompts < 1 {
		t.Fatalf("重启后的 busy_restore = %+v，期望至少 1 笔审批且带投影", restore)
	}
	t.Logf("board.state.busy_restore → ran=%v journal=%v sessions=%d approvals=%d prompts=%d",
		restore.Ran, restore.Journal, restore.Sessions, restore.Approvals, restore.Prompts)

	// 会话状态（重启后没有活宿主，因此按 D11 是 dormant）：这里只作为读数打印，
	// 不拿它当判据——本项判的是"待批投影能不能重建"，不是"宿主在不在"。
	snapshotBusy, err := after.Snapshot(ctx, sessionID, 0)
	if err != nil {
		t.Fatalf("重启后 snapshot（状态读数）: %v", err)
	}
	t.Logf("重启后会话 state=%q（无活宿主 → dormant；待决项照旧在快照里）", snapshotBusy.State)
}

// busyRestoreView 只取 board.state 里本轮关心的一段。
type busyRestoreView struct {
	Ran       bool `json:"ran"`
	Journal   bool `json:"journal"`
	Sessions  int  `json:"sessions"`
	Approvals int  `json:"approvals"`
	Jobs      int  `json:"jobs"`
	Prompts   int  `json:"prompts"`
}

// readBusyRestore 经一条独立连接读 board.state 的 busy_restore 段。
func readBusyRestore(t *testing.T, pipePath, stateDir string) busyRestoreView {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("board.state 探针连板失败: %v", err)
	}
	defer func() { _ = conn.Close() }()
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分探针连接失败: %v", splitErr)
	}
	if writeExtra != nil {
		defer func() { _ = writeExtra.Close() }()
	}
	writer := contracthub.NewFrameWriter(writeSide)
	reader := contracthub.NewFrameReader(readSide)
	hello, err := contracthub.NewRequestFrame("hello-restore", contracthub.MethodHello, map[string]any{
		"install_id": boot.DeriveInstallID(stateDir), "driver_id": "restore-probe", "kind": "driver",
	})
	if err != nil {
		t.Fatalf("编码 hello: %v", err)
	}
	if err := writer.WriteFrame(hello); err != nil {
		t.Fatalf("发 hello: %v", err)
	}
	if _, err := reader.ReadFrame(); err != nil {
		t.Fatalf("读 hello 回执: %v", err)
	}
	frame, err := contracthub.NewRequestFrame("board-state", contracthub.MethodBoardState, map[string]any{})
	if err != nil {
		t.Fatalf("编码 board.state: %v", err)
	}
	if err := writer.WriteFrame(frame); err != nil {
		t.Fatalf("发 board.state: %v", err)
	}
	reply, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("读 board.state 回执: %v", err)
	}
	if reply.Error != nil {
		t.Fatalf("board.state 失败: %s %s", reply.Error.Code, reply.Error.Message)
	}
	var result struct {
		BusyRestore *busyRestoreView `json:"busy_restore"`
	}
	if err := reply.DecodeResult(&result); err != nil {
		t.Fatalf("解 board.state: %v", err)
	}
	if result.BusyRestore == nil {
		t.Fatalf("board.state 没有 busy_restore 段（重建根本没跑）")
	}
	return *result.BusyRestore
}

// TestSessiondHostReportApprovalOpenRegistersBeforeLiveEvent 钉住上报顺序：
// 真实 SessiondHost.ReportApprovalOpenWithPrompt 必须先落 hub 待决投影（host.approval.open），
// 再发布 approval.opened 实时推送；否则前端收到推送后立即调 interaction.answer 会撞上 SESSION_NOT_FOUND。
func TestSessiondHostReportApprovalOpenRegistersBeforeLiveEvent(t *testing.T) {
	const sessionID = "sess-approval-order"
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "审批顺序", 1)
	pipePath := driverPipePath(t)

	app, served := startApprovalHub(t, stateDir, pipePath, storePath, "boot-approval-order")
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	driver := dialApprovalDriver(t, pipePath, stateDir, "seelex-gui", "gui")
	pushes, err := driver.Observe(ctx, port.ObservationOptions{
		ObserverID: "obs-order", DriverID: "seelex-gui", Kind: "gui",
		SessionIDs: []string{sessionID}, QueueCap: 32,
	})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}

	resolved := make(chan string, 1)
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: sessionID,
		DataRoot: dataRoot, Turn: &scriptedTurn{},
		Inflight: boot.FileInflightStore{DataRoot: dataRoot},
		ResolveApproval: func(decisionID, optionID string) error {
			resolved <- decisionID + ":" + optionID
			return nil
		},
		Out: io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		t.Fatalf("RunHost: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("test done") })

	// Wait for host.register by waiting for session to appear in session.list or small wait via host.Upid().
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if host.Upid().Epoch > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if host.Upid().Epoch == 0 {
		t.Fatal("host did not register in time")
	}

	prompt := &contracthub.InteractionView{
		ID: "dec-order-1", Question: "允许派发？", Risk: "high", ToolName: "session_spawn",
		Options: []contracthub.InteractionOption{{ID: "allow", Label: "允许"}, {ID: "deny", Label: "拒绝"}},
	}
	go func() {
		if err := host.ReportApprovalOpenWithPrompt("dec-order-1", prompt); err != nil {
			t.Errorf("ReportApprovalOpenWithPrompt: %v", err)
		}
	}()

	event := waitApprovalPush(t, pushes, contracthub.HostEventApprovalOpened, 5*time.Second)
	payload := approvalViewFromPayload(t, event.Payload)
	if _, err := driver.AnswerInteraction(ctx, port.AnswerRequest{
		SessionID: sessionID, InteractionID: payload.DecisionID, OptionID: "allow", ClientMsgID: "ans-1",
	}); err != nil {
		t.Fatalf("AnswerInteraction immediately on approval.opened failed (race: host.approval.open arrived after approval.opened): %v", err)
	}
	select {
	case got := <-resolved:
		if got != "dec-order-1:allow" {
			t.Fatalf("resolved=%q, want dec-order-1:allow", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host ResolveApproval did not receive decision")
	}
}
