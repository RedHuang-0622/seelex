//go:build manualsmoke

package test

import (
	"context"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestManualSmokeRealAccountLongContextRehydration uses the real provider to
// verify durable recovery under the retained-tail design: several large turns
// are persisted, the session is resumed, and the most recent instruction must
// remain in provider context. Early turns may leave the provider tail and are
// carried by compaction/memory rather than by cold-tail reconstruction.
func TestManualSmokeRealAccountLongContextRehydration(t *testing.T) {
	accountsSource := strings.TrimSpace(os.Getenv("SEELEX_SMOKE_ACCOUNTS"))
	if accountsSource == "" {
		t.Skip("set SEELEX_SMOKE_ACCOUNTS to an accounts.yaml path to run the live smoke test")
	}

	projectRoot := t.TempDir()
	AccountsPath := filepath.Join(projectRoot, "accounts.yaml")
	copyOpaqueFile(t, accountsSource, AccountsPath)
	harness := newFullChainHarness(t, AccountsPath, projectRoot, 45*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	submit := func(prompt string) {
		t.Helper()
		if err := harness.components.Conversation.Submission.Submit(ctx, prompt); err != nil {
			t.Fatal(err)
		}
		if err := harness.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
			t.Fatalf("live long-context turn did not become idle: %v", err)
		}
		if snapshot := viewSnapshot(t, harness.components.Session.Snapshot); snapshot.Chat.Error != "" {
			t.Fatalf("live long-context turn failed: %s", snapshot.Chat.Error)
		}
	}

	submit("请记住：我的名字是 hzr。只回复‘已记住’，不要调用任何工具。")
	for round := 1; round <= 6; round++ {
		filler := strings.Repeat("这是长上下文压力测试材料，必须保持会话连续性。", 320)
		submit("这是长上下文压力测试第 " + string(rune('0'+round)) + " 轮。请只回复‘本轮已记录’，不要调用工具。材料如下：\n" + filler)
	}

	snapshot := viewSnapshot(t, harness.components.Session.Snapshot)
	if snapshot.Session.ID == "" {
		t.Fatal("live session did not receive a durable session ID")
	}
	sessionID := snapshot.Session.ID
	if !conversationContains(snapshot.Conversation, "我的名字是 hzr") {
		t.Fatalf("恢复前可见会话已丢掉开头身份消息：%s", conversationHead(snapshot.Conversation, 6))
	}
	t.Logf("恢复前可见会话保留身份消息，共 %d 条；%s",
		len(snapshot.Conversation), conversationHead(snapshot.Conversation, 4))
	if err := harness.components.Session.Resume.Resume(sessionID); err != nil {
		t.Fatalf("resume live session: %v", err)
	}
	resumed := viewSnapshot(t, harness.components.Session.Snapshot)
	if !conversationContains(resumed.Conversation, "我的名字是 hzr") {
		t.Fatalf("恢复后可见会话丢掉开头身份消息：%s", conversationHead(resumed.Conversation, 6))
	}
	t.Logf("恢复后可见会话保留身份消息，共 %d 条；%s",
		len(resumed.Conversation), conversationHead(resumed.Conversation, 4))
	if resumed.Task != nil && len(resumed.Task.ContextCompactions) > 0 {
		t.Logf("恢复后压缩记录 %d 条：%+v", len(resumed.Task.ContextCompactions), resumed.Task.ContextCompactions)
	}
	if routed, ok := contract.RoutedSessionEngine(harness.app.Deps.Engine); ok {
		history := routed.HistoryFor(sessionID)
		t.Logf("恢复后 provider 历史 %d 条；%s", len(history), engineHistoryHead(history, 6))
	}
	submit("请回忆最近一轮你被要求回复的那句话。只回答那句话，不要解释，不要调用任何工具。")

	final := latestVisibleAssistant(viewSnapshot(t, harness.components.Session.Snapshot).Conversation)
	if !strings.Contains(final, "本轮已记录") {
		t.Fatalf("real long-context answer = %q, want the most recent retained turn", final)
	}
}

func conversationContains(conversation []model.Message, needle string) bool {
	for _, message := range conversation {
		if strings.Contains(message.Content, needle) {
			return true
		}
	}
	return false
}

func conversationHead(conversation []model.Message, limit int) string {
	parts := make([]string, 0, limit)
	for _, message := range conversation {
		if len(parts) >= limit {
			break
		}
		text := strings.Join(strings.Fields(message.Content), " ")
		if len([]rune(text)) > 80 {
			text = string([]rune(text)[:80]) + "…"
		}
		parts = append(parts, message.Role+": "+text)
	}
	return strings.Join(parts, " | ")
}

func engineHistoryHead(history []contract.EngineMessage, limit int) string {
	parts := make([]string, 0, limit)
	for _, message := range history {
		if len(parts) >= limit {
			break
		}
		text := strings.Join(strings.Fields(message.Content), " ")
		if len([]rune(text)) > 80 {
			text = string([]rune(text)[:80]) + "…"
		}
		parts = append(parts, message.Role+": "+text)
	}
	return strings.Join(parts, " | ")
}
