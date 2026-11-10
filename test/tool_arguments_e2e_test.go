package test

// bash 入参「入参未记录」端到端复现（WP-H1 缺陷 2，2026-11-10）。
//
// 现象：前端摘要行只依赖 start 帧可见行的 tool.arguments；真机上 bash 调用
// 总是空。本用例用真 Seele Runtime + 真 bash 工具 + 桩 LLM（SSE tool_calls
// 帧带全参）跑完整一轮，断言 arguments 在 tool.started 事件与最终快照里
// 都非空——这是 Seele loop → hook 桥 → projection → 快照/事件 wire 的
// 组合根级实测；任何一段为空即定位出断点层。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
)

const bashArgsE2E = `{"command":"pwd"}`

func TestFullAccessBashToolArgumentsReachEventsAndSnapshot(t *testing.T) {
	// 本用例只验证参数链路，不依赖 Git Bash 的命令语义；Windows 上允许走
	// bash 工具已有的 PowerShell 5.x 退化路径，因此不为缺失 Git Bash 跳过。
	server := newBashToolChainServer(t)
	defer server.Close()

	tempDir := t.TempDir()
	accountsPath := filepath.Join(tempDir, "accounts.yaml")
	accounts := fmt.Sprintf("roles:\n  agent:\n    - model: test-model\n      base_url: %s\n      api_key: test-key\n", server.URL)
	if err := os.WriteFile(accountsPath, []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := newFullChainHarness(t, accountsPath, tempDir, 5*time.Second)
	components, events := harness.components, harness.events

	subscription := events.Subscribe(256)
	defer subscription.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := components.Conversation.Submission.Submit(ctx, "Call the bash tool exactly once with command pwd and then report the result."); err != nil {
		t.Fatal(err)
	}

	// tool.started 帧：可见行的 tool.arguments 必须带全参（前端摘要行的唯一数据源）。
	started := waitForToolStarted(t, ctx, subscription.Events, "bash")
	var startMessage application.Message
	if err := json.Unmarshal(started.Payload, &startMessage); err != nil {
		t.Fatalf("decode tool.started payload: %v", err)
	}
	if startMessage.Tool == nil {
		t.Fatalf("tool.started payload has no tool: %s", started.Payload)
	}
	if startMessage.Tool.Arguments != bashArgsE2E {
		t.Fatalf("tool.started arguments = %q, want %q", startMessage.Tool.Arguments, bashArgsE2E)
	}

	// 等本轮收尾后，快照里 start 帧行的 arguments 仍非空。
	completed := waitForToolCompleted(t, ctx, subscription.Events, "bash")
	if completed.Payload == nil {
		t.Fatal("tool.completed payload missing")
	}
	close(server.releaseSecondRequest)
	if err := components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("chat did not become idle: %v", err)
	}
	var startRowArgs []string
	for _, message := range viewSnapshot(t, components.Session.Snapshot).Conversation {
		if message.Tool != nil && message.Tool.Name == "bash" {
			if message.Role != "tool" {
				continue // tool_result 行设计上不重复携带入参（AppendToolResultLocked）
			}
			t.Logf("DEBUG bash start row: id=%q args=%q", message.Tool.ID, message.Tool.Arguments)
			startRowArgs = append(startRowArgs, message.Tool.Arguments)
		}
	}
	if len(startRowArgs) == 0 {
		t.Fatal("application snapshot has no completed bash start row")
	}
	for _, args := range startRowArgs {
		if args != bashArgsE2E {
			t.Fatalf("snapshot tool arguments = %q, want %q", args, bashArgsE2E)
		}
	}
}

func waitForToolStarted(t *testing.T, ctx context.Context, events <-chan application.Event, name string) application.Event {
	t.Helper()
	for {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatal("application event subscription closed before tool start")
			}
			if event.Kind != application.EventToolStarted {
				continue
			}
			var message application.Message
			if err := json.Unmarshal(event.Payload, &message); err != nil {
				t.Fatalf("decode tool.started message: %v", err)
			}
			if message.Tool != nil && message.Tool.Name == name {
				return event
			}
		case <-ctx.Done():
			t.Fatalf("tool.started(%s) not observed: %v", name, ctx.Err())
		}
	}
}
