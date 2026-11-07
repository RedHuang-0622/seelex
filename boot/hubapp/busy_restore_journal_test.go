package hubapp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是 wi-p4-busy-durable 在**真盘**上的判据：busy 事实（未结案审批 / 未收口作业）
// 经 store 事件库落盘之后，换一个新进程（新的事件库实例 + 新的派生索引 + 新的板）还能
// 从盘上读回来。
//
// 为什么 in-process 的 MemoryJournal 判据不够：`Tail` 会按 `IsHostEventKind` 过滤同一份
// 日志里其它子系统的执行事实。新加的 approval.opened / job.started 一旦漏进词表，过滤
// 会把它们当"不属于时间线"的行扔掉——于是重启后静默地什么都重建不出来，而内存判据
// 依然全绿。这条判据钉住的正是那个差别。

// writeBusyFacts 用**真 store 事件库**写下一笔待批与一个未收口作业。
func writeBusyFacts(t *testing.T, storePath, sessionID string) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(filepath.Dir(storePath), storeroot.Settings{
		AllowMultiProcess: &allowMultiProcess,
	})
	if err != nil {
		t.Fatalf("装配 store: %v", err)
	}
	defer func() { _ = stores.Close() }()
	facts := store.NewEventStore(stores.Router)
	approvalPayload, _ := json.Marshal(map[string]any{"decision_id": "d-store-1", "epoch": 1})
	jobPayload, _ := json.Marshal(map[string]any{"handle": "bt-store-1", "kind": "process", "title": "长作业"})
	for _, fact := range []store.HostFact{
		{Kind: contracthub.HostEventApprovalOpened, At: time.Now().UTC(), Payload: approvalPayload},
		{Kind: contracthub.HostEventJobStarted, At: time.Now().UTC(), Payload: jobPayload},
	} {
		if _, err := facts.AppendHostFactWorkspace(context.Background(), "", sessionID, fact); err != nil {
			t.Fatalf("写 busy 事实: %v", err)
		}
	}
}

// restoreFromStore 用**新的事件库实例**（新进程的等价物）装配一块板并读它的重建读数。
func restoreFromStore(t *testing.T, storePath, sessionID string) (*hubsrv.Server, apphub.EventLogReader) {
	t.Helper()
	journal, stores, err := buildLegacyEventReader(storePath)
	if err != nil {
		t.Fatalf("重开事件库: %v", err)
	}
	index := apphub.NewMemoryIndex()
	if err := index.Put(context.Background(), contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateDormant,
		UpdatedAt: time.Now().UTC(), LastActiveAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("写派生索引: %v", err)
	}
	listener, err := hubsrv.Listen(testPipePath(t))
	if err != nil {
		t.Fatalf("监听端: %v", err)
	}
	srv, err := hubsrv.New(hubsrv.Options{
		Hub: contracthub.HubUPID{
			InstallID: "install-busy-durable", PID: 1, StartedAt: time.Now().UTC(),
			BootID: "boot-busy", ProtoVersion: contracthub.ProtoVersion,
		},
		Index:        index,
		EventHistory: journal,
		Listener:     listener,
		Out:          nil,
		SessionResidency: sessionunit.New(sessionunit.Options{
			Index: index, EventHistory: journal,
		}),
		BoardPresence:      &boardunit.Presence{},
		SubagentProjection: subagentunit.Projection{},
	})
	if err != nil {
		t.Fatalf("装配板: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close()
		_ = stores.Close()
	})
	return srv, journal
}

// TestBusyFactsSurviveRealStoreJournal —— 盘上写一遍，新进程读回未结案的两条事实。
func TestBusyFactsSurviveRealStoreJournal(t *testing.T) {
	const sessionID = "session-busy-store"
	root := t.TempDir()
	storePath := filepath.Join(root, "sessions")
	writeBusyFacts(t, storePath, sessionID)

	srv, journal := restoreFromStore(t, storePath, sessionID)
	// 先确认事件库真的把这两条行交回来了（Tail 的词表过滤是这条判据要防的坑）。
	events, err := journal.Tail(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("读时间线: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("真盘上的 busy 事实被过滤掉了：读到 %d 条（期望 2）：%+v", len(events), events)
	}
	report := srv.BusyRestore()
	if !report.Ran || !report.Journal {
		t.Fatalf("重建读数不对（ran=%v journal=%v）：%+v", report.Ran, report.Journal, report)
	}
	if report.Approvals != 1 || report.Jobs != 1 {
		t.Fatalf("真盘重建结果 approvals=%d jobs=%d（期望各 1）：%+v",
			report.Approvals, report.Jobs, report)
	}
	if len(report.Failures) != 0 {
		t.Fatalf("重建过程有失败项：%v", report.Failures)
	}
	if keys := srv.DurableBusyKeys(sessionID, contracthub.BusyReasonAwaitingApproval); len(keys) != 1 || keys[0] != "d-store-1" {
		t.Fatalf("待批身份没重建出来：%v", keys)
	}
	if keys := srv.DurableBusyKeys(sessionID, contracthub.BusyReasonBackgroundJobs); len(keys) != 1 || keys[0] != "bt-store-1" {
		t.Fatalf("作业句柄没重建出来：%v", keys)
	}
	t.Logf("真盘重建读数: %+v（session=%s approvals=%v jobs=%v）", report, sessionID,
		srv.DurableBusyKeys(sessionID, contracthub.BusyReasonAwaitingApproval),
		srv.DurableBusyKeys(sessionID, contracthub.BusyReasonBackgroundJobs))
}

// TestBusyRestoreWithoutJournalIsExplicit —— 没接事件库时读数必须说 journal=false，
// 不许把"没有真相来源"表现成"盘上没有未结案事实"。
func TestBusyRestoreWithoutJournalIsExplicit(t *testing.T) {
	listener, err := hubsrv.Listen(testPipePath(t))
	if err != nil {
		t.Fatalf("监听端: %v", err)
	}
	index := apphub.NewMemoryIndex()
	if err := index.Put(context.Background(), contracthub.SessionEntry{
		SessionID: "session-no-journal", State: contracthub.SessionStateDormant,
		UpdatedAt: time.Now().UTC(), LastActiveAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("写索引: %v", err)
	}
	srv, err := hubsrv.New(hubsrv.Options{
		Hub: contracthub.HubUPID{
			InstallID: "install-busy-durable", PID: 1, StartedAt: time.Now().UTC(),
			BootID: "boot-busy", ProtoVersion: contracthub.ProtoVersion,
		},
		Index: index, Listener: listener,
		SessionResidency:   sessionunit.New(sessionunit.Options{Index: index}),
		BoardPresence:      &boardunit.Presence{},
		SubagentProjection: subagentunit.Projection{},
	})
	if err != nil {
		t.Fatalf("装配板: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	report := srv.BusyRestore()
	if !report.Ran || report.Journal {
		t.Fatalf("未接事件库时的读数应当 ran=true journal=false：%+v", report)
	}
	if report.Approvals != 0 || report.Jobs != 0 || len(report.Failures) != 0 {
		t.Fatalf("未接事件库不该报出重建结果/失败：%+v", report)
	}
}
