//go:build windows

package server

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

// 本文件是「accept 循环不许被单个实例的握手异常打死」这条约束的判据。
//
// 现场（整包 -race，2026-11 复现）：`TestStalledObserverDoesNotDelayOtherObservers`
// 红在 `dialAndHello` 的 hello 5s 等不到回帧。把 accept 路径的每步落盘后看到的
// 因果链是：
//
//	accept connect ... connected=false err=hub/server: 连接结果: Overlapped I/O
//	  event is not in a signaled state
//	→ Serve 返回错误，板子不再 Accept
//	→ 之后每一条驱动连接都没人接，hello 5s 超时（这就是用例红的那一处）
//
// 所以判据打在决定「下一步」的那一点上：事件已 signal 的读数与完成状态的读数
// 分叉时，退掉的只能是这一个实例，不是整块板。

func TestAcceptDecisionDoesNotKillTheBoardForALostCompletion(t *testing.T) {
	cases := []struct {
		name   string
		index  uint32
		status error
		want   acceptAction
	}{
		{
			name:   "正常连上",
			index:  windows.WAIT_OBJECT_0,
			status: nil,
			want:   acceptConnected,
		},
		{
			// 本机实测的那一对分叉读数：事件说连上、状态说还没完成。
			// 交给读循环判（真连上会读到 hello，没连上会立刻报错退出这条连接），
			// 不许上抛成「监听端故障」。
			name:   "事件已 signal 但状态还是 PENDING",
			index:  windows.WAIT_OBJECT_0,
			status: windows.ERROR_IO_INCOMPLETE,
			want:   acceptConnected,
		},
		{
			name:   "连接被撤销",
			index:  windows.WAIT_OBJECT_0,
			status: windows.ERROR_OPERATION_ABORTED,
			want:   acceptLost,
		},
		{
			name:   "管道坏掉",
			index:  windows.WAIT_OBJECT_0,
			status: windows.ERROR_BROKEN_PIPE,
			want:   acceptLost,
		},
		{
			name:   "关闭信号先到",
			index:  windows.WAIT_OBJECT_0 + 1,
			status: nil,
			want:   acceptClosed,
		},
		{
			name:   "关闭信号先到且连接状态未知",
			index:  windows.WAIT_OBJECT_0 + 1,
			status: windows.ERROR_IO_INCOMPLETE,
			want:   acceptClosed,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := acceptDecision(c.index, c.status)
			if got != c.want {
				t.Fatalf("acceptDecision(%#x, %v) = %v want %v", c.index, c.status, got, c.want)
			}
			if got == acceptFatal {
				t.Fatalf("acceptDecision(%#x, %v) 上抛成致命错误：accept 循环会退出、整块板不再接连接", c.index, c.status)
			}
		})
	}
}

// TestAcceptDecisionNeverReturnsFatalForOneInstance 断言「单个实例出错」这一族
// 永远不会走成致命错误：任何完成状态要么能连（交给读循环），要么换实例重试。
func TestAcceptDecisionNeverReturnsFatalForOneInstance(t *testing.T) {
	for _, status := range []error{
		windows.ERROR_IO_INCOMPLETE,
		windows.ERROR_OPERATION_ABORTED,
		windows.ERROR_BROKEN_PIPE,
		windows.ERROR_NO_DATA,
		windows.ERROR_PIPE_NOT_CONNECTED,
		errors.New("别的完成错误"),
	} {
		if got := acceptDecision(windows.WAIT_OBJECT_0, status); got == acceptFatal {
			t.Fatalf("完成状态 %v 被当成致命错误：一次坏实例就会打死整块板", status)
		}
	}
}
