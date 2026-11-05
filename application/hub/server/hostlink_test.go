package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p2-host 的板侧判据：
//   - 驱动 turn.on 在没有宿主时**显式**报 HOST_UNREACHABLE（不假装受理）；
//   - host.append 落盘失败时**一条都不推**（推/落顺序）；
//   - host.append 成功后推送的 seq 与落盘条数一致（先落盘、再推）。

// TestTurnOnWithoutHostIsExplicit —— 没有宿主时 turn.on 必须报 HOST_UNREACHABLE。
//
// 两条错误必须分得开（判据的一部分，不是措辞）：会话**存在但没有活宿主** →
// HOST_UNREACHABLE（"等宿主连上"）；会话**根本不在索引里** → SESSION_NOT_FOUND
// （"先去刷新列表"）。混成一条会让驱动对着一个不存在的 ID 一直等宿主重连。
func TestTurnOnWithoutHostIsExplicit(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	// 索引里先有这条会话：本用例要证的是"有会话、没宿主"。
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "session-without-host",
		State:     contracthub.SessionStateDormant,
	})
	reply := c.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "session-without-host",
		"input":      map[string]any{"text": "hi"},
	})
	expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
	if reply.Error.Remedy == "" {
		t.Errorf("HOST_UNREACHABLE 必须带 remedy（告诉驱动下一步）")
	}
	t.Logf("turn.on（无宿主）-> %s / %s", reply.Error.Code, reply.Error.Message)

	// 索引里没有它 → 必须是 SESSION_NOT_FOUND，而不是"宿主不可达"。
	missing := c.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "session-never-existed",
		"input":      map[string]any{"text": "hi"},
	})
	expectCode(t, missing, contracthub.ErrCodeSessionNotFound)
}

// TestHostAppendPersistsBeforePushing —— 落盘失败不推、成功后推的 seq 连续。
func TestHostAppendPersistsBeforePushing(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	h := newHarnessWithJournal(t, journal)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("session-append-order", 0,
		time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC))).Lease.UPID

	observer := h.dialAndHello()
	registerObserver(t, observer, "obs-append-order")
	// 注册之后的第一个推送是 synced。
	if frame := observer.read(); frame.Method != contracthub.MethodSynced {
		t.Fatalf("注册后应先收到 synced，实际 %q", frame.Method)
	}

	// 落盘失败：观察者不得先看到该事件。
	journal.FailNext = 1
	refusal := host.request(contracthub.MethodHostAppend, contracthub.HostAppendParams{
		UPID:   upid,
		Events: []contracthub.HostEvent{{Kind: contracthub.HostEventTurnStarted}},
	})
	expectCode(t, refusal, LocalCodeJournalFailed)
	if len(journal.Order()) != 0 {
		t.Fatalf("落盘失败时不得留下任何行：%v", journal.Order())
	}
	// "没有推"的直接判据是扇出器的 seq 没前进：读侧只能证明"我没读到"，
	// 而 seq 才是"到底推没推"的事实（先推后落会产生一个幽灵 seq）。
	if last := h.push.LastSeq(upid.SessionID); last != 0 {
		t.Fatalf("落盘失败的 append 不得占用推送 seq，实际 LastSeq=%d", last)
	}

	// 落盘恢复：推送 seq 从 1 起，且与落盘条数一致。
	result := decodeResult[contracthub.HostAppendResult](t, host.mustRequest(contracthub.MethodHostAppend,
		contracthub.HostAppendParams{UPID: upid, Events: []contracthub.HostEvent{
			{Kind: contracthub.HostEventTurnStarted},
			{Kind: contracthub.HostEventTurnCompleted},
		}}))
	if result.Accepted != 2 || len(result.StoredSeq) != 2 || result.StoredSeq[0] != 1 {
		t.Fatalf("落盘回执不符：%+v", result)
	}
	first := observer.read()
	second := observer.read()
	for index, frame := range []contracthub.Frame{first, second} {
		if frame.Method != contracthub.MethodEvent {
			t.Fatalf("第 %d 条推送应是 event，实际 %q", index+1, frame.Method)
		}
		var params apphub.EventParams
		if err := frame.DecodeParams(&params); err != nil {
			t.Fatalf("解析 event 失败: %v", err)
		}
		if params.Seq != uint64(index+1) {
			t.Fatalf("推送 seq 应从 1 连续：第 %d 条 = %d", index+1, params.Seq)
		}
	}
	if stored := journal.Order(); len(stored) != 2 {
		t.Fatalf("落盘条数应等于推送条数：%v", stored)
	}
	entry, err := h.index.Get(context.Background(), upid.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.LastSeq != 2 {
		t.Fatalf("index last_seq = %d, want pushed/durable seq 2", entry.LastSeq)
	}
	t.Logf("落盘失败 → %s，pushed=0；恢复后 stored_seq=%v pushed=2", refusal.Error.Code, result.StoredSeq)
}

// newHarnessWithJournal 装配一个带事件库的板（推送扇出器用默认实现）。
func newHarnessWithJournal(t *testing.T, journal apphub.EventJournal) *harness {
	t.Helper()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	path := uniqueTestPipePath(t)
	listener, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen(%q): %v", path, err)
	}
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	index := apphub.NewMemoryIndex()
	srv, err := New(Options{
		Hub: testHubUPID(), Index: index, Leases: leases,
		Push: push, Journal: journal, Listener: listener,
		Now: func() time.Time { return fixedNow },
		SessionResidency: sessionunit.New(sessionunit.Options{
			Index: index, Journal: journal, Push: push, Now: func() time.Time { return fixedNow },
		}),
		BoardPresence:      &boardunit.Presence{},
		SubagentProjection: subagentunit.Projection{},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	go srv.Serve()
	t.Cleanup(func() { _ = srv.Close() })
	return &harness{t: t, path: path, index: index, push: push, server: srv}
}

// registerObserver 用测试客户端登记观察者（只收 event）。
func registerObserver(t *testing.T, c *client, observerID string) {
	t.Helper()
	c.mustRequest(contracthub.MethodObserverRegister, map[string]any{
		"observer_id": observerID, "driver_id": observerID, "kind": "driver",
		"kinds": []string{contracthub.MethodEvent}, "queue_cap": 16,
	})
}
