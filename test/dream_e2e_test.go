package test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

type dreamE2EMockServer struct {
	server *httptest.Server

	mu             sync.Mutex
	chatRequests   []json.RawMessage
	dreamRequests  []json.RawMessage
	dreamCallCount int
}

func newDreamE2EMockServer(t *testing.T) *dreamE2EMockServer {
	t.Helper()
	m := &dreamE2EMockServer{}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.Unmarshal(body, &payload)

		isDream := len(payload.Tools) == 0 && len(payload.Messages) > 0 &&
			strings.Contains(payload.Messages[0].Content, "offline memory consolidator")

		m.mu.Lock()
		if isDream {
			m.dreamRequests = append(m.dreamRequests, append(json.RawMessage(nil), body...))
			m.dreamCallCount++
			callNum := m.dreamCallCount
			m.mu.Unlock()

			var content string
			if callNum == 1 {
				content = `[
  {
    "id": "go-test-cache-gotcha",
    "kind": "gotcha",
    "confidence": "observed",
    "salience": 0.9,
    "title": "Always pass -count=1 in go test",
    "body": "Use go test -count=1 when verifying Dream idempotency to avoid cached test results.",
    "tags": ["go", "test"],
    "evidence": [{"session_id": "dream-s1", "from_turn": 1, "to_turn": 2, "quote": "remember to pass -count=1 in go test"}]
  },
  {
    "id": "prefer-short-summaries",
    "kind": "preference",
    "confidence": "inferred",
    "salience": 0.75,
    "title": "User prefers concise status summaries",
    "body": "User tends to ask for concise bullet summaries at the end of tasks.",
    "tags": ["style"],
    "evidence": [{"session_id": "dream-s1", "from_turn": 3, "to_turn": 4, "quote": "keep the summary short"}]
  }
]`
			} else {
				content = `[]`
			}
			writeMockChatResponse(w, content)
			return
		}

		m.chatRequests = append(m.chatRequests, append(json.RawMessage(nil), body...))
		m.mu.Unlock()
		writeMockChatResponse(w, "好")
	}))
	t.Cleanup(m.server.Close)
	return m
}

func writeMockChatResponse(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{
		"id":      "mock-resp",
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   "mock-model",
		"choices": []map[string]any{
			{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": content,
				},
				"finish_reason": "stop",
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     100,
			"completion_tokens": 50,
			"total_tokens":      150,
		},
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (m *dreamE2EMockServer) recordedChat() []json.RawMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]json.RawMessage, len(m.chatRequests))
	copy(out, m.chatRequests)
	return out
}

func (m *dreamE2EMockServer) dreamCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dreamCallCount
}

func extractRequestPrefixSignature(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var payload struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Tools json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal chat request: %v", err)
	}
	sysContent := ""
	if len(payload.Messages) > 0 && payload.Messages[0].Role == "system" {
		sysContent = payload.Messages[0].Content
	}
	sum := sha256.Sum256([]byte(sysContent + "\n---\n" + string(payload.Tools)))
	return fmt.Sprintf("%x", sum)
}

func latestNoticeText(t *testing.T, h fullChainHarness) string {
	t.Helper()
	snap := viewSnapshot(t, h.components.Session.Snapshot)
	if len(snap.Conversation) == 0 {
		return ""
	}
	var notices []string
	for _, m := range snap.Conversation {
		if m.Role == "system" {
			notices = append(notices, m.Content)
		}
	}
	return strings.Join(notices, "\n")
}

func TestDreamEndToEndSlashCommandIdempotencyRollbackAndPrefixInvariant(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// 1. 默认配置门禁：dream.enabled 默认关闭
	if limit.DefaultLimits().Dream.Enabled {
		t.Fatal("default Dream.Enabled must be false")
	}

	projectRoot := t.TempDir()
	provider := newDreamE2EMockServer(t)
	accountsPath := projectBoardAccountsFor(t, provider.server.URL, projectRoot)
	harness := newFullChainHarnessWithLimits(t, accountsPath, projectRoot, 30*time.Second, true, limit.Limits{})

	// 2. 领域不变式：刻意不把 dream_run 注册为主会话 LLM 工具
	for _, tool := range harness.runtime.VisibleTools(ctx) {
		if strings.Contains(strings.ToLower(tool.Name), "dream") {
			t.Fatalf("dream tool %q must NOT be registered on main session tool surface", tool.Name)
		}
	}

	// 绑定当前视图会话到项目工作区
	viewSession := viewSnapshot(t, harness.components.Session.Snapshot).Session.ID
	ws, err := harness.workspaces.Create("dream-e2e", projectRoot, "")
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	harness.workspaces.BindSession(viewSession, ws.ID)

	// 3. 构造 5 个已完成会话（共 20 条 user 轮次，满足默认 MinSessions=5, MinUserTurns=20）
	for i := 1; i <= 5; i++ {
		sid := fmt.Sprintf("dream-s%d", i)
		harness.workspaces.BindSession(sid, ws.ID)
		var events []store.Event
		seq := uint64(0)
		now := time.Now().UTC()
		for turn := 1; turn <= 4; turn++ {
			u := fmt.Sprintf("session %d turn %d: remember to pass -count=1 in go test and keep the summary short", i, turn)
			a := fmt.Sprintf("acknowledged turn %d for session %d", turn, i)
			seq++
			events = append(events, store.Event{Seq: seq, Role: "user", Content: u, CreatedAt: now, TokenCount: 20})
			seq++
			events = append(events, store.Event{Seq: seq, Role: "assistant", Content: a, CreatedAt: now, TokenCount: 10})
		}
		if err := harness.st.SaveCommitWorkspace(ws.ID, sid, store.Commit{Events: events}); err != nil {
			t.Fatalf("save finished session %s: %v", sid, err)
		}
	}

	// 4. Dream 运行前发起一次主会话回合，记录主会话前缀签名（system + tools）
	if err := harness.components.Conversation.Submission.Submit(ctx, "请回复好"); err != nil {
		t.Fatalf("pre-dream submit: %v", err)
	}
	if err := harness.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("pre-dream idle: %v", err)
	}
	preReqs := provider.recordedChat()
	if len(preReqs) == 0 {
		t.Fatal("expected at least 1 chat request before dream")
	}
	prePrefixSig := extractRequestPrefixSignature(t, preReqs[0])

	projectBase := filepath.Join(projectRoot, ".seelex")
	mdPath := storememory.MarkdownPath(projectBase, storememory.ScopeProject)
	if _, err := os.Stat(mdPath); !os.IsNotExist(err) {
		t.Fatalf("MEMORY.md should not exist before dream, err=%v", err)
	}

	// 5. /dream --dry-run 不落盘
	if err := harness.components.Conversation.Submission.Submit(ctx, "/dream --dry-run"); err != nil {
		t.Fatalf("/dream --dry-run submit: %v", err)
	}
	if _, err := os.Stat(mdPath); !os.IsNotExist(err) {
		t.Fatalf("MEMORY.md must not be created during --dry-run")
	}
	dryNotice := latestNoticeText(t, harness)
	if !strings.Contains(dryNotice, "dry-run") {
		t.Fatalf("expected dry-run notice, got:\n%s", dryNotice)
	}

	// 6. 执行 /dream，验证 MEMORY.md 产出与 Inbox 分区
	if err := harness.components.Conversation.Submission.Submit(ctx, "/dream"); err != nil {
		t.Fatalf("/dream submit: %v", err)
	}
	if provider.dreamCalls() == 0 {
		t.Fatalf("expected QuickChat to be called at least once during /dream; notices:\n%s", latestNoticeText(t, harness))
	}
	mdBytesAfterDream, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read MEMORY.md after /dream: %v", err)
	}
	mdText := string(mdBytesAfterDream)
	if !strings.Contains(mdText, "go-test-cache-gotcha") {
		t.Fatalf("MEMORY.md missing observed entry:\n%s", mdText)
	}
	if !strings.Contains(mdText, "## 待确认（Dream 推断，未生效）") || !strings.Contains(mdText, "prefer-short-summaries") {
		t.Fatalf("MEMORY.md missing Inbox section or inferred entry:\n%s", mdText)
	}

	dreamNotice := latestNoticeText(t, harness)
	idRe := regexp.MustCompile(`dream-\d{8}-\d{6}`)
	dreamID := idRe.FindString(dreamNotice)
	if dreamID == "" {
		t.Fatalf("could not find dream_id in notice:\n%s", dreamNotice)
	}

	// 7. 重跑 /dream 验证同窗口幂等（0 新增，不重复调 QuickChat）
	callsBeforeRerun := provider.dreamCalls()
	if err := harness.components.Conversation.Submission.Submit(ctx, "/dream"); err != nil {
		t.Fatalf("rerun /dream submit: %v", err)
	}
	if provider.dreamCalls() != callsBeforeRerun {
		t.Fatalf("idempotent rerun should not call QuickChat again: before=%d after=%d", callsBeforeRerun, provider.dreamCalls())
	}
	rerunNotice := latestNoticeText(t, harness)
	if !strings.Contains(rerunNotice, "window_already_processed") {
		t.Fatalf("expected window_already_processed in rerun notice, got:\n%s", rerunNotice)
	}

	// 8. /dream status 观测门禁与最近报告
	if err := harness.components.Conversation.Submission.Submit(ctx, "/dream status"); err != nil {
		t.Fatalf("/dream status submit: %v", err)
	}
	statusNotice := latestNoticeText(t, harness)
	if !strings.Contains(statusNotice, dreamID) {
		t.Fatalf("/dream status notice should list recent run %s, got:\n%s", dreamID, statusNotice)
	}

	// 9. /dream rollback <dream_id> 验证 MEMORY.md 逐字节复原
	if err := harness.components.Conversation.Submission.Submit(ctx, "/dream rollback "+dreamID); err != nil {
		t.Fatalf("/dream rollback submit: %v", err)
	}
	mdAfterRollback, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read MEMORY.md after rollback: %v", err)
	}
	emptyRender := storememory.Render(storememory.ScopeProject, nil)
	if string(mdAfterRollback) != emptyRender {
		t.Fatalf("MEMORY.md after rollback does not match pre-dream empty render.\ngot:\n%s\nwant:\n%s", string(mdAfterRollback), emptyRender)
	}

	// 10. Dream 运行后再次发起主会话回合，验证主会话 prefix_key（system + tools 前缀）零变化
	if err := harness.components.Conversation.Submission.Submit(ctx, "请再回复好"); err != nil {
		t.Fatalf("post-dream submit: %v", err)
	}
	if err := harness.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("post-dream idle: %v", err)
	}
	postReqs := provider.recordedChat()
	if len(postReqs) <= len(preReqs) {
		t.Fatal("expected post-dream chat request")
	}
	postPrefixSig := extractRequestPrefixSignature(t, postReqs[len(postReqs)-1])
	if postPrefixSig != prePrefixSig {
		t.Fatalf("main session prefix changed after dream! pre=%s post=%s", prePrefixSig, postPrefixSig)
	}
}
