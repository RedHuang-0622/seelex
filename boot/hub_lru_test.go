package boot

// hub_lru_test.go 是 wi-p3-lru 的**真进程**判据：
//  1. 开 6 个会话（上限 4）→ 最久未活动的空闲宿主被淘汰（贴淘汰者与存活集）；
//  2. 只轮询 session.list 的空闲会话仍被淘汰（证明轮询不计入 LastActiveAt）；
//  3. 五条 busy 各一条"不被淘汰"用例；
//  4. 淘汰后 turn.on 能唤醒（epoch+1），时间线接上并跑完新回合；
//  5. 淘汰不丢已推送的 append（盘上条数 == 推送的 seq）。
//
// 「真进程」= 宿主是**操作系统进程**（本测试二进制以 helper 模式再执行一次），
// 走真的命名管道 / 真租约（store 里的 epoch 行）/ 真事件落盘。不是 in-process 假连。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

const lruHostSpecEnv = "SEELEX_LRU_HOST_SPEC"

// lruHostSpec 是"拉起一个宿主进程"的全部参数（经环境变量传给 helper 进程）。
type lruHostSpec struct {
	SessionID string `json:"session_id"`
	PipePath  string `json:"pipe_path"`
	StateDir  string `json:"state_dir"`
	DataRoot  string `json:"data_root"`
	// Deltas 是这一回合要 emit 的增量条数（判据 5 用条数对账）。
	Deltas int `json:"deltas"`
	// HoldMS 让回合跑这么久（判据 3 的 turn_active 需要一个"正在跑的回合"）。
	HoldMS int `json:"hold_ms"`
	// DeclareBusy 是宿主在心跳里声明"我不可淘汰"的理由（background_jobs 靠它）。
	DeclareBusy []string `json:"declare_busy,omitempty"`
	// ApprovalID / SubID 让宿主在注册后补报一个决策点 / 一个子会话。
	ApprovalID string `json:"approval_id,omitempty"`
	SubID      string `json:"sub_id,omitempty"`
}

// lruScriptedTurn 是 helper 进程里的回合执行器：按 spec 产出确定条数的事件。
type lruScriptedTurn struct {
	Deltas int
	Hold   time.Duration
}

func (r *lruScriptedTurn) RunTurn(ctx context.Context, _, turnID, input string,
	emit func(contracthub.HostEvent)) error {
	delays := r.Deltas
	if delays <= 0 {
		delays = 1
	}
	step := time.Duration(0)
	if r.Hold > 0 {
		step = r.Hold / time.Duration(delays)
	}
	for index := 0; index < r.Deltas; index++ {
		if step > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(step):
			}
		}
		payload, _ := json.Marshal(map[string]any{
			"turn_id": turnID, "delta": index, "input": input,
		})
		emit(contracthub.HostEvent{Kind: contracthub.HostEventItemDelta, Payload: payload})
	}
	return nil
}

// TestHubLruHostProcess 是 helper 进程本体：只有带 spec 环境变量时才真的跑宿主。
func TestHubLruHostProcess(t *testing.T) {
	raw := os.Getenv(lruHostSpecEnv)
	if raw == "" {
		t.Skip("不是 LRU 宿主 helper 进程（无 " + lruHostSpecEnv + "）")
	}
	var spec lruHostSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatalf("宿主 spec 解析失败: %v", err)
	}
	turn := &lruScriptedTurn{Deltas: spec.Deltas, Hold: time.Duration(spec.HoldMS) * time.Millisecond}
	host, err := RunHost(HostOptions{
		PipePath: spec.PipePath, StateDir: spec.StateDir,
		SessionID: spec.SessionID, DataRoot: spec.DataRoot,
		Turn: turn, Inflight: FileInflightStore{DataRoot: spec.DataRoot},
		BusyReasons: func() []string { return spec.DeclareBusy },
		AfterRegister: func(host *SessiondHost) error {
			// 声明类事实（后台作业）走心跳上报：调一次就是"现在有一份快照"。
			if len(spec.DeclareBusy) > 0 {
				if err := host.Heartbeat(); err != nil {
					return fmt.Errorf("上报 busy 快照失败: %w", err)
				}
			}
			if spec.ApprovalID != "" {
				if err := host.ReportApprovalOpen(spec.ApprovalID); err != nil {
					return fmt.Errorf("补报决策点失败: %w", err)
				}
			}
			if spec.SubID != "" {
				// 只带 sub_id 的**老形状**（wi-m2-identity 之后仍必须合法：§3.2 兼容表
				// 第一行）。本用例判的是 busy 记账，不判身份投影。
				if err := host.ReportSubsessionSpawned(contracthub.SubsessionIdentity{SubID: spec.SubID}); err != nil {
					return fmt.Errorf("补报子会话失败: %w", err)
				}
			}
			return nil
		},
		Out: os.Stdout, ErrOut: os.Stderr,
	})
	if err != nil {
		t.Fatalf("RunHost: %v", err)
	}
	if serveErr := host.Serve(); serveErr != nil && !errors.Is(serveErr, ErrHostStopped) {
		t.Fatalf("宿主 Serve: %v", serveErr)
	}
}

// lruHostExtras 是"这一会话的宿主该怎么跑"（按会话定制 helper spec）。
type lruHostExtras struct {
	Deltas      int
	HoldMS      int
	DeclareBusy []string
	ApprovalID  string
	SubID       string
}

// lruTestLauncher 是 apphub.HostLauncher 的测试实现：拉起**真进程**（测试二进制 helper 模式）。
type lruTestLauncher struct {
	binary   string
	pipePath string
	stateDir string
	dataRoot string
	logDir   string

	mu       sync.Mutex
	extras   map[string]lruHostExtras
	launched []string
	commands []*exec.Cmd
}

func (l *lruTestLauncher) set(sessionID string, extras lruHostExtras) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.extras == nil {
		l.extras = make(map[string]lruHostExtras)
	}
	l.extras[sessionID] = extras
}

func (l *lruTestLauncher) Launch(_ context.Context, request apphub.LaunchRequest) error {
	l.mu.Lock()
	extras := l.extras[request.SessionID]
	l.launched = append(l.launched, request.SessionID)
	l.mu.Unlock()

	if extras.Deltas == 0 {
		extras.Deltas = 2
	}
	spec := lruHostSpec{
		SessionID: request.SessionID, PipePath: l.pipePath, StateDir: l.stateDir,
		DataRoot: l.dataRoot, Deltas: extras.Deltas, HoldMS: extras.HoldMS,
		DeclareBusy: extras.DeclareBusy, ApprovalID: extras.ApprovalID, SubID: extras.SubID,
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	command := exec.Command(l.binary, "-test.run=^TestHubLruHostProcess$", "-test.timeout=120s", "-test.v")
	command.Env = append(os.Environ(), lruHostSpecEnv+"="+string(raw))
	logFile, err := os.Create(filepath.Join(l.logDir, "host-"+safeName(request.SessionID)+".log"))
	if err != nil {
		return err
	}
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		return err
	}
	l.mu.Lock()
	l.commands = append(l.commands, command)
	l.mu.Unlock()
	go func() {
		_ = command.Wait()
		_ = logFile.Close()
	}()
	return nil
}

// killAll 在测试收尾时兜底杀掉所有 helper 进程（防止管道一断就留下僵尸）。
func (l *lruTestLauncher) killAll() {
	l.mu.Lock()
	commands := append([]*exec.Cmd(nil), l.commands...)
	l.mu.Unlock()
	for _, command := range commands {
		if command.Process != nil {
			_ = command.Process.Kill()
		}
	}
}

func safeName(sessionID string) string {
	return strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(sessionID)
}

// lruClock 是可注入时钟（服务端所有"现在"都从这里来）。
type lruClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *lruClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *lruClock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

// lruRig 是一套"hub + 启动器 + 驱动连接"的测试装置。
type lruRig struct {
	t        *testing.T
	app      *HubApp
	stateDir string
	clock    *lruClock
	launcher *lruTestLauncher
	client   *lruClient
	served   chan error
}

func newLruRig(t *testing.T) *lruRig {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	dataRoot := filepath.Join(root, "data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatalf("建数据根: %v", err)
	}
	storePath := filepath.Join(dataRoot, "sessions")
	// 起点取"现在"：租约的 ExpiresAt = hub 时钟 + TTL，而 store 用自己的真实时钟判过期——
	// 把测试时钟放到过去会让第一次 host.register 的租约一出生就过期（LEASE_INTERNAL）。
	base := time.Now().UTC()
	clock := &lruClock{now: base}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("取测试二进制路径: %v", err)
	}
	launcher := &lruTestLauncher{
		binary: self, pipePath: testPipePath(t), stateDir: stateDir,
		dataRoot: dataRoot, logDir: t.TempDir(),
	}
	hubLog := filepath.Join(launcher.logDir, "hub.log")
	logFile, logErr := os.Create(hubLog)
	if logErr != nil {
		t.Fatalf("建 hub 日志: %v", logErr)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	app, err := RunHub(HubOptions{
		Version:   "lru-test",
		Out:       logFile,
		StateDir:  stateDir,
		PipePath:  launcher.pipePath,
		StorePath: storePath,
		Limits:    apphub.LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15},
		Launcher:  launcher,
		BootID:    "boot-lru-test",
		Now:       clock.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	rig := &lruRig{
		t: t, app: app, stateDir: stateDir, clock: clock, launcher: launcher,
		served: make(chan error, 1),
	}
	go func() { rig.served <- app.Serve() }()
	t.Cleanup(func() {
		if t.Failed() {
			dumpLruLogs(t, launcher.logDir)
		}
		launcher.killAll()
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-rig.served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	rig.client = newLruClient(t, app, stateDir)
	return rig
}

// lruClient 是驱动侧的 JSONL 客户端（只做"发一帧、等一帧"）。
type lruClient struct {
	t      *testing.T
	conn   io.ReadWriteCloser
	writer *contracthub.FrameWriter
	reader *contracthub.FrameReader
	serial int
}

func newLruClient(t *testing.T, app *HubApp, stateDir string) *lruClient {
	t.Helper()
	endpoint := app.Endpoint()
	conn, err := hubsrv.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", endpoint.Pipe, err)
	}
	client := &lruClient{
		t: t, conn: conn,
		writer: contracthub.NewFrameWriter(conn),
		reader: contracthub.NewFrameReader(conn),
	}
	t.Cleanup(func() { _ = conn.Close() })
	client.call(contracthub.MethodHello, map[string]any{
		"install_id": DeriveInstallID(stateDir),
		"driver_id":  "lru-test", "kind": "tui",
	})
	return client
}

func (c *lruClient) call(method string, params any) contracthub.Frame {
	c.t.Helper()
	c.serial++
	frame, err := contracthub.NewRequestFrame(fmt.Sprintf("d%d", c.serial), method, params)
	if err != nil {
		c.t.Fatalf("构造 %s: %v", method, err)
	}
	return writeAndRead(c.t, c.writer, c.reader, frame)
}

func (c *lruClient) ok(method string, params any, out any) {
	c.t.Helper()
	frame := c.call(method, params)
	if frame.Failed() {
		c.t.Fatalf("%s 失败: %s", method, frame.Error.Error())
	}
	if out != nil {
		if err := frame.DecodeResult(out); err != nil {
			c.t.Fatalf("%s 回执解码: %v", method, err)
		}
	}
}

// callRaw 写一帧并读回执，**不**把错误回执当测试失败（failure 用它）。
func (c *lruClient) callRaw(method string, params any) contracthub.Frame {
	c.t.Helper()
	c.serial++
	frame, err := contracthub.NewRequestFrame(fmt.Sprintf("d%d", c.serial), method, params)
	if err != nil {
		c.t.Fatalf("构造 %s: %v", method, err)
	}
	if err := c.writer.WriteFrame(frame); err != nil {
		c.t.Fatalf("写 %q: %v", method, err)
	}
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		reply, readErr := c.reader.ReadFrame()
		results <- outcome{reply, readErr}
	}()
	select {
	case result := <-results:
		if result.err != nil {
			c.t.Fatalf("读 %q 回执: %v", method, result.err)
		}
		return result.frame
	case <-time.After(10 * time.Second):
		c.t.Fatalf("读 %q 回执超时", method)
		return contracthub.Frame{}
	}
}

// failure 发一帧并断言它被**显式拒绝**，返回错误体。
func (c *lruClient) failure(method string, params any) *contracthub.ProtocolError {
	c.t.Helper()
	frame := c.callRaw(method, params)
	if !frame.Failed() {
		c.t.Fatalf("%s 本该被拒绝，却成功了（静默成功＝把没做当已做）", method)
	}
	return frame.Error
}

type lruSessionList struct {
	Sessions []contracthub.SessionEntry `json:"sessions"`
	Count    int                        `json:"count"`
}

func (c *lruClient) list() []contracthub.SessionEntry {
	c.t.Helper()
	var result lruSessionList
	c.ok(contracthub.MethodSessionList, nil, &result)
	return result.Sessions
}

func entryOf(t *testing.T, entries []contracthub.SessionEntry, sessionID string) contracthub.SessionEntry {
	t.Helper()
	for _, entry := range entries {
		if entry.SessionID == sessionID {
			return entry
		}
	}
	t.Fatalf("索引里没有会话 %q（现有 %v）", sessionID, sessionIDsOf(entries))
	return contracthub.SessionEntry{}
}

func sessionIDsOf(entries []contracthub.SessionEntry) []string {
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.SessionID)
	}
	sort.Strings(ids)
	return ids
}

// createSession 走 session.create（真实活动：LastActiveAt 从这一刻起算）。
func (r *lruRig) createSession(sessionID string) {
	r.t.Helper()
	var result struct {
		Created bool `json:"created"`
	}
	r.client.ok(contracthub.MethodSessionCreate, map[string]any{
		"session_id": sessionID, "title": sessionID,
	}, &result)
	if !result.Created {
		r.t.Fatalf("session.create 没创建 %q", sessionID)
	}
}

// wake 走 session.resume（真拉起一个宿主进程并等它注册）。
func (r *lruRig) wake(sessionID string) {
	r.t.Helper()
	var result struct {
		UPID  contracthub.UPID `json:"upid"`
		State string           `json:"state"`
	}
	r.client.ok(contracthub.MethodSessionResume, map[string]any{"session_id": sessionID}, &result)
	if result.UPID.SessionID != sessionID {
		r.t.Fatalf("session.resume 回执的会话=%q want %q", result.UPID.SessionID, sessionID)
	}
	if _, bound := r.app.Server().HostBindingOf(sessionID); !bound {
		r.t.Fatalf("session.resume 回执了，但 %q 没有注册上的宿主（受理≠已开始）", sessionID)
	}
}

// waitJournal 等某会话盘上的事件达到某个条件（避免用睡眠猜时序）。
func (r *lruRig) waitJournal(sessionID string, timeout time.Duration, done func([]contracthub.JournalEvent) bool) []contracthub.JournalEvent {
	r.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		events, err := r.app.Journal().Tail(context.Background(), sessionID)
		if err != nil {
			r.t.Fatalf("读会话 %q 时间线: %v", sessionID, err)
		}
		if done(events) {
			return events
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("等会话 %q 的时间线超时（当前 %d 条）", sessionID, len(events))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func lastKindIs(kind string) func([]contracthub.JournalEvent) bool {
	return func(events []contracthub.JournalEvent) bool {
		return len(events) > 0 && events[len(events)-1].Kind == kind
	}
}

// TestLruEvictsLeastRecentlyActiveHostWhenOverCapacity —— 判据 1。
func TestLruEvictsLeastRecentlyActiveHostWhenOverCapacity(t *testing.T) {
	rig := newLruRig(t)
	sessions := []string{"s-lru-1", "s-lru-2", "s-lru-3", "s-lru-4", "s-lru-5", "s-lru-6"}
	for _, sessionID := range sessions {
		rig.createSession(sessionID)
		rig.wake(sessionID)
		// 每开一个就前进 1 分钟：LastActiveAt 的顺序因此严格可预期。
		rig.clock.Advance(time.Minute)
	}
	want := []string{"s-lru-3", "s-lru-4", "s-lru-5", "s-lru-6"}
	evictions := rig.waitCapacityConverged(want, 10*time.Second)
	if evictions[0].Cause != apphub.EvictionOverCapacity {
		t.Fatalf("淘汰原因应为 over_capacity，实际 %q", evictions[0].Cause)
	}
	survivors := rig.app.Server().LiveSessionIDs()
	if strings.Join(survivors, ",") != strings.Join(want, ",") {
		t.Fatalf("存活集=%v want %v", survivors, want)
	}
	// 被淘汰的是"真的退了"：索引行收敛成 dormant，写权被交还。
	for _, victim := range []string{"s-lru-1", "s-lru-2"} {
		entry := entryOf(t, rig.client.list(), victim)
		if entry.State != contracthub.SessionStateDormant {
			t.Fatalf("被淘汰的 %q 状态=%q want dormant", victim, entry.State)
		}
		if d := evictions[0]; d.SessionID == victim && !d.Drained {
			t.Fatalf("被淘汰的 %q 没走 drain（应先把尾刷完）：%+v", victim, d)
		}
	}
	t.Logf("判据 1：淘汰 %v；存活 %v", []string{evictions[0].SessionID, evictions[1].SessionID}, survivors)
}

// waitCapacityConverged waits for the authoritative post-sweep state. Host
// registration and sweep are deliberately decoupled (TryLock lets registration
// return while an earlier sweep is still draining), so reading LiveSessionIDs
// directly after wake observes an intermediate state under parallel load.
func (r *lruRig) waitCapacityConverged(want []string, timeout time.Duration) []hubsrv.EvictionRecord {
	r.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		evictions := r.app.Server().Evictions()
		survivors := r.app.Server().LiveSessionIDs()
		if len(evictions) == 2 && evictions[0].SessionID == "s-lru-1" &&
			evictions[1].SessionID == "s-lru-2" &&
			strings.Join(survivors, ",") == strings.Join(want, ",") {
			return evictions
		}
		if time.Now().After(deadline) {
			r.t.Fatalf(
				"容量淘汰未在 %s 内收敛：live=%v evictions=%+v",
				timeout, survivors, evictions,
			)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestLruIdleHostStaysResidentWithoutCapacityPressure —— 判据 2（2026-11-05 口径）：
// sessiond 不因空闲时长主动退场；轮询也不得被当成活动或淘汰触发理由。
func TestLruIdleHostStaysResidentWithoutCapacityPressure(t *testing.T) {
	rig := newLruRig(t)
	rig.createSession("s-idle")
	createdAt := entryOf(t, rig.client.list(), "s-idle").LastActiveAt
	rig.wake("s-idle")

	// 连续轮询跨过旧版 15 分钟空闲阈值：轮询不写 LastActiveAt，也不得淘汰。
	for elapsed := 0; elapsed < 16; elapsed++ {
		rig.clock.Advance(time.Minute)
		rig.client.list()
		rig.client.list()
	}
	entry := entryOf(t, rig.client.list(), "s-idle")
	if !entry.LastActiveAt.Equal(createdAt) {
		t.Fatalf("轮询改动了 LastActiveAt（%s → %s）：轮询不得算活动", createdAt, entry.LastActiveAt)
	}
	if entry.State == contracthub.SessionStateDormant {
		t.Fatalf("容量未超限，空闲宿主不得因时长退场：%+v", entry)
	}
	if evictions := rig.app.Server().Evictions(); len(evictions) != 0 {
		t.Fatalf("容量未超限时不得淘汰空闲宿主，实际 %+v", evictions)
	}
	t.Logf("判据 2：轮询跨过旧阈值后 LastActiveAt 仍是 %s，宿主仍常驻", createdAt.Format(time.RFC3339))
}

// TestLruBusyReasonsBlockEviction —— 判据 3：五条 busy 各一条"不被淘汰"。
func TestLruBusyReasonsBlockEviction(t *testing.T) {
	cases := []struct {
		name    string
		reason  contracthub.BusyReason
		extras  lruHostExtras
		prepare func(rig *lruRig, sessionID string)
	}{
		{
			name: "turn_active", reason: contracthub.BusyReasonTurnActive,
			extras: lruHostExtras{Deltas: 3, HoldMS: 4000},
			prepare: func(rig *lruRig, sessionID string) {
				// 起一个"正在跑"的回合（4 秒），淘汰必须闭嘴。
				rig.client.ok(contracthub.MethodTurnOn, map[string]any{
					"session_id": sessionID, "client_msg_id": "busy-turn", "input": map[string]any{"text": "跑起来"},
				}, nil)
				rig.waitJournal(sessionID, 5*time.Second, lastKindIs(contracthub.HostEventTurnStarted))
			},
		},
		{
			name: "background_jobs", reason: contracthub.BusyReasonBackgroundJobs,
			extras: lruHostExtras{Deltas: 1, DeclareBusy: []string{string(contracthub.BusyReasonBackgroundJobs)}},
			prepare: func(rig *lruRig, sessionID string) {
				// 宿主注册时就上报了 busy 快照；等板上真的记账（轮询 board.state 的 busy 计数）。
				deadline := time.Now().Add(5 * time.Second)
				for {
					entry := entryOf(t, rig.client.list(), sessionID)
					if entry.Busy() {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("宿主声明了 background_jobs，但板上没有记成 busy：%+v", entry)
					}
					time.Sleep(20 * time.Millisecond)
				}
			},
		},
		{
			name: "awaiting_approval", reason: contracthub.BusyReasonAwaitingApproval,
			extras: lruHostExtras{Deltas: 1, ApprovalID: "d-busy-1"},
			prepare: func(rig *lruRig, sessionID string) {
				deadline := time.Now().Add(5 * time.Second)
				for {
					entry := entryOf(t, rig.client.list(), sessionID)
					if entry.Busy() {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("宿主开了决策点，但板上没有记成 awaiting_approval：%+v", entry)
					}
					time.Sleep(20 * time.Millisecond)
				}
			},
		},
		{
			name: "subsession_alive", reason: contracthub.BusyReasonSubsessionAlive,
			extras: lruHostExtras{Deltas: 1, SubID: "sub-1"},
			prepare: func(rig *lruRig, sessionID string) {
				deadline := time.Now().Add(5 * time.Second)
				for {
					entry := entryOf(t, rig.client.list(), sessionID)
					if entry.Busy() {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("宿主报了子会话，但板上没有记成 subsession_alive：%+v", entry)
					}
					time.Sleep(20 * time.Millisecond)
				}
			},
		},
		{
			name: "user_pinned", reason: contracthub.BusyReasonUserPinned,
			extras: lruHostExtras{Deltas: 1},
			prepare: func(rig *lruRig, sessionID string) {
				rig.client.ok(contracthub.MethodSessionPin, map[string]any{
					"session_id": sessionID, "reason": "人在看这一条",
				}, nil)
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			rig := newLruRig(t)
			sessionID := "s-busy"
			rig.launcher.set(sessionID, testCase.extras)
			rig.createSession(sessionID)
			rig.wake(sessionID)
			testCase.prepare(rig, sessionID)

			// 1) 显式淘汰必须被拒，且带出正确理由。
			refusal := rig.client.failure(contracthub.MethodSessionEvict, map[string]any{"session_id": sessionID})
			if refusal.Code != contracthub.ErrCodeSessionBusy {
				t.Fatalf("session.evict 的错误码=%q want %q（%s）",
					refusal.Code, contracthub.ErrCodeSessionBusy, refusal.Message)
			}
			if !strings.Contains(refusal.Message, string(testCase.reason)) {
				t.Fatalf("拒绝理由里没有 %q：%s", testCase.reason, refusal.Message)
			}
			// 2) 容量/空闲扫描也不能把它收走：把时钟推过空闲阈值再请求一次。
			rig.clock.Advance(20 * time.Minute)
			rig.client.list()
			for _, record := range rig.app.Server().Evictions() {
				if record.SessionID == sessionID {
					t.Fatalf("busy(%s) 被扫描淘汰了：%+v", testCase.reason, record)
				}
			}
			if _, bound := rig.app.Server().HostBindingOf(sessionID); !bound {
				t.Fatalf("busy(%s) 的宿主不见了：淘汰把正在跑的活杀了", testCase.reason)
			}
			t.Logf("判据 3：%s 拦住了显式淘汰与空闲扫描（%s）", testCase.reason, refusal.Message)
		})
	}
}

// TestLruRunningSessionDoesNotConsumeIdleCapacity 钉住 LRU 范围：运行中的会话
// 不占空闲常驻名额。四个空闲会话达到容量上限时，额外一个运行中会话可以暂时
// 让总数超过上限；回合结束后下一次决策点再按容量收敛。
func TestLruRunningSessionDoesNotConsumeIdleCapacity(t *testing.T) {
	rig := newLruRig(t)
	runningID := "s-running"
	rig.launcher.set(runningID, lruHostExtras{Deltas: 2, HoldMS: 5000})
	rig.createSession(runningID)
	rig.wake(runningID)
	rig.client.ok(contracthub.MethodTurnOn, map[string]any{
		"session_id":    runningID,
		"client_msg_id": "running-turn",
		"input":         map[string]any{"text": "保持运行"},
	}, nil)
	rig.waitJournal(runningID, 5*time.Second, lastKindIs(contracthub.HostEventTurnStarted))

	idleIDs := []string{"s-idle-1", "s-idle-2", "s-idle-3", "s-idle-4"}
	for _, sessionID := range idleIDs {
		rig.createSession(sessionID)
		rig.wake(sessionID)
		rig.clock.Advance(time.Minute)
	}

	// session.list 是一个同步决策点；busy 仍运行时不得收走任何空闲宿主。
	entries := rig.client.list()
	if got := len(rig.app.Server().LiveSessionIDs()); got != 5 {
		t.Fatalf("运行中会话不应占 LRU 容量：活宿主 %d want 5（%v）", got, rig.app.Server().LiveSessionIDs())
	}
	if evictions := rig.app.Server().Evictions(); len(evictions) != 0 {
		t.Fatalf("运行中会话不得触发空闲会话淘汰，实际 %+v", evictions)
	}
	if !entryOf(t, entries, runningID).Busy() {
		t.Fatalf("运行中的 %q 没有标记为 busy：%+v", runningID, entryOf(t, entries, runningID))
	}

	rig.waitJournal(runningID, 10*time.Second, lastKindIs(contracthub.HostEventTurnCompleted))
	deadline := time.Now().Add(10 * time.Second)
	for {
		if evictions := rig.app.Server().Evictions(); len(evictions) == 1 {
			if got := len(rig.app.Server().LiveSessionIDs()); got != 4 {
				t.Fatalf("回合结束后应按容量收敛到 4 个宿主，实际 %d（%v）", got, rig.app.Server().LiveSessionIDs())
			}
			t.Logf("运行中会话不占容量；回合结束后按 LRU 淘汰 %q", evictions[0].SessionID)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("回合结束后容量未收敛：live=%v evictions=%+v",
				rig.app.Server().LiveSessionIDs(), rig.app.Server().Evictions())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestLruAttachedFrontendPreventsEviction 钉住更外层硬闸门：忙碌结束不等于可淘汰，
// 只有没有前端显式 attach 的会话才进入 LRU 候选集。
func TestLruAttachedFrontendPreventsEviction(t *testing.T) {
	rig := newLruRig(t)
	attachedID := "s-attached"
	rig.createSession(attachedID)
	rig.wake(attachedID)

	observer := newLruClient(t, rig.app, rig.stateDir)
	observer.ok(contracthub.MethodObserverRegister, map[string]any{
		"observer_id": "frontend-attached", "driver_id": "gui", "kind": "gui",
		"queue_cap": 64,
		"filter": map[string]any{
			"session_ids": []string{attachedID},
		},
	}, nil)

	idle := []string{"s-idle-a", "s-idle-b", "s-idle-c", "s-idle-d", "s-idle-e"}
	for _, sessionID := range idle {
		rig.createSession(sessionID)
		rig.wake(sessionID)
		rig.clock.Advance(time.Minute)
	}

	want := []string{attachedID, "s-idle-b", "s-idle-c", "s-idle-d", "s-idle-e"}
	deadline := time.Now().Add(10 * time.Second)
	for {
		evictions := rig.app.Server().Evictions()
		survivors := rig.app.Server().LiveSessionIDs()
		if len(evictions) == 1 && evictions[0].SessionID == "s-idle-a" &&
			strings.Join(survivors, ",") == strings.Join(want, ",") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("attach 会话不得进入 LRU：live=%v evictions=%+v", survivors, evictions)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if entries := rig.client.list(); len(entries) != len(idle)+1 {
		t.Fatalf("LRU 不得删除会话目录：entries=%v", sessionIDsOf(entries))
	}
}

// TestLruWakeAfterEvictionContinuesTimeline —— 判据 4/5。
func TestLruWakeAfterEvictionContinuesTimeline(t *testing.T) {
	rig := newLruRig(t)
	sessionID := "s-wake"
	rig.launcher.set(sessionID, lruHostExtras{Deltas: 3})
	rig.createSession(sessionID)
	rig.wake(sessionID)

	// 第一回合：真进程跑完，事件落盘（turn.started + 3×item.delta + turn.completed = 5 条）。
	rig.client.ok(contracthub.MethodTurnOn, map[string]any{
		"session_id": sessionID, "client_msg_id": "turn-1", "input": map[string]any{"text": "第一轮"},
	}, nil)
	first := rig.waitJournal(sessionID, 20*time.Second, lastKindIs(contracthub.HostEventTurnCompleted))
	if len(first) != 5 {
		t.Fatalf("第一回合应落盘 5 条事件（started+3 delta+completed），实际 %d 条", len(first))
	}
	// 判据 5 的前半：推送 seq 与盘上条数一致（推了但没落 = 谎话，落了没推 = 驱动缺帧）。
	if pushed := rig.app.Push().LastSeq(sessionID); pushed != uint64(len(first)) {
		t.Fatalf("推送 seq=%d，盘上 %d 条：淘汰前就有丢/多推", pushed, len(first))
	}

	// 显式淘汰。容量淘汰已有独立判据；这里只验证淘汰后的写盘与唤醒链，
	// 不再借空闲超时制造退出（2026-11-05 起没有空闲淘汰）。
	rig.client.ok(contracthub.MethodSessionEvict, map[string]any{"session_id": sessionID}, nil)
	evictions := rig.app.Server().Evictions()
	if len(evictions) != 1 || evictions[0].SessionID != sessionID {
		t.Fatalf("应淘汰 %q 一次，实际 %+v", sessionID, evictions)
	}
	if !evictions[0].Drained {
		t.Fatalf("淘汰没走 drain（先落盘再退是硬约束）：%+v", evictions[0])
	}
	if _, bound := rig.app.Server().HostBindingOf(sessionID); bound {
		t.Fatalf("淘汰后宿主还在路由表里")
	}
	// 判据 5：淘汰不许丢已经推送的 append。
	afterEvict, err := rig.app.Journal().Tail(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("淘汰后读时间线: %v", err)
	}
	if len(afterEvict) != len(first) {
		t.Fatalf("淘汰丢弃了已推送的 append：淘汰前 %d 条，淘汰后 %d 条", len(first), len(afterEvict))
	}
	if pushed := rig.app.Push().LastSeq(sessionID); pushed != uint64(len(afterEvict)) {
		t.Fatalf("淘汰后推送 seq=%d，盘上 %d 条", pushed, len(afterEvict))
	}

	// turn.on 直接唤醒（驱动不需要先 session.resume）：epoch+1 的新宿主，续写时间线。
	wakesBefore := len(rig.app.Server().WakeRecords())
	rig.client.ok(contracthub.MethodTurnOn, map[string]any{
		"session_id": sessionID, "client_msg_id": "turn-2", "input": map[string]any{"text": "淘汰后继续"},
	}, nil)
	// 等"新回合跑完"：判据是**比淘汰前更长**且最后一条是 completed
	// （只看最后一条会立刻命中上一轮留下的 completed，那是假同步）。
	timeline := rig.waitJournal(sessionID, 30*time.Second, func(events []contracthub.JournalEvent) bool {
		return len(events) > len(first) && events[len(events)-1].Kind == contracthub.HostEventTurnCompleted
	})
	snapshots := rig.app.Server().WakeRecords()
	if len(snapshots) != wakesBefore+1 {
		t.Fatalf("turn.on 应再唤醒一次（淘汰后），实际唤醒记录 %d 条（此前 %d 条）", len(snapshots), wakesBefore)
	}
	woken := snapshots[len(snapshots)-1]
	if woken.Reason != "turn.on" {
		t.Fatalf("最后一次唤醒的来由=%q want turn.on", woken.Reason)
	}
	if woken.Epoch != evictions[0].Epoch+1 {
		t.Fatalf("唤醒后的 epoch=%d，淘汰时是 %d：应严格 +1", woken.Epoch, evictions[0].Epoch)
	}
	if woken.PID == 0 {
		t.Fatalf("唤醒记录里没有 PID：这不是真进程")
	}
	// 时间线接上：落盘 seq 必须严格连续（1..N），一条洞都不许有。
	for index, event := range timeline {
		if event.Seq != uint64(index+1) {
			t.Fatalf("时间线在 %d 处有洞：seq=%d want %d（%v）",
				index, event.Seq, index+1, seqsOf(timeline))
		}
	}
	if len(timeline) <= len(first) {
		t.Fatalf("唤醒后时间线没有增长（%d ≤ %d）", len(timeline), len(first))
	}
	// 新回合跑完了，而且旧回合的事件还在（不是重建了一份新的）。
	completed := 0
	for _, event := range timeline {
		if event.Kind == contracthub.HostEventTurnCompleted {
			completed++
		}
	}
	if completed != 2 {
		t.Fatalf("时间线里应有 2 个完成回合，实际 %d 个", completed)
	}
	if pushed := rig.app.Push().LastSeq(sessionID); pushed != uint64(len(timeline)) {
		t.Fatalf("唤醒后推送 seq=%d，盘上 %d 条", pushed, len(timeline))
	}
	t.Logf("判据 4/5：epoch %d→%d（pid=%d），时间线 %d→%d 条且 seq 连续",
		evictions[0].Epoch, woken.Epoch, woken.PID, len(first), len(timeline))
}

func seqsOf(events []contracthub.JournalEvent) []uint64 {
	seqs := make([]uint64, 0, len(events))
	for _, event := range events {
		seqs = append(seqs, event.Seq)
	}
	return seqs
}

// dumpLruLogs 在失败时把 hub 与各宿主进程的日志打出来（真进程判据排障的唯一线索）。
func dumpLruLogs(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
		if readErr != nil {
			continue
		}
		t.Logf("---- %s ----\n%s", entry.Name(), string(data))
	}
}
