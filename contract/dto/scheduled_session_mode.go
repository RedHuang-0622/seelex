package dto

import (
	"fmt"
	"strings"
)

// ScheduledSessionMode 是定时任务触发时的**落点模式**（词表封闭）。
//
// 两句话概括：
//
//   - `new_session`（**默认**）：每次触发**新开一条会话**跑这一轮（既有默认行为）；
//   - `continue_task`：**继续既有的任务会话**——把提示词投给 `TargetSessionID`
//     记录的那条会话，保持它的上下文与 worktree。
//
// 这一格只决定"落到哪条会话"，不决定触发时怎么装配（那是 PermissionProfile /
// Plugins / ReasoningEffort / LoopLimit 那一组）。
type ScheduledSessionMode string

const (
	// ScheduledSessionModeNew 每次触发新开会话（空值 = 这一档，向后兼容旧定义）。
	ScheduledSessionModeNew ScheduledSessionMode = "new_session"
	// ScheduledSessionModeContinue 继续 TargetSessionID 指向的既有任务会话。
	ScheduledSessionModeContinue ScheduledSessionMode = "continue_task"
)

// ScheduledSessionModes 返回全部合法取值（错误提示与 GUI 下拉共用这一份词表）。
func ScheduledSessionModes() []string {
	return []string{string(ScheduledSessionModeNew), string(ScheduledSessionModeContinue)}
}

// NormalizeScheduledSessionMode 归一落点模式：空 = 默认 new_session；未识别的词
// 显式报错（不静默降级——把"想继续旧会话"悄悄改成"每次新开"是语义事故）。
func NormalizeScheduledSessionMode(raw string) (ScheduledSessionMode, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	switch ScheduledSessionMode(normalized) {
	case "":
		return ScheduledSessionModeNew, nil
	case ScheduledSessionModeNew, ScheduledSessionModeContinue:
		return ScheduledSessionMode(normalized), nil
	default:
		return "", fmt.Errorf("未知会话落点模式 %q（可选：%s）", raw, strings.Join(ScheduledSessionModes(), " / "))
	}
}
