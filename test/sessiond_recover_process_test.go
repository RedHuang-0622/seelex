package test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// 本文件是 wi-p2-recover 的**真进程**判据：宿主是独立的操作系统进程，
// 判据 1 的"kill -9 → 30s 内接管"用真墙钟量，不用假时钟。
//
// `cmd.Process.Kill()` 在 Windows 上是 `TerminateProcess`、在 unix 上是 SIGKILL：
// 进程没有机会 flushed、没有 defer、没有 drained/deregister —— 这正是"崩溃"的
// 唯一诚实做法（`syscall.Kill(pid, SIGTERM)` 那套会走到优雅收尾，测不出接管）。
//
// 默认跳过（要等真实的 30s 租约到期）。显式跑：
//
//	SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSessiondHostRecoverAfterRealKill -count=1 -v

// 子进程入口与它需要的现场（只经环境变量传递：argv 对同机进程可见）。
const (
	recoverWorkerEnv   = "SEELEX_RECOVER_WORKER"
	recoverWorkerPipe  = "SEELEX_RECOVER_PIPE"
	recoverWorkerState = "SEELEX_RECOVER_STATE_DIR"
	recoverWorkerRoot  = "SEELEX_RECOVER_DATA_ROOT"
	recoverWorkerID    = "SEELEX_RECOVER_SESSION_ID"
	recoverWorkerReady = "WORKER-READY epoch="
)

// TestSessiondHostRecoverWorkerProcess 是宿主子进程（测试二进制自复用）。
//
// 它做的事与生产宿主一模一样：连板 → host.register（epoch=0）→ 起一轮跑到一半
// → 等被 kill。回合执行器刻意不看 ctx，所以被杀的那一刻一定有 in-flight 回合。
func TestSessiondHostRecoverWorkerProcess(t *testing.T) {
	if os.Getenv(recoverWorkerEnv) != "1" {
		t.Skip("只为 TestSessiondHostRecoverAfterRealKill 的子进程存在（父用例会自复用本二进制）")
	}
	dataRoot := os.Getenv(recoverWorkerRoot)
	sessionID := os.Getenv(recoverWorkerID)
	host, err := boot.RunHost(boot.HostOptions{
		PipePath:          os.Getenv(recoverWorkerPipe),
		StateDir:          os.Getenv(recoverWorkerState),
		SessionID:         sessionID,
		DataRoot:          dataRoot,
		Turn:              &crashTurn{deltas: []string{"半", "截"}, release: make(chan struct{})},
		Inflight:          boot.FileInflightStore{DataRoot: dataRoot},
		HeartbeatInterval: time.Second,
		Out:               os.Stdout,
		ErrOut:            os.Stderr,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker: host.register 失败: %v\n", err)
		os.Exit(3)
	}
	fmt.Printf("%s%d\n", recoverWorkerReady, host.Upid().Epoch)
	if err := host.Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "worker: serve 结束: %v\n", err)
	}
}

// recoverWorker 是一个起着的宿主进程。
type recoverWorker struct {
	sessionID string
	cmd       *exec.Cmd
	logPath   string
	epoch     uint64
}

// startRecoverWorker 起一个真宿主进程并等它打出 READY（带 epoch）。
func startRecoverWorker(t *testing.T, fixture *sessionFixture, sessionID string) *recoverWorker {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), sessionID+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("建子进程日志失败: %v", err)
	}
	errFile, err := os.Create(filepath.Join(filepath.Dir(logPath), sessionID+".err"))
	if err != nil {
		t.Fatalf("建子进程错误日志失败: %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestSessiondHostRecoverWorkerProcess")
	cmd.Env = append(os.Environ(),
		recoverWorkerEnv+"=1",
		recoverWorkerPipe+"="+fixture.pipe,
		recoverWorkerState+"="+fixture.stateDir,
		recoverWorkerRoot+"="+fixture.dataRoot,
		recoverWorkerID+"="+sessionID,
	)
	cmd.Stdout = logFile
	cmd.Stderr = errFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("起宿主子进程失败: %v", err)
	}
	worker := &recoverWorker{sessionID: sessionID, cmd: cmd, logPath: logPath}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = logFile.Close()
		_ = errFile.Close()
	})
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if epoch, ok := worker.readyEpoch(); ok {
			worker.epoch = epoch
			return worker
		}
		time.Sleep(50 * time.Millisecond)
	}
	stderr, _ := os.ReadFile(filepath.Join(filepath.Dir(logPath), sessionID+".err"))
	t.Fatalf("宿主子进程没有就绪（未打出 %q）；stderr:\n%s", recoverWorkerReady, tail(string(stderr), 2000))
	return nil
}

// readyEpoch 从子进程日志里取 READY 行的 epoch。
func (w *recoverWorker) readyEpoch() (uint64, bool) {
	data, err := os.ReadFile(w.logPath)
	if err != nil {
		return 0, false
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, recoverWorkerReady) {
			continue
		}
		value, parseErr := strconv.ParseUint(strings.TrimPrefix(line, recoverWorkerReady), 10, 64)
		if parseErr == nil {
			return value, true
		}
	}
	return 0, false
}

// kill 是判据里的 "kill -9"（无信号处理、无收尾）。
func (w *recoverWorker) kill(t *testing.T) {
	t.Helper()
	if err := w.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill 宿主 %s 失败: %v", w.sessionID, err)
	}
	_, _ = w.cmd.Process.Wait()
}

// TestSessiondHostRecoverAfterRealKill 覆盖判据 1/2/3/4/5 的进程级读数。
//
// 三个会话各自一个真宿主进程、各自一轮跑到一半；三个一起 kill -9，
// 然后**只看租约到期**（不判活、不看 PID）让新宿主接管。
func TestSessiondHostRecoverAfterRealKill(t *testing.T) {
	if testing.Short() {
		t.Skip("进程级判据在 -short 下跳过（要起 6 个子进程并等 30s 租约到期）")
	}
	if os.Getenv("SEELEX_PROCESS_TEST") == "" {
		t.Skip("进程级判据需显式开启：SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSessiondHostRecoverAfterRealKill -v")
	}
	// 真时钟、真 TTL：租约仲裁与事件库都由 hub 自己按 --store-path 装配（不经注入）。
	fixture := newSessionFixture(t, nil, nil, nil)
	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-recover-process")
	driver.registerObserver("obs-recover-process")

	const sessionCount = 3
	sessions := make([]string, sessionCount)
	for index := range sessions {
		sessions[index] = fmt.Sprintf("s-kill-%d", index+1)
	}

	// 阶段 A：三个真宿主进程并行注册（epoch 由 store 分配，都是 1），各跑一轮到一半。
	workers := make([]*recoverWorker, sessionCount)
	var startGroup sync.WaitGroup
	for index := range sessions {
		startGroup.Add(1)
		go func(index int) {
			defer startGroup.Done()
			workers[index] = startRecoverWorker(t, fixture, sessions[index])
		}(index)
	}
	startGroup.Wait()
	for index, worker := range workers {
		if worker == nil {
			t.Fatalf("会话 %s 的宿主进程没有起来", sessions[index])
		}
	}
	turnIDs := make([]string, sessionCount)
	for index, sessionID := range sessions {
		turnIDs[index] = fixture.deliverTurn(driver, sessionID, fmt.Sprintf("msg-kill-%d", index), "跑到一半就被 kill -9").TurnID
	}
	before := driver.drainBySession(nil, 30*time.Second, func(timelines map[string]*sessionTimeline) bool {
		for _, sessionID := range sessions {
			entry := timelines[sessionID]
			if entry == nil || len(entry.kinds) < 3 {
				return false
			}
		}
		return true
	})
	for _, sessionID := range sessions {
		entry := before[sessionID]
		if entry == nil || len(entry.kinds) < 3 || entry.kinds[0] != contracthub.HostEventTurnStarted {
			t.Fatalf("会话 %s 崩溃前没有在跑的回合：%+v", sessionID, before)
		}
		assertContiguous(t, "崩溃前时间线 "+sessionID, entry.seqs)
	}

	// 阶段 B：三个进程一起被 kill -9（真实的 TerminateProcess / SIGKILL）。
	killAt := time.Now()
	workers[0].kill(t)
	var killGroup sync.WaitGroup
	for index := 1; index < sessionCount; index++ {
		killGroup.Add(1)
		go func(index int) {
			defer killGroup.Done()
			workers[index].kill(t)
		}(index)
	}
	killGroup.Wait()
	for _, sessionID := range sessions {
		waitHostUnrouted(t, driver, sessionID)
	}
	unroutedAt := time.Now()

	// 阶段 C：三个会话各自被新宿主接管（并发）。**唯一**依据是租约到期：
	// 每次失败只会是 LEASE_HELD，直到 TTL 过去。
	newHosts := make([]*boot.SessiondHost, sessionCount)
	takeoverAt := make([]time.Time, sessionCount)
	var takeoverGroup sync.WaitGroup
	var guard sync.Mutex
	for index := range sessions {
		takeoverGroup.Add(1)
		go func(index int) {
			defer takeoverGroup.Done()
			// 先等**租约到期**，再注册一次。
			//
			// 为什么不"反复 RunHost 直到成功"：宿主侧关连接会阻塞在一个挂起的
			// Read 上（见本文件末尾的已知边界），几百次被拒的注册会把用例自己卡死。
			// 而且真实的接管方本来就是**新进程**：它先看租约到期，再申请一次。
			arbiter := fixtureLeaseArbiter(t, fixture)
			deadline := killAt.Add(hubsrv.LeaseTTL + 15*time.Second)
			var expiredAt time.Time
			for time.Now().Before(deadline) {
				if _, err := arbiter.Current(context.Background(), sessions[index]); err != nil {
					expiredAt = time.Now()
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if expiredAt.IsZero() {
				guard.Lock()
				t.Errorf("会话 %s 在 kill 后 %s 内租约仍未到期（不应发生）",
					sessions[index], hubsrv.LeaseTTL)
				guard.Unlock()
				return
			}
			host, err := boot.RunHost(boot.HostOptions{
				PipePath: fixture.pipe, StateDir: fixture.stateDir, SessionID: sessions[index],
				DataRoot: fixture.dataRoot, Turn: &scriptedTurn{deltas: []string{"续"}},
				HeartbeatInterval: time.Second, Out: io.Discard, ErrOut: io.Discard,
			})
			if err != nil {
				guard.Lock()
				t.Errorf("会话 %s 在租约到期后接管失败: %v（到期于 %s）",
					sessions[index], err, expiredAt.Format("15:04:05.000"))
				guard.Unlock()
				return
			}
			go func() { _ = host.Serve() }()
			guard.Lock()
			newHosts[index] = host
			takeoverAt[index] = time.Now()
			guard.Unlock()
		}(index)
	}
	takeoverGroup.Wait()
	for index, host := range newHosts {
		if host == nil {
			t.Fatalf("会话 %s 没有完成接管", sessions[index])
		}
		defer func(host *boot.SessiondHost) { _ = host.Shutdown("用例结束") }(host)
	}

	// 判据 1：kill -9 → 接管的时间差与两个 epoch 值。
	//
	// 时间差拆成两段才看得懂：
	//   ① kill → 旧租约到期（这是**唯一**的崩溃判据；上限就是 LeaseTTL=30s）；
	//   ② 到期 → 新宿主拿到 epoch+1（接管延迟；本用例的重试粒度是 100ms）。
	// 只报两段之和会把"用例自己的轮询间隔"记到系统头上。
	expiryAt := make([]time.Time, sessionCount)
	elapsed := make([]time.Duration, sessionCount)
	handoverLag := make([]time.Duration, sessionCount)
	records := fixture.hub.Server().Takeovers()
	bySession := make(map[string]string, len(records))
	for _, record := range records {
		if len(record.Interrupted) == 1 {
			bySession[record.SessionID] = record.Interrupted[0]
		}
		if len(record.Interrupted) != 1 {
			t.Fatalf("接管记录应补写一个回合：%+v", record)
		}
		expiryAt[sessionIndexOf(sessions, record.SessionID)] = record.PreviousExpires
	}
	for index, host := range newHosts {
		elapsed[index] = takeoverAt[index].Sub(killAt)
		if host.Upid().Epoch != workers[index].epoch+1 {
			t.Fatalf("会话 %s 接管后 epoch 应为 %d，实际 %d",
				sessions[index], workers[index].epoch+1, host.Upid().Epoch)
		}
		if expiryAt[index].IsZero() {
			t.Fatalf("会话 %s 没有接管记录（拿不到旧租约到期时刻）", sessions[index])
		}
		expiryAfterKill := expiryAt[index].Sub(killAt)
		handoverLag[index] = takeoverAt[index].Sub(expiryAt[index])
		if expiryAfterKill > hubsrv.LeaseTTL {
			t.Fatalf("会话 %s 的旧租约在 kill 后 %s 才到期，超过 LeaseTTL=%s",
				sessions[index], expiryAfterKill, hubsrv.LeaseTTL)
		}
		if handoverLag[index] > time.Second {
			t.Fatalf("会话 %s 在租约到期后 %s 才被接管（接管延迟过大）",
				sessions[index], handoverLag[index])
		}
		t.Logf("判据 1：会话 %s kill -9 于 %s → 旧租约到期 %s（kill 后 %s）→ 接管于 %s（epoch %d → %d，到期后 %s；kill 起算 %s）",
			sessions[index], killAt.Format("15:04:05.000"),
			expiryAt[index].Format("15:04:05.000"), expiryAfterKill.Round(time.Millisecond),
			takeoverAt[index].Format("15:04:05.000"), workers[index].epoch, host.Upid().Epoch,
			handoverLag[index].Round(time.Millisecond), elapsed[index].Round(time.Millisecond))
	}

	// 判据 2 + 3：驱动侧看到 interrupted，时间线按 (session_id, seq) 连续无洞。
	after := driver.drainBySession(before, 30*time.Second, func(timelines map[string]*sessionTimeline) bool {
		for _, sessionID := range sessions {
			entry := timelines[sessionID]
			if entry == nil || len(entry.kinds) == 0 {
				return false
			}
			if entry.kinds[len(entry.kinds)-1] != contracthub.HostEventTurnInterrupted {
				return false
			}
		}
		return true
	})
	for index, sessionID := range sessions {
		entry := after[sessionID]
		if entry == nil || entry.kinds[len(entry.kinds)-1] != contracthub.HostEventTurnInterrupted {
			t.Fatalf("会话 %s 崩溃回合没有被标 interrupted：%+v", sessionID, entry)
		}
		var interrupted contracthub.TurnInterruptedPayload
		if err := json.Unmarshal(entry.payloads[len(entry.payloads)-1], &interrupted); err != nil {
			t.Fatalf("会话 %s 的 interrupted 载荷无法解析: %v", sessionID, err)
		}
		if interrupted.TurnID != turnIDs[index] ||
			interrupted.Reason != contracthub.TurnInterruptedReasonHostCrashed {
			t.Fatalf("会话 %s 的 interrupted 归属/理由不符：%+v（期望回合 %s）",
				sessionID, interrupted, turnIDs[index])
		}
		assertContiguous(t, "接管后时间线 "+sessionID, entry.seqs)
		stored, err := fixture.hub.LegacyEvents().Tail(context.Background(), sessionID)
		if err != nil {
			t.Fatalf("读会话 %s 的落盘时间线失败: %v", sessionID, err)
		}
		seqs := make([]uint64, 0, len(stored))
		for _, event := range stored {
			seqs = append(seqs, event.Seq)
		}
		assertContiguous(t, "落盘时间线 "+sessionID, seqs)
		if len(stored) != len(entry.kinds) {
			t.Fatalf("会话 %s 落盘 %d 条与推送 %d 条不一致", sessionID, len(stored), len(entry.kinds))
		}
	}

	// 判据 4：接管后 resume 同一会话，接着跑完一个新回合。
	for index, sessionID := range sessions {
		fixture.deliverTurn(driver, sessionID, fmt.Sprintf("msg-after-kill-%d", index), "接管之后继续")
	}
	resumed := driver.drainBySession(after, 30*time.Second, func(timelines map[string]*sessionTimeline) bool {
		for _, sessionID := range sessions {
			entry := timelines[sessionID]
			if entry == nil || len(entry.kinds) == 0 {
				return false
			}
			if entry.kinds[len(entry.kinds)-1] != contracthub.HostEventTurnCompleted {
				return false
			}
		}
		return true
	})
	for _, sessionID := range sessions {
		entry := resumed[sessionID]
		if entry == nil || entry.kinds[len(entry.kinds)-1] != contracthub.HostEventTurnCompleted {
			t.Fatalf("会话 %s 接管后没能续跑完一个回合：%+v", sessionID, entry)
		}
		assertContiguous(t, "续跑后时间线 "+sessionID, entry.seqs)
	}

	// 判据 5：三个会话各自崩溃、各自接管、互不干扰（每条时间线的回合号必须是自己的）。
	if len(records) != sessionCount {
		t.Fatalf("应有 %d 条接管记录，实际 %d：%+v", sessionCount, len(records), records)
	}
	for index, sessionID := range sessions {
		if bySession[sessionID] != turnIDs[index] {
			t.Fatalf("会话 %s 的接管记录补写了别人的回合：%q（应为 %q）",
				sessionID, bySession[sessionID], turnIDs[index])
		}
	}
	sortedElapsed := append([]time.Duration(nil), elapsed...)
	sort.Slice(sortedElapsed, func(i, j int) bool { return sortedElapsed[i] < sortedElapsed[j] })
	sortedLag := append([]time.Duration(nil), handoverLag...)
	sort.Slice(sortedLag, func(i, j int) bool { return sortedLag[i] < sortedLag[j] })
	t.Logf("判据 1/5：kill→接管 %v；其中「到期→接管」延迟 %v（摘路由 %s；LeaseTTL=%s）",
		sortedElapsed, sortedLag, unroutedAt.Sub(killAt).Round(time.Millisecond), hubsrv.LeaseTTL)
}

// fixtureLeaseArbiter 在 fixture 的**同一个数据根**上再开一个租约仲裁器。
//
// 它与 hub 读的是同一行、同一把文件锁（`<dataRoot>/sessions-json/lease/...`），
// 所以"Current 报没有有效租约"就是"接管现在真的可以发生"——这是用例里唯一的
// 接管前置条件（不看 PID、不看连接，D10/D28）。
func fixtureLeaseArbiter(t *testing.T, fixture *sessionFixture) *store.LeaseArbiter {
	t.Helper()
	config, err := storesession.Config{}.Normalize(fixture.dataRoot)
	if err != nil {
		t.Fatalf("规范化数据根失败: %v", err)
	}
	return store.NewLeaseArbiter(store.NewLeaseEpochStore(config.Path))
}

// sessionIndexOf 返回元素在切片里的下标（找不到返回 0——调用方在此之前已用
// IsZero 兜底，所以"找不到"不会静默变成一个合法下标）。
func sessionIndexOf(items []string, want string) int {
	for index, item := range items {
		if item == want {
			return index
		}
	}
	return 0
}
