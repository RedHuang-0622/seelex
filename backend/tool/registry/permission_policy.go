package registry

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2；S3 删除本层的判定参与面）。

// permission_policy.go —— 权限**执行门**（PermissionGate）与员工主体解析的落点。
//
// 2026-10-16 M2-C4 后这个文件只留**带状态的执行面**：纯判据与词表（主体类、路由
// 组表、规则表、档位覆盖、工具氇属声明）已归位到 backend/limit/policy，本文件只调用
// policy.*。为什么分：判据与词表只能有一份，而执行门持有注册表状态、
// 必须与工具实现同处一层。

import (
	"context"
	"fmt"
	"strings"
	"time"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/stablehash"
)

// rolePolicyCacheTTL 是"角色会话 → 员工权限口径"解析结果的缓存时长。解析器由
// main.go 注入（读角色注册表），这里只负责把每次工具调用的成本压到一次 map 命中；
// 员工改权限最迟一个 TTL 生效。
const rolePolicyCacheTTL = 5 * time.Second

type rolePolicyCacheEntry struct {
	policy string
	found  bool
	at     time.Time
}

// subjectClassCtxKey 把本次调用的主体类随 ctx 传给 Enforcer：Middleware 入口解析
// 一次（节点作用域 + 角色会话登记），Enforce 从同一 ctx 取回，绝不放共享可变字
// 段上——并行会话/子代理同时调工具时共享字段必被互相污染。
type subjectClassCtxKey struct{}

func withSubjectClass(ctx context.Context, class policy.SubjectClass) context.Context {
	return context.WithValue(ctx, subjectClassCtxKey{}, class)
}

func subjectClassFromContext(ctx context.Context) (policy.SubjectClass, bool) {
	if ctx == nil {
		return "", false
	}
	class, ok := ctx.Value(subjectClassCtxKey{}).(policy.SubjectClass)
	return class, ok
}

// classFor 解析本次调用的主体类：节点作用域（子代理）优先，其次是角色会话登记
// （员工 ToolsPolicy），都不是 = root（主代理 / entry / goalplan / 未登记会话）。
func (state *PermissionGate) classFor(ctx context.Context) policy.SubjectClass {
	if class, ok := subjectClassFromContext(ctx); ok {
		return class
	}
	scope := dto.SceneScopeFromContextOrEmpty(ctx)
	if class := policy.ClassForSceneScope(scope); class == policy.SubjectClassSub {
		return class
	}
	return state.roleSessionClass(state.sessionFromContext(ctx))
}

// roleSessionClass 查"这个会话是不是员工角色会话"，是则按 ToolsPolicy 给类。
// 未注入解析器 / 非角色会话 / 查不到 = root。
func (state *PermissionGate) roleSessionClass(sessionID string) policy.SubjectClass {
	if state == nil || strings.TrimSpace(sessionID) == "" {
		return policy.SubjectClassRoot
	}
	state.mu.RLock()
	resolver := state.RoleSessionPolicy
	state.mu.RUnlock()
	if resolver == nil {
		return policy.SubjectClassRoot
	}
	now := time.Now()
	state.mu.Lock()
	if cached, ok := state.rolePolicyCache[sessionID]; ok && now.Sub(cached.at) < rolePolicyCacheTTL {
		state.mu.Unlock()
		if !cached.found {
			return policy.SubjectClassRoot
		}
		return policy.ClassForToolsPolicy(cached.policy)
	}
	state.mu.Unlock()

	// 形参/局部名 toolsPolicy：包名 policy（judgment 层）必须可见，不能同名遮蔽。
	toolsPolicy, found := resolver(sessionID)

	state.mu.Lock()
	if state.rolePolicyCache == nil {
		state.rolePolicyCache = make(map[string]rolePolicyCacheEntry)
	}
	state.rolePolicyCache[sessionID] = rolePolicyCacheEntry{policy: toolsPolicy, found: found, at: now}
	state.mu.Unlock()

	if !found {
		return policy.SubjectClassRoot
	}
	return policy.ClassForToolsPolicy(toolsPolicy)
}

// configSnapshot 取当前权限配置快照（Enforcer 用它做路由/分封判断）。
func (state *PermissionGate) configSnapshot() toolspermission.PermissionConfig {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.cfg
}

// policyReady 报告分组与主体表是否已装配。未装配（旧的仅 rules 配置、或只测
// 规则的用例）时不启用主体类策略，完全落回框架的位/规则判定。
func (state *PermissionGate) policyReady(cfg toolspermission.PermissionConfig) bool {
	return len(cfg.Groups) > 0 && len(cfg.Subjects) > 0
}

// sanitizeMeta 把"本次配置里不存在的簇"从工具自带的簇属里摘掉（打点 K-0 的
// 配套守卫，不是可选项）。
//
// 为什么必须摘：checker 的 DecideForMeta 在 meta.Groups 非空时走声明路径——
// 它按**组名**在当前配置的组表里查那个组；查不到时 required 停留在 meta.Bits，
// 而 seelex 的声明刻意把 Bits 留 0（"所需位"只有一个事实源：组 Mode）⇒ required
// 为 0 ⇒ 跳过位检查，**判定结果直接落成 allow**。于是"用户用 seelex.yaml 的
// permission.groups 换掉默认组表"这类配置会得到一次静默放权（bash 在组表里
// 找不到 rw 就不再要位、也不再问人）。
//
// 摘掉之后（Groups/Bits 归零、Kind 保留）判定落回**按名字路由**，也就是 K-0
// 之前的老路：组表里没有 → 未分封 → 默认 ask。语义边界因此是安全的：声明只在
// 它真的存在于本次配置时生效，声明与配置不一致时退回更保守的那条路。
//
// 保留 Kind 的理由：control 类的"仅 root 可路由"是**框架级**约束（
// permission/middleware.go），与组表是否存在无关；它收窄而不放权，摘掉反而更松。
func (state *PermissionGate) sanitizeMeta(meta frameworktools.ToolMeta) frameworktools.ToolMeta {
	if len(meta.Groups) == 0 {
		return meta
	}
	state.mu.RLock()
	known := state.groupNames
	kept := make([]string, 0, len(meta.Groups))
	for _, group := range meta.Groups {
		if known[group] {
			kept = append(kept, group)
		}
	}
	state.mu.RUnlock()
	if len(kept) == 0 {
		return frameworktools.ToolMeta{Kind: meta.Kind}
	}
	meta.Groups = kept
	return meta
}

// enforceClass 已由 Enforce 的向量判定取代（见 registry_state.go）。此处只保留
// "把一次调用解析成权限向量"的**唯一**入口。

// 权限向量读面（rolePermissionVectorResolver / callVector / employeeVector）已在
// 权限 v2 S3a 删除：判定不再把"生效向量"展开成"组 → 位"，而是
// defaultpolicy.Judge 的两旋钮（见 permission_judge.go）。向量的**持久化与展示**面
// （会话级角色登记、设置面板）仍在 application/policy 与 store/role，属 S3b 的
// 前端退场范围，不再被执行门消费。

// decideFor / visibleFor 是框架 checker 的只读查询（checker 自身线程安全）。
// checker 未装配时按"放行且可见"处理，与框架 evaluate 的 nil-checker 分支一致。
func (state *PermissionGate) decideFor(subject toolspermission.Subject, name string, meta frameworktools.ToolMeta, argsJSON string) (toolspermission.CheckResult, bool) {
	state.mu.RLock()
	checker := state.checker
	state.mu.RUnlock()
	if checker == nil {
		return toolspermission.ResultAllow, true
	}
	return checker.DecideForMeta(subject, name, meta, argsJSON)
}

func (state *PermissionGate) visibleFor(subject toolspermission.Subject, name string, meta frameworktools.ToolMeta) bool {
	state.mu.RLock()
	checker := state.checker
	state.mu.RUnlock()
	if checker == nil {
		return true
	}
	return checker.VisibleForMeta(subject, name, meta)
}

// ToolFaceFor 回答"主体类的工具面上有没有这个工具"（可见性口径的静态版，供
// 工具列表过滤用；判定口径与框架 checker 的断位一致：按名字路由到组，主体持有
// 覆盖组 mode 的位即视为在面上）。
//
// 与 Enforcer 的关系：Enforcer 在**调用时**判定（位齐放行 / 位缺提权），本方法在
// **列工具时**判定。两者读同一份 PermissionConfig，因此"面上没有的工具有人调用"
// 只可能来自配置变更（TTL 内）或未分封的动态工具，仍由 Enforcer 兜住。
//
// 三条口径：
//   - 未装配权责模型（只有旧 rules 的配置 / 只测规则的用例）→ 一律在面上，
//     与 Enforcer 的 policyReady 同口径，不给旧配置新增限制；
//   - 未分封（不匹配任何路由组，如动态 MCP 工具）→ 员工面上不出现：员工侧位缺
//     落成"直接拒绝 + 结构化理由"（执行面零人类审批），把未分封的工具摆进面上
//     等于每次调用都白拒一次。要给员工开放，先在权限配置里分封（permission.groups）；
//   - 分封但位缺（如 emp_ro 的 rw/ctl/adm）→ 不在面上：工具面就是"授权范围内的
//     能力清单"，位缺的能力不摆出来。
func (state *PermissionGate) ToolFaceFor(class policy.SubjectClass, toolName string) bool {
	return state.ToolFaceForSubject(policy.SubjectForClass(class), toolName)
}

// ToolFaceForSubject 是工具面的**主体版**判定：把主体（root / sub / emp_ro /
// emp_rw / emp_<角色>）在授权表里的位，与该工具所属路由组要求的位对齐。
//
// 与类版（ToolFaceFor）的关系：类版只认共享的三档主体，适合作"批量按类"的旧调用；
// 员工执行面要的是主体版——同一档位的两个员工可以有不同能力面（装配期各自的分配）。
func (state *PermissionGate) ToolFaceForSubject(subject toolspermission.Subject, toolName string) bool {
	if state == nil {
		return true
	}
	cfg := state.configSnapshot()
	if !state.policyReady(cfg) {
		return true
	}
	group, routed := policy.RoutePermissionGroup(cfg.Groups, toolName)
	if !routed {
		return false
	}
	grant, ok := cfg.Subjects[subject]
	if !ok {
		return true
	}
	return policy.GrantCoversGroup(grant, group)
}

// ToolFaceForContext 是工具面过滤的入口：按 ctx 解析主体类（节点作用域 → 角色
// 会话登记 → root，与 Enforcer 的 classFor 同一份解析），只对员工
// （emp_ro / emp_rw）收窄工具面；root（主代理 / entry / goalplan）、sub（子代理）
// 与未登记会话一律返回 true——它们的可见性口径仍由 tools/policy.go 的既有规则
// 决定，本方法不新增限制。
//
// 员工侧的主体解析走与判定同一条路（resolveEmployeeSubject）：员工执行面在 ctx 里
// 带了角色名时，工具面按**这个员工自己的主体**算，而不是按共享的三档类——否则
// "给某个员工单独分配的能力面"在列工具时会被抹平（分配生效了，模型却看不到）。
func (state *PermissionGate) ToolFaceForContext(ctx context.Context, toolName string) bool {
	if state == nil {
		return true
	}
	cfg := state.configSnapshot()
	if !state.policyReady(cfg) {
		return true
	}
	class := state.classFor(ctx)
	switch class {
	case policy.SubjectClassEmployeeRO, policy.SubjectClassEmployeeRW:
	default:
		return true
	}
	// 员工的能力面 = 它自己的主体条目（权限 v2 S3a 起向量链已删除，这里退回按
	// 主体位覆盖的读法；S3b 把整个"按组/位收窄工具面"退场前，它是唯一剩余读面）。
	return state.ToolFaceForSubject(state.resolveEmployeeSubject(ctx, class), toolName)
}

// EmployeeSubjectPrefix 是"员工主体"的命名前缀：**一个员工 = 一个主体**，
// 与 root / sub 平权地放在同一张授权表（主体 × 路由组 × 位）里。
//
// 这就是"员工的权限像用户权限一样分配"的落点：用户（root）的权限是一条主体条目，
// 员工的权限也是——区别只有名字（emp_<角色名>）与位（按需分配），而不是"用户有
// 一张表、员工只有三档枚举"。
const EmployeeSubjectPrefix = "emp_"

// EmployeeSubjectName 把角色名规范化成员工主体名：小写，非 [a-z0-9_-] 归一为 '_'。
//
// 归一化是必须的——主体名会写进配置文件（permission.subjects）当键，随便什么角色名
// 都塞进去会让配置面变成不可读的垃圾；空名不是员工。
//
// 但"归一"不能**丢身份**：纯非 ASCII 的角色名（中文角色名很常见）会被整串替换成
// '_'，那样 "评审官 1" 与 "工人 1" 会归一成同一个主体——两个员工共享一条授权，
// 权限互相泄漏。所以一旦有字符被替换（或有信息被丢掉），主体名追加角色原文的
// 短哈希：ASCII 角色名保持可读（emp_pm），非 ASCII 角色名保持可辨认且不撞车
// （emp_1_a1b2c3d4）。
func EmployeeSubjectName(roleName string) string {
	raw := strings.TrimSpace(roleName)
	if raw == "" {
		return ""
	}
	var builder strings.Builder
	dropped := false
	for _, symbol := range strings.ToLower(raw) {
		switch {
		case symbol >= 'a' && symbol <= 'z', symbol >= '0' && symbol <= '9', symbol == '_', symbol == '-':
			builder.WriteRune(symbol)
		default:
			builder.WriteRune('_')
			dropped = true
		}
	}
	slug := strings.Trim(builder.String(), "_")
	if slug == "" {
		return EmployeeSubjectPrefix + employeeSubjectHash(raw)
	}
	if !dropped {
		return EmployeeSubjectPrefix + slug
	}
	return EmployeeSubjectPrefix + slug + "_" + employeeSubjectHash(raw)
}

// employeeSubjectHash 是角色原文的稳定短哈希（8 位十六进制）：只在归一化丢信息时
// 用来区分"归一后同名"的不同角色。
func employeeSubjectHash(roleName string) string {
	return fmt.Sprintf("%08x", stablehash.FNV1a32(roleName))
}

// EmployeeSubject 返回员工的主体 id（不是员工 → ok=false）。
func EmployeeSubject(roleName string) (toolspermission.Subject, bool) {
	name := EmployeeSubjectName(roleName)
	if name == "" {
		return "", false
	}
	return toolspermission.Subject(name), true
}

// EmployeePermission 是**装配期给一个员工分配的权限**：与用户权限同一张表
// （主体 × 路由组 × 位），区别只是主体名（emp_<角色名>）。
//
//   - Groups 非空 → 逐组给位（未列出的组 = 0 位，即该族能力不在面上）；
//   - Groups 为空 → 按 Policy 档位派生默认位（readonly → 读位；readwrite → 读位 +
//     项目写位），与 emp_ro / emp_rw 同口径。
//
// 空 / full / 未识别的 Policy 不给主体条目（"继承宿主默认"必须真的是继承宿主，
// 拿一条自造条目冒充继承是两回事）。
type EmployeePermission struct {
	RoleName string
	Policy   string
	Groups   map[string]uint8
}

// EmployeeGroupsForPolicy 把 ToolsPolicy 档位派生成逐组位（与 emp_ro / emp_rw
// 同口径）。未识别的口径返回 nil（= 不分配主体条目）。
func EmployeeGroupsForPolicy(toolsPolicy string) map[string]uint8 {
	switch strings.ToLower(strings.TrimSpace(toolsPolicy)) {
	case "readonly":
		return map[string]uint8{
			policy.GroupRO: policy.BitRead, policy.GroupRW: 0, policy.GroupCTL: 0, policy.GroupADM: 0,
			// 只读员工保持只读：sched 断位。
			policy.GroupSched: 0,
		}
	case "readwrite":
		return map[string]uint8{
			policy.GroupRO: policy.BitRead, policy.GroupRW: policy.BitRead | policy.BitWrite,
			policy.GroupCTL: 0, policy.GroupADM: 0,
			policy.GroupBash:  policy.BitExecute, // 可写员工能管理定时任务（sched x 位，与 emp_rw 主体表同口径）
			policy.GroupSched: policy.BitExecute,
		}
	default:
		return nil
	}
}

// EmployeeGrantFor 把 ToolsPolicy 档位派生成框架授权条目（未识别口径 → root 位，
// 与 ClassForToolsPolicy 的兜底一致：给不出"员工档"时按宿主默认）。
func EmployeeGrantFor(toolsPolicy string) toolspermission.SubjectGrant {
	groups := EmployeeGroupsForPolicy(toolsPolicy)
	if groups == nil {
		subjects := policy.DefaultPermissionSubjects()
		if root, ok := subjects[policy.SubjectForClass(policy.SubjectClassRoot)]; ok {
			return root
		}
		return toolspermission.SubjectGrant{}
	}
	return grantFromEmployeeGroups(groups)
}

// Grant 把一次员工权限分配落成框架授权条目。
func (permission EmployeePermission) Grant() (toolspermission.SubjectGrant, error) {
	if len(permission.Groups) > 0 {
		return grantFromEmployeeGroups(permission.Groups), nil
	}
	groups := EmployeeGroupsForPolicy(permission.Policy)
	if groups == nil {
		return toolspermission.SubjectGrant{}, fmt.Errorf("员工 %q 的权责口径 %q 不是可分配档位（只读/读写/显式分组位）",
			permission.RoleName, permission.Policy)
	}
	return grantFromEmployeeGroups(groups), nil
}

// grantFromEmployeeGroups 把逐组位落成授权条目，并按组补齐 resource 限定
// （与 DefaultPermissionSubjects 同口径：rw 限项目、rw_session 限本会话、
// rw_desktop 限共享外设；ro/ctl/adm 不限）。
func grantFromEmployeeGroups(groups map[string]uint8) toolspermission.SubjectGrant {
	bits := make(map[string]toolspermission.GrantBit, len(groups))
	for group, value := range groups {
		bits[group] = toolspermission.GrantBit{Bits: value, Resources: employeeResourcesFor(group)}
	}
	return toolspermission.SubjectGrant{Bits: bits}
}

func employeeResourcesFor(group string) []string {
	switch group {
	case policy.GroupRW:
		return []string{policy.ResourceProject}
	case policy.GroupRWSession:
		return []string{policy.ResourceSession}
	case policy.GroupRWDesktop:
		return []string{policy.ResourceDesktop}
	default:
		return nil
	}
}

// employeeSubjectCtxKey 携带"员工是谁"（角色名 + 权责档 + 逐格装配的权限）。放在 ctx
// 而不是共享字段上，是因为并行会话/并行角色回合同时调工具：共享字段必被互相污染。
type employeeSubjectCtxKey struct{}

// employeeIdentity 是一次调用里已确定的员工身份。
type employeeIdentity struct {
	RoleName string
	// AccountRole 是权限面板使用的 agent role（agent / subagent / goalplan /
	// teammate）。RoleName 是业务成员名（如 impl_ui），只用于员工主体与派发归属；
	// 权限向量必须按 AccountRole 解析，否则设置页里的 agent-role 选择不会生效。
	AccountRole string
	Policy      string
	// Groups 是**逐格装配**的权限（路由组 → 位）；空 = 按 Policy 档位派生。
	Groups map[string]uint8
}

// WithEmployeeSubjectClass 把"已经确定的员工主体类"放进 ctx：角色回合执行体
// （员工/ADVISOR 自己的工具回合）在起手就知道自己是谁（角色会话 + ToolsPolicy），
// 不该让下游再从会话号反查一遍归属。
//
// 它与 roleSessionClass（会话号 → 角色权责）给出同一个结论，但优先级更高：
// classFor 先读 ctx。于是即使角色会话归属索引冷启动没查到（例如角色回合比它的
// 主会话注册表先被读到），角色回合的工具调用照样按员工口径拦——"按构造授权"
// 永远比"按反查授权"可靠。
//
// toolsPolicy 用注册表里的员工口径（readonly / readwrite / full|空=继承宿主默认）；
// 无法识别的口径落回 root。写路径的枚举校验保证不会写入垃圾口径（见注册表校验）。
//
// 与 WithEmployeeSubject 的关系：本函数只表达**档位**（共享主体 emp_ro / emp_rw），
// 适合"只想知道按哪档判"的调用；要按员工自己的主体分配与判定（emp_<角色名>），用
// WithEmployeeSubject / WithEmployeeGrant（它们同时把档位写进主体类，本函数是子集）。
func WithEmployeeSubjectClass(ctx context.Context, toolsPolicy string) context.Context {
	return withSubjectClass(ctx, policy.ClassForToolsPolicy(toolsPolicy))
}

// WithEmployeeSubject 把"员工是谁"放进 ctx：角色回合执行体（员工自己的工具回合）
// 起手就知道自己是谁。
//
// 它与 WithEmployeeSubjectClass 的差别正是"员工权限像用户权限一样分配"所需的那一环：
// 后者只带**权责档**（readonly/readwrite → 共享的 emp_ro / emp_rw 主体），前者多带
// **角色名**，于是判定与工具面都落到这个员工自己的主体 emp_<角色名> 上——装配期给
// 他分配了什么，运行时就是什么；两个同档位的员工也能有不同权限。
// 它同时把权责档写进主体类（classFor 先读 ctx），因此员工口径的兜底（位缺提权）
// 一并生效，不依赖会话号反查。
func WithEmployeeSubject(ctx context.Context, roleName, toolsPolicy string) context.Context {
	return WithEmployeeGrant(ctx, roleName, toolsPolicy, nil)
}

// WithEmployeeGrant 是 WithEmployeeSubject 的**逐格装配版**：除了角色名与档位，还带上
// 显式分配的权限格子（路由组 → 位，见 dto.NormalizePermissionGroups）。
//
// 为什么必须把格子也按构造带进来：主体类（emp_ro / emp_rw）只决定"按员工这条分支判"，
// 真正的能力面是主体条目 emp_<角色名> 的位。而"这个员工有哪些格子"只有装配期知道
// （注册表读面给出的 ToolsPolicy 只有档位）；不按构造带，装配好的格子就会在"角色会话
// 冷启动、反查没查到"的窗口里退化成档位默认——即"装配了但没生效"。
//
// 档位与格子的优先级与装配期一致：**格子非空则以格子为准**（档位只用于选分支）。
func WithEmployeeGrant(ctx context.Context, roleName, toolsPolicy string, groups map[string]uint8) context.Context {
	identity := employeeIdentity{
		RoleName: strings.TrimSpace(roleName),
		Policy:   toolsPolicy,
		Groups:   cloneEmployeeGroups(groups),
	}
	ctx = context.WithValue(ctx, employeeSubjectCtxKey{}, identity)
	return withSubjectClass(ctx, ClassForEmployeeGrant(toolsPolicy, groups))
}

// WithEmployeeAccountRole 给员工执行 ctx 补上权限面板使用的 agent role。
func WithEmployeeAccountRole(ctx context.Context, accountRole string) context.Context {
	identity, _ := employeeFromContext(ctx)
	identity.AccountRole = strings.TrimSpace(accountRole)
	return context.WithValue(ctx, employeeSubjectCtxKey{}, identity)
}

// ClassForEmployeeGrant 把（档位 + 显式格子）映射成员工主体类。
//
// 类只用来选**分支**（员工分支 vs root 分支），不是能力面：能力面由 emp_<角色名>
// 条目的位决定。显式格子非空时，只要有任何非 ro 能力就按读写档分支（"这是有写/执行
// 能力的员工"），否则按只读档分支；档位为空/未识别也不会退化成 root——那会让
// "前端装配过权限的员工"按主代理判，是 fail-open。
func ClassForEmployeeGrant(toolsPolicy string, groups map[string]uint8) policy.SubjectClass {
	if len(groups) == 0 {
		return policy.ClassForToolsPolicy(toolsPolicy)
	}
	for group, bits := range groups {
		if group == policy.GroupRO {
			continue
		}
		if bits != 0 {
			return policy.SubjectClassEmployeeRW
		}
	}
	return policy.SubjectClassEmployeeRO
}

// cloneEmployeeGroups 复制一份权限格子（ctx 里的身份不该与调用方的 map 共享可变状态）。
func cloneEmployeeGroups(groups map[string]uint8) map[string]uint8 {
	if len(groups) == 0 {
		return nil
	}
	cloned := make(map[string]uint8, len(groups))
	for group, bits := range groups {
		cloned[group] = bits
	}
	return cloned
}

// employeeFromContext 取 ctx 里的员工身份（没有 → 不是员工执行面）。
func employeeFromContext(ctx context.Context) (employeeIdentity, bool) {
	if ctx == nil {
		return employeeIdentity{}, false
	}
	identity, ok := ctx.Value(employeeSubjectCtxKey{}).(employeeIdentity)
	if !ok || identity.RoleName == "" {
		return employeeIdentity{}, false
	}
	return identity, true
}

// resolveEmployeeSubject 解析本次调用的**授权主体**：
//   - ctx 里带员工身份（员工执行面）→ 这个员工自己的主体 emp_<角色>；
//   - 其余 → 主体类对应的共享主体（root / sub / emp_ro / emp_rw）。
//
// 注意它**只解析身份、不写授权表**：主体的能力面由本次调用的权限向量决定
// （见 callVector），共享主体表因此保持只读（旧实现在这里往 cfg.Subjects 补一条
// 派生条目并 rebuild，那是双判据的第二条路，已删除）。
func (state *PermissionGate) resolveEmployeeSubject(ctx context.Context, class policy.SubjectClass) toolspermission.Subject {
	identity, ok := employeeFromContext(ctx)
	if !ok {
		return policy.SubjectForClass(class)
	}
	subject, ok := EmployeeSubject(identity.RoleName)
	if !ok {
		return policy.SubjectForClass(class)
	}
	// "继承宿主默认"的员工（空口径 / full / 未识别档且没有显式格子）**按 root 判**：
	// 拿一条自造的 emp_<角色> 主体去问框架只会得到"未授权主体 → 不可见"，
	// 那是把"继承"实现成了"什么都没继承到"。
	if ClassForEmployeeGrant(identity.Policy, identity.Groups) == policy.SubjectClassRoot {
		return policy.SubjectForClass(policy.SubjectClassRoot)
	}
	return subject
}

// employeeIdentityBits 把员工身份**纯读**地落成"组 → 位"：显式格子优先，否则按档位
// 派生（派生口径的唯一实现在 EmployeeGroupsForPolicy）。
//
// 与旧的 grantForEmployeeIdentity 的关系：同一套派生口径，但**只读**——结果直接喂给
// 判定（经 policy.TagsForGroups 折成向量），不再写进 cfg.Subjects 里冒充配置。
func employeeIdentityBits(identity employeeIdentity) map[string]uint8 {
	if len(identity.Groups) > 0 {
		return cloneEmployeeGroups(identity.Groups)
	}
	return EmployeeGroupsForPolicy(identity.Policy)
}

// explicitEmployeePermission 取该角色在装配期的显式分配（大小写不敏感，与主体命名
// 的归一化口径一致）。第二个返回值报告"分配过"。
func (state *PermissionGate) explicitEmployeePermission(roleName string) (EmployeePermission, bool) {
	if state == nil {
		return EmployeePermission{}, false
	}
	roleName = strings.TrimSpace(roleName)
	if roleName == "" {
		return EmployeePermission{}, false
	}
	state.mu.RLock()
	defer state.mu.RUnlock()
	for subject, permission := range state.employeePermissions {
		if subject == toolspermission.Subject(EmployeeSubjectName(roleName)) {
			return permission, true
		}
		if strings.EqualFold(strings.TrimSpace(permission.RoleName), roleName) {
			return permission, true
		}
	}
	return EmployeePermission{}, false
}

// employeePermissionBits 取显式分配的格位（未分配 → ok=false）。
func employeePermissionBits(permission EmployeePermission) (map[string]uint8, bool) {
	groups := permission.Groups
	if len(groups) > 0 {
		return cloneEmployeeGroups(groups), true
	}
	derived := EmployeeGroupsForPolicy(permission.Policy)
	if derived == nil {
		return nil, false
	}
	return derived, true
}
