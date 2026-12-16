package assembly

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func TestEnrichSessionStatusFactsProjectsUnreadAndFailure(t *testing.T) {
	facts := map[string][2]string{"s-unread": {"u", ""}, "s-failed": {"", "context_exhausted"}, "s-idle": {"", ""}}
	service := &Service{components: serviceComponents{sessionStatus: SessionStatusPorts{
		Facts: func(id string) (bool, string, bool) { fact, ok := facts[id]; return fact[0] == "u", fact[1], ok },
	}}}
	got := service.enrichSessionStatusFacts([]model.SessionInfo{{ID: "s-unread"}, {ID: "s-failed"}, {ID: "s-idle"}, {ID: "s-unknown"}})
	wantUnread := []bool{true, false, false, false}
	wantFailure := []string{"", "context_exhausted", "", ""}
	for i := range wantUnread {
		if got[i].Unread != wantUnread[i] || got[i].FailureKind != wantFailure[i] {
			t.Fatalf("row %d = %+v, want unread=%v failure=%q", i, got[i], wantUnread[i], wantFailure[i])
		}
	}
}
func TestEnrichSessionStatusFactsWithoutPortsIsPassthrough(t *testing.T) {
	service := &Service{}
	rows := []model.SessionInfo{{ID: "s-1", Name: "n"}}
	got := service.enrichSessionStatusFacts(rows)
	if len(got) != 1 || got[0].ID != "s-1" || got[0].Unread || got[0].FailureKind != "" {
		t.Fatalf("未装配时目录行应原样返回：%+v", got)
	}
	if got := (*Service)(nil).enrichSessionStatusFacts(rows); len(got) != 1 {
		t.Fatal("nil Service 不该 panic 也不该丢行")
	}
}

// 写入点唯一：`service.syncSessionStatus(` 只允许在 session_scope.go 出现一次。
func TestSessionStatusHasSingleWritePoint(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	hits := map[string]int{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if count := strings.Count(string(raw), "service.syncSessionStatus("); count > 0 {
			hits[name] = count
		}
	}
	if len(hits) != 1 || hits["session_scope.go"] != 1 {
		t.Fatalf("syncSessionStatus 必须只有一处调用且落在 session_scope.go，实际：%v", hits)
	}
}

type statusObservation struct {
	sessionID   string
	running     bool
	active      bool
	failureKind string
}
type statusRecorder struct {
	observations []statusObservation
	flushes      int
}

func (recorder *statusRecorder) ports() SessionStatusPorts {
	return SessionStatusPorts{
		NoteChat: func(sessionID string, running, active bool, failureKind string) bool {
			recorder.observations = append(recorder.observations, statusObservation{sessionID: sessionID, running: running, active: active, failureKind: failureKind})
			return true
		},
		Flush: func() error { recorder.flushes++; return nil },
	}
}
func newStatusService(viewSessionID string, ports SessionStatusPorts) *Service {
	core := &state.Core{}
	core.Snapshot.Session.ID = viewSessionID
	return &Service{serviceState: &serviceState{Core: core}, components: serviceComponents{sessionStatus: ports}}
}

// active 只对当前视图会话为真（账本 `!active` 判据的前提）；恒 true 会让未读静默归零。
func TestSyncSessionStatusPassesActiveOnlyForViewSession(t *testing.T) {
	recorder := &statusRecorder{}
	service := newStatusService("s-view", recorder.ports())
	service.syncSessionStatus("s-bg", model.ChatState{Running: false})
	service.syncSessionStatus("s-view", model.ChatState{Running: true})
	want := []statusObservation{{"s-bg", false, false, ""}, {"s-view", true, true, ""}}
	if len(recorder.observations) != len(want) || recorder.observations[0] != want[0] || recorder.observations[1] != want[1] {
		t.Fatalf("observation = %+v, want %+v", recorder.observations, want)
	}
	if recorder.flushes != 2 {
		t.Fatalf("账本已改变时应逐次落盘，实得 %d 次", recorder.flushes)
	}
}
func TestSyncSessionStatusWithoutNoteChatReturnsEarly(t *testing.T) {
	classified, flushed := 0, 0
	service := newStatusService("s-view", SessionStatusPorts{
		ModelFailureKind: func(err error) string { classified++; return "timeout" },
		Flush:            func() error { flushed++; return nil },
	})
	service.syncSessionStatus("s-bg", model.ChatState{Running: false, Error: "request timeout"})
	if classified != 0 || flushed != 0 {
		t.Fatalf("NoteChat 为空时应先早退：分类 %d 次、落盘 %d 次", classified, flushed)
	}
	var absent *Service
	absent.syncSessionStatus("s-bg", model.ChatState{Running: false})
}
func TestApplySettingsSnapshotAndDelta(t *testing.T) {
	service := &Service{serviceState: &serviceState{}}
	if !service.ApplySettingsSnapshot(2, json.RawMessage(`{"mode":"new"}`)) {
		t.Fatal("initial snapshot rejected")
	}
	if service.ApplySettingsSnapshot(1, json.RawMessage(`{"mode":"old"}`)) {
		t.Fatal("older snapshot accepted")
	}
	version, values := service.SettingsSnapshot()
	if version != 2 || string(values) != `{"mode":"new"}` {
		t.Fatalf("snapshot = %d %s", version, values)
	}
	if !service.ApplySettingsSnapshot(2, json.RawMessage(`{"session:s-1":{"effort":"low"}}`)) {
		t.Fatal("snapshot rejected")
	}
	if err := service.ApplySettingsDelta(dto.SettingsDelta{Scope: dto.SettingsSession, ScopeID: "s-1", FromVersion: 2, ToVersion: 3, Patch: json.RawMessage(`{"effort":"high","loop_limit":9}`)}); err != nil {
		t.Fatalf("delta: %v", err)
	}
	if err := service.ApplySettingsDelta(dto.SettingsDelta{Scope: dto.SettingsSession, ScopeID: "s-1", FromVersion: 2, ToVersion: 4, Patch: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("stale/non-contiguous delta accepted")
	}
	version, values = service.SettingsSnapshot()
	if version != 3 || !json.Valid(values) {
		t.Fatalf("settings = %d %s", version, values)
	}
	var scopes map[string]map[string]any
	if err := json.Unmarshal(values, &scopes); err != nil {
		t.Fatal(err)
	}
	if scopes["session:s-1"]["effort"] != "high" || scopes["session:s-1"]["loop_limit"] != float64(9) {
		t.Fatalf("merged session settings = %+v", scopes["session:s-1"])
	}
}
