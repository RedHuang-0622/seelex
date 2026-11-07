package test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p2-recover（崩溃接管）的**进程内**判据：崩溃检测只认租约到期
// （假时钟把 30s 跳过去），接管与补写走的是真 hub、真租约、真事件库（store 落盘）
// 与真观察者连接。真进程 kill -9 的读数在 `sessiond_recover_process_test.go`
// （`SEELEX_PROCESS_TEST=1`）。
//
// 三条硬纪律（判据就是它们）：
//  1. 崩溃的**唯一**判据是租约到期（D28 的 30s / D10 禁 PID 判活）；
//  2. 未完成的回合在时间线上必须是 `turn.interrupted`（不是 completed、也不是消失）；
//  3. 崩溃前后事件按 (session_id, seq) 排成一条**无洞**的线，接管后能接着跑。

// crashTurn 是一个"跑到一半就没人管了"的回合执行器。
//
// 它刻意**不看 ctx**：真崩溃（kill -9 / TerminateProcess）没有优雅取消这一步，
// 进程直接消失。这里用"永远等 release"来保证被杀的一瞬间确实有 in-flight 回合，
// 而不是"可能刚好跑完"（那会把判据 2 测成一条永远通过的假判据）。
type crashTurn struct {
	deltas  []string
	release chan struct{}
}

func (c *crashTurn) RunTurn(_ context.Context, _ string, turnID, _ string, emit func(contracthub.HostEvent)) error {
	for _, delta := range c.deltas {
		payload, _ := json.Marshal(map[string]string{"turn_id": turnID, "delta": delta})
		emit(contracthub.HostEvent{Kind: contracthub.HostEventItemDelta, Payload: payload})
	}
	<-c.release
	return nil
}

// sessionTimeline 是某会话收到的推送（kind 序列 / 推送 seq / 载荷）。
type sessionTimeline struct {
	kinds    []string
	seqs     []uint64
	sources  []uint64
	payloads []json.RawMessage
}

// drainBySession 把观察者收到的 event 推送按 session_id 分流，直到 stop 满足。
//
// seed 非空时在它的基础上继续累积（判据要的是**整条**时间线，而不是"崩溃之后
// 那一段"）：先读的那一段如果被丢弃，seq 连续性就无从断言。
func (d *testDriver) drainBySession(seed map[string]*sessionTimeline, timeout time.Duration,
	stop func(map[string]*sessionTimeline) bool) map[string]*sessionTimeline {
	d.t.Helper()
	out := seed
	if out == nil {
		out = make(map[string]*sessionTimeline)
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		frame, ok := d.nextPush(200 * time.Millisecond)
		if !ok {
			if stop != nil && stop(out) {
				return out
			}
			continue
		}
		if frame.Method != contracthub.MethodEvent {
			continue
		}
		var params struct {
			SessionID string          `json:"session_id"`
			Seq       uint64          `json:"seq"`
			SourceSeq uint64          `json:"source_seq"`
			Kind      string          `json:"kind"`
			Payload   json.RawMessage `json:"payload"`
		}
		if err := frame.DecodeParams(&params); err != nil {
			d.t.Fatalf("解析 event 推送失败: %v", err)
		}
		var hostEvent contracthub.HostEvent
		if err := json.Unmarshal(params.Payload, &hostEvent); err != nil {
			d.t.Fatalf("解析宿主事件失败: %v", err)
		}
		entry := out[params.SessionID]
		if entry == nil {
			entry = &sessionTimeline{}
			out[params.SessionID] = entry
		}
		entry.kinds = append(entry.kinds, hostEvent.Kind)
		entry.seqs = append(entry.seqs, params.Seq)
		entry.sources = append(entry.sources, params.SourceSeq)
		entry.payloads = append(entry.payloads, hostEvent.Payload)
		if stop != nil && stop(out) {
			return out
		}
	}
	return out
}

// waitHostUnrouted 等到板把这具尸体从路由表里摘掉（断连后的清理）。
//
// 为什么要显式等：判据 1 允许"旧宿主没收到 lease_revoked"，但要求日志能解释
// **为什么不需要**。解释的前提是路由表里确实没有收件人——不等的话，用例有时
// 会在"连接还没被回收"的窗口里跑到接管，读到一个偶然的 revoked=1。
func waitHostUnrouted(t *testing.T, driver *testDriver, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := driver.call(contracthub.MethodTurnOff, map[string]any{"session_id": sessionID}); err != nil {
			return // 宿主不可达 = 路由已摘（写失败也会顺手摘掉）
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("会话 %s 的宿主连接在 10s 内仍未从路由表摘除", sessionID)
}

// assertContiguous 断言 seq 从 1 起逐条连续（无洞、无重复）。
func assertContiguous(t *testing.T, label string, seqs []uint64) {
	t.Helper()
	for index, seq := range seqs {
		if seq != uint64(index+1) {
			t.Fatalf("%s 的 seq 必须从 1 连续：第 %d 条是 %d（全体 %v）", label, index+1, seq, seqs)
		}
	}
}

// TestSessiondHostCrashTakeoverMarksInterruptedAndKeepsTimelineContinuous 覆盖判据 1/2/3/5。
func TestSessiondHostCrashTakeoverMarksInterruptedAndKeepsTimelineContinuous(t *testing.T) {
	startAt := time.Now()
	clock := &fakeClock{at: time.Now().UTC()}
	// 事件库不注入 → 由 --store-path 装配 store 事件库（真落盘；崩溃前的事件必须可读）。
	arbiter := leaseArbiterOn(t, t.TempDir()).WithClock(clock.Now)
	fixture := newSessionFixture(t, nil, arbiter, clock.Now)

	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-recover")
	driver.registerObserver("obs-recover")

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	const sessionCount = 3
	sessions := make([]string, sessionCount)
	for index := range sessions {
		sessions[index] = fmt.Sprintf("s-recover-%d", index+1)
	}

	// 阶段 A：三个会话各自起一个宿主、各起一轮，然后停在"跑一半"。
	hosts := make([]*boot.SessiondHost, sessionCount)
	crashEpoch := make([]uint64, sessionCount)
	turnIDs := make([]string, sessionCount)
	for index, sessionID := range sessions {
		hosts[index] = fixture.startHostWithHeartbeat(sessionID,
			&crashTurn{deltas: []string{"半", "截"}, release: release}, 50*time.Millisecond)
		crashEpoch[index] = hosts[index].Upid().Epoch
	}
	for index, sessionID := range sessions {
		turnIDs[index] = fixture.deliverTurn(driver, sessionID, fmt.Sprintf("msg-crash-%d", index), "跑到一半就被杀").TurnID
	}
	// 等到三条时间线都真的有"起跑 + 增量"（判据 2 的前提：崩溃时确实有在跑的活）。
	before := driver.drainBySession(nil, 20*time.Second, func(timelines map[string]*sessionTimeline) bool {
		for _, sessionID := range sessions {
			entry := timelines[sessionID]
			if entry == nil || len(entry.kinds) < 3 {
				return false
			}
		}
		return true
	})
	for _, sessionID := range sessions {
		if entry := before[sessionID]; entry == nil || entry.kinds[0] != contracthub.HostEventTurnStarted {
			t.Fatalf("会话 %s 崩溃前没有跑起来的时间线：%+v", sessionID, before)
		}
	}
	crashSeqs := make(map[string][]uint64, sessionCount)
	for sessionID, entry := range before {
		crashSeqs[sessionID] = append([]uint64(nil), entry.seqs...)
		assertContiguous(t, "崩溃前时间线 "+sessionID, entry.seqs)
	}

	// 阶段 B：三个会话各自崩溃（Kill = 不 drained、不 deregister、不中断回合；
	// 等价于真进程的 kill -9），然后让租约按时到期。
	for index, host := range hosts {
		if err := host.Kill("判据 2/5：崩溃"); err != nil {
			t.Fatalf("会话 %s 崩溃失败: %v", sessions[index], err)
		}
	}
	for _, sessionID := range sessions {
		waitHostUnrouted(t, driver, sessionID)
	}
	crashAt := clock.Now()
	clock.Advance(31 * time.Second) // = LeaseTTL(30s) + 1s：接管方现在可以拿到 epoch+1
	registerAt := clock.Now()

	// 阶段 C：三个会话各自被新宿主接管（并发；判据 5：互不干扰）。
	newHosts := make([]*boot.SessiondHost, sessionCount)
	var waitGroup sync.WaitGroup
	var guard sync.Mutex
	for index := 0; index < sessionCount; index++ {
		waitGroup.Add(1)
		go func(index int) {
			defer waitGroup.Done()
			host, err := boot.RunHost(boot.HostOptions{
				PipePath: fixture.pipe, StateDir: fixture.stateDir, SessionID: sessions[index],
				DataRoot: fixture.dataRoot, Turn: &scriptedTurn{deltas: []string{"续"}},
				Inflight:          boot.FileInflightStore{DataRoot: fixture.dataRoot},
				HeartbeatInterval: 5 * time.Second,
				Out:               io.Discard, ErrOut: io.Discard,
			})
			if err != nil {
				guard.Lock()
				t.Errorf("会话 %s 接管注册失败: %v", sessions[index], err)
				guard.Unlock()
				return
			}
			// Serve 必须起：接管后的新回合要经它收 host.deliver 才跑得起来。
			go func() { _ = host.Serve() }()
			guard.Lock()
			newHosts[index] = host
			guard.Unlock()
		}(index)
	}
	waitGroup.Wait()
	for index, host := range newHosts {
		if host == nil {
			t.Fatalf("会话 %s 没有完成接管", sessions[index])
		}
		defer func(host *boot.SessiondHost) { _ = host.Shutdown("用例结束") }(host)
	}

	// 判据 2：驱动侧必须**看到** interrupted（不是只在盘上写了）。
	after := driver.drainBySession(before, 20*time.Second, func(timelines map[string]*sessionTimeline) bool {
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
		if entry == nil {
			t.Fatalf("会话 %s 在接管后没有任何推送", sessionID)
		}
		wantKinds := []string{
			contracthub.HostEventTurnStarted, contracthub.HostEventItemDelta, contracthub.HostEventItemDelta,
			contracthub.HostEventTurnInterrupted,
		}
		if strings.Join(entry.kinds, ",") != strings.Join(wantKinds, ",") {
			t.Fatalf("会话 %s 的时间线不符：\n got=%v\nwant=%v", sessionID, entry.kinds, wantKinds)
		}
		if entry.kinds[len(entry.kinds)-1] == contracthub.HostEventTurnCompleted {
			t.Fatalf("会话 %s 的崩溃回合不得标 completed", sessionID)
		}
		var interrupted contracthub.TurnInterruptedPayload
		if err := json.Unmarshal(entry.payloads[len(entry.payloads)-1], &interrupted); err != nil {
			t.Fatalf("会话 %s 的 interrupted 载荷无法解析: %v", sessionID, err)
		}
		if interrupted.TurnID != turnIDs[index] {
			t.Fatalf("会话 %s 标 interrupted 的回合应为 %s，实际 %q", sessionID, turnIDs[index], interrupted.TurnID)
		}
		if interrupted.Reason != contracthub.TurnInterruptedReasonHostCrashed {
			t.Fatalf("会话 %s 的 interrupted 理由应为 %q，实际 %q",
				sessionID, contracthub.TurnInterruptedReasonHostCrashed, interrupted.Reason)
		}
		if interrupted.PreviousEpoch != crashEpoch[index] || interrupted.RecoveredByEpoch != crashEpoch[index]+1 {
			t.Fatalf("会话 %s 的 interrupted 期号归属不符：previous=%d recovered_by=%d（崩溃期号 %d）",
				sessionID, interrupted.PreviousEpoch, interrupted.RecoveredByEpoch, crashEpoch[index])
		}
		// 判据 1：新宿主拿到 epoch+1（两个 epoch 值都留在这里）。
		if got := newHosts[index].Upid().Epoch; got != crashEpoch[index]+1 {
			t.Fatalf("会话 %s 接管后 epoch 应为 %d，实际 %d", sessionID, crashEpoch[index]+1, got)
		}
		// 判据 3：推送 seq 连续无洞。
		assertContiguous(t, "接管后时间线 "+sessionID, entry.seqs)
	}

	// hub 不再持有会话事件副本；恢复事实由新 sessiond 本地落盘后发布。
	for _, sessionID := range sessions {
		stored, err := fixture.hub.LegacyEvents().Tail(context.Background(), sessionID)
		if err != nil {
			t.Fatalf("读会话 %s 的落盘时间线失败: %v", sessionID, err)
		}
		if len(stored) != 0 {
			t.Fatalf("hub journal 必须保持为空，实际有 %d 条", len(stored))
		}
	}

	// 接管记录：每次接管都有前/后期号与补写的回合（判据 1/2 的运维证据）。
	records := fixture.hub.Server().Takeovers()
	if len(records) != sessionCount {
		t.Fatalf("应有 %d 条接管记录（只有换过写者才记），实际 %d：%+v", sessionCount, len(records), records)
	}
	bySession := make(map[string]takeoverRecordView, len(records))
	for _, record := range records {
		bySession[record.SessionID] = takeoverRecordView{
			previous: record.PreviousEpoch, current: record.NewEpoch,
			interrupted: record.Interrupted, revoked: record.RevokedTargets,
		}
	}
	for index, sessionID := range sessions {
		view, ok := bySession[sessionID]
		if !ok {
			t.Fatalf("会话 %s 没有接管记录：%+v", sessionID, records)
		}
		if view.previous != crashEpoch[index] || view.current != crashEpoch[index]+1 {
			t.Fatalf("会话 %s 的接管记录期号不符：%d → %d（期望 %d → %d）",
				sessionID, view.previous, view.current, crashEpoch[index], crashEpoch[index]+1)
		}
		if len(view.interrupted) != 0 {
			t.Fatalf("hub 不再补写会话事实，接管记录不应声明 interrupted：%+v", view.interrupted)
		}
		if view.revoked != 0 {
			t.Fatalf("会话 %s 的旧宿主已经死了（连接已摘），不该有 lease_revoked 收件人", sessionID)
		}
	}
	// 日志必须能解释"为什么不需要推 lease_revoked"（判据 1 明确允许不推）。
	logs := fixture.logs.String()
	if !strings.Contains(logs, "未推 host.lease_revoked") {
		t.Fatalf("接管日志没有解释为何不推 lease_revoked：\n%s", tail(logs, 3000))
	}
	// 判据 4：接管后 resume 同一会话，接着跑完一个新回合（时间线继续往下接）。
	for index, sessionID := range sessions {
		fixture.deliverTurn(driver, sessionID, fmt.Sprintf("msg-resume-%d", index), "接管之后继续")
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
		// 续跑回合的推送 seq 必须接在崩溃时间线之后（不重来、不跳号）。
		assertContiguous(t, "续跑后时间线 "+sessionID, entry.seqs)
		stored, err := fixture.hub.LegacyEvents().Tail(context.Background(), sessionID)
		if err != nil {
			t.Fatalf("读会话 %s 的落盘时间线失败: %v", sessionID, err)
		}
		if len(stored) != 0 {
			t.Fatalf("续跑后 hub journal 仍必须为空，实际有 %d 条", len(stored))
		}
	}

	for index, sessionID := range sessions {
		t.Logf("会话 %s：崩溃前 epoch=%d（时间线 %v）→ 崩溃（%v）→ 接管 epoch=%d（%v）→ 补写 interrupted=%s → 续跑完成",
			sessionID, crashEpoch[index], crashSeqs[sessionID], crashAt.Format(time.RFC3339),
			newHosts[index].Upid().Epoch, after[sessionID].kinds, turnIDs[index])
	}
	t.Logf("接管时间差（假时钟）：崩溃 → 可接管 = %s（LeaseTTL=%s）；真实墙钟全程 %s",
		registerAt.Sub(crashAt), hubsrv.LeaseTTL, time.Since(startAt))
	t.Logf("接管记录：%+v", records)
}

// TestSessiondHostTakeoverDoesNotTouchFinishedTurns 是一条负向判据：
// 上一任**跑完了**才崩溃，接管方不得凭空补一条 interrupted（否则会抹掉成果）。
func TestSessiondHostTakeoverDoesNotTouchFinishedTurns(t *testing.T) {
	clock := &fakeClock{at: time.Now().UTC()}
	arbiter := leaseArbiterOn(t, t.TempDir()).WithClock(clock.Now)
	fixture := newSessionFixture(t, nil, arbiter, clock.Now)

	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-recover-clean")
	driver.registerObserver("obs-recover-clean")
	const sessionID = "s-recover-finished"

	host := fixture.startHostWithHeartbeat(sessionID, &scriptedTurn{deltas: []string{"做", "完"}}, 50*time.Millisecond)
	firstEpoch := host.Upid().Epoch
	fixture.deliverTurn(driver, sessionID, "msg-done", "这一轮会跑完")
	done := driver.drainBySession(nil, 15*time.Second, func(timelines map[string]*sessionTimeline) bool {
		entry := timelines[sessionID]
		return entry != nil && len(entry.kinds) > 0 &&
			entry.kinds[len(entry.kinds)-1] == contracthub.HostEventTurnCompleted
	})
	if entry := done[sessionID]; entry == nil || entry.kinds[len(entry.kinds)-1] != contracthub.HostEventTurnCompleted {
		t.Fatalf("回合没有跑完，负向判据的前提不成立：%+v", done)
	}
	if err := host.Kill("判据 2 反向：跑完之后才崩溃"); err != nil {
		t.Fatalf("崩溃失败: %v", err)
	}
	waitHostUnrouted(t, driver, sessionID)
	clock.Advance(31 * time.Second)

	second, err := boot.RunHost(boot.HostOptions{
		PipePath: fixture.pipe, StateDir: fixture.stateDir, SessionID: sessionID,
		DataRoot: fixture.dataRoot, Turn: &scriptedTurn{},
		HeartbeatInterval: 5 * time.Second, Out: io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		t.Fatalf("接管注册失败: %v", err)
	}
	defer func() { _ = second.Shutdown("用例结束") }()
	go func() { _ = second.Serve() }()
	if second.Upid().Epoch != firstEpoch+1 {
		t.Fatalf("接管后 epoch 应为 %d，实际 %d", firstEpoch+1, second.Upid().Epoch)
	}
	stored, err := fixture.hub.LegacyEvents().Tail(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("读落盘时间线失败: %v", err)
	}
	for _, event := range stored {
		if event.Kind == contracthub.HostEventTurnInterrupted {
			t.Fatalf("跑完的回合不得被接管方补成 interrupted：%+v", stored)
		}
	}
	records := fixture.hub.Server().Takeovers()
	if len(records) != 1 || records[0].PreviousEpoch != firstEpoch || len(records[0].Interrupted) != 0 {
		t.Fatalf("跑完的回合不该产生补写记录：%+v", records)
	}
	t.Logf("负向判据：epoch %d → %d，时间线保持 %d 条且无 interrupted",
		firstEpoch, second.Upid().Epoch, len(stored))
}

// TestLegacyJournalTakeoverDoesNotDuplicateSessiondInterrupted 钉住单写者：
// 旧版本把未结回合留在 hub journal 时，新 sessiond 的 in-flight 恢复仍是唯一
// 的 interrupted 写者。hub 不能再基于旧 journal 发布第二条同义事件。
func TestLegacyJournalTakeoverDoesNotDuplicateSessiondInterrupted(t *testing.T) {
	clock := &fakeClock{at: time.Now().UTC()}
	journal := apphub.NewMemoryJournal()
	arbiter := leaseArbiterOn(t, t.TempDir()).WithClock(clock.Now)
	fixture := newSessionFixture(t, journal, arbiter, clock.Now)

	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-recover-legacy")
	driver.registerObserver("obs-recover-legacy")
	const sessionID = "s-recover-legacy-journal"
	const turnID = "turn-legacy-open"

	old := fixture.startHost(sessionID, &scriptedTurn{})
	oldEpoch := old.Upid().Epoch
	if err := old.Kill("制造旧 journal 与 in-flight 同时存在的接管现场"); err != nil {
		t.Fatalf("kill old host: %v", err)
	}
	waitHostUnrouted(t, driver, sessionID)

	payload, err := json.Marshal(contracthub.TurnStartedPayload{TurnID: turnID, Epoch: oldEpoch})
	if err != nil {
		t.Fatalf("marshal legacy turn.started: %v", err)
	}
	if _, err := journal.Append(context.Background(), []apphub.JournalEntry{{
		SessionID: sessionID, Kind: contracthub.HostEventTurnStarted,
		At: clock.Now().UTC(), Payload: payload,
	}}); err != nil {
		t.Fatalf("seed legacy hub journal: %v", err)
	}
	if err := (boot.FileInflightStore{DataRoot: fixture.dataRoot}).RecordStart(
		context.Background(),
		boot.InflightMark{
			SessionID: sessionID, TurnID: turnID, Epoch: oldEpoch,
			PID: os.Getpid(), StartedAt: time.Now().Add(-time.Minute).UTC(), At: clock.Now().UTC(),
		},
	); err != nil {
		t.Fatalf("seed in-flight marker: %v", err)
	}

	clock.Advance(31 * time.Second)
	recovered, err := boot.RunHost(boot.HostOptions{
		PipePath: fixture.pipe, StateDir: fixture.stateDir, SessionID: sessionID,
		DataRoot: fixture.dataRoot, Turn: &scriptedTurn{},
		Inflight:          boot.FileInflightStore{DataRoot: fixture.dataRoot},
		HeartbeatInterval: 5 * time.Second,
		Out:               io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		t.Fatalf("recover host: %v", err)
	}
	defer func() { _ = recovered.Shutdown("用例结束") }()
	go func() { _ = recovered.Serve() }()

	timelines := driver.drainBySession(nil, 750*time.Millisecond, func(timelines map[string]*sessionTimeline) bool {
		entry := timelines[sessionID]
		if entry == nil {
			return false
		}
		count := 0
		for _, kind := range entry.kinds {
			if kind == contracthub.HostEventTurnInterrupted {
				count++
			}
		}
		return count >= 2
	})
	entry := timelines[sessionID]
	if entry == nil {
		t.Fatal("接管后没有收到 interrupted")
	}
	interrupted := 0
	for _, kind := range entry.kinds {
		if kind == contracthub.HostEventTurnInterrupted {
			interrupted++
		}
	}
	if interrupted != 1 {
		t.Fatalf("同一未结回合只能发布一条 interrupted，实际 %d 条：%v", interrupted, entry.kinds)
	}
	if recovered.Upid().Epoch != oldEpoch+1 {
		t.Fatalf("recovered epoch = %d, want %d", recovered.Upid().Epoch, oldEpoch+1)
	}
}

// TestSessiondRecoveryFailureBlocksRegistrationUse 钉住恢复是启动写屏障：
// 本地落盘失败时 RunHost 必须失败，不能带着未结案的旧回合继续接新活。
func TestSessiondRecoveryFailureBlocksRegistrationUse(t *testing.T) {
	clock := &fakeClock{at: time.Now().UTC()}
	arbiter := leaseArbiterOn(t, t.TempDir()).WithClock(clock.Now)
	fixture := newSessionFixture(t, apphub.NewMemoryJournal(), arbiter, clock.Now)
	const sessionID = "s-recover-persist-failure"

	old := fixture.startHost(sessionID, &scriptedTurn{})
	oldEpoch := old.Upid().Epoch
	if err := old.Kill("制造恢复失败现场"); err != nil {
		t.Fatalf("kill old host: %v", err)
	}
	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-recover-failure")
	waitHostUnrouted(t, driver, sessionID)
	if err := (boot.FileInflightStore{DataRoot: fixture.dataRoot}).RecordStart(
		context.Background(),
		boot.InflightMark{
			SessionID: sessionID, TurnID: "turn-unfinished", Epoch: oldEpoch,
			PID: os.Getpid(), StartedAt: time.Now().Add(-time.Minute).UTC(), At: clock.Now().UTC(),
		},
	); err != nil {
		t.Fatalf("seed in-flight marker: %v", err)
	}
	clock.Advance(31 * time.Second)

	_, err := boot.RunHost(boot.HostOptions{
		PipePath: fixture.pipe, StateDir: fixture.stateDir, SessionID: sessionID,
		DataRoot: fixture.dataRoot, Turn: &scriptedTurn{},
		Inflight: boot.FileInflightStore{DataRoot: fixture.dataRoot},
		Persist: func(contracthub.HostEvent) (uint64, error) {
			return 0, fmt.Errorf("injected host fact persistence failure")
		},
		HeartbeatInterval: 5 * time.Second,
		Out:               io.Discard, ErrOut: io.Discard,
	})
	if err == nil {
		t.Fatal("recovery persistence failure must stop RunHost")
	}
	if !strings.Contains(err.Error(), "恢复上一任未完成回合失败") {
		t.Fatalf("recovery failure = %v", err)
	}
	if _, exists, readErr := boot.ReadInflight(fixture.dataRoot, sessionID); readErr != nil || !exists {
		t.Fatalf("failed recovery must preserve the in-flight marker: exists=%v err=%v", exists, readErr)
	}
}

// takeoverRecordView 是本文件从接管记录里取的那几格（避免把内部类型搬进测试断言）。
type takeoverRecordView struct {
	previous    uint64
	current     uint64
	interrupted []string
	revoked     int
}
