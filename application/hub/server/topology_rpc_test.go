package server

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type fakeRangeBackend struct {
	watermark uint64
	lines     map[string][]dto.TopologyLogLine
}

func (b *fakeRangeBackend) ReadEventRange(_ context.Context, sessionID string, seqFrom, seqTo uint64) ([]dto.TopologyLogLine, uint64, error) {
	all := b.lines[sessionID]
	var out []dto.TopologyLogLine
	for _, line := range all {
		if line.Seq >= seqFrom && (seqTo == 0 || line.Seq <= seqTo) {
			out = append(out, line)
		}
	}
	return out, b.watermark, nil
}

// TestNotificationPointerConcurrentRangeReadAuthAndTrimmedError（D7 红测）：
// 10KB 日志仅推轻量头；多 goroutine 并发经 topology.log.read 按 [seq_from, seq_to]
// 读取结果一致；无边越权返 ERR_EDGE_FORBIDDEN；早于 watermark 返 ERR_LOG_TRIMMED。
func TestNotificationPointerConcurrentRangeReadAuthAndTrimmedError(t *testing.T) {
	router := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{})
	_ = router.UpsertEdge(context.Background(), dto.TopologyEdge{FromNodeID: "worker-src", ToNodeID: "sub-reader"})

	backend := &fakeRangeBackend{
		watermark: 10,
		lines: map[string][]dto.TopologyLogLine{
			"worker-src": {
				{Seq: 10, CommitID: "c1", Role: "assistant", Content: "line-10"},
				{Seq: 11, CommitID: "c1", Role: "assistant", Content: "line-11"},
				{Seq: 12, CommitID: "c2", Role: "assistant", Content: "line-12"},
			},
		},
	}
	logReader := apphub.NewTopologyLogReader(router.CanRead, backend)

	h := newHarnessWithOptions(t, Options{
		Index:          apphub.NewMemoryIndex(),
		Leases:         apphub.NewMemoryLeases(),
		TopologyRouter: router,
		TopologyLogs:   logReader,
		Now:            func() time.Time { return fixedNow },
	})

	// 1. 多 goroutine 并发按区间拉取：全部一致成功。
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := h.dialAndHello()
			resp := c.mustRequest(contracthub.MethodTopologyLogRead, contracthub.TopologyLogReadParams{
				CallerNodeID: "sub-reader",
				SessionID:    "worker-src",
				SeqFrom:      10,
				SeqTo:        12,
			})
			slice := decodeResult[dto.ReadLogSlice](t, resp)
			if len(slice.Lines) != 3 || slice.Watermark != 10 {
				t.Errorf("concurrent ReadRange = %+v, want 3 lines watermark=10", slice)
			}
		}()
	}
	wg.Wait()

	// 2. 无拓扑边越权读取 -> ERR_EDGE_FORBIDDEN。
	c := h.dialAndHello()
	forbidden := c.request(contracthub.MethodTopologyLogRead, contracthub.TopologyLogReadParams{
		CallerNodeID: "stranger",
		SessionID:    "worker-src",
		SeqFrom:      10,
		SeqTo:        12,
	})
	if forbidden.Error == nil || forbidden.Error.Code != dto.ErrCodeEdgeForbidden {
		t.Fatalf("expected ERR_EDGE_FORBIDDEN, got %+v", forbidden.Error)
	}

	// 3. seq_from < watermark -> ERR_LOG_TRIMMED。
	trimmed := c.request(contracthub.MethodTopologyLogRead, contracthub.TopologyLogReadParams{
		CallerNodeID: "sub-reader",
		SessionID:    "worker-src",
		SeqFrom:      5,
		SeqTo:        12,
	})
	if trimmed.Error == nil || trimmed.Error.Code != dto.ErrCodeLogTrimmed {
		t.Fatalf("expected ERR_LOG_TRIMMED, got %+v", trimmed.Error)
	}
}

// TestTopologyAutoPublishOnTurnTerminalAndViewLeaseRPC（D4 + D6 联调红测）：
// 验证 host.event.publish 回合终态时 Hub 自动通过 TopologyRouter 扇出通知指针，
// 以及 view.attach / cursor.ack / view.detach RPC 闭环控制 ViewLease。
func TestTopologyAutoPublishOnTurnTerminalAndViewLeaseRPC(t *testing.T) {
	leases := apphub.NewViewLeaseManager(func() time.Time { return fixedNow }, nil)
	router := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{
		ViewLeases: leases,
		Now:        func() time.Time { return fixedNow },
	})
	_ = router.UpsertEdge(context.Background(), dto.TopologyEdge{
		FromNodeID: "s-auto-pub", ToNodeID: "sub-listener", Delivery: dto.DeliveryNotify, AutoPublish: true,
	})

	h := newHarnessWithOptions(t, Options{
		Index:          apphub.NewMemoryIndex(),
		Leases:         apphub.NewMemoryLeases(),
		Push:           apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }}),
		TopologyRouter: router,
		ViewLeases:     leases,
		Now:            func() time.Time { return fixedNow },
	})

	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-auto-pub", 0, fixedNow)).Lease.UPID
	payload, _ := json.Marshal(map[string]any{"turn_id": "t-auto"})
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind: contracthub.HostEventTurnCompleted, Payload: payload,
		}},
	})
	if box := router.MailboxOf("sub-listener"); len(box) != 1 || box[0].FromNode.ID != "s-auto-pub" {
		t.Fatalf("on_output auto-publish did not deliver to sub-listener mailbox: %+v", box)
	}

	// view.attach -> cursor.ack -> view.detach RPC 闭环。
	driver := h.dialAndHello()
	attached := decodeResult[dto.ViewLease](t, driver.mustRequest(contracthub.MethodViewAttach, contracthub.ViewAttachParams{
		ObserverID: "ui-1", TargetNodeID: "s-auto-pub", FromCursor: 3, TTLSeconds: 30,
	}))
	if attached.ObserverID != "ui-1" || !leases.IsActive("ui-1", "s-auto-pub") {
		t.Fatalf("view.attach failed: %+v", attached)
	}
	acked := decodeResult[dto.ViewLease](t, driver.mustRequest(contracthub.MethodCursorAck, contracthub.CursorAckParams{
		ObserverID: "ui-1", TargetNodeID: "s-auto-pub", AppliedSeq: 9, TTLSeconds: 30,
	}))
	if acked.AppliedSeq != 9 {
		t.Fatalf("cursor.ack applied_seq = %d, want 9", acked.AppliedSeq)
	}
	driver.mustRequest(contracthub.MethodViewDetach, contracthub.ViewDetachParams{
		ObserverID: "ui-1", TargetNodeID: "s-auto-pub",
	})
	if leases.IsActive("ui-1", "s-auto-pub") {
		t.Fatal("view.detach must deactivate lease immediately")
	}
}

// TestEmptyDraftSnapshotIncludesStaticPluginCatalog 钉住 split 模式冷启动空草稿期
// session.snapshot 必须携带静态插件目录投影，避免前端 Plugin 页显示 0 / 暂无插件。
func TestEmptyDraftSnapshotIncludesStaticPluginCatalog(t *testing.T) {
	idx := apphub.NewMemoryIndex()
	mustPut(t, idx, contracthub.SessionEntry{
		SessionID: "s-empty-draft",
		State:     contracthub.SessionStateDormant,
		LastSeq:   0,
	})
	h := newHarnessWithOptions(t, Options{
		Index:  idx,
		Leases: apphub.NewMemoryLeases(),
		DraftPluginCatalog: func() []protocol.PluginInfo {
			return []protocol.PluginInfo{
				{
					Name:        "software-engineering",
					Description: "软件工程插件",
					SourceKind:  "builtin",
					Skills:      []protocol.SkillInfo{{Name: "code-review", Description: "代码审查"}},
				},
			}
		},
		Now: func() time.Time { return fixedNow },
	})

	driver := h.dialAndHello()
	snap := decodeResult[contracthub.SessionSnapshotResult](t, driver.mustRequest(contracthub.MethodSessionSnapshot, contracthub.SessionSnapshotParams{
		SessionID: "s-empty-draft",
	}))
	if len(snap.View) == 0 {
		t.Fatal("empty draft snapshot View must include static plugin catalog")
	}
	var view protocol.Snapshot
	if err := json.Unmarshal(snap.View, &view); err != nil {
		t.Fatalf("decode draft View: %v", err)
	}
	if len(view.Runtime.Plugins) != 1 || view.Runtime.Plugins[0].Name != "software-engineering" || len(view.Runtime.Plugins[0].Skills) != 1 {
		t.Fatalf("unexpected draft plugins: %+v", view.Runtime.Plugins)
	}
}

// TestEmptyDraftAttachIncludesStaticPluginCatalog 钉住 split 模式冷启动空草稿期
// session.attach（GUI 实际首屏读路径）同样携带静态插件目录投影。
func TestEmptyDraftAttachIncludesStaticPluginCatalog(t *testing.T) {
	idx := apphub.NewMemoryIndex()
	mustPut(t, idx, contracthub.SessionEntry{
		SessionID: "s-empty-draft-attach",
		State:     contracthub.SessionStateDormant,
		LastSeq:   0,
	})
	h := newHarnessWithOptions(t, Options{
		Index:  idx,
		Leases: apphub.NewMemoryLeases(),
		DraftPluginCatalog: func() []protocol.PluginInfo {
			return []protocol.PluginInfo{
				{
					Name:        "software-engineering",
					Description: "软件工程插件",
					SourceKind:  "builtin",
					Skills:      []protocol.SkillInfo{{Name: "code-review", Description: "代码审查"}},
				},
			}
		},
		Now: func() time.Time { return fixedNow },
	})

	driver := h.dialAndHello()
	attached := decodeResult[contracthub.SessionAttachResult](t, driver.mustRequest(contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
		SessionID: "s-empty-draft-attach",
	}))
	if len(attached.View) == 0 {
		t.Fatal("empty draft attach View must include static plugin catalog")
	}
	var view protocol.Snapshot
	if err := json.Unmarshal(attached.View, &view); err != nil {
		t.Fatalf("decode draft attach View: %v", err)
	}
	if len(view.Runtime.Plugins) != 1 || view.Runtime.Plugins[0].Name != "software-engineering" || len(view.Runtime.Plugins[0].Skills) != 1 {
		t.Fatalf("unexpected draft attach plugins: %+v", view.Runtime.Plugins)
	}
}
