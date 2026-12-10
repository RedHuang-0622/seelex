package server

// session_status_facts_test.go —— F4：hub 是展示状态事实的唯一 owner。
//
// 判据（docs/2026-12-10-session-status-facts/plan.md §4）：
//   - 宿主上报 `session.status` → hub 账本更新 → `session.list` 行带事实 → 广播一次；
//   - 相同观察重复上报不产生第二次广播（合并窗口内的同会话事实合并成一条）；
//   - 审批事实与运行态都在行上（approval_count / status），且优先级是审批 > 运行；
//   - 删除（事件或 session.delete）→ 账本墓碑；
//   - 没有任何上报 = 行不带事实（灰点），不伪造。

import (
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store/sessionstatus"
)

// statusHarness 装配一个带真实账本与推送面的板。
//
// interval < 0 = 不合并（逐条立即广播），让"恰好一次"的计数可确定。
func statusHarness(t *testing.T, interval time.Duration) (*harness, *sessionstatus.Table) {
	t.Helper()
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	ledger := sessionstatus.NewTable("") // 纯内存：判据不落盘，持久化由 store/hubapp 用例覆盖
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: leases, Push: push,
		SessionStatus:           ledger,
		StatusBroadcastInterval: interval,
		Now:                     func() time.Time { return fixedNow },
	})
	return h, ledger
}

func registerBoardObserver(t *testing.T, c *client, observerID string) {
	t.Helper()
	c.mustRequest(contracthub.MethodObserverRegister, map[string]any{
		"observer_id": observerID, "driver_id": observerID, "kind": "driver",
		"kinds": []string{contracthub.MethodBoardEvent}, "queue_cap": 16,
	})
	if frame := c.read(); frame.Method != contracthub.MethodSynced {
		t.Fatalf("注册后应先收到 synced，实际 %q", frame.Method)
	}
}

// readBoardEvent 在预算内取一条 board.event 的 payload；超时返回 ok=false。
func readBoardEvent(t *testing.T, c *client, budget time.Duration) (map[string]any, bool) {
	t.Helper()
	frame, err := c.next(budget)
	if err != nil {
		return nil, false
	}
	if frame.Method != contracthub.MethodBoardEvent {
		t.Fatalf("期望 board.event，实得 %q（params=%s）", frame.Method, string(frame.Params))
	}
	var params struct {
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(frame.Params, &params); err != nil {
		t.Fatalf("解 board.event params: %v (%s)", err, string(frame.Params))
	}
	return params.Payload, true
}

func publishStatus(t *testing.T, host *client, upid contracthub.UPID, observation contracthub.SessionStatusObservation) {
	t.Helper()
	payload, err := json.Marshal(observation)
	if err != nil {
		t.Fatalf("marshal observation: %v", err)
	}
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID:   upid,
		Events: []contracthub.HostLiveEvent{{Kind: contracthub.HostEventSessionStatus, Payload: payload}},
	})
}

func publishStatusFact(t *testing.T, host *client, upid contracthub.UPID, kind string) {
	t.Helper()
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID:   upid,
		Events: []contracthub.HostLiveEvent{{Kind: kind, Payload: []byte(`{}`)}},
	})
}

func listRow(t *testing.T, c *client, sessionID string) contracthub.SessionEntry {
	t.Helper()
	listed := decodeResult[sessionListResult](t, c.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	for _, entry := range listed.Sessions {
		if entry.SessionID == sessionID {
			return entry
		}
	}
	t.Fatalf("session.list 里没有 %s：%+v", sessionID, listed.Sessions)
	return contracthub.SessionEntry{}
}

// TestSessionStatusEventUpdatesLedgerAndBroadcastsOnce —— 红测 1：
// 一条 session.status（running）→ 行 status=running → 广播恰好一次；重复观察不再广播。
func TestSessionStatusEventUpdatesLedgerAndBroadcastsOnce(t *testing.T) {
	h, _ := statusHarness(t, -1)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-a", 0,
		time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC))).Lease.UPID
	driver := h.dialAndHello()
	registerBoardObserver(t, driver, "obs-status-a")

	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: true})

	payload, ok := readBoardEvent(t, driver, 2*time.Second)
	if !ok {
		t.Fatal("状态事实变化后应广播一条 sessions.changed，实际没有帧")
	}
	if payload["kind"] != "sessions.changed" {
		t.Fatalf("广播 kind = %v，期望 sessions.changed", payload["kind"])
	}

	row := listRow(t, driver, upid.SessionID)
	if row.Status != dto.SessionStatusRunning {
		t.Fatalf("收到 running 观察后行 status 应为 running：%+v", row)
	}
	if row.Unread || row.FailureKind != "" {
		t.Fatalf("运行中不得同时是未读/失败：%+v", row)
	}

	// 同一条观察重复上报：运行态与账本都无变化 → 不允许第二次广播。
	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: true})
	if _, ok := readBoardEvent(t, driver, 200*time.Millisecond); ok {
		t.Fatal("相同观察不应产生第二次广播（同会话事实必须合并/幂等）")
	}
}

// TestSessionStatusTrueTransitionMarksUnread —— 红测 1（终态）：
// running → idle 的真转换才标未读；同一次转换的失败分类一起落账。
func TestSessionStatusTrueTransitionMarksUnread(t *testing.T) {
	h, ledger := statusHarness(t, -1)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-done", 0,
		time.Date(2026, 12, 10, 10, 2, 0, 0, time.UTC))).Lease.UPID
	driver := h.dialAndHello()

	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: true})
	publishStatus(t, host, upid, contracthub.SessionStatusObservation{
		Running: false, Active: false, FailureKind: "timeout",
	})

	row := listRow(t, driver, upid.SessionID)
	if !row.Unread {
		t.Fatalf("running → idle 且非视图会话应标未读：%+v", row)
	}
	if row.FailureKind != "timeout" {
		t.Fatalf("行应带失败分类 timeout：%+v", row)
	}
	if row.Status != dto.SessionStatusIdle {
		t.Fatalf("终态且无审批时 status 应为 idle：%+v", row)
	}
	if unread, kind, known := ledger.Facts(upid.SessionID); !known || !unread || kind != "timeout" {
		t.Fatalf("账本事实 = (%v, %q, %v)", unread, kind, known)
	}
}

// TestSessionStatusRowCarriesRunningAndApprovalCount —— 红测 1（第二段）：
// 运行态与待批数都出现在 session.list 行上，审批优先于运行。
func TestSessionStatusRowCarriesRunningAndApprovalCount(t *testing.T) {
	h, _ := statusHarness(t, -1)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-running", 0,
		time.Date(2026, 12, 10, 10, 5, 0, 0, time.UTC))).Lease.UPID
	driver := h.dialAndHello()

	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: true})
	row := listRow(t, driver, upid.SessionID)
	if row.Status != dto.SessionStatusRunning {
		t.Fatalf("运行中的行 status 应为 running：%+v", row)
	}
	if row.ApprovalCount != 0 {
		t.Fatalf("没有审批时 approval_count 应为 0：%+v", row)
	}

	host.mustRequest(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upid, "decision_id": "d-status-1", "durable": false,
	})
	row = listRow(t, driver, upid.SessionID)
	if row.ApprovalCount != 1 {
		t.Fatalf("打开一笔审批后 approval_count 应为 1：%+v", row)
	}
	if row.Status != dto.SessionStatusAwaitingApproval {
		t.Fatalf("审批必须覆盖运行态：%+v", row)
	}
}

// TestSessionStatusWithoutObservationHasNoFacts —— 红测 6 的旧组合：
// 旧 sessiond（不上报）→ 行不带未读/失败事实（灰点），驱动/板子都不伪造。
func TestSessionStatusWithoutObservationHasNoFacts(t *testing.T) {
	h, _ := statusHarness(t, -1)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-silent", 0,
		time.Date(2026, 12, 10, 10, 10, 0, 0, time.UTC))).Lease.UPID
	driver := h.dialAndHello()

	row := listRow(t, driver, upid.SessionID)
	if row.Unread || row.FailureKind != "" {
		t.Fatalf("没有上报时不得出现未读/失败事实（不伪造）：%+v", row)
	}
	if row.Status != dto.SessionStatusIdle || row.ApprovalCount != 0 {
		t.Fatalf("没有运行/审批事实时 status=idle、approval_count=0：%+v", row)
	}
}

// TestSessionStatusCoalescesBroadcasts —— 合并窗口：窗口内同一会话的两次变化只广播一次。
func TestSessionStatusCoalescesBroadcasts(t *testing.T) {
	h, _ := statusHarness(t, 50*time.Millisecond)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-burst", 0,
		time.Date(2026, 12, 10, 10, 15, 0, 0, time.UTC))).Lease.UPID
	driver := h.dialAndHello()
	registerBoardObserver(t, driver, "obs-status-burst")

	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: true})
	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: false, FailureKind: "timeout"})

	payload, ok := readBoardEvent(t, driver, 2*time.Second)
	if !ok {
		t.Fatal("合并窗口到期后应发出一条广播")
	}
	if payload["kind"] != "sessions.changed" {
		t.Fatalf("广播 kind = %v，期望 sessions.changed", payload["kind"])
	}
	if _, ok := readBoardEvent(t, driver, 200*time.Millisecond); ok {
		t.Fatal("同一窗口内同一会话的两次变化必须合并成一条广播")
	}
}

// TestSessionStatusForgetEventRemovesFacts —— 红测 7（事件路径）：删除即墓碑，重载后不复活。
func TestSessionStatusForgetEventRemovesFacts(t *testing.T) {
	h, ledger := statusHarness(t, -1)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-forget", 0,
		time.Date(2026, 12, 10, 10, 20, 0, 0, time.UTC))).Lease.UPID

	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: false, FailureKind: "timeout"})
	if _, _, known := ledger.Facts(upid.SessionID); !known {
		t.Fatal("前置：账本应先有该会话")
	}
	publishStatusFact(t, host, upid, contracthub.HostEventSessionForget)
	if _, _, known := ledger.Facts(upid.SessionID); known {
		t.Fatal("session.status.forget 后账本不应还有该会话")
	}
}

// TestSessionDeleteForgetsStatusFacts —— 红测 7（管理路径）：
// 休眠会话删除（无宿主）也必须清账本，而不是只有执行删除的那个 sessiond 知道。
func TestSessionDeleteForgetsStatusFacts(t *testing.T) {
	ledger := sessionstatus.NewTable("")
	h := newHarnessWithOptions(t, Options{
		Index: dormantIndex(t, "s-status-delete"), SessionDataDeleter: &fakeDataDeleter{},
		SessionStatus: ledger, StatusBroadcastInterval: -1,
		Now: func() time.Time { return fixedNow },
	})
	ledger.NoteChat("s-status-delete", true, false, "")
	if !ledger.NoteChat("s-status-delete", false, false, "timeout") {
		t.Fatal("前置：账本应先记下该会话")
	}
	driver := h.dialAndHello()
	driver.mustRequest(contracthub.MethodSessionDelete, map[string]any{"session_id": "s-status-delete"})
	if _, _, known := ledger.Facts("s-status-delete"); known {
		t.Fatal("session.delete 之后账本不应还有该会话（墓碑）")
	}
}

// TestSessionStatusTwoSessionsEndToEnd —— 红测 6（数据端）：
// 两个会话：A 跑完切走（绿）、B 模型失败（红）；session.list 两行事实各自正确。
// 前端对同一份行事实的 tone 判定由 session-status-live.test.mjs 的"后台会话"用例覆盖。
func TestSessionStatusTwoSessionsEndToEnd(t *testing.T) {
	h, _ := statusHarness(t, -1)
	// 两条会话都要出现在目录里：空草稿裁剪只保留一条，所以先给它们一个非零 LastSeq
	// （有盘上内容的会话不是"多余空草稿"——这与真实聊天过的会话同一投影条件）。
	for _, sessionID := range []string{"s-green", "s-red"} {
		mustPut(t, h.index, contracthub.SessionEntry{
			SessionID: sessionID, State: contracthub.SessionStateDormant, LastSeq: 1,
		})
	}
	hostA := h.dialAndHello()
	upidA := mustRegister(t, hostA, hostRun("s-green", 0,
		time.Date(2026, 12, 10, 10, 40, 0, 0, time.UTC))).Lease.UPID
	hostB := h.dialAndHello()
	upidB := mustRegister(t, hostB, hostRun("s-red", 0,
		time.Date(2026, 12, 10, 10, 41, 0, 0, time.UTC))).Lease.UPID
	driver := h.dialAndHello()

	// A：跑完、人已经切走（active=false）→ 未读（绿）。
	publishStatus(t, hostA, upidA, contracthub.SessionStatusObservation{Running: true})
	publishStatus(t, hostA, upidA, contracthub.SessionStatusObservation{Running: false, Active: false})
	// B：跑完但模型原因失败（红）——失败分类压过未读。
	publishStatus(t, hostB, upidB, contracthub.SessionStatusObservation{Running: true})
	publishStatus(t, hostB, upidB, contracthub.SessionStatusObservation{
		Running: false, Active: false, FailureKind: "quota_exhausted",
	})

	green := listRow(t, driver, upidA.SessionID)
	if !green.Unread || green.FailureKind != "" {
		t.Fatalf("A 行应是未读（绿）：%+v", green)
	}
	red := listRow(t, driver, upidB.SessionID)
	if !red.Unread || red.FailureKind != "quota_exhausted" {
		t.Fatalf("B 行应带失败分类（红）：%+v", red)
	}
}

// TestSessionStatusViewedClearsUnreadOnly —— 打开会话只清未读，不清失败分类。
func TestSessionStatusViewedClearsUnreadOnly(t *testing.T) {
	h, ledger := statusHarness(t, -1)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-viewed", 0,
		time.Date(2026, 12, 10, 10, 25, 0, 0, time.UTC))).Lease.UPID

	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: true})
	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: false, FailureKind: "timeout"})
	if unread, kind, _ := ledger.Facts(upid.SessionID); !unread || kind != "timeout" {
		t.Fatalf("前置：真终态转换应同时标未读与失败分类：(%v, %q)", unread, kind)
	}
	publishStatusFact(t, host, upid, contracthub.HostEventSessionViewed)
	unread, kind, known := ledger.Facts(upid.SessionID)
	if !known || unread || kind != "timeout" {
		t.Fatalf("打开会话应只清未读、保留失败分类：(%v, %q, %v)", unread, kind, known)
	}
}

// TestSessionStatusEventsDoNotEnterLiveLane —— 状态事实是 hub 消费的观察面事实，
// 不能同时被当成会话时间线事件扇出（否则前端会收到没有 reducer 的未知 kind）。
func TestSessionStatusEventsDoNotEnterLiveLane(t *testing.T) {
	h, _ := statusHarness(t, -1)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-status-lane", 0,
		time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC))).Lease.UPID
	driver := h.dialAndHello()
	registerBoardObserver(t, driver, "obs-status-lane")

	publishStatus(t, host, upid, contracthub.SessionStatusObservation{Running: true})
	payload, ok := readBoardEvent(t, driver, 2*time.Second)
	if !ok || payload["kind"] != "sessions.changed" {
		t.Fatalf("一条状态事实应只产生 sessions.changed 广播：%v ok=%v", payload, ok)
	}
	if _, ok := readBoardEvent(t, driver, 200*time.Millisecond); ok {
		t.Fatal("状态事实不得作为普通 event 帧再次出现在会话 lane 里")
	}
	if listRow(t, driver, upid.SessionID).Status != dto.SessionStatusRunning {
		t.Fatal("前置：账本的运行期事实应已更新")
	}
}

// 编译期断言：账本实现满足板侧端口（装配点由 boot/hubapp 钉；这里再钉一份，
// 防止端口与 store 方法签名漂移后只有生产装配才红）。
var _ apphub.SessionStatusLedger = (*sessionstatus.Table)(nil)
