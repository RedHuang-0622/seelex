//go:build !tui && !im

package entry

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// splitGUIDriverID 是 split 形态下 GUI 的驱动身份（board.state.frontends[].driver_id）。
const splitGUIDriverID = "seelex-gui"

// splitGUIAttachment 是一次 split+gui 装配的结果。
//
// Deps 交给前端；View 是驱动侧视图状态（前端本地状态：当前视图会话 + 翻过的旧页）；
// client 只为收尾存着（`Close` 只断连接）。
type splitGUIAttachment struct {
	Deps   gui.Dependencies
	View   *gui.DriverView
	client *hubclient.Client
}

// GUIAttachment is the exported attachment diagnostics/type name.
type GUIAttachment = splitGUIAttachment

// Close 断开这条驱动连接：会话在板侧照旧跑（split 的退出语义）。
func (a splitGUIAttachment) Close() {
	if a.client != nil {
		_ = a.client.Close()
	}
}

// SplitAttachGUI 是 split 形态下 GUI 的**唯一装配点**：先保证板子在，再拨号装配。
//
// 它**不**调 `gui.Run` / `gui.RunWeb`：宿主生命周期由各自入口持有。
func SplitAttachGUI(ctx context.Context, opts SplitOptions) (splitGUIAttachment, error) {
	if pipe := opts.PipePath; pipe != "" {
		fmt.Fprintf(opts.out(), "split：板 pipe=%s\n", pipe)
	}
	return attachSplitGUI(ctx, opts)
}

// attachSplitGUI 是"拨号 → 折端口 → 建 deps"的那一段（唯一装配路径）。
func attachSplitGUI(ctx context.Context, opts SplitOptions) (splitGUIAttachment, error) {
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: opts.StateDir,
		PipePath: opts.PipePath,
		DriverID: splitGUIDriverID,
		Kind:     "gui",
		BuildID:  opts.Version,
		Out:      opts.out(),
	})
	if err != nil {
		return splitGUIAttachment{}, fmt.Errorf("split 形态连板失败：%w", err)
	}
	report := func(message string) {
		fmt.Fprintf(opts.out(), "split(gui)：%s\n", message)
	}
	deps, view, err := splitGUIDependencies(DriverPortsFromClient(client), splitGUIDriverID, report)
	if err != nil {
		_ = client.Close()
		return splitGUIAttachment{}, err
	}
	userAgentsDir := ""
	if trimmed := strings.TrimSpace(opts.StorePath); trimmed != "" {
		userAgentsDir = filepath.Join(filepath.Dir(trimmed), "agents")
	}
	if reg, regErr := agentprofile.NewRegistry(agentprofile.ResolveBuiltinDir(), userAgentsDir, ""); regErr == nil {
		deps.AgentProfiles = reg
	}
	return splitGUIAttachment{Deps: deps, View: view, client: client}, nil
}

// splitGUIDependencies 是驱动形态 GUI 的唯一装配表（由 Wails GUI 与 gui-web 共用）。
func splitGUIDependencies(ports DriverPorts, driverID string, report func(string)) (gui.Dependencies, *gui.DriverView, error) {
	if err := SplitPortReadiness("GUI", ports, report); err != nil {
		return gui.Dependencies{}, nil, err
	}
	deps, view := gui.DriverDependencies(gui.DriverPortSet{
		Catalog:               ports.Catalog,
		Reads:                 ports.Reads,
		EventReads:            ports.EventReads,
		Lifecycle:             ports.Lifecycle,
		Turns:                 ports.Turns,
		Answers:               ports.Answers,
		Observations:          ports.Observations,
		Residency:             ports.Residency,
		Subagents:             ports.Subagents,
		GoalActions:           ports.GoalActions,
		ToolRecordActions:     ports.ToolRecordActions,
		ReferenceActions:      ports.ReferenceActions,
		RoleSessionActions:    ports.RoleSessionActions,
		AccountViewActions:    ports.AccountViewActions,
		WorkspaceReadActions:  ports.WorkspaceReadActions,
		Queue:                 ports.Queue,
		MessageEdit:           ports.MessageEdit,
		Conversation:          ports.Conversation,
		HistorySearchActions:  ports.HistorySearchActions,
		SwitchActions:         ports.SwitchActions,
		RoleSettings:          ports.RoleSettings,
		WorkspaceWriteActions: ports.WorkspaceWriteActions,
		MediaActions:          ports.MediaActions,
		WorkItemActions:       ports.WorkItemActions,
		ScheduledTaskActions:  ports.ScheduledTaskActions,
		Dots:                  ports.Dots,
		DotTaskBoard:          ports.DotTaskBoard,
		DotChatSessions:       ports.DotChatSessions,
		PromptOptimizer:       ports.PromptOptimizer,
		DotActions:            ports.DotActions,
		DotPointers:           ports.DotPointers,
		SessionSubmitter:      ports.SessionSubmitter,
		AccountActions:        ports.AccountActions,
		SessionForker:         ports.SessionForker,
		SessionDeleter:        ports.SessionDeleter,
		SessionArchiver:       ports.SessionArchiver,
		SessionMetaWriter:     ports.SessionMetaWriter,
		Telemetry:             ports.Telemetry,
		ToolCapabilities:      ports.ToolCapabilities,
		BrowserProjection:     ports.BrowserProjection,
	}, gui.DriverOptions{
		DriverID: driverID,
		Report:   report,
	})
	if deps.SessionCatalog == nil || deps.ViewSnapshot == nil || deps.SessionSubmit == nil {
		return gui.Dependencies{}, nil, fmt.Errorf(
			"装配器交回的 gui.Dependencies 缺关键格（SessionCatalog / ViewSnapshot / SessionSubmit）：" +
				"装配器的形状与 driver/port 对不上，先看 gui/driver_deps.go 的映射表")
	}
	return deps, view, nil
}

// guiOptionsFromSplit 将 SplitOptions 折叠为 Wails GUI 与 Web GUI 共用的 gui.Options。
func guiOptionsFromSplit(opts SplitOptions) gui.Options {
	return gui.Options{
		Title:               "Seelex",
		Version:             opts.Version,
		AppearancePath:      startup.GUIAppearancePath(),
		IconPreferencesPath: startup.GUIIconPreferencesPath(),
		InstanceID:          opts.InstanceID,
		StartHidden:         opts.StartHidden,
		PluginRoots:         startup.PluginRoots(opts.PluginsPaths),
	}
}
