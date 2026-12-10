package assemble

// subagent_lifecycle_close_test.go —— 生命周期纪律的回归用例（缺陷 1.1）：
//
//	① 收口（done / 作业销项钩子）**不删记录**——记录与正文是用户追问细节的唯一索引；
//	② 只有显式 close（archiveSubagentRecord）才把记录标成只读归档（Closed=true）；
//	③ 归档幂等。

import (
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/store"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

func TestSubagentRecordSurvivesDoneAndArchivesOnClose(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	if err := runtime.BindProjectRoot(setupGitRepo(t)); err != nil {
		t.Fatalf("bind project root: %v", err)
	}
	router, err := store.NewRouter(t.TempDir())
	if err != nil {
		t.Fatalf("new router: %v", err)
	}
	t.Cleanup(func() { _ = router.Close() })
	runtime.AttachHistoryRouter(router)
	runtime.AttachSubSessionStore(storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router)))
	if _, err := runtime.NewMainSessionWithID("sess_main", nil); err != nil {
		t.Fatalf("new main session: %v", err)
	}
	projectID := router.Workspace()
	record := storeworkunit.Record{
		NodeID:        "sa-1",
		SessionID:     "sa-1",
		MainSessionID: "sess_main",
		Goal:          "核实提交",
		Status:        "done",
		UpdatedAt:     time.Now(),
	}
	if err := runtime.nodeSessionStore.Save(projectID, "sess_main", record); err != nil {
		t.Fatalf("save record: %v", err)
	}

	// ① 收口钩子（op=done 触发）只摘内存登记，不删记录。
	runtime.onSubagentJobRetired("bs-1")
	got, err := runtime.nodeSessionStore.Load(projectID, "sess_main", "sa-1")
	if err != nil {
		t.Fatalf("收口后记录必须仍可读（done ≠ 销项）：%v", err)
	}
	if got.Closed {
		t.Fatal("收口不应把记录归档（归档只发生在 close）")
	}

	// ② 显式 close 才归档。
	if err := runtime.archiveSubagentRecord("sa-1"); err != nil {
		t.Fatalf("archive: %v", err)
	}
	got, err = runtime.nodeSessionStore.Load(projectID, "sess_main", "sa-1")
	if err != nil {
		t.Fatalf("归档后记录必须仍在盘上（只读保留，不删除）：%v", err)
	}
	if !got.Closed {
		t.Fatal("close 之后记录必须标记 Closed=true")
	}

	// ③ 幂等：重复归档不报错、不改变事实。
	if err := runtime.archiveSubagentRecord("sa-1"); err != nil {
		t.Fatalf("重复归档应当幂等：%v", err)
	}
	// 缺失记录归档同样是幂等 no-op。
	if err := runtime.archiveSubagentRecord("not-exist"); err != nil {
		t.Fatalf("缺失记录的归档应当幂等 no-op：%v", err)
	}
}
