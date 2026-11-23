package supervisorapp

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// SplitOptions is the supervisor-facing split frontend input.
type SplitOptions = entry.SplitOptions

// EnsureSplitBoard guarantees a live local board for a split frontend.
func EnsureSplitBoard(ctx context.Context, opts SplitOptions) (*Supervisor, error) {
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		stateDir = DefaultHubStateDir()
	}
	supervisor, err := NewSupervisor(SupervisorOptions{
		StateDir:       stateDir,
		StorePath:      opts.StorePath,
		HubBinary:      opts.HubBinary,
		SessiondBinary: opts.SessiondBinary,
		Out:            opts.Out,
	})
	if err != nil {
		return nil, err
	}
	if err := supervisor.EnsureHub(ctx); err != nil {
		return nil, fmt.Errorf("split 形态起板失败：%w", err)
	}
	return supervisor, nil
}

// SplitServe is the split topology entry: ensure board, then start frontendapp.
func SplitServe(ctx context.Context, flags *startup.Flags, version string, out io.Writer) error {
	if flags == nil {
		return fmt.Errorf("boot: SplitServe 的启动项不能为空")
	}
	topology, err := shared.ParseTopology(flags.Topology)
	if err != nil {
		return err
	}
	if topology != shared.TopologySplit {
		return fmt.Errorf("boot: SplitServe 只服务 split 形态（拿到 %q）", flags.Topology)
	}
	frontend, err := startup.ParseFrontendMode(flags.FrontendMode)
	if err != nil {
		return fmt.Errorf("前端模式无效: %w", err)
	}
	if err := entry.PreflightSplitFrontend(frontend); err != nil {
		return err
	}
	opts := SplitOptions{
		StorePath:    startup.ResolveStorePath(flags.StorePath),
		Version:      version,
		StartHidden:  flags.Tray,
		IMConfigPath: flags.IMConfigPath,
		Out:          out,
	}
	supervisor, err := EnsureSplitBoard(ctx, opts)
	if err != nil {
		return err
	}
	opts.StateDir = supervisor.opts.StateDir
	opts.PipePath = supervisor.HubPipe()
	opts.InstanceID = guiInstanceID(opts.StateDir)
	if opts.PipePath == "" {
		return fmt.Errorf("split 形态没有可用的 hub pipe")
	}
	return entry.StartSplit(ctx, frontend, opts)
}

// guiInstanceID 把 GUI 单实例锁绑到安装状态目录。同一安装仍只允许一个 GUI；
// 不同 state dir（测试隔离、多安装并行）得到不同锁，不会互相唤醒或误挡。
func guiInstanceID(stateDir string) string {
	return "seelex-gui-" + DeriveInstallID(stateDir)
}
