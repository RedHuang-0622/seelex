package hubclient

// observer_lifecycle_test.go —— 同一条连接上的观察者注册/注销必须串行：
// 注销在途时另一次 Observe 不得抢先生效（否则它会在旧注销完成后留下
// ErrObserverTaken，主订阅退化成死流）。用可控的内存管道复现该竞态。

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type observerLifecycleHub struct {
	conn net.Conn

	writeMu sync.Mutex

	unregisterSeen chan struct{}
	releaseUnreg   chan struct{}
	registerSeen   chan struct{}
}

func startObserverLifecycleHub(t *testing.T) (*observerLifecycleHub, *Client) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	hub := &observerLifecycleHub{
		conn:           serverConn,
		unregisterSeen: make(chan struct{}, 4),
		releaseUnreg:   make(chan struct{}),
		registerSeen:   make(chan struct{}, 4),
	}
	go hub.serve()
	client, err := Dial(Options{
		Link:        Link{Read: clientConn, Write: clientConn, Close: clientConn.Close},
		InstallID:   "observer-lifecycle-test",
		Kind:        "gui",
		CallTimeout: 3 * time.Second,
	})
	if err != nil {
		_ = serverConn.Close()
		t.Fatalf("Dial: %v", err)
	}
	return hub, client
}

func (hub *observerLifecycleHub) serve() {
	reader := contracthub.NewFrameReader(hub.conn)
	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			return
		}
		if frame.IsRequest() {
			go hub.handle(frame)
		}
	}
}

func (hub *observerLifecycleHub) handle(frame contracthub.Frame) {
	switch frame.Method {
	case contracthub.MethodHello:
		hub.reply(frame.ID, map[string]any{
			"hub":           contracthub.HubUPID{InstallID: "fake"},
			"proto_version": contracthub.ProtoVersion,
			"server_time":   time.Now().UTC().Format(time.RFC3339),
		})
	case contracthub.MethodObserverRegister:
		hub.registerSeen <- struct{}{}
		hub.reply(frame.ID, map[string]any{
			"observer_id": "obs", "registered": true, "queue_cap": 8,
		})
	case contracthub.MethodObserverUnreg:
		hub.unregisterSeen <- struct{}{}
		<-hub.releaseUnreg
		hub.reply(frame.ID, map[string]any{"observer_id": "obs", "unregistered": true})
	default:
		hub.reply(frame.ID, map[string]any{})
	}
}

func (hub *observerLifecycleHub) reply(id string, result any) {
	frame, err := contracthub.NewResultFrame(id, result)
	if err != nil {
		return
	}
	line, err := contracthub.EncodeFrame(frame)
	if err != nil {
		return
	}
	hub.writeMu.Lock()
	_, _ = hub.conn.Write(append(line, '\n'))
	hub.writeMu.Unlock()
}

func TestObserveWaitsForInFlightUnobserve(t *testing.T) {
	hub, client := startObserverLifecycleHub(t)
	releaseOnce := sync.OnceFunc(func() { close(hub.releaseUnreg) })
	t.Cleanup(func() {
		releaseOnce()
		_ = client.Close()
		_ = hub.conn.Close()
	})

	options := port.ObservationOptions{ObserverID: "obs", DriverID: "d", Kind: "gui", QueueCap: 8}
	if _, err := client.Observe(context.Background(), options); err != nil {
		t.Fatalf("首次 Observe: %v", err)
	}
	// 消费掉首次 register 信号。
	select {
	case <-hub.registerSeen:
	default:
	}

	unobserved := make(chan error, 1)
	go func() { unobserved <- client.Unobserve(context.Background()) }()
	select {
	case <-hub.unregisterSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("observer.unregister 没有到达板侧")
	}

	observed := make(chan error, 1)
	go func() {
		_, err := client.Observe(context.Background(), options)
		observed <- err
	}()

	// 注销回执尚未放行：第二次注册不得抢跑。
	select {
	case <-hub.registerSeen:
		releaseOnce()
		<-unobserved
		t.Fatal("Unobserve 在途时 Observe 抢先注册（同连接观察者生命周期未串行）")
	case err := <-observed:
		releaseOnce()
		<-unobserved
		t.Fatalf("Unobserve 在途时 Observe 提前返回: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	releaseOnce()
	select {
	case err := <-unobserved:
		if err != nil {
			t.Fatalf("Unobserve: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Unobserve 未返回")
	}
	select {
	case err := <-observed:
		if err != nil {
			t.Fatalf("注销完成后的 Observe: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("注销完成后的 Observe 未返回")
	}
	select {
	case <-hub.registerSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("observer.register 没有在新连接状态下发出")
	}
}
