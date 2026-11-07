package sessiondapp

import (
	"encoding/json"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

func TestLiveSourceSeqUsesBoardDurableWatermark(t *testing.T) {
	payload, err := json.Marshal(protocol.BoardChanged{
		Board: protocol.BoardTask, PersistedSeq: 17, Mutation: protocol.BoardMutationReset,
	})
	if err != nil {
		t.Fatal(err)
	}
	if seq := liveSourceSeq(kernelevent.Event{
		Kind: kernelevent.EventBoardChanged, Payload: payload,
	}); seq != 17 {
		t.Fatalf("board source seq = %d, want 17", seq)
	}
	if seq := liveSourceSeq(kernelevent.Event{
		Kind: kernelevent.EventRuntimeChanged, Payload: json.RawMessage(`{"persisted_seq":99}`),
	}); seq != 0 {
		t.Fatalf("non-board source seq = %d, want 0", seq)
	}
}
