package dotchat

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// dotchat_test.go —— D6 三阶白盒漏斗判据（S12）：
//   一阶（主观摘要+热脏池定位候选）→ 二阶（确定性 grep 取证带 QuoteRef）→
//   三阶（词法未命中 → 服务端只读总结，原文零回灌）。
//   零注入门禁在本包的结构性事实：摘要只从工具结果出去，注册面没有任何
//   system prompt 写入口（见 sessiondapp 的宿主级断言）。

// stubTranscripts 是 TranscriptReader 的桩。
type stubTranscripts map[string][]TranscriptRow

func (s stubTranscripts) Rows(sessionID string) ([]TranscriptRow, error) {
	rows, ok := s[sessionID]
	if !ok {
		return nil, fmt.Errorf("会话 %q 不存在", sessionID)
	}
	return rows, nil
}

// stubSummarizer 记录收到的正文（断言原文不回灌 = 只有摘要去管家）。
type stubSummarizer struct {
	questions   []string
	transcripts []string
	reply       string
}

func (s *stubSummarizer) SummarizeChat(_ context.Context, question, transcript string) (string, error) {
	s.questions = append(s.questions, question)
	s.transcripts = append(s.transcripts, transcript)
	return s.reply, nil
}

func TestCrossChatSubjectiveDigestLRUGrepSubagentZeroPromptLeak(t *testing.T) {
	dataRoot := t.TempDir()
	ownership := storedot.New()
	// 当前管家 dot-me 对两个其它会话的所有权：cs-dm（已巩固摘要，命中）与
	// cs-hot（未巩固热脏，TTL 内）。
	if err := ownership.AppendOwnership(dataRoot, storedot.Ownership{
		DotID: "dot-me", SessionID: "cs-dm", Role: storedot.RoleOwner,
		SubjectiveDreamDigest: "私聊敲定登录超时=30分钟，token 刷新口径待定",
		DigestContentHash:     "old-hash", LastTouchedAt: time.Now().UTC().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("登记所有权: %v", err)
	}
	if err := ownership.AppendOwnership(dataRoot, storedot.Ownership{
		DotID: "dot-me", SessionID: "cs-hot", Role: storedot.RoleOwner,
		LastTouchedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("登记热会话: %v", err)
	}
	transcripts := stubTranscripts{
		"cs-dm": {
			{Seq: 1, Role: "user", Sender: "Alice", Text: "登录超时就定 30 分钟吧"},
			{Seq: 2, Role: "assistant", Sender: "atlas", Text: "好的，30 分钟，token 刷新细节明天定"},
		},
		"cs-hot": {
			{Seq: 1, Role: "user", Sender: "Bob", Text: "导出慢是分页没加索引"},
		},
	}
	summarizer := &stubSummarizer{reply: "结论：登录超时 30 分钟；刷新口径悬而未决。"}
	deps := Deps{
		Ownership: ownership, DataRoot: dataRoot,
		Transcripts: transcripts, Summarizer: summarizer,
		ContentHash: func(sessionID string) (string, uint64, bool) {
			// 所有会话的当前指纹都与旧摘要 hash 不同（cs-dm 已脏但摘要词命中仍在）。
			return "head-" + sessionID, 9, true
		},
	}
	ctx := toolmemory.WithDotConversation(context.Background(), "dot-me")

	// 一阶：主观摘要命中 cs-dm；热脏池附带 cs-hot。
	lookup := newLookupCall(t, deps)
	raw, err := lookup(ctx, `{"topic_keywords":["登录超时"],"exclude_sessions":["cs-current"]}`)
	if err != nil {
		t.Fatalf("一阶检索: %v", err)
	}
	if !strings.Contains(raw, "cs-dm") || !strings.Contains(raw, "30分钟") {
		t.Fatalf("一阶应命中主观摘要：%s", raw)
	}
	if !strings.Contains(raw, "cs-hot") {
		t.Fatalf("一阶应附带热脏候选：%s", raw)
	}

	// 二阶：确定性 grep 命中原文 + QuoteRef。
	grep := newGrepCall(t, deps)
	raw, err = grep(ctx, `{"session_ids":["cs-dm"],"pattern":"30 分钟","context_lines":1}`)
	if err != nil {
		t.Fatalf("二阶检索: %v", err)
	}
	if !strings.Contains(raw, `"source_session_id":"cs-dm"`) || !strings.Contains(raw, "e1") {
		t.Fatalf("二阶应返回 QuoteRef 锚点：%s", raw)
	}

	// 三阶：口语词 grep 未命中 → inspect 服务端总结，原文进总结面但不回灌管家。
	raw, err = grep(ctx, `{"session_ids":["cs-dm"],"pattern":"会话登录时长怎么定"}`)
	if err != nil {
		t.Fatalf("三阶前置 grep: %v", err)
	}
	if !strings.Contains(raw, `"count":0`) {
		t.Fatalf("口语词应零命中：%s", raw)
	}
	inspect := newInspectCall(t, deps)
	raw, err = inspect(ctx, `{"session_id":"cs-dm","question":"登录时长与刷新口径定了什么？"}`)
	if err != nil {
		t.Fatalf("三阶检索: %v", err)
	}
	if !strings.Contains(raw, "登录超时 30 分钟") || !strings.Contains(raw, `"quote"`) {
		t.Fatalf("三阶应只回灌结论+锚点：%s", raw)
	}
	// 零回灌断言：总结面拿到了原文；工具结果里不含原文全文（只有摘要与短锚点）。
	if len(summarizer.transcripts) != 1 || !strings.Contains(summarizer.transcripts[0], "token 刷新细节明天定") {
		t.Fatalf("总结面应拿到原文（服务端完成）：%+v", summarizer.transcripts)
	}
	if strings.Contains(raw, "token 刷新细节明天定") {
		t.Fatal("原文全文不得回灌管家上下文（零污染门禁）")
	}
}

// TestDotChatRejectsCrossDotAndBadArgs —— 词表与判据边界。
func TestDotChatRejectsCrossDotAndBadArgs(t *testing.T) {
	deps := Deps{Transcripts: stubTranscripts{}, Summarizer: &stubSummarizer{}}
	plainCtx := context.Background()
	lookup := newLookupCall(t, deps)
	if _, err := lookup(plainCtx, `{"topic_keywords":["x"]}`); err == nil {
		t.Fatal("无 Dot 对话标记的 ctx 应拒绝（跨会话检索只服务管家）")
	}
	grep := newGrepCall(t, deps)
	if _, err := grep(toolmemory.WithDotConversation(plainCtx, "dot-1"), `{"session_ids":["a"],"pattern":""}`); err == nil {
		t.Fatal("空 pattern 应显式拒绝")
	}
	if _, err := grep(toolmemory.WithDotConversation(plainCtx, "dot-1"), `{"session_ids":[],"pattern":"x"}`); err == nil {
		t.Fatal("空 session_ids 应显式拒绝")
	}
	inspect := newInspectCall(t, deps)
	if _, err := inspect(toolmemory.WithDotConversation(plainCtx, "dot-1"), `{"session_id":"a","question":"q"}`); err == nil {
		t.Fatal("总结面未装配的 inspect 应显式失败（不静默降级成原文回灌）")
	}
}

// newLookupCall / newGrepCall / newInspectCall 把 RegisterTool 的注册面折成
// 可直接调用的函数（测试专用；沿用 sessiond_dot_tools_test 的 stubRuntime 取向）。
type captureRegistrar struct {
	tools map[string]func(context.Context, string) (string, error)
}

func newCaptureRegistrar() *captureRegistrar {
	return &captureRegistrar{tools: map[string]func(context.Context, string) (string, error){}}
}

func (c *captureRegistrar) RegisterTool(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
	c.tools[name] = handler
}

func (c *captureRegistrar) call(t *testing.T, name, args string) func(context.Context, string) (string, error) {
	t.Helper()
	handler, ok := c.tools[name]
	if !ok {
		t.Fatalf("工具 %q 未注册（已注册 %d 个）", name, len(c.tools))
	}
	return handler
}

func newLookupCall(t *testing.T, deps Deps) func(context.Context, string) (string, error) {
	t.Helper()
	reg := newCaptureRegistrar()
	RegisterTools(reg, deps)
	return reg.call(t, "dot_session_digest_lookup", "")
}

func newGrepCall(t *testing.T, deps Deps) func(context.Context, string) (string, error) {
	t.Helper()
	reg := newCaptureRegistrar()
	RegisterTools(reg, deps)
	return reg.call(t, "dot_chat_grep", "")
}

func newInspectCall(t *testing.T, deps Deps) func(context.Context, string) (string, error) {
	t.Helper()
	reg := newCaptureRegistrar()
	RegisterTools(reg, deps)
	return reg.call(t, "dot_chat_inspect", "")
}
