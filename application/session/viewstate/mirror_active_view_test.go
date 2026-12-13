package view_state

import (
	"fmt"
	"testing"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func newMirrorTestCoordinator(tb testing.TB, sessionID string, msgCount int) (*Coordinator, *session.SessionUnit) {
	tb.Helper()
	core := state.New(contract.Dependencies{})
	units := session.NewDomain()
	tb.Cleanup(units.Close)

	unit, err := session.NewSessionUnit(sessionID)
	if err != nil {
		tb.Fatal(err)
	}
	units.Register(unit)
	units.SetActive(sessionID)

	coord := NewCoordinator(Deps{
		Core:             core,
		Units:            units,
		CurrentSessionID: func() string { return sessionID },
	})

	msgs := make([]protocol.Message, msgCount)
	for i := range msgs {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs[i] = protocol.Message{
			ID:      fmt.Sprintf("message-%d", i+1),
			Role:    role,
			Content: fmt.Sprintf("msg-%d", i+1),
		}
	}
	readFiles := make([]protocol.ReadFileRef, 16)
	for i := range readFiles {
		readFiles[i] = protocol.ReadFileRef{Path: fmt.Sprintf("pkg/f%d.go", i)}
	}

	coord.ViewMu.Lock()
	coord.Snapshot.Session.ID = sessionID
	coord.SessionViewMutateLocked(sessionID, func(v *session.View) {
		v.Conversation = msgs
		v.ReadFiles = readFiles
		v.TotalMessages = len(msgs)
	})
	coord.MirrorActiveViewLocked()
	coord.ViewMu.Unlock()
	return coord, unit
}

func TestMirrorActiveViewIsolationAndZeroAllocReuse(t *testing.T) {
	const sid = "session-mirror-test"
	coord, unit := newMirrorTestCoordinator(t, sid, 200)

	// SnapshotView must be isolated from subsequent mutations to view and mirrored snapshot.
	snapBefore := coord.SnapshotView()
	if len(snapBefore.Conversation) != 200 || snapBefore.Conversation[199].Content != "msg-200" {
		t.Fatalf("unexpected initial snapshot: len=%d last=%q", len(snapBefore.Conversation), snapBefore.Conversation[199].Content)
	}

	// Mutating unit.View.Conversation must NOT mutate coord.Snapshot.Conversation before mirror.
	unit.View.Mutate(func(v *session.View) {
		v.Conversation[199].Content = "updated-tail"
	})
	coord.ViewMu.RLock()
	stillOld := coord.Snapshot.Conversation[199].Content
	coord.ViewMu.RUnlock()
	if stillOld != "msg-200" {
		t.Fatalf("View mutation leaked into Snapshot before mirror: got %q, want msg-200", stillOld)
	}

	// Repeated MirrorActiveViewLocked must reuse Snapshot.Conversation & Snapshot.ReadFiles with 0 allocs.
	allocs := testing.AllocsPerRun(50, func() {
		coord.ViewMu.Lock()
		coord.MirrorActiveViewLocked()
		coord.ViewMu.Unlock()
	})
	if allocs != 0 {
		t.Fatalf("MirrorActiveViewLocked allocs = %v, want 0", allocs)
	}

	// Mirrored snapshot now has updated tail, while snapBefore remains untouched.
	snapAfter := coord.SnapshotView()
	if snapAfter.Conversation[199].Content != "updated-tail" {
		t.Fatalf("after mirror: got %q, want updated-tail", snapAfter.Conversation[199].Content)
	}
	if snapBefore.Conversation[199].Content != "msg-200" {
		t.Fatalf("earlier SnapshotView mutated: got %q, want msg-200", snapBefore.Conversation[199].Content)
	}

	// SetReadFilesFor and SetReviewRequestForLocked update only their fields without reallocating Conversation.
	newFiles := []protocol.ReadFileRef{{Path: "a.go"}, {Path: "b.go"}}
	coord.ViewMu.Lock()
	convCapBefore := cap(coord.Snapshot.Conversation)
	coord.SetReadFilesFor(sid, newFiles)
	newFiles[0].Path = "mutated-by-caller.go"
	coord.SetReviewRequestForLocked(sid, &dto.ReviewRequest{RequestID: "rev-1"})
	convCapAfter := cap(coord.Snapshot.Conversation)
	coord.ViewMu.Unlock()
	if convCapBefore != convCapAfter {
		t.Fatalf("SetReadFilesFor/SetReviewRequestForLocked changed Conversation cap: %d -> %d", convCapBefore, convCapAfter)
	}
	snapMeta := coord.SnapshotView()
	if len(snapMeta.ReadFiles) != 2 || snapMeta.ReadFiles[0].Path != "a.go" {
		t.Fatalf("ReadFiles isolation broken: %+v", snapMeta.ReadFiles)
	}
	if snapMeta.ReviewRequest == nil || snapMeta.ReviewRequest.RequestID != "rev-1" {
		t.Fatalf("ReviewRequest not mirrored: %+v", snapMeta.ReviewRequest)
	}

	// Shrinking drastically releases over-provisioned backing array; clearing sets nil.
	coord.ViewMu.Lock()
	coord.SessionViewMutateLocked(sid, func(v *session.View) {
		v.Conversation = v.Conversation[:5]
		v.TotalMessages = 5
	})
	coord.MirrorActiveViewLocked()
	shrunkCap := cap(coord.Snapshot.Conversation)
	shrunkLen := len(coord.Snapshot.Conversation)
	coord.SessionViewMutateLocked(sid, func(v *session.View) {
		v.Conversation = nil
		v.TotalMessages = 0
	})
	coord.MirrorActiveViewLocked()
	cleared := coord.Snapshot.Conversation
	coord.ViewMu.Unlock()

	if shrunkLen != 5 || shrunkCap > 64 {
		t.Fatalf("expected over-provisioned buffer to shrink: len=%d cap=%d", shrunkLen, shrunkCap)
	}
	if cleared != nil {
		t.Fatalf("expected nil Conversation when view cleared, got len=%d cap=%d", len(cleared), cap(cleared))
	}
}

func BenchmarkMirrorActiveViewLocked(b *testing.B) {
	for _, n := range []int{200, 1000} {
		b.Run(fmt.Sprintf("msgs-%d", n), func(b *testing.B) {
			coord, _ := newMirrorTestCoordinator(b, "bench-mirror", n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				coord.ViewMu.Lock()
				coord.MirrorActiveViewLocked()
				coord.ViewMu.Unlock()
			}
		})
	}
}
