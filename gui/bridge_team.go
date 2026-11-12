package gui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// SubagentSessionDetail 返回子代理节点详情（会话记录 + 上下文快照 +
// 功能打点；条目详情弹窗唯一的数据面）。
//
// `sessionID` 是**隧道路由键**（v25：板按它把请求转发到归属 sessiond 的
// subagentview.Coordinator——详情数据只在宿主进程里）。两段必填、缺号显式报错
// （与 AgentTeamRoleSnapshot 的 role_session_id 同一纪律：缺号即报错，不猜）。
// 回退链：`SubagentDetail`（v25 线上窄面）→ `Subagents.Detail`（mono 测试夹具
// 路径，无路由键）→ unwired 显式报错。
func (bridge *Bridge) SubagentSessionDetail(nodeID, sessionID string) (*protocol.SubagentDetail, error) {
	ctx := bridge.requestContext()
	if trimmed := strings.TrimSpace(sessionID); trimmed != "" && bridge.deps.SubagentDetail != nil {
		return bridge.deps.SubagentDetail.SubagentDetail(ctx, trimmed, nodeID)
	}
	// 回退：进程内读法（mono 形态 / 测试夹具）。那一面没有 session_id 参数，
	// 是同一语义在单进程里的形状，不与线上读面合并。
	return bridge.deps.Subagents.Detail(ctx, nodeID)
}

// ClearSubagentTree 清空子代理树（工作区「子代理」分区清空按钮）。
func (bridge *Bridge) ClearSubagentTree() error {
	return bridge.deps.Subagents.ClearTree(bridge.requestContext())
}

// UpdateWorkItemStatus 更新工作表格任务状态（参数透传；业务校验在
// application 层，Bridge 不维护状态）。
func (bridge *Bridge) UpdateWorkItemStatus(id, status string) error {
	return bridge.deps.WorkItems.UpdateWorkItemStatus(bridge.requestContext(), id, status)
}

// AgentTeamRoleSnapshot 读取某个角色会话的只读观察面（成员行「查看会话」/ 团队看板
// 「员工会话」入口）：EXEC（main）与 ADVISOR（tl）等角色各自有独立会话，前端据此把
// 两个 agent 的真实行分开显示，而不是把角色正文混进主会话。只读，不写任何状态。
//
// 方法名**保留不改**（2026-10-12 J-1a 的显式口径）：前端 `gui/frontend/dist/app.js`
// 按这个名字调 RPC，改名等于给并行条目制造一次无谓联动。它是**通用角色会话只读
// 观察面**，与已经退场的 Agent Team 装配面无关。
//
// 2026-10-12 起 `role_session_id` 必填，调用方自己给：此前"只带 role_name"的回退是
// 从成员表（`AgentTeamView`）反解角色会话号——那张成员表已随装配面退场，回退没有
// 事实来源，所以这里**不再有回退**（缺号即报错，不再猜）。
func (bridge *Bridge) AgentTeamRoleSnapshot(sessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error) {
	if bridge.deps.RoleSessions == nil {
		return dto.RoleSnapshot{}, errors.New("当前 Application 未装配角色会话读面")
	}
	roleName = strings.TrimSpace(roleName)
	if roleName == "" {
		return dto.RoleSnapshot{}, errors.New("角色名不能为空")
	}
	session := bridge.roleSessionTarget(sessionID)
	if session == "" {
		return dto.RoleSnapshot{}, errors.New("当前没有可查看的角色会话")
	}
	roleSessionID = strings.TrimSpace(roleSessionID)
	if roleSessionID == "" {
		return dto.RoleSnapshot{}, fmt.Errorf("角色 %s 还没有独立会话（role_session_id 必填）", roleName)
	}
	return bridge.deps.RoleSessions.RoleSnapshot(bridge.requestContext(), session, roleName, roleSessionID)
}

// TeammateSessionLive 读取**当前 teammate 会话**的实时只读投影（"这件事的会话此刻在
// 说什么"）——团队看板里点开一个工作项/一位 teammate 时用它，而不是读会话库。
//
// 为什么要单开一个读面（2026-10-04 用户口径：查看 teammate 的会话"全是历史会话"）：
// 员工的角色会话是落盘的长期历史（跨工作项、跨轮次）；而一 Work Item 有**自己的会话**
// （一 Work Item 一套 Session + worktree），那一轮活是**进程内执行面**（刻意不接
// DurableHistory）——从会话库读它只会读到主会话的历史。
//
// 只读，不写任何状态；会话不在本进程里 → Running=false 的视图（调用方据此如实说明，
// 而不是假装"看到的是空的当前会话"）。
func (bridge *Bridge) TeammateSessionLive(roleSessionID string) (dto.TeammateSessionLiveView, error) {
	return bridge.teammateSessionLive(roleSessionID, 0, 0, false)
}

// TeammateSessionLivePage 是同一份读数的**分页读法**（有界窗口 + 分页）：前端"翻页"用
// 它（offset 从该会话第一条算起；limit<=0 → 后端默认页大小）。与 TeammateSessionLive
// 共用同一份裁剪/分页判据，桥只做参数归一与转发，不缓存、不推导第二份事实。
func (bridge *Bridge) TeammateSessionLivePage(roleSessionID string, offset, limit int) (dto.TeammateSessionLiveView, error) {
	return bridge.teammateSessionLive(roleSessionID, offset, limit, true)
}

// WorkItemExecution is the single server read for WorkItem details and the
// teammate WorkItem progress/session page.
func (bridge *Bridge) WorkItemExecution(mainSessionID, itemID string, offset, limit int) (dto.WorkItemExecutionView, error) {
	if bridge.deps.WorkItems == nil {
		return dto.WorkItemExecutionView{}, errors.New("当前 Application 未装配工作项读面")
	}
	return bridge.deps.WorkItems.WorkItemExecution(bridge.requestContext(), strings.TrimSpace(mainSessionID), strings.TrimSpace(itemID), dto.ConversationViewRequest{
		Offset: offset, Limit: limit,
	})
}

// TeammateInspection returns prompt, plugin, limit, and permission details.
func (bridge *Bridge) TeammateInspection(mainSessionID, role string) (dto.TeammateInspectionView, error) {
	if bridge.deps.WorkItems == nil {
		return dto.TeammateInspectionView{}, errors.New("当前 Application 未装配工作项读面")
	}
	return bridge.deps.WorkItems.TeammateInspection(bridge.requestContext(), strings.TrimSpace(mainSessionID), strings.TrimSpace(role))
}

// ToolResultContent 按 result_ref 分页读回完整工具输出（快照被截断的
// 工具输出，"加载完整输出"数据源；参数透传，业务校验在 application 层）。
func (bridge *Bridge) ToolResultContent(resultRef string, offset, limit int) (protocol.ToolResultPage, error) {
	return bridge.deps.References.ToolResultContent(bridge.requestContext(), resultRef, offset, limit)
}

// ToolRecordBoard 返回工具记录看板（会话级读数：当前视图会话自己的累计）。
//
// 走"按需拉取"而不是快照：快照是**会话作用域**的可重放状态，把进程级计数塞进去会
// 让"重放一份会话快照"听起来像"重放这台机器的计数"（与 PerfStats 同一条理由）。
func (bridge *Bridge) ToolRecordBoard() protocol.ToolRecordBoard {
	if bridge.deps.ToolRecords == nil {
		return protocol.ToolRecordBoard{}
	}
	return bridge.deps.ToolRecords.Board(bridge.requestContext())
}

// SetToolRecordEnabled 开关工具记录计数（设置里那一个开关；返回生效值）。
//
// 未装配记录面的宿主显式报错（而不是静默返回 false）：用户按了开关却什么都没发生，
// 比"这个宿主不支持"更坏。
func (bridge *Bridge) SetToolRecordEnabled(enabled bool) (bool, error) {
	if bridge.deps.ToolRecords == nil {
		return false, fmt.Errorf("工具记录未装配（宿主不支持计数开关）")
	}
	return bridge.deps.ToolRecords.SetEnabled(bridge.requestContext(), enabled)
}
