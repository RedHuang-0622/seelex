//go:build windows

package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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

// acceptAction 是 accept 循环对一次「等连接」结果给出的下一步。
type acceptAction int

const (
	// acceptConnected 表示这条连接可以用来收帧了。
	acceptConnected acceptAction = iota
	// acceptClosed 表示关闭信号先到，监听端该退出了。
	acceptClosed
	// acceptLost 表示这一个实例的握手丢了（内核没交给我们可用的完成）：
	// 换一个实例继续接。**不许**把它当监听端故障——那会把整块板打死，
	// 之后所有驱动的 hello 都等不到回帧。
	acceptLost
	// acceptFatal 表示这一轮没救，错误要上报给 Serve。
	acceptFatal
)

// acceptDecision 把「谁先醒（index）」与「这次连接的完成状态（status）」翻译成下一步。
//
// 单独抽出来是因为这台机器上那对读数真的会分叉：整包 -race 下实测到
// index == WAIT_OBJECT_0（连接事件已 signal）但 GetOverlappedResult 报
// ERROR_IO_INCOMPLETE，同时 CancelIoEx 回 ERROR_NOT_FOUND（内核根本没有在途
// 操作）。三者互相矛盾 ⇒ 这一次实例的完成不可信，退掉的只能是这一个实例。
func acceptDecision(index uint32, status error) acceptAction {
	if index != windows.WAIT_OBJECT_0 {
		return acceptClosed
	}
	if status == nil {
		return acceptConnected
	}
	return acceptFatal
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
		connected, connectErr := l.connect(handle, overlapped)
		l.setPending(0)
		_ = windows.CloseHandle(event)
		if connectErr != nil {
			return nil, connectErr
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
// 返回 (false, nil) 表示「被关闭信号打断」，不是错误——那是正常退出路径。
func (l *pipeListener) connect(handle windows.Handle, overlapped *windows.Overlapped) (bool, error) {
	err := windows.ConnectNamedPipe(handle, overlapped)
	switch {
	case err == nil:
		// 立刻连上（OVERLAPPED 存在但内核同步完成）。
		return true, nil
	case errors.Is(err, windows.ERROR_PIPE_CONNECTED):
		// 客户端抢在 ConnectNamedPipe 之前连上了，属正常。
		return true, nil
	case errors.Is(err, windows.ERROR_IO_PENDING):
		// 正常路径：等「连接完成」或「关闭信号」。
	default:
		_ = windows.CancelIoEx(handle, overlapped)
		return false, fmt.Errorf("hub/server: connect pipe: %w", err)
	}
	index, waitErr := windows.WaitForMultipleObjects(
		[]windows.Handle{overlapped.HEvent, l.stopEvent}, false, windows.INFINITE)
	if waitErr != nil {
		_ = windows.CancelIoEx(handle, overlapped)
		return false, fmt.Errorf("hub/server: 等连接: %w", waitErr)
	}
	var transferred uint32
	if index != windows.WAIT_OBJECT_0 {
		// 关闭信号先到：撤销在途连接并回收，句柄留给调用方关。
		_ = windows.CancelIoEx(handle, overlapped)
		_ = windows.GetOverlappedResult(handle, overlapped, &transferred, false)
		return false, nil
	}
	grErr := windows.GetOverlappedResult(handle, overlapped, &transferred, false)
	switch acceptDecision(index, grErr) {
	case acceptConnected:
		return true, nil
	case acceptClosed:
		return false, nil
	}
	if err := grErr; err != nil {
		return false, fmt.Errorf("hub/server: 连接结果: %w", err)
	}
	return true, nil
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
	if stopEvent != 0 {
		_ = windows.CloseHandle(stopEvent)
	}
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
