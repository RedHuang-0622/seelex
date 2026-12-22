package execution

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// topology_hooks.go —— Agent 视角的硬性拓扑三钩子（on_start / on_user_input / on_output）。
//
// L1 Prompt Prefix Cache 约束（docs/arch/context-prefix-stability-l1.md）：
//   - on_start 与 on_user_input 产出的是**动态上下文尾段**块，严禁改写静态系统前缀；
//   - on_user_input 版本号未递增时返回空串（0 token 开销）；
//   - on_output 由 Hub 确定性组装 ≤200B 结构化通知头 + 不可变 LogPointer，正文不入信封。

type compactEgoPayload struct {
	Self     string   `json:"self"`
	Kind     string   `json:"kind,omitempty"`
	DomainID string   `json:"domain_id,omitempty"`
	Version  uint64   `json:"version"`
	Inbound  []string `json:"inbound,omitempty"`
	Outbound []string `json:"outbound,omitempty"`
}

func compactEgoJSON(ego dto.EgoTopologyView) string {
	p := compactEgoPayload{
		Self:     ego.Self.ID,
		Kind:     string(ego.Self.Kind),
		DomainID: ego.Self.DomainID,
		Version:  ego.Version,
	}
	for _, e := range ego.Inbound {
		p.Inbound = append(p.Inbound, e.FromNodeID+"("+string(e.Mode)+"/"+string(e.Delivery)+")")
	}
	for _, e := range ego.Outbound {
		p.Outbound = append(p.Outbound, e.ToNodeID+"("+string(e.Mode)+"/"+string(e.Delivery)+")")
	}
	raw, _ := json.Marshal(p)
	return string(raw)
}

// BuildEgoStartBlock（Hook 1：on_start）生成 1-hop 局部拓扑动态尾段块（不污染静态前缀）。
func BuildEgoStartBlock(ego dto.EgoTopologyView) string {
	if strings.TrimSpace(ego.Self.ID) == "" {
		return ""
	}
	return fmt.Sprintf("<topology_ego version=\"%d\">%s</topology_ego>", ego.Version, compactEgoJSON(ego))
}

// BuildEgoInputDelta（Hook 2：on_user_input）仅在拓扑版本号递增时生成增量尾段；未变返空串（0 token）。
func BuildEgoInputDelta(ego dto.EgoTopologyView, lastSeenVersion uint64) (string, uint64) {
	if strings.TrimSpace(ego.Self.ID) == "" || ego.Version <= lastSeenVersion {
		return "", lastSeenVersion
	}
	return fmt.Sprintf("<topology_delta from=\"%d\" to=\"%d\">%s</topology_delta>",
		lastSeenVersion, ego.Version, compactEgoJSON(ego)), ego.Version
}

// BuildTurnTerminalNotification（Hook 3：on_output）组装轻量通知头（≤200B 摘要）+ 不可变日志指针。
func BuildTurnTerminalNotification(
	eventID string,
	node dto.TopologyNode,
	kind, status, summary string,
	logRef dto.LogPointer,
) dto.NotificationEnvelope {
	return dto.NotificationEnvelope{
		EventID:      strings.TrimSpace(eventID),
		OriginNodeID: strings.TrimSpace(node.ID),
		FromNode:     node,
		Kind:         strings.TrimSpace(kind),
		Status:       strings.TrimSpace(status),
		Summary:      dto.TruncateNotificationSummary(summary),
		LogRef:       logRef,
	}
}
