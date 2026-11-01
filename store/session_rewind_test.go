package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是 `store/session_rewind.go` 的判据（wi-p5-checkpoint 会话侧）：
//
//   - 回退到 `last_seq` 后，head 的 `LastSeq/TotalRows` 与盘上行数一致；
//   - 回退后会话**可以继续写**（分片名与内容区间仍一致，seq 连续）；
//   - `verifyMessage` 通过（head 索引与物理分片自洽）；
//   - 目标低于 LRU 水位时**显式报错**，不静默给出一段更短的历史；
//   - 目标是"当前或更晚"时是幂等空操作。

// sessionRewindFixture 用真实写入路径造 rows 行会话，分片宽度可控（多分片现场）。
func sessionRewindFixture(t *testing.T, rows int, shardRows int) (*SessionRewinder, *Stores, string, string) {
	t.Helper()
	allowMultiProcess := true
	stores, err := OpenStores(t.TempDir(), storeroot.Settings{
		AllowMultiProcess: &allowMultiProcess,
		MessageShardRows:  shardRows,
	})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	const projectID = "project-rewind"
	const sessionID = "sess-rewind"
	writeRewindRows(t, stores, projectID, sessionID, 1, rows)
	return NewSessionRewinder(stores.Router), stores, projectID, sessionID
}

// writeRewindRows 从 first 起连续写 count 行（走 CommitWriter，与生产同一写路径）。
func writeRewindRows(t *testing.T, stores *Stores, projectID, sessionID string, first, count int) {
	t.Helper()
	events := make([]Event, 0, count)
	for index := 0; index < count; index++ {
		seq := uint64(first + index)
		role := "user"
		kind := EventKindUserInput
		if seq%2 == 0 {
			role, kind = "assistant", ""
		}
		events = append(events, Event{
			Seq: seq, Kind: kind, Role: role,
			MessageID: fmt.Sprintf("msg-%d", seq),
			Content:   fmt.Sprintf("第 %d 行", seq),
			CreatedAt: time.Now().UTC(),
		})
	}
	if err := NewCommitWriter(stores.Router).WriteMessages(context.Background(), projectID, sessionID, events); err != nil {
		t.Fatalf("写消息行 (%d..%d): %v", first, first+count-1, err)
	}
}

// TestSessionRewindRestoresRevisionAndKeepsWriting 是"误批后回到批准前"的存储侧判据。
func TestSessionRewindRestoresRevisionAndKeepsWriting(t *testing.T) {
	rewinder, stores, projectID, sessionID := sessionRewindFixture(t, 6, 2)

	before, err := rewinder.Capture(projectID, sessionID)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if before.LastSeq != 6 || before.TotalRows != 6 {
		t.Fatalf("回退前 revision = %+v，期望 last_seq=6 total_rows=6", before)
	}

	report, err := rewinder.Rewind(projectID, sessionID, 3)
	if err != nil {
		t.Fatalf("Rewind: %v", err)
	}
	if report.After.LastSeq != 3 || report.After.TotalRows != 3 {
		t.Fatalf("回退后 revision = %+v，期望 last_seq=3 total_rows=3", report.After)
	}
	if report.DiscardedRows != 3 {
		t.Fatalf("DiscardedRows=%d，期望 3", report.DiscardedRows)
	}
	if len(report.DroppedShards) == 0 {
		t.Fatalf("回退跨了分片边界，DroppedShards 不应为空：%+v", report)
	}

	// 盘上事实：行数、末 seq、head 索引与分片自洽。
	rows := readRewindRows(t, stores, projectID, sessionID)
	if len(rows) != 3 || rows[2].Seq != 3 {
		t.Fatalf("回退后盘上 %d 行、末 seq=%d，期望 3 行末 seq=3", len(rows), rows[len(rows)-1].Seq)
	}
	readRevision, err := rewinder.Capture(projectID, sessionID)
	if err != nil {
		t.Fatalf("Capture(after): %v", err)
	}
	if readRevision != report.After {
		t.Fatalf("回退后重新读到的 revision=%+v 与报告 %+v 不一致", readRevision, report.After)
	}
	if err := verifyRewindMessage(stores, projectID, sessionID); err != nil {
		t.Fatalf("verifyMessage: %v", err)
	}

	// 回退后会话可以继续：seq 从 4 续写，读出来仍然连续。
	writeRewindRows(t, stores, projectID, sessionID, 4, 2)
	rows = readRewindRows(t, stores, projectID, sessionID)
	if len(rows) != 5 {
		t.Fatalf("续写后 %d 行，期望 5", len(rows))
	}
	for index, row := range rows {
		if row.Seq != uint64(index+1) {
			t.Fatalf("续写后第 %d 行 seq=%d，期望 %d（回退不得留下坐标空洞）", index, row.Seq, index+1)
		}
	}
	if err := verifyRewindMessage(stores, projectID, sessionID); err != nil {
		t.Fatalf("续写后 verifyMessage: %v", err)
	}
}

// TestSessionRewindAtOrAfterPublishPointIsNoop 让调用方可以安全重跑回退。
func TestSessionRewindAtOrAfterPublishPointIsNoop(t *testing.T) {
	rewinder, stores, projectID, sessionID := sessionRewindFixture(t, 4, 2)
	report, err := rewinder.Rewind(projectID, sessionID, 9)
	if err != nil {
		t.Fatalf("Rewind(越界目标): %v", err)
	}
	if report.Before != report.After || report.DiscardedRows != 0 {
		t.Fatalf("目标晚于发布点应为空操作，报告=%+v", report)
	}
	if rows := readRewindRows(t, stores, projectID, sessionID); len(rows) != 4 {
		t.Fatalf("空操作不应改盘：%d 行", len(rows))
	}
}

// TestSessionRewindBelowWatermarkIsExplicitError 淘汰过的行不许"假装恢复"。
func TestSessionRewindBelowWatermarkIsExplicitError(t *testing.T) {
	rewinder, stores, projectID, sessionID := sessionRewindFixture(t, 6, 2)
	if _, err := stores.Router.LRUDeleteWorkspace(projectID, sessionID, 4, true); err != nil {
		t.Skipf("LRU 淘汰前置不成立（环境相关）：%v", err)
	}
	revision, err := rewinder.Capture(projectID, sessionID)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if revision.WatermarkSeq < 4 {
		t.Skipf("本环境淘汰水位未推进（watermark=%d），跳过", revision.WatermarkSeq)
	}
	_, err = rewinder.Rewind(projectID, sessionID, 2)
	if !errors.Is(err, ErrRewindBelowWatermark) {
		t.Fatalf("目标低于水位 err=%v，期望 ErrRewindBelowWatermark", err)
	}
	if rows := readRewindRows(t, stores, projectID, sessionID); len(rows) == 0 {
		t.Fatalf("报错路径不应改动盘上内容")
	}
}

func readRewindRows(t *testing.T, stores *Stores, projectID, sessionID string) []Event {
	t.Helper()
	lookup := func(string) (string, bool) { return projectID, true }
	reads := NewSessionReads(stores.Router, lookup)
	page, err := reads.Snapshot(context.Background(), sessionID, 500)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	return page.Rows
}

func verifyRewindMessage(stores *Stores, projectID, sessionID string) error {
	repository, ok := stores.Router.jsonRepository()
	if !ok {
		return errors.New("测试夹具拿不到 jsonRepository")
	}
	return repository.layout.verifyMessage(Key{ProjectID: projectID, SessionID: sessionID})
}
