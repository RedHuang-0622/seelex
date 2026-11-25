package sessiondapp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestInflightClearSurvivesConcurrentReader 断言：只要占用是暂时的，Clear 就必须成功。
func TestInflightClearSurvivesConcurrentReader(t *testing.T) {
	store := FileInflightStore{DataRoot: t.TempDir()}
	mark := InflightMark{SessionID: "s-retry", TurnID: "turn-1"}
	if err := store.RecordStart(context.Background(), mark); err != nil {
		t.Fatalf("RecordStart: %v", err)
	}

	path := InflightPath(store.DataRoot, mark.SessionID)
	holder, err := os.Open(path)
	if err != nil {
		t.Fatalf("打开标记失败: %v", err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = holder.Close()
	}()

	if err := store.Clear(context.Background(), mark.SessionID, mark.TurnID); err != nil {
		t.Fatalf("占用解除后 Clear 必须成功，得到 %v", err)
	}
	if _, exists, readErr := ReadInflight(store.DataRoot, mark.SessionID); readErr != nil {
		t.Fatalf("读标记失败: %v", readErr)
	} else if exists {
		t.Fatal("Clear 之后标记必须不存在")
	}
}

// TestInflightClearIsIdempotent 断言：标记本来就不在时 Clear 不算失败。
func TestInflightClearIsIdempotent(t *testing.T) {
	store := FileInflightStore{DataRoot: t.TempDir()}
	if err := store.Clear(context.Background(), "s-absent", "turn-x"); err != nil {
		t.Fatalf("缺文件时 Clear 必须成功（幂等），得到 %v", err)
	}
}

// TestInflightReadsAndClearsLegacySessiondDir 验证 M3：优先写 runtime/inflight/，
// 读时兼容回退旧 sessiond/inflight/，Clear 时两处同时清理。
func TestInflightReadsAndClearsLegacySessiondDir(t *testing.T) {
	root := t.TempDir()
	legacy := LegacyInflightPath(root, "s-legacy")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	if err := os.WriteFile(legacy, []byte(`{"session_id":"s-legacy","turn_id":"turn-old"}`), 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	mark, ok, err := ReadInflight(root, "s-legacy")
	if err != nil || !ok || mark.TurnID != "turn-old" {
		t.Fatalf("ReadInflight legacy = (%+v, %v, %v)", mark, ok, err)
	}
	store := FileInflightStore{DataRoot: root}
	if err := store.Clear(context.Background(), "s-legacy", "turn-old"); err != nil {
		t.Fatalf("Clear legacy: %v", err)
	}
	if _, exists, err := ReadInflight(root, "s-legacy"); err != nil || exists {
		t.Fatalf("after Clear, ReadInflight = (%v, %v), want absent", exists, err)
	}
}
