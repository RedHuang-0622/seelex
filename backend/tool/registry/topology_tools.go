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
//   - topology_send      向指定拓扑出边目标点对点发送轻量 Notification-Pointer
//   - topology_broadcast 向全部直接出边 1→N 广播（受 MaxFanoutWake 与 no_echo_broadcast 约束）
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
			"向已登记的直接拓扑出边点对点发送轻量 Notification-Pointer（<=200B 一行摘要 + 不可变日志区间指针），"+
				"绝不内联大段正文；跨领域通信必须遵守 DomainSwarm 局域网隔离规则（跨域仅允许经唯一出口网关转发）。"+
				"指定 target_node_id 时只投递到该目标节点；若无有效出边将返回 ERR_EDGE_FORBIDDEN。",
			topologySendSchema(), r.scopedTopologySend)
		r.deps.RegisterTool(toolTopologyBroadcast,
			"向当前节点的全部直接拓扑出边执行 1→N 轻量 Notification-Pointer 广播（<=200B 摘要 + 日志区间指针）。"+
				"受防风暴硬约束：单次至多唤醒 MaxFanoutWake=4 个节点，超额自动降级为仅落 Mailbox；"+
				"广播触发的回合禁止二次广播（触发 ERR_ECHO_BROADCAST_FORBIDDEN）。",
			topologyBroadcastSchema(), r.scopedTopologyBroadcast)
		r.deps.RegisterTool(toolDomainSwarm,
			"声明或更新一个领域蜂群（DomainSwarm，覆盖 module/domain/milestone 三类边界）："+
				"每个域像局域网一样隔离内部细节——同域成员（member_node_ids）自由直连协作，"+
				"跨域仅允许通过唯一出口网关（gateway_node_id）与外部通信，严禁跨节点直连；"+
				"通过 depends_on（blocks/informs/contract_from）声明上下游领域依赖。"+
				"将 status 置为 breakthrough 时，自动向所有依赖本域的下游领域网关扇出轻量突破通知（Notification-Pointer）。",
			domainSwarmSchema(), r.scopedDomainSwarm)
	}
	if r.deps.TopologyLogs != nil {
		r.deps.RegisterTool(toolReadTopologyLog,
			"按不可变闭区间 [seq_from, seq_to] 按需并发拉取上游节点/会话的原始事件日志行（支持多路并发只读）。"+
				"收到 Notification-Pointer 后按其中的 session_id/seq_from/seq_to 调用本工具深挖正文；"+
				"受拓扑边鉴权（无有效拓扑边返回 ERR_EDGE_FORBIDDEN）与水位裁剪保护（请求区间早于 watermark 时返回 ERR_LOG_TRIMMED，"+
				"请改读 >= watermark 的区间，切勿凭空脑补已裁剪历史）。",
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
			"target_node_id": map[string]interface{}{"type": "string", "description": "点对点目标节点/会话 ID（必须存在从当前节点指向该目标的有效拓扑出边；省略时仅按当前直接出边路由）"},
			"summary":        map[string]interface{}{"type": "string", "description": "一行轻量摘要（严格截断至 <=200 字节，绝不内联大段正文或代码）"},
			"kind":           map[string]interface{}{"type": "string", "description": "通知语义分类（如 peer_note / contract_ready / blocked；省略默认 peer_note）"},
			"status":         map[string]interface{}{"type": "string", "description": "可选状态标签（如 done / failed / breakthrough）"},
			"event_id":       map[string]interface{}{"type": "string", "description": "可选幂等事件 ID（省略时自动生成）"},
			"session_id":     map[string]interface{}{"type": "string", "description": "日志指针所属会话 ID（省略默认当前节点自身会话 ID）"},
			"commit_id":      map[string]interface{}{"type": "string", "description": "可选提交或检查点锚点 ID"},
			"seq_from":       map[string]interface{}{"type": "integer", "description": "不可变日志区间起始行号（闭区间左端）"},
			"seq_to":         map[string]interface{}{"type": "integer", "description": "不可变日志区间结束行号（闭区间右端）"},
			"line_count":     map[string]interface{}{"type": "integer", "description": "可选区间行数提示"},
		},
		"required": []string{"summary"},
	}
}

func topologyBroadcastSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"summary":    map[string]interface{}{"type": "string", "description": "广播给全部下游的一行轻量摘要（严格截断至 <=200 字节，绝不内联大段正文）"},
			"kind":       map[string]interface{}{"type": "string", "description": "广播语义分类（如 broadcast / breakthrough / contract_update；省略默认 broadcast）"},
			"status":     map[string]interface{}{"type": "string", "description": "可选状态标签（如 done / breakthrough / blocked）"},
			"event_id":   map[string]interface{}{"type": "string", "description": "可选幂等事件 ID（省略时自动生成）"},
			"session_id": map[string]interface{}{"type": "string", "description": "日志指针所属会话 ID（省略默认当前节点自身会话 ID）"},
			"commit_id":  map[string]interface{}{"type": "string", "description": "可选提交或检查点锚点 ID"},
			"seq_from":   map[string]interface{}{"type": "integer", "description": "不可变日志区间起始行号（闭区间左端）"},
			"seq_to":     map[string]interface{}{"type": "integer", "description": "不可变日志区间结束行号（闭区间右端）"},
			"line_count": map[string]interface{}{"type": "integer", "description": "可选区间行数提示"},
		},
		"required": []string{"summary"},
	}
}

func readTopologyLogSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"session_id": map[string]interface{}{"type": "string", "description": "上游目标节点/会话 ID（取自 Notification-Pointer 的 log_ref.session_id）"},
			"seq_from":   map[string]interface{}{"type": "integer", "description": "读取的不可变事件起始行号（含，须 >= 目标 watermark，否则返回 ERR_LOG_TRIMMED）"},
			"seq_to":     map[string]interface{}{"type": "integer", "description": "读取的不可变事件结束行号（含）"},
		},
		"required": []string{"session_id", "seq_from", "seq_to"},
	}
}

func domainSwarmSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":              map[string]interface{}{"type": "string", "description": "领域蜂群唯一 ID（如 dom-auth / ms-api-v1）"},
			"kind":            map[string]interface{}{"type": "string", "enum": []string{"module", "domain", "milestone"}, "description": "领域分类：module（模块）/ domain（领域）/ milestone（里程碑，兼容投影到里程碑视图）"},
			"name":            map[string]interface{}{"type": "string", "description": "领域蜂群人类可读名称"},
			"gateway_node_id": map[string]interface{}{"type": "string", "description": "本域唯一出口网关节点 ID（默认可留空或填 \"self\"，由系统自动权威绑定当前自身真实节点 ID，严禁调用 bash 或其它工具去猜/查自己的节点 ID；跨域通知与依赖交付只能经此网关进出）"},
			"member_node_ids": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "域内成员节点/会话 ID 列表（可填 \"self\" 代表当前自身节点，系统自动替换为真实节点 ID 并去重；同域局域网内可自由协作，非网关成员禁止直连跨域节点）"},
			"depends_on": map[string]interface{}{
				"type":        "array",
				"description": "本域依赖的上游领域蜂群列表（上游置 breakthrough 时将通知本域网关）",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"target_id": map[string]interface{}{"type": "string", "description": "上游领域蜂群 ID"},
						"edge_kind": map[string]interface{}{"type": "string", "enum": []string{"blocks", "informs", "contract_from"}, "description": "依赖语义：blocks（强阻塞）/ informs（进度知会）/ contract_from（契约上游）"},
					},
					"required": []string{"target_id"},
				},
			},
			"status":  map[string]interface{}{"type": "string", "enum": []string{"draft", "active", "breakthrough", "verified", "done"}, "description": "领域状态；置为 breakthrough 时自动向全部依赖本域的下游领域网关扇出轻量突破通知"},
			"summary": map[string]interface{}{"type": "string", "description": "状态或关键突破的一行轻量摘要（<=200 字节；status=breakthrough 时随扇出通知发给下游网关）"},
		},
		"required": []string{"id"},
	}
}

type topologySendInput struct {
	TargetNodeID string `json:"target_node_id"`
	EventID      string `json:"event_id"`
	Kind         string `json:"kind"`
	Status       string `json:"status"`
	Summary      string `json:"summary"`
	SessionID    string `json:"session_id"`
	CommitID     string `json:"commit_id"`
	SeqFrom      uint64 `json:"seq_from"`
	SeqTo        uint64 `json:"seq_to"`
	LineCount    int    `json:"line_count"`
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
	targetNodeID := ""
	if !broadcast {
		targetNodeID = strings.TrimSpace(input.TargetNodeID)
	}
	env := dto.NotificationEnvelope{
		EventID:      eventID,
		OriginNodeID: self.ID,
		FromNode:     self,
		TargetNodeID: targetNodeID,
		Kind:         kind,
		Status:       strings.TrimSpace(input.Status),
		Summary:      dto.TruncateNotificationSummary(input.Summary),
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
	self := r.selfTopologyNode(ctx)
	gatewayID := strings.TrimSpace(input.GatewayNodeID)
	if gatewayID == "" || strings.EqualFold(gatewayID, "self") {
		gatewayID = strings.TrimSpace(self.ID)
	}
	members := make([]string, 0, len(input.MemberNodeIDs)+1)
	seenMember := make(map[string]struct{}, len(input.MemberNodeIDs)+1)
	for _, rawMember := range input.MemberNodeIDs {
		m := strings.TrimSpace(rawMember)
		if m == "" {
			continue
		}
		if strings.EqualFold(m, "self") {
			m = strings.TrimSpace(self.ID)
		}
		if m == "" {
			continue
		}
		if _, dup := seenMember[m]; dup {
			continue
		}
		seenMember[m] = struct{}{}
		members = append(members, m)
	}
	if gatewayID != "" {
		if _, dup := seenMember[gatewayID]; !dup {
			members = append(members, gatewayID)
		}
	}
	swarm := dto.DomainSwarm{
		ID:            input.ID,
		Kind:          input.Kind,
		Name:          input.Name,
		GatewayNodeID: gatewayID,
		MemberNodeIDs: members,
		DependsOn:     input.DependsOn,
		Status:        input.Status,
	}
	if err := r.deps.TopologyRouter.UpsertDomainSwarm(ctx, swarm); err != nil {
		return "", fmt.Errorf("domain_swarm: %w", err)
	}
	// 单向投影同步到本会话 Milestones 读面（session_topology.json），使 session_spawn(domain_swarm=...)
	// 与右侧子代理画布直接消费 DomainSwarm 分组与依赖关系，彻底告别旧独立里程碑工具。
	if r.deps.Milestones != nil {
		projected := swarm.ProjectMilestone()
		_, _ = r.deps.Milestones.Upsert(ctx, Milestone{
			ID:        projected.ID,
			Title:     projected.Title,
			DependsOn: projected.DependsOn,
			Status:    projected.Status,
		})
	}
	resp := map[string]any{
		"ok":              true,
		"domain_swarm_id": strings.TrimSpace(input.ID),
		"gateway_node_id": gatewayID,
		"member_node_ids": members,
	}
	if swarm.Status == dto.DomainStatusBreakthrough {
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
