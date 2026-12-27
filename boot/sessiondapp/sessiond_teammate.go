package sessiondapp

// sessiond_teammate.go — subsession 的装配面（D3/D5/D21，wi-p2-sub）。
//
// 这个文件只做三件事，每一件都要求"用既有口径，不新造第二套"：
//
//  1. **解析**（resolveTeammateWiring）：`--spec` 与单体 flag 折成一份生效装配；
//     `--spec` 在时以它为准，且**显式告警**被忽略的单参数（不静默合并）。
//  2. **落进 ctx**（TeammateWiring.turnContext）：权限轴 = 既有
//     `toolreg.WithDelegatedExecution`（派工单：零审批卡 + mandate 沙箱档，与
//     `runRoleRound` 同一原语）；能力轴 = 既有 `Runtime.WithPluginAssembly`（就是
//     `toolreg.WithRolePlugins`）。顺序即语义：执行面先算完，插件面只在最后做减法
//     ——**插件永不放宽权限**。
//  3. **落进提示词**（TeammateWiring.systemPrompt）：技能目录段用
//     `assemble.TeammateSystemPrompt`（与角色回合同一个渲染函数），空集合时字节不变。
//
// 明确不做的事：不另造权限模型、不把提示词当权限、不在句柄上缓存"当前装配"
// （并发回合会被后写的那份覆盖）。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	policy "github.com/RedHuang-0622/seelex/backend/limit/policy"
	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// subsessionDepthEnv 是"这个进程已经是第几层 subsession"的环境变量。
//
// 为什么是环境变量：子进程由父宿主 spawn，环境天然被继承——不需要为了判嵌套而在
// 管道上再开一次往返，也不需要相信 argv 里的自称（自称可以不带）。跨进程的计数
// 因此与"谁 spawn 了谁"这条事实同源。
//
// **唯一累加点在 spawn 侧**（`subsession_spawn.go` 的 childEnv）：父剔除继承来的同名项
// 再显式写 `本进程层数+1`。本文件只**读**这一项，绝不写它——写在这里就是第二个累加点，
// 会让"子进程在启动前后对'我是第几层'有两个答案"（m0 文档 §5.3）。
//
// 也**禁止** `defer os.Unsetenv(subsessionDepthEnv)`（m0 文档 §5.4）：环境变量是进程私有的，
// 随进程消亡；父 unset 不影响任何已启动的子进程，只会在父下一次 spawn 时把层数算低
// ——那正是"绕过闸"的写法。清理责任在操作系统进程生命周期，不需要任何回落动作。
const subsessionDepthEnv = "SEELEX_SUBSESSION_DEPTH"

// subsessionDepthUnreadable 是"环境里有这一项、但读不懂"时**保守取用的层数**。
//
// 取 1（= 已是第 1 层）而不是 0：失效方向必须朝"少起进程"（fail-closed）。
// 旧实现"读不懂 = 0 = 顶层"等于手工把环境改成脏串就能绕过闸（m0 文档 §5.5.4）。
const subsessionDepthUnreadable = 1

// subsessionDepth 读当前进程的嵌套层数（没这一项 = 0 = 顶层）。
//
// **fail-closed**：非空但解析失败 / 为负 → 按 `subsessionDepthUnreadable`（>= 1）算，
// 由 `normalizeSessiond` 拒掉 subsession 启动。原值由 `subsessionDepthRaw` 带进错误文案
// ——拒了却说不清"你写的那个值是什么"，人只能靠猜。
func subsessionDepth() int {
	raw := subsessionDepthRaw()
	if raw == "" {
		return 0
	}
	depth, err := strconv.Atoi(raw)
	if err != nil || depth < 0 {
		return subsessionDepthUnreadable
	}
	return depth
}

// subsessionDepthRaw 是环境里那一项的原始值（未解析，仅去空白）。
func subsessionDepthRaw() string {
	return strings.TrimSpace(os.Getenv(subsessionDepthEnv))
}

// subsessionDepthNote 给拒绕文案补一句"为什么这个值被当成 >= 1 层"（干净值 = 空串）。
func subsessionDepthNote() string {
	raw := subsessionDepthRaw()
	value, err := strconv.Atoi(raw)
	if err != nil || raw == "" {
		return "（层数读不懂：按 >= 1 保守拒绝，失效方向不朝多起进程）"
	}
	if value < 0 {
		return "（层数是负数：按 >= 1 保守拒绝，失效方向不朝多起进程）"
	}
	return ""
}

// TeammateWiring 是一次 subsession 装配的**生效面**（解析完的、唯一的真相）。
type TeammateWiring struct {
	RoleName         string
	ToolsPolicy      string
	PermissionGroups map[string]uint8
	Plugins          []string
	// WorkerPlugin 是 Dot 派工 Worker 的生效插件名（spec.worker_plugin；空→default）。
	// 只有 --role=worker 的 spec 会带这一格；与 Plugins 单元素同源。
	WorkerPlugin string
	SystemPrompt string
	ModelPolicy  string
	Site         TeammateSite
	Execution    TeammateExecution
	Lease        TeammateLease
	// Task 是 spec 带下来的**这一轮正文**（阶段 4：派工方把活交到子进程手上）。
	// 零值 = 没有活可跑（子进程按既有口径等 host.deliver）。
	Task TeammateTask
	// ParentCap 是 spec 带下来的**父会话的权限档**（四模式 id：confirm / auto_high /
	// plan / full；空 = 不设上限：父是主会话 / Dot master 或旧 spec）。它与 ToolsPolicy
	// 同一条搬运链（派发方算 → 档案 → spec → 这里 → WithDelegatedExecution），
	// 本层不解读：封顶在 registry 的判定面（knobsFor）与留痕面各自应用。
	ParentCap string
	// Dot 是 spec 带下来的 **Dot master 身份**（v26 C-5）。零值 = 本进程不是
	// master；非零 = role=session 的 master 宿主（pinned 自我声明 + im_send
	// 路由身份的来源）。它与 Role/Plugins/SystemPrompt 共用同一份装配面。
	Dot DotIdentity
	// SpecHash 是 `--spec` 的 sha256（"读过的那一份"的唯一凭证，写进会话首事件）。
	SpecHash string
	// FromSpec 表示这份生效面来自 `--spec`（不是单体 flag）。
	FromSpec bool
	// IgnoredFlags 是"给了但因为 --spec 在而被忽略"的单参数（告警用，不静默合并）。
	IgnoredFlags []string
}

// IsZero 报告这份装配是否为空（非 teammate/master 的宿主没有装配面）。
func (w TeammateWiring) IsZero() bool {
	return w.RoleName == "" && w.ToolsPolicy == "" && len(w.Plugins) == 0 &&
		w.WorkerPlugin == "" && w.SpecHash == "" && w.SystemPrompt == ""
}

// isWorkerRoleAssembly 报告角色装配表是否为顶层 Worker 执行面（TeammateSpec +
// TeammateTurnFace，但顶层无父 RejectsParent）。角色差异只在装配表字段上读，
// 内核不比较角色名（AGENTS.md §8.5）。
func isWorkerRoleAssembly(table shared.RoleAssembly) bool {
	return table.TeammateSpec && table.TeammateTurnFace && table.RejectsParent
}

// IsMaster 报告这份装配是否为 Dot master 身份（role=session + spec.dot）。
func (w TeammateWiring) IsMaster() bool {
	return !w.Dot.IsZero()
}

// pluginAssembler 是"按会话装配插件"的最小依赖面（`*assemble.Runtime` 满足它）。
//
// 用接口而不是 `*assemble.Runtime`：TurnRunner 只需要这一个方法，装配面本身的
// 实现（工具可见性每轮从 ctx 现算）不该被"能不能造出一个完整 Runtime"绑住。
type pluginAssembler interface {
	WithPluginAssembly(ctx context.Context, plugins []string) context.Context
}

// turnContext 把"这一轮是谁的派工单"（权限轴）与"这一轮装哪些能力包"（能力轴）
// 放进 ctx。
//
// 与 `Runtime.runRoleRound` 的顺序逐字一致：先委派面（WithDelegatedExecution），再
// 装配（WithPluginAssembly）。顺序不是风格问题——`toolreg.Policy.Filter` 就是按这个
// 顺序收窄的（先执行面，最后才是插件面），反过来的话插件面就不再是"只做减法"。
//
// 权限轴现在带三格：角色名（诊断）、派工单的沙箱档（ToolsPolicy）、**父会话上限**
// （ParentCap）。第三格是判决面唯一会应用封顶的地方的输入——判定面在 registry 的
// knobsFor 那一层取 min(父档, 请求档)，本函数只搬运。
func (w TeammateWiring) turnContext(ctx context.Context, runtime pluginAssembler) context.Context {
	if w.IsZero() {
		return ctx
	}
	ctx = toolreg.WithDelegatedExecution(ctx, w.RoleName, w.ToolsPolicy, w.ParentCap)
	if runtime == nil {
		// 没有 Runtime 时**不猜**装配面：插件集合需要插件定义才能收窄，凭空
		// WithRolePlugins 会让"名字不存在"从显式失灵变成静默放宽。
		return ctx
	}
	return runtime.WithPluginAssembly(ctx, w.Plugins)
}

// systemPrompt 把装配集合的技能目录接到基座提示词末尾（空集合 = 字节逐字不变）。
func (w TeammateWiring) systemPrompt(registry *skill.Registry) string {
	return assemble.TeammateSystemPrompt(w.SystemPrompt, registry, w.Plugins)
}

// firstEventPayload 是写进会话**首个事件**的装配回执（D21）。
//
// 它只放**可核对的事实**：谁、什么档、装了什么、spec 的哈希、以及**这一轮按什么判**
// （无头放行留痕：mandate_sandbox，封顶之后的；父会话的权限档非空时另落 parent_cap）。
// 提示词正文与权限明细不进事件——首事件是给审计看的一条事实，不是 spec 的第二份副本。
//
// role/memberKind 由调用方给（subsession=teammate、session=dot master）：装配面
// 是同一份，身份栏按承载者落款。
func (w TeammateWiring) firstEventPayload(role, memberKind string) map[string]any {
	payload := map[string]any{
		"kind":          "assembly",
		"role":          role,
		"member_kind":   memberKind,
		"role_name":     w.RoleName,
		"tools_policy":  w.ToolsPolicy,
		"plugins":       append([]string(nil), w.Plugins...),
		"assembly_mode": assemblyMode(w.Plugins),
		"from_spec":     w.FromSpec,
		"at":            time.Now().UTC().Format(time.RFC3339),
	}
	if !w.IsMaster() {
		// 无头放行留痕：被委派执行面**零审批卡**，沙箱档取自派工单
		// （readonly → read_only，其余 → workspace_write）再按**父会话的权限档**封顶。
		// 这一格从判定层的同一份口径读（toolreg.DelegatedMandateAudit）——审计面与
		// 判定面不会说两个数，但不共用一个函数（裁决："解耦的东西不抽象成共用函数"）。
		//
		// **`approval_policy` 这一格已删**（2026-12-07 用户裁决："派出的工单下面审批
		// 挡位直接干掉不用，跟着权限档来"）：审批不再是一个独立旋钮，它是父档预设里
		// 的那一格，处置永远是"越权直接否决"（Judge 的 ask 由 delegatedDenyAsk 折成
		// deny）——留痕里再写一格 never/high/all 就是旧的两旋钮口径的残影。
		//
		// master（IsMaster）是 root 主体、没有派工单，它的审批与沙箱按宿主模式走；
		// 这一格对它不成立，故不写。
		payload["mandate_sandbox"] = toolreg.DelegatedMandateAudit(w.ToolsPolicy, w.ParentCap)
		if w.ParentCap != "" {
			// 父会话的权限档是这一轮的事实（谁把它封到这一档）：非空时才写，空
			//（不设上限）不写——避免给常规路径的留痕平白多一格。
			payload["parent_cap"] = w.ParentCap
		}
	}
	if w.SpecHash != "" {
		payload["spec_hash"] = w.SpecHash
	}
	if !w.Dot.IsZero() {
		payload["dot"] = map[string]any{"id": w.Dot.ID, "name": w.Dot.Name, "pinned": true}
	}
	if len(w.PermissionGroups) > 0 {
		groups := make(map[string]uint8, len(w.PermissionGroups))
		for name, bits := range w.PermissionGroups {
			groups[name] = bits
		}
		payload["permission_groups"] = groups
	}
	if w.Execution.SessionID != "" {
		payload["session_id"] = w.Execution.SessionID
	}
	if w.Execution.ParentUPID != "" {
		payload["parent_upid"] = w.Execution.ParentUPID
	}
	if w.Site.Worktree != "" {
		payload["site"] = map[string]any{"worktree": w.Site.Worktree, "retain_days": w.Site.RetainDays}
	}
	if !w.Lease.ExpiresAt.IsZero() {
		payload["lease"] = map[string]any{
			"upid": w.Lease.UPID, "epoch": w.Lease.Epoch,
			"expires_at": w.Lease.ExpiresAt.UTC().Format(time.RFC3339),
		}
	}
	return payload
}

// applyTeammateWiring 把装配面落到**本进程**上（不是 ctx）：
//
//	① 插件名必须在本进程定义过（未知名字显式拒绝，不静默当空集——静默当空集
//	   等于"装配没生效但开机成功"，最难查的一种失灵）；
//	② 清单规整（重复/超限显式拒绝，用 dto.NormalizePlugins 那一份口径）；
//	③ 技能目录段接进本会话的 system prompt（空集合时字节逐字不变）；
//	④ 有现场时绑定本进程默认项目根（子进程无法从宿主内存继承）；
//	⑤ 回显一行装配读数（人不用去猜 spec 里到底装了哪些插件）。
//
// 装配面按主体语义落款：master（IsMaster）与 teammate 共用①-⑤，只有回显的
// 主体名不同——那是一次回显读数，不是分支判据。
func (a *SessiondApp) applyTeammateWiring(assembly *SessionAssembly) error {
	plugins, err := normalizeTeammatePlugins(a.wiring.Plugins)
	if err != nil {
		return fmt.Errorf("boot: %s 插件清单非法: %w", wiringSubjectLabel(a.wiring), err)
	}
	for _, name := range plugins {
		if _, err := PluginByName(assembly.Plugins.All(), name); err != nil {
			return fmt.Errorf("boot: --plugin=%s 在本进程未定义（未定义名字显式拒绝，不静默当空集）：已装 %v",
				name, pluginNames(assembly.Plugins.All()))
		}
	}
	a.wiring.Plugins = plugins
	prompt := a.wiring.systemPrompt(assembly.Skills)
	if a.wiring.IsMaster() {
		// v30 S16：Dot 系统提示词 = 身份包（plugin.md）+ 自定义提示词 + 多项目
		// 派工路由地图。单一合成函数（composeDotStewardPrompt），宿主装配点调用。
		prompt = composeDotStewardPrompt(prompt, a.wiring.Dot)
	}
	if prompt != "" {
		// 提示词是会话级事实（不是每轮事实）：钉一次，回合内不再重算。钉住归
		// 提示词协调器所有（不再绕过它直写引擎槽）：默认合成不得覆盖角色/Dot 人设，
		// 否则回合起步的 ApplyActiveTaskSystemPromptFor 会把 identity 提示词写回去。
		if assembly.Application != nil {
			appassembly.ComponentsFor(assembly.Application).Conversation.Prompts.PinSessionSystemPrompt(a.opts.SessionID, prompt)
		} else {
			// 没有 Application 的测试替身：直接写引擎槽（无每回合默认合成可覆盖）。
			assembly.Engine.SetSystemPromptFor(a.opts.SessionID, prompt)
		}
	}
	if worktree := strings.TrimSpace(a.wiring.Site.Worktree); worktree != "" {
		if assembly.Runtime == nil {
			return errors.New("boot: 有现场但 Runtime 未装配，无法绑定项目根")
		}
		if err := assembly.Runtime.BindProjectRoot(worktree); err != nil {
			return fmt.Errorf("boot: %s 现场项目根绑定失败（%s）: %w", wiringSubjectLabel(a.wiring), worktree, err)
		}
	}
	_, _ = fmt.Fprintf(a.opts.Out,
		"%s 装配生效：role_name=%s tools=%s plugins=[%s] prompt_bytes=%d spec_hash=%s\n",
		wiringSubjectLabel(a.wiring), a.wiring.RoleName, a.wiring.ToolsPolicy,
		strings.Join(plugins, ","), len([]rune(prompt)), orDash(a.wiring.SpecHash))
	return nil
}

// wiringSubjectLabel 是装配回显的主体落款（master vs teammate；只进回显与错误文案）。
func wiringSubjectLabel(wiring TeammateWiring) string {
	if wiring.IsMaster() {
		return "dot master"
	}
	return "teammate"
}

// pluginNames 把已装插件折成一行（拒绝文案里要点名"这边有什么"）。
func pluginNames(installed []plugin.Plugin) []string {
	names := make([]string, 0, len(installed))
	for _, item := range installed {
		names = append(names, item.Name)
	}
	return names
}

// TeammateTurnRunner 是 subsession 回合的执行器：**每回合**把装配面放进 ctx。
//
// 为什么不把装配面缓存在引擎/句柄上：工具可见性每轮从 ctx 现算（`toolreg.Policy`
// 的口径），缓存会被并发回合里后写的那份覆盖——两个 teammate 同时跑时，谁先写
// 谁的那个面就"借"给了另一个（并发丢失更新的另一面）。
type TeammateTurnRunner struct {
	Inner   TurnRunner
	Wiring  TeammateWiring
	Runtime pluginAssembler
}

// RunTurn 跑一轮：ctx 上带权限轴（员工主体）与能力轴（本轮装配的插件集合）。
func (r *TeammateTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	if r == nil || r.Inner == nil {
		return errors.New("boot: teammate 回合缺少执行器")
	}
	if r.Wiring.IsZero() {
		return r.Inner.RunTurn(ctx, sessionID, turnID, input, emit)
	}
	return r.Inner.RunTurn(r.Wiring.turnContext(ctx, r.Runtime), sessionID, turnID, input, emit)
}

// MasterTurnRunner 是 Dot master 回合的执行器：**只带能力轴**（插件装配），
// 不带员工权限轴——master 是 root 主体（plan §3.2：工具面差异走装配表，不走
// 实现分支；root 的权限向量就是它的默认，不需要每回合再授一次）。
//
// DotID 非空时，本执行器把 `WithDotConversation` 注入回合 ctx（v30 D1）：Dot
// 对话里的 memory_* 判定链据此解析到 Dot 独占作用域（dots/<id>/dots_memory），
// 并结构性拒绝 project/global 记忆（backend/tool/memory/scope_dot.go 的唯一判定）。
type MasterTurnRunner struct {
	Inner   TurnRunner
	Plugins []string
	Runtime pluginAssembler
	DotID   string
}

// RunTurn 跑一轮：ctx 上带 Dot 对话标记（DotID 非空时）与能力轴（本轮装配的插件集合）。
//
// v30 M2 尾巴（同室多 Dot 人设切换）：记忆作用域跟随**本回合的人设**——宿主
// persona 层按棒切换时（TurnSpeaker 在 ctx），memory_* 落的是当前说话 Dot 的
// 独占记忆（dots/<speaker>/dots_memory），而不是宿主默认主体的。缺席时回到
// r.DotID（v26 语义逐字不变）。
// dotTurnContext 是 Dot 会话回合执行 ctx 的**唯一注入点**（AGENTS.md §8）：
// MasterTurnRunner（host.deliver 路径）与 UnitMethodConversationChat（GUI
// conversation.chat 路径）共用它，确保任何入口进入的 Dot 回合都携带：
//  1. toolmemory.WithDotConversation（memory_* / dot_task_board / dotchat 管辖权）
//  2. dto.WithSceneScope(RoleDot)（账号池走 RoleDot，未配回退 agent）
//  3. runtime.WithPluginAssembly（身份包插件能力面）
func dotTurnContext(ctx context.Context, dotID, sessionID string, runtime pluginAssembler, plugins []string) context.Context {
	dotID = strings.TrimSpace(dotID)
	if speaker := strings.TrimSpace(contracthub.TurnSpeakerFromContext(ctx)); speaker != "" {
		dotID = speaker
	}
	if dotID != "" {
		ctx = toolmemory.WithDotConversation(ctx, dotID)
		ctx = dto.WithSceneScope(ctx, dto.SceneScope{
			SceneID:  "dot:" + dotID,
			Role:     dto.RoleDot,
			BranchID: strings.TrimSpace(sessionID),
		})
		if contracthub.TurnDotContextFromContext(ctx) == nil && strings.TrimSpace(sessionID) != "" {
			ctx = contracthub.WithTurnDotContext(ctx, &contracthub.DotTurnContext{
				DotID:         dotID,
				ChatSessionID: strings.TrimSpace(sessionID),
			})
		}
	}
	if len(plugins) > 0 && runtime != nil {
		ctx = runtime.WithPluginAssembly(ctx, plugins)
	}
	return ctx
}

// roleTurnContext 是**非 host.deliver 回合**（Application 发起的续跑 / GUI 对话 /
// 定时触发）的角色装配面唯一入口：与 TeammateTurnRunner / MasterTurnRunner 写进
// 回合 ctx 的是同一份权限轴（WithDelegatedExecution）与能力轴（插件装配 / Dot 语境）。
// 漏掉它时，worker 的后台作业终态续跑会作为普通前台会话判定权限（开出审批卡）且
// 丢掉插件工具面，会话因 awaiting_approval 永远躲过 LRU。
func roleTurnContext(ctx context.Context, sessionID string, wiring TeammateWiring, runtime pluginAssembler, table shared.RoleAssembly) context.Context {
	if wiring.IsMaster() {
		var plugins []string
		if table.MasterTurnPluginsFromWiring {
			plugins = wiring.Plugins
		}
		return dotTurnContext(ctx, wiring.Dot.ID, sessionID, runtime, plugins)
	}
	if table.TeammateTurnFace && !wiring.IsZero() {
		return wiring.turnContext(ctx, runtime)
	}
	return ctx
}

// applicationTurnContext 把 roleTurnContext 绑到本进程的 wiring 与角色表上，交给
// Application 的 chatStream 入口；wiring 在 applyTeammateWiring 里才完成插件归一，
// 因此按调用时读取而不是装配时拷贝。
func (a *SessiondApp) applicationTurnContext(ctx context.Context, sessionID string, runtime pluginAssembler) context.Context {
	if a == nil {
		return ctx
	}
	return roleTurnContext(ctx, sessionID, a.wiring, runtime, a.roleTable())
}

func (r *MasterTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	if r == nil || r.Inner == nil {
		return errors.New("boot: dot master 回合缺少执行器")
	}
	ctx = dotTurnContext(ctx, r.DotID, sessionID, r.Runtime, r.Plugins)
	return r.Inner.RunTurn(ctx, sessionID, turnID, input, emit)
}

// assemblyMode 与团队域回执同一套字面量：空集 = inherit-host（不覆盖），非空 = replace。
func assemblyMode(plugins []string) string {
	if len(plugins) == 0 {
		return "inherit-host"
	}
	return "replace"
}

// resolveTeammateWiring 把参数折成生效装配，并在需要时**显式拒绝**。
//
// 拒绝口径（与规格 D3/D4/D5 一致）：
//   - 装配参数只对 `--role=subsession --kind=teammate` 有意义（session 走
//     normalizeSessiond 的既有拒绝）；
//   - `--spec` 在时以它为准；单体参数被忽略但**逐个列名告警**；
//   - `--tools-policy` 只接受 readonly/readwrite（`full` 不是可分配口径，
//     dto.ToolPolicyFull 属于"继承宿主"，不是这里能要的东西）；
//   - 插件清单走 `dto.NormalizePlugins`（重复/超限显式拒绝），上限取
//     `limits.plugins.per_teammate` 的出厂值；
//   - subsession **不得再嵌套**（本进程已是 subsession，或 spec 要求派生）。
func resolveTeammateWiring(opts SessiondOptions) (TeammateWiring, error) {
	var wiring TeammateWiring
	// 角色装配表按**原始** --role 查（缺省角色由 normalizeSessiond 之后才定）：
	// 角色缺席或未登记时与今天一样不认装配面，返回零值 wiring。
	table, ok := shared.RoleAssemblyFor(strings.TrimSpace(opts.Role))
	if !ok {
		return wiring, nil
	}
	// master 路径（v26 C-5；v30 D8 扩展到 --role=dot-session）：spec 带 dot 段 =
	// Dot master 宿主。身份包（role_name/plugins/system_prompt）与员工同机制
	// （plan §4：同一机制），差别只在：master 是 root 主体（不套员工权限轴）、
	// 宿主自我钉住（C-3）、不带 Task/Lease/Parent（那是 subsession 的派工语义）。
	if table.MasterSpec {
		if opts.SpecPath == "" {
			return wiring, nil
		}
		spec, hash, err := LoadTeammateSpec(opts.SpecPath)
		if err != nil {
			return wiring, err
		}
		if spec.Dot.IsZero() {
			return wiring, fmt.Errorf(
				"boot: --role=%s 的 --spec 只允许 Dot master 形态（spec.dot.id 必填；"+
					"员工装配请走 --role=subsession）：文件保留以便修正", opts.Role)
		}
		if strings.TrimSpace(spec.Execution.ParentUPID) != "" {
			return wiring, fmt.Errorf("boot: master spec 不得带 parent_upid（顶层会话没有父）")
		}
		if strings.TrimSpace(spec.Task.Input) != "" || spec.Task.TurnID != "" || spec.Task.BudgetMS != 0 {
			return wiring, fmt.Errorf("boot: master spec 不得带 task 段（master 等待 IM 驱动投递，不是一进程一活）")
		}
		if !spec.Lease.ExpiresAt.IsZero() || spec.Lease.UPID != "" || spec.Lease.Epoch != 0 {
			return wiring, fmt.Errorf("boot: master spec 不得带 lease 段（写权由 hub 在 register 时授予）")
		}
		wiring = wiringFromSpec(spec)
		wiring.SpecHash = hash
		wiring.FromSpec = true
		wiring.IgnoredFlags = listExplicitWiring(opts)
		if err := validateMasterWiring(&wiring); err != nil {
			return wiring, err
		}
		return wiring, nil
	}
	if !table.TeammateSpec {
		return wiring, nil
	}
	// resolve 发生在 normalize 之前：空 --kind 与 normalizeSessiond 的缺省一致
	// （subagent），否则顶层 Worker 的 --spec 会在缺省参数下被静默解析成零 wiring。
	kind := strings.TrimSpace(opts.Kind)
	if kind == "" {
		kind = SessiondKindSubagent
	}
	if kind != SessiondKindSubagent && kind != SessiondKindTeammate {
		return wiring, nil
	}
	// 嵌套闸门（跨进程）在 normalizeSessiond 里判——那里不分 kind，是唯一一处。
	//
	// 子会话**数**的上限（`SUBSESSION_LIMIT`）不在这里：那是"允许派生几个"的预算，
	// 只有 spawn 侧（hub 的 session.create / 父宿主的派生路径）手里才有计数事实；
	// 本包没有 spawn 路径，凭空在此处判一个数就是自造一份计数。本包能判、也判了的
	// 是"不许再嵌套"这一条（上面那句），它不依赖任何计数，只依赖"我在第几层"。

	explicit := listExplicitWiring(opts)
	if opts.SpecPath != "" {
		spec, hash, err := LoadTeammateSpec(opts.SpecPath)
		if err != nil {
			return wiring, err
		}
		wiring = wiringFromSpec(spec)
		wiring.SpecHash = hash
		wiring.FromSpec = true
		wiring.IgnoredFlags = explicit
		if isWorkerRoleAssembly(table) {
			// Worker 的插件选择以 worker_plugin 为权威（空/旧 spec → default）；
			// Agent Profile 的 plugins 不覆盖 Worker 选择，插件面收成单元素 [plugin]。
			effective := dto.EffectiveWorkerPlugin(wiring.WorkerPlugin)
			wiring.WorkerPlugin = effective
			wiring.Plugins = []string{effective}
		}
		if err := validateTeammateWiring(&wiring); err != nil {
			return wiring, err
		}
		return wiring, nil
	}

	wiring = TeammateWiring{
		RoleName:     strings.TrimSpace(opts.RoleName),
		ToolsPolicy:  opts.ToolsPolicy,
		Plugins:      opts.Plugins,
		SystemPrompt: opts.SystemPrompt,
		ModelPolicy:  opts.ModelPolicy,
		Execution: TeammateExecution{
			SessionID:  opts.SessionID,
			ParentUPID: opts.ParentUPID,
		},
	}
	groups, err := parsePermissionGroups(opts.PermissionGroups)
	if err != nil {
		return wiring, err
	}
	wiring.PermissionGroups = groups
	if opts.SystemPromptFile != "" {
		prompt, err := ReadSystemPromptFile(opts.SystemPromptFile)
		if err != nil {
			return wiring, err
		}
		wiring.SystemPrompt = prompt
	}
	if err := validateTeammateWiring(&wiring); err != nil {
		return wiring, err
	}
	return wiring, nil
}

// wiringFromSpec 把一份 spec 投影成生效装配（TeamMember 形状逐字段对应，不新造语义）。
func wiringFromSpec(spec TeammateSpec) TeammateWiring {
	wiring := TeammateWiring{
		RoleName:         strings.TrimSpace(spec.RoleName),
		ToolsPolicy:      strings.TrimSpace(spec.ToolsPolicy),
		PermissionGroups: spec.PermissionGroups,
		Plugins:          spec.Plugins,
		WorkerPlugin:     strings.TrimSpace(spec.WorkerPlugin),
		SystemPrompt:     spec.SystemPrompt,
		ModelPolicy:      spec.ModelPolicy,
		Site:             spec.Site,
		Execution: TeammateExecution{
			Surface:           strings.TrimSpace(spec.Execution.Surface),
			SessionID:         strings.TrimSpace(spec.Execution.SessionID),
			ParentUPID:        strings.TrimSpace(spec.Execution.ParentUPID),
			WorkItemID:        strings.TrimSpace(spec.Execution.WorkItemID),
			ParentWorkspaceID: strings.TrimSpace(spec.Execution.ParentWorkspaceID),
			MaxSubsessions:    spec.Execution.MaxSubsessions,
			// 正文落点必须**逐字**搬过来：它是收口时唯一会写的那个文件。漏了这一格，
			// spec 里有路径、生效装配里没有，子进程照旧只留 8KiB 预览——而所有既有用例
			// 都是绿的（它们看 Summary）。端到端用例 subsession_output_path_test.go 钉这一格。
			OutputPath: strings.TrimSpace(spec.Execution.OutputPath),
		},
		Lease: spec.Lease,
		Task: TeammateTask{
			TurnID: strings.TrimSpace(spec.Task.TurnID),
			// 正文**不裁空白**：它是这一轮的原文（前导空白在某些载荷里有意义，
			// 例如 diff 片段）；"有没有活"由调用方判。
			Input: spec.Task.Input,
			// 预算必须跟着走：漏了这一格，子进程就只会傻等父侧 ctx 到期（那意味着
			// "子未收口"的补终态，而不是子自己写下的"超预算"）。
			BudgetMS: spec.Task.BudgetMS,
		},
		Dot: DotIdentity{
			ID:             strings.TrimSpace(spec.Dot.ID),
			Name:           strings.TrimSpace(spec.Dot.Name),
			CustomPrompt:   strings.TrimSpace(spec.Dot.CustomPrompt),
			RoutingSummary: strings.TrimSpace(spec.Dot.RoutingSummary),
		},
		// 父会话上限（父子封顶）逐字搬过来；空 = 不设上限（旧 spec / 主会话父）。
		ParentCap: strings.TrimSpace(spec.Execution.ParentCap),
	}
	if wiring.Execution.ParentUPID == "" {
		wiring.Execution.ParentUPID = strings.TrimSpace(spec.Execution.ParentUPID)
	}
	return wiring
}

// validateMasterWiring 是 master 装配面的语义校验（与 validateTeammateWiring 的
// 差别只有主体语义：master 是 root，不设员工权限轴与工具档位——那两格在 master
// spec 里没有意义，给了也不读）。
func validateMasterWiring(wiring *TeammateWiring) error {
	if wiring.RoleName == "" {
		return fmt.Errorf("boot: master spec 缺少 role_name（用 Dot 展示名；提示词与称呼按它落地）")
	}
	plugins, err := normalizeTeammatePlugins(wiring.Plugins)
	if err != nil {
		return fmt.Errorf("boot: master spec 插件清单非法: %w", err)
	}
	wiring.Plugins = plugins
	return nil
}

// validateTeammateWiring 是装配面的全部语义校验（错误文案指出"哪一项、为什么不许"）。
func validateTeammateWiring(wiring *TeammateWiring) error {
	if wiring.RoleName == "" && strings.TrimSpace(wiring.Execution.Surface) != "hub" {
		return fmt.Errorf("boot: teammate 缺少角色名（--spec 的 role_name / 宿主默认角色名）：权限与提示词都按角色名落地")
	}
	// 工具策略闭集读 toolreg.NormalizeToolPolicy 那一份（不在这里另写一份判据：
	// session_spawn 的派发前校验与 delegatedSandboxFor 的归一读的都是它）。
	// teammate 的缺省是 readonly——派工单必须钉死一档，"继承宿主"（full）不是这里
	// 能要的东西。
	toolsPolicy, err := toolreg.NormalizeToolPolicy(wiring.ToolsPolicy)
	if err != nil {
		return fmt.Errorf("--tools-policy=%q 非法：teammate 只接受 readonly|readwrite（full 属于继承宿主，不是可分配口径）",
			wiring.ToolsPolicy)
	}
	if toolsPolicy == "" {
		toolsPolicy = ToolsPolicyReadOnly
	}
	wiring.ToolsPolicy = toolsPolicy
	groups, err := dto.NormalizePermissionGroups(wiring.PermissionGroups)
	if err != nil {
		return fmt.Errorf("--permission-group 非法: %w", err)
	}
	wiring.PermissionGroups = groups
	plugins, err := normalizeTeammatePlugins(wiring.Plugins)
	if err != nil {
		return fmt.Errorf("插件清单非法: %w", err)
	}
	wiring.Plugins = plugins
	if wiring.Execution.MaxSubsessions != 0 {
		return fmt.Errorf(
			"boot: subsession 不得再嵌套：spec 的 execution.max_subsessions=%d（单层分工是这套模型的边界，不是缺省值）",
			wiring.Execution.MaxSubsessions)
	}
	if wiring.Site.Worktree != "" && !filepath.IsAbs(wiring.Site.Worktree) {
		return fmt.Errorf("boot: spec 的 site.worktree=%q 必须是绝对路径（相对路径会随 CWD 漂）", wiring.Site.Worktree)
	}
	return nil
}

// normalizeTeammatePlugins 规整插件清单（去空白/重复拒绝/超限拒绝），上限取出厂值。
//
// 单独一层是为了让"插件清单的规整只有一套"：`dto.NormalizePlugins` 是写入侧与
// 编排侧共用的那一份，这里只补上"本进程的档位上限"。
func normalizeTeammatePlugins(names []string) ([]string, error) {
	return dto.NormalizePlugins(names, limit.DefaultPluginsPerTeammate)
}

// parsePermissionGroups 把 `<group>:<rwx>` 的重复参数折成"路由组 → 位"的格子。
//
// 位的编码不在这里另立一份：`policy.BitRead/BitWrite/BitExec` 才是唯一的位定义
// （dto.NormalizePermissionGroups 之后仍用同一份）。
func parsePermissionGroups(raw []string) (map[string]uint8, error) {
	if len(raw) == 0 {
		return map[string]uint8{}, nil
	}
	groups := make(map[string]uint8, len(raw))
	for _, item := range raw {
		if err := validatePermissionGroup(item); err != nil {
			return nil, err
		}
		name, bits, _ := strings.Cut(strings.TrimSpace(item), ":")
		var value uint8
		for _, b := range bits {
			switch b {
			case 'r':
				value |= policy.BitRead
			case 'w':
				value |= policy.BitWrite
			case 'x':
				value |= policy.BitExecute
			}
		}
		if existing, ok := groups[name]; ok {
			value |= existing
		}
		groups[name] = value
	}
	return groups, nil
}

// listExplicitWiring 列出"人显式给了哪些单体装配参数"（用于 --spec 并存时的告警）。
func listExplicitWiring(opts SessiondOptions) []string {
	var given []string
	if len(opts.Plugins) > 0 {
		given = append(given, "--plugin")
	}
	if opts.SystemPromptFile != "" {
		given = append(given, "--system-prompt-file")
	}
	if opts.SystemPrompt != "" {
		given = append(given, "--system-prompt")
	}
	if len(opts.PermissionGroups) > 0 {
		given = append(given, "--permission-group")
	}
	if opts.ModelPolicy != "" {
		given = append(given, "--model-policy")
	}
	if opts.ToolsPolicy != "" {
		given = append(given, "--tools-policy")
	}
	return given
}
