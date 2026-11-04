package sessiondapp

import (
	"context"
	"os"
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
