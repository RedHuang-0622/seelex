package session

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/internal/model"
	"github.com/RedHuang-0622/seelex/store"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// newTestNodeSessionStore 构造 JSON 后端节点会话记录存储。
func newTestNodeSessionStore(t *testing.T) *storeworkunit.SessionStore {
	t.Helper()
	router, err := store.NewRouter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Close() })
	return store.NewWorkUnitSessionStore(router)
}

// waitForRecords 轮询等待主会话索引下出现 want 条子会话记录
// （SubagentSessions 命令异步投递，断言前需等 actor 落盘）。
func waitForRecords(t *testing.T, st *storeworkunit.SessionStore, mainID string, want int) []storeworkunit.Record {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		records, err := st.List("", mainID)
		if err == nil && len(records) >= want {
			return records
		}
		time.Sleep(10 * time.Millisecond)
	}
	records, _ := st.List("", mainID)
	t.Fatalf("node session records = %d, want >= %d", len(records), want)
	return nil
}

// waitForRecordState 轮询等待首条记录满足 predicate（阶段/结果/终态落盘）。
func waitForRecordState(t *testing.T, st *storeworkunit.SessionStore, mainID string, predicate func(storeworkunit.Record) bool) storeworkunit.Record {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		records, err := st.List("", mainID)
		if err == nil && len(records) > 0 && predicate(records[0]) {
			return records[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	records, _ := st.List("", mainID)
	t.Fatalf("node session record never reached state (records=%+v)", records)
	return storeworkunit.Record{}
}

// TestSubagentSessionsLifecyclePersistConclusionDelete 验证生命周期策略：
// 运行期落盘（<main>-<sub>.json）→ 结束结论回传 mainagent → 记录文件删除。
func TestSubagentSessionsLifecyclePersistConclusionDelete(t *testing.T) {
	nodeStore := newTestNodeSessionStore(t)
	var conclusions []storeworkunit.Record
	subagents := NewSubagentSessions(nil,
		WithNodeSessionStore(nodeStore),
		WithMainSessionID(func() string { return "sess_main" }),
		WithConclusionSink(func(mainID string, record storeworkunit.Record) {
			if mainID != "sess_main" {
				t.Fatalf("conclusion main session = %q, want sess_main", mainID)
			}
			conclusions = append(conclusions, record)
		}),
	)
	defer subagents.Close()

	sess := newTestSubagentSession(t, "node-abc")
	subagents.Register("n1", sess, "inspect scope")
	// Register 同步落盘：主会话索引可列举。
	records := waitForRecords(t, nodeStore, "sess_main", 1)
	if records[0].Status != "running" || records[0].SessionID != "node-abc" {
		t.Fatalf("record after register = %+v", records[0])
	}

	subagents.RecordStage("n1", model.NodeStageLog{Stage: model.NodeStageTurn, Preview: "turn-1"})
	subagents.RecordResult("n1", &model.NodeSemanticResult{
		SchemaVersion: model.NodeSemanticSchemaVersion,
		NodeID:        "n1", SessionID: "node-abc", Status: "completed",
		Summary: "ok", Findings: []string{"f1"},
	})
	subagents.NoteOutcome("n1", "done", "ok", "")

	// 运行期记录持续更新（阶段/结果/终态落盘）。
	records = waitForRecords(t, nodeStore, "sess_main", 1)
	_ = records
	record := waitForRecordState(t, nodeStore, "sess_main", func(record storeworkunit.Record) bool {
		return record.Status == "done" && len(record.StagesJSON) > 0 && len(record.ResultJSON) > 0
	})
	if record.Summary != "ok" {
		t.Fatalf("record summary = %q, want ok", record.Summary)
	}

	// 结束收敛：结论回传 mainagent，记录文件删除。
	subagents.Unregister("n1")
	if len(conclusions) != 1 {
		t.Fatalf("conclusion sink calls = %d, want 1", len(conclusions))
	}
	if conclusions[0].Status != "done" || conclusions[0].Summary != "ok" || len(conclusions[0].ResultJSON) == 0 {
		t.Fatalf("conclusion = %+v", conclusions[0])
	}
	if _, err := nodeStore.Load("", "sess_main", "node-abc"); !errors.Is(err, storeworkunit.ErrNotFound) {
		t.Fatalf("record after unregister = %v, want ErrNodeSessionNotFound", err)
	}
	// 内存详情数据面保留（进程存活期内仍可读）。
	if _, ok := subagents.Conversation("n1"); !ok {
		t.Fatal("conversation must remain readable after unregister")
	}
}

// TestSubagentSessionsRestoreRebuildsDetail 验证重启后可从残留记录重建
// 详情数据面（History/上下文快照/阶段/结果）。
func TestSubagentSessionsRestoreRebuildsDetail(t *testing.T) {
	nodeStore := newTestNodeSessionStore(t)
	subagents := NewSubagentSessions(nil,
		WithNodeSessionStore(nodeStore),
		WithMainSessionID(func() string { return "sess_main" }),
	)
	sess := newTestSubagentSession(t, "node-xyz")
	subagents.Register("n2", sess, "goal-two")
	subagents.RecordStage("n2", model.NodeStageLog{Stage: model.NodeStageSpawn, Preview: "running"})
	subagents.RecordResult("n2", &model.NodeSemanticResult{
		SchemaVersion: model.NodeSemanticSchemaVersion,
		NodeID:        "n2", SessionID: "node-xyz", Status: "completed", Summary: "done-ok",
	})
	// 进程被杀（不 Unregister）：记录仍在。
	_ = waitForRecordState(t, nodeStore, "sess_main", func(record storeworkunit.Record) bool {
		return len(record.StagesJSON) > 0 && len(record.ResultJSON) > 0
	})
	records, err := nodeStore.List("", "sess_main")
	if err != nil || len(records) != 1 {
		t.Fatalf("records before restart = %d err=%v", len(records), err)
	}
	subagents.Close()

	// 模拟重启：新建 actor，Restore 后详情数据面可读。
	restored := NewSubagentSessions(nil)
	defer restored.Close()
	restored.Restore(records)
	if _, ok := restored.Conversation("n2"); !ok {
		t.Fatal("restored conversation must be readable (ok=true)")
	}
	if snap, ok := restored.ContextSnapshot("n2"); !ok || snap == nil {
		t.Fatalf("restored context snapshot ok=%v", ok)
	}
	if logs := restored.StageLogs("n2"); len(logs) == 0 {
		t.Fatal("restored stage logs must be readable")
	}
	if result := restored.Result("n2"); result == nil || result.Summary != "done-ok" {
		t.Fatalf("restored result = %+v", result)
	}
}

// TestSubagentSessionsPersistBeforeRegisterSkipsUntilIdentityReady 验证 fork 派发序
// （AgentNode.Run：先 beginNodeWorktree→NoteWorktree 建现场，后 RegisterNodeSession）
// 下节点会话身份未就绪的持久化语义：
//
//   - 注册前（子会话 ID 还不存在）不落盘、不报错——记录文件名由 main+sub 两个 ID 拼成，
//     此时落盘必然被 store 拒（2026-11-13 QA 现场：persist node session "qa-echo2"）；
//   - 注册后的下一次 persist 按**全量投影**补写，worktree 现场一并落盘（幂等，不丢数据）。
func TestSubagentSessionsPersistBeforeRegisterSkipsUntilIdentityReady(t *testing.T) {
	nodeStore := newTestNodeSessionStore(t)
	subagents := NewSubagentSessions(nil,
		WithNodeSessionStore(nodeStore),
		WithMainSessionID(func() string { return "sess_main" }),
	)
	defer subagents.Close()

	// persistLocked 是 best-effort（失败只记日志）：用日志输出断言"不许报错"。
	// 捕获手法与 application/assembly/integration/chat_error_surface_test.go 同型。
	var logs bytes.Buffer
	previousOutput, previousFlags, previousPrefix := log.Writer(), log.Flags(), log.Prefix()
	log.SetOutput(&logs)
	log.SetFlags(0)
	log.SetPrefix("")
	defer func() {
		log.SetOutput(previousOutput)
		log.SetFlags(previousFlags)
		log.SetPrefix(previousPrefix)
	}()

	// fork 派发序：节点会话还没创建/注册，worktree 现场先到（身份未就绪）。
	subagents.NoteWorktree("node-wt", storeworkunit.WorktreeRecord{
		Path: "wt-path", Branch: "seelex/node-wt", MainBranch: "main",
	})
	// actor 串行：同步 Session 查询排在 NoteWorktree 之后，返回即证明
	// NoteWorktree（含 persistLocked）已被处理完。
	if sess := subagents.Session("node-wt"); sess != nil {
		t.Fatalf("unregistered node session lookup = %+v, want nil", sess)
	}
	if got := logs.String(); strings.Contains(got, "persist node session") {
		t.Fatalf("identity-not-ready persist must be skipped, not attempted: log = %q", got)
	}
	// 半条身份的记录也不许进主会话索引。
	if records, err := nodeStore.List("", "sess_main"); err != nil || len(records) != 0 {
		t.Fatalf("records before register = %+v err=%v, want none", records, err)
	}

	// 注册后的下一次 persist 补写全量记录：worktree 现场不丢。
	sess := newTestSubagentSession(t, "node-wt")
	subagents.Register("node-wt", sess, "goal-wt")
	record := waitForRecordState(t, nodeStore, "sess_main", func(record storeworkunit.Record) bool {
		return record.Worktree.Path == "wt-path"
	})
	if record.SessionID != "node-wt" || record.Status != "running" {
		t.Fatalf("backfilled record = %+v", record)
	}
	if got := logs.String(); strings.Contains(got, "persist node session") {
		t.Fatalf("backfill persist must not log errors: log = %q", got)
	}
}

// TestSubagentSessionsPersistFailedOutcome 验证失败节点同样收敛：
// 结论含错误信息，记录删除。
func TestSubagentSessionsPersistFailedOutcome(t *testing.T) {
	nodeStore := newTestNodeSessionStore(t)
	var conclusions []storeworkunit.Record
	subagents := NewSubagentSessions(nil,
		WithNodeSessionStore(nodeStore),
		WithMainSessionID(func() string { return "sess_main" }),
		WithConclusionSink(func(_ string, record storeworkunit.Record) {
			conclusions = append(conclusions, record)
		}),
	)
	defer subagents.Close()

	sess := newTestSubagentSession(t, "node-fail")
	subagents.Register("n3", sess, "goal-fail")
	subagents.NoteOutcome("n3", "failed", "", "llm completion failed")
	subagents.Unregister("n3")
	if len(conclusions) != 1 || conclusions[0].Status != "failed" || conclusions[0].Error != "llm completion failed" {
		t.Fatalf("failed conclusion = %+v", conclusions)
	}
	if _, err := nodeStore.Load("", "sess_main", "node-fail"); !errors.Is(err, storeworkunit.ErrNotFound) {
		t.Fatalf("failed record after unregister = %v, want ErrNodeSessionNotFound", err)
	}
}
