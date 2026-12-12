package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	limitapproval "github.com/RedHuang-0622/seelex/backend/limit/approval"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/startup"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// sessiond 的档位常量。取值与实施规格 §1 D2/D3 一致，不接受其它拼写。
//
// 角色词表与角色装配表都在 boot/shared（RoleAssembly）：内核不导出角色常量，
// 也不按角色分支——层差异只出现在装配表与读表字段的调用点（AGENTS.md §8.5）。
const (
	SessiondKindSubagent = shared.SessiondKindSubagent
	SessiondKindTeammate = shared.SessiondKindTeammate

	ToolsPolicyReadOnly  = shared.ToolsPolicyReadOnly
	ToolsPolicyReadWrite = shared.ToolsPolicyReadWrite
)

// SessiondOptions 是 seelex-sessiond 一次装配的全部输入。
//
// 逐项对应既有 TeamMember 字段（contract/dto/agentteam.go），不新造语义：
// Plugins→TeamMember.Plugins、SystemPrompt(File)→SystemPrompt、ToolsPolicy→ToolsPolicy、
// PermissionGroups→PermissionGroups、ModelPolicy→ModelPolicy，SpecPath 是以上全部的
// 打包形式。校验放在这里而不是 infra/（infra 只解析，见 infra-binaries-and-entries §2）。
type SessiondOptions struct {
	Version    string // internal/buildinfo.Version（ldflags 注入）
	Role       string // session|subsession，缺省 session
	ParentUPID string // subsession 必填
	// Parents 是下级会话的溯源（上级会话 ID，升序去重）。hub 按档案拉起下级时随
	// `--parents` 带入；宿主首次启动把它写进自己的档案（B5）。顶层会话为空。
	Parents          []string
	Kind             string // subagent（兼容旧值 teammate 一版，内部归一为 subagent + bound）
	Persistence      string // ephemeral|bound（缺省 ephemeral；旧 --kind=teammate 归一为 bound）
	RoleName         string // subagent 角色名（权限与提示词都按它落地；spec 里有则以 spec 为准）
	Plugins          []string
	SystemPromptFile string
	SystemPrompt     string // 仅调试
	ToolsPolicy      string
	PermissionGroups []string // <group>:<rwx>，可重复
	ModelPolicy      string
	SpecPath         string

	// 运行时输入（P2 起宿主真的需要它们）：
	//   StorePath —— 数据根下的 sessions 目录（与主程序 `-store` 同口径）；
	//   SessionID —— 本进程承载的会话（一会话一进程）；
	//   PipePath  —— 板的管道（空则用默认管道）；
	//   StateDir  —— install_id 的派生根（必须与 hub 同一个）。
	//   StartedAt —— 进程启动时刻（冷启动读数的起点，由入口给）。
	StorePath   string
	SessionID   string
	WorkspaceID string
	PipePath    string
	StateDir    string
	StartedAt   time.Time

	// IdleSuspend 是**空闲休眠**的阈值（D27：空闲只休眠、永不主动退出，见
	// sessiond_idle.go）。语义只有一条：`> 0` 才起休眠判据。
	//
	// 零值 = 关闭：程序化装配（测试、子会话）默认不带定时器；入口
	// `infra/sessiond/main.go` 把 `--idle-suspend` 的缺省值（30m）解析后传进来。
	IdleSuspend time.Duration

	// ExtraToolRegistrars 由入口组合根（infra/sessiond 等）按二进制形态注入角色专属工具面，
	// 避免共享内核包级 import 仅单侧使用的工具包（如 computer / websearch / schedule / agentprofile）。
	ExtraToolRegistrars []func(runtime *assemble.Runtime, storePath string, table shared.RoleAssembly)
	// DotMasterHook 与 DotDigestRefresher 由 boot/dotsessiondapp 注入 Dot 专属能力面，
	// 避免非 dot 入口（infra/sessiond）链接 store/dot、store/chatsession 与 backend/tool/dotchat（M6）。
	DotMasterHook      DotMasterHook
	DotDigestRefresher DotDigestRefresher
	// DotChildSessionPortFactory 只服务 dot-session 角色（B7）：下级会话端口实现是
	// 派工账本，由 boot/dotsessiondapp 建；其它角色不读它。
	DotChildSessionPortFactory DotChildSessionPortFactory

	Out    io.Writer // 装配回显（stdout）
	ErrOut io.Writer // 警告（stderr）
}

// SessiondApp 是一次 sessiond 装配的产物。
//
// P0 只做参数校验与装配回显：宿主主循环（register/append/deliver）随 P2
// （wi-p2-host）、subsession 装配生效随 P2（wi-p2-sub）交付。
type SessiondApp struct {
	opts SessiondOptions

	// wiring 是 subsession 的装配生效面（session 宿主为零值）。它在 RunSessiond
	// 里就定下来，而不是 Serve 里现读：`--spec` 必须**尽早**读完即删。
	wiring TeammateWiring

	// role 是本进程的角色装配表（boot/shared 的事实源）：内核只读字段，不读角色名。
	// 它在 RunSessiond 里定稿，之后只读。
	role shared.RoleAssembly

	assembly *SessionAssembly
	host     *SessiondHost

	shutdownOnce sync.Once
	shutdownErr  error
}

// RunSessiond 校验并装配一个会话宿主。
func RunSessiond(opts SessiondOptions) (*SessiondApp, error) {
	// 先记下"人显式给了哪些装配参数"：填缺省值之后 ToolsPolicy 之类的恒非空，
	// 用它判断 --spec 是否与单参数并存就会永远为真。
	given := listExplicitWiring(opts)
	// `--spec` 先读（读完即删）：它可能带来 --parent-upid / --session-id / 角色名，
	// 合并进 opts 之后才做那一次统一校验（校验只有一处，不按来源分叉）。
	wiring, err := resolveTeammateWiring(opts)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(wiring.Execution.ParentWorkspaceID) == "" && strings.TrimSpace(opts.WorkspaceID) != "" {
		wiring.Execution.ParentWorkspaceID = strings.TrimSpace(opts.WorkspaceID)
	}
	normalized, err := normalizeSessiond(mergeTeammateWiring(opts, wiring))
	if err != nil {
		return nil, err
	}
	table, ok := shared.RoleAssemblyFor(normalized.Role)
	if !ok {
		return nil, fmt.Errorf("--role=%q 未登记角色装配表（已登记：%s）",
			normalized.Role, strings.Join(shared.RoleAssemblyRoles(), "|"))
	}
	// 数据根装配：绝对化一次 + 启动首行回显 + 与 hub 记录的根比对。
	// 不一致直接拒绝（点名两个根），避免"从不同目录启动落到不同数据根"。
	if strings.TrimSpace(normalized.StorePath) != "" {
		storeRoot, err := startup.ResolveSessionStorageRoot(normalized.StorePath)
		if err != nil {
			return nil, fmt.Errorf("boot: sessiond 的 -store 解析失败：%w", err)
		}
		normalized.StorePath = storeRoot.StorePath
		_, _ = fmt.Fprintf(normalized.Out, "session storage root=%s\n", storeRoot.StorePath)
		for _, line := range storeRoot.Warnings() {
			_, _ = fmt.Fprintln(normalized.Out, line)
		}
		if err := startup.CheckSessionRootMarker(normalized.StateDir, storeRoot, "sessiond"); err != nil {
			return nil, err
		}
	}
	normalized.warn(given)
	return &SessiondApp{opts: normalized, wiring: wiring, role: table}, nil
}

// mergeTeammateWiring 把 spec 带下来的事实补进参数（**只补空**：单体 flag 的出现
// 已经由 resolveTeammateWiring 记成"被忽略"，这里不做第二套优先级）。
//
// RoleName 只对 subsession 合并：master 的 role_name 是 Dot 展示名（回显走 spec
// 那一份），合并进 opts 会被 normalizeSessiond 的 session 旗标检查误拒。
func mergeTeammateWiring(opts SessiondOptions, wiring TeammateWiring) SessiondOptions {
	if !wiring.FromSpec {
		return opts
	}
	if strings.TrimSpace(opts.ParentUPID) == "" {
		opts.ParentUPID = wiring.Execution.ParentUPID
	}
	if strings.TrimSpace(opts.SessionID) == "" {
		opts.SessionID = wiring.Execution.SessionID
	}
	if strings.TrimSpace(opts.RoleName) == "" && !wiring.IsMaster() {
		opts.RoleName = wiring.RoleName
	}
	return opts
}

// roleTable 返回本进程的角色装配表。
//
// 生产路径在 RunSessiond 里定稿（字段已填，之后只读）；裸构造（NewBareSessiondApp
// 与用例里的结构体字面量）没有那一步，这里按 opts.Role 现查一次——查不到就是零值表
// （所有面都不装），与"角色未登记"时的既有行为一致。
func (a *SessiondApp) roleTable() shared.RoleAssembly {
	if a == nil {
		return shared.RoleAssembly{}
	}
	if a.role.Role != "" {
		return a.role
	}
	table, _ := shared.RoleAssemblyFor(strings.TrimSpace(a.opts.Role))
	return table
}

// subsessionIdentity 返回本进程的子会话身份（非 subsession = nil）。
//
// 四格全部取自**本进程自己的 argv/spec**，没有一格是从别处猜的：`sub_id` = 本进程
// 承载的会话 ID（父宿主 spawned 时报的就是它）、`parent_upid` = 父宿主注册后的完整
// UPID、`role` / `kind` = 本进程的装配口径。`work_item_id` 不在子进程手上——那是
// 父宿主派活时的事实，hub 侧按"身份只并、非空才覆盖"（mergeSubsessionIdentity）
// 保留父宿主报过的那一格，这里留空才是对的（编一个就是第二份事实）。
//
// `epoch` 同样留空：它由 hub 在 register 里分配，本进程在 register 那一刻还不知道
// （hub 侧的投影取 lease.Epoch，不看这一格）。
func (a *SessiondApp) subsessionIdentity() *contracthub.SubsessionIdentity {
	if a == nil || !a.roleTable().SubsessionIdentity {
		return nil
	}
	identity := contracthub.SubsessionIdentity{
		SubID:      strings.TrimSpace(a.opts.SessionID),
		Role:       strings.TrimSpace(a.opts.RoleName),
		Kind:       strings.TrimSpace(a.opts.Kind),
		ParentUPID: strings.TrimSpace(a.opts.ParentUPID),
	}
	if identity.SubID == "" || identity.ParentUPID == "" {
		// 缺一格就不报：hub 会拒绝一个"parent 块缺 sub_id / parent_upid 不是 UPID.Key()"
		// 的注册，而那时工具步与回合已经跑起来了——宁可注册成普通宿主（少一格归属），
		// 也不要把启动变成"因为身份拼不出来而连不上板"。
		return nil
	}
	if _, err := contracthub.ParseKey(identity.ParentUPID); err != nil {
		// 形状不对同样不报（与上一条同一个取向），但**要说一声**：这一格是本进程从
		// argv/spec 抄下来的，抄错了必须看得见，否则"进度归不到父会话"会静默复发。
		_, _ = fmt.Fprintf(a.opts.ErrOut,
			"[sessiond] --parent-upid=%q 不是 UPID.Key() 形态（`<sid>|e<epoch>|p<pid>|<started_at>` "+
				"四段，见 contract/hub/identity.go 的 UPID.Key()）：register 不带 parent 块，"+
				"本进程的进度帧会归不到父会话名下\n", identity.ParentUPID)
		return nil
	}
	return &identity
}

// Serve 是宿主主循环：装配一个会话 → 连板注册 → 收 host.deliver 跑回合。
//
// 无窗口：这里不起任何前端（`boot.Run` 的 TUI/GUI 装配不参与）。
//
// 生命周期（D27）：本进程**没有"空闲就退出"这条路**。空闲超过 `--idle-suspend`
// 只休眠（释放会话驻留、进程与连接保持、在册表不失效），唤醒靠下一次投递；
// 关机只由**他人**发起（hub 的 host.drain / host.kill / board.shutdown，或
// subsession 的 parent-watch）。本函数返回的每一种情形都来自那些外部事实
// （见 sessiond_host.go 的 handleInbound 与 client.Done），没有一种是"我自己想走了"。
func (a *SessiondApp) Serve() error {
	a.echo()
	// 这里**曾经**有一次 `os.Setenv(SEELEX_SUBSESSION_DEPTH, 本进程层数+1)`：
	// 跨进程之后它会与 spawn 侧双加（父 1 → 子继承 1 → 子 Serve 又写 2），
	// 于是同一进程在启动前后对"我是第几层"有两个答案（m0 文档 §5.3）。
	// 层数的唯一累加点在 spawn 侧（subsession_spawn.go 的 childEnv），本进程只读不写。
	if strings.TrimSpace(a.opts.SessionID) == "" {
		return errors.New("boot: 宿主缺少 --session-id（一会话一进程：必须指名承载哪个会话）")
	}
	if strings.TrimSpace(a.opts.StorePath) == "" {
		return errors.New("boot: 宿主缺少 -store（数据根）：不落盘的宿主等于把会话做成一次性的")
	}
	scope := storesession.SessionScope(a.opts.SessionID)
	if a.roleTable().SubsessionScope {
		scope = storesession.SubsessionScope(
			a.opts.SessionID,
			strings.TrimSpace(a.opts.Persistence) == string(workunit.PersistenceEphemeral),
		)
	}
	// 下级会话作业端口（B6-2）：只有"能派发下级的角色"才装端口与工具面。
	// 端口先建、后绑：hub 客户端要等 host.register 之后才有；拓扑表要等 store 打开。
	// B7：dot-session 的端口实现是派工账本（组合根工厂注入），不是 hub 图索引适配器。
	var childHub *childSessionHub
	var childMilestones *childMilestonesHub
	var dotChildren toolreg.ChildSessions
	var ports childSessionPorts
	if a.roleTable().RegisterChildSessionTools {
		if a.roleTable().StewardToolWhitelist {
			if a.opts.DotChildSessionPortFactory == nil {
				return errors.New("boot: dot-session 角色缺下级会话端口工厂（组合根未注入 DotChildSessionPortFactory）")
			}
			built, buildErr := a.opts.DotChildSessionPortFactory(DotChildSessionPortInput{
				DotID:       strings.TrimSpace(a.wiring.Dot.ID),
				SessionID:   a.opts.SessionID,
				WorkspaceID: strings.TrimSpace(a.opts.WorkspaceID),
				PipePath:    a.opts.PipePath,
				StateDir:    a.opts.StateDir,
				DataRoot:    filepath.Dir(a.opts.StorePath),
			})
			if buildErr != nil {
				return buildErr
			}
			dotChildren = built.Children
			ports = childSessionPorts{
				Children:      built.Children,
				Milestones:    built.Milestones,
				RegisterTools: true,
			}
		} else {
			childHub = newChildSessionHub(a.opts.SessionID)
			childHub.SetWarn(a.warnLine)
			childMilestones = newChildMilestonesHub(childHub)
			ports = childSessionPorts{
				Children:      childHub,
				Milestones:    childMilestones,
				RegisterTools: true,
			}
		}
	}
	assembly, err := runSessionAssemblyWithScope(
		a.opts.StorePath,
		a.opts.SessionID,
		a.wiring.Execution.ParentWorkspaceID,
		scope,
		a.roleTable(),
		a.opts.DotDigestRefresher,
		ports,
		a.opts.ExtraToolRegistrars...,
	)
	if err != nil {
		return err
	}
	a.assembly = assembly
	// 下级会话端口连接到本会话自己的拓扑表（项目作用域 + 会话 ID）：里程碑读写只落
	// 这一张表。store 未打开时保持未绑定——端口方法随后显式回错，不静默冒充空表。
	if childHub != nil && assembly.Store != nil && assembly.Store.Stores != nil &&
		assembly.Store.Stores.Layout != nil {
		childHub.BindTopology(
			sessiontopology.New(assembly.Store.Stores.Layout, nil),
			sessionProjectID(assembly),
			a.opts.SessionID,
		)
	}
	// 下级会话首次启动：把启动参数里的溯源与启动信息写进自己的档案（B5/E4）。
	// 写在本进程第一条记录开跑之前——hub 重启后重建图索引时这一侧已经落盘。
	a.writeLaunchProvenance()
	dataRoot := filepath.Dir(a.opts.StorePath)

	// 阶段 4 子侧（wi-m4-child-write）：**本进程自己那条记录**（一文件一写者，
	// 父只读）。用的是装配刚打开的那一份会话存储（`assembly.WorkUnits`），
	// 不另开一份。坐标/身份不全 = nil = 不写（并留一行原因，见 attachSubsessionRecord）。
	record := a.attachSubsessionRecord(assembly)
	// 开跑前先写一条：Status=running + 身份栏。放在注册**之前**——子进程若崩在
	// register 或第一个回合里，盘上那条 running 就是"它来过"的唯一事实（父侧按
	// §2.4 的判据补终态；不写的话父那边只能看到 ErrNotFound）。
	record.begin()

	// 子进程委派（wi-m1-spawn）：M2 起跨进程派生是**强制产品路径**，没有同进程回退；
	// 旧的 `SEELEX_SUBSESSION_PROCESS=0` 产品开关已退役（`subsessionProcessEnabled` 已随之删除）。
	// 这个开关只管**装配**（装不装 spawner）；真正的委派发生在 backend/engine/assemble，
	// 它只看"端口有没有装上"——所以这里返回 nil 就等于全局回退进程内原路。
	// 装不装**不按 role 分叉**：spawn 侧已经把开关从子进程环境里剔除（见 childEnv），
	// 所以 subsession 进程拿不到这一项。role 在这里的用途只有一件——告诉 spawner
	// "本进程自己算不算一层"（SelfIsSubsession）：它决定子进程拿到的祖先层数
	// （顶层 → 0、subsession → 1），并在 subsession 里让派生**早拒**
	// （wi-m1d-depth：早拒与环境闸并存，不是替代）。
	spawner := a.attachSubsessionSpawner(subsessionPortOf(assembly), subsessionLedgerOf(assembly))

	// subsession 的装配面在这里**真的生效**（wi-p2-sub）：插件必须在本进程
	// 定义过（未知名字显式拒绝，不静默当空集），技能目录接进会话提示词，
	// 每回合的权限轴与能力轴由 TeammateTurnRunner 按构造放进 ctx。
	turn := TurnRunner(hostTurnRunner(assembly))
	var firstEvent map[string]any
	if a.roleTable().TeammateTurnFace && !a.wiring.IsZero() {
		if err := a.applyTeammateWiring(assembly); err != nil {
			record.finish(err)
			_ = a.Shutdown()
			return err
		}
		turn = &TeammateTurnRunner{
			Inner:   hostTurnRunner(assembly),
			Wiring:  a.wiring,
			Runtime: assembly.Runtime,
		}
		firstEvent = a.wiring.firstEventPayload(a.opts.Role, SessiondKindTeammate)
	}
	// Dot master 装配面（v26 C-5）：身份包与员工同机制（applyTeammateWiring 一份），
	// 差异只在回合执行器——master 是 root 主体，只带能力轴（MasterTurnRunner）。
	// v30 D8：--role=dot-session 纯管家进程的工具面由 applyDotStewardToolWhitelist
	// 物理拔手决定；身份包（如 software-engineering）只提供系统提示词人设，不得再经
	// WithPluginAssembly 按工程插件 include 列表相交（否则会把 dot_* / memory_* 全部剪掉）。
	var dotTurnPlugins []string
	if a.wiring.IsMaster() {
		if err := a.applyTeammateWiring(assembly); err != nil {
			record.finish(err)
			_ = a.Shutdown()
			return err
		}
		if a.roleTable().MasterTurnPluginsFromWiring {
			dotTurnPlugins = append([]string(nil), a.wiring.Plugins...)
		}
		turn = &MasterTurnRunner{
			Inner:   hostTurnRunner(assembly),
			Plugins: dotTurnPlugins,
			Runtime: assembly.Runtime,
			// v30 D1：Dot 回合带 Dot 对话记忆作用域（memory_* 落 dots/<id>/dots_memory）。
			DotID: a.wiring.Dot.ID,
		}
		firstEvent = a.wiring.firstEventPayload(a.opts.Role, "dot")
		// M6：Dot 专属工具面与回合装饰层（人设切换 + 静默归并）由 boot/dotsessiondapp 经
		// DotMasterHook 注入，避免非 dot 入口链接 store/dot / store/chatsession / backend/tool/dotchat。
		if a.opts.DotMasterHook != nil {
			turn = a.opts.DotMasterHook(DotMasterContext{
				Assembly:  assembly,
				Turn:      turn,
				DataRoot:  dataRoot,
				SessionID: a.opts.SessionID,
				PipePath:  a.opts.PipePath,
				StateDir:  a.opts.StateDir,
				Dot:       a.wiring.Dot,
				OwnerBase: a.wiring.systemPrompt(assembly.Skills),
				Out:       a.opts.Out,
				ErrOut:    a.opts.ErrOut,
				// B7：派工账本端口随装配面交给纯管家组合根，由它注册同一套作业工具。
				ChildSessions: dotChildren,
			})
		}
		if a.roleTable().StewardToolWhitelist {
			ApplyDotStewardToolWhitelist(assembly, a.opts.Out)
		}
	}
	// 身份轴（wi-m2-progress-producer）：subsession 的每个回合都要能被板上看到
	// "这一步在干什么"。标记打在**执行器最外层**，覆盖 teammate 与裸装配两种
	// 子会话（判据 2 要的是子进程自己的工具步，与装没装员工装配面无关）。
	// 非 subsession 的宿主不装：本进程不承载子会话，工具步不属于任何子进程。
	if a.roleTable().SubsessionScene {
		turn = &subsessionSceneTurnRunner{Inner: turn}
	}
	// 记录装饰层包在**最外层**：每回合的产出与结论落进"本进程那条记录"
	// （身份栏不在这里、也不在这之后被改写——见 sessiond_record.go 的纪律 3）。
	turn = record.wrapTurn(turn)

	var hostFacts HostFactWriter
	if assembly.Store != nil && assembly.Store.Router != nil {
		hostFacts = assembly.NewHostFactWriter(a.opts.SessionID)
	}
	var liveHost *SessiondHost
	workspaceAudit := func(ctx context.Context, event contracthub.HostEvent) (uint64, error) {
		if liveHost == nil {
			return 0, errors.New("sessiond workspace audit sink is not bound")
		}
		return liveHost.emitFact(event.Kind, event.Payload)
	}
	publishPromptDelta := func(streamID, text string) {
		if liveHost == nil || text == "" {
			return
		}
		_ = liveHost.publishLive("prompt.optimize.delta", map[string]any{
			"stream_id": streamID,
			"text":      text,
		}, 0)
	}
	host, err := RunHost(HostOptions{
		PipePath: a.opts.PipePath, StateDir: a.opts.StateDir,
		SessionID: a.opts.SessionID, DataRoot: dataRoot,
		ProjectID: sessionProjectID(assembly),
		// v26 C-3：Dot master 宿主自我钉住（不进 LRU 候选）。身份来自 spec.dot
		// ——launcher 写下的那一份，宿主只是把它翻译成 register 的 pinned 位。
		Pinned: a.wiring.IsMaster(),
		Turn:   turn,
		ResolveImages: func(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error) {
			if assembly.Runtime == nil || assembly.Runtime.ComposerMedia() == nil {
				return nil, errors.New("会话媒体面未装配")
			}
			return assembly.Runtime.ComposerMedia().EnsureUserImages(ctx, sessionID, refs)
		},
		FirstEvent: firstEvent,
		Inflight:   FileInflightStore{DataRoot: dataRoot},
		Persist: func(event contracthub.HostEvent) (uint64, error) {
			if assembly.Store == nil || assembly.Store.Router == nil {
				return 0, errors.New("sessiond durable event sink is not assembled")
			}
			return hostFacts.Append(event)
		},
		ResolveApproval: func(decisionID, optionID string) error {
			if assembly.Approval == nil {
				return errors.New("approval broker is unavailable")
			}
			return assembly.Approval.Resolve(decisionID, limitapproval.ApprovalDecision{OptionID: optionID})
		},
		StartedAt: a.opts.StartedAt,
		Out:       a.opts.Out,
		ErrOut:    a.opts.ErrOut,
		// 急停的应用半段（2026-12-03）：队列两阶段与暂停位只允许一份实现，
		// 在 application 的 StopTurnFor；宿主只保证"先停位、再打断本轮"的顺序。
		StopTurn: func(sessionID string, clearQueue bool) bool {
			if assembly == nil || assembly.Application == nil {
				return false
			}
			return assembly.Application.StopTurnFor(sessionID, "", clearQueue)
		},
		// 单元方法注册表（W4）：板 → 宿主的读面落在这里——**执行体在 sessiond**，
		// 用的是本进程刚打开的那一份 store（`assembly.Store`），不新开数据根。
		// 板侧因此不再持有读面的 store 句柄（见 boot/hub.go 的 Reads 注释）。
		Invocations: applyRoleInvokeTable(mergeInvokeHandlers(
			sessionReadInvocationsOf(assembly, a.opts.StorePath),
			SessionGoalInvocations(assembly),
			SessionSubagentDetailInvocations(assembly),
			SessionP1Invocations(assembly),
			SessionP1BInvocations(assembly),
			SessionP2InvocationsWithStream(assembly, a.wiring.Dot.ID, dotTurnPlugins, publishPromptDelta),
			SessionP3Invocations(assembly),
			SessionP4Invocations(assembly, workspaceAudit),
			SessionP5Invocations(assembly),
			SessionP6Invocations(assembly),
			SessionSettingsInvocations(assembly),
		), a.roleTable()),
		// 子进程身份（wi-m2-progress-producer）：子会话进程在 register 时带 `parent` 块，
		// hub 才认得出"这条连接是我父会话派出来的那一个"。不带，本进程推进去的每一帧
		// 进度都会被当成"给一个不存在的摘要"丢弃（板上 0 帧的第二个原因）。
		// 非 subsession 的宿主不填：顶层会话没有父，凭空造一个 parent 只会污染归属链。
		Subsession: a.subsessionIdentity(),
		// 心跳里的 busy 快照：后台作业在跑就声明 background_jobs（D14）。
		// 它是**兜底**而不是主路：作业的起/止走 job.started / job.finished 事件
		// （3 秒的短作业等不到 10s 一次的心跳，wi-p4-busy-durable）。
		BusyReasons: func() []string {
			if assembly.Runtime != nil && assembly.Runtime.AsyncPendingFor(a.opts.SessionID) > 0 {
				return []string{string(contracthub.BusyReasonBackgroundJobs)}
			}
			return nil
		},
		// 每回合开始对账一次下级会话名册（plan §5.3）：作业表补齐缺的下级行。
		// 只读发现；失败只记一行，不影响这一轮。
		BeforeTurn: func(ctx context.Context) {
			if childHub == nil || assembly.Runtime == nil {
				return
			}
			if err := assembly.Runtime.ReconcileChildSessions(ctx); err != nil {
				a.warnLine("[sessiond] 回合开始对账下级会话失败：" + err.Error() + "\n")
			}
		},
		// 注册后接线作业上报口：作业起/止立刻变成板上的 busy 事实（先落盘，再推），
		// 并把"注册前就在跑的作业"补报一遍（宿主重连时板子不会漏掉它们）。
		AfterRegister: func(host *SessiondHost) error {
			liveHost = host
			// 下级会话端口连上 hub：host.register 之后连接才是可用的请求通道
			// （register 本身就是经它发的）。未注册成功的进程不会走到这里。
			if childHub != nil {
				childHub.BindHub(host.HostConnection())
			}
			if err := a.wireJobReporter(host, assembly); err != nil {
				return err
			}
			// 子进程进度上报点（wi-m2-progress-emit）：装配面已经注入了工具活动回调
			// （RunSessionAssembly），这里把帧的去处（宿主上报口）接上——没有这一行，
			// 回调产出的帧只会被丢掉并记一行"未接上报口"。
			a.wireSubsessionProgress(host, assembly)
			// 审批事实的上报口：与作业同一时机接线（注册后 = 管道已就绪），
			// 但它走的是 broker 的**叠加**观察面，不占 GUI 记账的槽位。
			if err := a.wireApprovalReporter(host, assembly); err != nil {
				return err
			}
			// Application events now use the synchronous live bridge. The old
			// asynchronous EventHub subscriber would duplicate every frame.
			if assembly.LiveEvents != nil {
				assembly.LiveEvents.Bind(host)
			}
			if assembly.TeamworkResetter != nil {
				assembly.TeamworkResetter.Bind(host)
			}
			version, values := host.Settings()
			if assembly.Application != nil {
				assembly.Application.ApplySettingsSnapshot(version, values)
			}
			return nil
		},
	})
	if err != nil {
		record.finish(err)
		_ = a.Shutdown()
		return err
	}
	a.host = host
	if spawner != nil {
		// 父身份（argv 的 --parent-upid）要等 register 拿到 epoch 之后才有，所以接在这里；
		// 两个上报点（host.subsession.spawned / exited）也在同一次 attach 里接上。
		host.attachSubsessions(spawner)
	}
	// 强杀路径的子侧兜底（wi-m1c-reap）：subsession 自己盯父进程，父没了就 drain 退出。
	// 放在这里（而不是更早）：监控输出里那句"父 pid=…"与宿主回显同序；父若在这之前
	// 就没了，子进程本来也连不上板、走的是另一条失败路。
	if shouldWatchParent(a.roleTable(), a.opts.Parents) {
		stopParentWatch, _ := a.watchParentProcess()
		defer stopParentWatch()
	}
	if rss, rssErr := readRSSBytes(); rssErr == nil {
		_, _ = fmt.Fprintf(a.opts.Out, "常驻 RSS：%.1fMB（装完一个 Service + 空会话）\n", float64(rss)/(1<<20))
	} else {
		_, _ = fmt.Fprintf(a.opts.ErrOut, "[sessiond] RSS 读数失败: %v\n", rssErr)
	}
	serveErr := a.serveHost(host)
	// 收口：先把终态写进本进程那条记录（done/failed + Summary/ResultJSON/Error/
	// ExitCode/EndedAt），再释放装配——顺序不能反：`a.Shutdown()` 会关掉 store，
	// 关掉之后就没有写者了（记录就成了永远 running 的半条证据）。
	record.finish(serveErr)
	// 收尾顺序：先 drained → deregister（Shutdown 内部），再释放装配。
	if shutdownErr := a.Shutdown(); shutdownErr != nil && serveErr == nil {
		serveErr = shutdownErr
	}
	if errors.Is(serveErr, ErrHostStopped) {
		return nil
	}
	return serveErr
}

// subsessionPortInstallable 是"把子进程面装进执行面"的那一格（`*assemble.Runtime` 满足它）。
//
// 用窄接口而不是 `*assemble.Runtime`：装配开关只需要"能装上"这一个动作，
// 为了它去构造一个完整 Runtime 才能测，等于让开关本身无法单测。
type subsessionPortInstallable interface {
	SetSubsessionSpawner(spawner workunit.SubsessionSpawner)
}

// subsessionPortOf 把装配产物折成那一格（Runtime 缺席 = nil = 开关会如实报"开启失败"）。
func subsessionPortOf(assembly *SessionAssembly) subsessionPortInstallable {
	if assembly == nil || assembly.Runtime == nil {
		return nil
	}
	return assembly.Runtime
}

// subsessionLedgerOf 取父侧读结果要的那一格（`assembly.Store.WorkUnits`，会话作用域）。
//
// 装配产物缺席 = nil = **回读未接线**：`Wait()` 之后会如实报这一句（不静默当成功）。
// 注意别把 typed nil 交出去（`(*storeworkunit.SessionStore)(nil)` 装进接口不等于 nil），
// 所以先取到具体指针、判空之后再返回。
func subsessionLedgerOf(assembly *SessionAssembly) SubsessionRecordLedger {
	if assembly == nil || assembly.Store == nil || assembly.Store.Stores == nil {
		return nil
	}
	ledger := assembly.WorkUnits
	if ledger == nil {
		return nil
	}
	return ledger
}

// attachSubsessionSpawner 按环境开关装配"真进程"委派面（nil = 不委派 = 走进程内原路）。
//
// 开关只读一次环境，装配回显一行——"这次到底开没开"必须是一条人能看见的事实，
// 而不是要人去翻代码或猜默认值。
//
// `ledger` 是父侧读结果的坐标面（阶段 4 父侧）：给了就在 `Wait()` 之后读子进程那条记录，
// 没给就如实报"回读未接线"。两条都不许静默。
func (a *SessiondApp) attachSubsessionSpawner(install subsessionPortInstallable, ledger SubsessionRecordLedger) *SubsessionSpawner {
	if !a.roleTable().InstallSubsessionSpawner {
		if a.opts.Out != nil {
			_, _ = fmt.Fprintf(a.opts.Out, "子进程委派：本宿主角色不装配本地派生（InstallSubsessionSpawner=false）\n")
		}
		return nil
	}
	// M2：跨进程派生是强制产品路径，不再接受 SEELEX_SUBSESSION_PROCESS=0 关回同进程。
	if install == nil {
		_, _ = fmt.Fprintf(a.opts.ErrOut, "子进程委派：开启失败（本进程没有装配 Runtime）\n")
		return nil
	}
	spawner, err := NewSubsessionSpawner(SubsessionSpawnerOptions{
		StorePath: a.opts.StorePath, StateDir: a.opts.StateDir, PipePath: a.opts.PipePath,
		// 本进程自己是不是一层：来自 argv 的 --role（装配时就知道），不从环境推测。
		// 它决定"子进程的祖先层数"要不要 +1（见 childEnv）与派生早拒（见 start）。
		SelfIsSubsession: a.roleTable().SelfIsSubsession,
		// 父侧读结果（阶段 4 父侧）：子进程写的是同一棵树，父在 `Wait()` 之后读它。
		WorkUnits: ledger,
		// 派发成功后把这条边记进**自己的**拓扑表（B5 步骤 4；单写者：上级进程写
		// 上级侧）。hub 另从 host.subsession.spawned 的投影看到这个子会话。
		OnChildSpawned: a.recordChildPointer,
		Out:            a.opts.Out, ErrOut: a.opts.ErrOut,
	})
	if err != nil {
		_, _ = fmt.Fprintf(a.opts.ErrOut,
			"子进程委派：开启失败（%v）\n", err)
		return nil
	}
	install.SetSubsessionSpawner(spawner)
	_, _ = fmt.Fprintf(a.opts.Out,
		"子进程委派：强制开启——subagent 派活起真进程；结果回读在 Wait() 之后（%s）\n",
		subsessionReadbackFace(ledger != nil))
	return spawner
}

// serveHost 是宿主主循环的**最后一段**：有活就把那一轮跑完（跑完即退），没活就收件。
//
// 两种情况说清（阶段 4「把活交给子进程」，wi-m4-delegate）：
//   - spec 里带了 `task`（父派活时把正文写进来了）：**不再进收件循环**——子进程一进程一活，
//     开跑就执行那一轮，跑完（记录已落盘）就返回，由 `Serve` 的收口写终态并让进程退出。
//     旧行为（只等 host.deliver）会让子进程干等到 ctx 到期 → 父 kill → 补终态 failed，
//     委派分支永远拿不到 `done`；
//   - spec 里没有 task：逐字节保持旧行为（收 host.deliver 跑回合），一个字节都不变。
//     唯一的增量是**空闲休眠**（D27）：收件循环跑着的时候挂一个休眠判据，空闲超过阈值
//     就释放会话驻留（进程/连接/租约/在册表全不动），下一次投递自动唤醒。它不产生任何
//     停止信号，所以这一条的结论（`host.Serve()` 何时返回）一个字节没变。
func (a *SessiondApp) serveHost(host *SessiondHost) error {
	task := a.wiring.Task
	if strings.TrimSpace(task.Input) == "" {
		stopIdleSuspend := a.startIdleSuspend(host)
		defer stopIdleSuspend()
		return host.Serve()
	}
	return a.runHandedTurn(host, task)
}

// runHandedTurn 跑 spec 带下来的那一轮，并把它的结论作为本进程主循环的结论返回。
//
// 三件事各自有判据：
//  1. **复用既有回合执行器**：走 `SessiondHost.RunDeliveredTurn`＝与 `host.deliver` 同一个
//     受理面（`TeammateTurnRunner` / 记录装饰层 / 场景标记都还在原位，装配在 Serve 里早已完成）；
//  2. **回合号由父给**（`task.TurnID`），空则按本会话 ID 派生一个——两处各编一个就成了
//     两条对不上的时间线；
//  3. **返回错误 = 本进程要以非零码退出**（`Serve` 把它交给 `record.finish` 与
//     `infra/sessiond/main.go` 的退出码映射），成功返回 nil（退出码 0）。
func (a *SessiondApp) runHandedTurn(host *SessiondHost, task TeammateTask) error {
	turnID := strings.TrimSpace(task.TurnID)
	if turnID == "" {
		turnID = strings.TrimSpace(a.opts.SessionID) + "-turn-1"
	}
	_, _ = fmt.Fprintf(a.opts.Out,
		"子进程开跑：turn=%s 正文=%d 字节（spec 里带的 task；跑完即退，不再等 host.deliver）\n",
		turnID, len(task.Input))
	started := time.Now()
	ctx := context.Background()
	if task.BudgetMS > 0 {
		budget := time.Duration(task.BudgetMS) * time.Millisecond
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	err := host.RunDeliveredTurn(ctx, turnID, task.Input)
	if err != nil && task.BudgetMS > 0 && ctx.Err() == context.DeadlineExceeded {
		// 自己计时超时：把原因写清楚再返回，父侧拿到的就是"超预算"而不是
		// 模糊的 ctx 错误——这条终态是子自己写的，不是父补的。
		err = fmt.Errorf("超出时间预算（%dms）：%w", task.BudgetMS, err)
	}
	_, _ = fmt.Fprintf(a.opts.Out, "子进程回合结束：turn=%s 用时 %dms err=%v（本进程随即收口退出）\n",
		turnID, time.Since(started).Milliseconds(), err)
	return err
}

// subsessionReadbackFace 是"结果回读接没接上"的那一句回显（纯函数，判据可测）。
//
// 接上了也不吹牛：本项只把**盘上那份事实**读出来（读/补写/补终态三种处置 + 环境故障分开报），
// 把它并进父回合结果要走 backend/engine/assemble 的委派分支——那是另一件活。
func subsessionReadbackFace(wired bool) string {
	if wired {
		return "已接上会话记录存储：终态原样读 / 未收口补终态 / 没写补写最小终态；" +
			"存储读不动按环境故障单独报（父回合结果的并入不在本件）"
	}
	return "未接线：本进程没有会话记录存储，子退出后读不到结果（如实报未接线，不当成功）"
}

// wireJobReporter 把作业生命周期接到宿主的唯一上报口（本地持久化 → live lane），
// 并补报注册前就在跑的作业。
//
// 两条纪律：
//  1. 串行：起/止两条事实必须按发生顺序落到时间线上，所以上报走同一把锁；
//  2. 失败不追认成功：上报失败只记一行，内存里的作业状态照旧（绝不让"上报失败"
//     变成"作业不存在"）。补报走同一口径。
func (a *SessiondApp) wireJobReporter(host *SessiondHost, assembly *SessionAssembly) error {
	if host == nil || assembly == nil || assembly.Runtime == nil {
		return nil
	}
	sessionID := a.opts.SessionID
	var mu sync.Mutex
	report := func(event toolreg.JobEvent) {
		mu.Lock()
		defer mu.Unlock()
		var err error
		if event.Running {
			err = host.ReportJobStarted(event.Handle, event.Kind, event.Title)
		} else {
			err = host.ReportJobFinishedDetail(event.Handle, event.Kind, event.Title, event.State, event.ExitCode, event.Summary)
		}
		if err != nil {
			_, _ = fmt.Fprintf(a.opts.ErrOut,
				"[sessiond] 作业生命周期上报失败（handle=%s running=%v）：%v（板子这一刻看不到它）\n",
				event.Handle, event.Running, err)
		}
	}
	assembly.Runtime.SetJobObserver(func(event toolreg.JobEvent) {
		if event.SessionID != sessionID {
			// 别的会话的作业（subagent/teammate 在自己的会话里跑）：本宿主只报自己的。
			return
		}
		report(event)
	})
	for _, event := range assembly.Runtime.RunningJobsFor(sessionID) {
		event.Running = true
		report(event)
	}
	return nil
}

// wireSubsessionProgress 把子进程进度上报器接到宿主上报口（wi-m2-progress-emit）。
//
// 两件事都在这儿定：
//  1. 日志口换成宿主的 ErrOut（装配那一刻 RunSessionAssembly 没有输出口）；
//  2. 只给 **subsession** 接上报口。帧的 `sub_id` 必须是板子索引里那条子进程摘要的键，
//     而顶层会话（role=session）的 session_id 不是子进程摘要——发出去每一帧都会被 hub
//     按"找不到对应摘要"丢弃并写一行日志，那是拿别人的日志刷自己的白屏。于是显式
//     `Disable` 并留下原因，而不是让它默默发垃圾帧。
//
// 不返回 error：接线本身不做 I/O，真正会上报失败的是之后的每一帧（那里逐帧记一行）。
func (a *SessiondApp) wireSubsessionProgress(host subsessionProgressSender, assembly *SessionAssembly) {
	if assembly == nil || assembly.Progress == nil {
		return
	}
	assembly.Progress.SetOutput(a.opts.ErrOut)
	if !a.roleTable().ReportsSubsessionProgress {
		assembly.Progress.Disable(fmt.Sprintf(
			"本进程 role=%s（进度只由子进程上报：sub_id 必须与父宿主 spawned 报的那个键逐字相同）",
			a.opts.Role))
		return
	}
	assembly.Progress.Attach(host)
}

// Shutdown 释放装配期资源（幂等）：宿主先收尾（drained/deregister），再关装配。
func (a *SessiondApp) Shutdown() error {
	a.shutdownOnce.Do(func() {
		var failures []error
		if a.host != nil {
			failures = append(failures, a.host.Shutdown("宿主进程退出"))
			a.host = nil
		}
		if a.assembly != nil {
			if a.roleTable().EphemeralWorkspaceCleanup &&
				strings.TrimSpace(a.opts.Persistence) == string(workunit.PersistenceEphemeral) &&
				a.assembly.Store != nil && a.assembly.Store.Router != nil {
				parentWS := strings.TrimSpace(a.wiring.Execution.ParentWorkspaceID)
				if delErr := a.assembly.Store.Router.DeleteWorkspace(parentWS, a.opts.SessionID); delErr != nil {
					failures = append(failures, delErr)
				}
				if parentWS != "" {
					_ = a.assembly.Store.Router.DeleteWorkspace("", a.opts.SessionID)
				}
			}
			a.assembly.Close()
			a.assembly = nil
		}
		a.shutdownErr = errors.Join(failures...)
	})
	return a.shutdownErr
}

// encodeApplicationEvent keeps the application payload as raw JSON when the
// host event is marshalled again. A plain []byte here would be encoded as a
// base64 JSON string and the GUI reducer would receive an opaque blob instead
// of tool/subagent/team events.
func encodeApplicationEvent(event kernelevent.Event) (json.RawMessage, error) {
	return json.Marshal(contracthub.ApplicationEventPayload{
		Kind:      string(event.Kind),
		Revision:  event.Revision,
		RequestID: event.RequestID,
		Payload:   json.RawMessage(event.Payload),
	})
}

func forwardApplicationEventKind(kind kernelevent.EventKind) bool {
	switch kind {
	case kernelevent.EventSnapshotChanged,
		kernelevent.EventMessageAdded,
		kernelevent.EventMessageDelta,
		kernelevent.EventChatChanged,
		kernelevent.EventToolStarted,
		kernelevent.EventToolCompleted,
		kernelevent.EventSubagentChanged,
		kernelevent.EventSubagentToolStarted,
		kernelevent.EventSubagentToolCompleted,
		kernelevent.EventRuntimeChanged,
		kernelevent.EventBoardChanged,
		kernelevent.EventTaskChanged,
		kernelevent.EventInteractionOpened,
		kernelevent.EventInteractionClosed,
		kernelevent.EventTeamChanged,
		kernelevent.EventTeammateToolStarted,
		kernelevent.EventTeammateToolCompleted,
		kernelevent.EventCompactionProgress,
		// EventDotSend（v26）：master 的 IM 发送面（im_send 工具发布、im 驱动消费）。
		// 它是会话级事实（带 sid），但不进任何快照投影——与 team.changed 同口径。
		kernelevent.EventDotSend:
		return true
	default:
		return false
	}
}

// Health 返回本进程自检读数。
func (a *SessiondApp) Health() Health {
	detail := "role=" + a.opts.Role + " kind=" + a.opts.Kind
	if !a.wiring.IsZero() {
		detail += " role_name=" + a.wiring.RoleName + " tools=" + a.wiring.ToolsPolicy +
			" plugins=" + strings.Join(a.wiring.Plugins, ",")
	}
	appName := a.roleTable().AppName
	if appName == "" {
		// 角色未登记（裸构造 / 未知角色）：退回缺省角色的进程名，不报空名。
		appName = shared.DefaultRoleAssembly().AppName
	}
	return NewHealth(appName, a.opts.Version, false,
		"宿主主循环已接线（register/heartbeat/append/deliver）；subsession 装配面（--plugin/--spec/权限只收窄）随 wi-p2-sub",
		detail)
}

// normalizeSessiond 填缺省值并做全部校验。错误文案一律指出"哪个参数、为什么不许"。
func normalizeSessiond(opts SessiondOptions) (SessiondOptions, error) {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ErrOut == nil {
		opts.ErrOut = os.Stderr
	}
	if opts.Version == "" {
		return opts, errors.New("boot: sessiond 缺少 Version（应由入口传入 internal/buildinfo.Version）")
	}
	opts.Role = orDefault(strings.TrimSpace(opts.Role), shared.DefaultRoleAssembly().Role)
	opts.Kind = orDefault(strings.TrimSpace(opts.Kind), SessiondKindSubagent)
	opts.Persistence = strings.ToLower(strings.TrimSpace(opts.Persistence))
	opts.ToolsPolicy = orDefault(strings.TrimSpace(opts.ToolsPolicy), ToolsPolicyReadOnly)
	opts.ParentUPID = strings.TrimSpace(opts.ParentUPID)

	table, ok := shared.RoleAssemblyFor(opts.Role)
	if !ok {
		return opts, fmt.Errorf("--role=%q 非法：只接受 %s",
			opts.Role, strings.Join(shared.RoleAssemblyRoles(), "|"))
	}
	if opts.Kind != SessiondKindSubagent && opts.Kind != SessiondKindTeammate {
		return opts, fmt.Errorf("--kind=%q 非法：只接受 subagent|teammate", opts.Kind)
	}
	if opts.Persistence != "" &&
		opts.Persistence != string(workunit.PersistenceEphemeral) &&
		opts.Persistence != string(workunit.PersistenceBound) {
		return opts, fmt.Errorf("--persistence=%q 非法：只接受 ephemeral|bound", opts.Persistence)
	}
	if opts.ToolsPolicy != ToolsPolicyReadOnly && opts.ToolsPolicy != ToolsPolicyReadWrite {
		return opts, fmt.Errorf("--tools-policy=%q 非法：只接受 readonly|readwrite", opts.ToolsPolicy)
	}
	if opts.IdleSuspend < 0 {
		return opts, fmt.Errorf("--idle-suspend=%s 非法：阈值不得为负（0|off = 关闭；休眠 ≠ 退出）", opts.IdleSuspend)
	}
	if table.RequiresParent && opts.ParentUPID == "" {
		return opts, errors.New("--role=subsession 必须带 --parent-upid（subsession 不许无父）")
	}
	if table.AcceptsKindTeammate || table.AcceptsPersistence || table.NestingGate {
		// 兼容一版旧 --kind=teammate：内部归一为 --kind=subagent --persistence=bound 并告警。
		if opts.Kind == SessiondKindTeammate {
			_, _ = fmt.Fprintln(opts.ErrOut, "[sessiond] 警告：--kind=teammate 已废弃，已自动归一为 --kind=subagent --persistence=bound（请尽快改用新参数）")
			opts.Kind = SessiondKindSubagent
			if opts.Persistence == "" {
				opts.Persistence = string(workunit.PersistenceBound)
			}
		}
		if opts.Persistence == "" {
			opts.Persistence = string(workunit.PersistenceEphemeral)
		}
		// 嵌套闸门（不分 kind）：已经在 subsession 里的进程不许再装一个 subsession。
		// 判据是继承来的层数，不是自称——层数由 spawn 那一刻显式写进环境（唯一累加点）。
		// 脏值 fail-closed：读不懂/负数按 >= 1 算（失效方向朝"少起进程"），
		// 原值原样打进错误文案，人不至于拿着一个"拒了但不知道值是什么"的结论去猜。
		if depth := subsessionDepth(); depth >= 1 {
			return opts, fmt.Errorf(
				"%w: boot: subsession 不得再嵌套（%s=%q%s；本进程已是第 %d 层）：需要更深的分工请回父会话派生",
				workunit.ErrNestedSubagentForbidden, subsessionDepthEnv, subsessionDepthRaw(), subsessionDepthNote(), depth+1)
		}
	}
	// dot-session（v30 D8）与 session 同一套宿主形状校验：顶层、无父、只有 --spec
	// 可以进 Dot master 形态。差异只有两处且都走装配点：工具面白名单（物理拔手）
	// 与进程应用名（seelex-dot-sessiond）。
	if table.RejectsParent || !table.AcceptsKindTeammate || !table.AcceptsPersistence || !table.AcceptsAssemblyFlags {
		if opts.ParentUPID != "" {
			return opts, errors.New("--parent-upid 只用于 --role=subsession")
		}
		if opts.Kind == SessiondKindTeammate {
			return opts, errors.New("--kind=teammate 只用于 --role=subsession")
		}
		if opts.Persistence != "" {
			return opts, errors.New("--persistence 只用于 --role=subsession")
		}
		// 装配单体旗标仍然只属于 subsession。--spec 对 session / dot-session 只允许
		// Dot master 形态（spec.dot 必填，内容校验在 resolveTeammateWiring——那里才有 spec 内容）。
		if len(opts.Plugins) > 0 || opts.SystemPromptFile != "" || opts.SystemPrompt != "" ||
			len(opts.PermissionGroups) > 0 || opts.ModelPolicy != "" || opts.RoleName != "" {
			return opts, errors.New("--plugin/--system-prompt*/--permission-group/--model-policy/--role-name 只用于 --role=subsession" +
				"（--spec 对 --role=session|dot-session 只允许 Dot master 形态）")
		}
	}
	if opts.SystemPrompt != "" && opts.SystemPromptFile != "" {
		return opts, errors.New("--system-prompt 与 --system-prompt-file 互斥（生产用文件，--spec 优先于两者）")
	}
	for _, group := range opts.PermissionGroups {
		if err := validatePermissionGroup(group); err != nil {
			return opts, err
		}
	}
	return opts, nil
}

// warn 打印那些"能用但不该在生产用"的选择（不阻断启动）。
//
// given 是"人显式给了哪些单参数"（填缺省值之前算出来的）：`--spec` 与单参数并存时
// 以 spec 为准，但**不静默合并**——把被忽略的那几个名字逐个报出来，人才知道
// 自己写的那份 flag 没生效。
func (o SessiondOptions) warn(given []string) {
	if o.SystemPrompt != "" {
		_, _ = fmt.Fprintln(o.ErrOut, "[sessiond] 警告：--system-prompt 内联提示词会暴露在进程列表（任务管理器/WMI 可读），仅供调试；生产请用 --system-prompt-file 或 --spec")
	}
	if o.SpecPath != "" && len(given) > 0 {
		_, _ = fmt.Fprintf(o.ErrOut,
			"[sessiond] 警告：--spec=%s 与单参数（%s）同时出现，以 --spec 为准，单参数被忽略（不做静默合并）\n",
			o.SpecPath, strings.Join(given, ", "))
	}
	if o.SpecPath != "" || o.SystemPromptFile != "" {
		if !OwnerOnlyEnforced() {
			_, _ = fmt.Fprintln(o.ErrOut, "[sessiond] 提示：本平台没有 POSIX 权限位（Go 的 FileMode 是合成的），--spec / --system-prompt-file 的 0600 校验在此平台不可执行——请用目录 ACL 收紧")
		}
	}
}

// echo 打印一份装配回显：这是"参数确实被读懂"的证据。
//
// **生效面优先**：`--spec` 在时打印的是 spec 那一份（否则回显与运行事实相反——
// 人看到 plugins=[hardware]，实际装的是 spec 里的那一个）。
func (a *SessiondApp) echo() {
	o := a.opts
	plugins, tools, roleName := o.Plugins, o.ToolsPolicy, o.RoleName
	prompt, specPath := o.promptSource(), orDash(o.SpecPath)
	if !a.wiring.IsZero() {
		plugins, tools, roleName = a.wiring.Plugins, a.wiring.ToolsPolicy, a.wiring.RoleName
		if a.wiring.FromSpec {
			prompt, specPath = "spec", orDash(o.SpecPath)
		}
	}
	_, _ = fmt.Fprintf(o.Out,
		"sessiond 装配：role=%s kind=%s parent=%s tools=%s model=%s role_name=%s prompt=%s spec=%s plugins=[%s] permission_groups=[%s]\n",
		o.Role, o.Kind, orDash(o.ParentUPID), tools, orDash(o.ModelPolicy),
		orDash(roleName), prompt, specPath, strings.Join(plugins, ","), strings.Join(o.PermissionGroups, ","))
}

func (o SessiondOptions) promptSource() string {
	switch {
	case o.SpecPath != "":
		return "spec"
	case o.SystemPromptFile != "":
		return "file:" + o.SystemPromptFile
	case o.SystemPrompt != "":
		return "inline(debug)"
	default:
		return "inherit"
	}
}

// validatePermissionGroup 只认 <group>:<bits>，bits ⊆ rwx（与仓库权限模型的 rwx 一致）。
func validatePermissionGroup(group string) error {
	name, bits, ok := strings.Cut(strings.TrimSpace(group), ":")
	if !ok || name == "" || bits == "" {
		return fmt.Errorf("--permission-group=%q 非法：要求 <group>:<rwx>", group)
	}
	for _, b := range bits {
		if b != 'r' && b != 'w' && b != 'x' {
			return fmt.Errorf("--permission-group=%q 非法：权限位只接受 r/w/x，收到 %q", group, string(b))
		}
	}
	return nil
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
