//go:build windows

package boot

import (
	"io"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// 关连接的预算与重试间隔（只有 Windows 需要这两格，见 closePipeConn）。
const (
	// pipeCloseBudget 是"关一条板连接"最多等多久。正常情况下是一次系统调用的事
	// （微秒级）；撞上下面注释里那个竞态时才会用到这个上限。它**不是**性能参数，
	// 而是"关闭绝不无限期挂住"的硬边界。
	pipeCloseBudget = 2 * time.Second
	// pipeCloseCancelInterval 是重试 CancelIoEx 的间隔：读循环从"上一帧读完"到
	// "下一次 ReadFile 提交"之间的窗口是几百纳秒级，2ms 足够把落空的取消补上。
	pipeCloseCancelInterval = 2 * time.Millisecond
)

// pipeHandleOf 取连接底下的管道句柄（拿不到返回 0）。
//
// 用 SyscallConn().Control 而不是 File.Fd()：后者会顺手把句柄从 runtime poller 上
// 摘下来（os/file_windows.go 的 File.fd 里 DisassociateIOCP），那会让这条连接此后
// 所有的读退化成"事件等待"路径——正是本文件要绕开的那个坑。
func pipeHandleOf(conn io.ReadWriteCloser) uintptr {
	file, ok := conn.(*os.File)
	if !ok {
		return 0
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return 0
	}
	var handle uintptr
	if controlErr := raw.Control(func(h uintptr) { handle = h }); controlErr != nil {
		return 0
	}
	return handle
}

// closePipeConn 关掉一条板连接，且**不因为对端静默而挂住**。
//
// 为什么不能直接 conn.Close()（这个函数存在的唯一理由）：
//
//	宿主/驱动的读循环（hostConn.readLoop）长期挂在一次 ReadFrame 上。Windows 上
//	internal/poll.FD.Close 的收尾是"先 CancelIoEx、再等挂起的 ReadFile 返回"
//	（fd_windows.go: `runtime_Semacquire(&fd.csema)`）。读循环刚读完上一帧、下一次
//	ReadFile 还没提交的那一刻，取消会**落空**——落空的那一次之后再也没有人来取消，
//	Close 就等一个永远不会结束的读。对端（板）此刻静默，于是永久挂住。
//
//	实测（本机，150 轮真管道）：close-only 卡住 27 轮；关之前打一发 CancelIoEx
//	卡住 38 轮（取消落空的那几次它救不了）；**边等边重试 CancelIoEx 卡住 0 轮**。
//	整包 `go test ./test/ -count=1` 曾因此在 TestHostInvokeTunnelRoundTrip 上
//	挂到 9 分 56 秒（goroutine 转储：关闭方在 internal/poll.(*FD).Close，
//	读循环在 ReadFrame 的 ReadFile 上，板侧在同一连接的读上——三方互等）。
//
// 语义上什么都没变：done 早就关了（调用方在这一步之前就拿到 ErrHubClosed），
// 这里只是不再让"关闭"这一步去等对端说话。真等到预算也没解开时如实记一行日志，
// 句柄交给后台那次 Close 回收（读循环退出时它自己也会走到这里，有 once 兜着）。
func closePipeConn(conn io.Closer, handle uintptr, logf func(format string, args ...any)) {
	if conn == nil {
		return
	}
	if handle == 0 {
		_ = conn.Close()
		return
	}
	closed := make(chan struct{})
	go func() {
		_ = conn.Close()
		close(closed)
	}()
	ticker := time.NewTicker(pipeCloseCancelInterval)
	defer ticker.Stop()
	budget := time.NewTimer(pipeCloseBudget)
	defer budget.Stop()
	for {
		select {
		case <-closed:
			return
		case <-ticker.C:
			// 落空的取消在这里补上：只要读还在，这一发就能把它打断。
			_ = windows.CancelIoEx(windows.Handle(handle), nil)
		case <-budget.C:
			if logf != nil {
				logf("关闭板连接超时（%s）：挂起的读仍未被打断（对端静默），句柄交后台回收", pipeCloseBudget)
			}
			return
		}
	}
}
