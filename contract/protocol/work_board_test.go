package model

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestBoardKindsAndMutationsAreClosedVocabularies(t *testing.T) {
	wantKinds := []BoardKind{BoardTodo, BoardTask, BoardSubagent, BoardTeamwork}
	if got := BoardKinds(); !reflect.DeepEqual(got, wantKinds) {
		t.Fatalf("BoardKinds() = %v, want %v", got, wantKinds)
	}
	for _, kind := range wantKinds {
		if !kind.IsKnown() {
			t.Errorf("board kind %q should be known", kind)
		}
	}
	if BoardKind("unknown").IsKnown() {
		t.Fatal("unknown board kind must be rejected")
	}
	for _, mutation := range []BoardMutation{BoardMutationUpsert, BoardMutationRemove, BoardMutationReset} {
		if !mutation.IsKnown() {
			t.Errorf("mutation %q should be known", mutation)
		}
	}
	if BoardMutation("unknown").IsKnown() {
		t.Fatal("unknown board mutation must be rejected")
	}
}

func TestBoardChangedWireCarriesBothWatermarks(t *testing.T) {
	changed := BoardChanged{
		SessionID:       "s-1",
		Board:           BoardTodo,
		BatchID:         "req-1",
		Revision:        7,
		ActiveSeq:       41,
		CauseSeq:        41,
		PersistedSeq:    39,
		CauseToolCallID: "call-1",
		Mutation:        BoardMutationUpsert,
		Rows:            []WorkItem{{ID: "todo:1", Task: "write tests"}},
	}
	data, err := json.Marshal(changed)
	if err != nil {
		t.Fatalf("marshal BoardChanged: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatalf("unmarshal BoardChanged wire: %v", err)
	}
	for _, key := range []string{
		"session_id", "board", "batch_id", "revision", "active_seq",
		"cause_seq", "persisted_seq", "cause_tool_call_id", "mutation", "rows",
	} {
		if _, ok := wire[key]; !ok {
			t.Errorf("wire is missing %q: %s", key, data)
		}
	}
}

func TestBoardClonesDoNotShareRows(t *testing.T) {
	changed := BoardChanged{Rows: []WorkItem{{
		ID:           "task:1",
		Dependencies: []string{"task:0"},
		Trace:        []WorkTracePoint{{Status: "running"}},
	}}}
	cloned := CloneBoardChanged(changed)
	cloned.Rows[0].Dependencies[0] = "changed"
	cloned.Rows[0].Trace[0].Status = "done"
	if changed.Rows[0].Dependencies[0] != "task:0" || changed.Rows[0].Trace[0].Status != "running" {
		t.Fatal("CloneBoardChanged shared nested row state")
	}

	snapshot := BoardSnapshot{Rows: changed.Rows}
	clonedSnapshot := CloneBoardSnapshot(snapshot)
	clonedSnapshot.Rows[0].Trace[0].Status = "failed"
	if snapshot.Rows[0].Trace[0].Status == "failed" {
		t.Fatal("CloneBoardSnapshot shared nested row state")
	}
}

func TestWorkTableViewCarriesDomainBoards(t *testing.T) {
	view := WorkTableView{
		Revision: 3,
		Boards: []BoardSnapshot{{
			SessionID: "s-1",
			Board:     BoardSubagent,
			Rows:      []WorkItem{{ID: "subagent:1"}},
		}},
		SubAgentTree: []dto.SubAgentTreeNode{{ID: "subagent:1"}},
	}
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal WorkTableView: %v", err)
	}
	var decoded WorkTableView
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal WorkTableView: %v", err)
	}
	if len(decoded.Boards) != 1 || decoded.Boards[0].Board != BoardSubagent {
		t.Fatalf("decoded boards = %+v", decoded.Boards)
	}
}
