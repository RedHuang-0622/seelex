package session

import (
	"time"

	frameworksession "github.com/RedHuang-0622/Seele/session"

	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/snapshot"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Projection 返回子代理树的只读投影（根 = 主代理；含全部层级子节点）。
// 纯内存态投影：每次调用重建（深拷贝语义），不持有内部指针。
// 紧凑上下文：结束后节点复用 unregisterNodeSession 导出的快照；运行中节点
// 只用节点自己上报的计数与遥测 trace 组装（ExportSnapshotFromData）。
//
// 锁序与阻塞约束（2026-09-07 死锁 + 2026-09-10 长流热点）：
//   - 投影**永不读取运行中子会话**。子会话锁被 ChatStream 从进函数持到出
//     函数（整段流式期间不放），读 History/ExportSnapshot 会把观测面阻塞
//     到本轮流式结束（实测 28s，表现为工作表格卡住不动）。
//   - 因此投影分两阶段：持树锁只拍浅快照（scalar + 结束快照指针 + 会话
//     引用），释放树锁后再组装 DTO；组装阶段不取会话锁，运行中上下文由
//     NoteMessageCount 上报的计数 + 遥测 trace 提供。
//   - 这同时杜绝了历史死锁环（树锁 ↔ 会话锁）：投影一侧不再有会话锁。
func (s *SubagentTree) Projection() []SubAgentTreeNode {
	if s == nil {
		return nil
	}
	return s.projection()
}

// treeProjectionNode 是投影两阶段中的浅快照：只持有投影所需 scalar、结束
// 快照指针与"是否有运行中会话"的标记；运行中节点不读会话内容。
type treeProjectionNode struct {
	id, parentID, goal, summary, errorMsg, sessionID string
	role                                             string
	mainSessionID                                    string
	status                                           SubAgentNodeStatus
	startedAt, endedAt                               time.Time
	contextSnap                                      *snapshot.ContextSnapshot
	liveSession                                      *frameworksession.Session
	messageCount                                     int
	children                                         []string
}

// projection 组装树投影：主代理为合成根；孤儿节点（父已不在注册表）归到
// 主代理下，树保持完整。空树（无 fork）返回 nil。
//
// 阶段 1（持锁浅拍）完成后立即释放树锁；阶段 2（DTO 组装）不再触碰树锁，
// 也不触碰子会话（无会话锁），因此既不会与节点首次装配的 MarkStarted →
// MarkRunning 形成锁序死锁，也不会被运行中的长流式挡住。
func (s *SubagentTree) projection() []SubAgentTreeNode {
	s.mu.Lock()
	mainChildren := append([]string(nil), s.children[dto.MainAgentNodeID]...)
	for id, record := range s.nodes {
		if record.parentID == dto.MainAgentNodeID {
			continue
		}
		if _, ok := s.nodes[record.parentID]; !ok {
			mainChildren = append(mainChildren, id)
		}
	}
	if len(mainChildren) == 0 {
		s.mu.Unlock()
		return nil
	}
	records := make(map[string]*treeProjectionNode, len(s.nodes))
	for id, record := range s.nodes {
		node := &treeProjectionNode{
			id:            id,
			parentID:      record.parentID,
			goal:          record.goal,
			role:          record.role,
			status:        record.status,
			summary:       record.summary,
			errorMsg:      record.errorMsg,
			sessionID:     record.sessionID,
			mainSessionID: record.mainSessionID,
			startedAt:     record.startedAt,
			endedAt:       record.endedAt,
			messageCount:  record.messageCount,
			children:      append([]string(nil), s.children[id]...),
		}
		if record.contextSnap != nil {
			node.contextSnap = record.contextSnap
		} else if record.session != nil {
			node.liveSession = record.session
		}
		records[id] = node
	}
	s.mu.Unlock()

	root := SubAgentTreeNode{ID: dto.MainAgentNodeID, Status: SubAgentRunning}
	for _, childID := range mainChildren {
		root.Children = append(root.Children, s.projectNode(childID, records, make(map[string]bool)))
	}
	root.Status = subagentMainStatus(root.Children)
	return []SubAgentTreeNode{root}
}

// projectNode 用阶段 1 的浅快照递归组装 DTO（无锁；实时导出在锁外执行）。
// visited 防环，防意外 fork DAG 无环的意外。
func (s *SubagentTree) projectNode(id string, records map[string]*treeProjectionNode, seen map[string]bool) SubAgentTreeNode {
	record := records[id]
	node := SubAgentTreeNode{ID: id}
	if record == nil {
		return node
	}
	node.ParentID = record.parentID
	node.Goal = record.goal
	node.Role = record.role
	node.Status = record.status
	node.Summary = record.summary
	node.Error = record.errorMsg
	node.SessionID = record.sessionID
	node.MainSessionID = record.mainSessionID
	node.StartedAt = record.startedAt
	node.EndedAt = record.endedAt
	if record.contextSnap != nil {
		if context := compactSubAgentContext(record.contextSnap); context != nil {
			node.Context = context
		}
	} else if record.liveSession != nil {
		// 运行中节点：只读节点自己上报的无锁计数 + 遥测 trace，绝不触碰
		// 子会话（会话锁被 ChatStream 整段持有，读 History 会把观测面
		// 阻塞到本轮流式结束）。
		snap := seelexctx.ExportSnapshotFromData(record.sessionID, record.goal, record.messageCount, s.trace)
		if context := compactSubAgentContext(snap); context != nil {
			node.Context = context
		}
	}
	if seen[id] {
		return node
	}
	seen[id] = true
	for _, childID := range record.children {
		node.Children = append(node.Children, s.projectNode(childID, records, seen))
	}
	delete(seen, id)
	return node
}

// compactSubAgentContext 把完整上下文快照压成树投影的紧凑 DTO
// （单条截断 + findings 上限，保持树投影轻量）。
func compactSubAgentContext(snap *snapshot.ContextSnapshot) *SubAgentNodeContext {
	if snap == nil {
		return nil
	}
	truncate := func(value string) string {
		if len(value) > subagentTreeContextLimit {
			return value[:subagentTreeContextLimit] + "…"
		}
		return value
	}
	context := &SubAgentNodeContext{
		Goal:          truncate(snap.Goal),
		Progress:      truncate(snap.Progress),
		MessageCount:  snap.MessageCount,
		TokenEstimate: snap.TokenEstimate,
	}
	for _, finding := range snap.Findings {
		if len(context.Findings) >= subagentTreeContextFindings {
			break
		}
		context.Findings = append(context.Findings, truncate(finding))
	}
	return context
}

// subagentMainStatus 汇总主代理合成根状态（递归）：任一子代理
// running/queued → running；存在 failed 且无 running/queued → failed；
// 存在 interrupted 且无 running/queued/failed → interrupted；否则 done。
func subagentMainStatus(children []SubAgentTreeNode) SubAgentNodeStatus {
	status := SubAgentDone
	var walk func(items []SubAgentTreeNode)
	walk = func(items []SubAgentTreeNode) {
		for _, item := range items {
			switch item.Status {
			case SubAgentRunning, SubAgentQueued:
				status = SubAgentRunning
			case SubAgentFailed:
				if status != SubAgentRunning {
					status = SubAgentFailed
				}
			case SubAgentInterrupted:
				if status != SubAgentRunning && status != SubAgentFailed {
					status = SubAgentInterrupted
				}
			}
			walk(item.Children)
		}
	}
	walk(children)
	return status
}
