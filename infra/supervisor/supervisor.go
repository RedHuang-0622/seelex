// Package supervisor 是**生命周期编排面**：谁该活着、谁先谁后、失败了怎么退，全在这里决定。
//
// 三层分工（C4 依赖纪律的落地，不是审美偏好）：
//
//	编排面（本包）                         开机扫描 / 建现场 / 顺序 / 回退 / 幂等 / 留痕
//	传输面（boot/supervisor_transport.go）  连板子、起进程、判活、把动作翻译成线上形状
//	驱动侧（boot/supervisor_ports.go）      **只发命令**：Ready / Send / Presence，零控制流
//
// # 级联不向驱动侧分写
//
// 驱动侧写不出"先 A 后 B、A 失败就退"——它连一个 if 都没有。谁先谁后、超时杀谁、
// 失败退到哪一步，只有本包一处事实（`test/supervisor_driver_side_test.go` 反向钉住）。
//
// # 依赖面
//
// 本包只依赖标准库：不 import store（会话目录按只读文件系统事实读）、不 import
// application/backend（`test/driver_imports_test.go` 钉传递闭包）、也不 import
// contract/hub（`test/infra_imports_test.go` 钉着）。因此**动作词表是本包的一份枚举**
// （actions.go），由 `test/supervisor_driver_side_test.go` 与线上方法名对齐，漂移会红。
//
// # mono 专有（不在本包）
//
// 进程内引擎的存活、`--idle-exit` 自退、前端保活：只在 mono 拓扑成立，split 里没有
// 对应物（空闲只休眠、不主动退出，D27）。本包只编排板子与会话宿主两种进程。
//
// 幂等（开机扫描可以重复跑）与失败分级的判据见 boot.go / cascade.go 的注释。
package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// 编排面的显式失败（不猜、不降级）。
var (
	// ErrBoardUnavailable：板子不可用。它是**关键模块**：这时候不进入会话扫描——
	// "板子没起来先把宿主拉起来"只会得到一堆连不上板的孤儿（C10）。
	ErrBoardUnavailable = errors.New("supervisor: 板子不可用（Ready 没过）")
	// ErrHostNotRegistered：宿主起来了但没在超时内注册。
	ErrHostNotRegistered = errors.New("supervisor: 会话宿主没有在超时内注册")
	// ErrNoDriver / ErrNoLauncher：装配缺一格。
	ErrNoDriver   = errors.New("supervisor: 没有注入 Driver")
	ErrNoLauncher = errors.New("supervisor: 没有注入 Launcher（本编排要拉起会话宿主）")
	// ErrNoSessionID / ErrUnknownMode：不猜。
	ErrNoSessionID = errors.New("supervisor: 会话 ID 为空")
	ErrUnknownMode = errors.New("supervisor: 未知收尾口径（只接受 drain|force）")
)

// Presence 是板上某会话的承载回执（pid / phase）。
//
// 它是"这个会话现在由谁承载"的**唯一**判据：进程活着不等于承载——被接管过的旧进程
// 还活着，但写权在别人手里。
type Presence struct {
	SessionID string
	PID       int
	Phase     string
}

// Driver 是驱动侧交给编排面的**唯一**通道。
//
// 三个动词都是"一件事"：Ready 问板子在不在、Send 把一条动作送出去、Presence 读回执。
// 没有顺序、没有重试、没有回退——那些是 Supervisor 的事。
type Driver interface {
	// Ready 报告板子现在能不能对话（握手与协议兼容由传输面判，编排面只问 yes/no）。
	Ready(ctx context.Context) error
	// Send 发一条动作。返回错误即"这条没成"，怎么退由调用方决定。
	Send(ctx context.Context, order Order) error
	// Presence 读这个会话的承载行；ok=false 表示板上没有它。
	Presence(ctx context.Context, sessionID string) (Presence, bool, error)
}

// Process 是编排面看得见的一个进程句柄：pid（台账用）+ 判活 + 兜底强杀。
//
// 判活口径由传输面给（仓内统一走 `store/root.ProcessAlive`：问内核"终结了没"），
// 本包不另造第二套——它没有进程表。
type Process interface {
	PID() int
	Alive() bool
	Kill() error
}

// Launcher 起一个会话宿主进程。只有"起"，没有"什么时候起"。
type Launcher interface {
	SpawnHost(ctx context.Context, sessionID string) (Process, error)
}

// Report 是一次编排的读数（扫到了谁、起了谁、复用了谁、谁被兜底杀掉）。
type Report struct {
	Scanned []string
	Spawned []string
	Reused  []string
	Killed  []string
}

// DefaultShutdownTimeout 是级联每一步的默认预算（与线上口径一致，主文档 §8.6：8s）。
const DefaultShutdownTimeout = 8 * time.Second

// Options 是一次编排的输入。
type Options struct {
	// Driver 是唯一的命令通道（必填）。
	Driver Driver
	// Launcher 负责起宿主（Boot / EnsureSession 必填；只做收尾时可为 nil）。
	Launcher Launcher
	// SessionsRoot 是开机扫描的会话目录根（json 布局：`project-*/session-*/`）。
	SessionsRoot string
	// StateDir 是台账落点（`<StateDir>/supervisor/scene.json`）；空 = 临时目录下按安装算。
	StateDir string
	// Process 按 pid 造句柄（判活/强杀）；返回 nil = 这个 pid 不归本编排管。
	//
	// 按 pid 造而不是持有句柄：台账要跨进程重启可用——上一次运行留下的现场，
	// 这次开机仍然要能收（否则"关机级联"只在自己那次运行里成立）。
	Process func(pid int) Process
	// HubPID 是板子进程的 pid；0 = 板子不归本编排关（复用别人的实例正是这样）。
	HubPID int
	// Out 是编排读数去处（nil = 丢弃：测试里不该刷屏）。
	Out io.Writer
	// Now 是时钟（测试可注入）。
	Now func() time.Time
	// HostReadyTimeout 是"起来了 → 在板上注册"的墙钟上限。
	HostReadyTimeout time.Duration
	// ShutdownTimeout 是级联每一步的默认预算。
	ShutdownTimeout time.Duration
	// PollInterval 是轮询间隔（注册 / 退出）。
	PollInterval time.Duration
}

// Supervisor 是一次编排的句柄。它**不持有引擎**：只有 pid、台账与端口。
type Supervisor struct {
	opts  Options
	scene *scene
}

// New 校验并装配编排面（不启动进程、不碰盘；启动由 Boot / EnsureSession 负责）。
func New(opts Options) (*Supervisor, error) {
	if opts.Driver == nil {
		return nil, ErrNoDriver
	}
	if opts.Process == nil {
		opts.Process = func(int) Process { return nil }
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HostReadyTimeout <= 0 {
		opts.HostReadyTimeout = 30 * time.Second
	}
	if opts.ShutdownTimeout <= 0 {
		opts.ShutdownTimeout = DefaultShutdownTimeout
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 20 * time.Millisecond
	}
	if strings.TrimSpace(opts.StateDir) == "" {
		opts.StateDir = defaultStateDir()
	}
	return &Supervisor{opts: opts, scene: newScene(scenePath(opts.StateDir))}, nil
}

// alive 问一个 pid 还活着吗（句柄由传输面造；造不出来按"不归本编排管"处理 = 不活）。
func (s *Supervisor) alive(pid int) bool {
	process := s.opts.Process(pid)
	return process != nil && process.Alive()
}

// waitExit 有界等一个进程消失（判据来自传输面的 Alive，不看 PID 是否被占用）。
func (s *Supervisor) waitExit(process Process, timeout time.Duration) bool {
	deadline := s.opts.Now().Add(timeout)
	for {
		if process == nil || !process.Alive() {
			return true
		}
		if s.opts.Now().After(deadline) {
			return false
		}
		time.Sleep(s.opts.PollInterval)
	}
}

// logf 打一行编排读数（nil 输出口 = 丢弃）。
func (s *Supervisor) logf(format string, args ...any) {
	if s == nil || s.opts.Out == nil {
		return
	}
	fmt.Fprintf(s.opts.Out, "[supervisor] "+format+"\n", args...)
}

// defaultStateDir 是没有给状态目录时的落点（跟着临时目录走，按安装算）。
func defaultStateDir() string {
	if fromEnv := strings.TrimSpace(os.Getenv("SEELEX_STATE_DIR")); fromEnv != "" {
		return fromEnv
	}
	return os.TempDir()
}
