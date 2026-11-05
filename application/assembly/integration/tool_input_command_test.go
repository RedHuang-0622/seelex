package integration

import (
	"context"
	"strings"
	"testing"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestExplicitVisibleToolCommandUsesToolExecutorNotChat(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{
		visibleTools: []model.Tool{{Name: "read_file"}},
		dispatchTool: func(_ context.Context, sessionID, name, argsJSON string) (string, error) {
			if sessionID != "session-a" {
				t.Fatalf("session = %q, want session-a", sessionID)
			}
			if name != "read_file" || argsJSON != `{"path":"README.md"}` {
				t.Fatalf("tool dispatch = %q %q", name, argsJSON)
			}
			return `{"content":"ok"}`, nil
		},
	}
	service := newLegacyTestService(t, engine, withTestRuntime(runtime))
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.submitApplication.SubmitToSession(
		context.Background(), "session-a", `/read_file {"path":"README.md"}`,
	); err != nil {
		t.Fatal(err)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if len(engine.chatInputs) != 0 {
		t.Fatalf("explicit tool command degraded to chat: %v", engine.chatInputs)
	}
}

func TestExistingSkillCommandActivatesWithoutChatFallback(t *testing.T) {
	engine := &fakeEngine{}
	service := newLegacyTestService(t, engine)
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.submitApplication.SubmitToSession(
		context.Background(), "session-a", "$review",
	); err != nil {
		t.Fatal(err)
	}
	if got := service.promptStack.Describe(); !strings.Contains(got, "review") {
		t.Fatalf("skill was not activated: %q", got)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if len(engine.chatInputs) != 0 {
		t.Fatalf("skill recall degraded to chat: %v", engine.chatInputs)
	}
}
