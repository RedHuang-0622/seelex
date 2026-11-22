package registry

import (
	"context"
	"fmt"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"sort"
	"strings"
	"sync"
	"time"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/Seele/types"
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
// 它，Set/SetPermissionTier*（兼容壳 SetFullAccess*）运行时原子更新。
//
// 权限档位（tier，full 档 = 旧的全权）是**会话级**的用户决定（application 侧
// 归属进 SessionUnit，G4）：执行面必须按工具调度 ctx 的会话归属解析，绝不能把
// 它放进程级上——进程级只有一个格子有两个真实后果：
//   - 污染：A 会话点全权 → B 会话的工具调用被静默放行（B 未同意）；
//   - 失灵：B 会话的 chat 起点同步（syncFullAccessFor）会把 A 的全权关掉，
//     表现为「点了全权仍弹审批/仍被拒」——多会话并行下必现（单飞时代只是
//     侥幸没暴露）。
type PermissionGate struct {
	mu      sync.RWMutex
	checker *toolspermission.PermissionChecker
	handler toolspermission.ApprovalHandler
	// cfg 是最近一次 Set 的权限配置快照：主体类策略（Enforcer）用它做路由与
	// 分封判断，保证"谁有权限"只有一份事实（分组表 + 主体授权表）。
	cfg toolspermission.PermissionConfig
	// RoleSessionPolicy 是"角色会话（员工）→ ToolsPolicy"的解析器，由组合根
	// （main.go，读角色注册表）注入；nil = 不做员工主体识别（全部按 root 判）。
	// 它只被非子代理调用使用，结果按 rolePolicyCacheTTL 缓存。
	RoleSessionPolicy func(sessionID string) (string, bool)
	// rolePolicyCache 缓存 RoleSessionPolicy 的结果（含未命中），由 mu 保护。
	rolePolicyCache map[string]rolePolicyCacheEntry
	// RoleSessionOwner 把"角色会话（员工/评审者）"折算成**宿主主会话**：审批请求按
	// 宿主主会话归属呈现，复用现有审批面板（视图单格 + 目录 awaiting_approval +
	// 会话快照），而不是落在一个没有面板的角色会话号上。
	//
	// 2026-11-22 起**被委派执行面零人类审批**（sub/emp_* 越界直接拒绝），因此员工
	// 权限题不再有"需要人类点头"的调用点；这条折算只剩 root/剩余审批面的归属语义。
	// 禁止把它重新变成"把 worker 的权限题搬给宿主判、再回传"的通道（那条路会污染
	// 父上下文）。
	//
	// 由组合根（main.go，读角色注册表反查索引）注入；nil = 审批按调用会话原样归属。
	// 它只影响**审批呈现归属**，不影响主体判定（判定读 SessionFromContext 的原始
	// 会话号），因此"审批在哪个面板弹"与"按谁判"是两件互不干扰的事。
	RoleSessionOwner func(sessionID string) (string, bool)
	// sessionTier 是会话级**权限档位**选择（键 = 会话 ID，值 = 档位 id）。空串键是
	// **进程级默认**（CLI -permission / 未做会话级选择的回退面）；未选择的会话回退
	// 进程默认，不继承别的会话的档位。
	//
	// 档位是**一份权限向量预设**（见 policy.TierVector）：执行面把它展开成"组 → 位"
	// 后自己判（详见 Enforce）。因此这里只剩一个字符串选择，不再有"按档位预构建的
	// 规则表"——一份判据、一份表。
	sessionTier map[string]string
	// groupNames 是**当前配置**里存在的路由组名集合（rebuildLocked 时重建）。
	// 用途见 sanitizeMeta：工具声明的簇若不在本次配置里，声明必须作废——否则
	// checker 的 DecideForMeta 查不到组、所需位退化成 0，判定结果是**放行**。
	groupNames map[string]bool
	// SessionFromContext 从工具调度 ctx 提取会话归属（seelebridge 根包
	// 注入 seelebridge 会话路由键；nil = 权限审批保持进程级空归属回退）。
	SessionFromContext func(ctx context.Context) string
	// employeePermissions 是装配期分配过的员工权限（主键 = 员工主体 emp_<角色>）。
	//
	// 它是**显式分配的唯一存储**，只读地参与判定：Enforce 先查这里（显式分配优先），
	// 查不到才按 ctx 身份（显式格子 → 档位）派生。**绝不写回 cfg.Subjects**——
	// 共享表写回 + 重建 checker 是旧的第二条判据（见 permission_policy.go 的
	// employeeVector 注释）。
	employeePermissions map[toolspermission.Subject]EmployeePermission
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
	// ModeFor 是"会话 → 上游四模式"的读面（权限 v2 S4 的迁移钩子）。
	//
	// nil = 按既有档位读面（PermissionTierFor）经 defaultpolicy.MigrateLegacyTier
	// 折算——S2 的默认路径。S4 前端改成四模式后，由组合根注入"模式 → 会话"的读面，
	// 旧档位映射随之退场；判定本身不变（一条 Judge）。
	ModeFor func(sessionID string) defaultpolicy.Mode
}

// Set 装配权限配置与审批处理器。checker 只承载 base 规则：档位不再复制规则表
// （向量预设见 policy.TierVector），因此 Set 只是"换表 + 重建 checker"，不再
// 需要把装配期的员工分配重放进共享表（那条重放路径已收掉：显式分配存在
// employeePermissions 里，判定时只读）。
func (state *PermissionGate) Set(cfg toolspermission.PermissionConfig, handler toolspermission.ApprovalHandler) {
	state.mu.Lock()
	state.handler = handler
	state.cfg = cfg
	state.rebuildLocked()
	state.mu.Unlock()
}

// rebuildLocked 重建 base checker 与组名集合（调用方持锁）。
//
// 这是 checker 装配的**唯一**落点：cfg 一变就整体重建。旧的按档位预构建
// （tierCheckers）已随"档位 = 向量预设"退场——档位不再是一张规则表，而是
// 执行面判定的一个输入（PermissionTierFor → policy.TierVector）。
func (state *PermissionGate) rebuildLocked() {
	state.checker = toolspermission.NewPermissionChecker(state.cfg)
	state.groupNames = make(map[string]bool, len(state.cfg.Groups))
	for _, group := range state.cfg.Groups {
		state.groupNames[group.Name] = true
	}
}

// SetEmployeePermissions 把**装配期分配的员工权限**并入权责表：每个员工得到自己的
// 主体条目 emp_<角色名>——与用户（root）的权限同一张表、同一种形状（主体 × 路由组 × 位）。
//
// 与三档 ToolsPolicy 的关系：档位只是"装配时没单独分配"的默认值（EmployeePermission
// 的 Groups 为空时按 Policy 派生）；显式分组位永远优先。这样"给某个员工开一格能力"
// 不必再新增档位或改判定代码——改的就是那条主体条目。
//
// 校验：角色名为空 / 档位不是可分配口径（空、full、未识别）而没有显式分组位 → 报错。
// 装配路径宁可显式失败，也不要静默写进一条无意义的授权（那会变成"看起来分配了、
// 其实按宿主默认判"）。
func (state *PermissionGate) SetEmployeePermissions(permissions []EmployeePermission) error {
	prepared := make(map[toolspermission.Subject]EmployeePermission, len(permissions))
	for _, permission := range permissions {
		subject, ok := EmployeeSubject(permission.RoleName)
		if !ok {
			return fmt.Errorf("员工权限分配缺角色名（收到 %+v）", permission)
		}
		if _, err := permission.Grant(); err != nil {
			return err
		}
		prepared[subject] = permission
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if len(prepared) == 0 {
		return nil
	}
	if state.employeePermissions == nil {
		state.employeePermissions = make(map[toolspermission.Subject]EmployeePermission, len(prepared))
	}
	for subject, permission := range prepared {
		if _, err := permission.Grant(); err != nil {
			return err
		}
		// 只记分配事实（显式分配的唯一存储）。**不写 cfg.Subjects、不 rebuild**：
		// 判定所需的格位在 Enforce 里按这条记录现算（见 permission_policy.go 的
		// employeeVector），共享主体表因此只剩配置那一份来源。
		state.employeePermissions[subject] = permission
	}
	return nil
}

// EmployeePermissions 返回装配期分配过的员工权限（快照，供巡检/诊断读取）。
func (state *PermissionGate) EmployeePermissions() []EmployeePermission {
	if state == nil {
		return nil
	}
	state.mu.RLock()
	defer state.mu.RUnlock()
	permissions := make([]EmployeePermission, 0, len(state.employeePermissions))
	for _, permission := range state.employeePermissions {
		permissions = append(permissions, permission)
	}
	return permissions
}

// SetRoleSessionPolicyResolver 注入"角色会话 → 员工权限口径（ToolsPolicy）"解析器。
// 注入后，员工角色会话里的工具调用按 ToolsPolicy 判成 emp_ro / emp_rw 主体：
// 位齐 → 组默认/规则，位缺（违权）→ **直接拒绝并回结构化理由**（执行面零人类审批）。
// 传 nil 关闭员工主体识别。
func (state *PermissionGate) SetRoleSessionPolicyResolver(resolver func(sessionID string) (string, bool)) {
	state.mu.Lock()
	state.RoleSessionPolicy = resolver
	state.rolePolicyCache = nil // 解析器换人 → 缓存作废
	state.mu.Unlock()
}

// SetRoleSessionOwnerResolver 注入"角色会话（员工/评审者）→ 宿主主会话"的读面：
// 越权提权的审批按宿主主会话归属呈现在**现有审批面板**上（不新建面板、不改 UI）。
//
// 为什么必须折算（不是锦上添花）：角色会话（`goal-a2a-pm` / `advisor:<main>`）不是
// 用户视图里的会话，application 侧的审批归属（observeInteraction）只把"视图会话
// （或空归属）"的待批镜像进单格 Interaction——角色会话的待批既进不了单格，也没有
// 对应的会话单元承载 awaiting_approval，于是对宿主**完全不可见**，只能等审批超时
// 被拒。折算到宿主主会话后，面板/目录/会话快照三条既有读面原样复用。
//
// 传 nil = 审批按调用会话原样归属（旧行为；未接反查索引的宿主/桩不因此改变语义）。
func (state *PermissionGate) SetRoleSessionOwnerResolver(resolver func(sessionID string) (string, bool)) {
	state.mu.Lock()
	state.RoleSessionOwner = resolver
	state.mu.Unlock()
}

// approvalSessionFor 把调用会话折算成**审批呈现归属**：注入了读面且命中时用宿主
// 主会话，否则原样返回调用会话——"查不到归属"要知道这不是"没有会话"，按会话归属
// 的既有行为必须保持（后台会话待批仍按自己的会话归属，不冒充别人的）。
func (state *PermissionGate) approvalSessionFor(sessionID string) string {
	if strings.TrimSpace(sessionID) == "" {
		return ""
	}
	state.mu.RLock()
	resolver := state.RoleSessionOwner
	state.mu.RUnlock()
	if resolver == nil {
		return sessionID
	}
	owner, ok := resolver(sessionID)
	if !ok || strings.TrimSpace(owner) == "" {
		return sessionID
	}
	return strings.TrimSpace(owner)
}

// SetPermissionTierFor 设置指定会话的**权限档位**（空会话 ID = 进程级默认）。
// 只影响该会话自己的工具调度，不触碰其它会话的档位。未识别的档位 id 报错且
// **不改变**当前档位（写入侧显式失败，绝不把一次拼错静默落成 manual/full）。
func (state *PermissionGate) SetPermissionTierFor(sessionID, tier string) error {
	normalized, err := dto.NormalizePermissionTier(tier)
	if err != nil {
		return err
	}
	state.mu.Lock()
	if state.sessionTier == nil {
		state.sessionTier = make(map[string]string)
	}
	state.sessionTier[sessionID] = normalized
	state.mu.Unlock()
	return nil
}

// PermissionTierFor 返回指定会话生效的档位（会话级选择优先，未选择回退进程
// 默认；与 middleware 同源解析，供探针/诊断读取）。
func (state *PermissionGate) PermissionTierFor(sessionID string) string {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.effectiveTierLocked(sessionID)
}

// PermissionTier 返回进程级默认档位（装配期捕获面；未做会话级选择的回退值）。
func (state *PermissionGate) PermissionTier() string {
	return state.PermissionTierFor("")
}

// SetFullAccess 是**兼容壳**：true → full 档、false → manual 档（进程级默认）。
func (state *PermissionGate) SetFullAccess(on bool) {
	_ = state.SetPermissionTierFor("", dto.PermissionTierFromFullAccess(on))
}

// SetFullAccessFor 是**兼容壳**：true → full 档、false → manual 档（指定会话）。
func (state *PermissionGate) SetFullAccessFor(sessionID string, on bool) {
	_ = state.SetPermissionTierFor(sessionID, dto.PermissionTierFromFullAccess(on))
}

// FullAccess 返回进程级默认是否 full 档（兼容读面）。
func (state *PermissionGate) FullAccess() bool {
	return state.FullAccessFor("")
}

// FullAccessFor 返回指定会话生效的档位是否等价旧 full_access（兼容读面；会话级
// 选择优先，未选择回退进程默认）。
func (state *PermissionGate) FullAccessFor(sessionID string) bool {
	return dto.PermissionTierIsFullAccess(state.PermissionTierFor(sessionID))
}

// effectiveTierLocked 解析生效的档位（调用方持锁）：会话级选择优先，未选择回退
// 进程默认，都没有则 manual。空字符串值（未选择）与"没有条目"是同一件事。
func (state *PermissionGate) effectiveTierLocked(sessionID string) string {
	if tier, ok := state.sessionTier[sessionID]; ok && tier != "" {
		return tier
	}
	if tier, ok := state.sessionTier[""]; ok && tier != "" {
		return tier
	}
	return dto.PermissionTierManual
}

// checkerForLocked 选 checker（调用方持锁）：**一律 base 表**。
//
// 档位不再复制规则表（旧实现的 tierCheckers 已删除）：档位是向量预设，由
// Enforce 用 policy.TierCells 展开后判定；规则层只剩一份（deny/ask 的最细粒度
// 覆盖），因此这里没有"按档位选表"这回事了。
func (state *PermissionGate) checkerForLocked(_ string, _ policy.SubjectClass) *toolspermission.PermissionChecker {
	return state.checker
}

// Middleware 把一次工具调用接到框架 permission.Gate 上：**判定只有一个来源**
// （权限 v2 S2 起是 `Policy: defaultpolicy.Judge`，见 permission_judge.go）。
// harness 提供：SessionFromContext（会话归属）、Paths（可写根与目标解析）、
// 人类审批处理器（主代理面用；被委派面不装）、会话级档位/模式。
//
// 会话归属与主体随调度 ctx 透出：会话 ID 走 WithSessionID（审批请求据此路由回
// 正确会话视图），主体走 WithEngine（供审批归属与旧层读面使用）。会话 ID 在写进
// ctx 前先按 RoleSessionOwner 折算成宿主主会话（角色会话没有自己的审批面板）。
//
// 全权/模式按调用 ctx 的会话归属解析（A 会话的选择不替 B 会话放行）：模式是用户
// 的显式决定，不允许越会话传播。
func (state *PermissionGate) Middleware(approvalTimeout time.Duration) frameworktools.MetaMiddleware {
	return func(name string, meta frameworktools.ToolMeta, next frameworktools.ToolHandler) frameworktools.ToolHandler {
		return frameworktools.HandlerFunc(func(ctx context.Context, argsJSON string) (string, error) {
			sessionID := state.sessionFromContext(ctx)
			class := state.classFor(ctx)
			// 被委派执行面（sub / emp_*，含继承档）：执行面零人类审批——gate 不装
			// Approval，越界只落成拒绝（见 permission_worker_gate.go）。
			delegated := delegatedExecutionPlane(ctx, class)
			// 簇属守卫只服务**旧层**（Enforcer/Checker 的组路由）：判定的 v2 输入是
			// 声明表 + 两旋钮，不看 meta.Groups。保留它直到 S3 删除旧层，避免旧读面
			// 在迁移期读到"配置里不存在的组"。用局部量：闭包参数被同一工具的多路
			// 并发调用共享，就地改写会成数据竞争（sanitize 幂等，但仍不该共享写）。
			declared := state.sanitizeMeta(meta)
			// 主体解析：员工执行面在 ctx 里带了角色名 → 落到这个员工自己的主体
			// （emp_<角色>）；其余落回主体类对应的共享主体。判定表只有一份，
			// 因此"给员工分配了什么权限"与"调用时按什么判"是同一条路径。
			subject := state.resolveEmployeeSubject(ctx, class)
			ctx = withSubjectClass(ctx, class)
			ctx = toolspermission.WithEngine(ctx, toolspermission.Engine(subject))
			// 会话归属只供**审批呈现**使用：角色会话（员工/评审者）折算到宿主主会话
			// （见 RoleSessionOwner），因此越权提权弹在宿主的面板上，而不是一个没有
			// 面板的角色会话号上。判定读的是 SessionFromContext 的原始会话（telemetry
			// 键），所以"按谁判"与"审批弹在哪"互不干扰。
			if approvalSessionID := state.approvalSessionFor(sessionID); approvalSessionID != "" {
				ctx = toolspermission.WithSessionID(ctx, approvalSessionID)
			}
			// 判定吃**原始参数 JSON**：权限 v2 的 Env 按声明里的 PathArgs 抽目标、
			// 按 Effect 读 command 入参（permission_judge.go），不再需要"把 bash 的
			// 命令本体替换掉整串 JSON"那层归一化（那是给已退场的规则 patterns 用的）。
			if err := state.gate(approvalTimeout, class, sessionID, delegated).Decide(ctx, name, declared, argsJSON); err != nil {
				return "", refusalForDelegatedPlane(delegated, subject, class, name, err)
			}
			return next.Execute(ctx, argsJSON)
		})
	}
}

// policyArgsFor 已随"规则 patterns 参与判定"退场（权限 v2 S2：判定只读声明 +
// 两个旋钮，见 permission_judge.go）。函数体删除，调用点改为直接传原始参数 JSON。

// gate 组装框架判定器：checker 与审批处理器在调用瞬间快照，因此 Set 重建
// checker 不会让在途调用落在旧表或 nil 上。
//
// checker 的选择是"主体类 + 会话档位向量"的函数：root 按本会话 TierVector /
// TierCells 展开组位，sub/员工一律用 base 表。这让档位只改主 agent 的公开能力
// 授予面，不改任何主体的"有没有位"。
//
// DenyWithoutPrompt：seelex 的 deny 是用户显式配置的拒绝，维持"直接拒绝"的
// 语义（返回可 errors.Is 归类的英文错误：策略拒绝 / 不在该 engine 的命名
// 空间）；只有 ask（无命中规则）才呈现执行选择页面。框架默认的"拒绝也走选择
// 页面"是另一套产品语义，要采纳时去掉这个开关即可。
//
// 被委派执行面（sub 子代理 / emp_* 员工，含"继承宿主默认"档）没有人类在环：
// delegated=true 时 Approval 置 nil，框架的 ask 分支直接返回拒绝（`approve` 里
// Approval==nil → DenialError），位缺（违权）本来就走 denyOrPrompt 的拒绝分支
// ——即"越权操作直接拒绝"，绝不挂起等一个不会有人回答的选择页面，也不把审批卡
// 文案带进被委派者的上下文（结构化理由见 permission_worker_gate.go）。
func (state *PermissionGate) gate(approvalTimeout time.Duration, class policy.SubjectClass, sessionID string, delegated bool) *toolspermission.Gate {
	state.mu.RLock()
	// checker 按"主体类 + 会话档位"选：root 用本会话档位的规则表（edit/auto 剪掉
	// 若干 ask），sub/员工一律用 base 表（档位不改变任何主体的位）。checker 与审批
	// 处理器在调用瞬间快照，因此 Set 重建 checker 不会让在途调用落在旧表或 nil 上。
	checker, handler := state.checkerForLocked(sessionID, class), state.handler
	state.mu.RUnlock()
	if delegated {
		handler = nil
	}
	return &toolspermission.Gate{
		Checker: checker,
		// 判定（权限 v2 S2）：Policy 是唯一判据，Judge 不返回 pass ⇒ Enforcer 与
		// Checker 都到不了。Enforcer 刻意置 nil：两条判据并存会让"谁说了算"取决于
		// 代码顺序（AGENTS.md §8「同一件事不许有第二份实现」）。
		Policy:            state.judgePolicy(sessionID, delegated),
		Approval:          handler,
		Timeout:           approvalTimeout, // limits.approval_timeout；<=0 时框架取默认
		DenyWithoutPrompt: true,
	}
}

// Enforce（框架权限位挂载点）与委派面 ask-first 判据在 permission_enforce.go：
// 文件预算纪律（TestBM001FileSizeBudget）下的整块搬出，只改位置与委派/执行面的
// 两条新裁决（2026-11-22 用户拍板，详见该文件头注）。

// workerVerdict（员工档免审批裁决）与它的判据注释在 permission_worker_gate.go：
// 文件预算纪律（TestBM001FileSizeBudget）下的整块搬出，只改位置不改逻辑。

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
