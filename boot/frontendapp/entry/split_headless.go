//go:build !gui

package entry

// split_headless.go 是 split 形态下 headless 的唯一装配点。
//
// headless 是无窗口参考消费者：拨号板 → 折统一端口 → headless.DriverDependencies
// → 现有回环 RPC/SSE 服务。它不装配 application/backend/store，也不会打开窗口。
// 只在非 gui 产物编译（决议 2026-11-10，docs/2026-11-10-gui-slimming/plan.md）：
// gui 产物不承载 headless，由通用 seelex / 独立产物承担。

import (
	"context"
	"fmt"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/headless"
)

const splitHeadlessDriverID = "seelex-headless"

type splitHeadlessAttachment struct {
	Deps   headless.Dependencies
	View   *headless.DriverView
	client *hubclient.Client
}

func (a splitHeadlessAttachment) Close() {
	if a.client != nil {
		_ = a.client.Close()
	}
}

// SplitAttachHeadless 保证板子在，再拨号装配 headless；不启动 HTTP 循环。
func SplitAttachHeadless(ctx context.Context, opts SplitOptions) (splitHeadlessAttachment, error) {
	if pipe := opts.PipePath; pipe != "" {
		fmt.Fprintf(opts.out(), "split：板 pipe=%s\n", pipe)
	}
	return attachSplitHeadless(ctx, opts)
}

func attachSplitHeadless(ctx context.Context, opts SplitOptions) (splitHeadlessAttachment, error) {
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: opts.StateDir,
		PipePath: opts.PipePath,
		DriverID: splitHeadlessDriverID,
		Kind:     "headless",
		BuildID:  opts.Version,
		Out:      opts.out(),
	})
	if err != nil {
		return splitHeadlessAttachment{}, fmt.Errorf("split 形态连板失败：%w", err)
	}
	report := func(message string) {
		fmt.Fprintf(opts.out(), "split(headless)：%s\n", message)
	}
	deps, view, err := splitHeadlessDependencies(DriverPortsFromClient(client), report)
	if err != nil {
		_ = client.Close()
		return splitHeadlessAttachment{}, err
	}
	return splitHeadlessAttachment{Deps: deps, View: view, client: client}, nil
}

func splitHeadlessDependencies(ports DriverPorts, report func(string)) (headless.Dependencies, *headless.DriverView, error) {
	if err := SplitPortReadiness("headless", ports, report); err != nil {
		return headless.Dependencies{}, nil, err
	}
	deps, view := headless.DriverDependencies(headless.DriverPortSet{
		Catalog:        ports.Catalog,
		Reads:          ports.Reads,
		Lifecycle:      ports.Lifecycle,
		Turns:          ports.Turns,
		Answers:        ports.Answers,
		Observations:   ports.Observations,
		Workspace:      ports.WorkspaceWriteActions,
		WorkspaceRead:  ports.WorkspaceReadActions,
		ToolRecords:    ports.ToolRecordActions,
		Switches:       ports.SwitchActions,
		ScheduledTasks: ports.ScheduledTaskActions,
	}, headless.DriverOptions{
		DriverID: splitHeadlessDriverID,
		Report:   report,
	})
	if deps.Snapshot == nil || deps.Catalog == nil || deps.Submission == nil {
		return headless.Dependencies{}, nil, fmt.Errorf(
			"装配器交回的 headless.Dependencies 缺关键格（Snapshot / Catalog / Submission）")
	}
	return deps, view, nil
}
