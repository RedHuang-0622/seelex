package test

import (
	"bytes"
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
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 判据 1（无窗口下跑完一个完整回合 + 事件经观察者收到且时间线连续）与
// 判据 4（落盘失败不得先推）的用例。
//
// 现场是**真的**：真命名管道、真租约（store 持久 epoch）、真观察者连接。
// 唯一的替身是"回合执行器"（脚本引擎）——真实模型需要账号与网络，
// 而这两条判据要证的是宿主↔板的接线与顺序，不是模型输出。

// scriptedTurn 是一个脚本回合：按序吐增量，然后按 err 结束。
type scriptedTurn struct {
	deltas []string
	err    error
	before func() // 起跑前的钩子（用来摆"落盘失败"的现场）
}

func (s *scriptedTurn) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	if s.before != nil {
		s.before()
	}
	for _, delta := range s.deltas {
		payload, _ := jsonRaw(map[string]string{"turn_id": turnID, "delta": delta})
		emit(contracthub.HostEvent{Kind: contracthub.HostEventItemDelta, Payload: payload})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.err
}

// sessionFixture 是一次"hub + 数据根"的现场。
type sessionFixture struct {
	t        *testing.T
	dataRoot string
	stateDir string
	pipe     string
	hub      *boot.HubApp
	// logs 是 hub 自己的日志（判据要能读到"为什么没推 lease_revoked"这类解释）。
	logs *syncLog
}

// syncLog 是并发安全的日志缓冲（hub 的多个 goroutine 都会写，测试会读）。
type syncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *syncLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(data)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// newSessionFixture 起一个真 hub（带数据根与租约）。
func newSessionFixture(t *testing.T, journal apphub.EventJournal, leases apphub.LeaseArbiter, now func() time.Time) *sessionFixture {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	dataRoot := filepath.Join(root, "data")
	for _, dir := range []string{stateDir, dataRoot, filepath.Join(dataRoot, "sessions")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建目录失败 %s: %v", dir, err)
		}
	}
	pipe := fmt.Sprintf(`\\.\pipe\seelex-test-p2-%d-%d`, os.Getpid(), time.Now().UnixNano())
	logs := &syncLog{}
	hub, err := boot.RunHub(boot.HubOptions{
		Version: "test", StateDir: stateDir, PipePath: pipe,
		StorePath: filepath.Join(dataRoot, "sessions"),
		Journal:   journal, Leases: leases, Now: now, Out: logs,
	})
	if err != nil {
		t.Fatalf("起 hub 失败: %v", err)
	}
	go func() { _ = hub.Serve() }()
	t.Cleanup(func() {
		if err := hub.Shutdown(); err != nil {
			t.Logf("hub shutdown: %v", err)
		}
	})
	return &sessionFixture{t: t, dataRoot: dataRoot, stateDir: stateDir, pipe: pipe, hub: hub, logs: logs}
}

// startHost 起一个真宿主（连真管道）。
func (f *sessionFixture) startHost(sessionID string, turn boot.TurnRunner) *boot.SessiondHost {
	f.t.Helper()
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: f.pipe, StateDir: f.stateDir, SessionID: sessionID,
		DataRoot: f.dataRoot, Turn: turn,
		Inflight: boot.FileInflightStore{DataRoot: f.dataRoot},
		Out:      io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		f.t.Fatalf("起宿主失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	f.t.Cleanup(func() { _ = host.Shutdown("测试结束") })
	return host
}

// deliverTurn 通过驱动发 turn.on。
func (f *sessionFixture) deliverTurn(driver *testDriver, sessionID, clientMsg, text string) contracthub.TurnOnResult {
	f.t.Helper()
	reply, err := driver.call(contracthub.MethodTurnOn, map[string]any{
		"session_id":    sessionID,
		"client_msg_id": clientMsg,
		"input":         map[string]any{"text": text},
	})
	if err != nil {
		f.t.Fatalf("turn.on 失败: %v", err)
	}
	var result contracthub.TurnOnResult
	if err := reply.DecodeResult(&result); err != nil {
		f.t.Fatalf("解析 turn.on 回执失败: %v", err)
	}
	if !result.Accepted || result.TurnID == "" {
		f.t.Fatalf("turn.on 回执不可用: %+v", result)
	}
	return result
}

// TestSessiondHostRunsTurnAndPushesContinuousTimeline 是判据 1 的用例：
// turn.on → 宿主真跑一个回合 → 事件经观察者收到，seq 连续、种类齐全。
func TestSessiondHostRunsTurnAndPushesContinuousTimeline(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	fixture := newSessionFixture(t, journal, leaseArbiterOn(t, t.TempDir()), nil)
	const sessionID = "s-p2-timeline"

	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-timeline")
	driver.registerObserver("obs-timeline")
	fixture.startHost(sessionID, &scriptedTurn{deltas: []string{"你", "好"}})

	result := fixture.deliverTurn(driver, sessionID, "msg-1", "打个招呼")
	kinds, seqs := driver.collectEvents(10*time.Second, func(kinds []string) bool {
		return len(kinds) > 0 && contracthub.IsTerminalTurnEvent(kinds[len(kinds)-1])
	})

	want := []string{
		contracthub.HostEventTurnStarted,
		contracthub.HostEventItemDelta,
		contracthub.HostEventItemDelta,
		contracthub.HostEventTurnCompleted,
	}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("事件序列不符：\n got=%v\nwant=%v", kinds, want)
	}
	for index, seq := range seqs {
		if seq != uint64(index+1) {
			t.Fatalf("推送 seq 必须从 1 连续：got=%v", seqs)
		}
	}
	// 判据 4 的另一面：落盘顺序与推送顺序逐条一致（先落盘，后推）。
	stored := journal.Order()
	if len(stored) != len(want) {
		t.Fatalf("落盘条数与推送不符：stored=%v pushed=%v", stored, kinds)
	}
	for index, row := range stored {
		if !strings.HasSuffix(row, "|"+want[index]) {
			t.Fatalf("第 %d 条落盘事实与推送不一致：stored=%v pushed=%v", index+1, stored, kinds)
		}
	}
	// 标记的清理发生在**终止事件落盘之后**（顺序：先有结局，再擦现场），
	// 所以这里给它一个有界窗口，而不是立刻断言。
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, exists, err := boot.ReadInflight(fixture.dataRoot, sessionID)
		if err != nil {
			t.Fatalf("读 in-flight 标记失败: %v", err)
		}
		if !exists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("回合结束后 in-flight 标记必须被清理（5s 内未清理）")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("事件序列（seq → kind）：%v / %v；turn_id=%s", seqs, kinds, result.TurnID)
}

// TestSessiondHostAppendDoesNotPushWhenJournalFails 是判据 4 的用例：
// 人为让落盘失败时，观察者**一条都收不到**；恢复后 seq 从 1 起（没有幽灵事件位）。
func TestSessiondHostAppendDoesNotPushWhenJournalFails(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	journal.FailNext = 64 // 让这一整个回合的每次 append 都失败
	fixture := newSessionFixture(t, journal, leaseArbiterOn(t, t.TempDir()), nil)
	const sessionID = "s-p2-order"

	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-order")
	driver.registerObserver("obs-order")
	fixture.startHost(sessionID, &scriptedTurn{deltas: []string{"甲"}})

	fixture.deliverTurn(driver, sessionID, "msg-fail", "这一轮必须落盘失败")
	kinds, seqs := driver.collectEvents(700*time.Millisecond, func(kinds []string) bool {
		return len(kinds) > 0
	})
	if len(kinds) != 0 {
		t.Fatalf("落盘失败时观察者不得先看到事件：pushed=%v seqs=%v", kinds, seqs)
	}
	if stored := journal.Order(); len(stored) != 0 {
		t.Fatalf("落盘失败时事件库不得留下任何行：%v", stored)
	}

	// 恢复落盘：同一会话再跑一轮，推送必须从 seq=1 起（失败那次没有占位）。
	journal.FailNext = 0
	fixture.deliverTurn(driver, sessionID, "msg-ok", "这一轮必须成功")
	kinds, seqs = driver.collectEvents(10*time.Second, func(kinds []string) bool {
		return len(kinds) > 0 && contracthub.IsTerminalTurnEvent(kinds[len(kinds)-1])
	})
	if len(kinds) == 0 {
		t.Fatalf("落盘恢复后应收到事件")
	}
	if seqs[0] != 1 {
		t.Fatalf("落盘失败的那批不得占用推送 seq：first=%d seqs=%v", seqs[0], seqs)
	}
	if stored := journal.Order(); len(stored) != len(kinds) {
		t.Fatalf("落盘条数应等于推送条数：stored=%d pushed=%d", len(stored), len(kinds))
	}
	t.Logf("落盘失败轮 pushed=0；恢复轮 seqs=%v kinds=%v", seqs, kinds)
}

// jsonRaw 是测试内的 JSON 编码小工具。
func jsonRaw(value any) ([]byte, error) { return json.Marshal(value) }

// TestSessiondHostRejectsOversizedAppendWithNoPush 是一条负向判据：
// 事件种类不在词表内时，板必须显式拒绝且不落盘、不推送。
func TestSessiondHostRejectsUnknownEventKindWithoutPersisting(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	fixture := newSessionFixture(t, journal, leaseArbiterOn(t, t.TempDir()), nil)
	const sessionID = "s-p2-bad-kind"

	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-bad")
	driver.registerObserver("obs-bad")
	host := fixture.startHost(sessionID, &scriptedTurn{})

	_, err := driver.call(contracthub.MethodHostAppend, contracthub.HostAppendParams{
		UPID: host.Upid(),
		Events: []contracthub.HostEvent{{
			Kind: "turn.exploded", Payload: []byte(`{"x":1}`),
		}},
	})
	if err == nil {
		t.Fatalf("未知事件种类必须被显式拒绝")
	}
	t.Logf("拒绝码：%s / %s", contracthub.ErrorCodeOf(err), err.Error())
	if stored := journal.Order(); len(stored) != 0 {
		t.Fatalf("被拒绝的事件不得落盘：%v", stored)
	}
}
