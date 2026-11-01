package boot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	limitapproval "github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/kernel/event"
	promptassets "github.com/RedHuang-0622/seelex/kernel/prompt/assets"
)

// 本文件是"一个会话宿主"的真装配（wi-p2-host）：与 `boot.Run` 同一数据根、
// 同一套依赖（InitApplication 的 12 项），只是不做前端。
//
// 为什么单独一份而不用 boot.Run：`boot.Run` 会起前端（TUI/GUI），而宿主进程
// **没有窗口**（判据 1 就是"无窗口下跑完一个回合"）。装配顺序与 boot.Run 一致：
// runtime → skills → plugins → store → events/approval → engine → application。

// SessionAssembly 是一次宿主装配的产物：宿主要的东西 + 关机材料。
type SessionAssembly struct {
	Application *application.Service
	Engine      *host.EnginePort
	Store       *Store
	Runtime     *assemble.Runtime
	// Plugins / Skills 是**装配面的两个读面**（subsession 装 teammate 要用）：
	// 插件清单要按"本进程定义过"校验（未知名显式拒绝），技能目录要按装配集合
	// 渲染进提示词。它们本来就在本函数里建出来，只是此前没挂在产物上。
	Plugins    *plugin.Manager
	Skills     *skill.Registry
	closeStack []func()
}

// Close 按装配逆序释放（后装的先关）。
func (a *SessionAssembly) Close() {
	for i := len(a.closeStack) - 1; i >= 0; i-- {
		a.closeStack[i]()
	}
	a.closeStack = nil
}

// EngineTurnRunner 把 EnginePort 包成宿主的 TurnRunner。
//
// 事件面只上报**增量**：回合起止由宿主统一发（turn.started / terminal），
// 这样即使 TurnRunner 中途返回，时间线也不会缺"开始"或"结束"。
type EngineTurnRunner struct {
	Engine *host.EnginePort
}

// RunTurn 跑一个回合：确保会话引擎就位 → ChatStreamFor → 增量经 emit 上行。
func (r *EngineTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(event contracthub.HostEvent)) error {
	if r == nil || r.Engine == nil {
		return fmt.Errorf("boot: 宿主没有 EnginePort（无法跑回合）")
	}
	if err := r.Engine.ActivateSession(sessionID); err != nil {
		return fmt.Errorf("boot: 激活会话 %q 失败: %w", sessionID, err)
	}
	onChunk := func(chunk string) {
		if chunk == "" {
			return
		}
		payload, err := json.Marshal(map[string]any{"turn_id": turnID, "delta": chunk})
		if err != nil {
			return
		}
		emit(contracthub.HostEvent{Kind: contracthub.HostEventItemDelta, Payload: payload})
	}
	if _, err := r.Engine.ChatStreamFor(sessionID, ctx, input, onChunk); err != nil {
		return err
	}
	return nil
}

// RunSessionAssembly 装配一个会话宿主的全部依赖（与主程序同一数据根）。
//
// storePath 是**数据根下的 sessions 目录**（`-store` 解析后的值，与 boot.Run 同口径）。
func RunSessionAssembly(storePath string) (*SessionAssembly, error) {
	if _, err := os.Stat(filepath.Dir(storePath)); err != nil {
		return nil, fmt.Errorf("boot: 会话数据根不可用: %w", err)
	}
	out := &SessionAssembly{}
	fail := func(err error) (*SessionAssembly, error) {
		out.Close()
		return nil, err
	}
	// 提示词资产目录：责任链与主程序同一处（先定目录，再让 promptassets 解析）。
	promptassets.SetDir(startup.ResolvePromptDir())
	runtime, err := initRuntime(storePath)
	if err != nil {
		return fail(err)
	}
	out.Runtime = runtime
	out.closeStack = append(out.closeStack, runtime.Shutdown)
	// 强制打开多进程开关（D11）：档 B 的前提就是"每会话一进程共写同一数据根"，
	// 一致性由 per-session lease + epoch 补上（D12），不靠数据根文件锁。
	// 关着它的话，hub 先起就会把宿主锁在门外——那不是"更安全"，是"跑不起来"。
	runtimeLimits.Runtime.AllowMultiProcess = true
	runtime.RegisterBuiltins()
	skillRegistry := InitSkillSystem()
	pluginManager, _, err := InitPluginSystem(runtime, skillRegistry, "")
	if err != nil {
		return fail(err)
	}
	st, err := InitStore(storePath)
	if err != nil {
		return fail(err)
	}
	out.Store = st
	out.Plugins = pluginManager
	out.Skills = skillRegistry
	out.closeStack = append(out.closeStack, func() { _ = st.Close() })
	runtime.AttachHistoryRouter(st.Router)
	runtime.AttachMediaStore(st.Media)
	runtime.AttachSubSessionStore(st.WorkUnits)
	events := event.NewEventHub()
	approval := limitapproval.NewApprovalBroker(events)
	// 起始档位停在 manual：宿主进程不替人做权限决定（自动档要等 HITL 的 checkpoint）。
	if err := SetupPermissionGate(runtime, approval, dto.PermissionTierManual); err != nil {
		return fail(fmt.Errorf("boot: 权限门装配失败: %w", err))
	}
	toolHooks := assembly.NewToolHookBridge()
	engine := host.NewEnginePort(nil, func(sessionID string) host.ReactorEngine {
		fresh, createErr := InitEngine(runtime, toolHooks, sessionID)
		if createErr != nil {
			return nil
		}
		return fresh
	}, runtime.Tracer())
	RegisterProductTools(runtime, pluginManager, engine, approval, skillRegistry)
	if err := ActivateDefaultPlugin(pluginManager, nil); err != nil {
		return fail(err)
	}
	sessionManager := InitSessionManager(st.Router, engine)
	workspaces, err := InitWorkspaceRepo(storePath)
	if err != nil {
		return fail(err)
	}
	app, err := InitApplication(engine, runtime, pluginManager, sessionManager, skillRegistry,
		workspaces, events, approval, st.Boards, st.RolePermissions, st.RoleSessions, storePath)
	if err != nil {
		return fail(err)
	}
	out.Application = app
	out.Engine = engine
	return out, nil
}
