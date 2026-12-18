package host

// engine_port_history_handoff_test.go 钉住历史交接机制本身的三条不变式，外加会话本体
// 释放面的转发：
//
//   - 三条安装路径（非活跃替换 / 活跃替换 / 恢复）各自**恰好**兑现一次交接——引擎换了、
//     宿主的 next-load 槽没 arm，就是"模型从此收不到 system prompt"的形状；
//   - 宿主实现（PrepareHistory）在 port.mu **之外**被调：持着全进程端口锁调宿主，轻则
//     所有会话排在它后面，重则宿主回读端口时自锁；
//   - 并发两次决定时，被更晚决定取代的那份不交给宿主（否则把 durable 的 next-load 拉回
//     过期状态）。
//
// 这组用例 2026-10-28 随适配器包迁移被删，接线随后在 2026-11-24 的装配根重写里丢失，
// 无人察觉。宿主面依赖现为构造参数（EnginePortDeps），这里按新契约重建。

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	frameworkSession "github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/types"
)

// handoffRecorder 记录宿主收到的每一次历史交接（顺序敏感）。
type handoffRecorder struct {
	mu      sync.Mutex
	entries []string
}

func (recorder *handoffRecorder) record(sessionID string, history []types.Message) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.entries = append(recorder.entries, sessionID+":"+handoffText(history))
}

func (recorder *handoffRecorder) snapshot() []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return append([]string(nil), recorder.entries...)
}

func handoffText(history []types.Message) string {
	parts := make([]string, 0, len(history))
	for _, message := range history {
		if message.Content != nil {
			parts = append(parts, message.Role+"="+*message.Content)
		}
	}
	return strings.Join(parts, ",")
}

func handoffFrame(content string) []types.Message {
	return []types.Message{{Role: "system", Content: &content}, {Role: "user", Content: &content}}
}

// quietHandoffAgent 让框架 Session 不需要真模型就能构造与替换历史。
type quietHandoffAgent struct{}

func (quietHandoffAgent) VisibleTools(context.Context) []types.Tool { return nil }
func (quietHandoffAgent) Dispatch(context.Context, string, string) (string, error) {
	return "", nil
}
func (quietHandoffAgent) LLM() types.ChatCompleter { return quietHandoffCompleter{} }

type quietHandoffCompleter struct{}

func (quietHandoffCompleter) Complete(context.Context, []types.Message, []types.Tool) (types.Message, error) {
	return types.Message{}, nil
}

func (quietHandoffCompleter) CompleteStream(context.Context, []types.Message, []types.Tool, func(string)) (string, string, []types.ToolCall, error) {
	return "quiet-ok", "", nil, nil
}

func (quietHandoffCompleter) CompleteStreamEvents(ctx context.Context, messages []types.Message, tools []types.Tool, _ func(types.StreamEvent)) (string, string, []types.ToolCall, error) {
	return quietHandoffCompleter{}.CompleteStream(ctx, messages, tools, nil)
}

// newHandoffPort 起一个带安静引擎工厂的端口，宿主面依赖 = 记录器。
func newHandoffPort(t *testing.T, deps EnginePortDeps) *EnginePort {
	t.Helper()
	return NewEnginePort(nil, func(string) ReactorEngine {
		fresh, err := frameworkSession.NewSession(frameworkSession.SessionComponents{Agent: quietHandoffAgent{}})
		if err != nil {
			t.Fatalf("NewSession(factory): %v", err)
		}
		return fresh
	}, nil, deps)
}

// TestEnginePortHandoffArmsHostOnEveryInstallPath 三条安装路径各自恰好兑现一次交接。
func TestEnginePortHandoffArmsHostOnEveryInstallPath(t *testing.T) {
	const sessionID = "sess-handoff"
	cases := []struct {
		name string
		run  func(t *testing.T, port *EnginePort)
	}{
		{"replace-inactive", func(t *testing.T, port *EnginePort) {
			if err := port.ReplaceRawHistoryFor(sessionID, handoffFrame("HANDOFF-FRAME")); err != nil {
				t.Fatalf("ReplaceRawHistoryFor: %v", err)
			}
		}},
		{"replace-active", func(t *testing.T, port *EnginePort) {
			if err := port.ReplaceRawHistory(sessionID, handoffFrame("HANDOFF-FRAME")); err != nil {
				t.Fatalf("ReplaceRawHistory: %v", err)
			}
		}},
		{"resume", func(t *testing.T, port *EnginePort) {
			if err := port.ResumeRawSession(sessionID, handoffFrame("HANDOFF-FRAME")); err != nil {
				t.Fatalf("ResumeRawSession: %v", err)
			}
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := &handoffRecorder{}
			port := newHandoffPort(t, EnginePortDeps{PrepareHistory: recorder.record})

			testCase.run(t, port)

			got := recorder.snapshot()
			if len(got) != 1 {
				t.Fatalf("宿主收到的交接次数 = %d，期望 1：%v", len(got), got)
			}
			if !strings.HasPrefix(got[0], sessionID+":") || !strings.Contains(got[0], "HANDOFF-FRAME") {
				t.Fatalf("交接内容不对：%q", got[0])
			}
		})
	}
}

// TestPrepareHistoryIsCalledOutsidePortLock 宿主实现在交接期间回读端口（HasSession 走
// port.mu.RLock）必须立刻返回。若交接发生在 port.mu.Lock() 之内，同步重入同一把非重入
// 锁——本用例会在预算内挂死。
func TestPrepareHistoryIsCalledOutsidePortLock(t *testing.T) {
	handedOff := make(chan struct{})
	var port *EnginePort
	port = newHandoffPort(t, EnginePortDeps{PrepareHistory: func(sessionID string, history []types.Message) {
		if !port.HasSession(sessionID) {
			t.Errorf("交接时端口查不到会话 %s（历史=%q）", sessionID, handoffText(history))
		}
		select {
		case <-handedOff:
		default:
			close(handedOff)
		}
	}})

	done := make(chan error, 1)
	go func() { done <- port.ReplaceRawHistoryFor("sess-handoff-lock", handoffFrame("LOCK-FRAME")) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ReplaceRawHistoryFor: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("历史替换没有返回（宿主实现在 port.mu 内被调，回读端口即自锁）")
	}
	select {
	case <-handedOff:
	default:
		t.Fatal("宿主没收到这次交接（换了引擎却没 arm next-load 槽）")
	}
}

// TestSupersededHandoffIsDropped 两次决定并发时，先决定的那个可能后交出去；被取代的
// 那份必须被丢弃。
func TestSupersededHandoffIsDropped(t *testing.T) {
	recorder := &handoffRecorder{}
	port := NewEnginePort(nil, nil, nil, EnginePortDeps{PrepareHistory: recorder.record})

	port.mu.Lock()
	first := port.armHandoffLocked("sess-handoff", handoffFrame("FIRST"))
	second := port.armHandoffLocked("sess-handoff", handoffFrame("SECOND"))
	port.mu.Unlock()
	if !first.armed || !second.armed {
		t.Fatalf("交接没被登记：first=%+v second=%+v", first, second)
	}

	// 晚决定的那次先兑现（真实现里就是解锁与宿主调用之间那个窗口），先决定的随后才交。
	port.runHandoff(second)
	port.runHandoff(first)

	got := recorder.snapshot()
	if len(got) != 1 || !strings.Contains(got[0], "SECOND") {
		t.Fatalf("过期交接没被丢弃（durable 会被拉回旧历史）：%v", got)
	}
}

// TestReleaseSessionBundleForwardsToHost 本体释放面只在构造时给了宿主实现才转发；
// 没给就是 false（legacy 引擎 / 用例替身的语义），不猜一个实现出来。
func TestReleaseSessionBundleForwardsToHost(t *testing.T) {
	released := ""
	wired := NewEnginePort(nil, nil, nil, EnginePortDeps{ReleaseSessionBundle: func(sessionID string) bool {
		released = sessionID
		return true
	}})
	if !wired.ReleaseSessionBundle("sess-release") || released != "sess-release" {
		t.Fatalf("释放面没有转发到宿主：released=%q", released)
	}
	if NewEnginePort(nil, nil, nil, EnginePortDeps{}).ReleaseSessionBundle("sess-release") {
		t.Fatal("未装配释放面时不应报告已释放")
	}
	if wired.ReleaseSessionBundle("") {
		t.Fatal("空会话号不应触发释放")
	}
}
