//go:build windows

package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// 本文件是「accept 循环对单次等待的结论」这条约束的判据。
//
// 现场（整包 -race，2026-11 复现）：`TestStalledObserverDoesNotDelayOtherObservers`
// 红在 `dialAndHello` 的 hello 5s 等不到回帧。把 accept 路径的每步落盘后看到的
// 因果链是：
//
//	accept connect ... connected=false err=hub/server: 连接结果: Overlapped I/O
//	  event is not in a signaled state  (ERROR_IO_INCOMPLETE)
//	→ Serve 返回错误，板子不再 Accept（早期版本）
//	→ 或者：把这条实例判成「丢了」直接丢弃（之后的版本）
//	→ 客户端那条连接成了孤儿：读既不返回数据也不返回 EOF，hello 5s 超时
//
// 关键事实是：那些「不可信的完成状态」会落在**真连上了**的实例上（客户端
// CreateFile 已经成功、hello 已经在管道里等读），所以拿它当删除依据一定丢真连接。
// 判据因此钉在决定「下一步」的那一点上：**事件说有事发生 ⇒ 交给读循环验货**，
// 完成状态不参与决策。

// TestAcceptDecisionTrustsTheEventNotTheCompletionStatus 逐个钉住实测到的完成状态：
// 只要连接事件赢了，结论必须是「交给读循环」，一次都不许丢弃。
func TestAcceptDecisionTrustsTheEventNotTheCompletionStatus(t *testing.T) {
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
			name:   "事件已 signal 但状态还是 PENDING",
			index:  windows.WAIT_OBJECT_0,
			status: windows.ERROR_IO_INCOMPLETE,
			want:   acceptConnected,
		},
		{
			// 同一个分叉的另一面：完成状态被撤销，但客户端其实已经连上了。
			name:   "完成状态被撤销",
			index:  windows.WAIT_OBJECT_0,
			status: windows.ERROR_OPERATION_ABORTED,
			want:   acceptConnected,
		},
		{
			name:   "管道坏掉",
			index:  windows.WAIT_OBJECT_0,
			status: windows.ERROR_BROKEN_PIPE,
			want:   acceptConnected,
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
		})
	}
}

// TestAcceptDecisionNeverThrowsAwayASignaledInstance 是上一条的「全词表」版本：
// 无论完成状态是什么（含契约外的普通错误），只要连接事件已 signal，就不许出现
// 「这条实例不要了」的结论——那等于把可能已经连上的客户端丢成孤儿。
func TestAcceptDecisionNeverThrowsAwayASignaledInstance(t *testing.T) {
	for _, status := range []error{
		nil,
		windows.ERROR_IO_INCOMPLETE,
		windows.ERROR_OPERATION_ABORTED,
		windows.ERROR_BROKEN_PIPE,
		windows.ERROR_NO_DATA,
		windows.ERROR_PIPE_NOT_CONNECTED,
		windows.ERROR_NOT_FOUND,
		errors.New("别的完成错误"),
	} {
		got := acceptDecision(windows.WAIT_OBJECT_0, status)
		if got != acceptConnected {
			t.Fatalf("完成状态 %v 的下一步是 %v：事件已 signal 的实例只允许交给读循环验货", status, got)
		}
	}
}

// waitPending 等到监听端真的挂上了一条在途连接（Accept 已经发了 ConnectNamedPipe）。
func waitPending(t *testing.T, l Listener) windows.Handle {
	t.Helper()
	pipe, ok := l.(*pipeListener)
	if !ok {
		t.Fatalf("Listen 返回 %T，不是 pipeListener", l)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		pipe.mu.Lock()
		pending := pipe.pending
		pipe.mu.Unlock()
		if pending != 0 {
			return pending
		}
		if time.Now().After(deadline) {
			t.Fatal("2s 内 Accept 没有挂上在途连接")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestListenerCloseKeepsItsWaitObjectsAlive 钉住「等待对象必须活得比等待者久」。
//
// 关监听端时 Accept 可能正等 stopEvent：那个句柄**不许关**。关掉之后它的值会被
// 下一次 CreateEvent 复用，Accept 的等待就落到别人的事件上——本机实测到 Serve 在
// Close 之后不退出（10s 后报「accept 循环或连接泄漏」），也实测到晚到的连接完成
// 落进新分配的事件里、把新连接判错。
func TestListenerCloseKeepsItsWaitObjectsAlive(t *testing.T) {
	path := fmt.Sprintf(`\\.\pipe\seelex-hub-test-close-%d-%d`, os.Getpid(), time.Now().UnixNano())
	l, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	pipe := l.(*pipeListener)
	stopEvent := pipe.stopEvent

	done := make(chan error, 1)
	go func() { _, err := l.Accept(); done <- err }()
	waitPending(t, l)
	retiredBefore := retiredWaitCount()
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrListenerClosed) {
			t.Fatalf("Close 之后 Accept 返回 %v want ErrListenerClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close 之后 Accept 没有退出（等待落在了被关掉/复用的句柄上）")
	}

	// 句柄还活着：manual-reset 事件已被 Close signal 过，所以这里必须是「已 signal」。
	// 被 CloseHandle 过（或已被复用）的句柄只会得到 WAIT_FAILED。
	status, err := windows.WaitForSingleObject(stopEvent, 0)
	if err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("stopEvent 句柄不再可用（status=%#x err=%v）：关掉它会让下一次等待落到别人的事件上",
			status, err)
	}
	if after := retiredWaitCount(); after <= retiredBefore {
		t.Fatalf("保活表条目 %d -> %d：被放弃的等待对象不许还给系统", retiredBefore, after)
	}
}

// TestListenerNeverDropsAConnectedClient 是这条红的端到端判据：
// 「先废弃一条在途连接，再真连一条」——真连上的那条必须被交出来并且读得通。
//
// 丢掉它意味着客户端那条连接成了孤儿：读既不返回数据也不返回 EOF。hub 侧看到的
// 就是 hello 5s 等不到回帧（backpressure_test.go:240 的那一处）。
func TestListenerNeverDropsAConnectedClient(t *testing.T) {
	const rounds = 40
	for round := 0; round < rounds; round++ {
		// 1) 制造一条被放弃的在途连接（它在内核里的完成会晚到）。
		abandonedPath := fmt.Sprintf(`\\.\pipe\seelex-hub-test-abandon-%d-%d`, os.Getpid(), round)
		abandoned, err := Listen(abandonedPath)
		if err != nil {
			t.Fatalf("round %d: Listen(abandoned): %v", round, err)
		}
		abandonedDone := make(chan error, 1)
		go func() {
			_, err := abandoned.Accept()
			abandonedDone <- err
		}()
		waitPending(t, abandoned)
		if err := abandoned.Close(); err != nil {
			t.Fatalf("round %d: Close(abandoned): %v", round, err)
		}
		select {
		case <-abandonedDone:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: Close 之后 Accept 没有退出", round)
		}

		// 2) 紧接着真连一条：这条连接必须被交出来，而且服务侧读得到客户端写的字节。
		path := fmt.Sprintf(`\\.\pipe\seelex-hub-test-connected-%d-%d`, os.Getpid(), round)
		l, err := Listen(path)
		if err != nil {
			t.Fatalf("round %d: Listen: %v", round, err)
		}
		connCh := make(chan io.ReadWriteCloser, 1)
		errCh := make(chan error, 1)
		go func() {
			conn, err := l.Accept()
			if err != nil {
				errCh <- err
				return
			}
			connCh <- conn
		}()
		client, err := Dial(context.Background(), path, 5*time.Second)
		if err != nil {
			t.Fatalf("round %d: Dial: %v", round, err)
		}
		if _, err := client.Write([]byte("hello\n")); err != nil {
			t.Fatalf("round %d: 客户端写 hello: %v", round, err)
		}
		select {
		case conn := <-connCh:
			got := make([]byte, 6)
			readDone := make(chan error, 1)
			go func() {
				_, err := io.ReadFull(conn, got)
				readDone <- err
			}()
			select {
			case err := <-readDone:
				if err != nil {
					t.Fatalf("round %d: 服务侧读不到客户端写的 hello: %v", round, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("round %d: 交出来的连接读不到客户端写的 hello（客户端就成了孤儿）", round)
			}
			if string(got) != "hello\n" {
				t.Fatalf("round %d: 服务侧读到 %q want %q", round, string(got), "hello\n")
			}
			_ = conn.Close()
		case err := <-errCh:
			t.Fatalf("round %d: 真连上的实例被 Accept 丢了: %v", round, err)
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: 真连上了却没人接：客户端 hello 会永远等不到回帧", round)
		}
		_ = client.Close()
		if err := l.Close(); err != nil {
			t.Fatalf("round %d: Close: %v", round, err)
		}
	}
}
