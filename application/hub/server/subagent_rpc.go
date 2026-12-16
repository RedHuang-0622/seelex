package server

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 `execution.subagent_list`（驱动 → 板，纯读、幂等）在板侧的落点。
//
// 数据源**只有一个**：索引行里的 `SessionEntry.Subsessions`
// （`contract/hub/board.go` 的可选投影，阶段 2 已把身份 + `Seq` + `State` 填进去）。
// 三条不许（docs/2026-11-09-subsession-dataflow §6.3/§6.4 的分界线）：
//   - **不建第二份子会话索引**：索引投影已经是唯一一份，多一份就得谈同步；
//   - **不向 worker 现场问**：列表走投影、详情走 `execution.subagent_detail` 的
//     host.invoke 隧道（v25）。
//     现场问会让一次翻列表变成 N 次跨进程往返，且宿主不在线时列表直接不可读；
//   - **不扫事件库**（`host.append` 时间线）：高频读数不该扫时间线，那是"回放一遍历史换列表"。
//
// 归属解析也不在这里新开一条路：本方法只按**请求里的 session_id** 取索引行
// （`s.sessionEntry`，与 `session.snapshot`/`session.history` 同一条读取路径），
// 不碰"会话 → 进程"的查找（那条归属解析只许 `sendHostFrame`/`hostConn` 那一族做）。
//
// 与 `board.state` **同源同形**：`boardStateResult.Sessions[].subsessions` 就是
// `SessionEntry.Subsessions` 原样序列化（`handleBoardState` 只经 `s.enrich` 补 busy 理由，
// 不碰 Subsessions），这里回的就是同一条投影里的同一类型 `SubsessionSummary`。
// 因此**不另定义 DTO**：回执直接是 `contracthub.SubagentListResult`。
// 为什么不把两条读面合并成一条：board.state 是**整块板**的快照（要 List + LRU 读数 +
// 索引重建报告），而这里是**单个会话**的一次有界读（Get 一行就够）。
// 合并会让"翻一个会话的子代理"变成"先把整块板扫一遍"，而驱动要的只是这一行。
//
// 线上现状（wi-m4-rest-faces 记账）：`subagentunit` 现在有两格线上读面——
// 列表（本文件 handleExecutionSubagentList，读索引投影）与详情
// （handleExecutionSubagentDetail，走 host.invoke 隧道到归属宿主；数据 owner 是
// sessiond 应用层的 subagentview.Coordinator）。三处对照齐全（契约 / 本文件的
// handler / `driver/hubclient` 的 `(*Client).SubagentList|SubagentDetail`），
// 客户端侧台账在 `driver/hubclient/rest_faces.go`，判据在
// `test/driver_rest_faces_test.go`。同 unit 的 `SubagentInspector.ClearTree`
// （本进程写面）仍不在线上。

// handleExecutionSubagentList 按会话读子代理列表。
//
// 纯读幂等的三件事（判据 4 打在这里）：
//  1. 只 `Index.Get` 一次，**不 Put**、不改索引（`Subsessions` 是拷出去的副本，
//     调用方 serialize 之后与索引行毫无共享）；
//  2. **不斥计数器**：`SubsessionCount` 只由 `spawned`/`exited` 的 ±delta 维护，
//     列表一个字都不碰；
//  3. **不摸 `LastActiveAt`**：读面不是活动（与 session.list / board.state 同一纪律，
//     否则空闲会话永远淘汰不掉，D13/§4.5 第 5 条）。
//
// 也不在 `sweepTrigger` 的白名单里：这条读面不该顺带触发淘汰扫描（那是写判定的前奏）。
func handleExecutionSubagentList(ctx context.Context, s *Server, _ *connState,
	frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SubagentListParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame,
			"execution.subagent_list 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		// 空 session_id 回本地 BAD_FRAME：契约里这条读面没有"全部会话"的语义，
		// 板子不该替驱动猜是哪个会话（13 个协议错误码一个都不加）。
		return nil, protocolError(LocalCodeBadFrame,
			"execution.subagent_list 参数非法: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`+"；想看这块板有哪些会话用 session.list / board.state")
	}
	entry, protocol := s.sessionEntry(ctx, params.SessionID, contracthub.MethodExecutionSubagentList)
	if protocol != nil {
		return nil, protocol
	}
	// 回执形状直接取契约类型；`SessionID` 用索引行的身份（Get 就是按请求里的 ID 取的，
	// 两者逐字相同，回索引行的那一个是为了让回执自证"读的是哪一行投影"）。
	//
	// 形状判据（空集合回 `[]`、与索引行不共享底层数组）在
	// `subagentunit.ListProjection`；这里只调用，不重复判断。
	result := contracthub.SubagentListResult{
		SessionID:   entry.SessionID,
		Subsessions: s.opts.SubagentProjection.List(entry.Subsessions),
	}
	// 图索引里的在册子会话也要并进来（B6-2）：下级会话由 session.create{child} 建档、
	// hub 只把边记在内存图里，索引投影的 Subsessions 并不因此有行；不并的话，B8 的
	// 代理树与 session_subagent 作业表永远看不到这些下级。同一子会话两边都有时以
	// 图为准（身份与里程碑取图，标题/状态由索引与账本补，缺就留空）。
	//
	// 这是 `execution.subagent_list` 的**唯一**读法：作业端口、代理树都读它，不另建
	// 第二份子会话列表。
	if s.opts.Graph != nil {
		result.Subsessions = s.mergeGraphChildren(ctx, entry.SessionID, result.Subsessions)
		result.Milestones = s.opts.Graph.MilestonesOf(ctx, entry.SessionID)
	}
	// 不在这里调 result.Validate()：索引行在 Put 时已经逐条校验过摘要（`SessionEntry.Validate`），
	// 再校验一遍既拿不到新信息，还会把"索引里有一行坏数据"变成这条读面的失败。
	return &result, nil
}

// mergeGraphChildren 把图索引里的在册下级并进列表投影（按会话身份去重）。
//
// 合并判据：
//   - 行身份优先 SessionID；旧口径的进程内子代理没有 SessionID，退回到 SubID 匹配
//     （当前流程里两者是同一个字面量，见契约 v34 的说明）；
//   - 两边都有：身份与 MilestoneID 取图（图是"我名下有哪些下级"的权威来源），
//     标题/状态/最近回合终态由索引行与状态账本补，取不到就保持原值（不伪造）；
//   - 只在图里：新增一行（SubID = SessionID = 子会话 ID），索引里没有标题/状态就留空。
//
// role（Agent Profile id）两边都不靠索引行：索引投影是**内存态**（`eviction.go`），
// 「刚派发还没注册」与「hub 重启/reindex 之后」这两个窗口里投影行的 role 必空。
// 权威读口是图索引里派发时写下的 provenance（`session.create{child}` 落 Launch，
// 见 methods.go），所以 role 一律从 `Launch.Profile` 补，且**非空才覆盖**索引里已有
// 的那一格（与 `mergeSubsessionIdentity` 同口径）。
func (s *Server) mergeGraphChildren(ctx context.Context, parentID string, rows []contracthub.SubsessionSummary) []contracthub.SubsessionSummary {
	edges := s.opts.Graph.ChildrenOf(parentID)
	if len(edges) == 0 {
		return rows
	}
	position := make(map[string]int, len(rows))
	for index, row := range rows {
		key := strings.TrimSpace(row.SessionID)
		if key == "" {
			key = strings.TrimSpace(row.SubID)
		}
		if key != "" {
			position[key] = index
		}
	}
	added := make([]contracthub.SubsessionSummary, 0, len(edges))
	for _, edge := range edges {
		childID := strings.TrimSpace(edge.ChildID)
		if childID == "" {
			continue
		}
		index, merged := position[childID]
		if !merged {
			row := contracthub.SubsessionSummary{
				SubsessionIdentity: contracthub.SubsessionIdentity{SubID: childID, Role: s.graphLaunchProfile(childID)},
				SessionID:          childID,
				MilestoneID:        edge.MilestoneID,
			}
			row.Title, row.Status, row.LastTurnStatus = s.childSessionFacts(ctx, childID)
			added = append(added, row)
			continue
		}
		row := rows[index]
		row.SessionID = childID
		row.MilestoneID = edge.MilestoneID
		// 非空才覆盖：索引投影里已经带 role 的那一行不被空 Launch 抹掉。
		if row.Role == "" {
			row.Role = s.graphLaunchProfile(childID)
		}
		if title, status, lastTurn := s.childSessionFacts(ctx, childID); title != "" || status != (dto.SessionStatus(0)) || lastTurn != dto.TurnUnknown {
			if title != "" {
				row.Title = title
			}
			if status != dto.SessionStatus(0) {
				row.Status = status
			}
			if lastTurn != dto.TurnUnknown {
				row.LastTurnStatus = lastTurn
			}
		}
		rows[index] = row
	}
	return append(rows, added...)
}

// graphLaunchProfile 读图索引里这个下级的启动档案，取其中的 Agent Profile id。
//
// 它是 hub 侧 role 的唯一权威来源：派发时 `session.create{child}` 已把 profile 写进
// provenance（methods.go），索引投影那一路是内存态、窗口期必空。图缺席、档案缺席或
// profile 为空时一律回 ""（调用方保持原值，不伪造）。
func (s *Server) graphLaunchProfile(childID string) string {
	if s.opts.Graph == nil {
		return ""
	}
	launch := s.opts.Graph.LaunchOf(childID)
	if launch == nil {
		return ""
	}
	return strings.TrimSpace(launch.Profile)
}

// lastTurnStatusReader 是 subagent_rpc 侧消费最近回合状态的窄端口（由 sessionunit.Residency 结构满足）。
type lastTurnStatusReader interface {
	LastTurnStatus(sessionID string) dto.TurnStatus
}

// childSessionFacts 读一个子会话的标题、可见状态与最近回合状态（upstream：索引行 + 驻留事实 + 状态账本）。
//
// 状态只在索引里**确实有这一行**时才给：没有行 = 事实不在，留空比伪造"空闲"诚实。
func (s *Server) childSessionFacts(ctx context.Context, sessionID string) (string, dto.SessionStatus, dto.TurnStatus) {
	if s.opts.Index == nil {
		return "", 0, dto.TurnUnknown
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return "", 0, dto.TurnUnknown
	}
	// 经 enrich 补齐实时 busy 理由（turn_active / awaiting_approval / subsession_alive），
	// 确保即使状态账本未装配或尚未上报，也能如实推导运行态。
	entry = s.enrich([]contracthub.SessionEntry{entry})[0]
	observedRunning := s.statusLedger != nil && s.statusLedger.Running(sessionID)
	pending := len(s.runningChildrenOf(sessionID)) > 0
	if s.residency != nil {
		entry.ApprovalCount = s.residency.ApprovalCount(sessionID)
	}
	status := visibleStatusOf(entry, observedRunning, pending)
	lastTurn := s.deriveLastTurnStatus(sessionID, entry, status)
	return entry.Title, status, lastTurn
}

// deriveLastTurnStatus 从实时可见状态、驻留回合事件与状态账本推导最近回合状态。
func (s *Server) deriveLastTurnStatus(sessionID string, entry contracthub.SessionEntry, status dto.SessionStatus) dto.TurnStatus {
	switch status {
	case dto.SessionStatusAwaitingApproval:
		return dto.TurnNeedsUserDecision
	case dto.SessionStatusRunning:
		return dto.TurnProgressing
	}
	if reader, ok := s.residency.(lastTurnStatusReader); ok {
		if ts := reader.LastTurnStatus(sessionID); ts != dto.TurnUnknown && ts != dto.TurnProgressing {
			return ts
		}
	}
	if s.statusLedger != nil {
		if unread, failureKind, ok := s.statusLedger.Facts(sessionID); ok {
			if strings.TrimSpace(failureKind) != "" {
				return dto.TurnFailed
			}
			if unread {
				return dto.TurnCompleted
			}
		}
	}
	if entry.LastSeq > 0 && status == dto.SessionStatusIdle {
		return dto.TurnCompleted
	}
	return dto.TurnUnknown
}
