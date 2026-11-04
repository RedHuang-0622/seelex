package supervisorapp

import (
	"context"
	"io"
	"time"

	"github.com/RedHuang-0622/seelex/infra/supervisor"
)

// supervisor_lifecycle.go —— 编排句柄与**编排面**（`infra/supervisor`）的接线。
//
// 分工（这条分工决定谁能改什么）：
//
//	本文件 / residency.go   transport：板子怎么发现与拉起（endpoint / 锁 / 兼容矩阵）、
//	                        宿主进程怎么起（二进制探测 + 参数口径）、pid 怎么判活
//	infra/supervisor        决定：开机扫描谁、谁先谁后、超时怎么办、失败了怎么退、
//	                        哪些算"已经在跑"（幂等判据）
//
// 所以本文件只做一件事：把运输能力包成端口交给编排面，然后**把结论原样返回**。
// 谁先谁后的判断一条都不在这里——`test/supervisor_driver_side_test.go` 钉着驱动侧，
// 本文件连"逐个会话"的循环都没有。

// Boot 是**开机编排**入口：板子可用 → 扫描会话目录 → 逐会话建现场（幂等）。
//
// 真调用方是 split 形态的启动路径：句柄本身就是"这次启动要保证谁活着"的那份事实，
// 前端迁移（W8）落地后由 `StartFrontend` 之前的一步调用它；在那之前，
// 进程级用例（`test/residency_lifecycle_test.go`）走的是同一个句柄的 EnsureHost，
// 诚实记账：**Boot 今天零调用方**（全仓 .Boot( 只出现在 infra/supervisor 的用例与本文件），它的调用点在 W8 的 split 启动路径；今天被真进程检验的是同一个句柄上的 EnsureHost / ShutdownCascade。
func (s *Supervisor) Boot(ctx context.Context) (supervisor.Report, error) {
	instance, err := s.orchestrator()
	if err != nil {
		return supervisor.Report{}, err
	}
	return instance.Boot(ctx)
}

// orchestrator 把运输能力交给编排面。
func (s *Supervisor) orchestrator() (*supervisor.Supervisor, error) {
	connOptions := hostConnOptions{
		PipePath: s.hubPipeOrDefault(), StateDir: s.opts.StateDir,
		DriverID: "seelex-supervisor", DialTimeout: s.opts.ProbeTimeout,
		CallTimeout: s.opts.ProbeTimeout, Out: io.Discard,
	}
	// 板子只在自己拉起来的那一份上负责到底：复用的板子（owned=false）不归本编排关，
	// 另一个前端 / 另一个安装可能正连着它。
	hubPID := 0
	if s.hubOwned && s.hub != nil && s.hub.Process != nil {
		hubPID = s.hub.Process.Pid
	}
	return supervisor.New(supervisor.Options{
		Driver: supervisorDriver{
			opts:  connOptions,
			ready: func(ctx context.Context) error { return s.probeHello(ctx, s.hubPipeOrDefault()) },
		},
		Launcher:         supervisorLauncher{supervisor: s},
		SessionsRoot:     s.opts.StorePath,
		StateDir:         s.opts.StateDir,
		Process:          processHandle,
		HubPID:           hubPID,
		Out:              s.out,
		HostReadyTimeout: s.opts.HostStartTimeout,
		ShutdownTimeout:  DefaultCascadeTimeout,
		PollInterval:     25 * time.Millisecond,
	})
}
