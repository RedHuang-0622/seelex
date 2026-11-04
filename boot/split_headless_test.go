//go:build !gui

package boot

// split_headless_test.go 钉住 headless 的 split 装配只吃统一端口。

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

type splitHeadlessCatalog struct{}

func (splitHeadlessCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return []port.SessionSummary{{SessionID: "sess-headless", Title: "headless"}}, nil
}

type splitHeadlessReads struct{}

func (splitHeadlessReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	return port.Snapshot{SessionID: "sess-headless"}, nil
}

func (splitHeadlessReads) History(context.Context, string, uint64, int) (port.HistoryPage, error) {
	return port.HistoryPage{}, nil
}

type splitHeadlessTurns struct{}

func (splitHeadlessTurns) StartTurn(context.Context, port.TurnRequest) (port.TurnReceipt, error) {
	return port.TurnReceipt{Accepted: true}, nil
}

func (splitHeadlessTurns) StopTurn(context.Context, port.StopRequest) (port.StopReceipt, error) {
	return port.StopReceipt{Accepted: true}, nil
}

type splitHeadlessAnswers struct{}

func (splitHeadlessAnswers) AnswerInteraction(context.Context, port.AnswerRequest) (port.AnswerReceipt, error) {
	return port.AnswerReceipt{Accepted: true}, nil
}

type splitHeadlessObservations struct{}

func (splitHeadlessObservations) Observe(context.Context, port.ObservationOptions) (<-chan port.Push, error) {
	return make(chan port.Push), nil
}

func (splitHeadlessObservations) Ack(context.Context, map[string]uint64) error { return nil }

func TestSplitHeadlessDependenciesUseUnifiedPorts(t *testing.T) {
	deps, view, err := splitHeadlessDependencies(DriverPorts{
		Catalog:      splitHeadlessCatalog{},
		Reads:        splitHeadlessReads{},
		Turns:        splitHeadlessTurns{},
		Answers:      splitHeadlessAnswers{},
		Observations: splitHeadlessObservations{},
	}, nil)
	if err != nil {
		t.Fatalf("关键端口齐全却装配失败：%v", err)
	}
	if deps.Snapshot == nil || deps.Submission == nil || deps.Catalog == nil || deps.Interaction == nil {
		t.Fatalf("split headless 的关键格不齐：%+v", deps)
	}
	if view == nil {
		t.Fatal("split headless 没有交出驱动侧视图状态")
	}
}

func TestSplitHeadlessRefusesMissingCriticalPorts(t *testing.T) {
	_, _, err := splitHeadlessDependencies(DriverPorts{}, nil)
	if err == nil {
		t.Fatal("空端口也装配成功：关键缺失必须拒绝启动")
	}
	for _, want := range []string{"catalog", "reads", "turns", "answers", "observations"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("拒绝文案没点名 %q：%v", want, err)
		}
	}
}

type splitHeadlessEchoTurn struct {
	received chan string
	mu       sync.Mutex
	inputs   []string
}

func (t *splitHeadlessEchoTurn) RunTurn(_ context.Context, _, turnID, input string, emit func(contracthub.HostEvent)) error {
	t.mu.Lock()
	t.inputs = append(t.inputs, input)
	t.mu.Unlock()
	select {
	case t.received <- input:
	default:
	}
	emit(contracthub.HostEvent{
		Kind:    contracthub.HostEventItemDelta,
		Payload: []byte(fmt.Sprintf(`{"turn_id":%q,"delta":%q}`, turnID, "收到："+input)),
	})
	return nil
}

var splitHeadlessPipeCounter uint64

func splitHeadlessPipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&splitHeadlessPipeCounter, 1)
		return fmt.Sprintf(`\\.\pipe\seelex-split-headless-%d-%d`, os.Getpid(), serial)
	}
	return filepath.Join(t.TempDir(), "seelex-split-headless.sock")
}

func TestSplitHeadlessReachesTheSessiondRow(t *testing.T) {
	if testing.Short() {
		t.Skip("真板 + 真宿主判据（-short 跳过）")
	}

	const sessionID = "sess-split-headless"
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	allowMultiProcess := true
	hostStores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("打开数据根: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := hostStores.Close(); closeErr != nil {
			t.Errorf("关数据根: %v", closeErr)
		}
	})
	seed := []store.Event{{
		Seq: 1, Kind: store.EventKindUserInput, Role: "user", MessageID: "msg-1",
		Content: "盘上第一句", CreatedAt: time.Now().UTC(),
	}}
	if err := store.NewCommitWriter(hostStores.Router).WriteMessages(context.Background(), "", sessionID, seed); err != nil {
		t.Fatalf("写盘上会话: %v", err)
	}
	if _, err := hostStores.Router.SetSessionTitleWorkspace("", sessionID, "split headless 会话"); err != nil {
		t.Fatalf("写会话标题: %v", err)
	}

	pipePath := splitHeadlessPipePath(t)
	startTestHub(t, HubOptions{
		Version: "split-headless-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		BootID: "boot-split-headless-test", Now: time.Now,
	})

	turn := &splitHeadlessEchoTurn{received: make(chan string, 4)}
	host, err := RunHost(HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: sessionID,
		DataRoot: dataRoot, Turn: turn,
		Invocations: SessionReadInvocations(hostStores, storePath),
		Out:         io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		t.Fatalf("起宿主（sessiond）失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	attached, err := attachSplitHeadless(ctx, SplitOptions{
		StateDir: stateDir, PipePath: pipePath, Version: "split-headless-test", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("split+headless 装配失败: %v", err)
	}
	t.Cleanup(attached.Close)

	if err := attached.Deps.Resume.Resume(sessionID); err != nil {
		t.Fatalf("session.resume 失败: %v", err)
	}
	snapshot, err := attached.Deps.Snapshot.Snapshot()
	if err != nil {
		t.Fatalf("session.snapshot 失败: %v", err)
	}
	if snapshot.Session.ID != sessionID || len(snapshot.Conversation) == 0 {
		t.Fatalf("headless 没有从板上读到会话：%+v", snapshot)
	}

	const sentence = "你好，split headless"
	if err := attached.Deps.Submission.Submit(context.Background(), sentence); err != nil {
		t.Fatalf("turn.on 提交失败: %v", err)
	}
	select {
	case received := <-turn.received:
		if received != sentence {
			t.Fatalf("宿主收到的原文是 %q，期望 %q", received, sentence)
		}
	case <-time.After(45 * time.Second):
		t.Fatalf("45s 内宿主没有收到这一轮：headless 输入没有跨过板子")
	}
}

var (
	_ port.Catalog      = splitHeadlessCatalog{}
	_ port.Reads        = splitHeadlessReads{}
	_ port.Turns        = splitHeadlessTurns{}
	_ port.Answers      = splitHeadlessAnswers{}
	_ port.Observations = splitHeadlessObservations{}
)
