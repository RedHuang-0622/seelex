package test

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

// TestChildSessionCompletionAutoBackfillE2E 验证 §子代理完成被动回填的真实链路：
// 父会话派发子会话后立即结束回合；子会话完成后，父会话的完成观察者对账 hub
// 并通过既有 completion 机制自动起一轮「子代理作业已完成」的续跑回合。
func TestChildSessionCompletionAutoBackfillE2E(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	binDir := t.TempDir()
	sessiondBin := buildInfraBinary(t, binDir, "seelex-sessiond", "./infra/sessiond")
	t.Setenv("SEELEX_PLUGINS", filepath.Join(testutil.RepoRoot(), "plugins"))

	var mu sync.Mutex
	var childID string
	var backfillPrompt string
	childStarted := make(chan struct{})
	var childStartedOnce sync.Once
	releaseChild := make(chan struct{})

	fix := newFrontendE2EFixture(t, binDir, sessiondBin, 4, func(ctx context.Context, req scriptedLLMRequest) scriptedLLMResponse {
		switch {
		case strings.Contains(req.LastUserText, "[BF_PARENT]"):
			switch len(req.ToolsAfterLastUser) {
			case 0:
				return scriptedToolCall("call_bf_spawn", "session_spawn", map[string]any{
					"title": "回填子任务",
					"input": "[BF_CHILD] 完成后请回报",
				})
			case 1:
				handle := extractToolJSONField(req.ToolsAfterLastUser[0].Content, "handle")
				mu.Lock()
				childID = handle
				mu.Unlock()
				return scriptedText("父回合结束，等待子任务后台回填")
			default:
				return scriptedText("父会话收到子代理完成回填")
			}
		case strings.Contains(req.LastUserText, "[BF_CHILD]"):
			childStartedOnce.Do(func() { close(childStarted) })
			select {
			case <-releaseChild:
			case <-ctx.Done():
				return scriptedText("被取消")
			}
			return scriptedText("子代理任务完成内容")
		case strings.Contains(req.LastUserText, "子代理作业已完成"):
			mu.Lock()
			backfillPrompt = req.LastUserText
			mu.Unlock()
			return scriptedText("主会话已收到子代理完成回填")
		default:
			return scriptedText("默认回复")
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	parentID := "s-e2e-bf-parent"
	if _, err := fix.driver.CreateSession(ctx, port.CreateSessionRequest{
		SessionID: parentID, Title: "回填父会话", WorkspaceID: fix.workspaceID,
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := fix.driver.StartTurn(ctx, port.TurnRequest{
		SessionID: parentID, ClientMsgID: "msg-bf-1", Text: "[BF_PARENT] 派发并结束",
	}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	fix.waitTurnTerminal(t, parentID, 45*time.Second)
	select {
	case <-childStarted:
	case <-time.After(30 * time.Second):
		t.Fatalf("子会话未启动；sessiond logs=\n%s", fix.sessiondLogs.String())
	}

	mu.Lock()
	gotChild := childID
	mu.Unlock()
	if gotChild == "" {
		t.Fatal("session_spawn 未返回子会话句柄")
	}

	// 子会话在父会话空闲时完成 → 观察者发现终态 → 自动回填父会话并起新一轮。
	close(releaseChild)
	waitFor(t, 20*time.Second, "parent auto backfill turn", func() bool {
		mu.Lock()
		prompt := backfillPrompt
		mu.Unlock()
		return strings.Contains(prompt, gotChild) && strings.Contains(prompt, "子代理")
	})
	var snap port.Snapshot
	waitFor(t, 20*time.Second, "parent backfill reply persisted", func() bool {
		var snapErr error
		snap, snapErr = fix.driver.Snapshot(ctx, parentID, 60)
		if snapErr != nil {
			return false
		}
		return snapshotHasAssistantText(snap, "主会话已收到子代理完成回填")
	})
	if !snapshotHasAssistantText(snap, "主会话已收到子代理完成回填") {
		t.Fatalf("父会话缺少回填后的助手回复：%+v\nsessiond logs=\n%s", snap.Rows, fix.sessiondLogs.String())
	}
	mu.Lock()
	prompt := backfillPrompt
	mu.Unlock()
	if !strings.Contains(prompt, "子代理作业已完成") || !strings.Contains(prompt, gotChild) {
		t.Fatalf("被动回填提示词未点名子代理或状态：%q", prompt)
	}
}
