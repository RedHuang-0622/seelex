package frontendapp

// tui_dial_reconnect_test.go —— W1b 判据：生产唯一拨号点必须把重新拨号能力
// 交给 `driver/hubclient` 的断链自愈（reconnect.go），否则板子拆过一次连接
// 之后驱动进入终态，用户看到的 "The pipe is being closed" 永不自愈。
//
// 判据走**行为级**而不是断言 Options 字段：起一条真命名管道（复用生产同一个
// `application/hub/server` Listener 实现），用一个最小板端只回 hello /
// session.list；经 `DialDriver` 连上 → 板侧关掉这条连接 → 若重拨能力真的
// 注入了，驱动会在预算内重新 hello，并且一次普通调用（session.list）重新成功。
// 旧实现（不传 Options.Dialer）在同样步骤下断链即终态，第一次恢复调用永远失败。
//
// 这条用例只消费 `DialDriver` 的导出面，不碰 `driver/hubclient` 的内部状态：
// 恢复的事实由"板侧看见了第二次 accept + 第二次 hello"和"普通调用重新成功"
// 共同证明，而不是靠读客户端的私有字段。

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dialTestPipeSerial 让同一进程里的多次用例拿到不同的命名管道名。
var dialTestPipeSerial uint64

// dialTestPipePath 返回本平台的一条测试管道路径（与 boot/hub_* 用例同口径）。
func dialTestPipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&dialTestPipeSerial, 1)
		return fmt.Sprintf(`\\.\pipe\seelex-w1b-dial-test-%d-%d`, os.Getpid(), serial)
	}
	return filepath.Join(t.TempDir(), "seelex-w1b-dial-test.sock")
}

// dialTestBoard 是一条最小板端：每个连接一个 serve goroutine，支持"板侧强关"。
//
// 它只答应拨号链路会碰到的两件事：hello（驱动握手）与 session.list（判据里的
// 普通调用）。observer.unreg 是 Close 的尽力而为收尾，给一条正常回执即可。
type dialTestBoard struct {
	listener hubsrv.Listener

	mu      sync.Mutex
	current io.ReadWriteCloser
	conns   []io.ReadWriteCloser

	accepts int32
	hellos  int32
	closed  int32
}

func startDialTestBoard(t *testing.T, pipePath string) *dialTestBoard {
	t.Helper()
	listener, err := hubsrv.Listen(pipePath)
	if err != nil {
		t.Fatalf("hubsrv.Listen(%q): %v", pipePath, err)
	}
	board := &dialTestBoard{listener: listener}
	go board.acceptLoop()
	t.Cleanup(board.close)
	return board
}

func (b *dialTestBoard) acceptLoop() {
	for {
		conn, err := b.listener.Accept()
		if err != nil {
			return
		}
		atomic.AddInt32(&b.accepts, 1)
		b.mu.Lock()
		b.current = conn
		b.conns = append(b.conns, conn)
		b.mu.Unlock()
		go b.serve(conn)
	}
}

func (b *dialTestBoard) serve(conn io.ReadWriteCloser) {
	defer conn.Close()
	reader := contracthub.NewFrameReader(conn)
	writer := contracthub.NewFrameWriter(conn)
	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			return
		}
		var result any
		switch frame.Method {
		case contracthub.MethodHello:
			atomic.AddInt32(&b.hellos, 1)
			result = map[string]any{
				"hub": contracthub.HubUPID{
					InstallID:    "w1b-fake-board",
					ProtoVersion: contracthub.ProtoVersion,
				},
				"proto_version": contracthub.ProtoVersion,
				"server_time":   time.Now().UTC().Format(time.RFC3339),
			}
		case contracthub.MethodSessionList:
			result = map[string]any{"sessions": []any{}, "count": 0}
		case contracthub.MethodObserverUnreg:
			result = map[string]any{"observer_id": "obs", "unregistered": true}
		default:
			result = map[string]any{}
		}
		reply, err := contracthub.NewResultFrame(frame.ID, result)
		if err != nil {
			return
		}
		if err := writer.WriteFrame(reply); err != nil {
			return
		}
	}
}

// killCurrent 模拟板侧拆连接：现场就是"板子先关管道，驱动下一次写才报
// The pipe is being closed"。
func (b *dialTestBoard) killCurrent(t *testing.T) {
	t.Helper()
	b.mu.Lock()
	conn := b.current
	b.current = nil
	b.mu.Unlock()
	if conn == nil {
		t.Fatalf("板侧还没有任何连接可拆")
	}
	_ = conn.Close()
}

func (b *dialTestBoard) count(counter *int32) int {
	return int(atomic.LoadInt32(counter))
}

func (b *dialTestBoard) close() {
	if !atomic.CompareAndSwapInt32(&b.closed, 0, 1) {
		return
	}
	_ = b.listener.Close()
	b.mu.Lock()
	conns := b.conns
	b.conns = nil
	b.current = nil
	b.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

// TestDialDriverReconnectsAfterBoardClosesLink 是 W1b 的核心判据：
// 经 DialDriver 连上 → 板侧拆连接 → 预算内一次普通调用重新成功。
func TestDialDriverReconnectsAfterBoardClosesLink(t *testing.T) {
	pipePath := dialTestPipePath(t)
	board := startDialTestBoard(t, pipePath)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir:       t.TempDir(),
		PipePath:       pipePath,
		DriverID:       "w1b-reconnect-probe",
		Kind:           "tui",
		Out:            io.Discard,
		ConnectTimeout: 5 * time.Second,
		CallTimeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("DialDriver: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// 首连的一次普通调用：证明这条连接在拆之前是好的。
	callCtx, callCancel := context.WithTimeout(ctx, 2*time.Second)
	_, err = client.ListSessions(callCtx)
	callCancel()
	if err != nil {
		t.Fatalf("首连后普通调用失败: %v", err)
	}
	if hellos := board.count(&board.hellos); hellos != 1 {
		t.Fatalf("首连 hello=%d，期望 1", hellos)
	}

	// 板侧拆掉这条连接：旧实现从此进入终态。
	board.killCurrent(t)

	// 判据：预算内普通调用重新成功（重拨 + 二次 hello 都发生在 DialDriver 内部）。
	var lastErr error
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		retryCtx, retryCancel := context.WithTimeout(ctx, 500*time.Millisecond)
		_, lastErr = client.ListSessions(retryCtx)
		retryCancel()
		if lastErr == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("板侧拆连接后 10s 内普通调用从未成功（DialDriver 没有把重拨能力交给 hubclient？）：%v", lastErr)
	}

	// 恢复必须来自"重新拨了一条连接并重新握手"，而不是旧连接残留可用。
	if accepts := board.count(&board.accepts); accepts < 2 {
		t.Fatalf("恢复必须经过第二次拨号：板侧 accept 次数=%d", accepts)
	}
	if hellos := board.count(&board.hellos); hellos < 2 {
		t.Fatalf("恢复必须在新连接上重新 hello：板侧 hello 次数=%d", hellos)
	}
}
