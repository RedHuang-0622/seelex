package boot

import (
	"errors"
	"fmt"
	"io"
	"os"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// ErrRuntimeNotWired 表示「入口、参数、装配都在位，但运行时还没接线」。
//
// 为什么需要这个哨兵：骨架期（P0）最坏的做法是让入口静默 succeed——脚本会以为
// hub 已经在跑，然后在 P1 接线前把"没人应答"当成网络问题排查。入口拿到它时以
// 专用退出码（3）退出并打印下一里程碑，见 infra/hub/main.go。
var ErrRuntimeNotWired = errors.New("运行时尚未接线")

// HubOptions 是 seelex-hub 一次装配的全部输入。
//
// 入口只把「参数 + 构建期版本」装进来，其余判断都在这里——这样第二个入口（或
// 测试）不必各自复述一遍启动顺序（与 boot.Options 同一取向）。
type HubOptions struct {
	// Version 是构建期版本（internal/buildinfo.Version，可被 ldflags 注入）。
	Version string
	// Out 是装配回显与自检输出的去处；nil 表示 os.Stdout。
	Out io.Writer
}

// HubApp 是一次 hub 装配的产物。
//
// P0 只有自检能力：控制板的会话索引 / 路由 / 租约 / 观察者扇出随 P1 交付
// （wi-p1-index、wi-p1-push、wi-p1-lease），因此 Serve 显式返回未接线。
type HubApp struct {
	opts HubOptions
}

// RunHub 装配控制板。返回 nil,err 时入口只负责打印并退出。
func RunHub(opts HubOptions) (*HubApp, error) {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Version == "" {
		return nil, errors.New("boot: hub 缺少 Version（应由入口传入 internal/buildinfo.Version）")
	}
	// 协议版本是握手的唯一判据，空值意味着构建链坏了——在装配期就拦住。
	if contracthub.ProtoVersion == "" {
		return nil, errors.New("boot: contract/hub.ProtoVersion 为空（D25 要求唯一常量）")
	}
	return &HubApp{opts: opts}, nil
}

// Serve 是 hub 的常驻循环。P0 显式失败而不是空转。
func (a *HubApp) Serve() error {
	return fmt.Errorf("%w（控制板运行时随 P1 交付）", ErrRuntimeNotWired)
}

// Shutdown 释放装配期资源。P0 无可释放；P1 起是 endpoint 文件与单实例锁。
func (a *HubApp) Shutdown() error { return nil }

// Health 返回本进程自检读数：不依赖外部服务，只描述自己。
func (a *HubApp) Health() Health {
	return NewHealth("seelex-hub", a.opts.Version, false,
		"控制板运行时不在此版本内：会话索引/路由随 P1（wi-p1-index），观察者推送随 P1（wi-p1-push）",
		"本产物当前只提供 --version / --help / --health 三个自检")
}
