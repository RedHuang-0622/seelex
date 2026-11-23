// schedule_tools.go — 定时任务运维工具面的装配入口。
//
// 单独成文件（而不是继续堆进 tools.go）：tools.go 已接近单文件预算，而这里只做
// 一件事——把 `*assemble.Runtime` 同时当作注册面与 Port 交出去。工具的形状、
// 动作词表与错误语义住在 `backend/tool/schedule`，状态与判据住在
// `backend/engine/schedule`；本文件不持有任何状态。
package sessiondapp

import (
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	scheduletool "github.com/RedHuang-0622/seelex/backend/tool/schedule"
)

// RegisterScheduledTaskTools 注册 scheduled_task_board（只读看板）与
// scheduled_task_manage（写入面）。**主代理会话与 worker 任务会话共用这一份
// 工具表**（注册在进程级 Runtime 上，不在 master 分支单独注册）：
//
//   - `scheduled_task_board` 归 ro：所有主体都有读位，免审批——"全局看板，所有
//     agent 都可以使用"就是这一条；
//   - `scheduled_task_manage` 归 ctl：改的是循环控制流与编排（与 team_work /
//     fork_subagents 同族），子代理（sub）在 ctl 断位、员工（emp）同样断位，
//     因此 worker 现阶段只能读看板。是否给 worker 写权是**待用户裁决项**，
//     本批不放宽 ctl 位（见交付报告）。
//
// 全局看板 = 既有全局定时任务台账（`<数据根>/.seelex/scheduled-tasks.jsonl`），
// 这里不新建第二份存储、不按会话/项目分区。
func RegisterScheduledTaskTools(runtime *assemble.Runtime) {
	if runtime == nil {
		return
	}
	scheduletool.RegisterScheduledTaskTools(runtime, runtime)
}

// 结构满足 + 编译期断言：工具面只依赖这六个动词，Runtime 是它们的既有实现
// （create/update/cancel 的转发面见 backend/engine/assemble/runtime_schedule.go）。
var _ scheduletool.Port = (*assemble.Runtime)(nil)
