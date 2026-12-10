package frontendapp

// tui_dial.go 是驱动侧**唯一的拨号点**：把"pipe / 拆双工 / install_id"这三件
// 平台与安装知识留在装配层，`driver/hubclient` 只吃一条已经连上的双工字节流。
//
// 为什么必须在这一层：Windows 命名管道的拆双工是句柄复制（`hubwire.SplitDuplex`），
// 同一 poll.FD 上读写会踩共享偏移；这段知识一旦下沉到 hubclient，`application/hub/server`
// 就会被拖进驱动二进制，`driver/` 的依赖闭环当场破掉（判据见
// `test/driver_imports_test.go`）。

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// DriverDialOptions 是一次驱动拨号的输入。
//
// 名字里刻意**没有** TUI：GUI / headless 走的是同一条拨号路径（P1 把唯一的拨号点
// 泛化成形态无关的一条）。形态只由 DriverID/Kind 两个字段表达。
type DriverDialOptions struct {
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

// DialDriver 连上板子并完成 hello 握手（**驱动侧唯一的拨号点**）。
//
// 失败一律带上"板子在哪"的读数：驱动连不上时最常见的两个原因是"板子没起"与
// "连错安装"，两者在错误里必须能分开（前者是 endpoint 缺，后者是 HUB_MISMATCH）。
func DialDriver(ctx context.Context, options DriverDialOptions) (*hubclient.Client, error) {
	stateDir := strings.TrimSpace(options.StateDir)
	if stateDir == "" {
		return nil, fmt.Errorf("驱动拨号缺少 StateDir（install_id 无法派生）")
	}
	pipePath := strings.TrimSpace(options.PipePath)
	if pipePath == "" {
		return nil, fmt.Errorf("驱动拨号缺少 PipePath（supervisor 必须先完成 endpoint 发现）")
	}
	timeout := options.ConnectTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	// dialLink 是"建连 → 拆双工 → 组装 Link"的**唯一**实现：首次拨号直接调它，
	// 断链后的重拨由 hubclient 的监督者经同一个函数再调它（Options.Dialer）。
	// 只留一份是硬约束：两条路径各写一遍必然会各自漂移（超时、错误文案、
	// Windows 写句柄的 Closing 顺序），而漂移只在"重拨过一次"的现场才暴露。
	dialLink := hubclient.DialerFunc(func(dialCtx context.Context) (hubclient.Link, error) {
		conn, err := hubwire.Dial(dialCtx, pipePath, timeout)
		if err != nil {
			return hubclient.Link{}, fmt.Errorf("连板失败（pipe=%s）：%w", pipePath, err)
		}
		readSide, writeSide, writeExtra, splitErr := hubwire.SplitDuplex(conn)
		if splitErr != nil {
			_ = conn.Close()
			return hubclient.Link{}, fmt.Errorf("拆双工失败（pipe=%s）：%w", pipePath, splitErr)
		}
		return hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}}, nil
	})

	link, err := dialLink(ctx)
	if err != nil {
		return nil, err
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: link,
		// Dialer 恒非 nil：这条装配的语义就是"断链可自愈"。少了它，板子
		// 拆过一次连接之后驱动进入终态（用户看到的 pipe is being closed 不会
		// 恢复），而那正是这条拨号点存在的现场问题。
		Dialer:      dialLink,
		InstallID:   hubwire.InstallID(stateDir),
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
