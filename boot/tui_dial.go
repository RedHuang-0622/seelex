package boot

// tui_dial.go 是驱动侧**唯一的拨号点**：把"板上在哪 / 拆双工 / install_id"这三件
// 平台与安装知识留在装配层，`driver/hubclient` 只吃一条已经连上的双工字节流。
//
// 为什么必须在这一层：Windows 命名管道的拆双工是句柄复制（`hubsrv.SplitDuplex`），
// 同一 poll.FD 上读写会踩共享偏移；这段知识一旦下沉到 hubclient，`application/hub/server`
// 就会被拖进驱动二进制，`driver/` 的依赖闭环当场破掉（判据见
// `test/driver_imports_test.go`）。

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

// TUIHubDialOptions 是一次驱动拨号的输入。
type TUIHubDialOptions struct {
	// StateDir 是 install_id 与 endpoint 的派生根（与 hub 的 --state-dir 同口径）。
	StateDir string
	// PipePath 覆盖发现文件里的管道（测试与多安装联调用）；空 = 读 endpoint。
	PipePath string
	DriverID string
	Kind     string
	// BuildID 是这次拨号所在二进制的构建标识（装配层传 internal/buildinfo.Version）。
	// 它随 observer.register 报给板子，喂 board.state.frontends[].build_id（P0）。
	BuildID string
	Out     io.Writer
	// ConnectTimeout 是一次拨号的墙钟上限（缺省 10s）。
	ConnectTimeout time.Duration
	// CallTimeout 是单条命令等回执的上限（缺省交给 hubclient 的 15s）。
	CallTimeout time.Duration
}

// DialTUIHub 连上板子并完成 hello 握手。
//
// 失败一律带上"板子在哪"的读数：驱动连不上时最常见的两个原因是"板子没起"与
// "连错安装"，两者在错误里必须能分开（前者是 endpoint 缺，后者是 HUB_MISMATCH）。
func DialTUIHub(ctx context.Context, options TUIHubDialOptions) (*hubclient.Client, error) {
	stateDir := strings.TrimSpace(options.StateDir)
	if stateDir == "" {
		stateDir = DefaultHubStateDir()
	}
	pipePath := strings.TrimSpace(options.PipePath)
	if pipePath == "" {
		endpoint, err := ReadHubEndpoint(stateDir)
		if err != nil {
			return nil, fmt.Errorf("找不到板子（state_dir=%s）：%w；先启动 seelex-hub", stateDir, err)
		}
		if err := endpoint.Validate(); err != nil {
			return nil, fmt.Errorf("板子发现文件不可用（%s）：%w", HubEndpointPath(stateDir), err)
		}
		pipePath = endpoint.Pipe
	}
	timeout := options.ConnectTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	conn, err := hubsrv.Dial(ctx, pipePath, timeout)
	if err != nil {
		return nil, fmt.Errorf("连板失败（pipe=%s）：%w", pipePath, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("拆双工失败（pipe=%s）：%w", pipePath, splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID:   DeriveInstallID(stateDir),
		DriverID:    options.DriverID,
		Kind:        options.Kind,
		BuildID:     options.BuildID,
		CallTimeout: options.CallTimeout,
		Out:         options.Out,
	})
	if err != nil {
		return nil, fmt.Errorf("握手失败（pipe=%s）：%w", pipePath, err)
	}
	return client, nil
}

// TUIHubPortsFromClient 把一条握手完成的驱动连接折成各个端口。
//
// 一件事只有一处：`*hubclient.Client` 同时满足这些端口接口（编译期断言在
// hubclient 里），装配表按接口交出同一份指针，而不是各造一个包装。
// 折端口的**唯一**入口就在这里：再加一个入口，就会有两份"哪个端口由谁交"的表。
func TUIHubPortsFromClient(client *hubclient.Client) TUIHubPorts {
	return TUIHubPorts{
		Catalog:      client,
		Reads:        client,
		Answers:      client,
		Turns:        client,
		Observations: client,
		Subagents:    client,
	}
}
