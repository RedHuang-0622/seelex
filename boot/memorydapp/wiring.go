// Package memorydapp 是独立常驻记忆守护进程（seelex-memoryd）的组合根与服务实现。
//
// 职责边界（docs/arch/memory-system-v2.md §0.5 / §1.3.3 / §2.2）：
//   - 装配 kernel/memory/consolidate（QueueManager、GlobalFIFOQueue、Consolidator、DotConsolidator）；
//   - 提供进程内直调 Go 方法与基于 contract/hub JSONL 帧的 net.Listener RPC 传输面；
//   - 管理优雅启动、信号监听、队列排空与关闭；
//   - infra/memoryd/main.go 仅保留薄壳入口，全部装配与运行逻辑归属本包。
package memorydapp

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// DefaultAddr 是 seelex-memoryd 默认的环回 TCP 监听地址。
const DefaultAddr = "127.0.0.1:47321"

// Options 是 seelex-memoryd 的装配与运行参数。
type Options struct {
	Version          string
	Addr             string
	DataRoot         string
	Config           dto.MemoryConsolidationConfig
	Ledger           consolidate.LedgerPort
	Replayer         consolidate.WarmReplayPort
	SemanticMerger   consolidate.SemanticMergerPort
	Jurisdiction     consolidate.JurisdictionChecker
	UpperRefNotifier consolidate.UpperRefNotifier
	PathChecker      consolidate.PathChecker
	Clock            consolidate.Clock
	Listener         net.Listener
	Out              io.Writer
	ErrOut           io.Writer
}

// WriteVersion 打印 --version 的两行输出（与 hub/sessiond 共享唯一实现）。
func WriteVersion(w io.Writer, version string) error {
	return shared.WriteVersion(w, version)
}

// SelfCheck 返回 seelex-memoryd 的离线自检读数（不依赖外部服务）。
func SelfCheck(opts Options) shared.Health {
	var notes []string
	if strings.TrimSpace(opts.DataRoot) == "" {
		notes = append(notes, "data-root 未显式指定（L2 全局与 Dot 记忆需在运行时提供）")
	}
	return shared.NewHealth("seelex-memoryd", opts.Version, true, notes...)
}

// Usage 返回 --help 帮助输出函数。
func Usage(out io.Writer) func() {
	return func() {
		if out == nil {
			out = os.Stdout
		}
		_, _ = fmt.Fprint(out, usageText)
	}
}

const usageText = `seelex-memoryd —— Seelex 独立异步记忆收敛守护进程（项目 EDF×cμ 优先队列 + L2 FIFO MinHash + Dot 双源收敛）

用法:
  seelex-memoryd [flags]

自检:
  -version             打印两行：Version（与 seelex-hub 同源）与协议版本
  -health              打印本进程自检 JSON 后退出（不依赖外部服务）
  -help                打印本帮助后退出

运行:
  -addr=<addr>         监听地址（环回 TCP 如 127.0.0.1:47321，或 unix:///path/to.sock）
  -data-root=<dir>     agent 数据根（.seelex 目录，用于 L2 全局记忆与 Dot 专属记忆落盘）

退出码:
  0 正常 / 1 运行失败 / 2 参数或装配错误
`

// BuildServer 按给定 Options 装配完整的记忆守护服务（分区优先队列 + L2 FIFO + 项目/Dot 收敛器）。
func BuildServer(opts Options) (*Server, error) {
	cfg := opts.Config
	if cfg.CacheTTL <= 0 {
		cfg = dto.DefaultMemoryConsolidationConfig()
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("memorydapp: invalid config: %w", err)
	}

	ledger := opts.Ledger
	if ledger == nil {
		ledger = consolidate.DefaultLedgerAdapter{}
	}
	clock := opts.Clock
	if clock == nil {
		clock = consolidate.RealClock{}
	}
	checker := opts.PathChecker
	if checker == nil {
		checker = consolidate.OSPathChecker{}
	}
	dataRoot := strings.TrimSpace(opts.DataRoot)

	l2Queue := consolidate.NewGlobalFIFOQueue(dataRoot, ledger, opts.SemanticMerger, cfg, clock)

	notifier := opts.UpperRefNotifier
	if notifier == nil && dataRoot != "" {
		notifier = &consolidate.StoreUpperRefNotifier{
			Ledger:        ledger,
			GlobalBaseDir: dataRoot,
		}
	}

	consOpts := []consolidate.ConsolidatorOption{
		consolidate.WithClock(clock),
		consolidate.WithPathChecker(checker),
	}
	if notifier != nil {
		consOpts = append(consOpts, consolidate.WithUpperRefNotifier(notifier))
	}

	projectConsolidator := consolidate.NewConsolidator(ledger, opts.Replayer, cfg, consOpts...)
	dotConsolidator := consolidate.NewDotConsolidator(ledger, opts.Replayer, opts.Jurisdiction, cfg, clock)

	srv := &Server{
		dataRoot:        dataRoot,
		ledger:          ledger,
		l2Queue:         l2Queue,
		consolidator:    projectConsolidator,
		dotConsolidator: dotConsolidator,
		jurisdiction:    opts.Jurisdiction,
		conns:           make(map[net.Conn]struct{}),
	}

	queues := consolidate.NewQueueManager(cfg.MaxConcurrentSlots, srv.executeTask, clock)
	queues.SetL2StatsProvider(l2Queue.DTOStats)
	queues.SetDaemonPID(os.Getpid())
	srv.queues = queues

	return srv, nil
}

// executeTask 是分区单写者优先队列的统一任务执行入口：
//   - dot 作用域：路由至 DotConsolidator，严格隔离单向写入 dots_memory；
//   - project 作用域：执行项目 L1 收敛，并在落盘成功后通过 FanOutAfterWorkerL1
//     并行异步扇出至 L2 Global FIFO 队列与受权 dot:<dot_id> 队列。
func (s *Server) executeTask(ctx context.Context, task consolidate.ConsolidationTask) (dto.MemoryConsolidationReport, error) {
	scope := strings.ToLower(strings.TrimSpace(task.Scope))
	if scope == "" {
		scope = memory.ScopeProject
		task.Scope = scope
	}

	if scope == memory.ScopeDot {
		if strings.TrimSpace(task.BaseDir) == "" && s.dataRoot != "" && strings.TrimSpace(task.DotID) != "" {
			task.BaseDir = memory.DotBaseDir(s.dataRoot, task.DotID)
		}
		res, err := s.dotConsolidator.RunDotTask(ctx, task)
		if err != nil {
			return dto.MemoryConsolidationReport{}, err
		}
		return res.Report, nil
	}

	res, err := s.consolidator.RunProjectTask(ctx, task)
	if err != nil {
		return dto.MemoryConsolidationReport{}, err
	}
	consolidate.FanOutAfterWorkerL1(ctx, res, s.l2Queue, s.queues, s.jurisdiction)
	return res.Report, nil
}
