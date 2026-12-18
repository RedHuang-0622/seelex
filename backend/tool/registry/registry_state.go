package registry

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// RegistryState 包装 framework tools.Registry：内联工具 provider 由
// AddInline 累积维护，注册表快照在每次增删后重建。
type RegistryState struct {
	Registry *frameworktools.Registry
	inline   *InlineProvider
	// undeclared 是"注册了但没有簇属声明"的工具名（打点 K-0 的读面）：名字不在
	// 路由组表里 ⇒ DeclaredToolMeta 派生不出 Groups。它不是错误（动态 MCP /
	// 第三方插件工具本来就无从声明），但**必须是可观测的**——一张看得见的清单
	// 才拦得住"新工具忘了分封、于是静默降级成按名字路由/默认审批"。
	undeclaredMu sync.Mutex
	undeclared   map[string]bool

	// dynamicDecls 是**运行时注册工具**（MCP server 工具等）的保守声明叠加层
	// （权限 v2 S1）：名字在装配期才存在，静态表无法预先登记。由注册适配器在
	// 挂载 provider 时写入（DeclareProviderTools），并打一条日志——不静默。
	// 静态表命中优先：叠加层只补"静态表里没有"的动态工具。
	declMu       sync.RWMutex
	dynamicDecls map[string]defaultpolicy.Decl
}

// NewRegistryState 构造带超时/权限门/传输选择/事件与诊断中间件的工具注册表。
//
// 事件、路径门、权限门与传输选择走 MetaMiddleware（权限判定要吃工具自带的簇属
// ToolMeta），诊断留在普通链上。框架先套普通中间件、再按顺序套 Meta 中间件，因此
// 实际嵌套是：
//
//	事件 → 路径门 → 权限门 → 诊断 → handler
//
// 路径门在权限门之前（P1）：越界路径直接拒，不先弹一次没用的审批。
func NewRegistryState(timeout time.Duration, permission *PermissionGate, approvalTimeout time.Duration, sandboxMode string, pathGate frameworktools.MetaMiddleware, eventMiddleware, diagnosticMiddleware frameworktools.Middleware) *RegistryState {
	state := &RegistryState{Registry: frameworktools.NewRegistry(
		frameworktools.WithCallTimeout(timeout),
		frameworktools.WithMiddleware(diagnosticMiddleware),
		frameworktools.WithMetaMiddleware(
			asMetaMiddleware(eventMiddleware),
			// 计划执行面（沙箱改造 M5）：权限判定前写 ctx，审批卡据此渲染执行面。
			PlannedExecutionStage(sandboxMode),
			pathGate,
			permission.Middleware(approvalTimeout),
		),
	)}
	// 权限 v2（S2）：判定读的声明表就是注册表自己的读面（静态表 + 动态叠加层）。
	// 在注册表构造处注入，而不是让判定包反查注册表——依赖方向保持 registry → policy。
	if permission != nil {
		permission.SetDeclResolver(state.ToolDecl)
	}
	return state
}

// SetDeclResolver 注入"工具 → 声明"的读面（权限 v2 S2）。只在装配处调用；
// 传 nil 退回静态声明表。
func (state *PermissionGate) SetDeclResolver(resolver func(name string) (defaultpolicy.Decl, bool)) {
	if state == nil {
		return
	}
	state.mu.Lock()
	state.Declarations = resolver
	state.mu.Unlock()
}

// AddInline 注册一个普通产品工具（等价旧 holder.RegisterInline，重名覆盖）。
//
// 簇属（ToolMeta）在这里**无条件填上**：声明来自 DeclaredToolMeta（路由组表是
// 单一事实源，见 tool_meta.go）。填表是打点 K-0 的第一步——在此之前 Meta 恒为
// nil，权限判定只能退回按名字路由，声明的能力面（control 类仅 root 可路由、
// 资源限定）全部读不到。
func (s *RegistryState) AddInline(
	name, description string,
	inputSchema map[string]interface{},
	handler func(context.Context, string) (string, error),
) {
	if s == nil || s.Registry == nil {
		return
	}
	if s.inline == nil {
		s.inline = &InlineProvider{}
		_ = s.Registry.Register(s.inline)
	}
	meta := policy.DeclaredToolMeta(name)
	if len(meta.Groups) == 0 {
		s.noteUndeclared(name)
	}
	s.inline.upsert(frameworktools.ToolEntry{
		Definition: types.Tool{
			Type: "function",
			Function: types.ToolFunction{
				Name: name, Description: description, Parameters: inputSchema,
			},
		},
		Handler: frameworktools.HandlerFunc(handler),
		Meta:    &meta,
	})
	// 重建快照使新工具立即可见（注册表只读锁调度，快照重建线程安全）。
	_ = s.Registry.Unregister(s.inline.ProviderName())
	_ = s.Registry.Register(s.inline)
}

// noteUndeclared 记下"没有簇属声明"的工具名（幂等）。
func (s *RegistryState) noteUndeclared(name string) {
	s.undeclaredMu.Lock()
	defer s.undeclaredMu.Unlock()
	if s.undeclared == nil {
		s.undeclared = map[string]bool{}
	}
	s.undeclared[name] = true
}

// RetainInlineTools 是**物理拔手**原语（Capability Stripping）：只保留谓词选中的
// 内联工具，其余条目从 InlineProvider 中移除并重建注册表快照。
//
// 与可见性收窄（Policy.Filter / 插件面）的本质区别：被移除的工具在注册表里**连
// 定义都不存在**——AllTools / VisibleTools / FindTool 任何读面都取不到，不存在
// "注册了但按 ctx 收窄"的旁路。装配点用它实现主体专用工具面（当前唯一消费者：
// boot/sessiondapp 的 Dot 纯管家进程 `--role=dot-session`，Dot 本体绝不看代码）。
//
// 返回被移除的工具名（升序，装配回显与测试断言用）；谓词为 nil = 全部保留。
func (s *RegistryState) RetainInlineTools(keep func(name string) bool) []string {
	if s == nil || s.inline == nil || keep == nil {
		return nil
	}
	s.inline.mu.Lock()
	kept := make([]frameworktools.ToolEntry, 0, len(s.inline.entries))
	removedSet := make(map[string]struct{})
	for _, entry := range s.inline.entries {
		name := entry.Definition.Function.Name
		if keep(name) {
			kept = append(kept, entry)
			continue
		}
		removedSet[name] = struct{}{}
	}
	s.inline.entries = kept
	s.inline.mu.Unlock()
	removed := make([]string, 0, len(removedSet))
	for name := range removedSet {
		removed = append(removed, name)
	}
	sort.Strings(removed)
	// 重建快照，使移除立即对全部读面生效（与 AddInline 同一机制）。
	_ = s.Registry.Unregister(s.inline.ProviderName())
	_ = s.Registry.Register(s.inline)
	return removed
}

// UndeclaredTools 返回没有簇属声明的工具名（稳定排序，供用例/诊断读取）。
//
// 判据（打点 K-0）：**静态工具面必须为空**——seelex 自己注册的每个工具都该在
// 路由组表里分封；非空即意味着"这个名字没有权限策略、也没有并发分类"。
// 动态第三方工具（MCP / 插件）不在这条判据内：它们的名字在装配期不存在，
// 执行口径仍是"未分封 = 按框架默认走审批"（既有语义，未改）。
func (s *RegistryState) UndeclaredTools() []string {
	if s == nil {
		return nil
	}
	s.undeclaredMu.Lock()
	defer s.undeclaredMu.Unlock()
	names := make([]string, 0, len(s.undeclared))
	for name := range s.undeclared {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// InlineMetas 返回已注册内联工具的簇属（名字 → 声明），供用例断言"全量填表"。
func (s *RegistryState) InlineMetas() map[string]frameworktools.ToolMeta {
	if s == nil || s.inline == nil {
		return nil
	}
	metas := map[string]frameworktools.ToolMeta{}
	for _, entry := range s.inline.Tools() {
		if entry.Meta == nil {
			metas[entry.Definition.Function.Name] = frameworktools.ToolMeta{}
			continue
		}
		metas[entry.Definition.Function.Name] = *entry.Meta
	}
	return metas
}

// FindTool 按名称在注册表中查找工具（plan 工具面读取）。
func (s *RegistryState) FindTool(name string) (types.Tool, bool) {
	if s == nil || s.Registry == nil {
		return types.Tool{}, false
	}
	for _, tool := range s.Registry.Tools() {
		if tool.Function.Name == name {
			return tool, true
		}
	}
	return types.Tool{}, false
}

// InlineProvider 累积 RegisterTool 注册的普通产品工具。
// framework tools.Registry 不允许同名工具重复，AddInline 在添加前按名称去重。
type InlineProvider struct {
	mu      sync.Mutex
	entries []frameworktools.ToolEntry
}

// ProviderName 返回内联 provider 名称。
func (p *InlineProvider) ProviderName() string { return "seelex-inline" }

// Tools 返回全部内联工具（只读拷贝）。
func (p *InlineProvider) Tools() []frameworktools.ToolEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]frameworktools.ToolEntry(nil), p.entries...)
}

func (p *InlineProvider) upsert(entry frameworktools.ToolEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for index := range p.entries {
		if p.entries[index].Definition.Function.Name == entry.Definition.Function.Name {
			p.entries[index] = entry
			return
		}
	}
	p.entries = append(p.entries, entry)
}

// PermissionGate 是权限门控的可变状态：middleware 在注册表构造时闭包捕获
// 它，Set/SetPermissionProfile*（兼容壳 SetFullAccess*）运行时原子更新。
//
// 权限模式（profile，full = 旧的全权）是**会话级**的用户决定（application 侧
// 归属进 SessionUnit，G4）：执行面必须按工具调度 ctx 的会话归属解析，绝不能把
// 它放进程级上——进程级只有一个格子有两个真实后果：
//   - 污染：A 会话点全权 → B 会话的工具调用被静默放行（B 未同意）；
//   - 失灵：B 会话的 chat 起点同步（syncFullAccessFor）会把 A 的全权关掉，
//     表现为「点了全权仍弹审批/仍被拒」——多会话并行下必现（单飞时代只是
//     侥幸没暴露）。
type PermissionGate struct {
	mu      sync.RWMutex
	handler toolspermission.ApprovalHandler
	// cfg 是最近一次 Set 的权限配置快照（判定只读其中的 Mode）。
	cfg toolspermission.PermissionConfig
	// 角色会话 → 宿主主会话的审批归属读面（RoleSessionOwner）随权限 v2 S3b 删除：
	// 被委派面（含角色会话）不产生审批卡，主代理面的审批会话直接用
	// SessionFromContext 的原值。
	// sessionProfile 是会话级**权限模式**选择（键 = 会话 ID，值 = 四模式 id）。空串键是
	// **进程级默认**（CLI -permission / 未做会话级选择的回退面）；未选择的会话回退
	// 进程默认，不继承别的会话的模式。
	//
	// 旧档位值（manual/edit/auto/full）只在读时经 policy.ProfileForLegacyTierMode
	// 折算（唯一映射实现）；写入只写四模式。
	sessionProfile map[string]string
	// sessionAllowDesktop 是会话级「允许操作电脑」开关（默认 false）。它不是第五个
	// 模式，而是 judgePolicy 外层 desktopDeny 的判据。
	sessionAllowDesktop map[string]bool
	// sessionAllowNet 是会话级「允许联网」开关（默认 false；读写面见
	// permission_net_switch.go）：它只决定 workspace_write 档的沙箱效果表是否含 Net。
	sessionAllowNet map[string]bool
	// SessionFromContext 从工具调度 ctx 提取会话归属（seelebridge 根包
	// 注入 seelebridge 会话路由键；nil = 权限审批保持进程级空归属回退）。
	SessionFromContext func(ctx context.Context) string
	// Declarations 是权限 v2 的"工具 → 声明"读面（静态表 + 运行时动态叠加层），
	// 由 NewRegistryState 注入 RegistryState.ToolDecl。
	//
	// nil = 未接注册表（纯判定装配 / 测试桩）：判定退回静态声明表（policy.LookupToolDecl），
	// 运行时动态工具因此不可见——那类宿主本来也没有注册面，属于显式的装配错误。
	Declarations func(name string) (defaultpolicy.Decl, bool)
	// Paths 是权限判定需要的路径事实（可写根 + 目标解析）。由组合根按工具 handler
	// 的同一份 Deps 注入（toolreg.PathFactsFor），保证"判定以为它要写哪里"与
	// "它真的写了哪里"同源。nil = 未接线：写目标的判定 fail-closed（无根即拒绝）。
	Paths *PathFacts
	// ModeFor 是"会话 → 上游四模式"的**唯一模式读面**（权限 v2 M3 起）。
	//
	// nil = 按本门的会话选择折算：四模式原样、旧档位经 policy.ProfileForLegacyTierMode
	// （唯一映射实现）。组合根注入时判定本身不变（一条 Judge）。
	ModeFor func(sessionID string) defaultpolicy.Mode
	// AllowDesktopFor 是"会话 → 是否允许操作电脑"的读面（nil = false，fail-closed：
	// 所有 Desktop 效果的调用在 Judge 之外被拒绝）。
	AllowDesktopFor func(sessionID string) bool
	// AllowNetFor 是"会话 → 是否允许联网"的读面（与 AllowDesktopFor 同机制：注入读面
	// 优先，回退本门会话槽；nil = false，fail-closed）。
	AllowNetFor func(sessionID string) bool
}

// Set 装配权限配置与审批处理器。
//
// 权限 v2 S3b：Checker 壳已删除（判定只走 Policy=defaultpolicy.Judge，Enforcer
// 恒为 nil，Judge 从不返回 pass），因此这里只保存配置快照与审批处理器；配置里
// 判定实际读取的只有 `Mode`（见 modeFor / configSnapshot）。
func (state *PermissionGate) Set(cfg toolspermission.PermissionConfig, handler toolspermission.ApprovalHandler) {
	state.mu.Lock()
	state.handler = handler
	state.cfg = cfg
	state.mu.Unlock()
}

// 员工权限的写面 / 读面与"角色会话 → 口径"解析器随主体层在权限 v2 S3a 删除：
//   - 员工主体（emp_<角色>）与逐格授权不再存在，装配期不再有"把员工写进授权表"
//     这一步；
//   - 角色会话 → ToolsPolicy 的反查读面没有消费者（角色回合/teammate 回合按构造
//     用 WithDelegatedExecution 把派工单带进 ctx）。

// 角色会话 → 宿主主会话的审批归属读面（SetRoleSessionOwnerResolver /
// approvalSessionFor / PermissionGate.RoleSessionOwner）随权限 v2 S3b 删除：
//
//   - 被委派面（sub / 角色会话 / teammate，含继承档）零人类审批，越界直接拒绝，
//     不会开出需要呈现归属的审批卡；
//   - 主代理面的审批会话就是 SessionFromContext 的原值，不需要二次折算；
//   - 该读面在仓库内没有任何组合根调用（grep 为 0），删除不改变运行期行为。

// SetPermissionProfileFor 设置指定会话的**权限模式**（空会话 ID = 进程级默认）。
// 只影响该会话自己的工具调度，不触碰其它会话的模式。只接受四模式 id（旧档位值
// 由上层折算后再写）；未识别的值报错且**不改变**当前模式（写入侧显式失败，绝不把
// 一次拼错静默落成 confirm/full）。
func (state *PermissionGate) SetPermissionProfileFor(sessionID, profile string) error {
	normalized, err := dto.NormalizePermissionProfile(profile)
	if err != nil {
		return err
	}
	state.mu.Lock()
	if state.sessionProfile == nil {
		state.sessionProfile = make(map[string]string)
	}
	state.sessionProfile[sessionID] = normalized
	state.mu.Unlock()
	return nil
}

// SetAllowDesktopFor 设置指定会话的「允许操作电脑」开关（空会话 ID = 进程级默认）。
// 它不改变模式；关掉时 judgePolicy 外层的 desktopDeny 直接拒绝 Desktop 调用。
func (state *PermissionGate) SetAllowDesktopFor(sessionID string, allow bool) {
	state.mu.Lock()
	if state.sessionAllowDesktop == nil {
		state.sessionAllowDesktop = make(map[string]bool)
	}
	state.sessionAllowDesktop[sessionID] = allow
	state.mu.Unlock()
}

// PermissionProfileFor 返回指定会话生效的模式（会话级选择优先，未选择回退进程
// 默认；与 middleware 同源解析，供探针/诊断读取）。
func (state *PermissionGate) PermissionProfileFor(sessionID string) string {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.effectiveProfileLocked(sessionID)
}

// PermissionProfile 返回进程级默认模式（装配期捕获面；未做会话级选择的回退值）。
func (state *PermissionGate) PermissionProfile() string {
	return state.PermissionProfileFor("")
}

// AllowDesktopForSession 返回指定会话生效的「允许操作电脑」开关（默认 false）。
func (state *PermissionGate) AllowDesktopForSession(sessionID string) bool {
	state.mu.RLock()
	defer state.mu.RUnlock()
	if allow, ok := state.sessionAllowDesktop[sessionID]; ok {
		return allow
	}
	return state.sessionAllowDesktop[""]
}

// SetFullAccess 是**兼容壳**：true → full 模式、false → confirm 模式（进程级默认）。
// 它**不**自动打开「允许操作电脑」。
func (state *PermissionGate) SetFullAccess(on bool) {
	_ = state.SetPermissionProfileFor("", dto.PermissionProfileFromFullAccess(on))
}

// SetFullAccessFor 是**兼容壳**：true → full 模式、false → confirm 模式（指定会话）。
// 它**不**自动打开「允许操作电脑」。
func (state *PermissionGate) SetFullAccessFor(sessionID string, on bool) {
	_ = state.SetPermissionProfileFor(sessionID, dto.PermissionProfileFromFullAccess(on))
}

// FullAccess 返回进程级默认是否 full 模式（兼容读面）。
func (state *PermissionGate) FullAccess() bool {
	return state.FullAccessFor("")
}

// FullAccessFor 返回指定会话生效的模式是否等价旧 full_access（兼容读面；会话级
// 选择优先，未选择回退进程默认）。
func (state *PermissionGate) FullAccessFor(sessionID string) bool {
	return dto.PermissionProfileIsFullAccess(state.PermissionProfileFor(sessionID))
}

// effectiveProfileLocked 解析生效的模式（调用方持锁）：会话级选择优先，未选择回退
// 进程默认，都没有则 confirm。空字符串值（未选择）与"没有条目"是同一件事。
func (state *PermissionGate) effectiveProfileLocked(sessionID string) string {
	if profile, ok := state.sessionProfile[sessionID]; ok && profile != "" {
		return profile
	}
	if profile, ok := state.sessionProfile[""]; ok && profile != "" {
		return profile
	}
	return string(dto.PermissionProfileConfirm)
}

// Middleware 把一次工具调用接到框架 permission.Gate 上：**判定只有一个来源**
// （权限 v2 S2 起是 `Policy: defaultpolicy.Judge`，见 permission_judge.go）。
// harness 提供：SessionFromContext（会话归属）、Paths（可写根与目标解析）、
// 人类审批处理器（主代理面用；被委派面不装）、会话级档位/模式。
//
// 会话归属与执行面随调度 ctx 透出：会话 ID 走 WithSessionID（审批请求据此路由回
// 正确会话视图，值就是 SessionFromContext 的原值），粗粒度主体走 WithEngine（框架
// 的 Engine id；权限 v2 不再按主体判定，它只保留给框架的审批/控制类语义）。
//
// 全权/模式按调用 ctx 的会话归属解析（A 会话的选择不替 B 会话放行）：模式是用户
// 的显式决定，不允许越会话传播。
func (state *PermissionGate) Middleware(approvalTimeout time.Duration) frameworktools.MetaMiddleware {
	return func(name string, meta frameworktools.ToolMeta, next frameworktools.ToolHandler) frameworktools.ToolHandler {
		return frameworktools.HandlerFunc(func(ctx context.Context, argsJSON string) (string, error) {
			sessionID := state.sessionFromContext(ctx)
			// 被委派执行面（sub / 带派工单的员工，含继承档）：执行面零人类审批——
			// gate 不装 Approval，越界只落成拒绝（见 permission_worker_gate.go）。
			delegated := delegatedExecutionPlane(ctx)
			// 权限 v2 S3a：员工主体（emp_<角色>）已删除。框架侧只需要一个粗粒度
			// engine id（审批归属/控制类语义），与判定无关——判定只吃声明 + 两旋钮。
			subject := permissionPlaneSubject(ctx, delegated)
			ctx = toolspermission.WithEngine(ctx, toolspermission.Engine(subject))
			// 会话归属只供**审批呈现**使用：主代理面的审批会话就是调用会话原值；
			// 被委派面不装 Approval（见 gate），因此这里不需要任何折算。
			if strings.TrimSpace(sessionID) != "" {
				ctx = toolspermission.WithSessionID(ctx, sessionID)
			}
			// 判定吃**原始参数 JSON** 与**原始簇属**：权限 v2 的 Env 按声明里的
			// PathArgs 抽目标、按 Effect 读 command 入参（permission_judge.go）；
			// meta 只保留框架的 AlwaysAsk/Kind 语义，不再按配置组表裁剪（组/位已不
			// 参与判定，sanitizeMeta 随旧层在 S3a 删除）。
			if err := state.gate(approvalTimeout, sessionID, delegated).Decide(ctx, name, meta, argsJSON); err != nil {
				return "", refusalForDelegatedPlane(delegated, subject, name, err)
			}
			return next.Execute(ctx, argsJSON)
		})
	}
}

// policyArgsFor 已随"规则 patterns 参与判定"退场（权限 v2 S2：判定只读声明 +
// 两个旋钮，见 permission_judge.go）。函数体删除，调用点改为直接传原始参数 JSON。

// gate 组装框架判定器：审批处理器在调用瞬间快照，因此 Set 不会让在途调用落在
// 已释放的处理器上。
//
// 权限 v2 S3b：Checker 壳已删除。Policy 是唯一判据，Judge 从不返回 pass ⇒ 框架
// 不会回落到 Checker/Enforcer；两者都置零值（nil），"谁说了算"不取决于代码顺序
// （AGENTS.md §8「同一件事不许有第二份实现」）。位运算层的 BitEnforcer 实现
// （Enforce）已随 S3a 删除，框架侧也没有第二份判据了。
//
// DenyWithoutPrompt：seelex 的 deny 是用户显式配置的拒绝，维持"直接拒绝"的
// 语义（返回可 errors.Is 归类的英文错误：策略拒绝 / 不在该 engine 的命名
// 空间）；只有 Judge 判 ask 才呈现执行选择页面。框架默认的"拒绝也走选择
// 页面"是另一套产品语义，要采纳时去掉这个开关即可。
//
// 被委派执行面（sub 子代理 / 带派工单的员工，含"继承宿主默认"档）没有人类在环：
// delegated=true 时 Approval 置 nil，框架的 ask 分支直接返回拒绝（`approve` 里
// Approval==nil → DenialError），Judge 的拒绝（含 Ask→Deny 折叠）本来就走
// denyOrPrompt 的拒绝分支——即"越权操作直接拒绝"，绝不挂起等一个不会有人回答的
// 选择页面，也不把审批卡文案带进被委派者的上下文（结构化理由见
// permission_worker_gate.go）。
func (state *PermissionGate) gate(approvalTimeout time.Duration, sessionID string, delegated bool) *toolspermission.Gate {
	state.mu.RLock()
	handler := state.handler
	state.mu.RUnlock()
	if delegated {
		handler = nil
	}
	return &toolspermission.Gate{
		Policy:            state.judgePolicy(sessionID, delegated),
		Approval:          handler,
		Timeout:           approvalTimeout, // limits.approval_timeout；<=0 时框架取默认
		DenyWithoutPrompt: true,
	}
}

// 被委派执行面的入口判定与结构化拒绝在 permission_worker_gate.go（delegatedExecutionPlane
// / AccessRefusal / refusalForDelegatedPlane）；判定本体在 permission_judge.go。

func (state *PermissionGate) sessionFromContext(ctx context.Context) string {
	if state == nil {
		return ""
	}
	state.mu.RLock()
	resolver := state.SessionFromContext
	state.mu.RUnlock()
	if resolver == nil {
		return ""
	}
	return resolver(ctx)
}
