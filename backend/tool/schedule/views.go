package schedule

// views.go — 任务快照 → 模型面投影（看板、运行记录与写操作回执共用一份形状）。
//
// 这里只有**展示**：周期描述、归属投影、时间格式化。任何"这算不算合法任务"
// 的判定都不在这里（那是调度器 normalizeSpec 的事）。

import (
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func boardList(port Port) (string, error) {
	tasks := port.ScheduledTasksSnapshot()
	views := make([]map[string]interface{}, 0, len(tasks))
	for _, status := range tasks {
		views = append(views, taskView(status))
	}
	commands := make([]map[string]interface{}, 0)
	for _, info := range port.ScheduledCommands() {
		commands = append(commands, map[string]interface{}{
			"key": info.Key, "label": info.Label, "description": info.Description,
		})
	}
	return encodeResult(map[string]interface{}{
		"count": len(views), "tasks": views, "commands": commands,
	})
}

func boardHistory(port Port, id string, limit int) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", fmt.Errorf("%s: action=history 需要 id", ToolBoard)
	}
	var found *dto.ScheduledTaskStatus
	for _, status := range port.ScheduledTasksSnapshot() {
		if status.ID == id {
			matched := status
			found = &matched
			break
		}
	}
	if found == nil {
		return "", fmt.Errorf("%s: 定时任务 %q 不存在", ToolBoard, id)
	}
	if limit <= 0 {
		limit = DefaultHistoryLimit
	}
	if limit > MaxHistoryLimit {
		limit = MaxHistoryLimit
	}
	log := found.LogTail
	if len(log) > limit {
		log = log[len(log)-limit:]
	}
	recent := append([]string{}, log...)
	return encodeResult(map[string]interface{}{
		"task_id":    found.ID,
		"name":       found.Name,
		"schedule":   periodDescription(*found),
		"run_count":  found.RunCount,
		"last_run":   lastRunView(*found),
		"recent_log": recent,
	})
}

// currentTask 在读面上找一条任务（找不到显式报错，不返回零值定义）。
func currentTask(port Port, id string) (*dto.ScheduledTaskStatus, error) {
	if id == "" {
		return nil, fmt.Errorf("%s: 需要 id", ToolManage)
	}
	for _, status := range port.ScheduledTasksSnapshot() {
		if status.ID == id {
			found := status
			return &found, nil
		}
	}
	return nil, fmt.Errorf("%s: 定时任务 %q 不存在", ToolManage, id)
}

// specFromStatus 把看板快照还原成一份**完整定义**（enable / disable 要整体替换）。
//
// 唯一一处需要小心的地方：周期任务的快照 `RunAt` 填的是"下次运行"（调度器
// applyDefinition 的落点），只有 `OneShot` 为真时它才是定义里的 RunAt。照抄会让
// "停用一个每天 9 点的任务"变成"把它改成一次性任务"——这里按 OneShot 分叉，
// 不靠零值巧合。
func specFromStatus(status dto.ScheduledTaskStatus) dto.ScheduledTaskSpec {
	spec := dto.ScheduledTaskSpec{
		Name:              status.Name,
		Kind:              dto.ScheduledTaskKind(status.Kind),
		Interval:          time.Duration(status.IntervalSec) * time.Second,
		PeriodUnit:        dto.PeriodUnit(status.PeriodUnit),
		PeriodValue:       status.PeriodValue,
		StartClock:        status.StartClock,
		StartWeekday:      status.StartWeekday,
		Command:           status.Command,
		Prompt:            status.Prompt,
		Enabled:           status.Enabled,
		SessionID:         status.SessionID,
		SessionMode:       status.SessionMode,
		TargetSessionID:   status.TargetSessionID,
		WorkspaceID:       status.WorkspaceID,
		PermissionProfile: status.PermissionProfile,
		Plugins:           append([]string(nil), status.Plugins...),
		ReasoningEffort:   status.ReasoningEffort,
		LoopLimit:         status.LoopLimit,
	}
	if status.OneShot {
		spec.RunAt = status.RunAt
	}
	return spec
}

// taskResult 是写操作的统一回执：动作名 + 变更后的任务投影（与看板同一份形状）。
func taskResult(action string, status *dto.ScheduledTaskStatus) (string, error) {
	if status == nil {
		return "", fmt.Errorf("%s: 任务域没有返回快照", ToolManage)
	}
	return encodeResult(map[string]interface{}{"action": action, "task": taskView(*status)})
}

// taskView 是看板/回执共用的任务投影（形状只写这一处）。
func taskView(status dto.ScheduledTaskStatus) map[string]interface{} {
	view := map[string]interface{}{
		"id":          status.ID,
		"name":        status.Name,
		"kind":        status.Kind,
		"schedule":    periodDescription(status),
		"enabled":     status.Enabled,
		"running":     status.Running,
		"one_shot":    status.OneShot,
		"run_count":   status.RunCount,
		"last_status": status.LastStatus.String(),
		"owner":       ownerView(status),
	}
	if status.Command != "" {
		view["command"] = status.Command
	}
	if status.Prompt != "" {
		view["prompt"] = status.Prompt
	}
	if !status.NextRunAt.IsZero() {
		view["next_run_at"] = status.NextRunAt.Format(time.RFC3339)
	}
	if !status.LastRunAt.IsZero() {
		view["last_run_at"] = status.LastRunAt.Format(time.RFC3339)
	}
	if status.LastResult != "" {
		view["last_result"] = status.LastResult
	}
	if status.LastError != "" {
		view["last_error"] = status.LastError
	}
	return view
}

// ownerView 是任务的**归属投影**：任务定义是全局的，没有"项目所有者"这一格；
// 有的是落点与装配——落点模式（session_mode）、目标会话（continue_task 用）、
// 工作区、上次实际落到的会话、触发时的权限档位。
func ownerView(status dto.ScheduledTaskStatus) map[string]interface{} {
	owner := map[string]interface{}{}
	if status.SessionMode != "" {
		owner["session_mode"] = status.SessionMode
	}
	if status.TargetSessionID != "" {
		owner["target_session_id"] = status.TargetSessionID
	}
	if status.SessionID != "" {
		owner["session_id"] = status.SessionID
	}
	if status.WorkspaceID != "" {
		owner["workspace_id"] = status.WorkspaceID
	}
	if status.LastSessionID != "" {
		owner["last_session_id"] = status.LastSessionID
	}
	if status.PermissionProfile != "" {
		owner["permission_profile"] = status.PermissionProfile
	}
	// legacy: 仅读时映射。旧记录只有 permission_tier 时原样透出（消费方可按同一
	// 映射读），新写入只产生 permission_profile。
	if status.PermissionTier != "" && status.PermissionProfile == "" {
		owner["permission_tier"] = status.PermissionTier
	}
	return owner
}

// lastRunView 是"上一次运行"的投影（时间零值不落格，避免 0001-01-01 噪声）。
func lastRunView(status dto.ScheduledTaskStatus) map[string]interface{} {
	view := map[string]interface{}{
		"status":    status.LastStatus.String(),
		"run_count": status.RunCount,
	}
	if !status.LastRunAt.IsZero() {
		view["at"] = status.LastRunAt.Format(time.RFC3339)
	}
	if status.LastResult != "" {
		view["result"] = status.LastResult
	}
	if status.LastError != "" {
		view["error"] = status.LastError
	}
	if status.LastSessionID != "" {
		view["session_id"] = status.LastSessionID
	}
	return view
}

// periodDescription 把周期定义渲染成一句人话（只读展示，不改任何判定）。
//
// 为什么在工具层而不是域内：这是**模型面**的展示措辞；调度器只认
// PeriodUnit/PeriodValue/StartClock 这套判定字段，把它翻译成人话不影响排期。
func periodDescription(status dto.ScheduledTaskStatus) string {
	if status.OneShot {
		if status.RunAt.IsZero() {
			return "一次性"
		}
		return "一次性（" + status.RunAt.Format(time.RFC3339) + " 执行后自动停用）"
	}
	value := status.PeriodValue
	switch dto.PeriodUnit(status.PeriodUnit) {
	case dto.PeriodMinute:
		return pluralPeriod("每分钟", "每 %d 分钟", value)
	case dto.PeriodHour:
		return pluralPeriod("每小时", "每 %d 小时", value)
	case dto.PeriodDay:
		return withClock(pluralPeriod("每天", "每 %d 天", value), status.StartClock)
	case dto.PeriodWeek:
		if value == 1 && status.StartWeekday != dto.WeekdayUnset {
			return withClock("每"+isoWeekdayLabel(status.StartWeekday), status.StartClock)
		}
		label := pluralPeriod("每周", "每 %d 周", value)
		if status.StartWeekday != dto.WeekdayUnset {
			label += " " + isoWeekdayLabel(status.StartWeekday)
		}
		return withClock(label, status.StartClock)
	case dto.PeriodMonth:
		return withClock(pluralPeriod("每月", "每 %d 月", value), status.StartClock)
	default:
		return fmt.Sprintf("固定间隔 %s", time.Duration(status.IntervalSec)*time.Second)
	}
}

// pluralPeriod 在"每 1 单位"时用单数措辞（每天 / 每 3 天），不写出 "每 1 天"。
func pluralPeriod(singular, pattern string, value int) string {
	if value <= 1 {
		return singular
	}
	return fmt.Sprintf(pattern, value)
}

func withClock(label, clock string) string {
	if strings.TrimSpace(clock) == "" {
		return label
	}
	return label + " " + clock
}

// isoWeekdayLabel 是 ISO 星期（1=周一 … 7=周日）的展示词。
func isoWeekdayLabel(weekday int) string {
	labels := [...]string{"", "周一", "周二", "周三", "周四", "周五", "周六", "周日"}
	if weekday < dto.WeekdayMonday || weekday > dto.WeekdaySunday {
		return fmt.Sprintf("星期%d", weekday)
	}
	return labels[weekday]
}
