// Package schedule 是**定时任务运维工具面**的落点：模型看得见的两把工具
// `scheduled_task_board`（只读看板）与 `scheduled_task_manage`（改动入口）。
//
// 分工与 backend/tool 的其它叶子包一致：
//
//   - **工具形状**（工具名 / 描述 / JSON schema / 入参校验 / 返回值形状 / 周期
//     描述）住本包，判据只写一处；
//   - **状态与语义**（任务定义、排期、最小周期、白名单命令、触发与恢复）仍在
//     `backend/engine/schedule`，本包只经 `Port` 的既有方法转发，不重算任何
//     排期语义，也不新建第二份任务存储；
//   - **装配**在 `boot/sessiondapp`：`*assemble.Runtime` 结构满足 `Port`（编译期
//     断言写在装配处），进程内所有会话（主代理、子代理、员工回合）共用同一份
//     工具表——可见性由权限路由组裁决（board 归 ro、manage 归 ctl）。
//
// 为什么是"看板"而不是"按会话/项目分区的任务表"：定时任务的定义是**全局唯一
// 一份**（`<数据根>/.seelex/scheduled-tasks.jsonl`，append-only、不按项目分区、
// 不按会话分片）。本包把这个既有全局台账投影成"所有 agent 都能读的看板"，
// 而不是再造一个看板存储。
package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 工具名（模型面上的名字）。
const (
	// ToolBoard 是只读看板：list（全部任务投影）/ history（某任务的运行记录）。
	ToolBoard = "scheduled_task_board"
	// ToolManage 是写入面：create / update / enable / disable / delete / run_now。
	ToolManage = "scheduled_task_manage"
)

// 动作词表（一个工具只落一个路由组；读写分成两把，词表按工具分槽）。
const (
	boardActionList    = "list"
	boardActionHistory = "history"

	manageActionCreate  = "create"
	manageActionUpdate  = "update"
	manageActionEnable  = "enable"
	manageActionDisable = "disable"
	manageActionDelete  = "delete"
	manageActionRunNow  = "run_now"
)

// history 的日志条数口径（运行日志尾部在调度器侧本来就是有界环）。
const (
	// DefaultHistoryLimit 是 history 不带 limit 时返回的日志条数。
	DefaultHistoryLimit = 20
	// MaxHistoryLimit 是 history 的硬上限（再多也不会有：调度器只留这么长）。
	MaxHistoryLimit = 50
)

// Port 是定时任务域的**消费方窄端口**：只有看板与运维真正用到的六个动词。
//
// 读面直接复用调度器的快照投影（`ScheduledTaskStatus` / `ScheduledCommandInfo`），
// 写面一律落到 `schedule.State` 的既有 create/update/cancel 路径；`run_now` 走
// `RunScheduledTaskNow`（调度器把这条任务标记为"立即到期"，由既有 tick 执行），
// 本包不自己起 goroutine、不自己执行任务。
type Port interface {
	// ScheduledTasksSnapshot 返回**全部**任务只读快照（全局台账的投影）。
	ScheduledTasksSnapshot() []dto.ScheduledTaskStatus
	// ScheduledCommands 返回白名单命令展示信息（kind=command 的合法取值）。
	ScheduledCommands() []dto.ScheduledCommandInfo
	// ScheduleTask 创建任务（校验与持久化都在域内）。
	ScheduleTask(ctx context.Context, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	// UpdateScheduledTask 用一份完整定义覆盖既有任务（PUT 语义）。
	UpdateScheduledTask(ctx context.Context, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	// CancelScheduledTask 取消并移除任务。
	CancelScheduledTask(id string) error
	// RunScheduledTaskNow 把一条任务标记为立即到期（下一次调度 tick 执行）。
	RunScheduledTaskNow(id string) error
}

// ToolRegistrar 是注册动作需要的最小工具面（*assemble.Runtime 结构满足它）。
type ToolRegistrar interface {
	RegisterTool(
		name, description string,
		inputSchema map[string]interface{},
		handler func(context.Context, string) (string, error),
	)
}

// RegisterScheduledTaskTools 把两把定时任务工具登记进工具面。
//
// 顺序是对外行为（工具表的呈现顺序），保持 board → manage。
func RegisterScheduledTaskTools(registrar ToolRegistrar, port Port) {
	registrar.RegisterTool(ToolBoard, boardDescription(), boardSchema(), BoardHandler(port))
	registrar.RegisterTool(ToolManage, manageDescription(), manageSchema(), ManageHandler(port))
}

// BoardHandler 返回 scheduled_task_board 的 handler。
func BoardHandler(port Port) func(context.Context, string) (string, error) {
	return func(_ context.Context, argsJSON string) (string, error) {
		var input struct {
			Action string `json:"action"`
			ID     string `json:"id"`
			Limit  int    `json:"limit"`
		}
		if err := decodeArgs(ToolBoard, argsJSON, &input); err != nil {
			return "", err
		}
		switch action := strings.TrimSpace(input.Action); action {
		case "":
			return "", fmt.Errorf("%s: action 不能为空（可选：%s / %s）", ToolBoard, boardActionList, boardActionHistory)
		case boardActionList:
			return boardList(port)
		case boardActionHistory:
			return boardHistory(port, input.ID, input.Limit)
		default:
			return "", fmt.Errorf("%s: 未知 action %q（可选：%s / %s）",
				ToolBoard, action, boardActionList, boardActionHistory)
		}
	}
}

// ManageHandler 返回 scheduled_task_manage 的 handler。
func ManageHandler(port Port) func(context.Context, string) (string, error) {
	return func(ctx context.Context, argsJSON string) (string, error) {
		var input manageArgs
		if err := decodeArgs(ToolManage, argsJSON, &input); err != nil {
			return "", err
		}
		action := strings.TrimSpace(input.Action)
		id := strings.TrimSpace(input.ID)
		switch action {
		case "":
			return "", fmt.Errorf("%s: action 不能为空（可选：%s）", ToolManage, strings.Join(manageActionWords(), " / "))
		case manageActionCreate:
			spec, err := input.spec(specDefaults{Enabled: true})
			if err != nil {
				return "", err
			}
			status, err := port.ScheduleTask(ctx, spec)
			if err != nil {
				return "", fmt.Errorf("%s: %w", ToolManage, err)
			}
			return taskResult(action, status)
		case manageActionUpdate:
			if id == "" {
				return "", fmt.Errorf("%s: action=update 需要 id", ToolManage)
			}
			current, err := currentTask(port, id)
			if err != nil {
				return "", err
			}
			// 整体替换，但"没说就别改"的三格（enabled / session_mode /
			// target_session_id）保留当前值：一次编辑不该把任务静默停掉，也不该把
			// continue_task 的目标会话洗成零值。
			spec, err := input.spec(specDefaults{
				Enabled:         current.Enabled,
				SessionMode:     current.SessionMode,
				TargetSessionID: current.TargetSessionID,
			})
			if err != nil {
				return "", err
			}
			status, err := port.UpdateScheduledTask(ctx, id, spec)
			if err != nil {
				return "", fmt.Errorf("%s: %w", ToolManage, err)
			}
			return taskResult(action, status)
		case manageActionEnable, manageActionDisable:
			current, err := currentTask(port, id)
			if err != nil {
				return "", err
			}
			if current.OneShot {
				return "", fmt.Errorf("%s: 一次性任务不支持 %s（创建即启用，执行后自动停用；要改时刻请用 update 重给 run_at）",
					ToolManage, action)
			}
			spec := specFromStatus(*current)
			spec.Enabled = action == manageActionEnable
			status, err := port.UpdateScheduledTask(ctx, id, spec)
			if err != nil {
				return "", fmt.Errorf("%s: %w", ToolManage, err)
			}
			return taskResult(action, status)
		case manageActionDelete:
			if id == "" {
				return "", fmt.Errorf("%s: action=delete 需要 id", ToolManage)
			}
			if err := port.CancelScheduledTask(id); err != nil {
				return "", fmt.Errorf("%s: %w", ToolManage, err)
			}
			return encodeResult(map[string]interface{}{"action": action, "id": id, "deleted": true})
		case manageActionRunNow:
			if id == "" {
				return "", fmt.Errorf("%s: action=run_now 需要 id", ToolManage)
			}
			if err := port.RunScheduledTaskNow(id); err != nil {
				return "", fmt.Errorf("%s: %w", ToolManage, err)
			}
			return encodeResult(map[string]interface{}{
				"action": action, "id": id, "queued": true,
				"note": "已排入调度循环，下一次 tick 立刻执行（异步）；运行结果用 " + ToolBoard + " action=history 查看",
			})
		default:
			return "", fmt.Errorf("%s: 未知 action %q（可选：%s）",
				ToolManage, action, strings.Join(manageActionWords(), " / "))
		}
	}
}

func manageActionWords() []string {
	return []string{manageActionCreate, manageActionUpdate, manageActionEnable,
		manageActionDisable, manageActionDelete, manageActionRunNow}
}

// manageArgs 是写入面的入参形状（create / update 的定义字段与启用态切换共用）。
type manageArgs struct {
	Action string `json:"action"`
	ID     string `json:"id"`

	Name              string `json:"name"`
	Kind              string `json:"kind"`
	PeriodUnit        string `json:"period_unit"`
	PeriodValue       int    `json:"period_value"`
	IntervalSeconds   int64  `json:"interval_seconds"`
	StartClock        string `json:"start_clock"`
	StartWeekday      int    `json:"start_weekday"`
	RunAt             string `json:"run_at"`
	Command           string `json:"command"`
	Prompt            string `json:"prompt"`
	Enabled           *bool  `json:"enabled"`
	SessionMode       string `json:"session_mode"`
	TargetSessionID   string `json:"target_session_id"`
	SessionID         string `json:"session_id"`
	WorkspaceID       string `json:"workspace_id"`
	PermissionProfile string `json:"permission_profile"`
	// legacy: 仅读时映射。旧档位入参仍可读（经唯一映射折成 permission_profile）。
	PermissionTier  string   `json:"permission_tier"`
	Plugins         []string `json:"plugins"`
	ReasoningEffort string   `json:"reasoning_effort"`
	LoopLimit       int      `json:"loop_limit"`
}

// specDefaults 是"入参没给这一格时"的取值（create 与 update 各一套）。
type specDefaults struct {
	Enabled         bool
	SessionMode     string
	TargetSessionID string
}

// spec 把入参映射成任务定义。
//
// 这里只做**形状映射**：什么算一个合法定义（周期搭配、最小周期、白名单命令、
// 锚点规则、一次性语义、会话落点模式、装配归一）全部由调度器的 normalizeSpec
// 判定，本包不写第二份判据，也不在这里静默兜底。
//
// 落点两格的口径：`session_mode` 显式给出时**不继承**旧目标会话（换模式就该
// 重新给目标；继续拿旧 target 只会和 new_session 语义打架）；`session_mode` 没给
// 时两格都按 defaults 继承（update 的"没说就别改"）。
func (args manageArgs) spec(defaults specDefaults) (dto.ScheduledTaskSpec, error) {
	var runAt time.Time
	if raw := strings.TrimSpace(args.RunAt); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return dto.ScheduledTaskSpec{}, fmt.Errorf(
				"%s: run_at 需要 RFC3339 时刻（如 2026-11-23T09:00:00+08:00）: %w", ToolManage, err)
		}
		runAt = parsed
	}
	enabled := defaults.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	rawMode := strings.TrimSpace(args.SessionMode)
	sessionMode := rawMode
	targetSessionID := strings.TrimSpace(args.TargetSessionID)
	if rawMode == "" {
		sessionMode = defaults.SessionMode
		if targetSessionID == "" {
			targetSessionID = defaults.TargetSessionID
		}
	}
	return dto.ScheduledTaskSpec{
		Name:              strings.TrimSpace(args.Name),
		Kind:              dto.ScheduledTaskKind(strings.TrimSpace(args.Kind)),
		Interval:          time.Duration(args.IntervalSeconds) * time.Second,
		PeriodUnit:        dto.PeriodUnit(strings.TrimSpace(args.PeriodUnit)),
		PeriodValue:       args.PeriodValue,
		StartClock:        strings.TrimSpace(args.StartClock),
		StartWeekday:      args.StartWeekday,
		RunAt:             runAt,
		Command:           strings.TrimSpace(args.Command),
		Prompt:            strings.TrimSpace(args.Prompt),
		Enabled:           enabled,
		SessionID:         strings.TrimSpace(args.SessionID),
		SessionMode:       sessionMode,
		TargetSessionID:   targetSessionID,
		WorkspaceID:       strings.TrimSpace(args.WorkspaceID),
		PermissionProfile: scheduleProfileArg(args.PermissionProfile, args.PermissionTier),
		Plugins:           args.Plugins,
		ReasoningEffort:   strings.TrimSpace(args.ReasoningEffort),
		LoopLimit:         args.LoopLimit,
	}, nil
}

// scheduleProfileArg 选任务声明的权限模式入参：新键优先，旧档位键只在读时兜底
// （真正的折算由调度器 normalizeSpec 经 policy.ResolveProfileValue 完成，本处不映射）。
func scheduleProfileArg(profile, legacyTier string) string {
	if trimmed := strings.TrimSpace(profile); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(legacyTier)
}

// decodeArgs 解析工具入参（空串显式报错，不把"没给参数"当空对象）。
func decodeArgs(tool, argsJSON string, target any) error {
	if strings.TrimSpace(argsJSON) == "" {
		return fmt.Errorf("%s: 参数不能为空", tool)
	}
	if err := json.Unmarshal([]byte(argsJSON), target); err != nil {
		return fmt.Errorf("%s: 参数不是合法 JSON: %w", tool, err)
	}
	return nil
}

// encodeResult 把回执编成工具结果正文。
func encodeResult(payload map[string]interface{}) (string, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
