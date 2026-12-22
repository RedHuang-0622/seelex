package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// topology_tools.go —— 泛化通信拓扑、领域蜂群（domain_swarm）与按行并发日志拉取工具面：
//   - topology_send      向直接拓扑出边发送轻量 Notification-Pointer
//   - topology_broadcast 向全部出边 1→N 广播（受 MaxFanoutWake 与 no_echo_broadcast 约束）
//   - read_topology_log  按不可变闭区间 [seq_from, seq_to] 并发拉取上游日志（边鉴权 + 防裁剪幻觉）
//   - domain_swarm       声明/更新领域蜂群（局域网隔离 + 唯一出口网关 + 突破自动通知下游）

const (
	toolTopologySend      = "topology_send"
	toolTopologyBroadcast = "topology_broadcast"
	toolReadTopologyLog   = "read_topology_log"
	toolDomainSwarm       = "domain_swarm"
)

// RegisterTopologyTools 在装配了 TopologyRouter 或 TopologyLogs 窄端口时注册拓扑协作工具族。
func (r *Router) RegisterTopologyTools() {
	if r == nil {
		return
	}
	if r.deps.TopologyRouter != nil {
		r.deps.RegisterTool(toolTopologySend,
			"Send a lightweight Notification-Pointer (<=200B summary + immutable LogPointer) along outgoing topology edges.",
			topologySendSchema(), r.scopedTopologySend)
		r.deps.RegisterTool(toolTopologyBroadcast,
			"Broadcast a lightweight Notification-Pointer to 1->N downstream nodes along outgoing topology edges.",
			topologySendSchema(), r.scopedTopologyBroadcast)
		r.deps.RegisterTool(toolDomainSwarm,
			"Declare or update a DomainSwarm (LAN-isolated domain boundary + single egress gateway + dependencies). Setting status='breakthrough' fans out notifications to dependent downstream domain gateways.",
			domainSwarmSchema(), r.scopedDomainSwarm)
	}
	if r.deps.TopologyLogs != nil {
		r.deps.RegisterTool(toolReadTopologyLog,
			"Read an upstream session's immutable event log lines in [seq_from, seq_to] on demand (supports concurrent calls; enforces topology edge authorization and watermark check).",
			readTopologyLogSchema(), r.scopedReadTopologyLog)
	}
}

func (r *Router) selfTopologyNode(ctx context.Context) dto.TopologyNode {
	if r.deps.TopologySelfNode != nil {
		return r.deps.TopologySelfNode(ctx)
	}
	return dto.TopologyNode{ID: "self", Kind: dto.NodeWorker}
}

func topologySendSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"event_id":               map[string]interface{}{"type": "string"},
			"kind":                   map[string]interface{}{"type": "string"},
			"status":                 map[string]interface{}{"type": "string"},
			"summary":                map[string]interface{}{"type": "string", "description": "One-line summary (truncated to <=200 bytes)"},
			"session_id":             map[string]interface{}{"type": "string"},
			"commit_id":              map[string]interface{}{"type": "string"},
			"seq_from":               map[string]interface{}{"type": "integer"},
			"seq_to":                 map[string]interface{}{"type": "integer"},
			"line_count":             map[string]interface{}{"type": "integer"},
			"hop_count":              map[string]interface{}{"type": "integer"},
			"triggered_by_broadcast": map[string]interface{}{"type": "boolean"},
		},
		"required": []string{"summary"},
	}
}

func readTopologyLogSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"session_id": map[string]interface{}{"type": "string"},
			"seq_from":   map[string]interface{}{"type": "integer"},
			"seq_to":     map[string]interface{}{"type": "integer"},
		},
		"required": []string{"session_id", "seq_from", "seq_to"},
	}
}

func domainSwarmSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":              map[string]interface{}{"type": "string"},
			"kind":            map[string]interface{}{"type": "string", "enum": []string{"module", "domain", "milestone"}},
			"name":            map[string]interface{}{"type": "string"},
			"gateway_node_id": map[string]interface{}{"type": "string"},
			"member_node_ids": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"depends_on": map[string]interface{}{
				"type": "array",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"target_id": map[string]interface{}{"type": "string"},
						"edge_kind": map[string]interface{}{"type": "string", "enum": []string{"blocks", "informs", "contract_from"}},
					},
					"required": []string{"target_id"},
				},
			},
			"status":  map[string]interface{}{"type": "string", "enum": []string{"draft", "active", "breakthrough", "verified", "done"}},
			"summary": map[string]interface{}{"type": "string"},
		},
		"required": []string{"id"},
	}
}

type topologySendInput struct {
	EventID              string `json:"event_id"`
	Kind                 string `json:"kind"`
	Status               string `json:"status"`
	Summary              string `json:"summary"`
	SessionID            string `json:"session_id"`
	CommitID             string `json:"commit_id"`
	SeqFrom              uint64 `json:"seq_from"`
	SeqTo                uint64 `json:"seq_to"`
	LineCount            int    `json:"line_count"`
	HopCount             int    `json:"hop_count"`
	TriggeredByBroadcast bool   `json:"triggered_by_broadcast"`
}

func (r *Router) scopedTopologySend(ctx context.Context, argsJSON string) (string, error) {
	return r.executeTopologyRoute(ctx, toolTopologySend, argsJSON, false)
}

func (r *Router) scopedTopologyBroadcast(ctx context.Context, argsJSON string) (string, error) {
	return r.executeTopologyRoute(ctx, toolTopologyBroadcast, argsJSON, true)
}

func (r *Router) executeTopologyRoute(ctx context.Context, toolName, argsJSON string, broadcast bool) (string, error) {
	if r.deps.TopologyRouter == nil {
		return "", fmt.Errorf("%s: topology router not wired", toolName)
	}
	var input topologySendInput
	if err := json.Unmarshal([]byte(strings.TrimSpace(argsJSON)), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", toolName, err)
	}
	self := r.selfTopologyNode(ctx)
	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		if broadcast {
			kind = "broadcast"
		} else {
			kind = "peer_note"
		}
	}
	eventID := strings.TrimSpace(input.EventID)
	if eventID == "" {
		eventID = fmt.Sprintf("ev-%d", time.Now().UnixNano())
	}
	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID == "" {
		sessionID = self.ID
	}
	env := dto.NotificationEnvelope{
		EventID:              eventID,
		OriginNodeID:         self.ID,
		FromNode:             self,
		Kind:                 kind,
		Status:               strings.TrimSpace(input.Status),
		Summary:              dto.TruncateNotificationSummary(input.Summary),
		HopCount:             input.HopCount,
		TriggeredByBroadcast: input.TriggeredByBroadcast,
		LogRef: dto.LogPointer{
			SessionID: sessionID,
			CommitID:  strings.TrimSpace(input.CommitID),
			SeqFrom:   input.SeqFrom,
			SeqTo:     input.SeqTo,
			LineCount: input.LineCount,
		},
	}
	report, err := r.deps.TopologyRouter.Route(ctx, env)
	if err != nil {
		return "", fmt.Errorf("%s: %w", toolName, err)
	}
	raw, err := json.Marshal(map[string]any{"ok": true, "report": report})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (r *Router) scopedReadTopologyLog(ctx context.Context, argsJSON string) (string, error) {
	if r.deps.TopologyLogs == nil {
		return "", errors.New("read_topology_log: topology log reader not wired")
	}
	var input struct {
		SessionID string `json:"session_id"`
		SeqFrom   uint64 `json:"seq_from"`
		SeqTo     uint64 `json:"seq_to"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(argsJSON)), &input); err != nil {
		return "", fmt.Errorf("read_topology_log: invalid args: %w", err)
	}
	self := r.selfTopologyNode(ctx)
	slice, err := r.deps.TopologyLogs.ReadRange(ctx, self.ID, input.SessionID, input.SeqFrom, input.SeqTo)
	if err != nil {
		return "", fmt.Errorf("read_topology_log: %w", err)
	}
	raw, err := json.Marshal(slice)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (r *Router) scopedDomainSwarm(ctx context.Context, argsJSON string) (string, error) {
	if r.deps.TopologyRouter == nil {
		return "", errors.New("domain_swarm: topology router not wired")
	}
	var input struct {
		ID            string                 `json:"id"`
		Kind          dto.DomainSwarmKind    `json:"kind"`
		Name          string                 `json:"name"`
		GatewayNodeID string                 `json:"gateway_node_id"`
		MemberNodeIDs []string               `json:"member_node_ids"`
		DependsOn     []dto.DomainDependency `json:"depends_on"`
		Status        dto.DomainSwarmStatus  `json:"status"`
		Summary       string                 `json:"summary"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(argsJSON)), &input); err != nil {
		return "", fmt.Errorf("domain_swarm: invalid args: %w", err)
	}
	swarm := dto.DomainSwarm{
		ID:            input.ID,
		Kind:          input.Kind,
		Name:          input.Name,
		GatewayNodeID: input.GatewayNodeID,
		MemberNodeIDs: input.MemberNodeIDs,
		DependsOn:     input.DependsOn,
		Status:        input.Status,
	}
	if err := r.deps.TopologyRouter.UpsertDomainSwarm(ctx, swarm); err != nil {
		return "", fmt.Errorf("domain_swarm: %w", err)
	}
	resp := map[string]any{"ok": true, "domain_swarm_id": strings.TrimSpace(input.ID)}
	if swarm.Status == dto.DomainStatusBreakthrough {
		self := r.selfTopologyNode(ctx)
		report, err := r.deps.TopologyRouter.NotifyDomainBreakthrough(
			ctx, swarm.ID, input.Summary, dto.LogPointer{SessionID: self.ID},
		)
		if err != nil {
			return "", fmt.Errorf("domain_swarm breakthrough: %w", err)
		}
		resp["breakthrough_report"] = report
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
