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
//   - host.append 在 v20 显式退役，不再落盘或发布；
//   - host.event.publish 只进入 live lane，source/delivery seq 分离。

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

// TestHostAppendIsExplicitlyRetired —— 旧入口只返回迁移说明。
func TestHostAppendIsExplicitlyRetired(t *testing.T) {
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

	reply := host.request(contracthub.MethodHostAppend,
		contracthub.HostAppendParams{UPID: upid, Events: []contracthub.HostEvent{
			{Kind: contracthub.HostEventTurnStarted},
			{Kind: contracthub.HostEventTurnCompleted},
		}})
	expectCode(t, reply, LocalCodeMethodNotImplemented)
	if reply.Error.Remedy == "" {
		t.Fatal("retired host.append must explain host.event.publish migration")
	}
	if stored := journal.Order(); len(stored) != 0 {
		t.Fatalf("retired host.append wrote legacy history: %v", stored)
	}
	entry, err := h.index.Get(context.Background(), upid.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.LastSeq != 0 {
		t.Fatalf("index last_seq = %d, want unchanged message-source seq 0", entry.LastSeq)
	}
}

func TestHostEventPublishUsesLaneWithoutJournal(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	h := newHarnessWithJournal(t, journal)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("session-live-publish", 0,
		time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC))).Lease.UPID
	observer := h.dialAndHello()
	registerObserver(t, observer, "obs-live-publish")
	if frame := observer.read(); frame.Method != contracthub.MethodSynced {
		t.Fatalf("注册后应先收到 synced，实际 %q", frame.Method)
	}

	result := decodeResult[contracthub.HostEventPublishResult](t,
		host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
			UPID: upid,
			Events: []contracthub.HostLiveEvent{{
				Kind:      contracthub.HostEventApplication,
				SourceSeq: 12,
				Payload:   []byte(`{"kind":"tool.completed","payload":{"id":"c1"}}`),
			}},
		}))
	if result.Accepted != 1 || len(result.DeliverySeq) != 1 || result.DeliverySeq[0] != 1 {
		t.Fatalf("publish result = %+v", result)
	}
	if order := journal.Order(); len(order) != 0 {
		t.Fatalf("host.event.publish wrote the journal: %v", order)
	}
	frame := observer.read()
	var params apphub.EventParams
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("decode event: %v", err)
	}
	if params.Seq != 1 || params.SourceSeq != 12 {
		t.Fatalf("event params = %+v", params)
	}
}

// newHarnessWithJournal 装配一个带事件库的板（推送扇出器用默认实现）。
func newHarnessWithJournal(t *testing.T, journal apphub.EventLogReader) *harness {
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
		Push: push, EventHistory: journal, Listener: listener,
		Now: func() time.Time { return fixedNow },
		SessionResidency: sessionunit.New(sessionunit.Options{
			Index: index, EventHistory: journal, Push: push, Now: func() time.Time { return fixedNow },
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
