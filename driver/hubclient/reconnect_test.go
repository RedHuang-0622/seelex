package hubclient

// reconnect_test.go —— W1 A 的判据（断链自愈）。
//
// 现场顺序：板子先拆连接 → 驱动下一次写才报 pipe-closed。旧实现此后永不自愈。
// 本文件用 in-memory pipe + fake Dialer 钉住四件事：
//
//	(a) 在途调用得到可区分的 ErrLinkLost（不是 ErrClosed，也不是空数据）；
//	(b) 断链后自动重拨一次并重新 hello（不多拨、不重复 hello）；
//	(c) 恢复后一次普通调用成功，旧推送通道不关且还能收帧；
//	(d) 断链期间并发 10 个调用不 panic，且都明确可重试。

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// reconnectHub 是一条内存板子：每个连接一个 serve goroutine，支持"板侧强关"。
type reconnectHub struct {
	t *testing.T

	mu        sync.Mutex
	hellos    int
	registers int
	dials     int
	current   net.Conn

	historyStarted chan struct{}
	releaseHistory chan struct{}
	// dialGate 非 nil 时 Dial 先等它打开（用来把"重拨期间"这段窗口钉住）。
	dialGate <-chan struct{}
}

func newReconnectHub(t *testing.T) *reconnectHub {
	return &reconnectHub{
		t:              t,
		historyStarted: make(chan struct{}, 4),
		releaseHistory: make(chan struct{}),
	}
}

// Dial implements Dialer：每次拨号建一对新的 net.Pipe 并起服务端循环。
func (hub *reconnectHub) Dial(ctx context.Context) (Link, error) {
	if hub.dialGate != nil {
		select {
		case <-hub.dialGate:
		case <-ctx.Done():
			return Link{}, ctx.Err()
		}
	}
	clientConn, serverConn := net.Pipe()
	hub.mu.Lock()
	hub.dials++
	hub.current = serverConn
	hub.mu.Unlock()
	go hub.serve(serverConn)
	return Link{
		Read: clientConn, Write: clientConn,
		Close: func() error { return clientConn.Close() },
	}, nil
}

// kill 模拟板侧拆连接（先拆，驱动下一次写才报错）。
func (hub *reconnectHub) kill() {
	hub.mu.Lock()
	conn := hub.current
	hub.current = nil
	hub.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (hub *reconnectHub) count(field *int) int {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return *field
}

func (hub *reconnectHub) serve(conn net.Conn) {
	defer conn.Close()
	reader := contracthub.NewFrameReader(conn)
	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			return
		}
		switch frame.Method {
		case contracthub.MethodHello:
			hub.mu.Lock()
			hub.hellos++
			hub.mu.Unlock()
			hub.reply(conn, frame.ID, map[string]any{
				"hub":           contracthub.HubUPID{InstallID: "fake"},
				"proto_version": contracthub.ProtoVersion,
				"server_time":   time.Now().UTC().Format(time.RFC3339),
			})
		case contracthub.MethodObserverRegister:
			hub.mu.Lock()
			hub.registers++
			hub.mu.Unlock()
			hub.reply(conn, frame.ID, map[string]any{
				"observer_id": "obs", "registered": true, "queue_cap": 8,
			})
		case contracthub.MethodSessionList:
			hub.reply(conn, frame.ID, map[string]any{"sessions": []any{}, "count": 0})
		case contracthub.MethodSessionHistory:
			// 故意不回：模拟"回执还没到，板侧先把连接拆了"。
			select {
			case hub.historyStarted <- struct{}{}:
			default:
			}
			<-hub.releaseHistory
			hub.reply(conn, frame.ID, map[string]any{"session_id": "s-1", "rows": []any{}})
		case contracthub.MethodObserverUnreg:
			hub.reply(conn, frame.ID, map[string]any{"observer_id": "obs", "unregistered": true})
		default:
			hub.reply(conn, frame.ID, map[string]any{})
		}
	}
}

func (hub *reconnectHub) reply(conn net.Conn, id string, result any) {
	frame, err := contracthub.NewResultFrame(id, result)
	if err != nil {
		return
	}
	line, err := contracthub.EncodeFrame(frame)
	if err != nil {
		return
	}
	_, _ = conn.Write(append(line, '\n'))
}

// push 从板侧推一条 event 帧（重拨后验证旧通道仍可用）。
func (hub *reconnectHub) push(sessionID string, seq uint64, kind string) {
	hub.mu.Lock()
	conn := hub.current
	hub.mu.Unlock()
	if conn == nil {
		hub.t.Errorf("push 时没有当前连接")
		return
	}
	params, _ := json.Marshal(map[string]any{
		"session_id": sessionID, "seq": seq,
		"payload": map[string]any{"kind": kind, "payload": nil},
	})
	line, err := contracthub.EncodeFrame(contracthub.Frame{
		V: contracthub.ProtoVersion, Method: contracthub.MethodEvent, Params: params,
	})
	if err != nil {
		hub.t.Errorf("EncodeFrame(event): %v", err)
		return
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		hub.t.Logf("push 写失败（连接可能已收尾）: %v", err)
	}
}

// waitForWithBudget 是判据的同步点（等条件成立，不是睡固定时间）。
func waitForWithBudget(t *testing.T, what string, budget time.Duration, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s 在 %s 内没有发生", what, budget)
}

// testDialOptions 是自愈客户端的统一装配（退避压到 10ms，判据不等墙钟）。
func testDialOptions(link Link, hub *reconnectHub) Options {
	return Options{
		Link: link, Dialer: hub, InstallID: "reconnect-test", Kind: "gui",
		CallTimeout: 2 * time.Second, ReconnectBackoff: 10 * time.Millisecond,
	}
}

func testObserverOptions() port.ObservationOptions {
	return port.ObservationOptions{
		ObserverID: "obs-1", DriverID: "d-1", Kind: "gui",
		SessionIDs: []string{"s-1", boardStreamSessionIDForTest}, QueueCap: 8,
	}
}

const boardStreamSessionIDForTest = "@board"

// TestClientReconnectsAndReplaysObserverAfterLinkLoss 覆盖 (b)(c)：
// 强关 → 单次重拨 + 二次 hello + 观察者重放 → 普通调用成功、推送通道仍在。
func TestClientReconnectsAndReplaysObserverAfterLinkLoss(t *testing.T) {
	hub := newReconnectHub(t)
	first, err := hub.Dial(context.Background())
	if err != nil {
		t.Fatalf("首拨: %v", err)
	}
	client, err := Dial(testDialOptions(first, hub))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	pushes, err := client.Observe(context.Background(), testObserverOptions())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if hub.count(&hub.hellos) != 1 || hub.count(&hub.registers) != 1 {
		t.Fatalf("首连 hello=%d register=%d，期望各 1", hub.count(&hub.hellos), hub.count(&hub.registers))
	}

	// 板侧强关：这就是现场"板子先拆连接"的那一下。
	hub.kill()

	waitForWithBudget(t, "自动重拨并恢复可用", 3*time.Second, func() bool {
		return client.linkIsUp() && hub.count(&hub.dials) >= 2
	})
	waitForWithBudget(t, "观察者重放（第二次 register）", 3*time.Second, func() bool {
		return hub.count(&hub.registers) >= 2
	})

	// 只重拨一次、只 hello 两次：不许两个监督者/两个 readLoop 各连一遍。
	if dials, hellos := hub.count(&hub.dials), hub.count(&hub.hellos); dials != 2 || hellos != 2 {
		t.Fatalf("一次断链只许重拨一次、hello 两次，实得 dials=%d hellos=%d", dials, hellos)
	}

	// (c) 恢复后普通调用成功。
	if _, err := client.ListSessions(context.Background()); err != nil {
		t.Fatalf("重拨后普通调用仍失败: %v", err)
	}

	// (c) 旧推送通道不关，且还能收帧：上层消费者不需要换通道。
	hub.push("s-1", 1, "turn.started")
	select {
	case push, ok := <-pushes:
		if !ok {
			t.Fatal("重拨不该关闭推送通道（上层还在消费同一条流）")
		}
		if push.Method != contracthub.MethodEvent || push.SessionID != "s-1" || push.Seq != 1 {
			t.Fatalf("重拨后的推送帧不对: %+v", push)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("重拨后 2s 内没收到推送帧")
	}
}

// TestInFlightCallGetsErrLinkLost 覆盖 (a)：
// 板侧强关时在途调用必须得到 ErrLinkLost，不是 ErrClosed、不是空数据。
func TestInFlightCallGetsErrLinkLost(t *testing.T) {
	hub := newReconnectHub(t)
	first, err := hub.Dial(context.Background())
	if err != nil {
		t.Fatalf("首拨: %v", err)
	}
	client, err := Dial(testDialOptions(first, hub))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		close(hub.releaseHistory)
		_ = client.Close()
	})

	failure := make(chan error, 1)
	go func() {
		_, callErr := client.History(context.Background(), "s-1", 0, 10)
		failure <- callErr
	}()
	select {
	case <-hub.historyStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("History 请求没有到达板侧")
	}

	hub.kill()

	select {
	case callErr := <-failure:
		if !errors.Is(callErr, ErrLinkLost) {
			t.Fatalf("在途调用错误 = %v，期望 errors.Is(err, ErrLinkLost)", callErr)
		}
		if errors.Is(callErr, ErrClosed) {
			t.Fatalf("断链不得复用 ErrClosed（上层无法判断可重试）: %v", callErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("在途调用没有在断链后被唤醒")
	}
}

// TestConcurrentCallsDuringRedialFailFastWithoutPanic 覆盖 (d)：
// 断链/重拨期间并发 10 个调用快速失败（ErrLinkLost），不 panic、不挂住；
// 放行重拨后一次普通调用成功。
func TestConcurrentCallsDuringRedialFailFastWithoutPanic(t *testing.T) {
	hub := newReconnectHub(t)
	gate := make(chan struct{})
	hub.dialGate = gate
	closed := false
	t.Cleanup(func() {
		if !closed {
			close(gate)
		}
	})

	// 首连不经 gate：先临时置 nil 拨一次，再把 gate 装上。
	hub.dialGate = nil
	first, err := hub.Dial(context.Background())
	if err != nil {
		t.Fatalf("首拨: %v", err)
	}
	hub.dialGate = gate
	client, err := Dial(testDialOptions(first, hub))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	hub.kill()
	waitForWithBudget(t, "进入断链态", 2*time.Second, func() bool { return !client.linkIsUp() })

	var wg sync.WaitGroup
	results := make([]error, 10)
	for index := 0; index < len(results); index++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, results[slot] = client.ListSessions(context.Background())
		}(index)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("重拨期间并发调用挂住了：必须快速失败并明确可重试")
	}
	for index, callErr := range results {
		if !errors.Is(callErr, ErrLinkLost) {
			t.Fatalf("第 %d 个并发调用错误 = %v，期望 ErrLinkLost", index, callErr)
		}
		if strings.Contains(callErr.Error(), "panic") {
			t.Fatalf("第 %d 个并发调用出现 panic 痕迹: %v", index, callErr)
		}
	}

	close(gate)
	closed = true
	waitForWithBudget(t, "放行重拨后恢复", 3*time.Second, func() bool { return client.linkIsUp() })
	if _, err := client.ListSessions(context.Background()); err != nil {
		t.Fatalf("恢复后的普通调用失败: %v", err)
	}
}
