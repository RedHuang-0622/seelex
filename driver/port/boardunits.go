package port

// boardunits.go —— 板侧只读/小写面的四个 unit 端口，一个 unit 一个接口。
//
// 放在同一个文件而不是四个文件，是因为它们**各自只有一个动作面、几行**：拆开只会
// 制造四个只有 import 与注释的壳（审美规则：可删性）。板侧 unit 的归属仍是一对一的：
//
//	ToolRecords   → toolrecordunit（tool_record.board）
//	Subagents     → subagentunit  （已在 subagent.go：execution.subagent_list）
//	ScheduledTasks→ scheduleunit  （schedule.list / schedule.edit）
//	WorkItems     → workitemunit  （work_item.board / work_item.write）
//	References    → referenceunit （reference.tool_result）
//	RoleSessionReader → roleunit  （role_session.read）
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）。
//
// D23：本文件四个 unit 端口的**全部**方法都带 `ctx` 作首参——端口是跨进程契约，
// 统一形状比"这一格今天用不上 ctx"更值钱（W4 之后它们逐个走 D22 隧道）。owner 侧
// 仍不带 `ctx`，由 `boot` 的 mono 适配器一行转发并丢弃（与 D20 同一把尺）。

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// ToolRecords 是工具台账看板与开关面（唯一 owner：
// `application/execution/toolrecord.Application`）。
//
// `Enabled` / `SetEnabled` 是**边缘**能力（plan §4：台账面板退场不影响其余功能），
// `Board` 是它的读面；两者同属一个 owner，因此同接口——但装配处必须按边缘处理，
// 缺装配时面板自述原因，不许静默空表。
type ToolRecords interface {
	// Board 读的是 owner 已累积的台账投影（纯内存读），不返回 error（D21）；
	// 未装配时面板自述原因，那是装配表的事，不是这一格的返回值。
	//
	// 驱动面：板上**没有** `tool_record.board` 这个方法（判据见
	// `test/driver_board_faces_test.go`），所以 hubclient 不实现这一格；要接先记账
	// （WORK-PLAN §2 D25）+ 升 ProtoVersion。
	Board(ctx context.Context) protocol.ToolRecordBoard
	// Enabled 读一个布尔开关（纯状态位），不返回 error（D21）。
	Enabled(ctx context.Context) bool
	SetEnabled(ctx context.Context, enabled bool) (bool, error)
}

// ScheduledTasks 是定时任务增改删面（唯一 owner：
// `application/admin/scheduler.SchedulerApplication`）。
type ScheduledTasks interface {
	ScheduleTask(ctx context.Context, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	UpdateScheduledTask(ctx context.Context, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	CancelScheduledTask(ctx context.Context, id string) error
}

// WorkItems 是工作项、teammate 与会话实时投影面（唯一 owner：
// `application/execution.WorkItemApplication`）。
type WorkItems interface {
	WorkItemExecution(ctx context.Context, mainSessionID, itemID string, page dto.ConversationViewRequest) (dto.WorkItemExecutionView, error)
	TeammateInspection(ctx context.Context, mainSessionID, role string) (dto.TeammateInspectionView, error)
	// SessionLive 读本进程的实时投影（纯内存读，逐字段拷贝），不返回 error（D21）。
	// 驱动面：板上没有 `work_item.*` 的方法（同一份判据），hubclient 不实现这一格。
	SessionLive(ctx context.Context, sessionID string) dto.TeammateSessionLiveView
	// SessionPage 是 SessionLive 的分页切片（纯内存读），不返回 error（D21）。
	// 驱动面：同上（`work_item.*` 零条），hubclient 不实现这一格。
	SessionPage(ctx context.Context, sessionID string, offset, limit int) dto.TeammateSessionLiveView
	UpdateWorkItemStatus(ctx context.Context, id, status string) error
}

// References 是工具结果引用读面（唯一 owner：`application/reference.Application`）。
type References interface {
	ToolResultContent(ctx context.Context, resultRef string, offset, limit int) (protocol.ToolResultPage, error)
}

// RoleSessionReader 是角色会话只读观察面（唯一 owner：装配后的
// `contract.RoleSessionsPort`）。
type RoleSessionReader interface {
	RoleSnapshot(ctx context.Context, mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error)
}
