// run.go —— Dot 单二进制（seelex-dot-sessiond）的组合根入口面。
//
// 决议 2026-12-11（docs/2026-12-05-sessiond-role-split/plan.md 追加状态记录）：
// Dot 专属实现（工具面、人设切换、静默归并、摘要刷新）必须住在 boot 的单二进制
// 组合根里，不能沉到 infra/。infra/ 只做解析/装配/Run（docs/arch/
// infra-binaries-and-entries.md §0/§2）；宿主内核仍是 sessiondapp.RunSessiond
// 唯一实现，本包只把 Dot 的两个注入点（工具/装饰层、Dream 摘要刷新）接上去。
package dotsessiondapp

import (
	"fmt"
	"io"
	"time"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
)

// Options 是 Dot 入口解析出的运行参数：与 sessiondapp.SessiondOptions 同口径，
// 只保留 dot-session 角色真正会用到的字段（本进程不接受员工装配旗标）。
type Options struct {
	Version     string
	Role        string
	SpecPath    string
	StorePath   string
	SessionID   string
	WorkspaceID string
	PipePath    string
	StateDir    string
	IdleSuspend time.Duration
	StartedAt   time.Time
	Out         io.Writer
	ErrOut      io.Writer
}

// Run 装配 Dot 宿主。Dot 专属能力面在这里作为装配的一部分接好：
//   - DotMasterHook：注册 Dot 管家工具，并包上同室多 Dot 人设切换层与群聊静默期归并层；
//   - DotDigestRefresher：Dream 周期尾刷新 store/dot 的主观所有权摘要。
//
// 两个注入点都留在本包，infra/dot-sessiond 的入口不再直接引用它们（薄壳只转发选项）。
func Run(opts Options) (*sessiondapp.SessiondApp, error) {
	return sessiondapp.RunSessiond(sessiondapp.SessiondOptions{
		Version:            opts.Version,
		Role:               opts.Role,
		SpecPath:           opts.SpecPath,
		StorePath:          opts.StorePath,
		SessionID:          opts.SessionID,
		WorkspaceID:        opts.WorkspaceID,
		PipePath:           opts.PipePath,
		StateDir:           opts.StateDir,
		StartedAt:          opts.StartedAt,
		IdleSuspend:        opts.IdleSuspend,
		DotMasterHook:      dotMasterHook,
		DotDigestRefresher: refreshDotOwnershipDigestsHook,
		// B7：dot 的下级会话端口实现是派工账本（不是 hub 图索引适配器）。
		DotChildSessionPortFactory: dotChildSessionPortsFactory,
		Out:                        opts.Out,
		ErrOut:                     opts.ErrOut,
	})
}

// Usage 返回 --help 的写出函数（文案与旧 infra 入口逐字一致）。
func Usage(out io.Writer) func() {
	return func() {
		_, _ = fmt.Fprint(out, usageText)
	}
}

const usageText = `seelex-dot-sessiond — Seelex Dot 纯聊天管家宿主（一会话一常驻进程；工具面零代码读写）

用法:
  seelex-dot-sessiond --spec=<path> --store=<path> --session-id=<id> [flags...]

自检:
  --version                  打印两行：Version（与 seelex-sessiond 同源）与协议版本
  --health                   打印本进程自检 JSON（不依赖外部服务）
  --help                     打印本帮助后退出

身份:
  --role=dot-session         唯一取值（本二进制只承载 Dot 管家会话）
  --spec=<path>              Dot master 装配 spec（dot 段必填；0600，读完即删）

宿主运行:
  -store=<path>              数据根下的 sessions 目录（与主程序 -store 同口径）；必填
  --session-id=<id>          本进程承载的会话；必填
  --pipe-path=<path>         板的管道（缺省 <runtime>/seelex-hub.sock 或 \\.\pipe\seelex-hub）
  --state-dir=<dir>          install_id 派生根（必须与 hub 的 --state-dir 一致）
  --idle-suspend=<dur>       空闲休眠阈值（缺省 30m；0|off 关闭）

工具面（物理拔手）:
  白名单 = im_send / media_parse / get_time / 会话读面（read_tool_result
  / read_plan / read_compressed_turn / search_history / compact_context）/
  ask_approve / 派工四工具（dot_task_board 等）/ 下级会话作业面
  （session_spawn / job_send / job_list / job_output / job_kill / job_close；
  端口实现是派工账本）。
  read_file / write_file / edit_file / bash / glob / grep_search / computer_* 等
  工程工具在本进程注册表里不存在——看代码/改代码一律经 Hub 派发 WorkerAgent。

退出码:
  0 正常 / 2 参数或装配错误
`
