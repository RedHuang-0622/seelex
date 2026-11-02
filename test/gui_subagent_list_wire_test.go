package test

// gui_subagent_list_wire_test.go — 子代理读面的**驱动回执**取证（wi-m3-front，前端侧）。
//
// 本用例不测 GUI 的渲染（那是 `gui/frontend/dist/subagent-panel.test.mjs` 的事），
// 它测的是"前端要画的那份数据在驱动通道上到底长什么样"：
//
//	一条真板子（boot.RunHub，真 store、真命名管道）
//	  + 一条真宿主连接（hello → host.register → host.subsession.spawned → progress）
//	  + 一条真**驱动**连接（boot.DialTUIHub → hubclient，与 TUI 驱动形态同一条装配）
//	  → `execution.subagent_list` 的**回执原文**（`t.Log` 打出来，判据直接贴）
//
// 三条判据：
//  1. **列表**：回执的每一格都是 `contract/hub.SubsessionSummary`（身份六格 + state +
//     seq + updated_at），前端不许自造字段；
//  2. **详情跟着摘要走**：再推一帧进度（state/seq 前进）后重读，回执里的那一格就是
//     新的值——详情不需要第二条通道（`host.query{op:"subagent.detail"}` 已砍）；
//  3. **空态**：没有子代理的会话回 `"subsessions":[]`（不是 null、不是错误），
//     前端因此有一条确定的空态分支可断言。
//
// 为什么放在 `test` 包（原先是 gui 包）：GUI/TUI 两侧的渲染件吃的是同一条回执
// （同源同形），这一份取证就是两侧共同的数据来源；而 `driver/hubclient` 的装配知识
// 只在这里可用（`tui` 包按门禁只能依赖 `contract/*`）。
// 搬出 gui 包的原因：gui 包的测试二进制里 import boot 会成环（boot → gui），
// `go vet -tags "gui desktop production" ./gui/` 报 import cycle not allowed in test；
// `test` 包是既能 import gui 又能 import boot 的那一侧，用例与断言一条未改。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

var subagentWirePipeSerial uint64

// subagentWirePipePath 给本用例一根独立管道：不碰生产名（碰上去会顶掉真的 hub）。
func subagentWirePipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&subagentWirePipeSerial, 1)
		return fmt.Sprintf(`\\.\pipe\seelex-gui-subagent-wire-%d-%d`, time.Now().UnixNano(), serial)
	}
	return filepath.Join(t.TempDir(), "seelex-gui-subagent-wire.sock")
}

// seedSubagentSession 用真实写入路径造一个会话（标题进索引，一行消息进 store）。
func seedSubagentSession(t *testing.T, dataRoot, sessionID, title string) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	defer func() {
		if closeErr := stores.Close(); closeErr != nil {
			t.Fatalf("关数据根: %v", closeErr)
		}
	}()
	rows := []store.Event{{
		Seq: 1, Kind: store.EventKindUserInput, Role: "user",
		Content: "你好", CreatedAt: time.Now().UTC(),
	}}
	if err := store.NewCommitWriter(stores.Router).WriteMessages(context.Background(), "", sessionID, rows); err != nil {
		t.Fatalf("写消息行 %s: %v", sessionID, err)
	}
	if _, err := stores.Router.SetSessionTitleWorkspace("", sessionID, title); err != nil {
		t.Fatalf("写标题 %s: %v", sessionID, err)
	}
}

// subagentWireHost 是一条**宿主连接**（与 seelex-sessiond 同一条协议）：只上报事实，
// 不跑引擎。
type subagentWireHost struct {
	t      *testing.T
	conn   io.ReadWriteCloser
	extra  io.Closer
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	next   uint64
}

func dialSubagentWireHost(t *testing.T, pipePath, stateDir string) *subagentWireHost {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("宿主连板失败 pipe=%s: %v", pipePath, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分连接句柄失败: %v", splitErr)
	}
	host := &subagentWireHost{
		t: t, conn: conn, extra: writeExtra,
		reader: contracthub.NewFrameReader(readSide), writer: contracthub.NewFrameWriter(writeSide),
	}
	t.Cleanup(func() {
		if host.extra != nil {
			_ = host.extra.Close()
		}
		_ = host.conn.Close()
	})
	host.call(contracthub.MethodHello, map[string]any{
		"install_id": boot.DeriveInstallID(stateDir),
		"driver_id":  "gui-subagent-wire-host",
		"kind":       "host",
	})
	return host
}

// call 发一条命令并等它自己的回执（板子的下行命令与别家回执跳过）。
func (h *subagentWireHost) call(method string, params any) json.RawMessage {
	h.t.Helper()
	h.next++
	id := fmt.Sprintf("wire-host-%d", h.next)
	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		h.t.Fatalf("%s 造帧失败: %v", method, err)
	}
	if err := h.writer.WriteFrame(frame); err != nil {
		h.t.Fatalf("%s 写帧失败: %v", method, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if time.Now().After(deadline) {
			h.t.Fatalf("%s 等回执超时", method)
		}
		reply, readErr := h.reader.ReadFrame()
		if readErr != nil {
			h.t.Fatalf("%s 读回执失败: %v", method, readErr)
		}
		if reply.IsRequest() {
			continue // 板子下行命令（host.deliver 等）：本夹具不承载回合
		}
		if reply.ID != id {
			continue
		}
		if reply.Error != nil {
			h.t.Fatalf("%s 被板子拒绝: %s %s", method, reply.Error.Code, reply.Error.Message)
		}
		return reply.Result
	}
}

// register 让这条连接成为某个会话的宿主（UPID 是后续所有事实的归属钉子）。
//
// epoch 必须报 0：写权由 store 租约仲裁（板子回执里带真正的 UPID/epoch），
// 自己编一个 epoch 会被判 EPOCH_STALE。
func (h *subagentWireHost) register(sessionID string) contracthub.UPID {
	h.t.Helper()
	upid := contracthub.UPID{
		SessionID: sessionID, Epoch: 0, PID: 4242, StartedAt: time.Now().UTC().Add(-time.Minute),
	}
	raw := h.call(contracthub.MethodHostRegister, map[string]any{"upid": upid})
	var result struct {
		Lease contracthub.Lease `json:"lease"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		h.t.Fatalf("host.register 回执无法解析: %v（原文 %s）", err, raw)
	}
	if result.Lease.Epoch == 0 {
		h.t.Fatalf("板子没有分配 epoch: %s", raw)
	}
	return result.Lease.UPID
}

// spawned 上报一次 `host.subsession.spawned`（身份六格全给）。
func (h *subagentWireHost) spawned(upid contracthub.UPID, sub contracthub.SubsessionIdentity) {
	h.t.Helper()
	h.call(contracthub.MethodHostSubsessionSpawn, map[string]any{"upid": upid, "sub": sub})
}

// progress 上报一帧 `host.subsession.progress`（幂等键是 (sub_id, seq)）。
func (h *subagentWireHost) progress(subID string, seq uint64, state, step string) {
	h.t.Helper()
	h.call(contracthub.MethodHostSubsessionProgress, map[string]any{
		"sub_id": subID, "seq": seq, "state": state, "step": step, "at": time.Now().UTC(),
	})
}

// dialSubagentWireDriver 走装配层的**生产拨号路**（与 TUI 驱动形态同一条装配）。
func dialSubagentWireDriver(t *testing.T, stateDir, pipePath string) *hubclient.Client {
	t.Helper()
	client, err := boot.DialTUIHub(context.Background(), boot.TUIHubDialOptions{
		StateDir: stateDir, PipePath: pipePath,
		DriverID: "gui-subagent-wire-driver", Kind: "gui", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("驱动拨号失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// subagentListReceipt 调一次 `execution.subagent_list`，交回**回执原文**与解码结果。
func subagentListReceipt(t *testing.T, client *hubclient.Client, sessionID string) (json.RawMessage, contracthub.SubagentListResult) {
	t.Helper()
	params, err := json.Marshal(contracthub.SubagentListParams{SessionID: sessionID})
	if err != nil {
		t.Fatalf("序列化列表参数: %v", err)
	}
	reply, err := client.Call(context.Background(), contracthub.MethodExecutionSubagentList, params)
	if err != nil {
		t.Fatalf("execution.subagent_list 传输失败: %v", err)
	}
	if reply.Failed() {
		t.Fatalf("execution.subagent_list 被板子拒绝: %s", reply.Describe())
	}
	var result contracthub.SubagentListResult
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("回执无法解析: %v（原文 %s）", err, reply.Result)
	}
	return reply.Result, result
}

// TestSubagentListDriverReceipt 一次取证三条判据（列表 / 详情跟随 / 空态）。
func TestSubagentListDriverReceipt(t *testing.T) {
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedSubagentSession(t, dataRoot, "sess-parent", "父会话")
	seedSubagentSession(t, dataRoot, "sess-empty", "空会话")

	pipePath := subagentWirePipePath(t)
	hubApp, err := boot.RunHub(boot.HubOptions{
		Version: "gui-subagent-wire-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		HistoryWindow: limit.Get().HistoryWindow, BootID: "boot-gui-subagent-wire", Now: time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- hubApp.Serve() }()
	t.Cleanup(func() {
		if shutdownErr := hubApp.Shutdown(); shutdownErr != nil {
			t.Errorf("hub Shutdown: %v", shutdownErr)
		}
		if serveErr := <-served; serveErr != nil {
			t.Errorf("hub Serve: %v", serveErr)
		}
	})

	// 宿主侧事实：一条 teammate 子进程 + 一格进度（running / seq 2）。
	host := dialSubagentWireHost(t, pipePath, stateDir)
	upid := host.register("sess-parent")
	host.spawned(upid, contracthub.SubsessionIdentity{
		SubID: "impl-1", PID: 4242, Epoch: 1, Role: "impl",
		Kind: contracthub.SubsessionKindSubagent, ParentUPID: upid.Key(), WorkItemID: "wi-m3-front",
	})
	host.spawned(upid, contracthub.SubsessionIdentity{
		SubID: "arch-1", PID: 4243, Epoch: 1, Role: "arch",
		Kind: contracthub.SubsessionKindTeammate, ParentUPID: upid.Key(), WorkItemID: "wi-m3-list",
	})
	host.progress("impl-1", 2, contracthub.SubsessionStateRunning, "bash")

	driver := dialSubagentWireDriver(t, stateDir, pipePath)

	// ---- 判据 1：列表回执原文（每一格都是 SubsessionSummary）----
	raw, first := subagentListReceipt(t, driver, "sess-parent")
	t.Logf("execution.subagent_list 回执原文（sess-parent，进度 seq 2 之后）：\n%s", raw)
	if first.SessionID != "sess-parent" {
		t.Fatalf("回执会话 = %q, want sess-parent", first.SessionID)
	}
	if len(first.Subsessions) != 2 {
		t.Fatalf("回执 %d 条子代理，期望 2 条：%s", len(first.Subsessions), raw)
	}
	impl, ok := subagentBySubID(first.Subsessions, "impl-1")
	if !ok {
		t.Fatalf("回执里没有 impl-1：%s", raw)
	}
	if impl.Role != "impl" || impl.Kind != contracthub.SubsessionKindSubagent || impl.PID != 4242 ||
		impl.WorkItemID != "wi-m3-front" {
		t.Fatalf("身份格与上报的不一致：%+v", impl.SubsessionIdentity)
	}
	if impl.State != contracthub.SubsessionStateRunning || impl.Seq != 2 {
		t.Fatalf("进度格 = %s/seq %d，期望 running/2", impl.State, impl.Seq)
	}
	if impl.UpdatedAt == nil || impl.UpdatedAt.IsZero() {
		t.Fatalf("摘要必须带 updated_at（前端详情那一行靠它）：%s", raw)
	}

	// ---- 判据 2：进度前进（state/seq 变了）→ 重读就是新值（详情不另开通道）----
	host.progress("impl-1", 7, contracthub.SubsessionStateDone, "task_complete")
	rawDone, second := subagentListReceipt(t, driver, "sess-parent")
	t.Logf("execution.subagent_list 回执原文（sess-parent，进度 seq 7 之后）：\n%s", rawDone)
	done, ok := subagentBySubID(second.Subsessions, "impl-1")
	if !ok {
		t.Fatalf("回执里没有 impl-1：%s", rawDone)
	}
	if done.State != contracthub.SubsessionStateDone || done.Seq != 7 {
		t.Fatalf("重读的进度格 = %s/seq %d，期望 done/7（读面是拉，板上摘要已前进）", done.State, done.Seq)
	}
	if done.UpdatedAt == nil || done.UpdatedAt.Before(*impl.UpdatedAt) {
		t.Fatalf("updated_at 回退了：旧 %v 新 %v", impl.UpdatedAt, done.UpdatedAt)
	}
	// 另一条没被推进度的那一行逐字不变（进度只改自己那一格）。
	archBefore, _ := subagentBySubID(first.Subsessions, "arch-1")
	archAfter, _ := subagentBySubID(second.Subsessions, "arch-1")
	if archAfter.Seq != archBefore.Seq || archAfter.State != archBefore.State {
		t.Fatalf("没推进度的那一行被改动了：before %+v after %+v", archBefore, archAfter)
	}

	// ---- 判据 3：空态——没有子代理的会话回 []（不是 null，不是错误）----
	rawEmpty, empty := subagentListReceipt(t, driver, "sess-empty")
	t.Logf("execution.subagent_list 回执原文（sess-empty，空态）：\n%s", rawEmpty)
	if len(empty.Subsessions) != 0 {
		t.Fatalf("空会话回了 %d 条：%s", len(empty.Subsessions), rawEmpty)
	}
	if !strings.Contains(string(rawEmpty), `"subsessions":[]`) {
		t.Fatalf("空态回执必须是 []（null 会让前端多一个分支）：%s", rawEmpty)
	}
}

// subagentBySubID 在回执里按 sub_id 找一条摘要。
func subagentBySubID(subsessions []contracthub.SubsessionSummary, subID string) (contracthub.SubsessionSummary, bool) {
	for _, summary := range subsessions {
		if summary.SubID == subID {
			return summary, true
		}
	}
	return contracthub.SubsessionSummary{}, false
}
