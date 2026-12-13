package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestReadMessageRowsFilePooledBufferDoesNotAliasReturnedRows(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "message_1_2.jsonl")
	pathB := filepath.Join(dir, "message_3_4.jsonl")

	rowsA := []protocol.TranscriptEvent{
		{Seq: 1, Role: "user", Content: strings.Repeat("alpha-", 200)},
		{Seq: 2, Role: "assistant", Content: strings.Repeat("beta-", 200)},
	}
	rowsB := []protocol.TranscriptEvent{
		{Seq: 3, Role: "user", Content: strings.Repeat("gamma-", 200)},
		{Seq: 4, Role: "assistant", Content: strings.Repeat("delta-", 200)},
	}
	if err := AppendMessageRows(pathA, rowsA); err != nil {
		t.Fatalf("AppendMessageRows A: %v", err)
	}
	if err := AppendMessageRows(pathB, rowsB); err != nil {
		t.Fatalf("AppendMessageRows B: %v", err)
	}

	gotA, err := ReadMessageRowsAt(pathA, 0, nil)
	if err != nil {
		t.Fatalf("ReadMessageRowsAt A: %v", err)
	}
	gotB, err := ReadMessageRowsAt(pathB, 0, nil)
	if err != nil {
		t.Fatalf("ReadMessageRowsAt B: %v", err)
	}
	if len(gotA) != 2 || gotA[0].Content != rowsA[0].Content || gotA[1].Content != rowsA[1].Content {
		t.Fatalf("gotA corrupted after second pooled read: %+v", gotA)
	}
	if len(gotB) != 2 || gotB[0].Content != rowsB[0].Content || gotB[1].Content != rowsB[1].Content {
		t.Fatalf("gotB mismatch: %+v", gotB)
	}

	// Verify partial offset read + empty file.
	infoA, err := os.Stat(pathA)
	if err != nil {
		t.Fatalf("Stat A: %v", err)
	}
	if err := AppendMessageRows(pathA, []protocol.TranscriptEvent{{Seq: 5, Role: "user", Content: "tail"}}); err != nil {
		t.Fatalf("AppendMessageRows tail: %v", err)
	}
	tail, err := ReadMessageRowsAt(pathA, infoA.Size(), nil)
	if err != nil {
		t.Fatalf("ReadMessageRowsAt offset: %v", err)
	}
	if len(tail) != 1 || tail[0].Seq != 5 || tail[0].Content != "tail" {
		t.Fatalf("tail = %+v, want seq=5", tail)
	}
}
