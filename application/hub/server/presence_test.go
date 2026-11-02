package server

// presence_test.go —— P0 的判据：**一份 board.state 回执就要能回答**
//
//  1. 哪个会话由哪个 pid 承载（`hosts[].pid` / `lease_epoch` / `started_at`）；
//  2. 它处于什么阶段（`hosts[].phase`：idle|busy|draining|drained，来自心跳载荷）；
//  3. 哪些前端在线、各自跑的是哪次构建、各自 ack 到哪个 seq（`frontends[]`）。
//
// 三条纪律也在用例里钉住：字段全 omitempty（老读侧零影响）、前端退场后登记行消失、
// 未报的格如实留空（不猜 pid、不把"没报"写成 idle）。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
)

// newPresenceHarness 装配一台**有持久 epoch**、也有推送面的板子：
// 承载可观测要同时用上两份事实（store 授予的 lease + 扇出器的观察者表），
// 少一样就测不到"一份回执答出全部"。
func newPresenceHarness(t *testing.T) (*harness, *fakeClock) {
	t.Helper()
	clock := newFakeClock(time.Date(2026, 11, 9, 9, 0, 0, 0, time.UTC))
	arbiter := store.NewLeaseArbiter(store.NewLeaseEpochStore(t.TempDir())).WithClock(clock.Now)
	fanout := apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now})
	return newHarnessWithPush(t, apphub.NewMemoryIndex(), arbiter, clock.Now, fanout), clock
}

// requestSkippingPushes 发一条命令并在**同一条连接**上跳过推送帧取回执。
//
// 为什么需要它：一条连接注册过观察者之后，推送（synced/replay/gap/event）与回执
// 共用这根管道，盲读下一帧会读到一条推送——回执丢掉之后测试会以"params is nil"
// 这种看不懂的样子失败。跳过推送是驱动侧读循环本来就要做的事，这里只是照做。
func requestSkippingPushes(t *testing.T, c *client, method string, params any) contracthub.Frame {
	t.Helper()
	frame, err := contracthub.NewRequestFrame("c1", method, params)
	if err != nil {
		t.Fatalf("NewRequestFrame(%q): %v", method, err)
	}
	if err := c.writer.WriteFrame(frame); err != nil {
		t.Fatalf("写 %q: %v", method, err)
	}
	for {
		reply := c.read()
		if reply.IsRequest() {
			continue
		}
		return reply
	}
}

// hostPresenceOf 从 board.state 回执里取某会话的承载行（找不到即失败）。
func hostPresenceOf(t *testing.T, state boardStateResult, sessionID string) contracthub.HostEntry {
	t.Helper()
	for _, entry := range state.Hosts {
		if entry.SessionID == sessionID {
			return entry
		}
	}
	t.Fatalf("board.state 的 hosts[] 里没有 %q：%s", sessionID, mustJSON(state.Hosts))
	return contracthub.HostEntry{}
}

// frontendOf 从 board.state 回执里取某个前端实例的登记行。
func frontendOf(t *testing.T, state boardStateResult, observerID string) contracthub.FrontendEntry {
	t.Helper()
	for _, entry := range state.Frontends {
		if entry.ObserverID == observerID {
			return entry
		}
	}
	t.Fatalf("board.state 的 frontends[] 里没有 %q：%s", observerID, mustJSON(state.Frontends))
	return contracthub.FrontendEntry{}
}

// TestBoardStateAnswersWhoHostsWhatPhaseAndWhichFrontendsAcked 是 P0 的主判据。
func TestBoardStateAnswersWhoHostsWhatPhaseAndWhichFrontendsAcked(t *testing.T) {
	h, clock := newPresenceHarness(t)
	hostSide := h.dialAndHello()
	driverSide := h.dialAndHello()
	sessionID := "session-presence"
	started := clock.Now().Add(-time.Minute)

	granted := mustRegister(t, hostSide, hostRun(sessionID, 0, started))
	if granted.Lease.Epoch != 1 {
		t.Fatalf("首次注册应得 epoch=1：%+v", granted)
	}
	upid := granted.Lease.UPID.Normalize()

	// 1) 注册之后、第一次心跳之前：pid/epoch/started_at 已经在，phase 缺省 idle。
	state := decodeResult[boardStateResult](t, requestSkippingPushes(t, driverSide, contracthub.MethodBoardState, map[string]any{}))
	entry := hostPresenceOf(t, state, sessionID)
	if entry.PID != upid.PID {
		t.Errorf("hosts[].pid=%d want %d（哪个 pid 承载这个会话）", entry.PID, upid.PID)
	}
	if entry.LeaseEpoch != 1 {
		t.Errorf("hosts[].lease_epoch=%d want 1", entry.LeaseEpoch)
	}
	if entry.Phase != contracthub.HostPhaseIdle {
		t.Errorf("注册后未心跳时 phase=%q want %q（缺省不是 busy）", entry.Phase, contracthub.HostPhaseIdle)
	}
	if entry.StartedAt.IsZero() {
		t.Errorf("hosts[].started_at 缺失：哪一段运行就没法区分了")
	}

	// 2) 心跳带 phase=busy → 回执如实反映（不新增方法名，只多一格载荷）。
	busyHeartbeat := hostSide.request(contracthub.MethodHostHeartbeat, map[string]any{
		"upid": upid, "phase": contracthub.HostPhaseBusy,
	})
	if busyHeartbeat.Error != nil {
		t.Fatalf("host.heartbeat(phase=busy) 被拒：%s", mustJSON(busyHeartbeat.Error))
	}
	state = decodeResult[boardStateResult](t, requestSkippingPushes(t, driverSide, contracthub.MethodBoardState, map[string]any{}))
	if phase := hostPresenceOf(t, state, sessionID).Phase; phase != contracthub.HostPhaseBusy {
		t.Errorf("心跳报 busy 之后 phase=%q want %q", phase, contracthub.HostPhaseBusy)
	}

	// 3) 未知阶段不得把登记表写成谎话：仍是上一次的真实观测。
	junkHeartbeat := hostSide.request(contracthub.MethodHostHeartbeat, map[string]any{
		"upid": upid, "phase": "某个不在词表里的阶段",
	})
	if junkHeartbeat.Error != nil {
		t.Fatalf("未知 phase 不该让心跳整体失败（它是可选格）：%s", mustJSON(junkHeartbeat.Error))
	}
	state = decodeResult[boardStateResult](t, requestSkippingPushes(t, driverSide, contracthub.MethodBoardState, map[string]any{}))
	if phase := hostPresenceOf(t, state, sessionID).Phase; phase != contracthub.HostPhaseBusy {
		t.Errorf("未知 phase 之后 phase=%q want %q（保持上一次观测）", phase, contracthub.HostPhaseBusy)
	}

	// 4) 前端：observer.register 的 pid/build_id 两格进 frontends[]，observer.ack 的
	//    钳制后游标进 cursors —— 一份回执同时答出"谁在线、看到哪"。
	registerOverPipe(t, driverSide, "obs-presence", 16, 0)
	state = decodeResult[boardStateResult](t, requestSkippingPushes(t, driverSide, contracthub.MethodBoardState, map[string]any{}))
	frontend := frontendOf(t, state, "obs-presence")
	if frontend.PID != 0 {
		// 这条用例的注册没带 pid（老驱动的形状）：如实留空，不猜本进程 pid。
		t.Errorf("未报 pid 时 frontends[].pid=%d want 0（不猜）", frontend.PID)
	}
	if frontend.Kind != "tui" || frontend.DriverID != "test-driver" {
		t.Errorf("frontends[] 身份不对：%s", mustJSON(frontend))
	}
	if len(frontend.SessionIDs) != 1 || frontend.SessionIDs[0] != pushSession {
		t.Errorf("frontends[].session_ids 应来自注册的 filter：%s", mustJSON(frontend))
	}
	if frontend.AttachedAt.IsZero() {
		t.Errorf("frontends[].attached_at 缺失")
	}

	ack := requestSkippingPushes(t, driverSide, contracthub.MethodObserverAck, map[string]any{
		"observer_id": "obs-presence",
		"cursors":     map[string]uint64{pushSession: 3},
	})
	if ack.Error != nil {
		t.Fatalf("observer.ack 被拒：%s", mustJSON(ack.Error))
	}
	state = decodeResult[boardStateResult](t, requestSkippingPushes(t, driverSide, contracthub.MethodBoardState, map[string]any{}))
	if got := frontendOf(t, state, "obs-presence").Cursors[pushSession]; got != 3 {
		t.Errorf("frontends[].cursors[%s]=%d want 3（各自 ack 到哪个 seq）", pushSession, got)
	}
}

// TestBoardStatePresenceFieldsAreOptional —— P0 的回滚承诺：两块登记全 omitempty。
//
// 一条什么都没有的板子，回执里**不该出现** hosts/frontends 两个键：老读侧看到的
// 是与 P0 之前逐字相同的那份 JSON（多出来的键会被忽略，但"空数组"与"没有这个键"
// 对严格解码的读侧不是同一句话）。
func TestBoardStatePresenceFieldsAreOptional(t *testing.T) {
	h := newHarness(t)
	driver := h.dialAndHello()
	frame := driver.mustRequest(contracthub.MethodBoardState, map[string]any{})
	raw, err := json.Marshal(frame.Result)
	if err != nil {
		t.Fatalf("编回执：%v", err)
	}
	// Result 是 json.RawMessage 时直接比对原文；否则按解码后的对象重新编一遍。
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("回执不是对象：%v\n%s", err, raw)
	}
	for _, key := range []string{"hosts", "frontends"} {
		if _, present := payload[key]; present {
			t.Errorf("空板上回执不该出现 %q（P0 回滚承诺：字段全 omitempty）：%s", key, mustJSON(payload))
		}
	}
}

// TestFrontendPresenceDisappearsWhenObserverLeaves —— 前端可随时死：死掉只该让
// 这一行消失（它不在 liveness 面里，消失不触发任何收尾）。
func TestFrontendPresenceDisappearsWhenObserverLeaves(t *testing.T) {
	h, clock := newPresenceHarness(t)
	hostSide := h.dialAndHello()
	driverSide := h.dialAndHello()
	sessionID := "session-frontend-leave"
	mustRegister(t, hostSide, hostRun(sessionID, 0, clock.Now()))

	registerOverPipe(t, driverSide, "obs-leave", 16, 0)
	state := decodeResult[boardStateResult](t, hostSide.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	frontendOf(t, state, "obs-leave")

	unregistered := requestSkippingPushes(t, driverSide, contracthub.MethodObserverUnreg, map[string]any{
		"observer_id": "obs-leave",
	})
	var result observerUnregisterResult
	if err := unregistered.DecodeResult(&result); err != nil {
		t.Fatalf("解 observer.unregister 回执：%v", err)
	}
	if !result.Unregistered {
		t.Fatalf("observer.unregister 应回 unregistered=true：%s", mustJSON(result))
	}

	state = decodeResult[boardStateResult](t, hostSide.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	for _, entry := range state.Frontends {
		if entry.ObserverID == "obs-leave" {
			t.Fatalf("注销后 frontends[] 仍留着 %q：%s", entry.ObserverID, mustJSON(state.Frontends))
		}
	}
	// 会话承载不受影响：前端走了，宿主还在（P0 不改行为，这条是它的钉子）。
	hostPresenceOf(t, state, sessionID)
}

// TestHostPresenceDisappearsOnDeregister —— 宿主交还写权后，登记行必须消失：
// 留一行"看起来还在承载"的幽灵，读的人会去找一个不存在的 pid。
func TestHostPresenceDisappearsOnDeregister(t *testing.T) {
	h, _ := newLeaseHarness(t)
	hostSide := h.dialAndHello()
	driverSide := h.dialAndHello()
	sessionID := "session-host-leave"
	granted := mustRegister(t, hostSide, hostRun(sessionID, 0, fixedNow))
	upid := granted.Lease.UPID.Normalize()

	state := decodeResult[boardStateResult](t, driverSide.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	hostPresenceOf(t, state, sessionID)

	deregistered := hostSide.request(contracthub.MethodHostDeregister, map[string]any{"upid": upid})
	if deregistered.Error != nil {
		t.Fatalf("host.deregister 被拒：%s", mustJSON(deregistered.Error))
	}
	state = decodeResult[boardStateResult](t, driverSide.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	for _, entry := range state.Hosts {
		if entry.SessionID == sessionID {
			t.Fatalf("deregister 后 hosts[] 仍留着 %q：%s", entry.SessionID, mustJSON(state.Hosts))
		}
	}
}

// TestHostPhaseDrainedComesFromDrainedFrame —— drain 一开始宿主就停心跳，所以
// "已收完"只能由 host.drained 交代；回执必须能把这一态读出来。
func TestHostPhaseDrainedComesFromDrainedFrame(t *testing.T) {
	h, _ := newLeaseHarness(t)
	hostSide := h.dialAndHello()
	driverSide := h.dialAndHello()
	sessionID := "session-drained-phase"
	granted := mustRegister(t, hostSide, hostRun(sessionID, 0, fixedNow))
	upid := granted.Lease.UPID.Normalize()

	// 收尾开始的那一帧（draining）走心跳；收完的那一帧走 host.drained。
	draining := hostSide.request(contracthub.MethodHostHeartbeat, map[string]any{
		"upid": upid, "phase": contracthub.HostPhaseDraining,
	})
	if draining.Error != nil {
		t.Fatalf("host.heartbeat(phase=draining) 被拒：%s", mustJSON(draining.Error))
	}
	state := decodeResult[boardStateResult](t, driverSide.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if phase := hostPresenceOf(t, state, sessionID).Phase; phase != contracthub.HostPhaseDraining {
		t.Errorf("draining 心跳之后 phase=%q want %q", phase, contracthub.HostPhaseDraining)
	}

	drained := hostSide.request(contracthub.MethodHostDrained, contracthub.HostDrainedParams{
		UPID: upid, AckedSeq: 7, Reason: "测试：收尾完成",
	})
	if drained.Error != nil {
		t.Fatalf("host.drained 被拒：%s", mustJSON(drained.Error))
	}
	state = decodeResult[boardStateResult](t, driverSide.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if phase := hostPresenceOf(t, state, sessionID).Phase; phase != contracthub.HostPhaseDrained {
		t.Errorf("host.drained 之后 phase=%q want %q", phase, contracthub.HostPhaseDrained)
	}
}

// TestHostPhasesWordListIsClosed —— 阶段词表是封闭的（契约层的唯一口径）。
func TestHostPhasesWordListIsClosed(t *testing.T) {
	want := []string{"idle", "busy", "draining", "drained"}
	if got := contracthub.HostPhases(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("HostPhases()=%v want %v", got, want)
	}
	for _, phase := range want {
		if !contracthub.IsKnownHostPhase(phase) {
			t.Errorf("IsKnownHostPhase(%q)=false", phase)
		}
	}
	for _, phase := range []string{"", "IDLE", "running", "drain"} {
		if contracthub.IsKnownHostPhase(phase) {
			t.Errorf("IsKnownHostPhase(%q)=true，但它不在词表内", phase)
		}
	}
}
