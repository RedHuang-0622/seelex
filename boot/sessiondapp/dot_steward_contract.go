package sessiondapp

import (
	"context"
	"fmt"
	"io"
	"strings"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/kernel/dream"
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
	"get_time":                  {},
	"read_tool_result":          {},
	"read_plan":                 {},
	"read_compressed_turn":      {},
	"search_history":            {},
	"compact_context":           {},
	"ask_approve":               {},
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
