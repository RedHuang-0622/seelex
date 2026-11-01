package decision

import (
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application/hitl/checkpoint"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storedecision "github.com/RedHuang-0622/seelex/store/decision"
)

func checkpointEntry(decisionID string) checkpoint.LedgerEntry {
	at := time.UnixMilli(1_762_000_000_000)
	point := checkpoint.Point{
		ID:        "cp-20261102T021000",
		CreatedAt: at.Add(-5 * time.Minute),
		Actor:     "user",
		Reason:    "批准前自动立点",
		Worktree: checkpoint.WorktreePoint{
			Root:   "G:/work/tree",
			Ref:    "refs/seelex/checkpoints/cp-20261102T021000",
			Commit: "1111111aaaa",
			Base:   "2222222bbbb",
			Status: []string{"M backend/tool/registry/async_exec.go"},
		},
		Session: checkpoint.Revision{ProjectID: "seelex", SessionID: "sess-split", LastSeq: 42, TotalRows: 900},
	}
	return checkpoint.LedgerEntry{
		DecisionID: decisionID,
		At:         at,
		Actor:      "主理人",
		Kind:       "checkpoint.rollback",
		Option:     "rollback",
		Reason:     "批错了包",
		Outcome:    "restored",
		RollbackOf: point.ID,
		DurationNS: int64(1200 * time.Millisecond),
		Checkpoint: point,
		Worktree: checkpoint.RestoreReport{
			HeadBefore:         "3333333cccc",
			HeadAfter:          "2222222bbbb",
			StatusBefore:       []string{"M backend/tool/registry/async_exec.go"},
			StatusAfter:        nil,
			DiscardedCommits:   1,
			RemovedUntracked:   []string{"backend/tool/registry/async_payload.go"},
			PreservedUntracked: []string{"notes/draft.md"},
		},
		Session: func() struct {
			Before checkpoint.Revision `json:"before"`
			After  checkpoint.Revision `json:"after"`
		} {
			var session struct {
				Before checkpoint.Revision `json:"before"`
				After  checkpoint.Revision `json:"after"`
			}
			session.Before = checkpoint.Revision{ProjectID: "seelex", SessionID: "sess-split", LastSeq: 47, TotalRows: 905}
			session.After = checkpoint.Revision{ProjectID: "seelex", SessionID: "sess-split", LastSeq: 42, TotalRows: 900}
			return session
		}(),
	}
}

// TestCheckpointRecorderWritesBothRows：一次回退 = 决策账本里两行（恢复点坐标 +
// 回退裁决），且回退行指得动那个点——这样审计才能回答"退回到哪个点"。
func TestCheckpointRecorderWritesBothRows(t *testing.T) {
	root := t.TempDir()
	recorder := CheckpointRecorder{Ledger: storedecision.NewLedger(root)}

	ledgerID, err := recorder.Append(checkpointEntry("decision-1"))
	if err != nil {
		t.Fatalf("回退入账失败: %v", err)
	}
	if ledgerID != "decision-1" {
		t.Fatalf("回执 ID = %q，want decision-1", ledgerID)
	}
	rows, err := storedecision.ReadAll(root)
	if err != nil {
		t.Fatalf("读账本: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("应写两行（point + rollback），实际 %d：%+v", len(rows), rows)
	}
	point, rollback := rows[0], rows[1]
	if point.Kind != dto.DecisionKindCheckpoint || point.ID != "cp-20261102T021000" {
		t.Fatalf("第一行应是恢复点：%+v", point)
	}
	if !strings.Contains(point.Effect, "refs/seelex/checkpoints") || !strings.Contains(point.Effect, "last_seq=42") {
		t.Fatalf("恢复点行没写出坐标：%q", point.Effect)
	}
	if rollback.Kind != dto.DecisionKindRollback || rollback.Ref != point.ID {
		t.Fatalf("第二行应是回退且指向恢复点：%+v", rollback)
	}
	if rollback.Chosen != "rollback" || rollback.Actor.Kind != dto.DecisionActorUser || rollback.Actor.Name != "主理人" {
		t.Fatalf("回退行的人与结论不对：%+v", rollback)
	}
	if !strings.Contains(rollback.Effect, "丢弃提交 1 个") || !strings.Contains(rollback.Effect, "保留批准前已有的未跟踪文件 1 个") {
		t.Fatalf("回退读数没写进 Effect：%q", rollback.Effect)
	}
	if len(rollback.Evidence) != 3 {
		t.Fatalf("回退行应有 3 条证据（HEAD / status / 会话坐标），实际 %d", len(rollback.Evidence))
	}

	audit := string(storedecision.AuditMarkdown(rows))
	for _, want := range []string{"## 可逆点（checkpoint）（1 条）", "## 回滚（rollback）（1 条）", "→ `cp-20261102T021000`"} {
		if !strings.Contains(audit, want) {
			t.Fatalf("审计清单缺 %q：\n%s", want, audit)
		}
	}
}

// TestCheckpointRecorderIsIdempotentOnThePoint：同一个点被回退两次时，恢复点那行
// 不重复开（否则第二次会撞 ErrDuplicateID），但每次回退各自留一行。
func TestCheckpointRecorderIsIdempotentOnThePoint(t *testing.T) {
	root := t.TempDir()
	recorder := CheckpointRecorder{Ledger: storedecision.NewLedger(root)}
	if _, err := recorder.Append(checkpointEntry("decision-1")); err != nil {
		t.Fatalf("第一次回退入账失败: %v", err)
	}
	if _, err := recorder.Append(checkpointEntry("decision-2")); err != nil {
		t.Fatalf("第二次回退入账失败: %v", err)
	}
	rows, err := storedecision.ReadAll(root)
	if err != nil {
		t.Fatalf("读账本: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("应写 3 行（1 个点 + 2 次回退），实际 %d：%+v", len(rows), rows)
	}
}

// TestCheckpointRecorderNeedsALedger：没有落点就不许假装记上了。
func TestCheckpointRecorderNeedsALedger(t *testing.T) {
	if _, err := (CheckpointRecorder{}).Append(checkpointEntry("decision-x")); err == nil {
		t.Fatal("没有 Ledger 时应报错，而不是静默丢事实")
	}
}
