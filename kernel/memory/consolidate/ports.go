// Package consolidate 实现 Seelex 记忆系统 v2（方案 E+）的核心领域逻辑：
//   - 密钥守门与冷路径摘要裁剪（收编自旧离线巩固流水线）；
//   - 确定性 CRUD 冲突裁决器（observed > inferred、局部歧义修订、Stern-Brocot 序键、ACT-R 冷归档）；
//   - 3 分钟回合后空闲防抖调度器（<500ns 零磁盘 I/O 输入框心跳重置）；
//   - 分区单写者 EDF×cμ 最大堆优先队列 + AoI 同会话合并 + Little's Law 并发槽；
//   - L2 全局单 FIFO 队列 + 32 字节 MinHash 三档同义判重；
//   - Dot 双源管辖收敛与 Worker L1 落盘后的 L2 ∥ Dot 双路异步扇出。
//
// 依赖边界：只依赖 contract/dto、contract/hub、store/memory 与 Go 标准库，
// 所有外部交互通过本文件定义的消费者窄端口注入。
package consolidate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// ErrNotInJurisdiction 表示 Dot 试图消费不在其管辖权范围内的项目或 Worker 记忆增量。
var ErrNotInJurisdiction = errors.New("not_in_jurisdiction")

// Clock 提供可注入的时间源，供调度器、队列优先级计算与测试复现时间推进使用。
type Clock interface {
	Now() time.Time
}

// RealClock 是默认系统 UTC 时钟实现。
type RealClock struct{}

// Now 返回当前 UTC 时间。
func (RealClock) Now() time.Time { return time.Now().UTC() }

// LedgerPort 是长期记忆账本与派生索引的消费者窄端口。
type LedgerPort interface {
	LoadWithIndex(baseDir, scope string) (memory.State, *memory.DyadicIndex, error)
	LoadScopeState(baseDir, scope string) (memory.ScopeState, error)
	ApplyBatchWithCursors(
		ctx context.Context,
		baseDir, scope string,
		changes []memory.Change,
		incomingCursors map[string]uint64,
	) ([]memory.Receipt, memory.ScopeState, error)
	AppendRefOnly(ctx context.Context, baseDir, scope, targetID, ref string) (memory.Receipt, error)
	MarkNeedsRecheck(ctx context.Context, baseDir, scope string, refPrefixOrIDs []string) ([]string, error)
	AppendReport(ctx context.Context, baseDir, scope string, report dto.MemoryConsolidationReport) error
	RollbackConsolidation(ctx context.Context, baseDir, scope, consolidationID string) (memory.RollbackReceipt, error)
	CompactLedger(baseDir, scope string) (memory.CompactReceipt, error)
}

// DefaultLedgerAdapter 直接委派给 store/memory 包函数，零额外包装开销。
type DefaultLedgerAdapter struct{}

func (DefaultLedgerAdapter) LoadWithIndex(baseDir, scope string) (memory.State, *memory.DyadicIndex, error) {
	return memory.LoadWithIndex(baseDir, scope)
}

func (DefaultLedgerAdapter) LoadScopeState(baseDir, scope string) (memory.ScopeState, error) {
	return memory.LoadScopeState(baseDir, scope)
}

func (DefaultLedgerAdapter) ApplyBatchWithCursors(
	ctx context.Context,
	baseDir, scope string,
	changes []memory.Change,
	incomingCursors map[string]uint64,
) ([]memory.Receipt, memory.ScopeState, error) {
	return memory.ApplyBatchWithCursors(ctx, baseDir, scope, changes, incomingCursors)
}

func (DefaultLedgerAdapter) AppendRefOnly(ctx context.Context, baseDir, scope, targetID, ref string) (memory.Receipt, error) {
	return memory.AppendRefOnly(ctx, baseDir, scope, targetID, ref)
}

func (DefaultLedgerAdapter) MarkNeedsRecheck(ctx context.Context, baseDir, scope string, refPrefixOrIDs []string) ([]string, error) {
	return memory.MarkNeedsRecheck(ctx, baseDir, scope, refPrefixOrIDs)
}

func (DefaultLedgerAdapter) AppendReport(ctx context.Context, baseDir, scope string, report dto.MemoryConsolidationReport) error {
	return memory.AppendReport(ctx, baseDir, scope, report)
}

func (DefaultLedgerAdapter) RollbackConsolidation(ctx context.Context, baseDir, scope, consolidationID string) (memory.RollbackReceipt, error) {
	return memory.RollbackConsolidation(ctx, baseDir, scope, consolidationID)
}

func (DefaultLedgerAdapter) CompactLedger(baseDir, scope string) (memory.CompactReceipt, error) {
	return memory.CompactLedger(baseDir, scope)
}

// WarmReplayRequest 是无状态热缓存前缀重放（或超窗降级增量摘要）提取请求。
type WarmReplayRequest struct {
	Scope              string
	ProjectID          string
	DotID              string
	SessionID          string
	SourceKind         dto.MemorySourceKind
	SystemPrompt       string
	UserPrompt         string
	ReplaySnapshot     []byte
	DeltaText          string
	ConflictCandidates []memory.Entry
	MaxTokens          int
	Account            string
}

// WarmReplayResponse 是提取调用的模型响应。
type WarmReplayResponse struct {
	Text         string
	InputTokens  int
	OutputTokens int
	WarmCacheHit bool
}

// WarmReplayPort 是单次无状态前缀重放提取的消费者窄端口。
type WarmReplayPort interface {
	Replay(ctx context.Context, req WarmReplayRequest) (WarmReplayResponse, error)
}

// MergedEntry 表示 L2 MinHash 中档 [0.35, 0.85) 轻量语义合并后的目标内容。
type MergedEntry struct {
	Title string
	Body  string
	Tags  []string
}

// SemanticMergerPort 是 L2 中档相似度轻量语义合并的可选窄端口。
type SemanticMergerPort interface {
	Merge(ctx context.Context, existing memory.Entry, incoming PromotionCandidate) (MergedEntry, error)
}

// DotTarget 描述一个有权接收 Worker L1 增量的目标 Dot 落点。
type DotTarget struct {
	DotID   string
	BaseDir string
}

// JurisdictionChecker 是 Dot 管辖权鉴权的消费者窄端口（由 Hub / store/dot 实现）。
type JurisdictionChecker interface {
	AuthorizeWorkerForDot(ctx context.Context, dotID, projectID, workerSessionID string) error
	AuthorizedDotsForWorker(ctx context.Context, projectID, workerSessionID string) ([]DotTarget, error)
}

// UpperRefNotifier 在 L1 条目被修订或删除时，顺着跨层 refs 标脏上层 L2/Dot 条目。
type UpperRefNotifier interface {
	NotifyRefsModified(ctx context.Context, projectID string, modifiedEntryIDs []string) ([]string, error)
}

// StoreUpperRefNotifier 是默认的跨层标脏通知器，直接调用 LedgerPort.MarkNeedsRecheck
// 对 L2 全局记忆与受权 Dot 记忆执行标脏。
type StoreUpperRefNotifier struct {
	Ledger        LedgerPort
	GlobalBaseDir string
	DotTargets    []DotTarget
}

// NotifyRefsModified 根据 projectID 与被改动条目 ID 构造跨层引用键并标脏上层条目。
func (n *StoreUpperRefNotifier) NotifyRefsModified(
	ctx context.Context,
	projectID string,
	modifiedEntryIDs []string,
) ([]string, error) {
	if n == nil || len(modifiedEntryIDs) == 0 {
		return []string{}, nil
	}
	ledger := n.Ledger
	if ledger == nil {
		ledger = DefaultLedgerAdapter{}
	}

	patterns := make([]string, 0, len(modifiedEntryIDs))
	pid := strings.TrimSpace(projectID)
	for _, id := range modifiedEntryIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if pid != "" {
			patterns = append(patterns, fmt.Sprintf("project:%s:%s", pid, id))
		} else {
			patterns = append(patterns, id)
		}
	}
	if len(patterns) == 0 {
		return []string{}, nil
	}

	markedSet := make(map[string]struct{})
	if strings.TrimSpace(n.GlobalBaseDir) != "" {
		ids, err := ledger.MarkNeedsRecheck(ctx, n.GlobalBaseDir, memory.ScopeGlobal, patterns)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			markedSet["global:"+id] = struct{}{}
		}
	}
	for _, dt := range n.DotTargets {
		if strings.TrimSpace(dt.BaseDir) == "" {
			continue
		}
		ids, err := ledger.MarkNeedsRecheck(ctx, dt.BaseDir, memory.ScopeDot, patterns)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			markedSet["dot:"+dt.DotID+":"+id] = struct{}{}
		}
	}

	out := make([]string, 0, len(markedSet))
	for k := range markedSet {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// PathChecker 提供工作区相对路径的只读存在性核验（用于 KindPointer 守门）。
type PathChecker interface {
	Exists(workDir, relPath string) bool
}

// OSPathChecker 使用只读 os.Stat 核验相对路径是否存在且未逃逸出 workDir。
type OSPathChecker struct{}

// Exists 检查 relPath 是否为 workDir 内的有效相对路径且在磁盘上存在。
func (OSPathChecker) Exists(workDir, relPath string) bool {
	wd := strings.TrimSpace(workDir)
	rp := strings.TrimSpace(relPath)
	if wd == "" || rp == "" || filepath.IsAbs(rp) {
		return false
	}
	absWD, err := filepath.Abs(wd)
	if err != nil {
		return false
	}
	joined := filepath.Clean(filepath.Join(absWD, filepath.FromSlash(rp)))
	rel, err := filepath.Rel(absWD, joined)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	_, err = os.Stat(joined)
	return err == nil
}
