package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type fakeDispatchSettlement struct {
	payload map[string]any
}

func (f *fakeDispatchSettlement) OnWorkerTurnTerminal(context.Context, string, string, []contracthub.HostEvent) map[string]any {
	return f.payload
}

// TestWorkerSettledBroadcastsBoardEventWithKindPayload 钉住 Worker 终态广播的帧形状：
// 帧 kind 必须是 board.event，业务 kind 放在载荷里；把业务 kind 当帧 kind 会被
// Fanout 判成 unknown push kind 丢弃，前端的实时看板就永远收不到刷新。
func TestWorkerSettledBroadcastsBoardEventWithKindPayload(t *testing.T) {
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	settlement := &fakeDispatchSettlement{payload: map[string]any{
		"dot_id": "dot-1", "dispatch_id": "dsp-1", "status": "done", "aggregate": "done",
	}}
	h := newHarnessWithOptions(t, Options{
		Index:              apphub.NewMemoryIndex(),
		Leases:             leases,
		Push:               push,
		DispatchSettlement: settlement,
		Now:                func() time.Time { return fixedNow },
	})
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-worker-board", 0, fixedNow)).Lease.UPID
	driver := h.dialAndHello()
	registerBoardObserver(t, driver, "obs-dot-board")

	payload, _ := json.Marshal(map[string]any{"turn_id": "t-1"})
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind: contracthub.HostEventTurnCompleted, Payload: payload,
		}},
	})

	event, ok := readBoardEvent(t, driver, 2*time.Second)
	if !ok {
		t.Fatal("Worker 终态没有广播 board.event（帧 kind 误填业务 kind 会被 Fanout 丢弃）")
	}
	if event["kind"] != "dot.board.worker_settled" {
		t.Fatalf("广播载荷 kind = %v，want dot.board.worker_settled（%+v）", event["kind"], event)
	}
	if event["dot_id"] != "dot-1" || event["dispatch_id"] != "dsp-1" || event["status"] != "done" {
		t.Fatalf("广播载荷丢失结算字段：%+v", event)
	}
}
