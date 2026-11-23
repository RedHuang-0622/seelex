//go:build im

package entry

// split_frontend_im.go 是 split 形态下 **im 驱动**的唯一装配点（v26，plan.md §2.1
// 的第四驱动）：拨号板 → 折统一端口 → im.Driver 主循环（平台 adapter 在本文件
// 按配置装配）。它不装配 application/backend/store（frontend 域门禁，
// test/im_imports_gate_test.go 是机器判据），也不打开任何窗口。
//
// 「为什么像却不并」（与 split_headless.go 同款口径，逐字沿用其头注理由）：
// 本文件与 `split_frontend_gui.go` / `split_frontend_tui.go` / `split_headless.go`
// 都有结构几乎一样的 `splitWiredFrontends` / `splitFrontendWired` /
// `splitServeFrontend` / `PreflightSplitFrontend`——这不是复制；是**标签互斥的
// 产物语义**（每产物只含自己的前端，放行面与拒绝文案只在各自标签文件里成立）。
// 标签集互斥（no-tags、tui、gui、im 至多成立一个），同名符号不会冲突；也**不要**
// 把这套形状抽成共享判据。
//
// 产物形态：`-tags im` 构建（Makefile 目标 `seelex-im`），运行时
// `-topology=split -frontend im -im-config <config/im.yaml>`。

import (
	"context"
	"fmt"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/im"
)

// splitWiredFrontends 是 im 产物里 split 形态**真的装配**的前端清单
// （每产物只含自己：im 产物只装 im 驱动）。
var splitWiredFrontends = []string{"im"}

// splitFrontendWired reports whether the given form is wired in the im product.
func splitFrontendWired(frontend string) bool {
	for _, wired := range splitWiredFrontends {
		if frontend == wired {
			return true
		}
	}
	return false
}

// splitServeFrontend 按前端形态分发（im 产物这一份）。
func splitServeFrontend(ctx context.Context, frontend string, opts SplitOptions) error {
	if !splitFrontendWired(frontend) {
		switch frontend {
		case "tui":
			return fmt.Errorf(`当前二进制未包含 TUI（im 产物只装 im 驱动）；` +
				`TUI 请用 tui 标签产物（seelex.exe / seelex_tui.exe）`)
		case "gui":
			return fmt.Errorf(`当前二进制未包含 GUI（im 产物只装 im 驱动）；` +
				`GUI 请用 -tags "gui,desktop,production" 的 gui 产物`)
		case "headless":
			return fmt.Errorf(`当前二进制未包含 headless（im 产物只装 im 驱动）；` +
				`headless 请用无标签产物`)
		}
		return splitFrontendNotWired(frontend)
	}
	attached, err := SplitAttachIM(ctx, opts)
	if err != nil {
		return err
	}
	defer attached.Close()
	return attached.Run(ctx)
}

// PreflightSplitFrontend rejects wrong-product modes before the supervisor
// starts a board.
func PreflightSplitFrontend(frontend string) error {
	if splitFrontendWired(frontend) {
		return nil
	}
	switch frontend {
	case "tui":
		return fmt.Errorf(`当前二进制未包含 TUI（im 产物只装 im 驱动）`)
	case "gui":
		return fmt.Errorf(`当前二进制未包含 GUI（im 产物只装 im 驱动）`)
	case "headless":
		return fmt.Errorf(`当前二进制未包含 headless（im 产物只装 im 驱动）`)
	}
	return splitFrontendNotWired(frontend)
}

const splitIMDriverID = "seelex-im"

// splitIMAttachment 是一次 im 驱动装配的产物（配置路径与 state dir 随 opts 进来）。
type splitIMAttachment struct {
	client   *hubclient.Client
	config   im.Config
	ports    DriverPorts
	stateDir string
}

func (a splitIMAttachment) Close() {
	if a.client != nil {
		_ = a.client.Close()
	}
}

// Run 装配 adapter + corr 账本并跑主循环（阻塞到 ctx/致命错误）。
func (a splitIMAttachment) Run(ctx context.Context) error {
	adapter, err := im.BuildAdapter(a.config)
	if err != nil {
		return err
	}
	defer func() { _ = adapter.Close() }()
	// corr 账本与拨号共用 state dir（install_id 派生根）：一个安装一份账本。
	ledger, err := im.NewCorrLedger(a.stateDir, adapter.Platform())
	if err != nil {
		return err
	}
	return im.Run(ctx, im.Deps{
		Dots:         a.ports.Dots,
		Turns:        a.ports.Turns,
		Observations: a.ports.Observations,
		Answers:      a.ports.Answers,
		Reads:        a.ports.Reads,
	}, adapter, im.Options{DriverID: splitIMDriverID}, ledger)
}

// SplitAttachIM 保证板子在，再拨号装配 im 驱动；不启动主循环。
//
// IMConfigPath 是 im.yaml 的路径（空 = SEELEX_IM_CONFIG 环境变量，见 im.LoadConfig）。
func SplitAttachIM(ctx context.Context, opts SplitOptions) (splitIMAttachment, error) {
	config, err := im.LoadConfig(opts.IMConfigPath)
	if err != nil {
		return splitIMAttachment{}, err
	}
	if pipe := opts.PipePath; pipe != "" {
		fmt.Fprintf(opts.out(), "split：板 pipe=%s\n", pipe)
	}
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: opts.StateDir,
		PipePath: opts.PipePath,
		DriverID: splitIMDriverID,
		Kind:     "im",
		BuildID:  opts.Version,
		Out:      opts.out(),
	})
	if err != nil {
		return splitIMAttachment{}, fmt.Errorf("split 形态连板失败：%w", err)
	}
	ports := DriverPortsFromClient(client)
	report := func(message string) {
		fmt.Fprintf(opts.out(), "split(im)：%s\n", message)
	}
	if err := SplitPortReadiness("im", ports, report); err != nil {
		_ = client.Close()
		return splitIMAttachment{}, err
	}
	return splitIMAttachment{client: client, config: config, ports: ports, stateDir: opts.StateDir}, nil
}
