package integration

import (
	"context"
	"errors"
	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/session"
	"github.com/RedHuang-0622/seelex/store"
	"testing"
)

// forkServiceSessions 是 Service.ForkSession 的会话桩：持有父会话数据面并
// 记录子会话落盘参数；同时实现 resume 需要的 SessionRecordPort。

type forkServiceSessions struct {
	fakeSessions
	parent     model.SessionRecord
	events     []store.Event
	context    []byte
	results    []store.ToolResult
	generation string

	savedChild   string
	savedRecord  model.SessionRecord
	savedEvents  []model.TranscriptEvent
	savedResults []model.StoredToolResult
	savedContext []byte
	records      map[string]model.SessionRecord
	eventsByID   map[string][]model.TranscriptEvent
	contextByID  map[string][]byte
	deleted      []string
}

func (s *forkServiceSessions) LoadSessionRecord(string) (model.SessionRecord, error) {
	return s.parent, nil
}

func (s *forkServiceSessions) Delete(sessionID string) error {
	s.deleted = append(s.deleted, sessionID)
	delete(s.records, sessionID)
	delete(s.eventsByID, sessionID)
	delete(s.contextByID, sessionID)
	return nil
}

func (s *forkServiceSessions) LoadSessionRecordWorkspace(_, sessionID string) (model.SessionRecord, error) {
	if record, ok := s.records[sessionID]; ok {
		return record, nil
	}
	if sessionID == s.savedChild {
		return s.savedRecord, nil
	}
	return s.parent, nil
}

func (s *forkServiceSessions) SaveSessionRecord(string, model.SessionRecord) error { return nil }
func (s *forkServiceSessions) SaveSessionRecordWorkspace(string, string, model.SessionRecord) error {
	return nil
}

func (s *forkServiceSessions) LoadEventRangeWorkspace(projectID, sessionID string, fromSeq, toSeq uint64) ([]store.Event, error) {
	if events, ok := s.eventsByID[sessionID]; ok {
		result := make([]store.Event, 0, len(events))
		for _, event := range events {
			if event.Seq < fromSeq || event.Seq > toSeq {
				continue
			}
			calls := make([]store.EventToolCall, len(event.ToolCalls))
			for index, call := range event.ToolCalls {
				calls[index] = store.EventToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
			}
			result = append(result, store.Event{
				Seq: event.Seq, TaskID: event.TaskID, MessageID: event.MessageID, Kind: event.Kind,
				Role: event.Role, ReasoningContent: event.ReasoningContent, Content: event.Content,
				ToolCallID: event.ToolCallID, Name: event.Name, ToolCalls: calls,
				ResultRef: event.ResultRef, TokenCount: event.TokenCount, CreatedAt: event.CreatedAt,
				RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
				RoundID: event.RoundID, UnitSeq: event.UnitSeq,
			})
		}
		return result, nil
	}
	return s.events, nil
}

func (s *forkServiceSessions) LoadTranscriptTailWorkspace(projectID, sessionID string, tokenBudget, maxUnits int) ([]model.TranscriptEvent, error) {
	if events, ok := s.eventsByID[sessionID]; ok {
		return append([]model.TranscriptEvent(nil), events...), nil
	}
	events := make([]model.TranscriptEvent, 0, len(s.events))
	for _, event := range s.events {
		calls := make([]model.TranscriptToolCall, len(event.ToolCalls))
		for index, call := range event.ToolCalls {
			calls[index] = model.TranscriptToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		events = append(events, model.TranscriptEvent{
			Seq: event.Seq, TaskID: event.TaskID, MessageID: event.MessageID, Kind: event.Kind,
			Role: event.Role, ReasoningContent: event.ReasoningContent, Content: event.Content,
			ToolCallID: event.ToolCallID, Name: event.Name, ToolCalls: calls,
			ResultRef: event.ResultRef, TokenCount: event.TokenCount, CreatedAt: event.CreatedAt,
			RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
			RoundID: event.RoundID, UnitSeq: event.UnitSeq,
		})
	}
	return events, nil
}

func (s *forkServiceSessions) LoadToolResultsWorkspace(projectID, sessionID string) ([]store.ToolResult, error) {
	return s.results, nil
}

func (s *forkServiceSessions) SaveSessionSnapshotWorkspace(projectID, sessionID string, history []contract.EngineMessage, record model.SessionRecord, events []model.TranscriptEvent, results []model.StoredToolResult) error {
	s.savedChild = sessionID
	s.savedRecord = record
	s.savedEvents = events
	s.savedResults = results
	if s.records == nil {
		s.records = make(map[string]model.SessionRecord)
	}
	if s.eventsByID == nil {
		s.eventsByID = make(map[string][]model.TranscriptEvent)
	}
	s.records[sessionID] = record
	s.eventsByID[sessionID] = append([]model.TranscriptEvent(nil), events...)
	return nil
}

func (s *forkServiceSessions) LoadContextStateWorkspace(projectID, sessionID string) ([]byte, error) {
	if payload, ok := s.contextByID[sessionID]; ok {
		return payload, nil
	}
	if sessionID == s.savedChild && len(s.savedContext) > 0 {
		return s.savedContext, nil
	}
	return s.context, nil
}

func (s *forkServiceSessions) SaveContextStateWorkspace(projectID, sessionID string, payload []byte) error {
	s.savedContext = append([]byte(nil), payload...)
	if s.contextByID == nil {
		s.contextByID = make(map[string][]byte)
	}
	s.contextByID[sessionID] = append([]byte(nil), payload...)
	return nil
}

func (s *forkServiceSessions) CurrentGenerationWorkspace(projectID, sessionID string) (string, error) {
	return s.generation, nil
}

func TestForkSessionCreatesAndSwitchesToChild(t *testing.T) {
	parent := model.SessionRecord{
		Version: 3,
		ID:      "parent",
		Title:   model.SessionTitle{Value: "Parent", Source: "first_request"},
		Conversation: model.ConversationRecord{Messages: []model.Message{
			{ID: "m1", Role: "user", Content: "hi"},
			{ID: "m2", Role: "assistant", Content: "hello"},
		}},
		Tasks: []dto.TaskRecord{
			{ID: "plan:1", Kind: "plan"},
			{ID: "todo:0", Kind: "todo"},
		},
	}
	sessions := &forkServiceSessions{
		parent: parent,
		events: []store.Event{
			{Seq: 1, TaskID: "chat-1", Role: "user", Content: "hi", MessageID: "m1"},
			{Seq: 2, TaskID: "chat-1", Role: "assistant", Content: "hello", MessageID: "m2"},
		},
		context:    []byte(`{"schema_version":3}`),
		generation: "generation-parent",
		results:    []store.ToolResult{{Ref: "result:1", Tool: "bash", Content: "out", Digest: "d", Size: 3, TokenCount: 1}},
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions))

	childID, err := service.components.forkApplication.Fork("parent", model.ForkRequest{RequestID: "chat-1"})
	if err != nil {
		t.Fatal(err)
	}
	if childID != "session-new" || sessions.savedChild != "session-new" {
		t.Fatalf("child id = %q, saved under %q (want session-new)", childID, sessions.savedChild)
	}
	lineage := sessions.savedRecord.ForkedFrom
	if lineage == nil || lineage.ParentSessionID != "parent" || lineage.ParentGeneration != "generation-parent" {
		t.Fatalf("saved child lineage = %#v", lineage)
	}
	if len(sessions.savedEvents) != 2 || sessions.savedEvents[1].Seq != 2 {
		t.Fatalf("saved child events = %#v", sessions.savedEvents)
	}
	// tool-results 全量物理复制进子会话提交。
	if len(sessions.savedResults) != 1 || sessions.savedResults[0].Ref != "result:1" {
		t.Fatalf("saved child tool results = %#v", sessions.savedResults)
	}
	// 子会话 task 注册表保留 plan 等非 todo 条目，父 todolist 不继承。
	if len(sessions.savedRecord.Tasks) != 1 || sessions.savedRecord.Tasks[0].ID != "plan:1" {
		t.Fatalf("saved child tasks = %#v, want only plan:1（todolist 全新）", sessions.savedRecord.Tasks)
	}
	// fork 后自动切换到子会话继续。
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != "session-new" {
		t.Fatalf("active session after fork = %q, want session-new", got)
	}
}

// TestForkSessionChildContentVisibleAfterResume 钉住 fork 回归：ForkSession
// 落盘子会话后自动切换到子会话，SnapshotOf(child) 必须能读到截至切点的
// 会话正文（曾复现：真实 GUI 单轮 fork 后子会话 record 含 2 条消息，但
// SnapshotOf 恒为 total=0 resident=true）。
func TestForkSessionChildContentVisibleAfterResume(t *testing.T) {
	parent := model.SessionRecord{
		Version: session_runtime.SessionRecordVersion,
		ID:      "parent",
		Title:   model.SessionTitle{Value: "Parent", Source: "first_request"},
		Conversation: model.ConversationRecord{Messages: []model.Message{
			{ID: "m1", Role: "user", Content: "hi"},
			{ID: "m2", Role: "assistant", Content: "hello"},
		}},
	}
	sessions := &forkServiceSessions{
		parent: parent,
		events: []store.Event{
			{Seq: 1, TaskID: "chat-1", Role: "user", Content: "hi", MessageID: "m1"},
			{Seq: 2, TaskID: "chat-1", Role: "assistant", Content: "hello", MessageID: "m2"},
		},
		context:    []byte(`{"schema_version":3}`),
		generation: "generation-parent",
	}
	engine := newMultiSessionEngine()
	// 生产 assemble.Runtime.PerSessionExecution()=false（per-session
	// project root 未落地前），fork 走 legacy StartSession 分支；回归必须
	// 用默认 runtime 才能钉住该路径。
	service := newLegacyTestService(t, engine, withTestSessions(sessions))

	childID, err := service.components.forkApplication.ForkLatest("parent")
	if err != nil {
		t.Fatal(err)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != childID {
		t.Fatalf("active session after fork = %q, want %q", got, childID)
	}
	snapshot, err := service.components.sessionQuery.SnapshotOf(childID)
	if err != nil {
		t.Fatalf("SnapshotOf(child): %v", err)
	}
	if snapshot.Session.ID != childID || !snapshot.Resident {
		t.Fatalf("child snapshot identity/resident = %#v", snapshot.Session)
	}
	if snapshot.TotalMessages != 2 {
		t.Fatalf("child TotalMessages = %d, want 2（record 含 user+assistant 各一条）", snapshot.TotalMessages)
	}
	last := lastNonSystemMessageOf(snapshot.Conversation)
	if last == nil || last.Role != "assistant" || last.Content != "hello" {
		t.Fatalf("child 最后可见消息 = %#v, want assistant hello", last)
	}
	if engine.HasSession(childID) {
		history := engine.HistoryFor(childID)
		if len(history) != 2 || history[1].Content != "hello" {
			t.Fatalf("child engine history = %#v, want 2 messages ending hello", history)
		}
	}
}

func lastNonSystemMessageOf(messages []model.Message) *model.Message {
	for index := len(messages) - 1; index >= 0; index-- {
		if messages[index].Role != "system" {
			return &messages[index]
		}
	}
	return nil
}

func TestForkSessionLatestResolvesNewestParagraph(t *testing.T) {
	parent := model.SessionRecord{
		Version: 3,
		ID:      "parent",
		Title:   model.SessionTitle{Value: "Parent", Source: "first_request"},
		Conversation: model.ConversationRecord{Messages: []model.Message{
			{ID: "m1", Role: "user", Content: "hi"},
			{ID: "m2", Role: "assistant", Content: "hello"},
			{ID: "m3", Role: "user", Content: "again"},
			{ID: "m4", Role: "assistant", Content: "answer"},
		}},
	}
	sessions := &forkServiceSessions{
		parent: parent,
		events: []store.Event{
			{Seq: 1, TaskID: "chat-1", Role: "user", Content: "hi", MessageID: "m1"},
			{Seq: 2, TaskID: "chat-1", Role: "assistant", Content: "hello", MessageID: "m2"},
			{Seq: 3, TaskID: "chat-2", Role: "user", Content: "again", MessageID: "m3"},
			{Seq: 4, TaskID: "chat-2", Role: "assistant", Content: "answer", MessageID: "m4"},
		},
		context:    []byte(`{"schema_version":3}`),
		generation: "generation-parent",
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions))

	childID, err := service.components.forkApplication.ForkLatest("parent")
	if err != nil {
		t.Fatal(err)
	}
	if childID != "session-new" {
		t.Fatalf("child id = %q", childID)
	}
	if len(sessions.savedEvents) != 4 || sessions.savedEvents[3].Seq != 4 {
		t.Fatalf("latest fork inherited events = %#v, want newest complete round (seq 4)", sessions.savedEvents)
	}
	if sessions.savedRecord.ForkedFrom == nil || sessions.savedRecord.ForkedFrom.ForkPoint.EventSeq != 4 {
		t.Fatalf("fork point = %#v, want EventSeq 4", sessions.savedRecord.ForkedFrom)
	}
}

func TestForkCommandForksCurrentSession(t *testing.T) {
	parent := model.SessionRecord{
		Version: 3,
		ID:      "parent",
		Title:   model.SessionTitle{Value: "Parent", Source: "first_request"},
	}
	sessions := &forkServiceSessions{
		parent: parent,
		events: []store.Event{
			{Seq: 1, TaskID: "chat-1", Role: "user", Content: "hi", MessageID: "m1"},
			{Seq: 2, TaskID: "chat-1", Role: "assistant", Content: "hello", MessageID: "m2"},
		},
		context:    []byte(`{"schema_version":3}`),
		generation: "generation-parent",
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions))
	service.ViewMu.Lock()
	service.Core.Snapshot.Session = model.SessionState{ID: "parent"}
	service.ViewMu.Unlock()

	forkCommand, ok := service.components.commands.Get("fork")
	if !ok {
		t.Fatal("fork command is not registered")
	}
	if _, err := forkCommand.Execute(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if sessions.savedChild != "session-new" {
		t.Fatalf("/fork did not fork the current session: saved under %q", sessions.savedChild)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != "session-new" {
		t.Fatalf("active session after /fork = %q, want session-new", got)
	}
}

// TestForkSessionDeepCopyIsolation（T2.7）：fork 子会话 record 与父数据面
// 引用不相交——改子不影响父（Conversation/Tasks/PlanStack）。
func TestForkSessionDeepCopyIsolation(t *testing.T) {
	parent := model.SessionRecord{
		Version: 3,
		ID:      "parent",
		Title:   model.SessionTitle{Value: "Parent", Source: "first_request"},
		Conversation: model.ConversationRecord{Messages: []model.Message{
			{ID: "m1", Role: "user", Content: "hi"},
			{ID: "m2", Role: "assistant", Content: "let me read"},
			{ID: "m3", Role: "tool_result", Content: "out", Tool: &model.ToolCall{ID: "t1", Name: "read", Arguments: "{}"}},
		}},
		Tasks: []dto.TaskRecord{
			{ID: "plan:1", Kind: "plan"},
		},
		PlanStack: []model.SessionPlanFrame{
			{ID: "plan-1"},
		},
	}
	sessions := &forkServiceSessions{
		parent: parent,
		events: []store.Event{
			{Seq: 1, TaskID: "chat-1", Role: "user", Content: "hi", MessageID: "m1"},
			{Seq: 2, TaskID: "chat-1", Role: "assistant", ToolCalls: []store.EventToolCall{{ID: "t1", Name: "read", Arguments: "{}"}}, MessageID: "m2"},
			{Seq: 3, TaskID: "chat-1", Role: "tool", ToolCallID: "t1", Name: "read", Content: "out", MessageID: "m3"},
		},
		context:    []byte(`{"schema_version":3}`),
		generation: "generation-parent",
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions))

	if _, err := service.components.forkApplication.Fork("parent", model.ForkRequest{RequestID: "chat-1"}); err != nil {
		t.Fatal(err)
	}
	// 修改子会话 record：追加消息 + 改 tool 参数 + 改 plan。
	sessions.savedRecord.Conversation.Messages = append(sessions.savedRecord.Conversation.Messages,
		model.Message{ID: "c-1", Role: "assistant", Content: "child"})
	mutatedTool := false
	for index := range sessions.savedRecord.Conversation.Messages {
		if sessions.savedRecord.Conversation.Messages[index].Tool != nil {
			sessions.savedRecord.Conversation.Messages[index].Tool.Arguments = "mutated"
			mutatedTool = true
			break
		}
	}
	if !mutatedTool {
		t.Fatal("child record has no tool message to mutate (fixture shape mismatch)")
	}
	if len(sessions.savedRecord.PlanStack) > 0 {
		sessions.savedRecord.PlanStack[0].ID = "plan-child"
	}
	sessions.savedRecord.Tasks = append(sessions.savedRecord.Tasks, dto.TaskRecord{ID: "child-task", Kind: "todo"})

	// 父数据面不受影响。
	if len(parent.Conversation.Messages) != 3 {
		t.Fatalf("parent conversation mutated: %+v", parent.Conversation.Messages)
	}
	for _, message := range parent.Conversation.Messages {
		if message.Tool != nil && message.Tool.Arguments == "mutated" {
			t.Fatal("parent tool arguments mutated by child")
		}
	}
	if parent.PlanStack[0].ID != "plan-1" {
		t.Fatalf("parent plan stack mutated: %+v", parent.PlanStack)
	}
	if len(parent.Tasks) != 1 {
		t.Fatalf("parent tasks mutated: %+v", parent.Tasks)
	}
}

// TestForkSessionRejectsRunningParent（UC5）：父会话运行中拒绝 fork。
func TestForkSessionRejectsRunningParent(t *testing.T) {
	sessions := &forkServiceSessions{
		parent:     model.SessionRecord{Version: 3, ID: "parent", Title: model.SessionTitle{Value: "Parent"}},
		context:    []byte(`{}`),
		generation: "generation-parent",
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions))

	// 标记父会话运行中。
	service.ViewMu.Lock()
	service.Core.Snapshot.Session = model.SessionState{ID: "parent"}
	unit := service.sessions.Unit("parent")
	if unit == nil {
		unit, _ = session.NewSessionUnit("parent")
		service.sessions.Register(unit)
	}
	unit.SetChatState(model.ChatState{Running: true, RequestID: "req-parent"}, nil)
	service.ViewMu.Unlock()

	if _, err := service.components.forkApplication.Fork("parent", model.ForkRequest{}); !errors.Is(err, assembly.ErrChatRunning) {
		t.Fatalf("ForkSession(running parent) = %v, want assembly.ErrChatRunning", err)
	}
	if sessions.savedChild != "" {
		t.Fatalf("fork wrote child %q while parent running", sessions.savedChild)
	}
}
