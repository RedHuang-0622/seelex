//go:build windows

package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Windows 侧用命名管道实现（`\\.\pipe\seelex-hub`），不开端口、不起子进程。
//
// 机制（P1 交付说明要写清的就是这一段）：
//   - 每个客户端一个管道实例：CreateNamedPipe(PIPE_UNLIMITED_INSTANCES)；
//   - 字节模式 + PIPE_WAIT：JSONL 帧要靠字节流自己分帧，消息模式会改语义；
//   - **实例句柄一律 FILE_FLAG_OVERLAPPED**。这不是性能取舍，是取消能力的来源：
//     同步句柄上阻塞中的 ConnectNamedPipe / ReadFile 无法被 CloseHandle 打断
//     （CloseHandle 会卡到那次 I/O 结束——本机实测过），而 hub 必须能被
//     Shutdown 立刻收掉。overlapped 之后：
//     · Accept 用事件对象等 ConnectNamedPipe，并同时等一个 stop 事件；
//     · 连接交给 os.NewFile 后，Go 的运行时轮询器发现句柄不是同步模式，
//     会走 IOCP，Close 时自动 CancelIoEx 掉在途读。
const pipeBufferBytes = 64 * 1024

// maxLostInstances 是「连续几个实例的握手丢了就认为监听端坏了」的上界。
// 单个实例丢完成是这台机器上会发生的（见 acceptDecision），连续丢一整串才不是。
const maxLostInstances = 64

// reapWindow 是「撤销在途连接后等内核收手」的上界：CancelIoEx 是异步的，
// 撤销之后内核还要把完成状态写进 OVERLAPPED、给事件上 signal。窗口给到
// 20ms（200 × 100µs）— 正常撤销一个 PIPE 连接的完成远快于此。
const (
	reapPolls     = 200
	reapPollDelay = 100 * time.Microsecond
)

// acceptAction 是 accept 循环对一次「等连接」结果给出的下一步。
type acceptAction int

const (
	// acceptConnected 表示这条连接交给读循环验货（能不能读通由它判）。
	acceptConnected acceptAction = iota
	// acceptClosed 表示关闭信号先到，监听端该退出了。
	acceptClosed
)

// acceptDecision 只回答一件事：**这次等待是「关闭信号赢了」还是「连接事件赢了」**。
//
// 完成状态（status）故意不参与决策，这是本工作项的核心结论：
//   - 整包 -race 下实测到 index == WAIT_OBJECT_0（连接事件已 signal）而
//     GetOverlappedResult 报 ERROR_IO_INCOMPLETE（"Overlapped I/O event is not
//     in a signaled state."），也实测到报 STATUS_CANCELLED；
//   - 而这些「不可信的完成状态」全都可能落在**真连上了**的实例上（客户端
//     CreateFile 已经成功，hello 已经在管道里等着被读）；
//   - 早先拿 status 当删除依据（acceptLost 丢弃实例、更早的 acceptFatal 上抛），
//     结果是：服务端把这条实例的句柄关掉、客户端那条连接成了孤儿——它的读既不
//     返回数据也不返回 EOF，hello 永远等不到回帧（backpressure_test.go 的
//     TestStalledObserverDoesNotDelayOtherObservers 就红在这里，旧代码 fa1fd732
//     同位置同报错）。
//
// 所以「事件说有事发生 ⇒ 交给读循环」：真连上的会读到 hello，没连上的读会立刻
// 报错、这条连接自己退出。两种都不需要 Accept 做删除判断。
//
// status 仍然留在签名里，是为了让这条规则可被逐条钉住（listener_accept_test.go
// 按所有实测到的完成状态跑同一张表）。
func acceptDecision(index uint32, status error) acceptAction {
	_ = status // 见文档：完成状态不参与决策
	if index != windows.WAIT_OBJECT_0 {
		return acceptClosed
	}
	return acceptConnected
}

// retiredWait 是「内核可能还会往里写完成状态」的等待对象（OVERLAPPED + 事件）。
//
// 为什么不能还给系统：CancelIoEx / CloseHandle 都不会同步地终止在途 IRP。内核晚
// 到的完成会做两件事——把状态写进那块 OVERLAPPED 内存、给当时那个事件句柄上
// signal。如果这两样已经被 Go 回收 / 已经 CloseHandle 并复用（Windows 的句柄值
// 与堆地址都会被立刻复用），晚到的完成就落在下一次 Accept 新分配的 OVERLAPPED
// 与新事件上：新连接于是被误判成「被撤销」或「没完成」——这正是整包 -race 下
// 那条红的来源。
//
// 因此放弃一条在途连接时，这两样一律进保活表（进程级、只增不减）：晚到的完成
// 落在没人等待的内存/句柄上，代价是几十字节。条目只随「监听端关闭时还有一条
// 在途连接」产生，量级 = 监听端数量，不是连接数量。
type retiredWait struct {
	overlapped *windows.Overlapped
	event      windows.Handle
}

var (
	retiredMu    sync.Mutex
	retiredWaits []retiredWait
)

// retireWait 把一个可能还有完成要落地的等待对象收进保活表（nil overlapped 表示
// 只保活一个事件句柄）。
func retireWait(overlapped *windows.Overlapped, event windows.Handle) {
	if overlapped == nil && event == 0 {
		return
	}
	retiredMu.Lock()
	retiredWaits = append(retiredWaits, retiredWait{overlapped: overlapped, event: event})
	retiredMu.Unlock()
}

// retiredWaitCount 是保活表当前条目数（测试用来钉住「放弃在途连接不还给系统」）。
func retiredWaitCount() int {
	retiredMu.Lock()
	defer retiredMu.Unlock()
	return len(retiredWaits)
}

type pipeListener struct {
	path      string
	stopEvent windows.Handle

	mu      sync.Mutex
	pending windows.Handle
	closed  bool
}

func listenPipe(path string) (Listener, error) {
	// 同步探测：名字非法（缺 `\\.\pipe\` 前缀、含非法字符）或没有权限时，
	// CreateNamedPipe 立刻失败。建完就关，句柄不留给 Accept（Accept 每个
	// 客户端单独建实例）。
	probe, err := createPipeInstance(path)
	if err != nil {
		return nil, fmt.Errorf("hub/server: listen %q: %w", path, err)
	}
	_ = windows.CloseHandle(probe)
	stopEvent, err := windows.CreateEvent(nil, 1 /*manual reset*/, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("hub/server: 建 stop 事件: %w", err)
	}
	return &pipeListener{path: path, stopEvent: stopEvent}, nil
}

func (l *pipeListener) Addr() string { return l.path }

func (l *pipeListener) Accept() (io.ReadWriteCloser, error) {
	// lost 数「最近连续几次『等连接』调用本身失败」。偶尔一次就换一个实例继续接，
	// 连续到上界才说明监听端真的坏了——那时才把错误上报给 Serve（把板打死）。
	lost := 0
	for {
		if l.isClosed() {
			return nil, ErrListenerClosed
		}
		handle, err := createPipeInstance(l.path)
		if err != nil {
			if l.isClosed() {
				return nil, ErrListenerClosed
			}
			return nil, fmt.Errorf("hub/server: create pipe instance: %w", err)
		}
		overlapped := new(windows.Overlapped)
		event, eventErr := windows.CreateEvent(nil, 1 /*manual reset*/, 0, nil)
		if eventErr != nil {
			_ = windows.CloseHandle(handle)
			return nil, fmt.Errorf("hub/server: 建连接事件: %w", eventErr)
		}
		overlapped.HEvent = event
		l.setPending(handle)
		connected, pending, connectErr := l.connect(handle, overlapped)
		l.setPending(0)
		if pending {
			// 内核还没把这次连接的完成交出来：OVERLAPPED 与事件一律不还、不关
			// （见 retiredWait）。晚到的完成落进别人的内存，就会把下一条连接判错。
			retireWait(overlapped, event)
		} else {
			_ = windows.CloseHandle(event)
			// 完成已经落地，这块 OVERLAPPED 不会再被内核写：放它回 GC。
			runtime.KeepAlive(overlapped)
		}
		if connectErr != nil {
			_ = windows.CloseHandle(handle)
			if l.isClosed() {
				return nil, ErrListenerClosed
			}
			// 这一次「等连接」本身失败了（等待无效 / 管道坏了）：换一个实例继续接。
			// 早期版本这里直接 return connectErr，等于一次坏实例打死整块板——
			// 之后所有驱动的 hello 都等不到回帧。
			if lost++; lost > maxLostInstances {
				return nil, connectErr
			}
			continue
		}
		if !connected {
			_ = windows.CloseHandle(handle)
			return nil, ErrListenerClosed
		}
		if l.isClosed() {
			_ = windows.CloseHandle(handle)
			return nil, ErrListenerClosed
		}
		// os.NewFile 接管句柄所有权：本次连接关闭时由它 CloseHandle。
		// 句柄是 overlapped 的，所以 poll.FD 会把它挂到 IOCP 上。
		return os.NewFile(uintptr(handle), l.path), nil
	}
}

// connect 等一次 ConnectNamedPipe，并允许被 Close 打断。
//
// 三个返回值分别是：
//   - connected —— 连接事件赢了：这条实例交给读循环验货（能不能读通由它判）；
//   - pending   —— 内核可能还会补一次完成：OVERLAPPED 与事件必须保活（retireWait）；
//   - err       —— 这一次等待本身失败（等连接报错 / 管道坏了），换实例继续接。
func (l *pipeListener) connect(handle windows.Handle, overlapped *windows.Overlapped) (connected, pending bool, err error) {
	err = windows.ConnectNamedPipe(handle, overlapped)
	switch {
	case err == nil:
		// 立刻连上（OVERLAPPED 存在但内核同步完成）。
		return true, false, nil
	case errors.Is(err, windows.ERROR_PIPE_CONNECTED):
		// 客户端抢在 ConnectNamedPipe 之前连上了，属正常。
		return true, false, nil
	case errors.Is(err, windows.ERROR_IO_PENDING):
		// 正常路径：等「连接完成」或「关闭信号」。
	default:
		_ = windows.CancelIoEx(handle, overlapped)
		return false, false, fmt.Errorf("hub/server: connect pipe: %w", err)
	}
	index, waitErr := windows.WaitForMultipleObjects(
		[]windows.Handle{overlapped.HEvent, l.stopEvent}, false, windows.INFINITE)
	if waitErr != nil {
		// 等本身没结论（句柄被换掉 / WAIT_FAILED）：在途连接状态未知，保活等待对象。
		return false, !l.reap(handle, overlapped), fmt.Errorf("hub/server: 等连接: %w", waitErr)
	}
	if acceptDecision(index, nil) == acceptClosed {
		// 关闭信号先到：撤销在途连接，句柄留给调用方关。
		return false, !l.reap(handle, overlapped), nil
	}
	var transferred uint32
	grErr := windows.GetOverlappedResult(handle, overlapped, &transferred, false)
	if errors.Is(grErr, windows.ERROR_IO_INCOMPLETE) {
		// 事件已 signal、状态仍 pending：内核的完成还没落地。这条实例**可能是真连上
		// 的**（客户端 CreateFile 已经成功），所以交给读循环验货；同时这块
		// OVERLAPPED 与事件从此不许还、不许关——晚到的完成会往它们里面写。
		return true, true, nil
	}
	// 完成已经落地（成功、或被撤销都不影响结论：事件赢了就交给读循环）。
	return true, false, nil
}

// reap 撤销这条实例上的在途连接，并给内核一个有界窗口把完成交出来。
//
// 返回 true 表示完成已经落地（OVERLAPPED 与事件可以还给系统），false 表示窗口内
// 没等到——那时调用方必须把它们保活（retireWait）：CancelIoEx 只是「请求撤销」，
// 完成回调（写 OVERLAPPED 的 IoStatus、给事件上 signal）是异步的，撤完立刻还、
// 让 Go 把那块内存给下一次 Accept 用，晚到的完成就会把新连接判错（本机实测到旧
// 操作的 STATUS_CANCELLED（0xC0000120）落到下一次 Accept 的 OVERLAPPED 上）。
func (l *pipeListener) reap(handle windows.Handle, overlapped *windows.Overlapped) bool {
	_ = windows.CancelIoEx(handle, overlapped)
	var transferred uint32
	for i := 0; i < reapPolls; i++ {
		err := windows.GetOverlappedResult(handle, overlapped, &transferred, false)
		if !errors.Is(err, windows.ERROR_IO_INCOMPLETE) {
			return true
		}
		runtime.Gosched()
		time.Sleep(reapPollDelay)
	}
	// 窗口到点也没有结论（本机实测到「事件已 signal、状态一直 PENDING」）：
	// 唯一确定的事是撤销请求已经发出，等待对象交给保活表。
	return false
}

func (l *pipeListener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	stopEvent := l.stopEvent
	pending := l.pending
	l.pending = 0
	l.mu.Unlock()
	// 先唤醒 Accept（它在等这个事件），再兜底给在途实例发 CancelIoEx。
	if stopEvent != 0 {
		_ = windows.SetEvent(stopEvent)
	}
	if pending != 0 {
		_ = windows.CancelIoEx(pending, nil)
	}
	// stopEvent 不关：Accept 此时可能正等它，关掉之后这个句柄值会被下一次
	// CreateEvent 复用，那次等待就落到别人的事件上（本机实测到 Close 之后
	// Serve 不退出、10s 后报「accept 循环或连接泄漏」）。交给保活表收着。
	retireWait(nil, stopEvent)
	return nil
}

func (l *pipeListener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

func (l *pipeListener) setPending(handle windows.Handle) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pending = handle
}

func createPipeInstance(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateNamedPipe(name,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		windows.PIPE_UNLIMITED_INSTANCES,
		pipeBufferBytes, pipeBufferBytes, 0, nil)
}

func dialPipe(ctx context.Context, path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	deadline := time.Now().Add(timeout)
	for {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return nil, fmt.Errorf("hub/server: dial %q: %w", path, err)
		}
		// 客户端也用 FILE_FLAG_OVERLAPPED：否则它自己那侧的阻塞读同样不可取消，
		// 驱动退出时会卡在 ReadFile 上（与 hub 侧同一个坑）。
		handle, err := windows.CreateFile(name,
			windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			return os.NewFile(uintptr(handle), path), nil
		}
		if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, fmt.Errorf("hub/server: dial %q: %w", path, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("hub/server: dial %q 超时 %s: %w", path, timeout, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func defaultPipePath() string { return `\\.\pipe\seelex-hub` }
