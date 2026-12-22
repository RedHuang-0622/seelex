package sessiondapp

import (
	"context"
	"fmt"
	"io"
	"strings"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
	"github.com/RedHuang-0622/seelex/kernel/dream"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// DotMasterContext 是共享内核交由 Dot 组合根（boot/dotsessiondapp；infra/dot-sessiond 只留薄壳）装配 Dot 专属工具与回合装饰层的最小上下文。
// 内核本身不 import store/dot、store/chatsession 或 backend/tool/dotchat（M6）。
type DotMasterContext struct {
	Assembly  *SessionAssembly
	Turn      TurnRunner
	DataRoot  string
	SessionID string
	PipePath  string
	StateDir  string
	Dot       DotIdentity
	OwnerBase string
	Out       io.Writer
	ErrOut    io.Writer
	// ChildSessions 是 dot-session 角色的下级会话端口（B7 派工账本适配器）。
	// 由 Serve 按 DotChildSessionPortFactory 建好后带进来；纯管家组合根据此
	// 注册同一套 session_spawn / job_* 工具面（实现不是 hub 图索引版）。
	ChildSessions toolreg.ChildSessions
	// TopologyRouter / TopologyLogs / TopologySelfNode 是泛化通信拓扑与按行日志拉取的 Hub 端口。
	TopologyRouter   contractport.TopologyRouter
	TopologyLogs     contractport.TopologyLogReader
	TopologySelfNode func(context.Context) dto.TopologyNode
}

// DotChildSessionPortInput 是 dot-session 下级会话端口的装配输入。
// 端口实现（派工账本适配器）住在 boot/dotsessiondapp；内核只转交这些事实。
type DotChildSessionPortInput struct {
	DotID       string
	SessionID   string
	WorkspaceID string
	PipePath    string
	StateDir    string
	DataRoot    string
}

// DotChildSessionPorts 是工厂返回的一组端口。dot 管家没有拓扑表，Milestones 通常为空。
type DotChildSessionPorts struct {
	Children   toolreg.ChildSessions
	Milestones toolreg.Milestones
}

// DotChildSessionPortFactory 由 boot/dotsessiondapp 注入：dot-session 角色装配时
// 用它建派工账本适配器。返回 error = 装配失败（不得静默退回 hub 图索引实现）。
type DotChildSessionPortFactory func(DotChildSessionPortInput) (DotChildSessionPorts, error)

// RunRoleAssembly 用指定角色的装配表跑一次真实装配（不连宿主）。
//
// 供角色工具面门禁使用：它走与 Serve 相同的 runSessionAssemblyWithScope，
// 因此"装配后注册表里有什么"就是生产路径的事实。ports 由调用方给（dot 用派工
// 账本适配器，其它角色可传零值）。
func RunRoleAssembly(storePath, sessionID, role string, ports DotChildSessionPorts) (*SessionAssembly, error) {
	table, ok := shared.RoleAssemblyFor(role)
	if !ok {
		return nil, fmt.Errorf("--role=%q 未登记角色装配表", role)
	}
	return runSessionAssemblyWithScope(
		storePath, sessionID, "",
		storesession.SessionScope(sessionID),
		table, nil, nil,
		childSessionPorts{Children: ports.Children, Milestones: ports.Milestones, RegisterTools: table.RegisterChildSessionTools},
	)
}

// DotMasterHook 由 boot/dotsessiondapp 注入，负责注册 Dot 专属工具面并包上人设切换与静默归并装饰层。
type DotMasterHook func(DotMasterContext) TurnRunner

// DotDigestChat 是 Dream 周期尾主观摘要提取的最小对话面。
type DotDigestChat interface {
	CompleteDigest(ctx context.Context, system, user string) (string, error)
}

// DotDigestRefresher 由 boot/dotsessiondapp 注入，负责刷新 store/dot 的主观所有权摘要。
type DotDigestRefresher func(ctx context.Context, sessions dream.SessionSource, qc DotDigestChat, dataRoot, dotID string, target dream.Target) error

// DotTurnContext 导出 dotTurnContext 给入口组合根与 Dot 测试使用。
func DotTurnContext(ctx context.Context, dotID, sessionID string, runtime *assemble.Runtime, plugins []string) context.Context {
	return dotTurnContext(ctx, dotID, sessionID, runtime, plugins)
}

// ComposeDotStewardPrompt 合成 Dot 的系统提示词：身份包底座（plugin.md）+
// 自定义提示词（D10）+ 多项目派工路由说明（D9）。空段跳过、字节级确定性；判据唯一（S16）。
func ComposeDotStewardPrompt(base string, dot DotIdentity) string {
	const blankLine = "\n\n"
	sections := make([]string, 0, 2)
	if text := strings.TrimSpace(dot.CustomPrompt); text != "" {
		sections = append(sections, "## Dot 自定义提示词"+blankLine+text)
	}
	if text := strings.TrimSpace(dot.RoutingSummary); text != "" {
		sections = append(sections, "## 多项目派工路由说明"+blankLine+text)
	}
	if len(sections) == 0 {
		return base
	}
	out := strings.TrimSpace(base)
	for _, section := range sections {
		if out != "" {
			out += blankLine
		}
		out += section
	}
	return out
}

func composeDotStewardPrompt(base string, dot DotIdentity) string {
	return ComposeDotStewardPrompt(base, dot)
}

// dotStewardToolWhitelist 是 Dot 纯管家进程（--role=dot-session，v30 D8）的唯一工具白名单。
// M5/Q4 已删除 memory_* 死条目；web_search 按 Q3 剔除。
var dotStewardToolWhitelist = map[string]struct{}{
	"im_send":                   {},
	"media_parse":               {},
	"dot_session_digest_lookup": {},
	"dot_roster":                {},
	"dot_chat_grep":             {},
	"dot_chat_inspect":          {},
	"dot_summon":                {},
	"dot_chat_create":           {},
	"dot_chat_invite":           {},
	"dot_chat_leave":            {},
	"dot_task_board":            {},
	"dot_dispatch_workers":      {},
	"dot_cancel_dispatch":       {},
	"dot_resume_worker":         {},
	// 泛化通信拓扑与领域蜂群工具面（零代码执行权限，仅路由轻量通知、按行只读日志与声明领域边界）。
	"domain_swarm":       {},
	"topology_send":      {},
	"topology_broadcast": {},
	"read_topology_log":  {},
	// B7：管家与 agent 用同一套下级会话作业工具；端口实现是派工账本，
	// 不是 boot/sessiondapp 的 hub 图索引适配器。
	"session_spawn":        {},
	"job_send":             {},
	"job_list":             {},
	"job_output":           {},
	"job_kill":             {},
	"job_close":            {},
	"get_time":             {},
	"plugins_list":         {},
	"read_tool_result":     {},
	"read_plan":            {},
	"read_compressed_turn": {},
	"search_history":       {},
	"compact_context":      {},
	"ask_approve":          {},
}

// DotStewardToolWhitelist 返回 Dot 纯管家工具白名单（读面；测试与门禁用）。
func DotStewardToolWhitelist() map[string]struct{} {
	whitelist := make(map[string]struct{}, len(dotStewardToolWhitelist))
	for name := range dotStewardToolWhitelist {
		whitelist[name] = struct{}{}
	}
	return whitelist
}

// ApplyDotStewardToolWhitelist 把纯管家白名单落到装配产物上（物理拔手兜底）。
func ApplyDotStewardToolWhitelist(assembly *SessionAssembly, out io.Writer) {
	if assembly == nil || assembly.Runtime == nil {
		return
	}
	removed := assembly.Runtime.RetainInlineTools(func(name string) bool {
		_, ok := dotStewardToolWhitelist[name]
		return ok
	})
	for _, provider := range []string{"seele_jobs", "seelex-task-terminal"} {
		if err := assembly.Runtime.UnregisterToolProvider(provider); err == nil {
			removed = append(removed, "provider:"+provider)
		}
	}
	if assembly.Plugins != nil {
		_ = assembly.Plugins.Deactivate(context.Background())
	}
	if out != nil {
		_, _ = fmt.Fprintf(out, "Dot 纯管家工具白名单已生效：移除 %d 个非管家工具/提供者（物理拔手，注册表零残留）\n", len(removed))
	}
}
