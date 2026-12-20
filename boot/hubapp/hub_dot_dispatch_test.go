package hubapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// hub_dot_dispatch_test.go —— 任务派发账本的板侧端口判据（v30 M3）：
//   D7（hubapp 层）——看板读面：同 Dot 跨窗口共享直读、跨 Dot 结构性拒绝
//   cannot_read_other_dot_tasks 并给出 @ / dot_summon 询问引导（S14）；
//   S13 —— Worker 终态结算：done/failed/interrupted/blocked_permission 分类、
//   unread 广播载荷、终态重放零影响、刹停后的迟到回执不再误发。

func newTestDispatchPort(t *testing.T, dataRoot string) *hubDispatchPort {
	t.Helper()
	return newHubDispatchPort(dataRoot, nil)
}

func dispatchInput(owner string, workers ...string) apphub.DispatchCreateInput {
	ids := make([]string, 0, len(workers))
	specs := make([]apphub.DispatchWorkerSpec, 0, len(workers))
	for _, worker := range workers {
		ids = append(ids, worker)
		specs = append(specs, apphub.DispatchWorkerSpec{
			RoleID: "backend", TargetWorkspaceID: "proj-" + worker, TaskPrompt: "把 " + worker + " 的活干完",
		})
	}
	return apphub.DispatchCreateInput{
		OwnerDotID: owner, KeySessionID: "cs-group", KeyMessageID: "m-1",
		InstructionSummary: "把导出链路提速",
		WorkerSessionIDs:   ids, Workers: specs,
	}
}

// TestHubDispatchPortWorkerBindingOf 钉住 Wake 反查所用的账本端口：单次反查返回
// 账本生效 role_id 与 plugin（空落账为 default，视图同样投影），未命中 ok=false、
// 空会话号不报错也不误命中；旧账本缺 plugin 读成 default。
func TestHubDispatchPortWorkerBindingOf(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	port := newTestDispatchPort(t, dataRoot)
	input := dispatchInput("dot-atlas", "w-explicit", "w-default")
	input.Workers[0].RoleID = "backend-coding"
	input.Workers[0].Plugin = "software-engineering"
	input.Workers[1].RoleID = "backend-coding"
	if _, err := port.Create(ctx, input); err != nil {
		t.Fatalf("Create: %v", err)
	}
	records, err := port.List(ctx, "dot-atlas", "", false)
	if err != nil || len(records) != 1 || len(records[0].Workers) != 2 {
		t.Fatalf("List: err=%v records=%+v", err, records)
	}
	if records[0].Workers[0].Plugin != "software-engineering" || records[0].Workers[1].Plugin != "default" {
		t.Fatalf("看板投影必须带生效 plugin：%+v", records[0].Workers)
	}
	role, plugin, ok, err := port.WorkerBindingOf(ctx, "w-explicit")
	if err != nil || !ok || role != "backend-coding" || plugin != "software-engineering" {
		t.Fatalf("WorkerBindingOf(w-explicit) = (%q,%q,%v,%v)，want (backend-coding,software-engineering,true,nil)",
			role, plugin, ok, err)
	}
	role, plugin, ok, err = port.WorkerBindingOf(ctx, "w-default")
	if err != nil || !ok || role != "backend-coding" || plugin != "default" {
		t.Fatalf("WorkerBindingOf(w-default) = (%q,%q,%v,%v)，want (backend-coding,default,true,nil)",
			role, plugin, ok, err)
	}
	if _, _, ok, err := port.WorkerBindingOf(ctx, "w-not-a-worker"); err != nil || ok {
		t.Fatalf("未命中应返回 ok=false 且无错误：ok=%v err=%v", ok, err)
	}
	if _, _, ok, err := port.WorkerBindingOf(ctx, "   "); err != nil || ok {
		t.Fatalf("空会话号应返回 ok=false 且无错误：ok=%v err=%v", ok, err)
	}

	legacyRoot := t.TempDir()
	ledgerPath := storedot.DispatchLedgerPath(legacyRoot, "dot-legacy")
	if err := os.MkdirAll(filepath.Dir(ledgerPath), 0o700); err != nil {
		t.Fatal(err)
	}
	legacyLine := `{"dispatch_id":"dsp-legacy","owner_dot_id":"dot-legacy","key":{"session_id":"cs-1","message_id":"m-1"},` +
		`"workers":[{"worker_session_id":"w-old","role_id":"backend-coding","target_workspace_id":"proj-a",` +
		`"status":"running","delivery_read_state":"none"}],"board_read_state":"none"}` + "\n"
	if err := os.WriteFile(ledgerPath, []byte(legacyLine), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyPort := newTestDispatchPort(t, legacyRoot)
	role, plugin, ok, err = legacyPort.WorkerBindingOf(ctx, "w-old")
	if err != nil || !ok || role != "backend-coding" || plugin != "default" {
		t.Fatalf("旧账本缺 plugin 必须读成 default：(%q,%q,%v,%v)", role, plugin, ok, err)
	}
}

// TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots 是 D7 的端口层判据。
func TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	port := newTestDispatchPort(t, dataRoot)

	record, err := port.Create(ctx, dispatchInput("dot-atlas", "w-1", "w-2"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(record.Workers) != 2 || record.AggregateState != storedot.AggregateRunning {
		t.Fatalf("派发记录形状: %+v", record)
	}
	if record.DispatchID == "" || !strings.HasPrefix(record.DispatchID, "dsp-") {
		t.Fatalf("派发号: %q", record.DispatchID)
	}

	// 同 Dot 跨窗口：读面没有窗口参数，两次 List（= 两个窗口）都直读全量。
	for _, window := range []string{"cs-group", "cs-direct"} {
		records, err := port.List(ctx, "dot-atlas", "", false)
		if err != nil || len(records) != 1 || len(records[0].Workers) != 2 {
			t.Fatalf("窗口 %s 直读: err=%v records=%+v", window, err, records)
		}
	}

	// S14：跨 Dot 直读结构性拒绝，且引导走 @ / dot_summon。
	_, err = port.List(ctx, "dot-atlas", "dot-vesper", false)
	if err == nil || !strings.Contains(err.Error(), contracthub.DotChatRefusalCannotReadOtherDotTasks) {
		t.Fatalf("跨 Dot 直读必须收 cannot_read_other_dot_tasks: %v", err)
	}
	if !strings.Contains(err.Error(), "dot_summon") {
		t.Fatalf("拒绝文案必须给出询问通道（dot_summon）: %v", err)
	}
	// 自己查自己带 target（同值）不算越权。
	if _, err := port.List(ctx, "dot-atlas", "dot-atlas", false); err != nil {
		t.Fatalf("自查不应被拒: %v", err)
	}

	// markRead：S13 的消费面——unread 条目原子转 read。
	if err := port.getStore().SetWorkerTerminal(dataRoot, "dot-atlas", record.DispatchID, "w-1", storedot.WorkerDone, "", ""); err != nil {
		t.Fatalf("settle: %v", err)
	}
	records, err := port.List(ctx, "dot-atlas", "", true)
	if err != nil {
		t.Fatalf("List(markRead): %v", err)
	}
	if records[0].UnreadCount != 0 || records[0].BoardReadState != storedot.ReadStateRead {
		t.Fatalf("消费后必须转 read: %+v", records[0])
	}
}

// TestDispatchSettlementClassifiesWorkerTerminal 是 S13 的结算分类判据。
func TestDispatchSettlementClassifiesWorkerTerminal(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	port := newTestDispatchPort(t, dataRoot)

	normal, err := port.Create(ctx, dispatchInput("dot-atlas", "w-1", "w-2"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// completed（无权限墙回执）→ done + unread 广播载荷。
	payload := port.OnWorkerTurnTerminal(ctx, "w-1", contracthub.HostEventTurnCompleted, nil)
	if payload == nil || payload["status"] != storedot.WorkerDone || payload["read_state"] != storedot.ReadStateUnread {
		t.Fatalf("完工结算载荷: %+v", payload)
	}
	if payload["dot_id"] != "dot-atlas" || payload["dispatch_id"] != normal.DispatchID {
		t.Fatalf("载荷必须带订阅看板锚: %+v", payload)
	}
	// failed → failed；未读在则聚合 review。
	payload = port.OnWorkerTurnTerminal(ctx, "w-2", contracthub.HostEventTurnFailed, nil)
	if payload == nil || payload["status"] != storedot.WorkerFailed {
		t.Fatalf("失败结算载荷: %+v", payload)
	}

	// 权限墙：completed 但本批工具事实带 strict 拒绝码 → blocked_permission。
	if _, err := port.Create(ctx, dispatchInput("dot-atlas", "w-3")); err != nil {
		t.Fatalf("Create(blocked): %v", err)
	}
	denialBatch := []contracthub.HostEvent{{
		Kind:    "tool.completed",
		Payload: []byte(`{"kind":"tool.completed","payload":{"name":"bash","error":"bash: 未声明副作用的工具在 strict 沙箱档下拒绝执行（strict:unknown-deny）"}}`),
	}}
	payload = port.OnWorkerTurnTerminal(ctx, "w-3", contracthub.HostEventTurnCompleted, denialBatch)
	if payload == nil || payload["status"] != storedot.WorkerBlockedPermission {
		t.Fatalf("权限墙结算载荷: %+v", payload)
	}
	if detail, _ := payload["detail"].(string); !strings.Contains(detail, "strict:unknown-deny") {
		t.Fatalf("载荷必须附所需权限事实: %+v", payload)
	}

	// 幂等：已终态 Worker 的重放零影响。
	if payload := port.OnWorkerTurnTerminal(ctx, "w-3", contracthub.HostEventTurnCompleted, nil); payload != nil {
		t.Fatalf("终态重放必须零影响: %+v", payload)
	}
	// 不是派发 Worker 的会话终态零影响。
	if payload := port.OnWorkerTurnTerminal(ctx, "w-stranger", contracthub.HostEventTurnCompleted, nil); payload != nil {
		t.Fatalf("非订阅 Worker 零影响: %+v", payload)
	}

	// S22：刹停后的迟到完工回执不再误发通知。
	cancelled, err := port.Create(ctx, dispatchInput("dot-atlas", "w-4"))
	if err != nil {
		t.Fatalf("Create(cancel): %v", err)
	}
	if _, finished, err := port.BeginCancel(ctx, "dot-atlas", cancelled.DispatchID); err != nil || finished {
		t.Fatalf("BeginCancel: %v finished=%v", err, finished)
	}
	if payload := port.OnWorkerTurnTerminal(ctx, "w-4", contracthub.HostEventTurnCompleted, nil); payload != nil {
		t.Fatalf("刹停后的完工回执必须被账本拦住: %+v", payload)
	}
	// 管家本人看不到别人的单：刹停他人的派发单 = not_in_jurisdiction 形状。
	if _, _, err := port.BeginCancel(ctx, "dot-vesper", normal.DispatchID); err == nil {
		t.Fatal("他 Dot 刹停必须被拒")
	}
}

// getStore 供测试直读账本断言（生产判据仍只走端口面）。
func (p *hubDispatchPort) getStore() *storedot.Store { return p.store }

// compile-time 视图对位（防止投影形状漂移）。
var _ func(storedot.TaskDispatch) dto.TaskDispatchKVView = dispatchViewOf
