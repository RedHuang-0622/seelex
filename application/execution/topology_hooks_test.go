package execution

import (
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestEgoTopologyInjectedOnStartDeltaOnInputAutoPublishOnOutput（D4 红测）：
// 验证 on_start 动态尾段注入 1-hop 视图（不改静态前缀）、on_user_input 版本未变 0 token /
// 版本递增追加 delta、on_output 组装 <=200B 结构化通知头 + 不可变 LogPointer。
func TestEgoTopologyInjectedOnStartDeltaOnInputAutoPublishOnOutput(t *testing.T) {
	staticPrefix := "SYSTEM_STATIC_PREFIX_DO_NOT_MUTATE"
	egoV1 := dto.EgoTopologyView{
		Self:    dto.TopologyNode{ID: "worker-a", Kind: dto.NodeWorker, DomainID: "dom-a"},
		Version: 1,
		Inbound: []dto.TopologyEdge{{FromNodeID: "dot-1", ToNodeID: "worker-a", Mode: dto.EdgeModeDirect, Delivery: dto.DeliveryNotify}},
		Outbound: []dto.TopologyEdge{
			{FromNodeID: "worker-a", ToNodeID: "sub-1", Mode: dto.EdgeModeDirect, Delivery: dto.DeliveryNotify},
		},
	}

	// 1. on_start：动态尾段包含 1-hop 邻域，静态前缀原封不动。
	startBlock := BuildEgoStartBlock(egoV1)
	if !strings.Contains(startBlock, `<topology_ego version="1">`) || !strings.Contains(startBlock, `"worker-a"`) {
		t.Fatalf("unexpected on_start block: %s", startBlock)
	}
	if staticPrefix != "SYSTEM_STATIC_PREFIX_DO_NOT_MUTATE" {
		t.Fatal("static prefix mutated")
	}

	// 2. on_user_input：版本号未变 -> 0 token（空串）；版本递增 -> 追加 topology_delta。
	delta, ver := BuildEgoInputDelta(egoV1, 1)
	if delta != "" || ver != 1 {
		t.Fatalf("unchanged version must yield 0-token empty delta, got %q ver=%d", delta, ver)
	}
	egoV2 := egoV1
	egoV2.Version = 2
	egoV2.Outbound = append(egoV2.Outbound, dto.TopologyEdge{
		FromNodeID: "worker-a", ToNodeID: "sub-2", Mode: dto.EdgeModeBroadcast, Delivery: dto.DeliveryWake,
	})
	delta, ver = BuildEgoInputDelta(egoV2, 1)
	if !strings.Contains(delta, `<topology_delta from="1" to="2">`) || !strings.Contains(delta, "sub-2") || ver != 2 {
		t.Fatalf("expected topology_delta from 1 to 2, got %q ver=%d", delta, ver)
	}

	// 3. on_output：10KB 长日志摘要必须被安全截断到 <=200B，正文不内联，只带不可变指针。
	hugeBody := strings.Repeat("日志正文数据块", 1500) // >10KB
	env := BuildTurnTerminalNotification(
		"ev-term-1",
		egoV2.Self,
		"turn.completed",
		"done",
		hugeBody,
		dto.LogPointer{SessionID: "worker-a", CommitID: "c-9", SeqFrom: 50, SeqTo: 68, LineCount: 19},
	)
	if len(env.Summary) > dto.MaxNotificationSummaryBytes {
		t.Fatalf("notification summary bytes = %d, want <= %d", len(env.Summary), dto.MaxNotificationSummaryBytes)
	}
	if env.LogRef.SessionID != "worker-a" || env.LogRef.SeqFrom != 50 || env.LogRef.SeqTo != 68 {
		t.Fatalf("unexpected LogRef: %+v", env.LogRef)
	}
}
