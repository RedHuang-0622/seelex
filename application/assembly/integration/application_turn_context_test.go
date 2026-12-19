package integration

import (
	"context"
	"testing"
	"time"

	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// turnContextCaptureEngine 记录进入 ChatStream 的 ctx，用来证明 Application 发起的
// 回合（后台作业终态续跑 / GUI 对话）与 host.deliver 路径一样经过角色装配装饰口。
type turnContextCaptureEngine struct {
	*fakeEngine
	seen chan context.Context
}

func (e *turnContextCaptureEngine) ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error) {
	select {
	case e.seen <- ctx:
	default:
	}
	return e.fakeEngine.ChatStream(ctx, input, onChunk)
}

func (e *turnContextCaptureEngine) ChatStreamFor(sessionID string, ctx context.Context, input string, onChunk func(string)) (string, error) {
	return e.ChatStream(ctx, input, onChunk)
}

// TestApplicationChatStreamAppliesTurnContextHook 钉住 application/assembly 的
// ExternalPorts.TurnContext 确实在唯一 chatStream 入口执行：Worker 的异步续跑
// （chat-*）绕过 host.deliver 的 TeammateTurnRunner，漏掉这一格就会按普通会话开
// 审批卡（awaiting_approval 钉住 LRU）并丢插件装配面。
func TestApplicationChatStreamAppliesTurnContextHook(t *testing.T) {
	engine := &turnContextCaptureEngine{
		fakeEngine: &fakeEngine{sessionID: "session-a"},
		seen:       make(chan context.Context, 4),
	}
	deps := contract.Dependencies{
		Engine:   engine,
		Runtime:  &fakeRuntime{},
		Plugins:  &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills:   fakeSkills{},
		Sessions: &fakeSessions{},
	}
	ports := testExternalPorts()
	type turnCtxKey struct{}
	applied := make(chan string, 4)
	ports.TurnContext = func(ctx context.Context, sessionID string) context.Context {
		applied <- sessionID
		return context.WithValue(ctx, turnCtxKey{}, "role:"+sessionID)
	}
	service, err := assembly.New(deps, ports)
	if err != nil {
		t.Fatalf("assembly.New: %v", err)
	}
	t.Cleanup(func() {
		assembly.ComponentsFor(service).Runtime.Lifecycle.Shutdown()
	})

	legacy := legacyServiceFor(service)
	if err := legacy.components.submission.Submit(context.Background(), "hello"); err != nil {
		t.Fatalf("Submit: %v", err)
	}

	var wantSession string
	select {
	case wantSession = <-applied:
	case <-time.After(5 * time.Second):
		t.Fatal("Application 发起的回合没有经过 TurnContext 装饰口")
	}
	select {
	case ctx := <-engine.seen:
		if got := ctx.Value(turnCtxKey{}); got != "role:"+wantSession {
			t.Fatalf("引擎收到的 ctx 未携带装饰结果：got=%v want=%v", got, "role:"+wantSession)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("引擎没有收到回合")
	}
}
