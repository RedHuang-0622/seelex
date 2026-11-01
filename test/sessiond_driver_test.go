package test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// 本文件是 wi-p2-host 的测试支架：一个**真的**驱动（走命名管道、走 JSONL 帧），
// 以及一个本机数据根。判据 1/4/5/6 都要求"经管道"，所以这里不做进程内直连。

// testDriver 是一条驱动连接（hello + 命令 + 推送收件箱）。
type testDriver struct {
	t       *testing.T
	conn    io.ReadWriteCloser
	extra   io.Closer
	reader  *contracthub.FrameReader
	writer  *contracthub.FrameWriter
	mu      sync.Mutex
	nextID  uint64
	replies map[string]chan contracthub.Frame
	pushes  chan contracthub.Frame
	done    chan struct{}
	err     error
}

// dialTestDriver 连上板并完成 hello。
func dialTestDriver(t *testing.T, pipePath, stateDir, driverID string) *testDriver {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("连板失败 pipe=%s: %v", pipePath, err)
	}
	// 读写分句柄（Windows 上同一句柄并发读写在 internal/poll 会踩共享偏移）。
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分连接句柄失败: %v", splitErr)
	}
	driver := &testDriver{
		t: t, conn: conn, extra: writeExtra, reader: contracthub.NewFrameReader(readSide),
		writer:  contracthub.NewFrameWriter(writeSide),
		replies: make(map[string]chan contracthub.Frame), pushes: make(chan contracthub.Frame, 256),
		done: make(chan struct{}),
	}
	go driver.readLoop()
	t.Cleanup(func() {
		if driver.extra != nil {
			_ = driver.extra.Close()
		}
		_ = driver.conn.Close()
	})
	if _, err := driver.call(contracthub.MethodHello, map[string]any{
		"install_id":   installID(stateDir),
		"driver_id":    driverID,
		"expected_hub": nil,
	}); err != nil {
		t.Fatalf("hello 失败: %v", err)
	}
	return driver
}

// installID 与 hub 同一算法（由 stateDir 派生；只此一处转发）。
func installID(stateDir string) string { return boot.DeriveInstallID(stateDir) }

func (d *testDriver) readLoop() {
	for {
		frame, err := d.reader.ReadFrame()
		if err != nil {
			d.mu.Lock()
			if d.err == nil {
				d.err = err
			}
			d.mu.Unlock()
			close(d.done)
			return
		}
		if frame.IsRequest() {
			select {
			case d.pushes <- frame:
			default:
			}
			continue
		}
		d.mu.Lock()
		waiter := d.replies[frame.ID]
		delete(d.replies, frame.ID)
		d.mu.Unlock()
		if waiter != nil {
			select {
			case waiter <- frame:
			default:
			}
		}
	}
}

// call 发一条命令并等回执。
func (d *testDriver) call(method string, params any) (contracthub.Frame, error) {
	d.mu.Lock()
	d.nextID++
	id := fmt.Sprintf("d%d", d.nextID)
	waiter := make(chan contracthub.Frame, 1)
	d.replies[id] = waiter
	d.mu.Unlock()
	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		return contracthub.Frame{}, err
	}
	if err := d.writer.WriteFrame(frame); err != nil {
		return contracthub.Frame{}, err
	}
	select {
	case reply := <-waiter:
		if reply.Error != nil {
			return reply, reply.Error
		}
		return reply, nil
	case <-d.done:
		return contracthub.Frame{}, fmt.Errorf("连接已断")
	case <-time.After(10 * time.Second):
		return contracthub.Frame{}, fmt.Errorf("%s 等回执超时", method)
	}
}

// nextPush 取下一条推送（超时返回空）。
func (d *testDriver) nextPush(timeout time.Duration) (contracthub.Frame, bool) {
	select {
	case frame := <-d.pushes:
		return frame, true
	case <-d.done:
		return contracthub.Frame{}, false
	case <-time.After(timeout):
		return contracthub.Frame{}, false
	}
}

// eventKind 从 event 推送的 payload 里取宿主事件种类。
func eventKind(t *testing.T, frame contracthub.Frame) string {
	t.Helper()
	if frame.Method != contracthub.MethodEvent {
		return ""
	}
	var params struct {
		Seq     uint64          `json:"seq"`
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("解析 event 推送失败: %v", err)
	}
	var hostEvent struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(params.Payload, &hostEvent); err != nil {
		t.Fatalf("解析宿主事件失败: %v", err)
	}
	return hostEvent.Kind
}

// registerObserver 登记观察者（只收 event）。
func (d *testDriver) registerObserver(observerID string) {
	d.t.Helper()
	if _, err := d.call(contracthub.MethodObserverRegister, map[string]any{
		"observer_id": observerID,
		"driver_id":   observerID,
		"kind":        "driver",
		"kinds":       []string{contracthub.MethodEvent},
		"queue_cap":   64,
	}); err != nil {
		d.t.Fatalf("observer.register 失败: %v", err)
	}
	// 注册后第一帧是 synced（没有历史）。
	if frame, ok := d.nextPush(5 * time.Second); !ok || frame.Method != contracthub.MethodSynced {
		d.t.Fatalf("注册后应先收到 synced，实际: %+v ok=%v", frame.Method, ok)
	}
}

// collectEvents 收集到满足 stop 为止的 event 推送（返回 kind 序列与 seq 序列）。
func (d *testDriver) collectEvents(timeout time.Duration, stop func(kinds []string) bool) ([]string, []uint64) {
	d.t.Helper()
	var kinds []string
	var seqs []uint64
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		frame, ok := d.nextPush(200 * time.Millisecond)
		if !ok {
			if stop != nil && stop(kinds) {
				return kinds, seqs
			}
			continue
		}
		if frame.Method != contracthub.MethodEvent {
			continue
		}
		var params struct {
			Seq uint64 `json:"seq"`
		}
		_ = frame.DecodeParams(&params)
		kinds = append(kinds, eventKind(d.t, frame))
		seqs = append(seqs, params.Seq)
		if stop != nil && stop(kinds) {
			return kinds, seqs
		}
	}
	return kinds, seqs
}

// leaseArbiterOn 打开数据根上的持久 epoch 仲裁器（测试与 hub 同源）。
func leaseArbiterOn(t *testing.T, dataRoot string) *store.LeaseArbiter {
	t.Helper()
	config, err := storesession.Config{}.Normalize(dataRoot)
	if err != nil {
		t.Fatalf("规范化数据根失败: %v", err)
	}
	return store.NewLeaseArbiter(store.NewLeaseEpochStore(config.Path))
}
