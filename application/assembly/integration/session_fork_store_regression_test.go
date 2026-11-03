package integration

import (
	"encoding/json"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	sessionruntime "github.com/RedHuang-0622/seelex/kernel/session"
	"github.com/RedHuang-0622/seelex/store"

	// 真实 Router + SessionGranularStore 的 fork 回归：ForkSessionLatest 走真实
	// 存储适配读写，断言子会话在恢复后 SnapshotOf 可见截至切点的正文；曾复现
	// SnapshotOf(child) 恒 total=0。
	"os"
	"testing"
)

// routerForkSessions 是 Dependencies.Sessions 的测试双件：满足 base
// SessionPort，并提供 fork/resume 需要的 record/snapshot/transcript/
// granular 可选端口，全部直连真实 Router（与 wiring/adapters.SessionPort
// 同语义，但不依赖 assemble.Runtime 的 context 挂接）。
type routerForkSessions struct {
	router    *store.Router
	granular  *store.SessionGranularStore
	workspace string
}

func newRouterForkSessions(t *testing.T) *routerForkSessions {
	t.Helper()
	root := t.TempDir()
	router, err := store.NewRouter(root)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	t.Cleanup(func() { _ = router.Close() })
	return &routerForkSessions{router: router, granular: store.NewSessionGranularStore(router)}
}

func (s *routerForkSessions) saveParentFixture(t *testing.T, record model.SessionRecord,
	events []store.Event, contextPayload []byte) {
	t.Helper()
	payload, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.granular.SaveCommit("", record.ID, store.Commit{
		Events: events,
		State:  payload,
	}); err != nil {
		t.Fatalf("save parent fixture: %v", err)
	}
	if err := s.router.SaveContextStateWorkspace("", record.ID, contextPayload); err != nil {
		t.Fatalf("save parent context: %v", err)
	}
}

// ─── base SessionPort ────────────────────────────────────────────────

func (s *routerForkSessions) SaveCurrent(string) error { return nil }
func (s *routerForkSessions) SetWorkspace(projectID string) {
	s.workspace = projectID
}
func (s *routerForkSessions) Workspace() string { return s.workspace }

func (s *routerForkSessions) List() []model.SessionInfo {
	return s.SessionsOf(s.workspace)
}

func (s *routerForkSessions) LoadHistory(string) ([]contract.EngineMessage, error) {
	return nil, nil
}

func (s *routerForkSessions) LoadHistoryRange(string, int, int) ([]contract.EngineMessage, int, error) {
	return nil, 0, nil
}

func (s *routerForkSessions) Delete(sessionID string) error {
	return s.granular.Delete(s.granular.ResolveProjectForSession(sessionID), sessionID)
}

// ─── SessionGranularPort ──────────────────────────────────────────────

func (s *routerForkSessions) SessionsOf(projectID string) []model.SessionInfo {
	infos, err := s.granular.SessionsOf(projectID)
	if err != nil {
		return nil
	}
	result := make([]model.SessionInfo, 0, len(infos))
	for _, info := range infos {
		result = append(result, model.SessionInfo{
			ID:         info.ID,
			Name:       info.Title,
			UpdatedAt:  info.UpdatedAt,
			TokenCount: info.TokenCount,
		})
	}
	return result
}

// ─── SessionRecordPort / SessionSnapshotPort / SessionForkPort ───────

func (s *routerForkSessions) SaveSessionRecord(sessionID string, record model.SessionRecord) error {
	return s.SaveSessionRecordWorkspace("", sessionID, record)
}

func (s *routerForkSessions) SaveSessionRecordWorkspace(projectID, sessionID string, record model.SessionRecord) error {
	payload, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return s.granular.SaveRecordRaw(projectID, sessionID, payload)
}

func (s *routerForkSessions) LoadSessionRecord(sessionID string) (model.SessionRecord, error) {
	return s.LoadSessionRecordWorkspace("", sessionID)
}

func (s *routerForkSessions) LoadSessionRecordWorkspace(projectID, sessionID string) (model.SessionRecord, error) {
	payload, err := s.granular.LoadRecordRaw(projectID, sessionID)
	if err != nil {
		if !store.IsSessionNotFound(err) {
			return model.SessionRecord{}, err
		}
		events, eventErr := s.router.LoadEventRangeWorkspace(projectID, sessionID, 1, ^uint64(0))
		if eventErr != nil {
			return model.SessionRecord{}, eventErr
		}
		summary, ok, summaryErr := s.granular.LoadSession(projectID, sessionID)
		if summaryErr != nil {
			return model.SessionRecord{}, summaryErr
		}
		if !ok {
			return model.SessionRecord{}, os.ErrNotExist
		}
		messages := sessionruntime.ProjectConversationEvents(events, sessionruntime.ConversationProjectionPolicy{})
		return model.SessionRecord{
			Version: 3, ID: sessionID,
			Title:        model.SessionTitle{Value: summary.Title, Source: "message_head"},
			Conversation: model.ConversationRecord{Messages: messages, TotalMessages: len(messages)},
			UpdatedAt:    summary.UpdatedAt,
		}, nil
	}
	var record model.SessionRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		return model.SessionRecord{}, err
	}
	if record.ID != sessionID {
		return model.SessionRecord{}, os.ErrNotExist
	}
	return record, nil
}

func (s *routerForkSessions) SaveSessionSnapshot(
	sessionID string, history []contract.EngineMessage,
	record model.SessionRecord, events []model.TranscriptEvent,
	results []model.StoredToolResult,
) error {
	return s.SaveSessionSnapshotWorkspace("", sessionID, history, record, events, results)
}

func (s *routerForkSessions) SaveSessionSnapshotWorkspace(
	projectID, sessionID string, _ []contract.EngineMessage,
	record model.SessionRecord, events []model.TranscriptEvent,
	results []model.StoredToolResult,
) error {
	payload, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return s.granular.SaveCommit(projectID, sessionID, store.Commit{
		Events:      transcriptEventsToStore(events),
		State:       payload,
		ToolResults: storedToolResultsToStore(results),
	})
}

func (s *routerForkSessions) LoadEventRangeWorkspace(projectID, sessionID string, fromSeq, toSeq uint64) ([]store.Event, error) {
	return s.router.LoadEventRangeWorkspace(projectID, sessionID, fromSeq, toSeq)
}

func (s *routerForkSessions) LoadToolResultsWorkspace(projectID, sessionID string) ([]store.ToolResult, error) {
	return s.router.ListToolResultsWorkspace(projectID, sessionID)
}

func (s *routerForkSessions) LoadContextStateWorkspace(projectID, sessionID string) ([]byte, error) {
	return s.router.LoadContextStateWorkspace(projectID, sessionID)
}

func (s *routerForkSessions) SaveContextStateWorkspace(projectID, sessionID string, payload []byte) error {
	return s.router.SaveContextStateWorkspace(projectID, sessionID, payload)
}

func (s *routerForkSessions) CurrentGenerationWorkspace(projectID, sessionID string) (string, error) {
	return s.router.CurrentGenerationWorkspace(projectID, sessionID)
}

func (s *routerForkSessions) LoadTranscriptTailWorkspace(projectID, sessionID string, _, _ int) ([]model.TranscriptEvent, error) {
	events, err := s.router.LoadEventTailWorkspace(projectID, sessionID, 1<<20, 4)
	if err != nil {
		return nil, err
	}
	return storeEventsToTranscript(events), nil
}

func (s *routerForkSessions) LoadToolResultWorkspace(projectID, sessionID, ref string) (model.StoredToolResult, error) {
	result, err := s.granular.ToolResult(projectID, sessionID, ref)
	if err != nil {
		return model.StoredToolResult{}, err
	}
	return model.StoredToolResult{ToolResultRef: model.ToolResultRef{Ref: result.Ref}}, nil
}

// ─── 转换 ──────────────────────────────────────────────────────────────

func transcriptEventsToStore(events []model.TranscriptEvent) []store.Event {
	stored := make([]store.Event, len(events))
	for index, event := range events {
		calls := make([]store.EventToolCall, len(event.ToolCalls))
		for callIndex, call := range event.ToolCalls {
			calls[callIndex] = store.EventToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		stored[index] = store.Event{
			Seq: event.Seq, TaskID: event.TaskID, MessageID: event.MessageID, Role: event.Role,
			ReasoningContent: event.ReasoningContent, Content: event.Content,
			ToolCallID: event.ToolCallID, Name: event.Name, ToolCalls: calls,
			ResultRef: event.ResultRef, TokenCount: event.TokenCount, CreatedAt: event.CreatedAt,
		}
	}
	return stored
}

func storeEventsToTranscript(events []store.Event) []model.TranscriptEvent {
	adapted := make([]model.TranscriptEvent, len(events))
	for index, event := range events {
		calls := make([]model.TranscriptToolCall, len(event.ToolCalls))
		for callIndex, call := range event.ToolCalls {
			calls[callIndex] = model.TranscriptToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		adapted[index] = model.TranscriptEvent{
			Seq: event.Seq, TaskID: event.TaskID, MessageID: event.MessageID, Role: event.Role,
			ReasoningContent: event.ReasoningContent, Content: event.Content,
			ToolCallID: event.ToolCallID, Name: event.Name, ToolCalls: calls,
			ResultRef: event.ResultRef, TokenCount: event.TokenCount, CreatedAt: event.CreatedAt,
		}
	}
	return adapted
}

func storedToolResultsToStore(results []model.StoredToolResult) []store.ToolResult {
	stored := make([]store.ToolResult, len(results))
	for index, result := range results {
		stored[index] = store.ToolResult{
			Ref:        result.ToolResultRef.Ref,
			Tool:       result.ToolResultRef.Tool,
			Size:       result.ToolResultRef.Size,
			TokenCount: result.ToolResultRef.TokenCount,
			Content:    result.Content,
		}
	}
	return stored
}

// 编译期断言：routerForkSessions 满足 base SessionPort。
var _ contract.SessionPort = (*routerForkSessions)(nil)

func TestForkChildVisibleWithRealStore(t *testing.T) {
	parent := model.SessionRecord{
		Version: 3,
		ID:      "parent",
		Title:   model.SessionTitle{Value: "Parent", Source: "first_request"},
		Conversation: model.ConversationRecord{Messages: []model.Message{
			{ID: "m1", Role: "user", Content: "hi"},
			{ID: "m2", Role: "assistant", Content: "hello"},
		}},
	}
	events := []store.Event{
		{Seq: 1, TaskID: "chat-1", Role: "user", Content: "hi", MessageID: "m1"},
		{Seq: 2, TaskID: "chat-1", Role: "assistant", Content: "hello", MessageID: "m2"},
	}
	sessions := newRouterForkSessions(t)
	sessions.saveParentFixture(t, parent, events, []byte(`{"schema_version":3}`))

	engine := newMultiSessionEngine()
	service := newLegacyTestService(t, engine,
		withTestSessions(sessions),
	)

	childID, err := service.components.forkApplication.ForkLatest("parent")
	if err != nil {
		t.Fatalf("ForkSessionLatest: %v", err)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != childID {
		t.Fatalf("active after fork = %q, want %q", got, childID)
	}
	snapshot, err := service.components.sessionQuery.SnapshotOf(childID)
	if err != nil {
		t.Fatalf("SnapshotOf(child): %v", err)
	}
	if !snapshot.Resident || snapshot.TotalMessages != 2 {
		t.Fatalf("child snapshot = resident:%v total:%d, want resident:true total:2", snapshot.Resident, snapshot.TotalMessages)
	}
	if last := lastMessageOf(snapshot.Conversation); last == nil || last.Role != "assistant" || last.Content != "hello" {
		t.Fatalf("child 最后消息 = %#v, want assistant hello", last)
	}
}
