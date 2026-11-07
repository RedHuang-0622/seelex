package supervisorapp

import (
	"context"
	"fmt"
	"os"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/infra/supervisor"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// supervisor_transport.go —— 编排面的**传输面**：把动作翻译成线上形状、连板子、
// 起宿主、按 pid 造句柄。
//
// 它只回答"一件事怎么做"，**不回答"什么时候做"**：这里没有"先宿主还是先板子"，
// 也没有"失败了退到哪一步"——那些在 `infra/supervisor`。
//
// 为什么线上形状（方法名 + 参数结构体）在这里而不在编排面：`contract/hub` 属并行
// 工作项，infra 侧不许 import 它（`test/infra_imports_test.go` 的
// TestInfraDoesNotImportContractHub 钉着）。于是编排面只说动作词表，翻译属于本文件，
// 而"翻译必须穷尽词表"由 `test/supervisor_driver_side_test.go` 反向断言。

// supervisorSend 翻译一条动作并送出去。
func supervisorSend(ctx context.Context, opts hostConnOptions, order supervisor.Order) error {
	method, params, err := supervisorWireOrder(order)
	if err != nil {
		return err
	}
	if order.TimeoutMS > 0 {
		// 这条动作的回执可能等到兜底超时才回（板要逐宿主收尾），所以调用超时跟动作预算走，
		// 而不是用"探活"那点小超时——否则收尾动作会在半路被本地超时判成没发出去。
		opts.CallTimeout = time.Duration(order.TimeoutMS) * time.Millisecond
	}
	return supervisorCall(ctx, opts, method, params, nil)
}

// supervisorWireOrder 把动作词表翻译成（线上方法名，参数形状）。
//
// default 分支是**有意的**：驱动侧不许自己造第二条命令——新动作必须先在
// `infra/supervisor/actions.go` 声明，然后在这里补一条映射，否则明确报错。
func supervisorWireOrder(order supervisor.Order) (string, any, error) {
	switch order.Action {
	case supervisor.ActionBoardShutdown:
		mode := order.Mode
		if mode != supervisor.ModeDrain && mode != supervisor.ModeForce {
			return "", nil, fmt.Errorf("boot: board.shutdown 的口径 %q 不在词表内（只接受 drain|force）", order.Mode)
		}
		return contracthub.MethodBoardShutdown, contracthub.BoardShutdownParams{
			Mode: mode, TimeoutMS: order.TimeoutMS, Wait: true,
		}, nil
	default:
		return "", nil, fmt.Errorf("boot: 未知动作 %q（动作词表在 infra/supervisor/actions.go，"+
			"驱动侧不得自己造命令）", order.Action)
	}
}

// supervisorCall 给板子发一条命令。
//
// 每条命令一次连接：编排面的动作都是**独立动作**（开机的可用性探测、收尾的
// board.shutdown），共享连接只会让"上一条失败"悄悄污染"下一条还能不能发"——
// 那是编排面该自己判的事，不该藏在连接复用里。
func supervisorCall(ctx context.Context, opts hostConnOptions, method string, params any, out any) error {
	conn, err := dialHub(opts)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return conn.Call(method, params, out)
}

// supervisorPresence 读一次 `board.state` 里的 `hosts[]`：谁在承载这个会话。
//
// 判据与运维读面同源（进程活着不等于承载：被接管过的旧进程还活着，但写权在别人手里）。
func supervisorPresence(ctx context.Context, opts hostConnOptions, sessionID string) (supervisor.Presence, bool, error) {
	var state struct {
		Hosts []contracthub.HostEntry `json:"hosts"`
	}
	if err := supervisorCall(ctx, opts, contracthub.MethodBoardState, map[string]any{}, &state); err != nil {
		return supervisor.Presence{}, false, err
	}
	for _, entry := range state.Hosts {
		if entry.SessionID == sessionID {
			return supervisor.Presence{SessionID: entry.SessionID, PID: entry.PID, Phase: entry.Phase}, true, nil
		}
	}
	return supervisor.Presence{}, false, nil
}

// supervisorLauncher 起一个会话宿主（"怎么起"只有一处：`Supervisor.startHost`）。
type supervisorLauncher struct{ supervisor *Supervisor }

func (l supervisorLauncher) SpawnHost(_ context.Context, sessionID string) (supervisor.Process, error) {
	command, err := l.supervisor.startHost(sessionID)
	if err != nil {
		return nil, err
	}
	return processHandle(command.Process.Pid), nil
}

// processHandle 按 pid 造一个句柄。
//
// 判活走仓内统一口径（`store/root.ProcessAlive`：问内核"这个进程终结了没"，不看
// pid 是否被占用），杀走 `os.Process.Kill`。**按 pid 重造**而不是持有句柄，
// 是为了让台账跨进程重启仍然可用：上一次运行留下的现场，这次开机也要能收。
func processHandle(pid int) supervisor.Process {
	if pid <= 0 {
		return nil
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return nil
	}
	return pidHandle{pid: pid, process: process}
}

// pidHandle 是一个 pid 的判活/强杀句柄。
type pidHandle struct {
	pid     int
	process *os.Process
}

func (h pidHandle) PID() int { return h.pid }

func (h pidHandle) Alive() bool { return storeroot.ProcessAlive(h.pid) }

func (h pidHandle) Kill() error { return h.process.Kill() }

var (
	_ supervisor.Launcher = supervisorLauncher{}
	_ supervisor.Process  = pidHandle{}
)
