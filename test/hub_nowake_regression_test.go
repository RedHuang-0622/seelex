package test

// hub_nowake_regression_test.go —— c2a88308（contract v24 `no_wake` + 断连释放租约）
// 的仓库级回归钉版。
//
// 三个方向，各钉一层，互不重复：
//
//  1. wire 兼容（TestSessionAttachNoWakeWireCompat）：旧驱动不带 no_wake 字段
//     → 解码仍是前台语义；新字段的编解码不破坏 v23 形状。方法总数判据
//     （v24 只加可选参数、方法仍 87 个）由 contract/hub/hub_test.go 钉住，这里不重复。
//  2. 断连接管进程级（TestHostCrashReleasesLeaseForForegroundAttach）：真宿主
//     OS 进程被 kill → 板子检测 EOF → 断连释放租约 → 前台 attach 立即成功并唤醒
//     新宿主。修复前这里只能等 LeaseTTL（30s）或回 20s HOST_UNREACHABLE 硬失败，
//     所以"10s 内成功 + 租约立即释放"是与既有
//     TestSessiondHostRecoverAfterRealKill（等租约 TTL 到期后由新宿主接管）互补
//     而非重复的判据。
//  3. no_wake 跨层（TestSessionAttachNoWakeDoesNotWakeViaRPC）：单元判据
//     application/hub/server/attach_rpc_test.go 的
//     TestSessionAttachNoWakeDoesNotLaunchHost 直接打 handler、launcher 用假件；
//     本用例走真管道 + 真帧编解码 + 真 hub 收件循环，并断言 hub 日志零唤醒行。
//
// 运行（进程级判据需显式开启）：
//
//	go test ./test/ -run 'TestSessionAttachNoWake|TestHostCrashReleasesLease' -count=1 -v
//	SEELEX_PROCESS_TEST=1 go test ./test/ -run TestHostCrashReleasesLease -count=1 -v

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot"
	sessiondapp "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// ---------------------------------------------------------------------------
// 方向 1：no_wake 的 wire 兼容
// ---------------------------------------------------------------------------

// TestSessionAttachNoWakeWireCompat 钉住 v24 no_wake 字段的线上兼容：
// v23 旧驱动不认识这个字段——它发出去的帧里没有 no_wake，v24 板解码后必须
// 落回前台语义（false）；v24 新驱动的显式 true/false 都按字面解码；反向编码
// 时 false 不得把 no_wake 键写上 wire（omitempty），否则 v23 板会把新驱动
// 全员判成"后台轮询"。
func TestSessionAttachNoWakeWireCompat(t *testing.T) {
	cases := []struct {
		name  string
		frame string
		want  bool
	}{
		{"v23旧驱动不带字段_落回前台语义", `{"session_id":"s-1"}`, false},
		{"v24新驱动显式true", `{"session_id":"s-1","no_wake":true}`, true},
		{"v24新驱动显式false", `{"session_id":"s-1","no_wake":false}`, false},
	}
	for _, tc := range cases {
		var params contracthub.SessionAttachParams
		if err := json.Unmarshal([]byte(tc.frame), &params); err != nil {
			t.Fatalf("%s：帧无法解码: %v", tc.name, err)
		}
		if params.NoWake != tc.want {
			t.Fatalf("%s：NoWake 解码 = %v，期望 %v（no_wake 线上兼容被破坏）",
				tc.name, params.NoWake, tc.want)
		}
		if params.SessionID != "s-1" {
			t.Fatalf("%s：session_id 解码 = %q，期望 s-1", tc.name, params.SessionID)
		}
	}

	// 反向：NoWake=false 的参数帧不得出现 no_wake 键（v23 板按未知字段忽略也能
	// 跑，但干净 wire 是契约纪律：缺省语义不占线上形状）。
	legacy, err := json.Marshal(contracthub.SessionAttachParams{SessionID: "s-1"})
	if err != nil {
		t.Fatalf("前台参数编码失败: %v", err)
	}
	if strings.Contains(string(legacy), "no_wake") {
		t.Fatalf("NoWake=false 的帧出现了 no_wake 键，违反 omitempty 纪律：%s", legacy)
	}
	background, err := json.Marshal(contracthub.SessionAttachParams{SessionID: "s-1", NoWake: true})
	if err != nil {
		t.Fatalf("后台参数编码失败: %v", err)
	}
	if !strings.Contains(string(background), `"no_wake":true`) {
		t.Fatalf("NoWake=true 的帧缺 no_wake:true：%s", background)
	}
}

// ---------------------------------------------------------------------------
// 方向 3：no_wake 的跨层判据（真管道 + 真帧编解码 + 真 hub 收件循环）
// ---------------------------------------------------------------------------

// rpcWakeLauncher 是记录型启动器：Launch 被调一次记一条 Reason，并按 fixture
// 的装配起一个真宿主（in-process，连同一真管道）。唤醒方（hub Wake）会等它
// 注册完成，所以异步起是安全的。
//
// 宿主的会话读面（session.snapshot / session.history）复用生产装配点
// sessiondapp.SessionReadInvocations——attach 的基线要穿宿主隧道，没有读面的
// 宿主会把前台路径钉成 METHOD_NOT_IMPLEMENTED，那不是被测行为。
type rpcWakeLauncher struct {
	pipe, stateDir, dataRoot string

	mu      sync.Mutex
	reasons []string
	hosts   []*boot.SessiondHost
	stores  []*store.Stores
}

func (l *rpcWakeLauncher) Launch(ctx context.Context, request apphub.LaunchRequest) error {
	l.mu.Lock()
	l.reasons = append(l.reasons, request.Reason)
	l.mu.Unlock()
	allowMultiProcess := true
	stores, err := store.OpenStores(l.dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		return fmt.Errorf("launcher 打开数据根失败: %w", err)
	}
	storePath := filepath.Join(l.dataRoot, "sessions")
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: l.pipe, StateDir: l.stateDir, SessionID: request.SessionID,
		DataRoot: l.dataRoot, Turn: &scriptedTurn{deltas: []string{"接"}},
		Inflight:    boot.FileInflightStore{DataRoot: l.dataRoot},
		Invocations: sessiondapp.SessionReadInvocations(stores, storePath),
		Out:         io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		_ = stores.Close()
		return fmt.Errorf("launcher 起宿主失败: %w", err)
	}
	go func() { _ = host.Serve() }()
	l.mu.Lock()
	l.hosts = append(l.hosts, host)
	l.stores = append(l.stores, stores)
	l.mu.Unlock()
	return nil
}

func (l *rpcWakeLauncher) launchCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.reasons)
}

func (l *rpcWakeLauncher) shutdownHosts() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, host := range l.hosts {
		_ = host.Shutdown("用例结束")
	}
	for _, stores := range l.stores {
		_ = stores.Close()
	}
	l.hosts, l.stores = nil, nil
}

// newWakeFixture 起一个**空草稿**会话（dormant + LastSeq=0）的现场。
func newWakeFixture(t *testing.T, sessionID string) (*sessionFixture, *rpcWakeLauncher) {
	t.Helper()
	return newWakeFixtureSeeded(t, sessionID, false)
}

// newWakeFixtureSeeded 与 newWakeFixture 同款现场，seedHistory=true 时在起板前
// 先写一行已发布消息，让会话落成"有历史的休眠会话"（dormant + LastSeq>0）。
//
// 为什么要两种现场：懒启动语义（1f3a5e32，`Server.isUnmaterializedEmptyDraft`）
// 下，空草稿 attach 会短路返回空基线、**按设计不需要宿主**。本用例前半段
// no_wake 正好用这个现场；后半段要证"前台 attach 仍然唤醒"，就必须给一个
// 真正需要宿主才能读的会话（有历史），否则前台路径也走空草稿短路，用例会把
// "懒启动"误判成"前台不唤醒"。断言本身不放宽，只补前置条件。
func newWakeFixtureSeeded(t *testing.T, sessionID string, seedHistory bool) (*sessionFixture, *rpcWakeLauncher) {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	dataRoot := filepath.Join(root, "data")
	for _, dir := range []string{stateDir, dataRoot, filepath.Join(dataRoot, "sessions")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建目录失败 %s: %v", dir, err)
		}
	}
	if seedHistory {
		seedWakeFixtureHistory(t, dataRoot, sessionID)
	}
	pipe := fmt.Sprintf(`\\.\pipe\seelex-test-nowake-%d-%d`, os.Getpid(), time.Now().UnixNano())
	logs := &syncLog{}
	launcher := &rpcWakeLauncher{pipe: pipe, stateDir: stateDir, dataRoot: dataRoot}
	hub, err := boot.RunHub(boot.HubOptions{
		Version: "test", StateDir: stateDir, PipePath: pipe,
		StorePath:    filepath.Join(dataRoot, "sessions"),
		EventHistory: apphub.NewMemoryJournal(),
		Leases:       leaseArbiterOn(t, filepath.Join(root, "lease")),
		Launcher:     launcher,
		Out:          logs,
	})
	if err != nil {
		t.Fatalf("起 hub 失败: %v", err)
	}
	go func() { _ = hub.Serve() }()
	t.Cleanup(func() { _ = hub.Shutdown() })
	t.Cleanup(launcher.shutdownHosts)
	fixture := &sessionFixture{
		t: t, dataRoot: dataRoot, stateDir: stateDir, pipe: pipe, hub: hub, logs: logs,
	}
	if seedHistory {
		// 有历史的会话由冷启动重建进索引（与 startDriverBoard 的 seed 同一条路径），
		// 不能再 session.create（索引里已有行，create 不做覆盖）。
		return fixture, launcher
	}
	// 建一个在册会话（有索引行，宿主可被唤醒）。
	driver := dialTestDriver(t, pipe, stateDir, "driver-nowake-fixture")
	if _, err := driver.call(contracthub.MethodSessionCreate, map[string]any{
		"session_id": sessionID,
	}); err != nil {
		t.Fatalf("session.create 失败: %v", err)
	}
	return fixture, launcher
}

// seedWakeFixtureHistory 在起板前写一行已发布消息：冷启动重建会把它索引成
// dormant + LastSeq=1 的会话（有历史、无宿主），正是"用户回到旧会话"的现场。
func seedWakeFixtureHistory(t *testing.T, dataRoot, sessionID string) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("打开数据根失败: %v", err)
	}
	defer func() { _ = stores.Close() }()
	rows := []store.Event{{
		Seq: 1, Kind: store.EventKindUserInput, Role: "user",
		Content: "你好", CreatedAt: time.Now().UTC(),
	}}
	if err := store.NewCommitWriter(stores.Router).WriteMessages(context.Background(), "", sessionID, rows); err != nil {
		t.Fatalf("写历史消息行 %s: %v", sessionID, err)
	}
}

// TestSessionAttachNoWakeDoesNotWakeViaRPC 是方向 3 的跨层判据：
// 后台书签轮询（no_wake=true）走**完整线协议**打到板上，宿主不在册时必须回
// HOST_UNREACHABLE，且 launcher 一次都不被调（日志零唤醒行）；前台对照
// （no_wake=false）照常唤醒成功——修复不许把前台路径弄坏。
//
// 前台对照的现场是"有历史的休眠会话"（dormant + LastSeq>0），不是空草稿：
// 懒启动语义下空草稿 attach 由 `isUnmaterializedEmptyDraft` 短路、按设计不
// 需要宿主，那条路径不负责证明"前台唤醒"，混在一起会让判据失真。
//
// 与单元判据 TestSessionAttachNoWakeDoesNotLaunchHost 的差异：那条直接调
// handler、launcher 是假件，测不到 no_wake 字段的 JSON 解码与收件循环分发；
// 本条跑真 wire（同一份输入在两层各跑一遍，互为对方测不到的那半边）。
func TestSessionAttachNoWakeDoesNotWakeViaRPC(t *testing.T) {
	const sessionID = "s-nowake-rpc"
	// 前置条件：一个有历史的休眠会话（dormant + LastSeq>0）。
	//
	// 空草稿（LastSeq=0）在懒启动语义下 attach 走 `isUnmaterializedEmptyDraft`
	// 短路、按设计不需要宿主，用它测"前台必须唤醒"会把语义变更误判成回归；
	// 本条要证的是"用户回到**有内容**的会话时前台 attach 仍会拉起宿主"。
	// 前半段 no_wake 的零唤醒判据在这个现场同样成立（宿主不在册 → HOST_UNREACHABLE）。
	fixture, launcher := newWakeFixtureSeeded(t, sessionID, true)
	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-nowake-rpc")

	// 后台轮询：no_wake=true，宿主从未起过。
	_, err := driver.call(contracthub.MethodSessionAttach, map[string]any{
		"session_id": sessionID, "after_source_seq": 0,
		"known_host_epoch": 0, "no_wake": true,
	})
	if err == nil {
		t.Fatal("no_wake=true 在宿主不在册时竟然成功了（后台轮询不该拉起宿主）")
	}
	if code := contracthub.ErrorCodeOf(err); code != contracthub.ErrCodeHostUnreachable {
		t.Fatalf("no_wake=true 的错误码 = %q，期望 %s（错误码是驱动退避的判据）",
			code, contracthub.ErrCodeHostUnreachable)
	}
	if n := launcher.launchCount(); n != 0 {
		t.Fatalf("no_wake=true 拉起宿主 %d 次，期望 0（跨层：真 wire 也不许唤醒）", n)
	}
	if wake := fixture.logs.String(); strings.Contains(wake, "唤醒：session="+sessionID) {
		t.Fatalf("no_wake=true 在 hub 日志留下了唤醒记录（后台轮询零唤醒被破坏）：\n%s", wake)
	}

	// 前台对照：no_wake=false（字段缺席同义），照常唤醒。
	attachAt := time.Now()
	reply, err := driver.call(contracthub.MethodSessionAttach, map[string]any{
		"session_id": sessionID, "after_source_seq": 0, "known_host_epoch": 0,
	})
	if err != nil {
		t.Fatalf("前台 attach 失败（修复不许弄坏前台路径）: %v", err)
	}
	var attachment contracthub.SessionAttachResult
	if err := reply.DecodeResult(&attachment); err != nil {
		t.Fatalf("解析 attach 回执失败: %v", err)
	}
	if elapsed := time.Since(attachAt); elapsed > 10*time.Second {
		t.Fatalf("前台 attach 耗时 %s，超出唤醒预算", elapsed)
	}
	if n := launcher.launchCount(); n != 1 {
		t.Fatalf("前台 attach 的 launcher 调用 = %d，期望恰好 1", n)
	}
	if wake := fixture.logs.String(); !strings.Contains(wake, "唤醒：session="+sessionID+" reason=host.invoke:session.snapshot") {
		t.Fatalf("前台 attach 应在日志留下 host.invoke:session.snapshot 唤醒行：\n%s", wake)
	}

	// 唤醒之后：索引行抬 active 且带宿主期号（回执的 HostEpoch 是 handler 入口的
	// 索引快照，wake 发生在其后——所以二次 attach 才读得到这次唤醒的结果）。
	second, err := driver.call(contracthub.MethodSessionAttach, map[string]any{
		"session_id": sessionID, "after_source_seq": 0, "known_host_epoch": 0,
	})
	if err != nil {
		t.Fatalf("宿主在册后的二次 attach 失败: %v", err)
	}
	var again contracthub.SessionAttachResult
	if err := second.DecodeResult(&again); err != nil {
		t.Fatalf("解析二次 attach 回执失败: %v", err)
	}
	if again.State != contracthub.SessionStateActive {
		t.Fatalf("唤醒后索引状态 = %s，期望 active", again.State)
	}
	if again.HostEpoch != 1 {
		t.Fatalf("唤醒后二次 attach 的宿主期号 = %d，期望 1（launcher 宿主首次接管；注册没有写回索引）", again.HostEpoch)
	}
	if n := launcher.launchCount(); n != 1 {
		t.Fatalf("宿主在册后 attach 不得再次唤醒：launcher = %d，期望仍为 1", n)
	}
}

// ---------------------------------------------------------------------------
// 方向 2：真宿主进程崩溃 → 断连释放租约 → 前台 attach 立即接管（进程级）
// ---------------------------------------------------------------------------

// TestHostCrashReleasesLeaseForForegroundAttach 是场景 B 的自动化钉版：
// 真宿主 OS 进程被 kill（TerminateProcess，无收尾）→ 板子检测到宿主连接 EOF →
// **立即**释放租约（不等 LeaseTTL=30s）→ 前台 attach 在预算内成功并唤醒新宿主。
//
// 与既有 TestSessiondHostRecoverAfterRealKill 的分工：那条钉"租约 TTL 到期后
// 新宿主接管"（崩溃恢复的最终一致性）；本条钉"断连即释放、attach 不吃 20s 硬
// 失败"（用户回到前台的即时性）。修复缺失时本用例的表现是：attach 的唤醒拉起
// 宿主时租约仍被死进程持有 → LEASE_HELD → HOST_UNREACHABLE（约 20s 等待），
// 或命中 30s TTL——两种都过不了 10s 预算。
func TestHostCrashReleasesLeaseForForegroundAttach(t *testing.T) {
	requireProcessGate(t)

	const sessionID = "s-crash-attach"
	fixture, _ := newWakeFixture(t, sessionID)
	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-crash-attach")

	worker := startRecoverWorker(t, fixture, sessionID)
	if worker.epoch != 1 {
		t.Fatalf("首任宿主 epoch = %d，期望 1", worker.epoch)
	}

	// kill -9：真实的 TerminateProcess，没有 flush、没有 deregister。
	killAt := time.Now()
	worker.kill(t)

	// 立刻（2s 内）回前台：attach 不带 no_wake，模拟用户切回会话。
	frontAt := time.Now()
	if frontAt.Sub(killAt) > 2*time.Second {
		t.Fatalf("测试自身没有在 2s 内发起 attach（差值 %s）", frontAt.Sub(killAt))
	}
	reply, err := driver.call(contracthub.MethodSessionAttach, map[string]any{
		"session_id": sessionID, "after_source_seq": 0, "known_host_epoch": 0,
	})
	elapsed := time.Since(frontAt)
	if err != nil {
		t.Fatalf("kill 后前台 attach 失败（耗时 %s）：%v；错误码=%s（修复前这里是 20s HOST_UNREACHABLE 硬失败或等 30s TTL）",
			elapsed, err, contracthub.ErrorCodeOf(err))
	}
	var attachment contracthub.SessionAttachResult
	if err := reply.DecodeResult(&attachment); err != nil {
		t.Fatalf("解析 attach 回执失败: %v", err)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("kill → attach 成功耗时 %s，超出 10s 接管预算（断连释放租约没有生效）", elapsed)
	}
	if code := contracthub.ErrorCodeOf(err); code == contracthub.ErrCodeLeaseHeld {
		t.Fatalf("attach 撞上 LEASE_HELD（断连没有释放租约）")
	}

	// board.state 的路由表里，该会话必须已由新 epoch 宿主承载（=worker.epoch+1；
	// attach 回执的 HostEpoch 是 handler 入口的索引快照，wake 发生在其后，所以
	// 换代证据读路由表——与冒烟场景 B 同一款证据）。
	boardReply, err := driver.call(contracthub.MethodBoardState, map[string]any{})
	if err != nil {
		t.Fatalf("读 board.state 失败: %v", err)
	}
	var board struct {
		Hosts []struct {
			SessionID  string `json:"session_id"`
			PID        int    `json:"pid"`
			LeaseEpoch uint64 `json:"lease_epoch"`
		} `json:"hosts"`
	}
	if err := boardReply.DecodeResult(&board); err != nil {
		t.Fatalf("解析 board.state 失败: %v", err)
	}
	foundNewEpoch := false
	for _, host := range board.Hosts {
		if host.SessionID == sessionID && host.LeaseEpoch == worker.epoch+1 {
			foundNewEpoch = true
		}
	}
	if !foundNewEpoch {
		t.Fatalf("board.state 的 hosts 里没有 %s 的新 epoch 宿主（期望 lease_epoch=%d）：%+v",
			sessionID, worker.epoch+1, board.Hosts)
	}

	// 板子日志必须留下"断连释放租约"与一次合法前台唤醒。
	logs := fixture.logs.String()
	if !strings.Contains(logs, "断连释放租约：session="+sessionID) {
		t.Fatalf("hub 日志缺「断连释放租约：session=%s」行（EOF 检测没有触发释放）：\n%s",
			sessionID, logs)
	}
	if !strings.Contains(logs, "唤醒：session="+sessionID+" reason=host.invoke:session.snapshot") {
		t.Fatalf("hub 日志缺前台唤醒行（attach 没走唤醒路径）：\n%s", logs)
	}
	t.Logf("kill(pid=%d, epoch=%d) 于 %s → attach 成功于 %s（耗时 %s，新宿主 epoch=%d）",
		worker.cmd.Process.Pid, worker.epoch,
		killAt.Format("15:04:05.000"), frontAt.Add(elapsed).Format("15:04:05.000"),
		elapsed.Round(time.Millisecond), worker.epoch+1)
}
