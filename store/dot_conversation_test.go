package store

// dot_conversation_test.go —— T1：Dot 对话复用会话引擎，物理上落在
// `<数据根>/dots/<dot_id>/dots_message/`，不进 sessions-json（docs/arch/dots-storage-jurisdiction.md D1）。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

func openDotConversationRepository(t *testing.T) (*jsonRepository, string) {
	t.Helper()
	dataRoot := t.TempDir()
	sessionsRoot := filepath.Join(dataRoot, "sessions-json")
	repository, err := newJSONRepositoryWithLayout(sessionsRoot, storeroot.Settings{})
	if err != nil {
		t.Fatalf("open repository: %v", err)
	}
	t.Cleanup(func() { _ = repository.Close() })
	return repository, dataRoot
}

func TestDotConversationLivesUnderDotsMessageNotSessionsJSON(t *testing.T) {
	repository, dataRoot := openDotConversationRepository(t)
	ctx := context.Background()
	key := Key{ProjectID: storeroot.DotConversationProject("dot-abc123"), SessionID: "dot-conv-1"}
	created := time.Date(2026, 11, 23, 22, 0, 0, 0, time.UTC)

	if err := repository.WriteCommit(ctx, key, Commit{
		Events: []Event{
			{Seq: 1, MessageID: "u1", Role: "user", Kind: EventKindUserInput, Content: "你好 dot", CreatedAt: created},
			{Seq: 2, MessageID: "a1", Role: "assistant", Kind: EventKindLLM, Content: "收到", CreatedAt: created},
		},
		// 同引擎复用证据：压缩记录通道在 dot 对话上同样可写。
		CompactionRecords: []json.RawMessage{json.RawMessage(`{"summary":"dot"}`)},
	}); err != nil {
		t.Fatalf("WriteCommit(dot): %v", err)
	}

	guide := filepath.Join(dataRoot, "dots", "dot-abc123", "dots_message", "metadata", "guide.json")
	if _, err := os.Stat(guide); err != nil {
		t.Fatalf("dot 对话 guide 必须落在 dots/<id>/dots_message：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dataRoot, "dots", "dot-abc123", "dots_message", "compaction-records.jsonl")); err != nil {
		t.Fatalf("压缩记录应写进 dot 对话目录：%v", err)
	}
	// sessions-json 下不得出现任何 dot 痕迹（逐文件扫，不只看目录名）。
	sessionsRoot := filepath.Join(dataRoot, "sessions-json")
	_ = filepath.WalkDir(sessionsRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if strings.Contains(path, "guide.json") {
			t.Fatalf("sessions-json 下出现 guide.json：%s", path)
		}
		return nil
	})
	rows, err := repository.ReadEventTail(ctx, key, 1<<20, 100)
	if err != nil || len(rows) != 2 {
		t.Fatalf("dot 对话读回 = %d 行 err=%v，want 2", len(rows), err)
	}
}

func TestDotConversationInvalidDotIDNeverEscapesDotsRoot(t *testing.T) {
	repository, dataRoot := openDotConversationRepository(t)
	for _, bad := range []string{"dot:../evil", "dot:", "dot:dot-a/b", `dot:dot-a\b`} {
		dir := repository.sessionDir(Key{ProjectID: bad, SessionID: "s"})
		if strings.HasPrefix(dir, filepath.Join(dataRoot, "dots")) {
			t.Fatalf("非法 dot ID %q 映射进了 dots/：%s", bad, dir)
		}
		if !strings.HasPrefix(dir, filepath.Join(dataRoot, "sessions-json")) {
			t.Fatalf("非法 dot ID %q 应回落项目哈希目录：%s", bad, dir)
		}
	}
}
