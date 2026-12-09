package view_state

import (
	"encoding/json"
	"testing"
	"time"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func snapshotTestCoordinator() (*Coordinator, func()) {
	units := session.NewDomain()
	core := state.New(contract.Dependencies{})
	core.Snapshot = protocol.Snapshot{
		Revision: 3,
		Session:  protocol.SessionState{ID: "s-timeout"},
		Chat:     protocol.ChatState{Running: true},
		Conversation: []protocol.Message{{
			ID: "m1", Role: "user", Content: "raw",
		}},
	}
	return NewCoordinator(Deps{Core: core, Units: units}), units.Close
}

type snapshotResult struct {
	snapshot protocol.Snapshot
	err      error
}

func runSnapshotAsync(application *SnapshotApplication) <-chan snapshotResult {
	done := make(chan snapshotResult, 1)
	go func() {
		snapshot, err := application.Snapshot()
		done <- snapshotResult{snapshot: snapshot, err: err}
	}()
	return done
}

// TestFrontendSnapshotBoardTimeoutDegrades 钉住看板阶段的降级：
// Boards 阻塞时，快照必须在预算内返回"todo 留空 + degraded 标记"，
// 而不是把调用方挂在 board actor 上。
func TestFrontendSnapshotBoardTimeoutDegrades(t *testing.T) {
	coordinator, closeUnits := snapshotTestCoordinator()
	defer closeUnits()
	block := make(chan struct{})
	defer close(block)
	application := NewSnapshotApplication(coordinator, SnapshotDeps{
		Boards: func(string) []protocol.BoardSnapshot {
			<-block
			return []protocol.BoardSnapshot{{SessionID: "s-timeout", Board: protocol.BoardTodo}}
		},
	})

	select {
	case got := <-runSnapshotAsync(application):
		if got.err != nil {
			t.Fatalf("Snapshot() error = %v", got.err)
		}
		boards := got.snapshot.Runtime.Boards
		if len(boards) != 1 || boards[0].Board != protocol.BoardTodo {
			t.Fatalf("降级快照应留一张空的 todo 看板，实际 %+v", boards)
		}
		if len(boards[0].Rows) != 0 {
			t.Fatalf("降级快照的 todo 行必须留空，实际 %+v", boards[0].Rows)
		}
		var payload map[string]any
		if err := json.Unmarshal(boards[0].Payload, &payload); err != nil {
			t.Fatalf("degraded payload 不是 JSON：%v (%s)", err, boards[0].Payload)
		}
		if payload["degraded"] != true {
			t.Fatalf("降级标记缺失：%+v", payload)
		}
		if len(got.snapshot.Conversation) != 1 || got.snapshot.Conversation[0].Content != "raw" {
			t.Fatalf("看板降级不该影响会话内容：%+v", got.snapshot.Conversation)
		}
	case <-time.After(1200 * time.Millisecond):
		t.Fatal("Snapshot 被阻塞的 board 阶段挂住（预算/降级未生效）")
	}
}

// TestFrontendSnapshotAnnotateTimeoutKeepsRawConversation 钉住注解阶段的降级：
// Annotate 阻塞时返回未注解的原始消息，且不挂住调用方。
func TestFrontendSnapshotAnnotateTimeoutKeepsRawConversation(t *testing.T) {
	coordinator, closeUnits := snapshotTestCoordinator()
	defer closeUnits()
	block := make(chan struct{})
	defer close(block)
	application := NewSnapshotApplication(coordinator, SnapshotDeps{
		Annotate: func(_ string, messages []protocol.Message, _ bool) []protocol.Message {
			<-block
			messages[0].Content = "annotated"
			return messages
		},
	})

	select {
	case got := <-runSnapshotAsync(application):
		if got.err != nil {
			t.Fatalf("Snapshot() error = %v", got.err)
		}
		if len(got.snapshot.Conversation) != 1 || got.snapshot.Conversation[0].Content != "raw" {
			t.Fatalf("注解超时应保留原始消息，实际 %+v", got.snapshot.Conversation)
		}
	case <-time.After(1200 * time.Millisecond):
		t.Fatal("Snapshot 被阻塞的 annotate 阶段挂住（预算/降级未生效）")
	}
}
