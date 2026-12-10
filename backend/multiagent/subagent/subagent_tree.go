package session

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	frameworksession "github.com/RedHuang-0622/Seele/session"

	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/provider"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/snapshot"
	"github.com/RedHuang-0622/seelex/backend/tool/fork"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// ──── 子代理树（fork 内存态可视化数据面）────
// subagents_dispatch 创建子代理时记录 parent/child 链（父节点 ID → 子节点列表），
// 节点状态（running/done/failed）、goal、紧凑 ContextSnapshot、会话摘要挂在
// 节点上；整棵树经 Runtime.SubAgentTree() 投影为只读 DTO 供 GUI 树视图渲染。
//
// done 节点有界保留（工作表格被动证据）：CompleteSubagentNode 成功路径写入
// done 终态并保留节点，超 subagentTreeRetainDone 上限时清理最旧 done；
// 失败节点保留现场；ClearSubagentTree 显式清空。注册/完成/清空均触发
// observer（application 装配后自动刷新工作表格——被动技能，不依赖模型
// 主观意愿）。详情数据面（nodeSessions 注册表：会话记录/上下文快照/工具
// 结果）独立保留，Plan 节点与详情弹窗仍可查历史。
//
// 明确不落盘：树随进程生命周期存在，会话恢复/重启后为空（与 nodeSessions
// 注册表同构）。ContextSnapshot 以紧凑投影挂在节点上（运行中实时导出、
// 结束后快照，截断有界）；完整快照仍经既有 Runtime.NodeContextSnapshot(nodeID)
// 数据面按需读取。

// SubAgentNodeStatus 是子代理树节点的生命周期状态（树投影专用；
// PlanNode 的细粒度状态仍由 PlanNodeStatus 表达）。
type SubAgentNodeStatus = dto.SubAgentNodeStatus

const (
	SubAgentQueued      = dto.SubAgentQueued
	SubAgentRunning     = dto.SubAgentRunning
	SubAgentDone        = dto.SubAgentDone
	SubAgentFailed      = dto.SubAgentFailed
	SubAgentInterrupted = dto.SubAgentInterrupted
)

// SubAgentTreeNode 是子代理树的只读投影节点（GUI 树视图数据源）。
type SubAgentTreeNode = dto.SubAgentTreeNode

// SubAgentNodeContext 是树节点的紧凑上下文（ContextSnapshot 的有界投影）：
// 运行中实时导出、结束后快照；只含公开证据（Goal/Progress/MessageCount/
// TokenEstimate/Findings），单条截断到 subagentTreeContextLimit。
type SubAgentNodeContext = dto.SubAgentNodeContext

const (
	subagentTreeContextLimit     = 120
	subagentTreeContextFindings  = 3
	subagentLifecycleEventBuffer = 64
	subagentTreeRetainDone       = 50
)

// subagentNodeRecord 是树节点的内存态记录（含运行中会话引用；只存引用不读
// 内容，详情读取走 NodeSessionConversation，遵守"只读子代理 actor"约束）。
type subagentNodeRecord struct {
	id       string
	parentID string
	goal     string
	// role 是派发该子代理的 Agent Profile id（fork.SubagentSpec.Profile）。
	// 它是 GUI identicon 的稳定 seed：后台列表与 subagent 拓扑必须用同一个值
	// 才能画出同一张头像（不是会话角色，也不是展示标题）。
	role      string
	status    SubAgentNodeStatus
	summary   string
	errorMsg  string
	sessionID string
	// mainSessionID 是**发起这棵树的主会话**（fork 注册时按执行 ctx 的会话键
	// 标注；嵌套 fork 从父节点继承）。它只服务一个消费者：工作表格行的归属
	// 会话轴——树是进程级一张（多会话共处），行是会话粒度的，没有这个标记，
	// 同步一侧只能按"谁触发同步"归属行（跨会话污染，2026-09-29）。
	mainSessionID string
	// session 只保存运行中子会话的引用，**不在投影路径中读取它的 History**
	// （会话锁被 ChatStream 整段持有，读它会阻塞观测面几十秒）。运行中的
	// 可见信息一律来自本结构里的 scalar 与 messageCount。
	session     *frameworksession.Session
	contextSnap *snapshot.ContextSnapshot // 结束后快照（unregisterNodeSession 写入）
	// messageCount 是节点自己上报的工作历史条数（NoteMessageCount）：由节点
	// 在请求装配路径（持自己会话锁的那个 goroutine）里给出，因此观测面读到
	// 它是无锁的。
	messageCount int
	startedAt    time.Time
	endedAt      time.Time
}

// SubagentTree 是子代理树注册表（Runtime 自有锁，与 nodeSessions 同构）。
type SubagentTree struct {
	mu       sync.Mutex
	nodes    map[string]*subagentNodeRecord
	children map[string][]string // parentID → 有序子节点列表
	events   chan struct{}
	trace    provider.TraceSource // 运行中上下文实时导出（nil 降级）
}

// NewSubagentTree 构造子代理树（trace 可为 nil，运行中实时导出降级为无
// Findings/Decisions）。
func NewSubagentTree(trace provider.TraceSource) *SubagentTree {
	return &SubagentTree{
		nodes:    make(map[string]*subagentNodeRecord),
		children: make(map[string][]string),
		events:   make(chan struct{}, subagentLifecycleEventBuffer),
		trace:    trace,
	}
}

// RegisterFork 记录一次 subagents_dispatch：parentID 下挂 N 个子代理节点
// （状态 queued、goal 来自 spec）。幂等：同 id 重复 fork 覆盖旧记录。
//
// mainSessionID 是发起这次 fork 的主会话（fork 工具按执行 ctx 的会话键传入）：
// 子代理节点因此带上**归属会话**，工作表格行才有会话粒度的归属（见
// subagentNodeRecord.mainSessionID）。嵌套 fork（父节点是子代理）从父节点继承
// 归属——链上的每个节点都属于同一个主会话，ctx 会话键在嵌套链上不是归属的
// 权威来源（角色会话/节点会话都可能出现在那里）。
func (s *SubagentTree) RegisterFork(mainSessionID, parentID string, specs []fork.SubagentSpec) {
	if s == nil || len(specs) == 0 {
		return
	}
	if parentID == "" {
		parentID = dto.MainAgentNodeID
	}
	mainSessionID = strings.TrimSpace(mainSessionID)
	s.mu.Lock()
	if parent := s.nodes[parentID]; parent != nil && parent.mainSessionID != "" {
		mainSessionID = parent.mainSessionID
	}
	for _, spec := range specs {
		s.nodes[spec.ID] = &subagentNodeRecord{
			id: spec.ID, parentID: parentID, goal: spec.Goal,
			role:   strings.TrimSpace(spec.Profile),
			status: SubAgentQueued, startedAt: time.Now(),
			mainSessionID: mainSessionID,
		}
		if !containsString(s.children[parentID], spec.ID) {
			s.children[parentID] = append(s.children[parentID], spec.ID)
		}
	}
	s.mu.Unlock()
	s.notify()
}

// EnsureNode 确保跨进程派发的子代理节点已登记进树（幂等）。
// 若节点已由 RegisterFork 登记且处于 queued/running，仅补齐缺失的 sessionID/goal/mainSessionID；
// 若节点已终态（重试/复用同 ID），重置为 queued 以便本轮生命周期重新推进。
func (s *SubagentTree) EnsureNode(mainSessionID, parentID, nodeID, goal, sessionID string) {
	if s == nil || strings.TrimSpace(nodeID) == "" {
		return
	}
	nodeID = strings.TrimSpace(nodeID)
	if strings.TrimSpace(parentID) == "" {
		parentID = dto.MainAgentNodeID
	}
	mainSessionID = strings.TrimSpace(mainSessionID)
	sessionID = strings.TrimSpace(sessionID)

	s.mu.Lock()
	if parent := s.nodes[parentID]; parent != nil && parent.mainSessionID != "" {
		mainSessionID = parent.mainSessionID
	}
	if existing := s.nodes[nodeID]; existing != nil {
		if existing.sessionID == "" && sessionID != "" {
			existing.sessionID = sessionID
		}
		if existing.goal == "" && goal != "" {
			existing.goal = goal
		}
		if existing.mainSessionID == "" && mainSessionID != "" {
			existing.mainSessionID = mainSessionID
		}
		if existing.status == SubAgentDone || existing.status == SubAgentFailed || existing.status == SubAgentInterrupted {
			existing.status = SubAgentQueued
			existing.summary = ""
			existing.errorMsg = ""
			existing.startedAt = time.Now()
			existing.endedAt = time.Time{}
		}
		s.mu.Unlock()
		s.notify()
		return
	}
	s.nodes[nodeID] = &subagentNodeRecord{
		id:            nodeID,
		parentID:      parentID,
		goal:          goal,
		status:        SubAgentQueued,
		sessionID:     sessionID,
		mainSessionID: mainSessionID,
		startedAt:     time.Now(),
	}
	if !containsString(s.children[parentID], nodeID) {
		s.children[parentID] = append(s.children[parentID], nodeID)
	}
	s.mu.Unlock()
	s.notify()
}

// notify 在锁外投递生命周期信号到 channel（CSP：application 消费者刷新
// 工作表格；非阻塞，满则丢信号——权威状态仍由消费者重读）。
func (s *SubagentTree) notify() {
	if s == nil {
		return
	}
	select {
	case s.events <- struct{}{}:
	default:
	}
}

// Events 返回生命周期信号 channel（CSP 消费者；幂等刷新）。
func (s *SubagentTree) Events() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.events
}

// NoteSession 挂载运行中子会话（registerNodeSession 调用；幂等）。
// 非 fork 节点（plan_run 的 agent 节点未入树）直接忽略。
func (s *SubagentTree) NoteSession(nodeID string, sess *frameworksession.Session) {
	if s == nil || nodeID == "" || sess == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record := s.nodes[nodeID]
	if record == nil {
		return
	}
	record.sessionID = sess.SessionID()
	record.session = sess
	if record.startedAt.IsZero() {
		record.startedAt = time.Now()
	}
}

// MarkRunning 节点首次组装请求（真正开始执行，SSE 流开启）→ queued 转
// running。会话挂载不改变状态（B5：running 必须表示"在工作"）。
func (s *SubagentTree) MarkRunning(nodeID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	changed := false
	if record, ok := s.nodes[nodeID]; ok && record.status == SubAgentQueued {
		record.status = SubAgentRunning
		changed = true
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// NoteSnapshot 挂载结束导出的上下文快照（unregisterNodeSession 调用；
// 幂等，之后投影直接复用，无需再次导出）。
func (s *SubagentTree) NoteSnapshot(nodeID string, snap *snapshot.ContextSnapshot) {
	if s == nil || nodeID == "" || snap == nil {
		return
	}
	s.mu.Lock()
	record := s.nodes[nodeID]
	if record == nil {
		s.mu.Unlock()
		return
	}
	record.contextSnap = snap
	s.mu.Unlock()
	// 快照挂载即通知：非打开节点的上下文数据随信号刷新，不必等 done。
	s.notify()
}

// NoteMessageCount 记录节点上报的工作历史条数（节点在请求装配路径调用，
// 见 node/coordinator.go 的 ScopeAssembler）。它存在的唯一理由是让运行中
// 节点的上下文投影**无锁**：会话锁被 ChatStream 整段持有，观测面不能在
// 那里读 History，只能读这个由执行侧自己送出来的计数。
//
// 计数只在变化时通知 observer（非阻塞、满则丢信号），避免每轮装配都触发
// 一次工作表格重投影。
func (s *SubagentTree) NoteMessageCount(nodeID string, count int) {
	if s == nil || nodeID == "" || count < 0 {
		return
	}
	s.mu.Lock()
	record := s.nodes[nodeID]
	if record == nil || record.messageCount == count {
		s.mu.Unlock()
		return
	}
	record.messageCount = count
	s.mu.Unlock()
	s.notify()
}

// CompleteSubagentNode 写入节点终态（AgentNode.Run 结束路径调用）：
// 成功 → done + 摘要/结束时间（有界保留，作为工作表格被动证据，直到
// ClearSubagentTree 显式清空）；失败 → failed + 错误（保留现场供排查）。
// 终态写入后通知 observer（application 自动刷新工作表格）。非 fork 节点
// no-op。
//
// 生命周期释放（内存）：节点终态 = 它的"活会话"结束。此时把记录里的
// framework Session 引用摘掉——那个对象图带着整条 ReAct 历史、最后一次 loop
// 的 trace 树与最近一次发布的历史快照，是每个子代理最大的一块常驻内存。已完成
// 节点的可读会话由 SubagentSessions 的历史快照（refreshLiveHistory + snapshots）
// 与持久化记录提供，不再需要活会话；不摘的话，只要记录还在（有界保留期内），
// 整张对象图就永远不可回收。
func (s *SubagentTree) CompleteSubagentNode(nodeID, summary string, runErr error) {
	if s == nil || nodeID == "" {
		return
	}
	s.mu.Lock()
	record := s.nodes[nodeID]
	if record == nil {
		s.mu.Unlock()
		return
	}
	record.summary = summary
	record.endedAt = time.Now()
	record.session = nil
	if runErr != nil {
		record.status = terminalStatusForError(runErr)
		record.errorMsg = runErr.Error()
		s.mu.Unlock()
		s.notify()
		return
	}
	record.status = SubAgentDone
	s.pruneDoneBeyondCapLocked()
	s.mu.Unlock()
	s.notify()
}

// subagentStatusCarrier 允许结构化错误（如跨进程 subsessionFailure）显式声明终态
// （例如 SubAgentInterrupted），避免在树层被一律折成 failed。
type subagentStatusCarrier interface {
	SubAgentStatus() dto.SubAgentNodeStatus
}

func terminalStatusForError(runErr error) SubAgentNodeStatus {
	var carrier subagentStatusCarrier
	if errors.As(runErr, &carrier) {
		if carrier.SubAgentStatus() == SubAgentInterrupted {
			return SubAgentInterrupted
		}
	}
	if errors.Is(runErr, context.Canceled) {
		return SubAgentInterrupted
	}
	return SubAgentFailed
}

// pruneDoneBeyondCapLocked 保留最近 subagentTreeRetainDone 个 done 节点
// （调用方持锁）；超限清理 endedAt 最旧的 done。
func (s *SubagentTree) pruneDoneBeyondCapLocked() {
	var done []*subagentNodeRecord
	for _, record := range s.nodes {
		if record.status == SubAgentDone {
			done = append(done, record)
		}
	}
	if len(done) <= subagentTreeRetainDone {
		return
	}
	sort.Slice(done, func(left, right int) bool {
		if done[left].endedAt.Equal(done[right].endedAt) {
			return done[left].id < done[right].id
		}
		return done[left].endedAt.Before(done[right].endedAt)
	})
	for _, record := range done[:len(done)-subagentTreeRetainDone] {
		s.removeNodeLocked(record.id)
	}
}

// removeNodeLocked 从注册表移除节点（调用方持锁）：删除节点记录与其子
// 节点列表，并从父节点 children 列表摘除。done 节点完成即清掉。
func (s *SubagentTree) removeNodeLocked(nodeID string) {
	record := s.nodes[nodeID]
	if record == nil {
		return
	}
	parent := record.parentID
	delete(s.nodes, nodeID)
	delete(s.children, nodeID)
	if parent == "" {
		return
	}
	list := s.children[parent]
	for index, childID := range list {
		if childID == nodeID {
			s.children[parent] = append(list[:index], list[index+1:]...)
			return
		}
	}
}

// Clear 清空整棵树（GUI"清空"入口：一次移除全部节点，含失败节点与
// 嵌套层级；详情数据面在 nodeSessions 注册表，不受影响）。
func (s *SubagentTree) Clear() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes = make(map[string]*subagentNodeRecord)
	s.children = make(map[string][]string)
	return nil
}

// Restore 从持久化记录重建 fork 树节点（重启/恢复锚点）：
// 运行中/崩溃遗留节点从 Record 恢复；父级未知时统一挂到主代理
// 根下。恢复完成后通知 observer（application 工作表格自动刷新，认领回填
// subagent:<节点会话ID>）。
//
// mainSessionID 是**这些记录的主会话**（调用方按自己 List 的会话传入）：恢复
// 进来的节点因此带归属会话，工作表格才不会把这些行摊给"正在被同步的会话"。
// 空串表示调用方不知道归属（测试/旧装配），此时保留节点已有的标记。
//
// belongsToCurrent 可选：报告某条记录是否属于**当前视图的主会话**。运行期
// persistLocked 会把还在跑的节点写进它所属主会话的记录里（Status="running"），
// 而恢复是"切到哪个会话就按哪个会话的记录重建树"——若不过滤，别的会话的
// running 记录会在当前会话的树上长出一个 interrupted 节点（工作表格跟着显示
// "中断"），而那个子代理其实还在跑。nil 谓词表示不过滤（启动期崩溃恢复与
// 既有测试口径）。
//
// 本进程仍在跑的节点（内存态有活会话）不被记录覆盖：崩溃口径（running →
// interrupted）只适用于"记录的主人已经不在这个进程里"，照搬会把手头正在跑
// 的节点显示成中断。
func (s *SubagentTree) Restore(records []storeworkunit.Record, mainSessionID string, belongsToCurrent func(storeworkunit.Record) bool) {
	if s == nil || len(records) == 0 {
		return
	}
	mainSessionID = strings.TrimSpace(mainSessionID)
	s.mu.Lock()
	for _, record := range records {
		if record.NodeID == "" {
			continue
		}
		if exists := s.nodes[record.NodeID]; exists != nil && exists.isLive() {
			continue
		}
		if belongsToCurrent != nil && !belongsToCurrent(record) {
			continue
		}
		node := &subagentNodeRecord{
			id:            record.NodeID,
			parentID:      dto.MainAgentNodeID,
			goal:          record.Goal,
			status:        restoredSubAgentStatus(record.Status),
			summary:       record.Summary,
			errorMsg:      record.Error,
			sessionID:     record.SessionID,
			mainSessionID: mainSessionID,
			startedAt:     record.StartedAt,
			endedAt:       record.EndedAt,
		}
		if len(record.ContextJSON) > 0 {
			var snap snapshot.ContextSnapshot
			if err := json.Unmarshal(record.ContextJSON, &snap); err == nil {
				node.contextSnap = &snap
			}
		}
		if existing := s.nodes[node.id]; existing != nil {
			node.session = existing.session
			if node.mainSessionID == "" {
				node.mainSessionID = existing.mainSessionID
			}
			if node.status == SubAgentQueued || node.status == SubAgentRunning {
				if existing.status == SubAgentDone || existing.status == SubAgentFailed {
					node.status = existing.status
				}
			}
		}
		s.nodes[node.id] = node
		if !containsString(s.children[dto.MainAgentNodeID], node.id) {
			s.children[dto.MainAgentNodeID] = append(s.children[dto.MainAgentNodeID], node.id)
		}
	}
	s.mu.Unlock()
	s.notify()
}

// restoredSubAgentStatus 把持久化状态映射为树投影状态：崩溃遗留的
// running/queued 记录在重启后标记为 interrupted（不再是"运行中/排队"的
// 假象），done/failed 原样保留，未知 → interrupted（保守口径：残留记录
// 说明父会话没有等到它收敛）。
func restoredSubAgentStatus(status string) SubAgentNodeStatus {
	// "还在跑"的判据只有一份（workunit.InFlight）：记录里说 queued/running 的这一格
	// 与回灌判中断（Resume.Interrupted）用的是同一条。
	switch {
	case workunit.InFlight(status):
		return SubAgentInterrupted
	case status == SubAgentDone.String():
		return SubAgentDone
	case status == SubAgentFailed.String():
		return SubAgentFailed
	default:
		return SubAgentInterrupted
	}
}

// isLive 报告节点是否仍由**本进程**承载（记录只是过期快照、真实状态在本进程
// 内存里）。两条判据任一成立即可，覆盖两类节点：
//   - plan 节点：RegisterSession 挂上会话引用，结束经 UnregisterSession 摘除；
//   - fork 节点：会话引用不挂树，但终态写入（CompleteSubagentNode）同时清空
//     session 并落 endedAt —— 所以"非终态且未落结束时间"就是活着。
func (r *subagentNodeRecord) isLive() bool {
	if r == nil {
		return false
	}
	if r.session != nil {
		return true
	}
	return (r.status == SubAgentQueued || r.status == SubAgentRunning) && r.endedAt.IsZero()
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// SummaryFor 返回节点最后一次完成的输出摘要（复用判定：子代理跑完但外层
// 结果返回失败（final_output 被截断/read_tool_result 失败）时，retry 可以
// 直接读回已保存输出，避免重跑浪费 token）。仅 done 节点且摘要非空才算
// 可复用；failed/queued/running 无完整输出 → 空串。
func (s *SubagentTree) SummaryFor(nodeID string) string {
	if s == nil || nodeID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record := s.nodes[nodeID]
	if record == nil || record.status != SubAgentDone || record.summary == "" {
		return ""
	}
	return record.summary
}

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
