package gui

// driver_deps_test.go —— split 形态 GUI 装配器的**进程内**判据（不起板、不开窗口）。
//
// 真进程级的判据在 `gui/driver_deps_live_test.go`（真 hub + 真 sessiond，`package gui_test`）。
// 本文件钉的是三件在假端口上就能说清的事：
//
//  1. **接上的格真的把端口用起来**（提交发到 `turn.on`、列表折出目录、快照带会话身份）；
//  2. **没接的格每一格都回得出"缺哪个端口 / 对应板上哪条 RPC"**（`*UnwiredError`），
//     而不是空列表或零值；
//  3. 没有 error 通道的那六格不静默（`noteUnwiredOnce` 记录了原因）。

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// —— 假端口：只声明自己那一格的方法，签名一旦漂开就编译失败 ——

type stubReads struct {
	snapshot    port.Snapshot
	snapshotErr error
	history     port.HistoryPage
	// limit 与 sessionID 记下来：判据要证明"驱动问的是哪个会话、用没用板子的窗口口径"。
	snapshotSession string
	snapshotLimit   int
	historyBefore   uint64
}

func (s *stubReads) Snapshot(_ context.Context, sessionID string, limit int) (port.Snapshot, error) {
	s.snapshotSession = sessionID
	s.snapshotLimit = limit
	return s.snapshot, s.snapshotErr
}

func (s *stubReads) History(_ context.Context, sessionID string, beforeSeq uint64, limit int) (port.HistoryPage, error) {
	s.historyBefore = beforeSeq
	page := s.history
	page.SessionID = sessionID
	return page, nil
}

type stubCatalog struct {
	summaries []port.SessionSummary
	err       error
}

func (s *stubCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return s.summaries, s.err
}

type stubTurns struct {
	started   []port.TurnRequest
	stopped   []port.StopRequest
	accepted  bool
	startErr  error
	stopErr   error
	stopReply bool
}

func (s *stubTurns) StartTurn(_ context.Context, request port.TurnRequest) (port.TurnReceipt, error) {
	s.started = append(s.started, request)
	return port.TurnReceipt{Accepted: s.accepted}, s.startErr
}

func (s *stubTurns) StopTurn(_ context.Context, request port.StopRequest) (port.StopReceipt, error) {
	s.stopped = append(s.stopped, request)
	return port.StopReceipt{Accepted: s.stopReply}, s.stopErr
}

type stubAnswers struct{ requests []port.AnswerRequest }

func (s *stubAnswers) AnswerInteraction(_ context.Context, request port.AnswerRequest) (port.AnswerReceipt, error) {
	s.requests = append(s.requests, request)
	return port.AnswerReceipt{Accepted: true, InteractionID: request.InteractionID}, nil
}

type stubConversation struct {
	refs    []dto.ConversationSessionRef
	chats   []dto.ConversationChatRequest
	receipt dto.ChatReceipt
	chatErr error
}

func (s *stubConversation) View(context.Context, dto.ConversationSessionRef, dto.ConversationViewRequest) (dto.SessionRecordPage, error) {
	return dto.SessionRecordPage{}, nil
}

func (s *stubConversation) Chat(_ context.Context, ref dto.ConversationSessionRef, request dto.ConversationChatRequest) (dto.ChatReceipt, error) {
	s.refs = append(s.refs, ref)
	s.chats = append(s.chats, request)
	return s.receipt, s.chatErr
}

func (s *stubConversation) Recover(context.Context, dto.ConversationSessionRef) (dto.SessionRecovery, error) {
	return dto.SessionRecovery{}, nil
}

type stubObservations struct {
	options []port.ObservationOptions
}

func (s *stubObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	s.options = append(s.options, options)
	return make(chan port.Push), nil
}

func (s *stubObservations) Ack(context.Context, map[string]uint64) error { return nil }

type stubLifecycle struct {
	created   []port.CreateSessionRequest
	calls     []string
	resumed   []string
	pinned    []bool
	createErr error
	resumeErr error
}

func (s *stubLifecycle) CreateSession(_ context.Context, request port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	s.created = append(s.created, request)
	s.calls = append(s.calls, "create:"+request.SessionID)
	return port.CreateSessionReceipt{Created: true}, s.createErr
}

func (s *stubLifecycle) ResumeSession(_ context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	s.resumed = append(s.resumed, sessionID)
	s.calls = append(s.calls, "resume:"+sessionID)
	return port.ResumeSessionReceipt{SessionID: sessionID, State: "active"}, s.resumeErr
}

func (s *stubLifecycle) EvictSession(context.Context, string) (port.EvictSessionReceipt, error) {
	return port.EvictSessionReceipt{}, nil
}

func (s *stubLifecycle) SetSessionPinned(_ context.Context, sessionID string, pinned bool) (port.PinReceipt, error) {
	s.pinned = append(s.pinned, pinned)
	return port.PinReceipt{Pinned: pinned}, nil
}

// testDependencies 把装配器接在一组假端口上（每格真调一次就会留下痕迹）。
func testDependencies(t *testing.T, reads *stubReads, catalog *stubCatalog, turns *stubTurns,
	answers *stubAnswers, lifecycle *stubLifecycle, initialSession string) Dependencies {
	t.Helper()
	reports := &reportRecorder{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:   catalog,
		Reads:     reads,
		Lifecycle: lifecycle,
		Turns:     turns,
		Answers:   answers,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: initialSession, Report: reports.record})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出驱动侧视图状态（视图会话是前端本地状态，必须由它持有）")
	}
	return deps
}

func testDependenciesWithObservations(t *testing.T, observations port.Observations, driverID string) Dependencies {
	t.Helper()
	deps, view := DriverDependencies(DriverPortSet{
		Reads:        &stubReads{},
		Lifecycle:    &stubLifecycle{},
		Catalog:      &stubCatalog{},
		Turns:        &stubTurns{},
		Answers:      &stubAnswers{},
		Observations: observations,
	}, DriverOptions{DriverID: driverID})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出驱动侧视图状态")
	}
	return deps
}

type reportRecorder struct{ messages []string }

func (r *reportRecorder) record(message string) { r.messages = append(r.messages, message) }

// ── 1) 接上的格：端口真被用起来 ─────────────────────────────────────────────

func TestDriverDependenciesWiresCatalogAndSnapshot(t *testing.T) {
	richView, err := json.Marshal(protocol.Snapshot{
		ProtocolVersion: protocol.ProtocolVersion,
		Revision:        9,
		Session: protocol.SessionState{
			ID: "sess-1",
		},
		Conversation: []protocol.Message{
			{ID: "msg-1", Role: "user", Content: "你好", EventSeq: 1},
			{
				ID: "msg-2", Role: "assistant", Content: "先读文件", EventSeq: 2,
				ReasoningContent: "需要确认内容",
				Tool: &protocol.ToolCall{
					ID: "call-1", Name: "read_file", Arguments: `{"path":"README.md"}`,
					Result: "content", Status: dto.ToolEventSuccess,
				},
			},
		},
		Chat: protocol.ChatState{Running: true, RequestID: "turn-1"},
		Task: &protocol.TaskState{RequestID: "turn-1", Status: protocol.TurnProgressing},
		Runtime: protocol.RuntimeState{
			Model: "rich-model",
		},
		Capabilities: protocol.Capabilities{SessionResume: true, SessionSnapshot: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	reads := &stubReads{snapshot: port.Snapshot{
		SessionID: "sess-1",
		Title:     "板上会话",
		State:     "active",
		Rows: []port.Row{
			{Seq: 1, ID: "msg-1", Role: "user", Content: "你好"},
			{Seq: 2, ID: "msg-2", Role: "assistant", Content: "在的"},
		},
		Window: port.Window{Limit: 200, WindowSize: 200, HasMore: true, NextBeforeSeq: 2},
		View:   richView,
	}}
	catalog := &stubCatalog{summaries: []port.SessionSummary{
		{SessionID: "sess-1", Title: "板上会话", State: "active"},
		{SessionID: "sess-2", Title: "另一条"},
	}}
	deps := testDependencies(t, reads, catalog, &stubTurns{}, &stubAnswers{}, &stubLifecycle{}, "sess-1")
	ctx := context.Background()

	sessions := deps.SessionCatalog.ListSessions(ctx)
	if len(sessions) != 2 || sessions[0].ID != "sess-1" || sessions[0].Name != "板上会话" {
		t.Fatalf("session.list 没折成目录行：%+v", sessions)
	}

	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("ViewSnapshot.Snapshot: %v", err)
	}
	if reads.snapshotSession != "sess-1" {
		t.Fatalf("快照问的是 %q，期望视图会话 sess-1", reads.snapshotSession)
	}
	if snapshot.Session.ID != "sess-1" || snapshot.Session.Name != "板上会话" {
		t.Fatalf("投影丢了会话身份：%+v", snapshot.Session)
	}
	if len(snapshot.Conversation) != 2 || snapshot.Conversation[1].Content != "先读文件" {
		t.Fatalf("投影丢了对话行：%+v", snapshot.Conversation)
	}
	if snapshot.Conversation[1].Tool == nil || snapshot.Conversation[1].Tool.ID != "call-1" ||
		snapshot.Conversation[1].ReasoningContent == "" {
		t.Fatalf("sessiond 的富工具行/思考投影被板侧行覆盖：%+v", snapshot.Conversation[1])
	}
	if len(snapshot.Sessions) != 2 || snapshot.Sessions[0].ID != "sess-1" {
		t.Fatalf("GUI 初始快照丢了 session.list 目录，左侧会话列表会显示 0：%+v", snapshot.Sessions)
	}
	if !snapshot.HasMoreHistory || snapshot.ConversationWindow != 200 {
		t.Fatalf("窗口事实没进投影：has_more=%v window=%d", snapshot.HasMoreHistory, snapshot.ConversationWindow)
	}
	if !snapshot.Capabilities.SessionResume {
		t.Fatalf("split GUI 已装配 session.resume，却把 capabilities.session_resume 留成 false：历史会话会被前端直接拒绝恢复")
	}
	if snapshot.Runtime.Model != "rich-model" || !snapshot.Chat.Running ||
		snapshot.Task == nil || snapshot.Task.RequestID != "turn-1" {
		t.Fatalf("sessiond 的会话运行原件没有穿过板上读面：runtime=%+v chat=%+v task=%+v",
			snapshot.Runtime, snapshot.Chat, snapshot.Task)
	}
}

// TestDriverSnapshotWithoutViewSessionIsAnError：生命周期端口未装配时，启动
// 兜底进不了草稿（Draft.Begin 报 Unwired），视图保持为空——此时快照必须报错
// 并点名缺什么，而不是返回"这个会话什么都没有"的空快照。（端口已装配时启动
// 会自动进入新草稿，见 TestDriverSnapshotStartsDraftSessionWhenViewStartsEmpty。）
func TestDriverSnapshotWithoutViewSessionIsAnError(t *testing.T) {
	reads := &stubReads{snapshot: port.Snapshot{SessionID: "sess-1"}}
	reports := &reportRecorder{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: reads,
		Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui", Report: reports.record})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出驱动侧视图状态")
	}

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err == nil {
		t.Fatalf("没有视图会话却返回了快照（%+v）：空快照会让界面显示\"这个会话什么都没有\"", snapshot)
	}
	if !strings.Contains(err.Error(), "视图会话") {
		t.Fatalf("错误文案没说清缺什么：%v", err)
	}
	if reads.snapshotSession != "" {
		t.Fatalf("没有视图会话时不该向板子发读请求（发了用的是什么会话？）")
	}
	if len(reports.messages) == 0 {
		t.Fatalf("草稿入口未接上（缺 SessionLifecycle）却没有任何上报：启动进不了新会话这件事不能静默")
	}
}

func TestMergeProjectedConversationNeverAppendsUnmatchedRichRows(t *testing.T) {
	pageRows := []protocol.Message{
		{ID: "u1", Role: "user", Content: "问题", EventSeq: 1},
		{ID: "t1", Role: "tool", EventSeq: 2},
		{ID: "a1", Role: "assistant", Content: "回答", EventSeq: 3},
	}
	richRows := []protocol.Message{
		{ID: "u1", Role: "user", Content: "问题", EventSeq: 1},
		{ID: "temp-a", Role: "assistant", Content: "回答", EventSeq: 0},
		{ID: "a1", Role: "assistant", Content: "回答", EventSeq: 3},
	}
	merged := mergeProjectedConversation(pageRows, richRows)
	if got := []string{merged[0].ID, merged[1].ID, merged[2].ID}; len(merged) != 3 ||
		got[0] != "u1" || got[1] != "t1" || got[2] != "a1" {
		t.Fatalf("merged order = %v, want hub order [u1 t1 a1]; raw=%+v", got, merged)
	}
}

func TestMergeProjectedConversationDoesNotReplaceDifferentMessageIDBySeq(t *testing.T) {
	pageRows := []protocol.Message{
		{ID: "message-2", Role: "user", Content: "真实问题", EventSeq: 2},
		{ID: "message-3", Role: "assistant", Content: "真实回答", EventSeq: 3},
	}
	richRows := []protocol.Message{
		{ID: "message-1", Role: "user", Content: "真实问题", EventSeq: 2},
		{ID: "message-2", Role: "assistant", Content: "真实回答", EventSeq: 2},
	}
	merged := mergeProjectedConversation(pageRows, richRows)
	if len(merged) != 2 || merged[0].ID != "message-2" || merged[0].Role != "user" ||
		merged[1].ID != "message-3" || merged[1].Role != "assistant" {
		t.Fatalf("event/durable ID drift replaced the wrong row: %+v", merged)
	}
}

func TestMergeProjectedConversationKeepsToolSemanticsAcrossDurableIDDrift(t *testing.T) {
	pageRows := []protocol.Message{
		{ID: "message-4", Role: "user", Content: "第二轮", EventSeq: 4},
		{ID: "message-5-0", Role: "assistant", EventSeq: 5},
		{ID: "message-6", Role: "tool", Content: `"2026-11-05 14:04:14"`, EventSeq: 6},
		{ID: "message-7", Role: "assistant", Content: "SECOND-2", EventSeq: 7},
	}
	richRows := []protocol.Message{
		{ID: "message-3", Role: "user", Content: "第二轮", EventSeq: 4},
		{ID: "message-4", Role: "assistant"},
		{
			ID: "message-5", Role: "tool",
			Tool: &protocol.ToolCall{
				ID: "tool-1", Name: "get_time", Arguments: "{}",
				Result: `"2026-11-05 14:04:14"`, Status: dto.ToolEventSuccess,
			},
		},
		{
			ID: "message-6", Role: "tool_result", Content: `"2026-11-05 14:04:14"`,
			Tool: &protocol.ToolCall{
				ID: "tool-1", Name: "get_time",
				Result: `"2026-11-05 14:04:14"`, Status: dto.ToolEventSuccess,
			},
		},
		{ID: "message-7", Role: "assistant", Content: "SECOND-2"},
	}

	merged := mergeProjectedConversation(pageRows, richRows)
	if len(merged) != 4 {
		t.Fatalf("merged rows = %d, want 4: %+v", len(merged), merged)
	}
	if merged[0].Role != "user" || merged[0].ID != "message-4" || merged[0].EventSeq != 4 {
		t.Fatalf("user identity/order lost: %+v", merged[0])
	}
	if merged[1].ID != "message-5-0" || merged[1].EventSeq != 5 ||
		merged[1].Role != "tool" || merged[1].Tool == nil || merged[1].Tool.Name != "get_time" {
		t.Fatalf("tool call lost its rich card or durable identity: %+v", merged[1])
	}
	if merged[2].ID != "message-6" || merged[2].EventSeq != 6 ||
		merged[2].Role != "tool_result" || merged[2].Tool == nil || merged[2].Tool.ID != "tool-1" {
		t.Fatalf("tool result lost its rich card or durable identity: %+v", merged[2])
	}
	if merged[3].ID != "message-7" || merged[3].EventSeq != 7 || merged[3].Content != "SECOND-2" {
		t.Fatalf("assistant tail order/identity lost: %+v", merged[3])
	}
}

// TestMergeProjectedConversationPairsLiveToolRowsAfterAppendIdentityDrift
// reproduces a real switch-back snapshot: durable store rows carry the visible
// order, while the sessiond View carries the tool identity. Once live append
// rows are added, the two projections number messages independently and the
// same durable id can even point at a different role in the rich view. Exact
// content/role alignment must still recover the tool result; falling through to
// the lossy durable row would paint the raw JSON envelope as assistant text.
func TestMergeProjectedConversationPairsLiveToolRowsAfterAppendIdentityDrift(t *testing.T) {
	const (
		doneOne  = `{"done":1,"items":[{"done":true,"text":"first"}],"total":2}`
		doneTwo  = `{"done":2,"items":[{"done":true,"text":"first"},{"done":true,"text":"second"}],"total":2}`
		writeOne = `{"env":"local","execution_surface":"local","path":"src/release_check.py","replacements":1,"status":"ok"}`
	)
	pageRows := []protocol.Message{
		{ID: "message-38", Role: "tool", Content: doneOne, EventSeq: 38},
		{ID: "message-39", Role: "tool", Content: doneTwo, EventSeq: 39},
		{ID: "message-40-0", Role: "assistant", Content: "实现前先固定约束。", EventSeq: 40},
		{ID: "message-41", Role: "tool", Content: writeOne, EventSeq: 41},
		{ID: "message-42-0", Role: "assistant", Content: "现在补测试。", EventSeq: 42},
	}
	richRows := []protocol.Message{
		{ID: "message-37", Role: "tool", Tool: &protocol.ToolCall{
			ID: "call-todo-1", Name: "todo_done", Arguments: `{"item":"first"}`,
			Status: dto.ToolEventSuccess,
		}},
		{ID: "message-38", Role: "tool_result", Content: doneOne, Tool: &protocol.ToolCall{
			ID: "call-todo-1", Name: "todo_done", Result: doneOne, Status: dto.ToolEventSuccess,
		}},
		// The transient assistant placeholder happens to reuse the durable id
		// later assigned to the second todo result.
		{ID: "message-39", Role: "assistant"},
		{ID: "message-40", Role: "tool", Tool: &protocol.ToolCall{
			ID: "call-todo-2", Name: "todo_done", Arguments: `{"item":"second"}`,
			Status: dto.ToolEventSuccess,
		}},
		{ID: "message-41", Role: "tool_result", Content: doneTwo, Tool: &protocol.ToolCall{
			ID: "call-todo-2", Name: "todo_done", Result: doneTwo, Status: dto.ToolEventSuccess,
		}},
		{ID: "message-42", Role: "assistant", Content: "实现前先固定约束。"},
		{ID: "message-43", Role: "tool", Tool: &protocol.ToolCall{
			ID: "call-write-1", Name: "write_file",
			Arguments: `{"path":"src/release_check.py"}`,
			Status:    dto.ToolEventSuccess,
		}},
		{ID: "message-44", Role: "tool_result", Content: writeOne, Tool: &protocol.ToolCall{
			ID: "call-write-1", Name: "write_file", Result: writeOne, Status: dto.ToolEventSuccess,
		}},
		{ID: "message-45", Role: "assistant", Content: "现在补测试。"},
	}

	merged := mergeProjectedConversation(pageRows, richRows)
	if len(merged) != len(pageRows) {
		t.Fatalf("visible durable window length changed: got %d, want %d: %+v", len(merged), len(pageRows), merged)
	}
	wantIDs := []string{"message-38", "message-39", "message-40-0", "message-41", "message-42-0"}
	wantRoles := []string{"tool_result", "tool_result", "assistant", "tool_result", "assistant"}
	wantTools := []string{"todo_done", "todo_done", "", "write_file", ""}
	for index := range pageRows {
		if merged[index].ID != wantIDs[index] || merged[index].Role != wantRoles[index] {
			t.Fatalf("row %d identity/semantics = {id:%q role:%q content:%q}, want {id:%q role:%q}",
				index, merged[index].ID, merged[index].Role, merged[index].Content, wantIDs[index], wantRoles[index])
		}
		toolName := ""
		if merged[index].Tool != nil {
			toolName = merged[index].Tool.Name
		}
		if toolName != wantTools[index] {
			t.Fatalf("row %d tool = %q, want %q: %+v", index, toolName, wantTools[index], merged[index])
		}
		if merged[index].Role == "tool" && strings.Contains(merged[index].Content, `"done"`) {
			t.Fatalf("row %d leaked a lossy durable tool payload as visible text: %+v", index, merged[index])
		}
	}
}

// TestDriverSnapshotStartsDraftSessionWhenViewStartsEmpty：split GUI 启动时视图
// 为空，第一屏必须是**新草稿会话**，而不是自动唤醒最近活跃的历史会话。旧兜底
// （按 LastActiveAt 挑最新行并 resume）让"重启后总是回到上一次退出时的会话"；
// 用户口径是重启即新会话，历史会话留给侧栏由用户显式恢复（目录仍完整列出，
// 只是不再决定初始视图）。
func TestDriverSnapshotStartsDraftSessionWhenViewStartsEmpty(t *testing.T) {
	reads := &stubReads{snapshot: port.Snapshot{Rows: []port.Row{}}}
	catalog := &stubCatalog{summaries: []port.SessionSummary{
		{SessionID: "sess-old", Title: "旧会话", LastActiveAt: time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)},
	}}
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog: catalog, Reads: reads, Lifecycle: lifecycle,
		Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui"})

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(lifecycle.created) != 1 {
		t.Fatalf("启动应新建一个草稿会话，实际 session.create %d 次：%+v", len(lifecycle.created), lifecycle.created)
	}
	draftID := lifecycle.created[0].SessionID
	if view.SessionID() != draftID || reads.snapshotSession != draftID {
		t.Fatalf("启动视图应选中新草稿 %q：view=%q read=%q", draftID, view.SessionID(), reads.snapshotSession)
	}
	for _, resumed := range lifecycle.resumed {
		if resumed == "sess-old" {
			t.Fatal("启动不得唤醒历史会话（sess-old 被 session.resume）")
		}
	}
	if len(snapshot.Sessions) != 1 {
		t.Fatalf("初始快照目录 = %+v", snapshot.Sessions)
	}
}

// ── 草稿入口身份（QA 2026-11-13 发现 4：一发两会话）────────────────────────────
//
// QA 实测：一次发送落两个会话目录，两个 sid 都出自 driverDraft.Begin 的铸造点。
// 根因是 ensureViewSession（每次快照读都调）与 Begin 的 create/resume 窗口
// （resume 要拉起 sessiond 进程，~1s）之间没有任何串行化：窗口内任何并发快照
// 轮询都会再走一次 Begin ⇒ 再铸一个 sid ⇒ 双身份。以下两条判据分别钉住
// "并发窗口只许一个 Begin"与"失败重试复用已铸造的槽"。

// syncReads 是并发安全的读面替身：把请求的 sessionID 原样折回快照（并发
// 快照轮询判据专用；stubReads 的记账字段不是并发安全的）。
type syncReads struct {
	mu sync.Mutex
}

func (s *syncReads) Snapshot(_ context.Context, sessionID string, _ int) (port.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return port.Snapshot{SessionID: sessionID}, nil
}

func (s *syncReads) History(_ context.Context, sessionID string, _ uint64, _ int) (port.HistoryPage, error) {
	return port.HistoryPage{SessionID: sessionID}, nil
}

// gatedLifecycle 的 CreateSession 进入后阻塞到放行：模拟 session.create 的
// 真实时延，并发快照轮询因此能稳定撞进 Begin 的单飞窗口。
type gatedLifecycle struct {
	mu          sync.Mutex
	created     []string
	resumed     []string
	entered     chan struct{}
	enteredOnce sync.Once
	release     chan struct{}
}

func (g *gatedLifecycle) CreateSession(_ context.Context, request port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	g.mu.Lock()
	g.created = append(g.created, request.SessionID)
	g.mu.Unlock()
	if g.entered != nil {
		g.enteredOnce.Do(func() { close(g.entered) })
	}
	if g.release != nil {
		<-g.release
	}
	return port.CreateSessionReceipt{Created: true}, nil
}

func (g *gatedLifecycle) ResumeSession(_ context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	g.mu.Lock()
	g.resumed = append(g.resumed, sessionID)
	g.mu.Unlock()
	if g.release != nil {
		<-g.release
	}
	return port.ResumeSessionReceipt{SessionID: sessionID, State: "active"}, nil
}

func (g *gatedLifecycle) EvictSession(context.Context, string) (port.EvictSessionReceipt, error) {
	return port.EvictSessionReceipt{}, nil
}

func (g *gatedLifecycle) SetSessionPinned(_ context.Context, _ string, pinned bool) (port.PinReceipt, error) {
	return port.PinReceipt{Pinned: pinned}, nil
}

// TestDriverSnapshotRacesEnterExactlyOneDraftSession：并发快照轮询撞进 Begin 的
// create/resume 窗口时，整场只允许一个 Begin、一个铸造 sid。判据对齐 sessiond 侧
// 同语义实现（kernel/sessionpolicy/draft.go 的草稿槽：一份进入新草稿的意图 =
// 一个早分配 SID；application/session/draft_entry.go 的 `state.Draft → nil`）。
func TestDriverSnapshotRacesEnterExactlyOneDraftSession(t *testing.T) {
	lifecycle := &gatedLifecycle{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &syncReads{}, Lifecycle: lifecycle,
		Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui"})

	const racers = 8
	start := make(chan struct{})
	results := make(chan error, racers)
	for i := 0; i < racers; i++ {
		go func() {
			<-start
			snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
			if err != nil {
				results <- err
				return
			}
			if snapshot.Session.ID == "" {
				results <- errors.New("并发快照返回了空视图会话")
				return
			}
			results <- nil
		}()
	}
	close(start)
	// 等首个 racer 进入 session.create 后再让出调度并放行，确保同时覆盖
	// "inFlight 阻塞等待" 与 "CreateSession 放行后其余 racer 陆续入锁" 两条路径。
	<-lifecycle.entered
	runtime.Gosched()
	close(lifecycle.release)

	for i := 0; i < racers; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("并发快照不应失败: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("并发快照 10s 内没有返回")
		}
	}
	if len(lifecycle.created) != 1 {
		t.Fatalf("并发快照轮询只允许一个 Begin（QA 2026-11-13 发现 4：一发两会话），实际 session.create %d 次：%v",
			len(lifecycle.created), lifecycle.created)
	}
	if view.SessionID() != lifecycle.created[0] {
		t.Fatalf("视图应停在唯一草稿 %q：view=%q", lifecycle.created[0], view.SessionID())
	}
}

// TestDriverSnapshotRacesNoTOCTOUAfterFastCreate 验证 fast CreateSession 场景下
// ensureViewSession 的 view.SessionID() 检查与 driverDraft.BeginIfEmpty 之间不存在
// TOCTOU 竞态：即使首个 Begin 在其他并发 Snapshot 进入单飞锁前就已完成并清掉
// inFlight，后续并发 Snapshot 也必须看到已选中的视图会话而不再创建第二个草稿。
func TestDriverSnapshotRacesNoTOCTOUAfterFastCreate(t *testing.T) {
	for round := 0; round < 20; round++ {
		lifecycle := &gatedLifecycle{}
		deps, view := DriverDependencies(DriverPortSet{
			Catalog: &stubCatalog{}, Reads: &syncReads{}, Lifecycle: lifecycle,
			Turns: &stubTurns{}, Answers: &stubAnswers{},
		}, DriverOptions{DriverID: "seelex-gui"})

		const racers = 16
		start := make(chan struct{})
		results := make(chan error, racers)
		for i := 0; i < racers; i++ {
			go func() {
				<-start
				snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
				if err != nil {
					results <- err
					return
				}
				if snapshot.Session.ID == "" {
					results <- errors.New("并发快照返回了空视图会话")
					return
				}
				results <- nil
			}()
		}
		close(start)

		for i := 0; i < racers; i++ {
			select {
			case err := <-results:
				if err != nil {
					t.Fatalf("round %d: 并发快照不应失败: %v", round, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("round %d: 并发快照 10s 内没有返回", round)
			}
		}
		lifecycle.mu.Lock()
		created := append([]string(nil), lifecycle.created...)
		lifecycle.mu.Unlock()
		if len(created) != 1 {
			t.Fatalf("round %d: 并发快照轮询只允许一个 Begin，实际 session.create %d 次：%v",
				round, len(created), created)
		}
		if view.SessionID() != created[0] {
			t.Fatalf("round %d: 视图应停在唯一草稿 %q：view=%q", round, created[0], view.SessionID())
		}
	}
}

// TestDriverDraftBeginRetryAfterFailureReusesMintedDraftSlot：M3 lazy spawn 后
// Begin 只走 session.create（不走 session.resume）。create 失败时槽作废，
// 视图保持为空；下一次重试铸新 sid（不遗弃未确认状态的孤儿行）。
func TestDriverDraftBeginRetryAfterFailureReusesMintedDraftSlot(t *testing.T) {
	lifecycle := &stubLifecycle{createErr: errors.New("板暂不可达")}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &syncReads{}, Lifecycle: lifecycle,
		Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui"})

	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err == nil {
		t.Fatal("create 失败时快照应当报错（保持空视图）")
	}
	if view.SessionID() != "" {
		t.Fatalf("Begin 失败后视图应保持为空：view=%q", view.SessionID())
	}
	if len(lifecycle.resumed) != 0 {
		t.Fatalf("lazy spawn 后 Begin 不应调用 ResumeSession：%v", lifecycle.resumed)
	}
}

// TestDriverDraftBeginSuccessThenNextBeginMintsFreshSession：槽只覆盖"尚未落地
// 的意图"。Begin 成功进入视图后槽即消费，下一次显式 Begin（新建会话按钮）仍铸
// 新会话——按钮幂等由前端自己的 session.draft 门负责（app.js
// dispatchSessionListAction），驱动不重复第二份判定。
func TestDriverDraftBeginSuccessThenNextBeginMintsFreshSession(t *testing.T) {
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &syncReads{}, Lifecycle: lifecycle,
		Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui"})

	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(lifecycle.created) != 1 {
		t.Fatalf("启动兜底应建一个草稿，实际 %d 次：%v", len(lifecycle.created), lifecycle.created)
	}
	first := lifecycle.created[0].SessionID
	if view.SessionID() != first {
		t.Fatalf("启动视图应停在首个草稿 %q：view=%q", first, view.SessionID())
	}

	if err := deps.Draft.Begin(context.Background()); err != nil {
		t.Fatalf("显式新建会话: %v", err)
	}
	if len(lifecycle.created) != 2 {
		t.Fatalf("成功进入草稿后，下一次显式 Begin 仍应铸新会话，实际 session.create %d 次：%v",
			len(lifecycle.created), lifecycle.created)
	}
	second := lifecycle.created[1].SessionID
	if second == first {
		t.Fatal("显式新建会话不得复用已成功进入视图的草稿 sid")
	}
	if view.SessionID() != second {
		t.Fatalf("显式 Begin 后视图应切到新草稿 %q：view=%q", second, view.SessionID())
	}
}

func TestDriverDependenciesRoutesConversationAndSigilsThroughApplicationOwner(t *testing.T) {
	turns := &stubTurns{accepted: true}
	conversation := &stubConversation{receipt: dto.ChatReceipt{Accepted: true, SessionID: "sess-1"}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{}, Conversation: conversation,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-1"})
	ctx := context.Background()

	if err := deps.SessionSubmit.SubmitToSession(ctx, "sess-1", "你好"); err != nil {
		t.Fatalf("SubmitToSession: %v", err)
	}
	if err := deps.Submission.Submit(ctx, "/permission edit"); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if len(turns.started) != 0 {
		t.Fatalf("sigil 不得绕过 Application 走 turn.on，实际 %d 次", len(turns.started))
	}
	if len(conversation.chats) != 2 {
		t.Fatalf("conversation.chat 发了 %d 次，期望普通输入与 sigil 各 1 次", len(conversation.chats))
	}
	if conversation.refs[0].Kind != dto.ConversationMain ||
		conversation.refs[0].SessionID != "sess-1" ||
		conversation.chats[0].Message != "你好" ||
		conversation.refs[1].Kind != dto.ConversationMain ||
		conversation.refs[1].SessionID != "sess-1" ||
		conversation.chats[1].Message != "/permission edit" {
		t.Fatalf("conversation.chat = refs:%+v requests:%+v", conversation.refs, conversation.chats)
	}
}

// TestSubmitReceiptKeepsFrontendClientMsgIDUntilTurnOn（WP-1 提交链身份红测）：
// 同一视图会话两条**同文**提交必须把前端生成的 client_msg_id 一路带到 turn.on 的
// wire 参数上——中间层只透传，不得改写或重造（重造会让第二封"一模一样的信"在板上
// 幂等表里命中第一封的键，被当成重放烧掉）。
func TestSubmitReceiptKeepsFrontendClientMsgIDUntilTurnOn(t *testing.T) {
	turns := &stubTurns{accepted: true}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-wp1"})
	ctx := context.Background()

	ids := []string{"submit-e2e1f5b0", "submit-77aa9e21"}
	for want, id := range ids {
		receipt, err := deps.SessionSubmit.(*driverSessionSubmit).
			SubmitToSessionWithImagesReceipt(ctx, "sess-wp1", "一模一样的两句话", nil, id)
		if err != nil {
			t.Fatalf("第 %d 条提交: %v", want+1, err)
		}
		if !receipt.Accepted || receipt.ClientMsgID != id {
			t.Fatalf("第 %d 条回执 = %+v，want Accepted=true ClientMsgID=%q", want+1, receipt, id)
		}
	}
	if len(turns.started) != 2 {
		t.Fatalf("turn.on 发出 %d 次，期望 2 次", len(turns.started))
	}
	for want, id := range ids {
		if got := turns.started[want].ClientMsgID; got != id {
			t.Fatalf("第 %d 条 turn.on 的 ClientMsgID = %q，前端传入 %q（被中间层改写/重造）", want+1, got, id)
		}
	}
}

// TestTurnOnWithoutClientMsgIDStillHasAnId（缺席.Reverse）：没有前端身份的遗留提交
// （sigil 桥、未升级调用方）不得把幂等键整个丢掉——缺省回退驱动本地键即可上板，但
// 绝不回 `sessionID+":submit"` 那种静态值（同文第二次提交会被板上按下重放火烧）。
func TestTurnOnWithoutClientMsgIDStillHasAnId(t *testing.T) {
	turns := &stubTurns{accepted: true}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-wp1"})
	ctx := context.Background()

	if err := deps.SessionSubmit.(*driverSessionSubmit).
		SubmitToSessionWithImages(ctx, "sess-wp1", "没有身份的老调用方", nil); err != nil {
		t.Fatalf("SubmitToSessionWithImages: %v", err)
	}
	if len(turns.started) != 1 {
		t.Fatalf("turn.on 发出 %d 次，期望 1 次", len(turns.started))
	}
	got := turns.started[0].ClientMsgID
	if got == "" || strings.Contains(got, ":submit") {
		t.Fatalf("缺 id 提交的幂等键 = %q，期望驱动本地键（非空且不是静态值）", got)
	}
}

func TestDriverDependenciesPrefersConversationOwnerOverRawTurnSubmitter(t *testing.T) {
	raw := &stubRawSessionSubmitter{}
	conversation := &stubConversation{receipt: dto.ChatReceipt{Accepted: true, SessionID: "sess-1"}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: &stubTurns{accepted: true}, Answers: &stubAnswers{},
		Conversation: conversation, SessionSubmitter: raw,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-1"})

	if err := deps.SessionSubmit.SubmitToSession(context.Background(), "sess-1", "第二轮"); err != nil {
		t.Fatalf("SubmitToSession: %v", err)
	}
	if len(conversation.chats) != 1 {
		t.Fatalf("conversation.chat 调用 %d 次，期望 1 次", len(conversation.chats))
	}
	if raw.calls != 0 {
		t.Fatalf("普通输入绕到了 raw turn.on 兼容面 %d 次；会丢草稿物化、workspace binding、多轮和工具事件", raw.calls)
	}
}

type stubRawSessionSubmitter struct {
	calls  int
	text   string
	images []dto.ComposerImage
	ids    []string
}

func (submitter *stubRawSessionSubmitter) SubmitToSession(_ context.Context, _ string, text string) error {
	submitter.calls++
	submitter.text = text
	return nil
}

func (submitter *stubRawSessionSubmitter) SubmitToSessionWithImages(
	_ context.Context,
	_ string,
	text string,
	images []dto.ComposerImage,
) error {
	submitter.calls++
	submitter.text = text
	submitter.images = append([]dto.ComposerImage(nil), images...)
	return nil
}

func (submitter *stubRawSessionSubmitter) SubmitToSessionWithImagesReceipt(
	_ context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	submitter.calls++
	submitter.text = text
	submitter.images = append([]dto.ComposerImage(nil), images...)
	submitter.ids = append(submitter.ids, clientMsgID)
	return dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: clientMsgID,
		State: dto.RecoveryLive,
	}, nil
}

// TestDriverDependenciesSubmitCarriesImagesThroughSessionSubmitter 钉住 split GUI
// 的带图提交必须交给真正持有 media ref 的 SessionSubmitter。conversation.chat
// 只承载正文；把图丢掉再“成功”会让用户以为模型看见了图。
func TestDriverDependenciesSubmitCarriesImagesThroughSessionSubmitter(t *testing.T) {
	turns := &stubTurns{accepted: true}
	conversation := &stubConversation{receipt: dto.ChatReceipt{Accepted: true, SessionID: "sess-1"}}
	raw := &stubRawSessionSubmitter{}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{}, Conversation: conversation,
		SessionSubmitter: raw,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-1"})

	images := []dto.ComposerImage{{Ref: "media:img-1", Name: "shot.png"}}
	receipt, err := deps.SessionSubmit.(SessionReceiptSubmitter).
		SubmitToSessionWithImagesReceipt(context.Background(), "sess-1", "看图", images, "submit-images-1")
	if err != nil {
		t.Fatalf("带图提交: %v", err)
	}
	if !receipt.Accepted || receipt.ClientMsgID != "submit-images-1" {
		t.Fatalf("带图回执 = %+v", receipt)
	}
	if raw.calls != 1 || raw.text != "看图" || len(raw.images) != 1 || raw.images[0].Ref != "media:img-1" {
		t.Fatalf("SessionSubmitter 没收到完整带图输入：calls=%d text=%q images=%+v", raw.calls, raw.text, raw.images)
	}
	if len(turns.started) != 0 {
		t.Fatalf("带图提交被发到了 turn.on：图片会静默丢掉，模型看不见图而用户以为看见了")
	}
	if len(conversation.chats) != 0 {
		t.Fatalf("带图提交被发到了只收正文的 conversation.chat：图片会静默丢掉")
	}
}

func TestDriverDependenciesSubmitRefusesImagesWithoutSubmitter(t *testing.T) {
	turns := &stubTurns{accepted: true}
	conversation := &stubConversation{receipt: dto.ChatReceipt{Accepted: true, SessionID: "sess-1"}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{}, Conversation: conversation,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-1"})

	err := deps.SessionSubmit.SubmitToSessionWithImages(context.Background(), "sess-1", "看图",
		[]dto.ComposerImage{{Ref: "media:img-1"}})
	assertUnwired(t, err, "SessionSubmitter")
	if len(turns.started) != 0 || len(conversation.chats) != 0 {
		t.Fatalf("没有带图 owner 时仍把正文发走：turn.on=%d conversation.chat=%d",
			len(turns.started), len(conversation.chats))
	}
}

// TestDriverSessionSubmitCarriesDocumentRefsThroughConversationChat 钉住 split GUI
// 的带文档提交：文档**只以 ref 列表**上进 conversation.chat（字节不过界），owner
// 回执里的 client_msg_id / queued / job_handle 原样回到桥面；图片通道不被借用，
// 裸 turn.on 也不被借用（那条通道带不了文档）。
func TestDriverSessionSubmitCarriesDocumentRefsThroughConversationChat(t *testing.T) {
	turns := &stubTurns{accepted: true}
	raw := &stubRawSessionSubmitter{}
	conversation := &stubConversation{receipt: dto.ChatReceipt{
		Accepted: true, SessionID: "sess-doc", ClientMsgID: "submit-doc-1",
		TurnID: "turn-9", Queued: true, QueueIndex: 1, JobHandle: "job-9",
		State: dto.RecoveryLive,
	}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{}, Conversation: conversation,
		SessionSubmitter: raw,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-doc"})

	submitter, ok := deps.SessionSubmit.(SessionAttachmentSubmitter)
	if !ok {
		t.Fatalf("split 形态的 SessionSubmit = %T 没实现 SessionAttachmentSubmitter：桥面会报\"文档附件提交面未装配\"", deps.SessionSubmit)
	}
	documents := []dto.ComposerDocument{
		{Ref: "doc:quarterly-1", Name: "季度报告.docx", Kind: dto.ComposerDocumentKind},
		{Ref: "doc:budget-2", Name: "预算.xlsx", Kind: dto.ComposerDocumentKind},
	}
	receipt, err := submitter.SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "sess-doc", "读这两份", nil, documents, "submit-doc-1",
	)
	if err != nil {
		t.Fatalf("带文档提交: %v", err)
	}
	if len(conversation.chats) != 1 {
		t.Fatalf("conversation.chat 调用 %d 次，期望 1 次", len(conversation.chats))
	}
	chat := conversation.chats[0]
	if chat.Message != "读这两份" || chat.ClientMsgID != "submit-doc-1" {
		t.Fatalf("conversation.chat 请求 = %+v", chat)
	}
	wantRefs := []string{"doc:quarterly-1", "doc:budget-2"}
	if len(chat.DocumentRefs) != len(wantRefs) {
		t.Fatalf("document_refs = %v, want %v", chat.DocumentRefs, wantRefs)
	}
	for i := range wantRefs {
		if chat.DocumentRefs[i] != wantRefs[i] {
			t.Fatalf("document_refs = %v, want %v", chat.DocumentRefs, wantRefs)
		}
	}
	if !receipt.Accepted || receipt.ClientMsgID != "submit-doc-1" ||
		!receipt.Queued || receipt.JobHandle != "job-9" || receipt.TurnID != "turn-9" {
		t.Fatalf("回执被中间层改写/丢失: %+v", receipt)
	}
	if raw.calls != 0 {
		t.Fatalf("带文档提交绕到了 turn.on 兼容面 %d 次：turn.on 不带文档，文档会静默丢掉", raw.calls)
	}
	if len(turns.started) != 0 {
		t.Fatalf("带文档提交被发到了 turn.on：文档会静默丢掉")
	}
}

// TestDriverSessionSubmitCarriesImageRefsWithDocuments 钉住 split 表单条同时带
// 图片与文档时，图片 ref 随 conversation.chat 上板（与 document_refs 同一条链路），
// 否则用户消息行与 JSONL 的 images 元数据会丢失。
func TestDriverSessionSubmitCarriesImageRefsWithDocuments(t *testing.T) {
	turns := &stubTurns{accepted: true}
	raw := &stubRawSessionSubmitter{}
	conversation := &stubConversation{receipt: dto.ChatReceipt{Accepted: true, SessionID: "sess-doc"}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{}, Conversation: conversation,
		SessionSubmitter: raw,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-doc"})
	images := []dto.ComposerImage{{Ref: "media:shot-1", Name: "pixel.png"}}
	documents := []dto.ComposerDocument{{Ref: "doc:note-1", Name: "note.txt", Kind: dto.ComposerDocumentKind}}
	if _, err := deps.SessionSubmit.(SessionAttachmentSubmitter).SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "sess-doc", "看附件", images, documents, "submit-mixed-1",
	); err != nil {
		t.Fatalf("带图+文档提交: %v", err)
	}
	if len(conversation.chats) != 1 {
		t.Fatalf("conversation.chat 调用 %d 次，期望 1 次", len(conversation.chats))
	}
	chat := conversation.chats[0]
	if len(chat.ImageRefs) != 1 || chat.ImageRefs[0] != "media:shot-1" {
		t.Fatalf("image_refs = %v, want [media:shot-1]", chat.ImageRefs)
	}
	if len(chat.DocumentRefs) != 1 || chat.DocumentRefs[0] != "doc:note-1" {
		t.Fatalf("document_refs = %v, want [doc:note-1]", chat.DocumentRefs)
	}
}

// TestDriverSessionSubmitKeepsDocumentRefsOffOldPaths 钉住兼容性：旧纯文本与仅图片
// 提交的 conversation.chat 请求必须逐字不变（DocumentRefs 为 nil，wire 上不出现
// document_refs），图片仍走 turn.on.attachments。
func TestDriverSessionSubmitKeepsDocumentRefsOffOldPaths(t *testing.T) {
	turns := &stubTurns{accepted: true}
	raw := &stubRawSessionSubmitter{}
	conversation := &stubConversation{receipt: dto.ChatReceipt{Accepted: true, SessionID: "sess-1"}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{}, Conversation: conversation,
		SessionSubmitter: raw,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-1"})
	submitter := deps.SessionSubmit.(*driverSessionSubmit)

	if _, err := submitter.SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "sess-1", "纯文本", nil, nil, "submit-text-1",
	); err != nil {
		t.Fatalf("纯文本提交: %v", err)
	}
	if _, err := submitter.SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "sess-1", "看图",
		[]dto.ComposerImage{{Ref: "media:img-1"}}, nil, "submit-img-1",
	); err != nil {
		t.Fatalf("仅图片提交: %v", err)
	}
	if len(conversation.chats) != 1 || conversation.chats[0].Message != "纯文本" {
		t.Fatalf("纯文本提交没有（只）走 conversation.chat: %+v", conversation.chats)
	}
	if conversation.chats[0].DocumentRefs != nil {
		t.Fatalf("纯文本 conversation.chat 带出了 document_refs: %v", conversation.chats[0].DocumentRefs)
	}
	if len(raw.ids) != 1 || raw.ids[0] != "submit-img-1" || len(raw.images) != 1 {
		t.Fatalf("仅图片提交没有走既有 turn.on 通道: ids=%v images=%+v", raw.ids, raw.images)
	}
	if len(turns.started) != 0 {
		t.Fatalf("仅图片提交不该再发一条 turn.on（既有通道已承担）")
	}
}

// TestDriverSessionSubmitRefusesDocumentRefsWithoutConversationChat：板侧没有
// conversation.chat 时带文档必须显式报未装配，不得退化成纯文本"成功"。
func TestDriverSessionSubmitRefusesDocumentRefsWithoutConversationChat(t *testing.T) {
	turns := &stubTurns{accepted: true}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: &stubCatalog{}, Reads: &stubReads{}, Lifecycle: &stubLifecycle{},
		Turns: turns, Answers: &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "sess-1"})

	_, err := deps.SessionSubmit.(SessionAttachmentSubmitter).SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "sess-1", "读这份",
		nil, []dto.ComposerDocument{{Ref: "doc:quarterly-1"}}, "submit-doc-2",
	)
	if err == nil {
		t.Fatal("没有 conversation.chat 时带文档提交必须显式失败")
	}
	assertUnwired(t, err, "conversation.chat")
	if len(turns.started) != 0 {
		t.Fatalf("文档被降级成纯文本 turn.on 发走：模型看不见文档而用户以为看见了")
	}
}

func TestDriverDependenciesInterviewAndTurnOffUsePorts(t *testing.T) {
	answers := &stubAnswers{}
	turns := &stubTurns{stopReply: true}
	lifecycle := &stubLifecycle{}
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, turns, answers, lifecycle, "sess-1")
	ctx := context.Background()

	if err := deps.Interaction.Resolve(ctx, "int-1", "allow"); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(answers.requests) != 1 || answers.requests[0].SessionID != "sess-1" ||
		answers.requests[0].InteractionID != "int-1" || answers.requests[0].OptionID != "allow" {
		t.Fatalf("interaction.answer 的入参不对：%+v", answers.requests)
	}
	if answers.requests[0].ClientMsgID == "" {
		t.Fatalf("interaction.answer 没有幂等键")
	}

	stopped, err := deps.Turn.CancelChat(ctx, "turn-7")
	if err != nil || !stopped {
		t.Fatalf("CancelChat = (%v,%v)，期望受理", stopped, err)
	}
	if len(turns.stopped) != 1 || turns.stopped[0].SessionID != "sess-1" || turns.stopped[0].TurnID != "turn-7" {
		t.Fatalf("turn.off 的入参不对：%+v", turns.stopped)
	}

	if err := deps.Resume.Resume(ctx, "sess-9"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if len(lifecycle.resumed) != 1 || lifecycle.resumed[0] != "sess-9" {
		t.Fatalf("session.resume 没发出去：%+v", lifecycle.resumed)
	}
}

func TestDriverObservationsCarryGUIIdentity(t *testing.T) {
	observations := &stubObservations{}
	deps := testDependenciesWithObservations(t, observations, "seelex-gui")

	if _, err := deps.Observations.Observe(context.Background(), port.ObservationOptions{
		Kind: "gui", QueueCap: 64, SessionIDs: []string{"sess-1", boardStreamID},
	}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if len(observations.options) != 1 {
		t.Fatalf("observer.register 没发出去：%+v", observations.options)
	}
	got := observations.options[0]
	if got.ObserverID != "seelex-gui" || got.DriverID != "seelex-gui" {
		t.Fatalf("observer.register 身份 = observer:%q driver:%q，期望都带 seelex-gui；空身份会被 hubclient 拒绝，GUI 只能停在旧快照", got.ObserverID, got.DriverID)
	}
	if got.Kind != "gui" || got.QueueCap != 64 || len(got.SessionIDs) != 2 || got.SessionIDs[0] != "sess-1" || got.SessionIDs[1] != boardStreamID {
		t.Fatalf("observer.register 其它字段被改坏：%+v", got)
	}
}

func TestDriverResumeSwitchesViewSession(t *testing.T) {
	reads := &stubReads{snapshot: port.Snapshot{SessionID: "sess-9"}}
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: reads, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{InitialSessionID: "sess-1"})

	if view.SessionID() != "sess-1" {
		t.Fatalf("初值不是 sess-1：%q", view.SessionID())
	}
	if err := deps.Resume.Resume(context.Background(), "sess-9"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if view.SessionID() != "sess-9" {
		t.Fatalf("唤醒成功后视图会话还是 %q：界面会停在旧会话上，看起来\"做成了\"", view.SessionID())
	}
	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatalf("切过视图后快照失败：%v", err)
	}
	if reads.snapshotSession != "sess-9" {
		t.Fatalf("快照问的是 %q，期望切过去之后的 sess-9", reads.snapshotSession)
	}
}

func TestDriverDraftBeginCreatesAndResumesHost(t *testing.T) {
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: &stubReads{}, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{InitialSessionID: "sess-old"})

	if err := deps.Draft.Begin(context.Background()); err != nil {
		t.Fatalf("Draft.Begin: %v", err)
	}
	if len(lifecycle.created) != 1 || len(lifecycle.resumed) != 0 {
		t.Fatalf("M3 lazy spawn：新草稿只应 create 一次、不立即 resume，实际 created=%+v resumed=%v", lifecycle.created, lifecycle.resumed)
	}
	sessionID := lifecycle.created[0].SessionID
	if sessionID == "" || lifecycle.created[0].State != "dormant" {
		t.Fatalf("session.create 入参不对：%+v", lifecycle.created[0])
	}
	if got, want := lifecycle.calls, []string{"create:" + sessionID}; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("新草稿调用顺序 = %v，期望 %v", got, want)
	}
	if view.SessionID() != sessionID {
		t.Fatalf("Begin 成功后视图会话 = %q，期望 %q", view.SessionID(), sessionID)
	}
}

func TestDriverDraftBeginKeepsViewWhenResumeFails(t *testing.T) {
	createErr := errors.New("session.create 失败")
	lifecycle := &stubLifecycle{createErr: createErr}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: &stubReads{}, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{InitialSessionID: "sess-old"})

	err := deps.Draft.Begin(context.Background())
	if !errors.Is(err, createErr) {
		t.Fatalf("Draft.Begin 错误 = %v，期望透传 create 错误", err)
	}
	if view.SessionID() != "sess-old" {
		t.Fatalf("create 失败后视图切到了 %q，期望保留 sess-old", view.SessionID())
	}
}

func TestBridgeNewSessionCanSubmitImmediately(t *testing.T) {
	turns := &stubTurns{accepted: true}
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: &stubReads{}, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: turns,
		Answers: &stubAnswers{}, Observations: &stubObservations{},
	}, DriverOptions{DriverID: "seelex-gui"})
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}

	if err := bridge.BeginNewSession(); err != nil {
		t.Fatalf("BeginNewSession: %v", err)
	}
	if err := bridge.Submit("新会话里的第一句"); err != nil {
		t.Fatalf("新会话没有选中就无法立即发送：%v", err)
	}
	if len(lifecycle.created) != 1 || len(turns.started) != 1 {
		t.Fatalf("调用次数不对：created=%+v started=%+v", lifecycle.created, turns.started)
	}
	if want := lifecycle.created[0].SessionID; view.SessionID() != want ||
		turns.started[0].SessionID != want {
		t.Fatalf("新建后视图/提交会话不一致：view=%q submit=%q want=%q",
			view.SessionID(), turns.started[0].SessionID, want)
	}
}

func TestDriverHistoryPaginationDedupesSeam(t *testing.T) {
	reads := &stubReads{
		snapshot: port.Snapshot{SessionID: "sess-1", Rows: []port.Row{
			{Seq: 3, ID: "msg-3", Role: "user", Content: "第三行"},
			{Seq: 4, ID: "msg-4", Role: "assistant", Content: "第四行"},
		}, Window: port.Window{HasMore: true, WindowSize: 2}},
		history: port.HistoryPage{Rows: []port.Row{
			{Seq: 1, ID: "msg-1", Role: "user", Content: "第一行"},
			{Seq: 2, ID: "msg-2", Role: "assistant", Content: "第二行"},
			// 接缝行：页末行 = 上一页首行（协议保证相邻页重叠 ≥1 行）。
			{Seq: 3, ID: "msg-3", Role: "user", Content: "第三行"},
		}},
	}
	deps := testDependencies(t, reads, &stubCatalog{}, &stubTurns{}, &stubAnswers{}, &stubLifecycle{}, "sess-1")
	ctx := context.Background()

	if err := deps.History.LoadMoreHistory(ctx, 3); err != nil {
		t.Fatalf("LoadMoreHistory: %v", err)
	}
	if reads.historyBefore != 0 {
		t.Fatalf("第一次翻页的 before_seq 是 %d：窗口还是空的（没读过快照）时窗口首行 seq=0，即读最新一页", reads.historyBefore)
	}
	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var seqs []uint64
	for _, message := range snapshot.Conversation {
		seqs = append(seqs, message.EventSeq)
	}
	// 期望 1,2,3,4：接缝行只留一份，且拼在最新窗口前面。
	if len(seqs) != 4 || seqs[0] != 1 || seqs[1] != 2 || seqs[2] != 3 || seqs[3] != 4 {
		t.Fatalf("翻页后的窗口 seq = %v，期望 [1 2 3 4]（接缝行去重）", seqs)
	}
	// HistoryOffset 是「窗口首行之前还有多少行」（窗口首行 seq-1），不是"这次
	// 拼进来几行"：窗口已经是 1..4，前面没有行了，所以是 0。前端在
	// total_messages>0 时只认 offset>0 判 has_more，报 2 会让它一直显示"还有更早"
	// （那是旧实现的语义缺陷，见 driver_history_window_test.go）。
	if snapshot.HistoryOffset != 0 {
		t.Fatalf("HistoryOffset = %d，期望 0（窗口已到首行 seq 1）", snapshot.HistoryOffset)
	}
	if snapshot.HasMoreHistory {
		t.Fatalf("HasMoreHistory = true，期望 false（已加载到最旧页，不应继续读尾快照的 HasMore）")
	}

	// 快照刷新不能抹掉已经翻出来的旧页（否则界面上表现为"翻不动"）。
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("第二次 Snapshot: %v", err)
	}
	if err := deps.History.LoadLatestHistory(ctx); err != nil {
		t.Fatalf("LoadLatestHistory: %v", err)
	}
	snapshot, err = deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("回到最新后的 Snapshot: %v", err)
	}
	if len(snapshot.Conversation) != 2 || snapshot.Conversation[0].EventSeq != 3 {
		t.Fatalf("回最新一页后还剩 %d 行（首行 seq=%d），期望只有 3,4",
			len(snapshot.Conversation), snapshot.Conversation[0].EventSeq)
	}
}

func TestDriverMetaOnlyPinnedIsWired(t *testing.T) {
	lifecycle := &stubLifecycle{}
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{}, lifecycle, "sess-1")
	ctx := context.Background()

	if err := deps.Meta.SetSessionMeta(ctx, "sess-1", protocol.SessionMeta{Pinned: true}); err != nil {
		t.Fatalf("置顶是唯一接得上的位，却失败了：%v", err)
	}
	if len(lifecycle.pinned) != 1 || !lifecycle.pinned[0] {
		t.Fatalf("session.pin 没发出去：%+v", lifecycle.pinned)
	}
	err := deps.Meta.SetSessionMeta(ctx, "sess-1", protocol.SessionMeta{Pinned: true, Alias: "别名"})
	assertUnwired(t, err, "session.meta")
	if len(lifecycle.pinned) != 1 {
		t.Fatalf("别名落地失败时不该悄悄只写置顶（用户会以为别名保存了）")
	}
}

// ── 2) 未接的格：每一格都要说出缺什么 ─────────────────────────────────────

// TestDriverDependenciesUnwiredGridsNameThePortAndRPC 是本轮最重要的一条：
// 逐格调用未接线的方法，断言错误里**同时**有"端口"与"板上哪条 RPC"。
func TestDriverDependenciesUnwiredGridsNameThePortAndRPC(t *testing.T) {
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{},
		&stubLifecycle{}, "sess-1")
	ctx := context.Background()

	cases := []struct {
		grid   string
		port   string
		rpc    string
		invoke func() error
	}{
		{"Accounts", "port.Accounts", "account.*", func() error {
			_, err := deps.Accounts.AccountDetails(ctx, "main")
			return err
		}},
		{"Switches", "port.Switches", "policy.", func() error {
			_, err := deps.Switches.SetPermissionProfile(ctx, "confirm")
			return err
		}},
		{"Goals", "port.Goals", "goal.pause", func() error { return deps.Goals.GoalPause(ctx) }},
		{"RoleSettings", "port.RoleSettings", "policy.read", func() error {
			_, _, err := deps.RoleSettings.RoleAccount(ctx, "sess-1", "tl")
			return err
		}},
		{"Perf", "port.PerfReader", "本机进程指标", func() error {
			_, err := deps.Perf.PerfStats(ctx)
			return err
		}},
		{"MessageEdit", "port.MessageEdit", "session.edit_and_fork", func() error {
			_, err := deps.MessageEdit.EditUserMessageAndFork(ctx, "sess-1", protocol.EditUserMessageForkRequest{})
			return err
		}},
		{"Queue", "port.Queue", "queue.reorder", func() error {
			return deps.Queue.ReorderQueuedInput(ctx, "sess-1", 0, 1)
		}},
		{"Conversation", "port.ConversationSessions", "conversation.view", func() error {
			_, err := deps.Conversation.View(ctx, dto.ConversationSessionRef{}, dto.ConversationViewRequest{})
			return err
		}},
		{"HistorySearch", "port.HistorySearch", "history.search", func() error {
			_, err := deps.HistorySearch.SearchHistory(ctx, "x", 10)
			return err
		}},
		{"References", "port.References", "reference.tool_result", func() error {
			_, err := deps.References.ToolResultContent(ctx, "ref", 0, 10)
			return err
		}},
		{"WorkspaceCatalog", "port.WorkspaceCatalog", "workspace.read", func() error {
			_, err := deps.WorkspaceCatalog.WorkspaceGitRepos(ctx)
			return err
		}},
		{"WorkspaceActions", "port.WorkspaceActions", "workspace.write", func() error {
			_, err := deps.WorkspaceActions.Tree(ctx, "", 2)
			return err
		}},
		{"Composer", "port.ComposerMedia", "media.attach", func() error {
			_, err := deps.Composer.AttachUserImage(ctx, dto.ComposerImageRequest{})
			return err
		}},
		{"Schedules", "port.ScheduledTasks", "schedule.list", func() error {
			_, err := deps.Schedules.ScheduleTask(ctx, dto.ScheduledTaskSpec{})
			return err
		}},
		{"WorkItems", "port.WorkItems", "work_item.", func() error {
			return deps.WorkItems.UpdateWorkItemStatus(ctx, "item-1", "done")
		}},
		{"Subagents", "port.SubagentInspector", "execution.subagent_clear", func() error {
			// v25：Detail 的线上通道是窄面 SubagentDetailReader（本用例没给端口，
			// 桥/兜底落到这一格）；ClearTree 是写面，split 下仍显式未接线。
			_, err := deps.Subagents.Detail(ctx, "node-1")
			return err
		}},
		{"RoleSessions", "port.RoleSessionReader", "role_session.read", func() error {
			_, err := deps.RoleSessions.RoleSnapshot(ctx, "sess-1", "tl", "role-sess")
			return err
		}},
		{"ToolRecords", "port.ToolRecords", "tool_record.board", func() error {
			_, err := deps.ToolRecords.SetEnabled(ctx, true)
			return err
		}},
		{"Fork", "port.SessionForker", "session.fork", func() error {
			_, err := deps.Fork.ForkLatest(ctx, "sess-1")
			return err
		}},
		{"Delete", "port.SessionDeleter", "session.delete", func() error { return deps.Delete.Delete(ctx, "sess-1") }},
		{"Archive", "port.SessionArchiver", "session.archive", func() error {
			return deps.Archive.Archive(ctx, "sess-1")
		}},
		{"SessionCatalog.GetSessionTranscript", "port.SessionCatalog", "session.history", func() error {
			_, err := deps.SessionCatalog.GetSessionTranscript(ctx, "sess-1", 1, 2)
			return err
		}},
		{"SessionCatalog.SessionInputIndex", "port.SessionCatalog", "session.input_index", func() error {
			_, err := deps.SessionCatalog.SessionInputIndex(ctx, "sess-1")
			return err
		}},
		{"SessionCatalog.WaitCatalogRefresh", "port.SessionCatalog", "session.list", func() error {
			return deps.SessionCatalog.WaitCatalogRefresh(ctx)
		}},
	}
	for _, testcase := range cases {
		t.Run(testcase.grid, func(t *testing.T) {
			err := testcase.invoke()
			if err == nil {
				t.Fatalf("%s 返回了 nil：这一格在 split 形态下没有来源，nil 会被当成\"成功了\"", testcase.grid)
			}
			var unwired *UnwiredError
			if !errors.As(err, &unwired) {
				t.Fatalf("%s 的错误不是 *UnwiredError（调用方没法区分\"没搬过来\"与\"这次失败\"）：%v", testcase.grid, err)
			}
			message := err.Error()
			for _, want := range []string{testcase.port, testcase.rpc} {
				if !strings.Contains(message, want) {
					t.Fatalf("%s 的文案没说清缺什么：要含 %q，实际 %q", testcase.grid, want, message)
				}
			}
		})
	}
}

func TestDriverCompletionUsesTheAuthoritativeSnapshotCatalog(t *testing.T) {
	richView, err := json.Marshal(protocol.Snapshot{
		ProtocolVersion: protocol.ProtocolVersion,
		Session:         protocol.SessionState{ID: "sess-complete"},
		Conversation:    []protocol.Message{},
		Runtime: protocol.RuntimeState{InputSuggestions: []dto.Suggestion{
			{Text: "help", Description: "help", Kind: dto.SuggestionKindCommand},
			{Text: "review", Description: "review", Kind: dto.SuggestionKindSkill},
			{Text: "code", Description: "code", Kind: dto.SuggestionKindPlugin},
		}},
		Capabilities: protocol.Capabilities{SessionResume: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	reads := &stubReads{snapshot: port.Snapshot{
		SessionID: "sess-complete", Rows: []port.Row{},
		Window: port.Window{WindowSize: 200},
		View:   richView,
	}}
	deps := testDependencies(t, reads, &stubCatalog{}, &stubTurns{}, &stubAnswers{}, &stubLifecycle{}, "sess-complete")
	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	suggestions, err := deps.Completion.Suggestions(context.Background(), "/re")
	if err != nil {
		t.Fatalf("completion returned unavailable error: %v", err)
	}
	if len(suggestions) != 1 || suggestions[0].Text != "review" || suggestions[0].Kind != dto.SuggestionKindSkill {
		t.Fatalf("completion suggestions = %+v", suggestions)
	}
	hashSuggestions, err := deps.Completion.Suggestions(context.Background(), "#")
	if err != nil {
		t.Fatalf("completion(#) error: %v", err)
	}
	if len(hashSuggestions) != 1 || hashSuggestions[0].Text != "code" || hashSuggestions[0].Kind != dto.SuggestionKindPlugin {
		t.Fatalf("completion(#) = %+v, want only plugin 'code'", hashSuggestions)
	}
	dollarSuggestions, err := deps.Completion.Suggestions(context.Background(), "$")
	if err != nil {
		t.Fatalf("completion($) error: %v", err)
	}
	if len(dollarSuggestions) != 1 || dollarSuggestions[0].Text != "review" || dollarSuggestions[0].Kind != dto.SuggestionKindSkill {
		t.Fatalf("completion($) = %+v, want only skill 'review'", dollarSuggestions)
	}
	slashSuggestions, err := deps.Completion.Suggestions(context.Background(), "/")
	if err != nil {
		t.Fatalf("completion(/) error: %v", err)
	}
	for _, s := range slashSuggestions {
		if s.Kind == dto.SuggestionKindPlugin {
			t.Fatalf("completion(/) leaked plugin suggestion: %+v", slashSuggestions)
		}
	}
}

// TestDriverDependenciesUnwiredZeroValueGridsAreNotSilent 钉住那六格"没有 error 通道"
// 的读法：它们只能回零值，但**不许静默**——原因必须被记下来（一次一格）。
func TestDriverDependenciesUnwiredZeroValueGridsAreNotSilent(t *testing.T) {
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{},
		&stubLifecycle{}, "sess-1")
	ctx := context.Background()

	if layers := deps.Prompts.Layers(ctx); layers != nil {
		t.Fatalf("Prompts.Layers 凭空给出了 %d 层（split 形态下没有 prompt stack）", len(layers))
	}
	if window := deps.Switches.SessionReleaseWindow(ctx); window != 0 {
		t.Fatalf("SessionReleaseWindow = %d，split 形态下没有这个口径", window)
	}
	if board := deps.ToolRecords.Board(ctx); board.Enabled || board.Total != 0 {
		t.Fatalf("ToolRecords.Board 给出了实质读数（%+v）：板上没有 tool_record.board", board)
	}
	if deps.ToolRecords.Enabled(ctx) {
		t.Fatalf("ToolRecords.Enabled = true（板上没有这条方法）")
	}
	if live := deps.WorkItems.SessionLive(ctx, "sess-1"); len(live.Messages) != 0 {
		t.Fatalf("WorkItems.SessionLive 给出了 %d 条消息", len(live.Messages))
	}

	unwiredNotesMu.Lock()
	defer unwiredNotesMu.Unlock()
	for _, grid := range []string{
		"prompt 前缀层（Prompts）｜port.Prompts",
		"策略旋钮（Switches）｜port.Switches",
	} {
		if !unwiredNotes[grid] {
			t.Fatalf("%s 被读了却没有留下原因（静默返回零值 = 让\"面板空白\"看起来像\"真的没有内容\"）", grid)
		}
	}
}

// ── 3) 装配面自身的一致性 ─────────────────────────────────────────────────

// TestDriverDependenciesLeavesNoGridNil 钉住"一格都不许交 nil"：
// `bridge.go` 有好几处直接调用而不判空（`Subagents.Detail` / `WorkItems` / `Queue`），
// 交 nil 就是把 panic 留在运行期。
func TestDriverDependenciesLeavesNoGridNil(t *testing.T) {
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{},
		&stubLifecycle{}, "sess-1")

	grids := map[string]any{
		"Accounts": deps.Accounts, "Switches": deps.Switches, "Goals": deps.Goals,
		"RoleSettings": deps.RoleSettings, "Completion": deps.Completion, "History": deps.History,
		"ViewSnapshot": deps.ViewSnapshot, "Observations": deps.Observations,
		"SessionCatalog": deps.SessionCatalog, "Draft": deps.Draft, "Resume": deps.Resume,
		"Fork": deps.Fork, "Delete": deps.Delete, "Archive": deps.Archive, "Meta": deps.Meta,
		"SessionSubmit": deps.SessionSubmit, "Submission": deps.Submission, "Turn": deps.Turn,
		"Interaction": deps.Interaction, "Prompts": deps.Prompts, "Perf": deps.Perf,
		"MessageEdit": deps.MessageEdit, "Queue": deps.Queue, "Conversation": deps.Conversation,
		"HistorySearch": deps.HistorySearch, "References": deps.References,
		"WorkspaceCatalog": deps.WorkspaceCatalog, "WorkspaceActions": deps.WorkspaceActions,
		"Composer": deps.Composer, "Schedules": deps.Schedules, "WorkItems": deps.WorkItems,
		"Subagents": deps.Subagents, "RoleSessions": deps.RoleSessions, "ToolRecords": deps.ToolRecords,
	}
	for name, grid := range grids {
		// Observations/Residency 由端口决定（这里没给端口，就该是 nil——那是"没有板连接"，
		// 不是"这一格没接线"）。
		if name == "Observations" {
			continue
		}
		if grid == nil {
			t.Fatalf("%s 交了 nil：bridge.go 会直接调用它（panic 留在运行期）", name)
		}
	}
}

// assertUnwired 断言一个错误确实是未接线错误，且文案点名了缺的来源。
func assertUnwired(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望未接线错误（含 %q），实际是 nil", want)
	}
	var unwired *UnwiredError
	if !errors.As(err, &unwired) {
		t.Fatalf("期望 *UnwiredError，实际 %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("错误文案要含 %q，实际 %q", want, err.Error())
	}
}

// TestDriverDependenciesFillEveryPort 钉住装配表的**完整性**。
//
// 2026-11-30 用户旅程验收首跑抓到的真缺陷：`Dependencies.DotTaskBoard` /
// `DotChatSessions` 在 Bridge 上是直接 deref 的，但装配器从没给它们赋过值——
// 真 GUI 一点开「群聊 Todo / Dot Todo」就 nil panic。零值端口表下每一格都该是
// 非 nil 的桩（缺端口 → UnwiredError），这样"漏搬一格"在**这个用例**里就红，
// 而不是等用户点下去才崩。
//
// 唯一允许 nil 的格是 `SubagentDetail`：它是"老板子探测口"，调用点先判空再回退
// （D17 恒 nil 装饰字段，见本文件末尾那条用例）。
func TestDriverDependenciesFillEveryPort(t *testing.T) {
	deps, _ := DriverDependencies(DriverPortSet{}, DriverOptions{DriverID: "seelex-gui"})
	allowNil := map[string]string{
		"EventReads":          "Bridge.Events 有 nil 判据（bridge.go）：老板子没有 session.events 时该格本就缺席",
		"Observations":        "NewBridge 构造期强制非 nil：零值装配表只用于本结构门禁，建不出可用桥",
		"Residency":           "attachResidency 文档允许 nil（没有板子时退出只断连接）",
		"ToolCapabilities":    "bridge_browser.go 先判 nil 再回退数据根 runtime-limits.json 读写",
		"BrowserProjection":   "bridge_browser.go 先判 nil 再回退空闲帧或显式未装配错误",
		"ViewLeases":          "bridge_topology.go 先判 nil 再使用进程内本地 ViewLease 兜底（mono/老板子无 ViewLease 端口）",
		"AgentProfiles":       "bridge_agent_profiles.go 先判 nil 再安全降级（组合根 split_gui_local_ports 注入 agentprofile.Registry）",
		"MemoryConsolidation": "bridge_memory.go 先判 nil 再返回未装配错误（组合根 split_gui_local_ports 注入本地覆盖层端口）",
		"ComposerActivity":    "bridge_memory.go 先判 nil 再安全 no-op（可选 15s 输入框活跃心跳端口）",
	}
	value := reflect.ValueOf(deps)
	typ := value.Type()
	var missing []string
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		slot := value.Field(i)
		switch slot.Kind() {
		case reflect.Interface, reflect.Ptr, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		default:
			continue
		}
		if slot.IsNil() {
			if reason, allowed := allowNil[field.Name]; allowed {
				t.Logf("允许为 nil：%s（%s）", field.Name, reason)
				continue
			}
			missing = append(missing, field.Name)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("装配表漏格：%s —— 这些字段在 Bridge 上会被直接解引用，运行期 nil panic。"+
			"要么在 DriverDependencies 里接上端口（缺端口用 unwired 桩），要么在 allowNil 里写明为什么可以是 nil",
			strings.Join(missing, ", "))
	}
}

// TestDriverFirstSnapshotKeepsWorkspaceGroupingFacts —— 冷启动首帧的**工作区分组
// 依据**不能缺（QA 首屏现场：整屏会话落进「未关联会话」，后续快照才分组正确）。
//
// 三件事一起钉：
//  1. 首帧快照必须带出 `workspaces` 与会话绑定表（前端的 workspaceNames.has() 靠
//     它决定一个会话属于哪个项目组；缺了这一格，全部会话只能落 __unbound__）；
//  2. **defer 语义不能破**（P0-3，gui/README.md）：普通未绑定空草稿的首帧仍处于
//     deferredReads，`account.list`（会话宿主里的运行态）一次都不许读——那条读面走
//     hub invokeOwner→Wake，会把一个空闲 sessiond 拉起来。workspace catalog 之所以
//     可以读，是因为 hub 自己就答得出（板侧持久事实，不触达 Wake，见
//     application/hub/server 的 workspaceCatalogSource）；
//  3. 首帧的会话确实是那个"普通未绑定空草稿"且仍记在 deferredReads 里（不是用例
//     自己把 defer 关掉换来的绿色）。
func TestDriverFirstSnapshotKeepsWorkspaceGroupingFacts(t *testing.T) {
	reads := &scriptedReadActions{
		onWorkspace: func(context.Context, string) (port.WorkspaceCatalogSnapshot, error) {
			return port.WorkspaceCatalogSnapshot{
				Workspaces:        []protocol.WorkspaceInfo{{ID: "ws-a", Name: "项目 A"}},
				SessionWorkspaces: map[string]string{"s-other": "ws-a"},
			}, nil
		},
	}
	catalog := &scriptedCatalog{on: func(context.Context) ([]port.SessionSummary, error) {
		return []port.SessionSummary{{SessionID: "s-other", Title: "既有会话"}}, nil
	}}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog: catalog, Reads: &syncReads{}, Lifecycle: &stubLifecycle{},
		Turns: &stubTurns{}, Answers: &stubAnswers{},
		AccountViewActions: reads, WorkspaceReadActions: reads,
	}, DriverOptions{DriverID: "seelex-gui"})

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("首帧快照失败：%v", err)
	}
	draftID := snapshot.Session.ID
	if draftID == "" {
		t.Fatal("首帧快照没有视图会话（冷启动草稿没铸出来）")
	}

	if got := snapshot.SessionWorkspaces["s-other"]; got != "ws-a" {
		t.Fatalf("首帧缺会话绑定：session_workspaces[s-other] = %q，期望 ws-a（缺了它前端只能整屏折进「未关联会话」）", got)
	}
	if len(snapshot.Workspaces) != 1 || snapshot.Workspaces[0].ID != "ws-a" {
		t.Fatalf("首帧缺工作区清单：workspaces = %+v，期望仅 ws-a（前端 workspaceNames.has(ws-a) 恒 false）", snapshot.Workspaces)
	}
	if listCount := catalog.callCount(); listCount == 0 {
		t.Fatal("首帧没有读会话目录：分组缺失不能是「连目录都没读」换来的")
	}
	accountCalls, workspaceCalls := reads.calls()
	if accountCalls != 0 {
		t.Fatalf("defer 态下 account.list 被读了 %d 次：它走 hub invokeOwner→Wake，会把空闲 sessiond 拉起来（P0-3）", accountCalls)
	}
	if workspaceCalls != 1 {
		t.Fatalf("defer 态下 workspace.read(catalog) 应读且只读 1 次，实际 %d 次", workspaceCalls)
	}
	if !view.shouldDeferReads(draftID) {
		t.Fatalf("首帧会话 %q 不在 deferredReads 里：本用例要钉的正是 defer 态下的首帧", draftID)
	}
}
