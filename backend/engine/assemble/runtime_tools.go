package assemble

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	"github.com/RedHuang-0622/Seele/types"

	seelectxtokens "github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/tokens"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/backend/tool/task"
	"github.com/RedHuang-0622/seelex/internal/docker"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

// mcpRegistryAdapter 把 Runtime 工具注册表适配为 mcp.RegistryPort
// （懒解析：注册表在 NewRuntime 中稍后才装配，调用时判空）。
type mcpRegistryAdapter struct{ runtime *Runtime }

func (a mcpRegistryAdapter) Unregister(name string) error {
	if a.runtime == nil || a.runtime.registry == nil || a.runtime.registry.Registry == nil {
		return nil
	}
	err := a.runtime.registry.Registry.Unregister(name)
	a.runtime.bumpToolCatalogVersion()
	return err
}

func (a mcpRegistryAdapter) Register(provider frameworktools.ToolProvider) error {
	if a.runtime == nil || a.runtime.registry == nil || a.runtime.registry.Registry == nil {
		return nil
	}
	if err := a.runtime.registry.Registry.Register(provider); err != nil {
		return err
	}
	// 权限 v2 S1：MCP 工具名在装配期才存在，静态声明表无法预先登记。
	// 注册适配器是它们的"声明入口"——注册成功后按保守声明（Proc / Dangerous）
	// 登记并打日志，不静默放行（见 backend/tool/registry/tool_decl.go）。
	a.runtime.registry.DeclareProviderTools(provider)
	a.runtime.bumpToolCatalogVersion()
	return nil
}

// ToolPermissionGroups 返回「工具名 → 权限组」目录读数（contract
// 的 toolPermissionGroupsSource 能力面，经 ToolPermissionGroupsFor 取值）：
// 判据唯一落在 backend/limit/policy 的路由组表——候选名取组表里**非 glob** 的
// Match 精确名，逐名路由一次得到权限组（LMRW 最后匹配胜出）。
// 未分封名（动态 MCP 工具等）不在目录：路由本来就不命中，前端按缺省回退。
// 本方法不做名字前缀猜测、不读注册面——注册面工具必须分封进组表
// （test 的 tool_meta_declaration_test.go 点名），组表精确名即全量第一方面。
func (r *Runtime) ToolPermissionGroups() map[string]string {
	groups := policy.DefaultPermissionGroupList()
	out := make(map[string]string)
	for _, group := range groups {
		for _, pattern := range group.Match {
			name := strings.TrimSpace(pattern)
			if name == "" || strings.Contains(name, "*") {
				continue
			}
			if routed, ok := policy.RoutePermissionGroup(groups, name); ok {
				out[name] = routed.Name
			}
		}
	}
	return out
}

// bashDiagnosticMiddleware marks entry to and exit from the framework tool
// registry. Together with scopedBash's process stages, it distinguishes a
// stalled handler from a stall in the registry/framework after the handler
// has already returned. It is no-op unless a diagnostic observer is installed.
func (r *Runtime) bashDiagnosticMiddleware() frameworktools.Middleware {
	return func(name string, next frameworktools.ToolHandler) frameworktools.ToolHandler {
		if name != "bash" {
			return next
		}
		return frameworktools.HandlerFunc(func(ctx context.Context, argsJSON string) (string, error) {
			r.observeBash(toolreg.BashDiagnosticEvent{Stage: "bash.registry.dispatch.start"})
			result, err := next.Execute(ctx, argsJSON)
			if err != nil {
				r.observeBash(toolreg.BashDiagnosticEvent{Stage: "bash.registry.dispatch.error", Err: err})
				return result, err
			}
			r.observeBash(toolreg.BashDiagnosticEvent{Stage: "bash.registry.dispatch.done"})
			return result, nil
		})
	}
}

// ensureDockerForRuntime 是 tools 域的接线面：按 limits 配置执行自动恢复
// （disable_docker_auto_start 关闭时返回 nil 表示"不处理"）。
func (r *Runtime) ensureDockerForRuntime(ctx context.Context) error {
	if r == nil {
		return nil
	}
	return docker.EnsureForRuntime(ctx, r.limits.DisableDockerAutoStart, r.limits.DockerStartTimeoutSec, r.dockerProbe)
}

// observeBash 投递 scoped bash 诊断事件（工具调用不可被诊断改变；观察者
// 意外 panic 也不影响工具调用）。
func (r *Runtime) observeBash(event toolreg.BashDiagnosticEvent) {
	if r == nil {
		return
	}
	r.bashObserverMu.RLock()
	observer := r.bashObserver
	r.bashObserverMu.RUnlock()
	if observer == nil {
		return
	}
	defer func() { _ = recover() }()
	observer(event)
}

// registerProjectScopedTools overrides the Seele builtin filesystem tools
// （委托 tools.Router；RegisterBuiltins 内调用）。
func (r *Runtime) registerProjectScopedTools() {
	router := toolreg.NewRouter(r.scopedToolsDeps())
	router.Register()
	r.scopedTools = router
	// 后台命令的输出目录是进程级资源：登记进逆序关停链，否则每个进程都在临时目录
	// 里留一份无人回收的日志（规格 §8.3 指标 5 实测）。
	r.lifecycle = append(r.lifecycle, router.CloseAsync)
	// 早于建表注册的作业观察者在这里挂上（装配顺序不保证谁先来）。
	r.jobObserverMu.RLock()
	observer := r.jobObserver
	r.jobObserverMu.RUnlock()
	if observer != nil {
		router.SetJobObserver(observer)
	}
}

// SetJobObserver 注册作业生命周期观察者（起/止），nil = 注销。
//
// 它把"后台作业在跑"变成板子上**立刻可见、且可落盘重建**的事实：心跳里的
// busy_reasons 是 10s 一次的快照，短作业等不到它（见 registry/job_lifecycle.go）。
func (r *Runtime) SetJobObserver(observer func(toolreg.JobEvent)) {
	if r == nil {
		return
	}
	r.jobObserverMu.Lock()
	r.jobObserver = observer
	r.jobObserverMu.Unlock()
	if r.scopedTools != nil {
		r.scopedTools.SetJobObserver(observer)
	}
}

// RunningJobsFor 返回某会话当前在跑的作业（宿主注册后补报用）。
func (r *Runtime) RunningJobsFor(sessionID string) []toolreg.JobEvent {
	if r == nil || r.scopedTools == nil {
		return nil
	}
	return r.scopedTools.RunningJobsFor(sessionID)
}

// ReleaseSessionAsync 杀掉某会话名下所有在途后台命令（会话删除/归档时由 core 调用）。
//
// 为什么必须有人调它：作业是按会话登记的，会话没了就再没有任何一条
// 子代理管理路径能拿到它——不终止就是无人认领的孤儿，而工作
// 打点表会一路跟着它显示 running。
//
// 返回被登记的句柄数（不是"确认杀死数"：杀不掉的仍由各自执行体收尾收敛）。
func (r *Runtime) ReleaseSessionAsync(sessionID string) int {
	if r == nil || r.scopedTools == nil {
		return 0
	}
	return r.scopedTools.CloseSessionAsync(sessionID)
}

// AsyncPendingFor 报告某会话还在跑的后台命令数。core 的"无进展预算"用它把
// "有在途执行被查询"算作进展——见 kernel/task/coordinator.go。
func (r *Runtime) AsyncPendingFor(sessionID string) int {
	if r == nil || r.scopedTools == nil {
		return 0
	}
	return r.scopedTools.AsyncPendingFor(sessionID)
}

// registerTaskTools 注册主动任务工具 taskadd（同上委托）。
func (r *Runtime) registerTaskTools() {
	task.NewTools(r.taskToolsDeps()).RegisterTaskTools()
}

// registerTodoTools 注册 todolist 工具族（委托 task.Tools；RegisterBuiltins 内调用）。
func (r *Runtime) registerTodoTools() {
	task.NewTools(r.taskToolsDeps()).RegisterTodoTools()
}

// scopedToolsDeps 把 Runtime 能力面注入 tools 域（Deps 全部为闭包）。
func (r *Runtime) scopedToolsDeps() toolreg.Deps {
	return toolreg.Deps{
		RegisterTool: r.RegisterTool,
		ProjectScope: r.projectScope,
		// 工具路径根按执行 ctx 的会话解析：后台/并行会话各用自己的项目根。
		SessionKey:             seetelemetry.SessionIDFromContext,
		FileSystem:             r.filesystem,
		GrepMaxResults:         r.limits.GrepMaxResults,
		WalkTimeoutSec:         r.limits.WalkTimeoutSec,
		ReadFileMaxBytes:       r.limits.ReadFileMaxBytes,
		ToolCallTimeout:        r.toolCallTimeout,
		ToolCallTimeoutSec:     r.limits.ToolCallTimeoutSec,
		DisableDockerAutoStart: r.limits.DisableDockerAutoStart,
		AsyncExecEnabled:       r.limits.AsyncExec.Enabled,
		AsyncBatchID:           r.CurrentTaskBatchFor,
		ObserveBash:            r.observeBash,
		EnsureDocker:           r.ensureDockerForRuntime,
		DockerDaemonDown:       docker.IsDaemonDown,
		DockerCLIPath:          docker.CLIPath,
		DockerHint:             docker.Hint,
		// 沙箱执行面（2026-11-20 沙箱改造）：进程类工具的统一执行入口；
		// 档位来自 seele.yaml limits.sandbox.mode（装配期已 fail fast 解析）。
		Sandbox:     r.sandboxRunner,
		SandboxMode: r.limits.Sandbox.Mode,
		// 下级会话作业端口（B6-2）：实现由组合根注入，本层只透传；nil = 本角色
		// 不管理下级会话（registry 的 job_* 保持本地登记表口径）。
		RegisterChildSessionTools: r.registerChildSessionTools,
		ChildSessions:             r.childSessions,
		Milestones:                r.childMilestones,
	}
}

// SetChildSessionPorts 是给组合根的装配入口：Runtime 已经构造出来之后（store 与
// 宿主的绑定顺序由它决定）再灌入下级会话端口与角色开关。
//
// NewRuntime 的 RuntimeConfig 同名字段是声明式入口；两者写同一组字段，后写者生效。
// 这里不建 Router、不触网：端口实现与 hub 客户端绑定都在组合根完成。
func (r *Runtime) SetChildSessionPorts(children toolreg.ChildSessions, milestones toolreg.Milestones, register bool) {
	if r == nil {
		return
	}
	r.childSessions = children
	r.childMilestones = milestones
	r.registerChildSessionTools = register
}

// ReconcileChildSessions 是"每回合开始"的对账入口（plan §4.8 改动 5 / §5.3）：
// 让作业表向 hub 发现一次下级名册。未装配端口或未注册工具面时是 no-op。
func (r *Runtime) ReconcileChildSessions(ctx context.Context) error {
	if r == nil || r.scopedTools == nil {
		return nil
	}
	return r.scopedTools.ReconcileChildSessions(ctx)
}

// taskToolsDeps 把 Runtime 能力面注入 task 工具族（Deps 全部为闭包）。
func (r *Runtime) taskToolsDeps() task.Deps {
	return task.Deps{
		RegisterTool: r.RegisterTool,
		// 工具写的会话 = 调用它的那个会话（执行 ctx 的会话键），不是实时注册表。
		SessionFromContext: seetelemetry.SessionIDFromContext,
		TaskAddFor:         r.TaskAddFor,
		ReplaceTodoFor:     r.ReplaceTodoFor,
		AppendTodoFor:      r.AppendTodoFor,
		SetTodoStatusFor:   r.SetTodoStatusFor,
		TodoSnapshotFor:    r.TodoSnapshotFor,
		TodoMaxItems:       r.limits.TodoMaxItems,
	}
}

// bumpToolCatalogVersion 在工具注册表变更**之后**递增版本号，使 allToolsCache 精确失效。
func (r *Runtime) bumpToolCatalogVersion() {
	if r == nil {
		return
	}
	r.toolCatalogVersion.Add(1)
}

// allToolsSnapshotReadOnly 返回缓存的已排序工具摘要切片及其按名索引（均只读，
// 调用方不得修改）。写路径始终在修改注册表之后递增 toolCatalogVersion，读路径
// 通过双检版本号保证并发更新不会把旧快照写进缓存。
func (r *Runtime) allToolsSnapshotReadOnly() ([]Tool, map[string]Tool) {
	if r == nil || r.registry == nil || r.registry.Registry == nil {
		return nil, nil
	}
	ver := r.toolCatalogVersion.Load()
	r.allToolsCacheMu.RLock()
	if r.allToolsCacheReady && r.allToolsCacheVer == ver {
		cached := r.allToolsCache
		byName := r.allToolsByName
		r.allToolsCacheMu.RUnlock()
		return cached, byName
	}
	r.allToolsCacheMu.RUnlock()

	summarized := summarizeTools(r.registry.Registry.Tools())
	r.toolSummarizeRuns.Add(1)
	byName := make(map[string]Tool, len(summarized))
	for _, item := range summarized {
		byName[item.Name] = item
	}

	r.allToolsCacheMu.Lock()
	if r.toolCatalogVersion.Load() == ver && (!r.allToolsCacheReady || r.allToolsCacheVer != ver) {
		r.allToolsCache = summarized
		r.allToolsByName = byName
		r.allToolsCacheVer = ver
		r.allToolsCacheReady = true
	}
	r.allToolsCacheMu.Unlock()
	return summarized, byName
}

// allToolsReadOnly 返回缓存的已排序工具摘要切片（只读，调用方不得修改切片内容）。
func (r *Runtime) allToolsReadOnly() []Tool {
	cached, _ := r.allToolsSnapshotReadOnly()
	return cached
}

func (r *Runtime) AllTools() []Tool {
	cached := r.allToolsReadOnly()
	if len(cached) == 0 {
		return []Tool{}
	}
	out := make([]Tool, len(cached))
	copy(out, cached)
	return out
}

// RetainInlineTools 是物理拔手的装配面（Capability Stripping）：只保留谓词选中的
// 内联工具，其余从本进程注册表移除（定义级消失，不是可见性收窄）。装配点按主体
// 调用（当前唯一消费者：Dot 纯管家进程 --role=dot-session，面即身份）；返回被
// 移除的工具名（升序，装配回显与测试断言用）。
func (r *Runtime) RetainInlineTools(keep func(name string) bool) []string {
	if r == nil || r.registry == nil {
		return nil
	}
	removed := r.registry.RetainInlineTools(keep)
	r.bumpToolCatalogVersion()
	return removed
}

// UnregisterToolProvider 从本进程工具注册表移除指定非内联 provider（如 seele_jobs /
// seelex-task-terminal），供 Dot 纯管家进程（--role=dot-session）做完整物理拔手。
func (r *Runtime) UnregisterToolProvider(name string) error {
	if r == nil || r.registry == nil || r.registry.Registry == nil {
		return nil
	}
	err := r.registry.Registry.Unregister(name)
	r.bumpToolCatalogVersion()
	return err
}

func (r *Runtime) RegisterBuiltins() {
	r.registerProjectScopedTools()
	r.registerTodoTools()
	r.registerTaskTools()
	// computer use（截屏/窗口/输入注入）已于 M4-1 下沉出 assemble.Runtime，由工程宿主
	// 组合根（infra/sessiond）按角色注入，不再包级链接进 dot-sessiond。
	// 旧 teamwork leader 工具族已随 B10b 下线（子会话改走 session_spawn + hub 图）。
	r.scopedToolsReady = true
	// Seele workplan 工具面已退役（2026-10-17 用户裁决：teamwork 足够）；
	// plan_load/plan_run/plan_status/plan_clear/plan_validate/plan_export 不再注册。
	// 旧子代理执行面（subagents_* / subagent_*）已在 B10a 随 fork 编排删除。
}
func (r *Runtime) RegisterTool(
	name, description string,
	inputSchema map[string]interface{},
	handler func(context.Context, string) (string, error),
) {
	if r.scopedToolsReady && isProjectScopedTool(name) {
		return
	}
	r.registry.AddInline(name, description, inputSchema, handler)
	r.bumpToolCatalogVersion()
}

// ToolMetas 返回**已装配内联工具面**每个工具的簇属声明（名字 → ToolMeta）。
//
// 这是打点 K-0 的读面：簇属在注册时由 tools.DeclaredToolMeta 填进注册表条目，
// 用例据此断言"全量工具都声明了 Groups"，诊断面据此回答"这个工具属于哪个簇"。
func (r *Runtime) ToolMetas() map[string]frameworktools.ToolMeta {
	if r == nil || r.registry == nil {
		return nil
	}
	return r.registry.InlineMetas()
}

// UndeclaredTools 返回**没有簇属声明**的工具名（K-0 判据：seelex 自己的静态工具面
// 必须为空）。非空意味着这个名字既没有权限策略、也没有并发分类——一张看得见的
// 清单，比一条"注册时忘了分封"的静默降级好。
func (r *Runtime) UndeclaredTools() []string {
	if r == nil || r.registry == nil {
		return nil
	}
	return r.registry.UndeclaredTools()
}

func (r *Runtime) VisibleTools(ctx context.Context) []Tool {
	if sessionID := runtimeSessionID(ctx); sessionID != "" {
		r.contextEpochMu.RLock()
		frozen := append([]Tool(nil), r.toolCatalogBySID[sessionID]...)
		r.contextEpochMu.RUnlock()
		if len(frozen) > 0 {
			return frozen
		}
	}
	return r.summarizeVisibleTools(r.agt.VisibleTools(ctx))
}

// InvalidateToolEpochs drops every session's frozen tool view and bumps its epoch.
//
// 工具注册面在**回合外**发生变化的每一个入口都必须调它：插件切换/停用、
// plugins_reload、mcp_create/mcp_load。不调的话，下一轮派发仍然拿冻结列表做
// 可见性判定，刚注册的 MCP 工具会被判成 "unavailable in toolset epoch 0"
// （工具表里明明已经出现它们）——2026-12-04 TUI 实机复现。
func (r *Runtime) InvalidateToolEpochs() {
	if r == nil {
		return
	}
	r.contextEpochMu.Lock()
	defer r.contextEpochMu.Unlock()
	if r.toolEpochBySID == nil {
		r.toolEpochBySID = make(map[string]uint64)
	}
	sessions := make(map[string]struct{}, len(r.toolCatalogBySID)+len(r.frozenToolsBySID))
	for sessionID := range r.toolCatalogBySID {
		sessions[sessionID] = struct{}{}
	}
	for sessionID := range r.frozenToolsBySID {
		sessions[sessionID] = struct{}{}
	}
	for sessionID := range r.toolEpochBySID {
		sessions[sessionID] = struct{}{}
	}
	for sessionID := range sessions {
		delete(r.toolCatalogBySID, sessionID)
		delete(r.frozenToolsBySID, sessionID)
		r.toolEpochBySID[sessionID]++
	}
	r.bumpToolCatalogVersion()
}

// SetToolCatalogForSession freezes the provider schema for one session.
func (r *Runtime) SetToolCatalogForSession(sessionID string, epoch uint64, catalog []Tool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	r.contextEpochMu.Lock()
	if r.toolCatalogBySID == nil {
		r.toolCatalogBySID = make(map[string][]Tool)
	}
	if r.toolEpochBySID == nil {
		r.toolEpochBySID = make(map[string]uint64)
	}
	previousEpoch := r.toolEpochBySID[sessionID]
	sameCatalog := sameToolCatalog(r.toolCatalogBySID[sessionID], catalog)
	r.toolCatalogBySID[sessionID] = append([]Tool(nil), catalog...)
	r.toolEpochBySID[sessionID] = epoch
	if previousEpoch != epoch || !sameCatalog {
		delete(r.frozenToolsBySID, sessionID)
	}
	r.contextEpochMu.Unlock()
}

func sameToolCatalog(left, right []Tool) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].Name != right[index].Name || left[index].Description != right[index].Description {
			return false
		}
	}
	return true
}

// isProjectScopedTool 是工具注册域 `ProjectScopedToolName` 的**同身份别名**：名单只有一份
// （与注册面同一份常量，P21-31 归位），两处各写一遍迟早漂移。
var isProjectScopedTool = toolreg.ProjectScopedToolName

// Tool 是**折叠后的可见工具条目**（目录/冻结目录/计量层共用的形状）。
type Tool struct {
	Name        string
	Description string
	// SchemaTokens 是 wire 参数 schema 的 token 估算（M2/P2）：summarizeTools
	// 在目录折叠处就地序列化 Parameters 计数，随冻结目录缓存——计量层不再用
	// 常数近似 schema，也不必回头找引擎要 schema 原文。
	SchemaTokens int
}

// summarizeVisibleTools 复用按 toolCatalogVersion 缓存的全量工具摘要（含 SchemaTokens），
// 避免高频 VisibleTools 路径对同一工具目录重复 json.Marshal + tokens.Count；未命中缓存
// （如动态注入或描述变化）时回退单条目现算。
func (r *Runtime) summarizeVisibleTools(tools []types.Tool) []Tool {
	if len(tools) == 0 {
		return []Tool{}
	}
	_, byName := r.allToolsSnapshotReadOnly()
	result := make([]Tool, 0, len(tools))
	for _, tool := range tools {
		if cached, ok := byName[tool.Function.Name]; ok && cached.Description == tool.Function.Description {
			result = append(result, cached)
			continue
		}
		result = append(result, summarizeSingleTool(tool))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func summarizeSingleTool(tool types.Tool) Tool {
	encoded, err := json.Marshal(tool.Function.Parameters)
	if err != nil {
		encoded = nil
	}
	return Tool{
		Name:         tool.Function.Name,
		Description:  tool.Function.Description,
		SchemaTokens: seelectxtokens.Count(string(encoded)),
	}
}

// summarizeTools 把引擎可见工具折成目录条目：参数 schema 在折叠处一次序列化
// （M2/P2）——wire 上的 schema 字节就是这份 Parameters 的 JSON，token 估算随
// 目录缓存，不再被丢弃。
func summarizeTools(tools []types.Tool) []Tool {
	result := make([]Tool, 0, len(tools))
	for _, tool := range tools {
		result = append(result, summarizeSingleTool(tool))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}
