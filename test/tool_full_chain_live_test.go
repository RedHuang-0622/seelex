//go:build manualsmoke

package test

import (
	"context"
	"encoding/json"
	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestManualSmokeRealAccountBashFullChain is an opt-in paid-provider smoke
// test. It verifies that a real streamed tool call completes under
// full_access and reaches the Application event/snapshot boundary.
func TestManualSmokeRealAccountBashFullChain(t *testing.T) {
	accountsSource := strings.TrimSpace(os.Getenv("SEELEX_SMOKE_ACCOUNTS"))
	if accountsSource == "" {
		t.Skip("set SEELEX_SMOKE_ACCOUNTS to an accounts.yaml path to run the live smoke test")
	}

	projectRoot := t.TempDir()
	AccountsPath := filepath.Join(projectRoot, "accounts.yaml")
	copyOpaqueFile(t, accountsSource, AccountsPath)
	harness := newFullChainHarness(t, AccountsPath, projectRoot, 30*time.Second)

	subscription := harness.events.Subscribe(256)
	defer subscription.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := harness.components.Conversation.Submission.Submit(ctx, "Call the bash tool exactly once with command `pwd; ls`. After it completes, report the working directory in one short sentence. Do not call any other tool."); err != nil {
		t.Fatal(err)
	}

	completed := waitForToolCompleted(t, ctx, subscription.Events, "bash")
	var completedMessage application.Message
	if err := json.Unmarshal(completed.Payload, &completedMessage); err != nil {
		t.Fatalf("decode live tool.completed payload: %v", err)
	}
	if completedMessage.Tool == nil || completedMessage.Tool.Status != dto.ToolEventSuccess {
		t.Fatalf("live bash completion = %#v", completedMessage.Tool)
	}
	var result struct {
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		ExitCode int    `json:"exit_code"`
	}
	if err := json.Unmarshal([]byte(completedMessage.Tool.Result), &result); err != nil {
		t.Fatalf("decode live bash result: %v", err)
	}
	projectDir := filepath.Base(projectRoot)
	if result.ExitCode != 0 || !strings.Contains(strings.ToLower(result.Stdout), strings.ToLower(projectDir)) {
		t.Fatalf("live bash result = %+v, want project directory %q", result, projectDir)
	}
	if err := harness.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("live chat did not become idle: %v\n%s", err, allGoroutineStacks())
	}
	if snapshot := viewSnapshot(t, harness.components.Session.Snapshot); snapshot.Chat.Error != "" || snapshot.Chat.Running {
		t.Fatalf("live final chat state = %+v", snapshot.Chat)
	}
}

// TestManualSmokeRealAccountGUIBridgeBashFullChain 已随 2026-11-08 mono 前端形态
// 退役删除：它经 `monoapp.GUIDependencies` 驱动进程内 GUI 桥，而该装配表已删
// （boot/monoapp 包亦已随 mono 产物退役（2026-11-21）整体删除）。
// 直连变体 `TestManualSmokeRealAccountBashFullChain`（上方）钉同一批断言；
// GUI 桥边界的真机覆盖由 docs/2026-11-07-split-only-transport/ 的 WP-4 十阶段
// 冒烟（guidev 实机）接棒。

// TestManualSmokeRealAccountTodoFullChain reproduces the first internal tool
// used by the GUI for ordinary repository tasks. It verifies that a
// full-access launch cannot stall between tool.started and tool.completed.
func TestManualSmokeRealAccountTodoFullChain(t *testing.T) {
	accountsSource := strings.TrimSpace(os.Getenv("SEELEX_SMOKE_ACCOUNTS"))
	if accountsSource == "" {
		t.Skip("set SEELEX_SMOKE_ACCOUNTS to an accounts.yaml path to run the live smoke test")
	}

	projectRoot := t.TempDir()
	AccountsPath := filepath.Join(projectRoot, "accounts.yaml")
	copyOpaqueFile(t, accountsSource, AccountsPath)
	harness := newFullChainHarness(t, AccountsPath, projectRoot, 30*time.Second)

	subscription := harness.events.Subscribe(256)
	defer subscription.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := harness.components.Conversation.Submission.Submit(ctx, "Call todolist_init exactly once with one item named inspect, then reply done. Do not call any other tool."); err != nil {
		t.Fatal(err)
	}

	completed := waitForToolCompleted(t, ctx, subscription.Events, "todolist_init")
	var completedMessage application.Message
	if err := json.Unmarshal(completed.Payload, &completedMessage); err != nil {
		t.Fatalf("decode live tool.completed payload: %v", err)
	}
	if completedMessage.Tool == nil || completedMessage.Tool.Status != dto.ToolEventSuccess {
		t.Fatalf("live todolist completion = %#v", completedMessage.Tool)
	}
	if !strings.Contains(completedMessage.Tool.Result, `"total":1`) {
		t.Fatalf("live todolist result = %q, want one item", completedMessage.Tool.Result)
	}
	if err := harness.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("live chat did not become idle: %v\n%s", err, allGoroutineStacks())
	}
	if snapshot := viewSnapshot(t, harness.components.Session.Snapshot); snapshot.Chat.Error != "" || snapshot.Chat.Running {
		t.Fatalf("live final chat state = %+v", snapshot.Chat)
	}
}
