package test

// driver_session_lifecycle_test.go —— M2 判据：会话生命周期的**命令面**也必须只经帧。
//
// 本条与 driver_ports_test.go 是同一句式：一条真的驱动连接对着一个真的 hub
// （真存储、真租约），跑完 create → pin → unpin → evict → resume 五步，每一步都
// 断言"板子回执里的事实"与"随后列表里的事实"一致。
//
// 为什么值得单独写一条：这五个方法此前**板子服务、驱动不实现**（端口上有声明，
// 线上无人调用）。只测"能编过"证明不了任何事，必须证明"帧出去、事实回来"。

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// startDriverBoard 起一块真 hub 并接上一条驱动连接（lifecycle 判据专用）。
func startDriverBoard(t *testing.T) (client *hubclient.Client, pipePath, stateDir string) {
	t.Helper()
	stateDir = t.TempDir()
	dataRoot := t.TempDir()
	seedDriverSessions(t, dataRoot)

	pipePath = driverPipePath(t)
	app, err := boot.RunHub(boot.HubOptions{
		Version:   "session-lifecycle-test",
		Out:       io.Discard,
		StateDir:  stateDir,
		PipePath:  pipePath,
		StorePath: filepath.Join(dataRoot, "sessions"),
		BootID:    "boot-session-lifecycle-test",
		Now:       time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("驱动连板失败: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分驱动连接失败: %v", splitErr)
	}
	client, err = hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: boot.DeriveInstallID(stateDir),
		DriverID:  "seelex-tui",
		Kind:      "tui",
	})
	if err != nil {
		t.Fatalf("驱动 hello 失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, pipePath, stateDir
}

// TestDriverSessionLifecycleOverHubPipe —— create / pin / unpin / evict / resume 五步。
func TestDriverSessionLifecycleOverHubPipe(t *testing.T) {
	client, pipePath, stateDir := startDriverBoard(t)
	ctx := context.Background()

	// 这一格必须**从聚合体折出来**才算接线（D17）：`boot.DriverPorts` 里字段有了、
	// 折出来是 nil、或者折出来发不出帧，三种都是"看起来接了"。台账判据在
	// `driver_ports_grade_test.go`，这里钉"折出来的那一格真能跑帧"。
	ports := boot.DriverPortsFromClient(client)
	if ports.Lifecycle == nil {
		t.Fatalf("boot.DriverPorts.Lifecycle 是 nil：会话生命周期的命令面没接进聚合体")
	}

	// ---- 1) create：回执是索引里那一行，不是驱动自己拼的 ----
	created, err := ports.Lifecycle.CreateSession(ctx, port.CreateSessionRequest{
		SessionID: "sess-new", Title: "新建会话",
	})
	if err != nil {
		t.Fatalf("session.create: %v", err)
	}
	if !created.Created {
		t.Fatalf("session.create 回执 created=false: %+v", created)
	}
	if created.Session.SessionID != "sess-new" || created.Session.Title != "新建会话" {
		t.Fatalf("回执里的会话行不符: %+v", created.Session)
	}
	if created.Session.State == "" {
		t.Fatalf("回执里的会话行没有状态（驱动就没法渲染）: %+v", created.Session)
	}
	t.Logf("session.create → %+v", created.Session)

	// ---- 2) 同 ID 再 create：板子不覆盖，必须明确拒绝（不是静默成功）----
	if _, err := client.CreateSession(ctx, port.CreateSessionRequest{SessionID: "sess-new"}); err == nil {
		t.Fatalf("重复 create 应当被拒绝")
	} else if code := hubclient.CodeOf(err); code != contracthub.ErrCodeSessionBusy {
		t.Fatalf("重复 create 的错误码应为 %q，实际 %q（%v）", contracthub.ErrCodeSessionBusy, code, err)
	}

	// ---- 3) pin / unpin：回执里的行就是改完之后的那一行 ----
	pinned, err := client.SetSessionPinned(ctx, "sess-new", true)
	if err != nil {
		t.Fatalf("session.pin: %v", err)
	}
	if !pinned.Pinned || pinned.Session.SessionID != "sess-new" {
		t.Fatalf("pin 回执不符: %+v", pinned)
	}
	unpinned, err := client.SetSessionPinned(ctx, "sess-new", false)
	if err != nil {
		t.Fatalf("session.unpin: %v", err)
	}
	if unpinned.Pinned {
		t.Fatalf("unpin 之后 pinned 仍为 true: %+v", unpinned)
	}
	t.Logf("pin → pinned=%v；unpin → pinned=%v", pinned.Pinned, unpinned.Pinned)

	// ---- 4) evict：释放驻留但不删记录（列表里还在）----
	evicted, err := client.EvictSession(ctx, "sess-new")
	if err != nil {
		t.Fatalf("session.evict: %v", err)
	}
	if !evicted.Evicted {
		t.Fatalf("evict 回执 evicted=false: %+v", evicted)
	}
	if evicted.State == "" {
		t.Fatalf("evict 回执没有状态: %+v", evicted)
	}
	sessions, err := client.ListSessions(ctx)
	if err != nil {
		t.Fatalf("session.list: %v", err)
	}
	var found *port.SessionSummary
	for index := range sessions {
		if sessions[index].SessionID == "sess-new" {
			found = &sessions[index]
		}
	}
	if found == nil {
		t.Fatalf("evict 之后会话从列表里消失了（evict 不是 delete）: %+v", sessions)
	}
	if found.State != evicted.State {
		t.Fatalf("回执状态 %q 与列表状态 %q 不一致（两份事实漂了）", evicted.State, found.State)
	}
	t.Logf("session.evict → state=%s，列表里仍在且状态一致", evicted.State)

	// ---- 5) resume：有活宿主时状态进 active，epoch 由板子分配 ----
	host := dialFakeHost(t, pipePath, stateDir)
	upid := host.register("sess-one")
	resumed, err := client.ResumeSession(ctx, "sess-one")
	if err != nil {
		t.Fatalf("session.resume: %v", err)
	}
	if resumed.SessionID != "sess-one" || resumed.Epoch == 0 {
		t.Fatalf("resume 回执不符: %+v", resumed)
	}
	if resumed.State != string(contracthub.SessionStateActive) {
		t.Fatalf("resume 后状态应为 active，实际 %q", resumed.State)
	}
	if resumed.Epoch != upid.Epoch {
		t.Fatalf("resume 的 epoch=%d 与宿主租约 epoch=%d 不一致（两份写权）", resumed.Epoch, upid.Epoch)
	}
	t.Logf("session.resume → state=%s epoch=%d（与租约一致）", resumed.State, resumed.Epoch)

	// ---- 6) 负向：不存在的会话必须明确失败，而不是"当作成功" ----
	if _, err := client.ResumeSession(ctx, "sess-missing"); err == nil {
		t.Fatalf("resume 不存在的会话应当失败")
	} else if code := hubclient.CodeOf(err); code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("resume 不存在的会话错误码应为 %q，实际 %q（%v）", contracthub.ErrCodeSessionNotFound, code, err)
	}
}
