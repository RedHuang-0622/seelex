package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p4-busy-durable 的判据（白盒：判据要打在**真实管道**与**真实事件库**上）。
//
// 四条判据与它们的证据：
//  1. 会话在等审批 → 重启板子（新 Server、同一份事件库、全新派生索引）→ 仍显示
//     awaiting_approval（测试里把重启前/后的 board.state 都打印出来）；
//  2. 重启后 LRU 不会把它当空闲淘汰（把时钟推过 idle 阈值，会话仍 active）；
//  3. 3 秒的短作业在运行窗口内 board.state 能看到 background_jobs（不靠心跳），
//     结束后消失；
//  4. 这两个理由都是从**盘面**重建的（journal 里真有 approval.opened / job.started）。

// busySession 是一条"已经在等某件事"的会话索引行（冷启动重建后就是这一行）。
func busySession(sessionID string, now time.Time) contracthub.SessionEntry {
	return contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		Title: "等审批的会话", UpdatedAt: now, LastActiveAt: now,
	}
}

// busyReasonsIn 把 board.state 里某会话的 busy 理由摊成集合。
func busyReasonsIn(t *testing.T, state boardStateResult, sessionID string) map[contracthub.BusyReason]bool {
	t.Helper()
	for _, entry := range state.Sessions {
		if entry.SessionID != sessionID {
			continue
		}
		out := make(map[contracthub.BusyReason]bool, len(entry.BusyReasons))
		for _, reason := range entry.BusyReasons {
			out[reason] = true
		}
		return out
	}
	t.Fatalf("board.state 里没有会话 %q：%s", sessionID, mustJSON(state))
	return nil
}

// boardLines 只取 board.state 的读面几格（证据输出用，避免把 hub 身份也贴进去）。
type boardLines struct {
	BusyCount   int                        `json:"busy_count"`
	Sessions    []contracthub.SessionEntry `json:"sessions"`
	BusyRestore *busyRestoreSummary        `json:"busy_restore,omitempty"`
}

func linesOf(state boardStateResult) boardLines {
	return boardLines{BusyCount: state.BusyCount, Sessions: state.Sessions, BusyRestore: state.BusyRestore}
}

// TestApprovalBusySurvivesHubRestart —— 判据 1/2/4 的上半：待批事实落盘并跨重启重建。
func TestApprovalBusySurvivesHubRestart(t *testing.T) {
	sessionID := "session-approval-durable"
	clock := newFakeClock(fixedNow)
	journal := apphub.NewMemoryJournal()
	leases := apphub.NewMemoryLeases()
	leases.Now = clock.Now

	// ---- 板 A：宿主上报一笔待批 -------------------------------------------
	indexA := apphub.NewMemoryIndex()
	mustPut(t, indexA, busySession(sessionID, fixedNow))
	before := newHarnessWithOptions(t, Options{
		Index: indexA, Leases: leases, Journal: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	hostA := before.dialAndHello()
	upid := hostRun(sessionID, 1, fixedNow.Add(-time.Minute))
	mustRegister(t, hostA, upid)
	opened := decodeResult[map[string]any](t, hostA.mustRequest(
		contracthub.MethodHostApprovalOpen,
		map[string]any{"upid": upid, "decision_id": "d-durable-1"}))
	if durable, _ := opened["durable"].(bool); !durable {
		t.Fatalf("host.approval.open 没有落盘（durable=%v）：重启后这笔待批会消失", opened["durable"])
	}

	driverA := before.dialAndHello()
	stateBefore := decodeResult[boardStateResult](t, driverA.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, stateBefore, sessionID)[contracthub.BusyReasonAwaitingApproval] {
		t.Fatalf("重启前就没看到 awaiting_approval：%s", mustJSON(stateBefore))
	}
	t.Logf("重启前 board.state: %s", mustJSON(linesOf(stateBefore)))

	// 盘面证据：事件库里真的有一条 approval.opened。
	rows := journal.Rows(sessionID)
	if len(rows) != 1 || rows[0].Kind != contracthub.HostEventApprovalOpened {
		t.Fatalf("事件库里没有 approval.opened：%+v", rows)
	}

	// ---- 重启板子（同一份盘，全新派生索引 = 冷启动扫盘重建）------------------
	if err := before.server.Close(); err != nil {
		t.Fatalf("关板 A: %v", err)
	}
	indexB := apphub.NewMemoryIndex()
	mustPut(t, indexB, busySession(sessionID, fixedNow))
	after := newHarnessWithOptions(t, Options{
		Index: indexB, Leases: leases, Journal: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	driverB := after.dialAndHello()
	stateAfter := decodeResult[boardStateResult](t, driverB.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, stateAfter, sessionID)[contracthub.BusyReasonAwaitingApproval] {
		t.Fatalf("重启后 awaiting_approval 丢了：%s", mustJSON(stateAfter))
	}
	if stateAfter.BusyRestore == nil || !stateAfter.BusyRestore.Ran || stateAfter.BusyRestore.Approvals != 1 {
		t.Fatalf("busy_restore 读数不对：%s", mustJSON(stateAfter.BusyRestore))
	}
	if keys := after.server.DurableBusyKeys(sessionID, contracthub.BusyReasonAwaitingApproval); len(keys) != 1 || keys[0] != "d-durable-1" {
		t.Fatalf("重建出来的待批身份不对：%v", keys)
	}
	t.Logf("重启后 board.state: %s", mustJSON(linesOf(stateAfter)))

	// ---- 判据 2：推时钟过 idle 阈值，busy 会话仍不被淘汰 ---------------------
	// 板 A 那一任宿主的租约还在（进程"死了"但 TTL 没到）：先显式交还，再让新一任
	// 宿主 register（epoch+1），这是重启后的真实形态。
	if err := leases.Release(context.Background(), upid); err != nil {
		t.Fatalf("交还板 A 那任宿主的租约: %v", err)
	}
	hostB := after.dialAndHello()
	newUpid := hostRun(sessionID, 2, fixedNow.Add(time.Minute))
	mustRegister(t, hostB, newUpid)
	clock.Advance(30 * time.Minute)
	stateIdle := decodeResult[boardStateResult](t, driverB.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, stateIdle, sessionID)[contracthub.BusyReasonAwaitingApproval] {
		t.Fatalf("推时钟后待批理由没了：%s", mustJSON(stateIdle))
	}
	if evictions := after.server.Evictions(); len(evictions) != 0 {
		t.Fatalf("空闲超阈值却把等审批的会话淘汰了：%s", mustJSON(evictions))
	}
	for _, entry := range stateIdle.Sessions {
		if entry.SessionID == sessionID && entry.State != contracthub.SessionStateActive {
			t.Fatalf("等审批的会话被收敛成 %q（期望仍 active）", entry.State)
		}
	}
	t.Logf("推时钟 +30min 后 board.state: evictable=%d busy_count=%d",
		stateIdle.Evictable, stateIdle.BusyCount)

	// 把假时钟拨回来再继续：服务端的连接写超时按注入时钟算（写 deadline = Now()+timeout），
	// 时钟停在三十分钟前会让后续回执的 deadline 已经过期——那是测试时钟的副作用，
	// 不是被测行为（真实时钟不会倒退）。
	clock.Advance(-30 * time.Minute)

	// ---- 结案：答完之后 busy 立刻消失，并且盘上留下 closed 事实 --------------
	hostB.mustRequest(contracthub.MethodHostApprovalClosed,
		map[string]any{"upid": newUpid, "decision_id": "d-durable-1", "option_id": "allow"})
	stateClosed := decodeResult[boardStateResult](t, driverB.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if busyReasonsIn(t, stateClosed, sessionID)[contracthub.BusyReasonAwaitingApproval] {
		t.Fatalf("审批结案后仍显示 awaiting_approval：%s", mustJSON(stateClosed))
	}
	if facts := contracthub.OpenBusyFacts(toJournalEvents(t, journal, sessionID)); !facts.Empty() {
		t.Fatalf("结案后盘上仍留着未结案事实：%s", mustJSON(facts))
	}
}

// TestShortBackgroundJobIsVisibleDuringItsWindow —— 判据 3：3 秒的作业在窗口内可见。
//
// 关键点：**中间不发心跳**。作业的起/止走 job.started / job.finished 事件
// （先落盘、再推），所以 3 秒的作业不必等 10s 一次的心跳快照。
func TestShortBackgroundJobIsVisibleDuringItsWindow(t *testing.T) {
	sessionID := "session-short-job"
	clock := newFakeClock(fixedNow)
	journal := apphub.NewMemoryJournal()
	leases := apphub.NewMemoryLeases()
	leases.Now = clock.Now

	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: leases, Journal: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	mustPut(t, h.index, busySession(sessionID, fixedNow))
	host := h.dialAndHello()
	driver := h.dialAndHello()
	upid := hostRun(sessionID, 1, fixedNow.Add(-time.Minute))
	mustRegister(t, host, upid)

	if during := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{})); busyReasonsIn(t, during, sessionID)[contracthub.BusyReasonBackgroundJobs] {
		t.Fatalf("还没派发就报 background_jobs：%s", mustJSON(during))
	}

	// 作业起跑（3 秒的短作业）。
	host.mustRequest(contracthub.MethodHostAppend, map[string]any{
		"upid": upid,
		"events": []map[string]any{{
			"kind": contracthub.HostEventJobStarted,
			"payload": map[string]any{
				"handle": "bt-1", "kind": "process", "title": "sleep 3",
			},
		}},
	})

	// 窗口内（t≈1s）看板上必须能看见它。
	time.Sleep(time.Second)
	during := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, during, sessionID)[contracthub.BusyReasonBackgroundJobs] {
		t.Fatalf("作业在跑却不忙：%s", mustJSON(during))
	}
	t.Logf("3s 作业运行窗口内 board.state: %s", mustJSON(linesOf(during)))

	// 3 秒到，作业收口（终态由执行体判定；这里模拟执行体的 job.finished）。
	time.Sleep(2 * time.Second)
	host.mustRequest(contracthub.MethodHostAppend, map[string]any{
		"upid": upid,
		"events": []map[string]any{{
			"kind":    contracthub.HostEventJobFinished,
			"payload": map[string]any{"handle": "bt-1"},
		}},
	})
	ended := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if busyReasonsIn(t, ended, sessionID)[contracthub.BusyReasonBackgroundJobs] {
		t.Fatalf("作业收口后仍显示 background_jobs：%s", mustJSON(ended))
	}
	t.Logf("作业收口后 board.state: busy_count=%d", ended.BusyCount)

	// 判据 4 的第二条：这条作业事实在盘上（重启能重建未收口的作业）。
	if facts := contracthub.OpenBusyFacts(toJournalEvents(t, journal, sessionID)); !facts.Empty() {
		t.Fatalf("收口后盘上仍留着未结案作业：%s", mustJSON(facts))
	}
}

// TestOpenJobSurvivesHubRestart —— 判据 4：作业也是"可从盘面重建"的那一条。
func TestOpenJobSurvivesHubRestart(t *testing.T) {
	sessionID := "session-job-durable"
	clock := newFakeClock(fixedNow)
	journal := apphub.NewMemoryJournal()
	leases := apphub.NewMemoryLeases()
	leases.Now = clock.Now

	indexA := apphub.NewMemoryIndex()
	mustPut(t, indexA, busySession(sessionID, fixedNow))
	before := newHarnessWithOptions(t, Options{
		Index: indexA, Leases: leases, Journal: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	host := before.dialAndHello()
	upid := hostRun(sessionID, 1, fixedNow.Add(-time.Minute))
	mustRegister(t, host, upid)
	host.mustRequest(contracthub.MethodHostAppend, map[string]any{
		"upid": upid,
		"events": []map[string]any{{
			"kind":    contracthub.HostEventJobStarted,
			"payload": map[string]any{"handle": "bt-7", "kind": "process", "title": "长作业"},
		}},
	})
	if err := before.server.Close(); err != nil {
		t.Fatalf("关板 A: %v", err)
	}

	indexB := apphub.NewMemoryIndex()
	mustPut(t, indexB, busySession(sessionID, fixedNow))
	after := newHarnessWithOptions(t, Options{
		Index: indexB, Leases: leases, Journal: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	driver := after.dialAndHello()
	state := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, state, sessionID)[contracthub.BusyReasonBackgroundJobs] {
		t.Fatalf("重启后未收口的作业丢了：%s", mustJSON(state))
	}
	if state.BusyRestore == nil || state.BusyRestore.Jobs != 1 {
		t.Fatalf("busy_restore.jobs 读数不对：%s", mustJSON(state.BusyRestore))
	}
	t.Logf("重启后 board.state（未收口作业）: %s", mustJSON(linesOf(state)))
}

// toJournalEvents 把内存事件库的行摊成时间线事件（判据读盘用）。
func toJournalEvents(t *testing.T, journal apphub.EventJournal, sessionID string) []contracthub.JournalEvent {
	t.Helper()
	events, err := journal.Tail(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("读会话 %q 时间线: %v", sessionID, err)
	}
	return events
}
