package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
)

// lease_test.go — wi-p1-lease 的判据（实施规格 §4 P1「lease 仲裁」）。
//
// 判据打在**线上帧**与**真实持久 epoch 行**上：
//   - 用 store 的 `LeaseArbiter` 而不是内存桩——`LEASE_HELD`/`EPOCH_STALE` 这两条
//     线上语义最终由持久实现负责，桩通过不代表真 hub 通过；
//   - 每条判据都断言帧里的 `error.code`（不是 message 文案）。
//
// 服务端本身不 import store（依赖方向 application → contract）；这里跨过去是测试
// 层的刻意例外（store 侧 wi-p0-lease 的测试也反向依赖 application/hub 的端口形状）。

// fakeClock 是判据用的可推进时钟：接管要发生在 TTL 之后，等 30 秒不是测试。
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(at time.Time) *fakeClock { return &fakeClock{now: at.UTC()} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

// newLeaseHarness 装配「store 持久 epoch + 可推进时钟」的板子。
func newLeaseHarness(t *testing.T) (*harness, *fakeClock) {
	t.Helper()
	clock := newFakeClock(time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC))
	epochs := store.NewLeaseEpochStore(t.TempDir())
	arbiter := store.NewLeaseArbiter(epochs).WithClock(clock.Now)
	return newHarnessWith(t, apphub.NewMemoryIndex(), arbiter, clock.Now), clock
}

// hostRun 造一个"某一段运行"的 UPID（PID + 启动时刻标身份，epoch 由 store 分配）。
func hostRun(sessionID string, epoch uint64, startedAt time.Time) contracthub.UPID {
	return contracthub.UPID{
		SessionID: sessionID,
		Epoch:     epoch,
		PID:       os.Getpid(),
		StartedAt: startedAt.UTC(),
	}
}

func registerHost(t *testing.T, c *client, upid contracthub.UPID) contracthub.Frame {
	t.Helper()
	return c.request(contracthub.MethodHostRegister, map[string]any{"upid": upid})
}

func mustRegister(t *testing.T, c *client, upid contracthub.UPID) contracthub.HostRegisterResult {
	t.Helper()
	return decodeResult[contracthub.HostRegisterResult](t, c.mustRequest(contracthub.MethodHostRegister,
		map[string]any{"upid": upid}))
}

func heartbeat(t *testing.T, c *client, upid contracthub.UPID) contracthub.Frame {
	t.Helper()
	return c.request(contracthub.MethodHostHeartbeat, map[string]any{"upid": upid})
}

func appendEvents(t *testing.T, c *client, upid contracthub.UPID) contracthub.Frame {
	t.Helper()
	return c.request(contracthub.MethodHostAppend, map[string]any{
		"upid":   upid,
		"events": []map[string]any{{"kind": "turn.started", "payload": map[string]any{}}},
	})
}

// TestLeaseRegisterConflictReportsCurrentHolder —— 判据 1：
// 同一会话两个宿主同时 register → 一个成功，一个得 LEASE_HELD 且错误体带当前持有者。
func TestLeaseRegisterConflictReportsCurrentHolder(t *testing.T) {
	h, _ := newLeaseHarness(t)
	first := h.dialAndHello()
	second := h.dialAndHello()
	sessionID := "session-lease-conflict"
	started := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)

	granted := mustRegister(t, first, hostRun(sessionID, 0, started))
	if !granted.Registered || granted.Lease.Epoch != 1 {
		t.Fatalf("首次注册应得 epoch=1，实得 %+v", granted)
	}
	if !granted.EpochAssigned {
		t.Errorf("请求 epoch=0 时应标 epoch_assigned=true（期号由 store 分配）")
	}
	if granted.LeaseTTLMS != LeaseTTL.Milliseconds() || granted.HeartbeatIntervalMS != HeartbeatInterval.Milliseconds() {
		t.Errorf("TTL=%dms interval=%dms，want %d/%d",
			granted.LeaseTTLMS, granted.HeartbeatIntervalMS, LeaseTTL.Milliseconds(), HeartbeatInterval.Milliseconds())
	}

	conflict := registerHost(t, second, hostRun(sessionID, 0, started.Add(time.Hour)))
	expectCode(t, conflict, contracthub.ErrCodeLeaseHeld)
	if conflict.Error.Remedy == "" {
		t.Errorf("LEASE_HELD 必须带 remedy（驱动要能告诉用户下一步）")
	}
	if len(conflict.Error.Data) == 0 {
		t.Fatalf("LEASE_HELD 的错误体必须结构化地带出当前持有者（error.data 为空）")
	}
	var payload leaseHeldPayload
	if err := json.Unmarshal(conflict.Error.Data, &payload); err != nil {
		t.Fatalf("解 error.data: %v（原始 %s）", err, string(conflict.Error.Data))
	}
	if payload.Holder.Epoch != granted.Lease.Epoch {
		t.Errorf("持有者 epoch=%d want %d", payload.Holder.Epoch, granted.Lease.Epoch)
	}
	if payload.Holder.UPID.PID != granted.Lease.UPID.PID ||
		!payload.Holder.UPID.StartedAt.Equal(granted.Lease.UPID.StartedAt) {
		t.Errorf("持有者身份=%+v want %+v", payload.Holder.UPID, granted.Lease.UPID)
	}
	t.Logf("判据1：第二次注册 -> %s holder={epoch:%d pid:%d started_at:%s}",
		conflict.Error.Code, payload.Holder.Epoch, payload.Holder.UPID.PID,
		payload.Holder.UPID.StartedAt.Format(time.RFC3339))
}

// TestLeaseStaleEpochIsRejectedOnAppendAndHeartbeat —— 判据 2：
// 旧 epoch 发 append / heartbeat → EPOCH_STALE（不是静默接受）。
func TestLeaseStaleEpochIsRejectedOnAppendAndHeartbeat(t *testing.T) {
	h, clock := newLeaseHarness(t)
	old := h.dialAndHello()
	sessionID := "session-lease-stale"
	started := time.Date(2026, 11, 2, 8, 10, 0, 0, time.UTC)

	granted := mustRegister(t, old, hostRun(sessionID, 0, started))
	if granted.Lease.Epoch != 1 {
		t.Fatalf("首次注册 epoch=%d want 1", granted.Lease.Epoch)
	}
	// 写权校验通过后才轮到**落盘**：本用例的板没装配事件库（Options.Journal 为空），
	// 所以合法持有者也只能拿到 METHOD_NOT_IMPLEMENTED——这正好证明"先 fence、再谈落盘"，
	// 而不是"先落盘再看写者对不对"。
	if refusal := appendEvents(t, old, granted.Lease.UPID); refusal.Error == nil ||
		refusal.Error.Code != LocalCodeMethodNotImplemented {
		t.Fatalf("持有者的 append 应通过写权校验后才回未实现，实得 %s", mustJSON(refusal))
	}

	// 心跳停超过 TTL（30s）→ 租约过期，另一任宿主接管到 epoch=2。
	clock.Advance(LeaseTTL + time.Second)
	successor := h.dialAndHello()
	taken := mustRegister(t, successor, hostRun(sessionID, 0, started.Add(time.Hour)))
	if taken.Lease.Epoch != granted.Lease.Epoch+1 {
		t.Fatalf("接管 epoch=%d want %d", taken.Lease.Epoch, granted.Lease.Epoch+1)
	}

	// 接管的那一刻板子已经向旧持有者推了 host.lease_revoked：先把它收掉，
	// 否则下面读到的会是这条推送而不是 append 的回执（宿主侧同样要处理交织）。
	if pushed := old.read(); pushed.Method != contracthub.MethodHostLeaseRevoked {
		t.Fatalf("接管后旧持有者应先收到 %s，实得 %s", contracthub.MethodHostLeaseRevoked, mustJSON(pushed))
	}

	stale := granted.Lease.UPID // 旧宿主手里还是 epoch=1
	appendReply := appendEvents(t, old, stale)
	expectCode(t, appendReply, contracthub.ErrCodeEpochStale)
	t.Logf("判据2：旧 epoch append -> %s / %s", appendReply.Error.Code, appendReply.Error.Message)

	heartbeatReply := heartbeat(t, old, stale)
	expectCode(t, heartbeatReply, contracthub.ErrCodeEpochStale)
	if heartbeatReply.Error.Remedy == "" {
		t.Errorf("EPOCH_STALE 必须带 remedy（重新 register 用 epoch=0）")
	}
	t.Logf("判据2：旧 epoch heartbeat -> %s / %s", heartbeatReply.Error.Code, heartbeatReply.Error.Message)

	// 成功续租的反面：新持有者立刻续租应成功（否则上面的拒绝可能只是"谁都不许"）。
	if after := heartbeat(t, successor, taken.Lease.UPID); after.Failed() {
		t.Fatalf("新持有者续租被拒: %s", mustJSON(after))
	}
}

// TestLeaseTakeoverRevokesOldHolderAndBumpsEpoch —— 判据 3：
// 持有者停止心跳（≈ 被杀）→ 新宿主 Epoch=0 申请得旧值+1，且旧持有者收到 lease_revoked。
func TestLeaseTakeoverRevokesOldHolderAndBumpsEpoch(t *testing.T) {
	h, clock := newLeaseHarness(t)
	incumbent := h.dialAndHello()
	sessionID := "session-lease-takeover"
	started := time.Date(2026, 11, 2, 8, 20, 0, 0, time.UTC)

	granted := mustRegister(t, incumbent, hostRun(sessionID, 0, started))
	if granted.Lease.Epoch != 1 {
		t.Fatalf("首次注册 epoch=%d want 1", granted.Lease.Epoch)
	}

	// 续租确实延长写权：两次心跳（各隔 10s）之后，租约仍未到期 → 竞争者必须被拒。
	for i := 0; i < 2; i++ {
		clock.Advance(HeartbeatInterval)
		if reply := heartbeat(t, incumbent, granted.Lease.UPID); reply.Failed() {
			t.Fatalf("第 %d 次心跳失败: %s", i+1, mustJSON(reply))
		}
	}
	challenger := h.dialAndHello()
	expectCode(t,
		registerHost(t, challenger, hostRun(sessionID, 0, started.Add(time.Hour))),
		contracthub.ErrCodeLeaseHeld)
	t.Logf("续租有效：存活持有者在到期前无法被顶替（LEASE_HELD）")

	// 停止心跳（等价于宿主被杀）→ 超时后接管拿到 旧+1。
	clock.Advance(LeaseTTL + time.Second)
	taken := mustRegister(t, challenger, hostRun(sessionID, 0, started.Add(time.Hour)))
	if taken.Lease.Epoch != granted.Lease.Epoch+1 {
		t.Fatalf("接管 epoch=%d want %d（旧值+1）", taken.Lease.Epoch, granted.Lease.Epoch+1)
	}

	// 旧持有者还连着 → 必须收到推送（板 → 宿主 host.lease_revoked）。
	pushed := incumbent.read()
	if pushed.Method != contracthub.MethodHostLeaseRevoked {
		t.Fatalf("旧持有者应收到 %s，实得 %s", contracthub.MethodHostLeaseRevoked, mustJSON(pushed))
	}
	var notice leaseRevokedNotice
	if err := pushed.DecodeParams(&notice); err != nil {
		t.Fatalf("解 lease_revoked: %v", err)
	}
	if notice.SessionID != sessionID ||
		notice.RevokedEpoch != granted.Lease.Epoch ||
		notice.CurrentEpoch != taken.Lease.Epoch ||
		notice.Reason != LeaseRevokeReasonTakenOver {
		t.Errorf("撤销载荷不符: %s", mustJSON(notice))
	}
	if !notice.RevokedUPID.Equal(granted.Lease.UPID) {
		t.Errorf("revoked_upid=%+v want %+v", notice.RevokedUPID, granted.Lease.UPID)
	}
	t.Logf("判据3：接管 epoch %d -> %d，旧持有者收到 %s（revoked_epoch=%d current_epoch=%d）",
		granted.Lease.Epoch, taken.Lease.Epoch, pushed.Method, notice.RevokedEpoch, notice.CurrentEpoch)

	// 撤销之后旧持有者写什么都是 EPOCH_STALE（推送是通知，fencing 才是防线）。
	expectCode(t, appendEvents(t, incumbent, granted.Lease.UPID), contracthub.ErrCodeEpochStale)

	// 主动 deregister 交还写权：回执带 session/epoch，之后同一 UPID 续租 → EPOCH_STALE。
	if reply := incumbent.mustRequest(contracthub.MethodHostDeregister,
		map[string]any{"upid": taken.Lease.UPID}); reply.Failed() {
		t.Fatalf("deregister 失败: %s", mustJSON(reply))
	}
	expectCode(t, heartbeat(t, challenger, taken.Lease.UPID), contracthub.ErrCodeEpochStale)
}

// TestLeaseRPURefusesWhenArbiterNotAssembled —— 没装配持久 epoch 时**不许假装仲裁**：
// 回显式未实现并指明缺 --store-path（内存里记一份 epoch 就是 D9 的双写事故模板）。
func TestLeaseRPURefusesWhenArbiterNotAssembled(t *testing.T) {
	h := newHarnessWith(t, apphub.NewMemoryIndex(), nil, func() time.Time { return fixedNow })
	c := h.dialAndHello()
	reply := registerHost(t, c, hostRun("session-no-arbiter", 0, fixedNow))
	expectCode(t, reply, LocalCodeMethodNotImplemented)
	if !strings.Contains(reply.Error.Remedy, "store-path") {
		t.Errorf("未装配的 remedy 必须指明 --store-path，实得 %q", reply.Error.Remedy)
	}
	t.Logf("未装配：host.register -> %s / %s", reply.Error.Code, reply.Error.Remedy)
}

// TestLeaseErrorCodeMappingTable —— 判据 4：映射表**逐条**有测试，
// 且不是靠字符串包含（消息里带 LEASE_HELD 字样的普通错误不得被当成冲突）。
func TestLeaseErrorCodeMappingTable(t *testing.T) {
	if len(leaseErrorRules) == 0 {
		t.Fatal("映射表为空：LEASE_HELD/EPOCH_STALE 的映射必须显式成表，不能靠 if 链散落")
	}
	for _, rule := range leaseErrorRules {
		// 包一层再判：判等走 errors.Is，不要求调用方把错误原样传上来。
		wrapped := fmt.Errorf("wrapped for test: %w", rule.cause)
		code, remedy := leaseErrorMapping(wrapped)
		if code != rule.code {
			t.Errorf("sentinel %v -> %q，want %q", rule.cause, code, rule.code)
		}
		if remedy == "" {
			t.Errorf("码 %q 没有 remedy", code)
		}
		t.Logf("映射：%-46v -> %s", rule.cause, code)
	}

	// 契约码优先：store 侧已带线上身份的失败必须原样透出（不被重映射成内部错误）。
	storeSide := contracthub.WrapProtocolError(contracthub.ErrCodeEpochStale, "lease expired",
		errors.New("session storage: no live lease for session"))
	if code, _ := leaseErrorMapping(storeSide); code != contracthub.ErrCodeEpochStale {
		t.Errorf("带 EPOCH_STALE 的错误被映射成 %q", code)
	}

	// 不是字符串匹配：文案里出现 LEASE_HELD 的普通错误 → 内部错误码。
	textual := errors.New("LEASE_HELD: this is just prose, not a sentinel")
	if code, _ := leaseErrorMapping(textual); code != LocalCodeLeaseInternal {
		t.Errorf("文案包含 LEASE_HELD 的普通错误被映射成 %q（映射必须基于 sentinel）", code)
	}

	// 未知错误 → 本地码，不冒充冲突/落后（错报会让驱动做错决定）。
	if code, _ := leaseErrorMapping(errors.New("disk on fire")); code != LocalCodeLeaseInternal {
		t.Errorf("未知错误 -> %q want %s", code, LocalCodeLeaseInternal)
	}

	// 真实 store 仲裁器的两个失败也落在同一格里（端到端确认，不是只看 sentinel 表）。
	arbiter := store.NewLeaseArbiter(store.NewLeaseEpochStore(t.TempDir()))
	clock := newFakeClock(time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC))
	arbiter = arbiter.WithClock(clock.Now)
	sessionID := "session-mapping"
	held, err := arbiter.Acquire(context.Background(), contracthub.Lease{
		SessionID: sessionID,
		UPID:      hostRun(sessionID, 0, clock.Now().Add(-time.Hour)),
		ExpiresAt: clock.Now().Add(LeaseTTL),
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	_, conflictErr := arbiter.Acquire(context.Background(), contracthub.Lease{
		SessionID: sessionID,
		UPID:      hostRun(sessionID, 0, clock.Now()),
		ExpiresAt: clock.Now().Add(LeaseTTL),
	})
	if code, _ := leaseErrorMapping(conflictErr); code != contracthub.ErrCodeLeaseHeld {
		t.Errorf("store 冲突 -> %q want LEASE_HELD（err=%v）", code, conflictErr)
	}
	clock.Advance(LeaseTTL + time.Second)
	_, expiredErr := arbiter.Renew(context.Background(), held.UPID, clock.Now().Add(LeaseTTL))
	if code, _ := leaseErrorMapping(expiredErr); code != contracthub.ErrCodeEpochStale {
		t.Errorf("过期续租 -> %q want EPOCH_STALE（err=%v）", code, expiredErr)
	}
}

// TestLeaseRegisterConflictAcrossProcesses —— 判据 1 的**跨进程**形态：
// 真正的第二个 OS 进程连同一根管子申请同一会话的写权，必须得 LEASE_HELD 并看到
// 当前持有者（pid/epoch 指向父进程那一段运行）。
func TestLeaseRegisterConflictAcrossProcesses(t *testing.T) {
	h, _ := newLeaseHarness(t)
	owner := h.dialAndHello()
	sessionID := "session-lease-crossproc"
	started := time.Date(2026, 11, 2, 8, 30, 0, 0, time.UTC)

	granted := mustRegister(t, owner, hostRun(sessionID, 0, started))
	if granted.Lease.Epoch != 1 {
		t.Fatalf("父进程注册 epoch=%d want 1", granted.Lease.Epoch)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("定位测试二进制（跨进程判据要拉起自己）: %v", err)
	}
	command := exec.Command(self, "-test.run=^TestLeaseHostHelperProcess$", "-test.timeout=60s")
	command.Env = append(os.Environ(),
		"SEELEX_LEASE_HELPER_PIPE="+h.path,
		"SEELEX_LEASE_HELPER_INSTALL="+testInstallID,
		"SEELEX_LEASE_HELPER_SESSION="+sessionID,
	)
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		t.Fatalf("拉起子进程: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- command.Wait() }()
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("子进程失败: %v\n%s", err, output.String())
		}
	case <-time.After(45 * time.Second):
		_ = command.Process.Kill()
		t.Fatalf("子进程超时未退出\n%s", output.String())
	}

	frame, ok := parseHelperFrame(t, output.String())
	if !ok {
		t.Fatalf("子进程没有输出 HELPER_REGISTER 帧\n%s", output.String())
	}
	expectCode(t, frame, contracthub.ErrCodeLeaseHeld)
	var payload leaseHeldPayload
	if err := json.Unmarshal(frame.Error.Data, &payload); err != nil {
		t.Fatalf("解子进程收到的 error.data: %v", err)
	}
	if payload.Holder.UPID.PID != os.Getpid() || payload.Holder.Epoch != granted.Lease.Epoch {
		t.Errorf("跨进程持有者=%+v want pid=%d epoch=%d",
			payload.Holder.UPID, os.Getpid(), granted.Lease.Epoch)
	}
	t.Logf("判据1（跨进程）：pid=%d 的第二个进程 -> %s holder pid=%d epoch=%d",
		command.Process.Pid, frame.Error.Code, payload.Holder.UPID.PID, payload.Holder.Epoch)
}

// TestLeaseHostHelperProcess 是跨进程判据的**子进程侧**：没有环境变量时跳过，
// 以免它混进常规测试列表。
func TestLeaseHostHelperProcess(t *testing.T) {
	pipePath := os.Getenv("SEELEX_LEASE_HELPER_PIPE")
	if pipePath == "" {
		t.Skip("只在 TestLeaseRegisterConflictAcrossProcesses 以子进程方式拉起时运行")
	}
	installID := os.Getenv("SEELEX_LEASE_HELPER_INSTALL")
	sessionID := os.Getenv("SEELEX_LEASE_HELPER_SESSION")
	conn, err := Dial(context.Background(), pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("子进程连板子: %v", err)
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)

	hello, err := contracthub.NewRequestFrame("h1", contracthub.MethodHello, map[string]any{
		"install_id": installID, "driver_id": "lease-helper", "kind": "sessiond",
	})
	if err != nil {
		t.Fatalf("构造 hello: %v", err)
	}
	if err := writer.WriteFrame(hello); err != nil {
		t.Fatalf("写 hello: %v", err)
	}
	if reply := readFrameWithTimeout(t, reader, 10*time.Second); reply.Failed() {
		t.Fatalf("子进程 hello 被拒: %s", mustJSON(reply))
	}

	register, err := contracthub.NewRequestFrame("r1", contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{
			SessionID: sessionID, Epoch: 0, PID: os.Getpid(), StartedAt: time.Now().UTC(),
		},
	})
	if err != nil {
		t.Fatalf("构造 host.register: %v", err)
	}
	if err := writer.WriteFrame(register); err != nil {
		t.Fatalf("写 host.register: %v", err)
	}
	reply := readFrameWithTimeout(t, reader, 10*time.Second)
	fmt.Printf("HELPER_REGISTER %s\n", mustJSON(reply))
}

// parseHelperFrame 从子进程输出里取回那一条 HELPER_REGISTER 帧。
func parseHelperFrame(t *testing.T, output string) (contracthub.Frame, bool) {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		const prefix = "HELPER_REGISTER "
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		var frame contracthub.Frame
		if err := json.Unmarshal([]byte(strings.TrimPrefix(trimmed, prefix)), &frame); err != nil {
			t.Fatalf("子进程帧不是合法 JSON: %v（%s）", err, trimmed)
		}
		return frame, true
	}
	return contracthub.Frame{}, false
}

// readFrameWithTimeout 是有界读：子进程卡住时判据要失败，而不是挂到测试超时。
func readFrameWithTimeout(t *testing.T, reader *contracthub.FrameReader, budget time.Duration) contracthub.Frame {
	t.Helper()
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		frame, err := reader.ReadFrame()
		results <- outcome{frame, err}
	}()
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatalf("子进程读帧: %v", result.err)
		}
		return result.frame
	case <-time.After(budget):
		t.Fatalf("子进程读帧超时 %s", budget)
		return contracthub.Frame{}
	}
}

// releaseCountingArbiter 在真实 store 仲裁器外统计 Release 调用：
// 断连释放租约的证据要看"释放确实发生了"，只看下一任能不能注册是不够的
// （TTL 到期也能让注册成功，那不是本判据）。
type releaseCountingArbiter struct {
	apphub.LeaseArbiter
	mu       sync.Mutex
	releases []contracthub.UPID
}

func (a *releaseCountingArbiter) Release(ctx context.Context, upid contracthub.UPID) error {
	a.mu.Lock()
	a.releases = append(a.releases, upid)
	a.mu.Unlock()
	return a.LeaseArbiter.Release(ctx, upid)
}

// waitUnboundHost 等服务端把断连连接的宿主路由摘干净（EOF 处理是异步的）。
func waitUnboundHost(t *testing.T, h *harness, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, _, bound := h.server.hostBindingOf(sessionID); !bound {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("断连后 5s 宿主路由仍未摘除")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestDropHostReleasesLeaseSoNextHostTakesOverImmediately —— 宿主进程异常死亡
// （连接 EOF）后，hub 必须主动释放该会话的写权租约：下一任宿主用 epoch=0 立即
// 拿到 旧+1，而不是等 TTL（30s）过期。旧宿主若仍活着继续写，写入会被 fencing
// 拒绝（store 读不到有效租约 → fail-closed）——释放租约只影响"新宿主多久能接管"，
// 不影响写权安全（fencing 论证见 lease.go dropHost 注释）。
func TestDropHostReleasesLeaseSoNextHostTakesOverImmediately(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC))
	epochs := store.NewLeaseEpochStore(t.TempDir())
	arbiter := &releaseCountingArbiter{LeaseArbiter: store.NewLeaseArbiter(epochs).WithClock(clock.Now)}
	h := newHarnessWith(t, apphub.NewMemoryIndex(), arbiter, clock.Now)

	sessionID := "session-drop-release"
	first := h.dialAndHello()
	granted := mustRegister(t, first, hostRun(sessionID, 0, clock.Now().Add(-time.Minute)))
	if granted.Lease.Epoch != 1 {
		t.Fatalf("首次注册应得 epoch=1，实得 %+v", granted)
	}

	// 宿主死亡 = 连接断开（EOF 路径，不是 deregister）。
	first.close()
	waitUnboundHost(t, h, sessionID)

	// 立即为同会话注册下一任宿主（epoch=0 请求，时钟未推进）：修复前这里
	// LEASE_HELD（租约还剩 ~30s），修复后立即拿到 epoch=2。
	second := h.dialAndHello()
	taken := decodeResult[contracthub.HostRegisterResult](t, second.mustRequest(
		contracthub.MethodHostRegister, map[string]any{"upid": hostRun(sessionID, 0, clock.Now())}))
	if !taken.Registered || taken.Lease.Epoch != granted.Lease.Epoch+1 {
		t.Fatalf("断连后的接管注册应立即得到 epoch=%d，实得 %+v", granted.Lease.Epoch+1, taken)
	}
	// 期号归属不因释放而丢失：register 回执必须仍能报出崩溃那一任的 epoch
	// （interrupted.previous_epoch 的来源；读数兜底见 previousHostReadout）。
	if taken.PreviousEpoch != granted.Lease.Epoch || !taken.Takeover {
		t.Fatalf("接管归属不符：previous=%d takeover=%v，期望 previous=%d takeover=true",
			taken.PreviousEpoch, taken.Takeover, granted.Lease.Epoch)
	}

	// 释放证据：dropHost 对"不再有任何绑定"的会话主动 Release（upid 是断连前绑定的那版）。
	arbiter.mu.Lock()
	defer arbiter.mu.Unlock()
	found := false
	for _, upid := range arbiter.releases {
		if upid.SessionID == sessionID && upid.Epoch == granted.Lease.Epoch {
			found = true
		}
	}
	if !found {
		t.Fatalf("断连没有触发租约释放（期望 Release(session=%s epoch=%d)），实际释放：%+v",
			sessionID, granted.Lease.Epoch, arbiter.releases)
	}
}
