package cold_test

import (
	cold "github.com/RedHuang-0622/seelex/application/session/cold"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"testing"
)

func TestSessionColdActivationPreparesActiveSession(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	unit.SetCancel(func() {})
	snapshot := model.Snapshot{Session: model.SessionState{ID: "session-a", Status: model.SessionStatusRestoring}}
	var calls []string
	activation := cold.NewActivation(cold.ActivationDeps{
		ClearRestoring: func(sessionID string) { calls = append(calls, "clear:"+sessionID) },
		ViewIntent:     func(string) uint64 { return 9 },
		TitleFromHistory: func([]contract.EngineMessage) string {
			return "legacy title"
		},
		SetActive: func(sessionID string) { calls = append(calls, "active:"+sessionID) },
		UnitFor:   func(string) *sessioncase.SessionUnit { return unit },
		ApplyStoredProfile: func(sessionID, tier string) {
			calls = append(calls, "tier:"+tier)
		},
		SetTitle: func(sessionID string, title model.SessionTitle) {
			calls = append(calls, "title:"+title.Value+":"+title.Source)
		},
	})
	record := model.SessionRecord{Title: model.SessionTitle{Value: "record title", Source: "first_request"}}

	got := activation.PrepareLocked(
		"session-a", 9, &snapshot,
		[]contract.EngineMessage{{Role: "user", Content: "one"}},
		record, true, "auto",
	)

	if !got.MayActivate || got.Name != "record title" {
		t.Fatalf("activation = %+v", got)
	}
	if snapshot.Session.Name != "record title" || snapshot.Session.ID != "session-a" {
		t.Fatalf("snapshot session = %+v", snapshot.Session)
	}
	if unit.CancelFunc() != nil {
		t.Fatal("cold activation must clear cancel")
	}
	want := []string{"clear:session-a", "active:session-a", "tier:auto", "title:record title:first_request"}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for index := range want {
		if calls[index] != want[index] {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	}
}

// 冷恢复可能只拿到尾部窗口，history 的首条 user 行不一定是会话第一问。
// record 已有持久标题时，activation 不得先把 history 猜名写穿；否则一旦
// title 写入实现是 first-write-wins，尾部问题就会永久覆盖用户第一问。
func TestSessionColdActivationDoesNotWriteHistoryTitleBeforeRecordTitle(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-title")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := model.Snapshot{Session: model.SessionState{ID: "session-title", Status: model.SessionStatusRestoring}}
	var titleWrites []model.SessionTitle
	activation := cold.NewActivation(cold.ActivationDeps{
		ClearRestoring: func(string) {},
		ViewIntent:     func(string) uint64 { return 1 },
		TitleFromHistory: func([]contract.EngineMessage) string {
			return "尾部窗口里的第三问"
		},
		SetActive:          func(string) {},
		UnitFor:            func(string) *sessioncase.SessionUnit { return unit },
		ApplyStoredProfile: func(string, string) {},
		SetTitle: func(_ string, title model.SessionTitle) {
			titleWrites = append(titleWrites, title)
		},
	})

	got := activation.PrepareLocked(
		"session-title", 1, &snapshot,
		[]contract.EngineMessage{{Role: "user", Content: "尾部窗口里的第三问"}},
		model.SessionRecord{Title: model.SessionTitle{Value: "你有 computer use 的能力吗？", Source: "first_request"}},
		true, "auto",
	)

	if got.Name != "你有 computer use 的能力吗？" || snapshot.Session.Name != got.Name {
		t.Fatalf("activation title = %q snapshot=%q, want durable record title", got.Name, snapshot.Session.Name)
	}
	if len(titleWrites) != 1 || titleWrites[0].Value != "你有 computer use 的能力吗？" {
		t.Fatalf("title writes = %+v, want only the durable record title", titleWrites)
	}
}

func TestSessionColdActivationKeepsViewWhenEpochOrTargetChanged(t *testing.T) {
	tests := []struct {
		name   string
		epoch  uint64
		viewID string
	}{
		{name: "old-epoch", epoch: 8, viewID: "session-a"},
		{name: "view-moved", epoch: 9, viewID: "session-b"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			unit, err := sessioncase.NewSessionUnit("session-a")
			if err != nil {
				t.Fatal(err)
			}
			snapshot := model.Snapshot{Session: model.SessionState{ID: test.viewID, Name: "current"}}
			activation := cold.NewActivation(cold.ActivationDeps{
				ClearRestoring:     func(string) {},
				ViewIntent:         func(string) uint64 { return 9 },
				TitleFromHistory:   func([]contract.EngineMessage) string { return "legacy" },
				SetActive:          func(string) { t.Fatal("superseded load must not activate") },
				UnitFor:            func(string) *sessioncase.SessionUnit { return unit },
				ApplyStoredProfile: func(string, string) {},
				SetTitle:           func(string, model.SessionTitle) {},
			})

			got := activation.PrepareLocked("session-a", test.epoch, &snapshot, nil, model.SessionRecord{}, false, "")

			if got.MayActivate {
				t.Fatal("superseded load must not activate")
			}
			if snapshot.Session.ID != test.viewID || snapshot.Session.Name != "current" {
				t.Fatalf("view snapshot changed: %+v", snapshot.Session)
			}
		})
	}
}
