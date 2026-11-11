//go:build !gui && !tui

package boot

// split_headless_test.go 钉住 split+headless 的真板真宿主链路。
//
// 标签矩阵（docs/2026-11-11-tui-slimming/plan.md M2）：`!gui` → `!gui && !tui`——
// headless 真板 rig 只属无标签产物侧（tui 标签下 SplitAttachHeadless 不在闭包里）。
//
// 装配级判据（统一端口、关键缺失拒绝）随 M1（docs/2026-11-10-gui-slimming/plan.md）
// 迁入 entry 包（boot/frontendapp/entry/split_headless_test.go，随被测函数归位）；
// 这里保留依赖 boot 测试现场（startTestHub / RunHost / SessionReadInvocations）
// 的跨进程判据，走导出面 `entry.SplitAttachHeadless`——不再经 test_facade 转发。

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	frontendentry "github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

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
	attached, err := frontendentry.SplitAttachHeadless(ctx, SplitOptions{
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
