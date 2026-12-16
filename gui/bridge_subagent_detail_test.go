package gui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type stubSubagentDetailConversation struct {
	viewRef dto.ConversationSessionRef
	viewReq dto.ConversationViewRequest
	page    dto.SessionRecordPage
	err     error
	calls   int
}

func (s *stubSubagentDetailConversation) View(_ context.Context, ref dto.ConversationSessionRef, req dto.ConversationViewRequest) (dto.SessionRecordPage, error) {
	s.calls++
	s.viewRef = ref
	s.viewReq = req
	return s.page, s.err
}

func (s *stubSubagentDetailConversation) Chat(context.Context, dto.ConversationSessionRef, dto.ConversationChatRequest) (dto.ChatReceipt, error) {
	return dto.ChatReceipt{}, nil
}

func (s *stubSubagentDetailConversation) Recover(context.Context, dto.ConversationSessionRef) (dto.SessionRecovery, error) {
	return dto.SessionRecovery{}, nil
}

// TestBridgeSubagentDetailElapsedFromRecordTimes 钉住耗时路线 A：契约里的子会话摘要
// 没有 started_at/finished_at（唯一时间格 UpdatedAt 是「最后一次更新」），所以耗时
// 由桥侧用会话记录的 `At` 现算，跨度为 max(At) − min(At)，格式化复用
// formatAsyncDuration（90s → "1m30s"，不另写第二份格式）。
func TestBridgeSubagentDetailElapsedFromRecordTimes(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	conv := &stubSubagentDetailConversation{
		page: dto.SessionRecordPage{
			SessionID: "child-sess-e1",
			Status:    "completed",
			Records: []dto.ConversationRecord{
				{ID: "r-1", Kind: dto.ConversationRecordUser, Role: "user", Content: "开始", At: now},
				{ID: "r-2", Kind: dto.ConversationRecordAssistant, Role: "assistant", Content: "完成", At: now.Add(90 * time.Second)},
			},
		},
	}
	bridge := &Bridge{
		ctx:  context.Background(),
		deps: Dependencies{Subagents: newUnwiredSubagentInspector(), Conversation: conv},
	}

	detail, err := bridge.SubagentSessionDetail("child-sess-e1", "parent-sess-1")
	if err != nil {
		t.Fatalf("SubagentSessionDetail fallback failed: %v", err)
	}
	if detail.Elapsed != "1m30s" {
		t.Fatalf("detail.Elapsed = %q，期望 1m30s（终态 = max(At) − min(At)）", detail.Elapsed)
	}
}

// TestBridgeSubagentDetailElapsedEmptyWithoutRecordTimes 钉住「量不出来就留空」：
// 没有时刻（或只有一条带时刻的记录）时刻度不成立，`Elapsed` 必须留空让前端如实显示
// 「—」，回 "0s" 是把「没有数据」说成一个具体数值。
func TestBridgeSubagentDetailElapsedEmptyWithoutRecordTimes(t *testing.T) {
	t.Parallel()

	unstamped := &stubSubagentDetailConversation{
		page: dto.SessionRecordPage{
			SessionID: "child-sess-e2",
			Status:    "completed",
			Records: []dto.ConversationRecord{
				{ID: "m-1", Kind: dto.ConversationRecordUser, Role: "user", Content: "开始"},
				{ID: "m-2", Kind: dto.ConversationRecordAssistant, Role: "assistant", Content: "完成"},
			},
		},
	}
	bridge := &Bridge{
		ctx:  context.Background(),
		deps: Dependencies{Subagents: newUnwiredSubagentInspector(), Conversation: unstamped},
	}
	detail, err := bridge.SubagentSessionDetail("child-sess-e2", "parent-sess-1")
	if err != nil {
		t.Fatalf("SubagentSessionDetail fallback failed: %v", err)
	}
	if detail.Elapsed != "" {
		t.Fatalf("detail.Elapsed = %q，记录没有时刻时必须留空（不许回 0s）", detail.Elapsed)
	}

	// 只有一条带时刻的记录：量不出跨度，同样留空。
	single := &stubSubagentDetailConversation{
		page: dto.SessionRecordPage{
			SessionID: "child-sess-e3",
			Status:    "running",
			Records: []dto.ConversationRecord{
				{ID: "m-1", Kind: dto.ConversationRecordUser, Role: "user", Content: "开始",
					At: time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)},
			},
		},
	}
	singleBridge := &Bridge{
		ctx:  context.Background(),
		deps: Dependencies{Subagents: newUnwiredSubagentInspector(), Conversation: single},
	}
	singleDetail, err := singleBridge.SubagentSessionDetail("child-sess-e3", "parent-sess-1")
	if err != nil {
		t.Fatalf("SubagentSessionDetail fallback failed: %v", err)
	}
	if singleDetail.Elapsed != "" {
		t.Fatalf("detail.Elapsed = %q，只有一条带时刻的记录时必须留空", singleDetail.Elapsed)
	}
}

func TestBridgeSubagentSessionDetailFallsBackToConversationInSplitMode(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	conv := &stubSubagentDetailConversation{
		page: dto.SessionRecordPage{
			SessionID: "child-sess-1",
			Status:    "running",
			Records: []dto.ConversationRecord{
				{
					ID:      "r-1",
					Kind:    dto.ConversationRecordUser,
					Role:    "user",
					Content: "调研模块 A",
					At:      now,
				},
				{
					ID:        "r-2:reasoning",
					Kind:      dto.ConversationRecordReasoning,
					Role:      "assistant",
					Reasoning: "先读目录",
					At:        now.Add(time.Second),
				},
				{
					ID:      "r-2",
					Kind:    dto.ConversationRecordAssistant,
					Role:    "assistant",
					Content: "已完成初步调研",
					At:      now.Add(2 * time.Second),
				},
				{
					ID:         "r-3:call",
					Kind:       dto.ConversationRecordToolCall,
					Role:       "assistant",
					ToolName:   "read_file",
					ToolCallID: "tc-1",
					Content:    `{"path":"README.md"}`,
					Status:     dto.ToolEventSuccess.String(),
					At:         now.Add(3 * time.Second),
				},
				{
					ID:         "r-3:result",
					Kind:       dto.ConversationRecordToolResult,
					Role:       "tool",
					ToolName:   "read_file",
					ToolCallID: "tc-1",
					Content:    "file content",
					Status:     dto.ToolEventSuccess.String(),
					At:         now.Add(4 * time.Second),
				},
			},
		},
	}

	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
		},
	}

	detail, err := bridge.SubagentSessionDetail("child-sess-1", "parent-sess-1")
	if err != nil {
		t.Fatalf("SubagentSessionDetail fallback failed: %v", err)
	}
	if detail == nil {
		t.Fatal("SubagentSessionDetail returned nil detail")
	}
	if conv.calls != 1 {
		t.Fatalf("Conversation.View calls = %d, want 1", conv.calls)
	}
	if conv.viewRef.Kind != dto.ConversationMain || conv.viewRef.SessionID != "child-sess-1" {
		t.Fatalf("Conversation.View ref = %+v, want kind=main session_id=child-sess-1", conv.viewRef)
	}
	if conv.viewReq.Offset != 0 || conv.viewReq.Limit != 200 {
		t.Fatalf("Conversation.View req = %+v, want offset=0 limit=200", conv.viewReq)
	}
	if detail.SessionID != "child-sess-1" {
		t.Fatalf("detail.SessionID = %q, want child-sess-1", detail.SessionID)
	}
	if !detail.Running || detail.Status != protocol.NodeRunning {
		t.Fatalf("detail running/status = (%v, %q), want (true, running)", detail.Running, detail.Status)
	}
	if len(detail.Conversation) < 3 {
		t.Fatalf("detail.Conversation len = %d, want >= 3: %+v", len(detail.Conversation), detail.Conversation)
	}
	if detail.Conversation[0].Role != "user" || detail.Conversation[0].Content != "调研模块 A" {
		t.Fatalf("first message = %+v", detail.Conversation[0])
	}
}

func TestBridgeSubagentSessionDetailFallbackUsesSessionIDWhenNodeIDEmpty(t *testing.T) {
	t.Parallel()

	conv := &stubSubagentDetailConversation{
		page: dto.SessionRecordPage{
			SessionID: "child-sess-2",
			Status:    "completed",
			Records: []dto.ConversationRecord{
				{ID: "m-1", Kind: dto.ConversationRecordAssistant, Role: "assistant", Content: "done"},
			},
		},
	}
	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
		},
	}

	detail, err := bridge.SubagentSessionDetail("", "child-sess-2")
	if err != nil {
		t.Fatalf("SubagentSessionDetail failed: %v", err)
	}
	if conv.viewRef.SessionID != "child-sess-2" {
		t.Fatalf("Conversation.View ref.SessionID = %q, want child-sess-2", conv.viewRef.SessionID)
	}
	if detail.Running || detail.Status != protocol.NodeCompleted {
		t.Fatalf("detail running/status = (%v, %q), want (false, completed)", detail.Running, detail.Status)
	}
}

func TestBridgeSubagentSessionDetailReturnsErrorWhenBothFail(t *testing.T) {
	t.Parallel()

	conv := &stubSubagentDetailConversation{
		err: errors.New("session not found"),
	}
	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
		},
	}

	_, err := bridge.SubagentSessionDetail("missing-child", "parent-sess-1")
	if err == nil {
		t.Fatal("expected error when both Subagents and Conversation fail")
	}
	if conv.calls != 1 || conv.viewRef.SessionID != "missing-child" {
		t.Fatalf("should only attempt child nodeID, not parent sessionID: calls=%d ref=%+v", conv.calls, conv.viewRef)
	}
}

type stubSubagentDetailViewSnapshot struct {
	snapshot protocol.Snapshot
	err      error
}

func (s *stubSubagentDetailViewSnapshot) Snapshot(context.Context) (protocol.Snapshot, error) {
	return s.snapshot, s.err
}

func TestBridgeSubagentSessionDetailProjectsAsyncWorkItemAndLiveLogTail(t *testing.T) {
	t.Parallel()

	logPath := filepath.Join(t.TempDir(), "gotest.log")
	prefix := strings.Repeat("old line\n", 2500) // > 16 KiB to verify windowed tail
	tailText := "PASS\nok  \tgithub.com/RedHuang-0622/seelex/gui\t1.23s\n"
	content := prefix + tailText
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp log: %v", err)
	}

	startedAt := time.Now().Add(-5 * time.Second)
	conv := &stubSubagentDetailConversation{err: errors.New("should not query conversation for async job")}
	snap := &stubSubagentDetailViewSnapshot{
		snapshot: protocol.Snapshot{
			Runtime: protocol.RuntimeState{
				WorkTable: []protocol.WorkItem{
					{
						ID:          "async:bt-1",
						SourceID:    "async:bt-1",
						Kind:        "task",
						Phase:       "task",
						Task:        "运行全仓测试",
						Description: "后台命令: go test ./...（handle=bt-1）",
						Status:      "running",
						Attachments: []string{logPath},
						StartedAt:   startedAt,
						Elapsed:     "1ms",
						Trace: []protocol.WorkTracePoint{
							{
								At:        startedAt,
								Status:    "running",
								Operation: "async_probe",
								Evidence:  "running · 输出 0B",
							},
						},
					},
				},
			},
		},
	}

	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
			ViewSnapshot: snap,
		},
	}

	detail, err := bridge.SubagentSessionDetail("async:bt-1", "parent-sess-1")
	if err != nil {
		t.Fatalf("SubagentSessionDetail(async:bt-1) failed: %v", err)
	}
	if conv.calls != 0 {
		t.Fatalf("async job detail must not call Conversation.View, got %d calls", conv.calls)
	}
	if detail == nil || detail.Async == nil {
		t.Fatalf("expected non-nil detail.Async, got %+v", detail)
	}
	if !detail.Async.Found {
		t.Fatalf("expected detail.Async.Found=true, got %+v", detail.Async)
	}
	if detail.Async.Handle != "bt-1" {
		t.Fatalf("handle = %q, want bt-1", detail.Async.Handle)
	}
	if detail.Async.State != "running" || !detail.Running || detail.Status != protocol.NodeRunning {
		t.Fatalf("state/running/status = (%q, %v, %q), want (running, true, running)", detail.Async.State, detail.Running, detail.Status)
	}
	if detail.Async.Command != "go test ./..." {
		t.Fatalf("command = %q, want %q", detail.Async.Command, "go test ./...")
	}
	if detail.Async.LogPath != logPath {
		t.Fatalf("log_path = %q, want %q", detail.Async.LogPath, logPath)
	}
	if detail.Async.LogBytes != int64(len(content)) {
		t.Fatalf("log_bytes = %d, want %d", detail.Async.LogBytes, len(content))
	}
	if !detail.Async.OutputWindowed {
		t.Fatalf("expected OutputWindowed=true for >16KiB log")
	}
	if !strings.Contains(detail.Async.Output, "ok  \tgithub.com/RedHuang-0622/seelex/gui") {
		t.Fatalf("output tail missing expected suffix: %q", detail.Async.Output)
	}
	if detail.Elapsed == "" || detail.Elapsed == "1ms" {
		t.Fatalf("expected live recomputed elapsed (>1ms), got %q", detail.Elapsed)
	}
	if len(detail.Trace) != 1 || detail.Trace[0].Operation != "async_probe" {
		t.Fatalf("trace = %+v, want 1 async_probe point", detail.Trace)
	}
}

func TestBridgeSubagentSessionDetailReturnsNotFoundAsyncDetailWhenEvicted(t *testing.T) {
	t.Parallel()

	conv := &stubSubagentDetailConversation{err: errors.New("should not query conversation for async job")}
	snap := &stubSubagentDetailViewSnapshot{snapshot: protocol.Snapshot{}}
	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
			ViewSnapshot: snap,
		},
	}

	detail, err := bridge.SubagentSessionDetail("async:bt-99", "parent-sess-1")
	if err != nil {
		t.Fatalf("evicted async job should return Found=false without error, got err: %v", err)
	}
	if conv.calls != 0 {
		t.Fatalf("async job detail must not call Conversation.View, got %d calls", conv.calls)
	}
	if detail == nil || detail.Async == nil || detail.Async.Found || detail.Async.Handle != "bt-99" {
		t.Fatalf("expected Async{Handle: bt-99, Found: false}, got %+v", detail)
	}
}
