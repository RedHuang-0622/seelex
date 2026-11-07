package foundation

import (
	"context"
	"errors"
	"testing"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

type testFact struct {
	key          string
	row          model.WorkItem
	activeSeq    uint64
	persistedSeq uint64
}

func TestActorSerializesIdempotencySnapshotAndClose(t *testing.T) {
	board := NewActor("s-1", model.BoardTodo,
		func(_ *State, fact testFact) (Change, error) {
			return Change{Mutation: model.BoardMutationUpsert, Rows: []model.WorkItem{fact.row}}, nil
		},
		func(fact testFact) string { return fact.key },
		func(fact testFact) Change {
			return Change{ActiveSeq: fact.activeSeq, PersistedSeq: fact.persistedSeq}
		},
	)
	fact := testFact{key: "same", row: model.WorkItem{ID: "todo:1", Task: "one"}}
	changed, applied, err := board.Apply(context.Background(), fact)
	if err != nil || !applied || changed.Revision != 1 || len(changed.Rows) != 1 {
		t.Fatalf("first apply = %+v/%v/%v", changed, applied, err)
	}
	_, applied, err = board.Apply(context.Background(), fact)
	if err != nil || applied {
		t.Fatalf("duplicate apply = %v/%v", applied, err)
	}
	snapshot, err := board.Snapshot(context.Background())
	if err != nil || snapshot.Revision != 1 || len(snapshot.Rows) != 1 {
		t.Fatalf("snapshot = %+v/%v", snapshot, err)
	}
	_, applied, err = board.Apply(context.Background(), testFact{
		key: "same", row: model.WorkItem{ID: "todo:1", Task: "one"}, persistedSeq: 4,
	})
	if err != nil || !applied {
		t.Fatalf("duplicate content with newer durable watermark = %v/%v", applied, err)
	}
	snapshot, err = board.Snapshot(context.Background())
	if err != nil || snapshot.Revision != 2 || snapshot.PersistedSeq != 4 || len(snapshot.Rows) != 1 {
		t.Fatalf("watermark snapshot = %+v/%v", snapshot, err)
	}
	_, applied, err = board.Apply(context.Background(), testFact{
		key: "same", row: model.WorkItem{ID: "todo:1", Task: "one"}, persistedSeq: 4,
	})
	if err != nil || applied {
		t.Fatalf("exact replay after watermark = %v/%v", applied, err)
	}
	board.Close()
	if _, _, err := board.Apply(context.Background(), testFact{key: "after"}); !errors.Is(err, ErrBoardClosed) {
		t.Fatalf("apply after close = %v", err)
	}
}
