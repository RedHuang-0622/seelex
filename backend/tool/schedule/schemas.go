package schedule

// schemas.go — 两把工具的 JSON schema 与模型面描述（对外契约的**唯一一份**）。
//
// 描述写英文（模型面），字段说明里保留中文口径以防"模型读不懂取舍"；动作词表
// 与 `schedule_tools.go` 的常量同源，不在这里另写一份。

import (
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func boardSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action": map[string]interface{}{
				"type": "string",
				"enum": []string{boardActionList, boardActionHistory},
				"description": "list = 全部定时任务（含周期描述、启用态、上次运行结果、下次运行时间、" +
					"归属与白名单命令键）；history = 某一个任务的最近运行记录",
			},
			"id": map[string]interface{}{
				"type":        "string",
				"description": "任务 ID（action=history 必填；list 不需要）",
			},
			"limit": map[string]interface{}{
				"type": "integer", "minimum": 1, "maximum": MaxHistoryLimit,
				"description": fmt.Sprintf("action=history 返回的日志条数（缺省 %d，硬上限 %d；取最近的尾部）",
					DefaultHistoryLimit, MaxHistoryLimit),
			},
		},
		"required": []string{"action"},
	}
}

func manageSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action": map[string]interface{}{
				"type": "string",
				"enum": []string{manageActionCreate, manageActionUpdate, manageActionEnable,
					manageActionDisable, manageActionDelete, manageActionRunNow},
				"description": "create 新建；update 整体替换定义（PUT）；enable / disable 改启用态；" +
					"delete 取消并移除；run_now 立即排入一次执行",
			},
			"id": map[string]interface{}{
				"type":        "string",
				"description": "任务 ID（除 create 外都必填）",
			},
			"name": map[string]interface{}{
				"type": "string", "description": "任务名称（create / update 必填，非空）",
			},
			"kind": map[string]interface{}{
				"type": "string", "enum": []string{string(dto.ScheduledTaskCommand), string(dto.ScheduledTaskPrompt)},
				"description": "任务类型：command = 跑一条白名单命令；prompt = 发起一次 agent 会话（create / update 必填）",
			},
			"period_unit": map[string]interface{}{
				"type": "string",
				"enum": []string{string(dto.PeriodMinute), string(dto.PeriodHour), string(dto.PeriodDay),
					string(dto.PeriodWeek), string(dto.PeriodMonth)},
				"description": "周期单位（缺省 = 用 interval_seconds 的固定间隔）；month 是日历月",
			},
			"period_value": map[string]interface{}{
				"type": "integer", "minimum": 1, "description": "周期数值（配合 period_unit，>= 1）",
			},
			"interval_seconds": map[string]interface{}{
				"type": "integer", "minimum": 1,
				"description": "固定间隔秒数（只在不给 period_unit 时生效；最小 30 秒）",
			},
			"start_clock": map[string]interface{}{
				"type": "string",
				"description": "周期锚点 \"HH:MM\"（只对 day / week / month 有效；空 = 以创建时刻为锚点滚动）；" +
					"给了锚点后：每天 09:00 这类墙钟时刻严格晚于当前时间才触发",
			},
			"start_weekday": map[string]interface{}{
				"type": "integer", "minimum": 1, "maximum": 7,
				"description": "周周期锚点星期（ISO 1=周一 … 7=周日；只有 period_unit=week 接受，且必须与 start_clock 同时给）",
			},
			"run_at": map[string]interface{}{
				"type":        "string",
				"description": "一次性任务的执行时刻（RFC3339，如 2026-11-23T09:00:00+08:00）；给了就是一次性任务（创建即启用、执行后自动停用，不接受周期锚点）",
			},
			"command": map[string]interface{}{
				"type":        "string",
				"description": "kind=command：白名单命令键（可用键见 scheduled_task_board 的 commands 字段）",
			},
			"prompt": map[string]interface{}{
				"type":        "string",
				"description": "kind=prompt：每次触发发给 agent 的提示词正文（非机密，会进看板投影）",
			},
			"enabled": map[string]interface{}{
				"type": "boolean",
				"description": "启用态：create 缺省 true（建一个不跑的任务是陷阱）；" +
					"update 缺省 = 保留当前启用态（不静默停用）；enable / disable 不接受这一格",
			},
			"session_mode": map[string]interface{}{
				"type": "string",
				"enum": []string{string(dto.ScheduledSessionModeNew), string(dto.ScheduledSessionModeContinue)},
				"description": "触发落点：new_session（缺省）= 每次触发新开一条会话跑这一轮；" +
					"continue_task = 继续 target_session_id 那条既有任务会话（保持上下文与 worktree）",
			},
			"target_session_id": map[string]interface{}{
				"type": "string",
				"description": "session_mode=continue_task 要落到的会话 ID（必填）；new_session 不接受这一格。" +
					"update 未给 session_mode 时沿用它；显式换了 session_mode 就必须重新给目标",
			},
			"session_id": map[string]interface{}{
				"type":        "string",
				"description": "旧字段：只给 session_id 的定义按 continue_task 解释（目标 = 这条会话），行为与历史一致；新定义请用 session_mode + target_session_id",
			},
			"workspace_id": map[string]interface{}{
				"type":        "string",
				"description": "new_session 时新会话要装配的工作区（空 = 不绑项目；任务定义本身仍是全局资产）",
			},
			"permission_profile": map[string]interface{}{
				"type":        "string",
				"description": "触发那次会话的权限模式（confirm / auto_high / plan / full；空 = 默认 confirm：后台没有人在审批弹窗上点同意，默认不再全权）",
			},
			"permission_tier": map[string]interface{}{
				"type":        "string",
				"description": "legacy: 仅读时映射。旧档位字样（manual/edit/auto/full）会被折算成 permission_profile；新定义请用 permission_profile",
			},
			"plugins": map[string]interface{}{
				"type": "array", "items": map[string]interface{}{"type": "string"},
				"description": "触发那一轮的能力包装配（空 = 继承宿主当前激活插件）",
			},
			"reasoning_effort": map[string]interface{}{
				"type":        "string",
				"description": "触发那次会话的思考强度（provider wire 词表：minimal/low/medium/high/max；空 = 装配层落默认）",
			},
			"loop_limit": map[string]interface{}{
				"type": "integer", "minimum": 0,
				"description": "触发那次会话的循环次数上限（0 = 装配层落默认）",
			},
		},
		"required": []string{"action"},
	}
}

func boardDescription() string {
	return "Read the GLOBAL scheduled-task board (shared by every agent; tasks are not partitioned per " +
		"session or project, and the ledger is the single fact for all of them). action=list returns every " +
		"task with id, name, human-readable schedule, enabled/running state, kind (command|prompt), last run " +
		"status/result, next run time and ownership (session_mode, the bound target session, workspace, and " +
		"the session the last run actually landed in), plus the whitelisted command keys usable with " +
		"kind=command. action=history returns one task's recent run record: last status/result/error plus the " +
		"bounded in-memory run log tail (newest kept; limit selects how many). Read-only and bounded. Use it " +
		"before creating a task (to see existing schedules and valid command keys) and when the user asks what " +
		"is scheduled or why a run failed. session_mode=new_session starts a NEW session on every fire; " +
		"session_mode=continue_task keeps prompting the same task session with its context and worktree."
}

func manageDescription() string {
	return "Operate the GLOBAL scheduled-task board: create / update / enable / disable / delete / run_now. " +
		"create takes a full task definition (kind + period_unit/period_value or interval_seconds, or run_at " +
		"for a one-shot) and persists it immediately; enabled defaults to true. " +
		"session_mode selects where the run lands: new_session (default) starts a new session every fire; " +
		"continue_task prompts the existing task session in target_session_id, keeping its context and " +
		"worktree. update REPLACES the whole definition (PUT): pass the same fields as create, because omitted " +
		"fields fall back to their zero value and validation will reject an incomplete definition — the " +
		"exceptions are enabled, session_mode and target_session_id, which are kept from the current task when " +
		"omitted (but when session_mode is given explicitly, target_session_id must be given again). " +
		"enable/disable rewrite the existing definition verbatim with the flipped flag; one-shot tasks cannot " +
		"be toggled (they are enabled at creation and disable themselves after running). delete cancels and " +
		"removes the task (writing a tombstone row). run_now marks an enabled task for immediate execution by " +
		"the normal scheduler tick; it is asynchronous, so read the result afterwards with " +
		"scheduled_task_board action=history. Writes reuse the scheduler's own create/update/cancel paths; " +
		"validation errors are returned as-is (nothing is silently fixed up)."
}
