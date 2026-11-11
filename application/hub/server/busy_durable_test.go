package server

import (
	"context"
	"errors"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件钉住 busy 派生态的归属（白盒：判据打在真实管道上）。
//
// 持久事实由 sessiond 写在会话自己的日志里；hub 只维护当前连接可见的派生
// busy 状态。board 重启后，活跃宿主重新上报即可收敛，hub 不再保存副本。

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

// TestApprovalBusyIsHostOwnedAndLive verifies that a durable host assertion is
// reflected immediately in residency without writing the hub journal.
func TestApprovalBusyIsHostOwnedAndLive(t *testing.T) {
	sessionID := "session-approval-durable"
	clock := newFakeClock(fixedNow)
	journal := apphub.NewMemoryJournal()
	leases := apphub.NewMemoryLeases()
	leases.Now = clock.Now

	index := apphub.NewMemoryIndex()
	mustPut(t, index, busySession(sessionID, fixedNow))
	h := newHarnessWithOptions(t, Options{
		Index: index, Leases: leases, EventHistory: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	host := h.dialAndHello()
	upid := hostRun(sessionID, 1, fixedNow.Add(-time.Minute))
	mustRegister(t, host, upid)
	opened := decodeResult[map[string]any](t, host.mustRequest(
		contracthub.MethodHostApprovalOpen,
		map[string]any{"upid": upid, "decision_id": "d-durable-1", "durable": true}))
	if durable, _ := opened["durable"].(bool); !durable {
		t.Fatalf("host.approval.open 应透传生产者的 durable 断言：%v", opened["durable"])
	}

	driver := h.dialAndHello()
	stateBefore := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, stateBefore, sessionID)[contracthub.BusyReasonAwaitingApproval] {
		t.Fatalf("live 断言后没看到 awaiting_approval：%s", mustJSON(stateBefore))
	}
	t.Logf("live board.state: %s", mustJSON(linesOf(stateBefore)))

	if stored := journal.Order(); len(stored) != 0 {
		t.Fatalf("hub 不得写 approval 事件副本：%v", stored)
	}

	// Busy survives idle sweeping while the assertion is live.
	clock.Advance(30 * time.Minute)
	stateIdle := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, stateIdle, sessionID)[contracthub.BusyReasonAwaitingApproval] {
		t.Fatalf("推时钟后待批理由没了：%s", mustJSON(stateIdle))
	}
	if evictions := h.server.Evictions(); len(evictions) != 0 {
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

	host.mustRequest(contracthub.MethodHostApprovalClosed,
		map[string]any{
			"upid": upid, "decision_id": "d-durable-1", "option_id": "allow", "durable": true,
		})
	stateClosed := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if busyReasonsIn(t, stateClosed, sessionID)[contracthub.BusyReasonAwaitingApproval] {
		t.Fatalf("审批结案后仍显示 awaiting_approval：%s", mustJSON(stateClosed))
	}
	if stored := journal.Order(); len(stored) != 0 {
		t.Fatalf("hub 不得写 approval 事件副本：%v", stored)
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
		Index: apphub.NewMemoryIndex(), Leases: leases, EventHistory: journal, Now: clock.Now,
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
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind:    contracthub.HostEventJobStarted,
			Payload: []byte(`{"handle":"bt-1","kind":"process","title":"sleep 3"}`),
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
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind: contracthub.HostEventJobFinished, Payload: []byte(`{"handle":"bt-1"}`),
		}},
	})
	ended := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if busyReasonsIn(t, ended, sessionID)[contracthub.BusyReasonBackgroundJobs] {
		t.Fatalf("作业收口后仍显示 background_jobs：%s", mustJSON(ended))
	}
	t.Logf("作业收口后 board.state: busy_count=%d", ended.BusyCount)

	if stored := journal.Order(); len(stored) != 0 {
		t.Fatalf("hub 不得写 job 事件副本：%v", stored)
	}
}

// TestOpenJobIsReassertedByOwningHostAfterHubRestart keeps the restart contract
// honest: hub state is derived, and the owning sessiond reasserts an open job.
func TestOpenJobIsReassertedByOwningHostAfterHubRestart(t *testing.T) {
	sessionID := "session-job-durable"
	clock := newFakeClock(fixedNow)
	journal := apphub.NewMemoryJournal()
	leases := apphub.NewMemoryLeases()
	leases.Now = clock.Now

	indexA := apphub.NewMemoryIndex()
	mustPut(t, indexA, busySession(sessionID, fixedNow))
	before := newHarnessWithOptions(t, Options{
		Index: indexA, Leases: leases, EventHistory: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	host := before.dialAndHello()
	upid := hostRun(sessionID, 1, fixedNow.Add(-time.Minute))
	mustRegister(t, host, upid)
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind:    contracthub.HostEventJobStarted,
			Payload: []byte(`{"handle":"bt-7","kind":"process","title":"长作业"}`),
		}},
	})
	if stored := journal.Order(); len(stored) != 0 {
		t.Fatalf("hub 不得写 job 事件副本：%v", stored)
	}
	if err := before.server.Close(); err != nil {
		t.Fatalf("关板 A: %v", err)
	}
	// v24 起连接收尾（dropHost）会主动释放租约（RC-2），这里的显式交还通常命中
	// "已释放"；容忍该结局——判据的本意是"B 板上宿主 B 能注册"，下面的
	// mustRegister 会抓住 LEASE_HELD。显式 Release 保留为兜底（例如释放语义
	// 再调整时不至于漏）。
	if err := leases.Release(context.Background(), upid); err != nil &&
		!errors.Is(err, apphub.ErrLeaseNotFound) && !errors.Is(err, apphub.ErrLeaseStale) {
		t.Fatalf("交还旧宿主租约: %v", err)
	}

	indexB := apphub.NewMemoryIndex()
	mustPut(t, indexB, busySession(sessionID, fixedNow))
	after := newHarnessWithOptions(t, Options{
		Index: indexB, Leases: leases, EventHistory: journal, Now: clock.Now,
		Push: apphub.NewFanout(apphub.FanoutOptions{Now: clock.Now}),
	})
	driver := after.dialAndHello()
	state := decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if busyReasonsIn(t, state, sessionID)[contracthub.BusyReasonBackgroundJobs] {
		t.Fatalf("hub 重启后不应凭第二份盘面猜测作业：%s", mustJSON(state))
	}
	hostB := after.dialAndHello()
	upidB := hostRun(sessionID, 2, fixedNow.Add(time.Minute))
	mustRegister(t, hostB, upidB)
	hostB.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upidB,
		Events: []contracthub.HostLiveEvent{{
			Kind:    contracthub.HostEventJobStarted,
			Payload: []byte(`{"handle":"bt-7","kind":"process","title":"长作业"}`),
		}},
	})
	state = decodeResult[boardStateResult](t, driver.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if !busyReasonsIn(t, state, sessionID)[contracthub.BusyReasonBackgroundJobs] {
		t.Fatalf("宿主重新上报后 background_jobs 仍未收敛：%s", mustJSON(state))
	}
	t.Logf("重启后 board.state（未收口作业）: %s", mustJSON(linesOf(state)))
}
