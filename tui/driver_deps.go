package tui

// driver_deps.go 是 TUI 对统一 hub 端口的前端装配。
//
// 组合根只交协议端口；本包负责把它们投影成 TUI 的界面依赖。`application/hub`
// 仍是唯一 hub，这里没有任何板侧路由、租约或运行态判据。

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// DriverPortSet 是 TUI 从统一驱动面实际消费的端口。
type DriverPortSet struct {
	Catalog      port.Catalog
	Reads        port.Reads
	Turns        port.Turns
	Answers      port.Answers
	Observations port.Observations
	Subagents    port.Subagents
	Conversation port.ConversationSessions
	// ScheduledTasks 是 M5 侧栏「后台异步任务」的 scheduleunit 读格（只增不改
	// 既有格）：TUI 只消费 List 一格，写面（Schedule/Update/Cancel）由
	// DriverClient 原样投影、界面暂无按键路径。
	ScheduledTasks port.ScheduledTaskActions
	// Lifecycle 只为一件事装配：板上零会话时建出第一条（session.create）。
	// 没有它，"空 store 首次启动"就连一条输入都发不出去（enterSession 报
	// 「板上没有会话」）。headless 的 driverDraft 走的是同一条 create→resume。
	Lifecycle port.SessionLifecycle
}

// DriverDependencies 建立 TUI 驱动客户端和它的界面依赖表。
func DriverDependencies(ports DriverPortSet, options DriverOptions) (Dependencies, *DriverClient) {
	client := NewDriverClient(ports, options)
	return Dependencies{
		Snapshot:       client,
		Events:         client,
		Submission:     client,
		Interaction:    client,
		Lifecycle:      client,
		History:        client,
		Subagents:      client,
		ScheduledTasks: client,
		Completion: driverUnwiredCompletion{reason: driverUnwiredReason(
			"输入补全（port.Completion）", "application/input.Application",
			"补全列表在 split 形态下暂无来源（按 Tab 会在这里收到原因）")},
		Effort: driverUnwiredSwitches{reason: driverUnwiredReason(
			"策略档位（port.Switches）", "application/policy.SwitchApplication",
			"档位旋钮在 split 形态下暂无线上方法（Ctrl+E 会在这里收到原因）")},
		Queue:      nil,
		ToolRecord: nil,
	}, client
}

func driverUnwiredReason(grid, owner, next string) string {
	return fmt.Sprintf("split 形态下前端进程里没有引擎：%s 的 owner（%s）在 hub/sessiond 侧，%s",
		grid, owner, next)
}

type driverUnwiredCompletion struct{ reason string }

var _ port.Completion = driverUnwiredCompletion{}

func (u driverUnwiredCompletion) Suggestions(context.Context, string) ([]dto.Suggestion, error) {
	return nil, fmt.Errorf("%s", u.reason)
}

type driverUnwiredSwitches struct{ reason string }

var _ port.Switches = driverUnwiredSwitches{}

func (u driverUnwiredSwitches) SetFullAccess(context.Context, bool) (bool, error) {
	return false, fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SetPermissionProfile(context.Context, string) (string, error) {
	return "", fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SetAllowDesktop(context.Context, bool) (bool, error) {
	return false, fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SetAllowNet(context.Context, bool) (bool, error) {
	return false, fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SwitchEffort(context.Context, string) error {
	return fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SetReasoningEffort(context.Context, string) error {
	return fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SetLoopLimit(context.Context, int) error {
	return fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SetSessionReleaseWindow(context.Context, int) (int, error) {
	return 0, fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) SessionReleaseWindow(context.Context) int { return 0 }

func (u driverUnwiredSwitches) SwitchPlugin(context.Context, string) error {
	return fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) ReloadPlugins(context.Context) error {
	return fmt.Errorf("%s", u.reason)
}

func (u driverUnwiredSwitches) ReadPluginDocument(context.Context, string, string, string) (dto.PluginDocument, error) {
	return dto.PluginDocument{}, fmt.Errorf("%s", u.reason)
}
