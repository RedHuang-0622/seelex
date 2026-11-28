// Package dream 实现 Seelex 的离线记忆巩固（Dream）核心领域与确定性裁决。
//
// 职责：四道短路门禁（G1→G4）、确定性信号裁剪（跳过 tool output 与 reasoning）、
// 密钥守门、observed > inferred 归并裁决与预算封顶的 QuickChat 编排协调器。
// 依赖边界：只依赖 contract/dto、store/memory（值类型与常量）及本文件定义的窄端口。
package dream

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// Target 描述单次 Dream 运行的作用域落点与工作区根目录。
//
// DotID 仅在 Scope=dot 时非空（v30 D2）：会话信号源用它把候选面收敛到
// `dot:<dot_id>` 保留项目作用域（dots/<dot_id>/dots_message），绝不跨 Dot 串读。
type Target struct {
	BaseDir string
	Scope   string
	WorkDir string
	DotID   string
}

// SessionMeta 描述候选会话的只读元数据。
type SessionMeta struct {
	SessionID   string
	SessionKind string
	HeadSeq     uint64
	UpdatedAt   time.Time
	Active      bool
}

// CompactFrame 表示会话已压缩的上下文帧（只取 Chapter2 摘要）。
type CompactFrame struct {
	Chapter2 string
	ToSeq    uint64
}

// ToolCallSummary 表示一次工具调用的最小摘要（不包含 tool output 正文）。
type ToolCallSummary struct {
	Name string
	OK   bool
}

// SessionEvent 表示单条会话事件，裁剪器会彻底忽略 tool 正文与 Reasoning。
type SessionEvent struct {
	Seq       uint64
	Role      string
	Text      string
	ToolCalls []ToolCallSummary
	Reasoning string
}

// SessionTranscript 是单个会话的只读信号快照。
type SessionTranscript struct {
	Meta          SessionMeta
	CompactFrames []CompactFrame
	Events        []SessionEvent
}

// SessionMark 记录单个会话被 Dream 巩固后的水位与内容摘要。
type SessionMark struct {
	SessionID   string
	HeadSeq     uint64
	ContentHash string
	ProcessedAt time.Time
	DreamID     string
}

// DreamState 是某作用域的 Dream 水位与幂等窗口状态。
type DreamState struct {
	Scope             string
	LastSuccessAt     time.Time
	LastWindowHash    string
	WatermarkTS       time.Time
	ProcessedSessions map[string]SessionMark
}

// Lease 表示一次 Dream 执行持有的排他租约。
type Lease struct {
	RunID      string
	PID        int
	Scope      string
	AcquiredAt time.Time
	ExpiresAt  time.Time
	Path       string
}

// SessionSource 是会话历史与忙闲状态的只读窄端口。
type SessionSource interface {
	ListCandidates(ctx context.Context, target Target) ([]SessionMeta, error)
	ReadTranscript(ctx context.Context, target Target, sessionID string) (SessionTranscript, error)
	HasActiveOrPending(ctx context.Context, target Target) (activeCount int, lastActivity time.Time, err error)
}

// MemoryLedger 是长期记忆账本的窄端口（由 store/memory 适配实现）。
type MemoryLedger interface {
	Load(baseDir, scope string) (memory.State, error)
	Apply(baseDir string, change memory.Change) (memory.Receipt, error)
	CompactIfNeeded(baseDir, scope string, rowThreshold int) error
}

// DreamStore 是 Dream 状态、租约锁与报告落盘的窄端口（由 store/dream 适配实现）。
type DreamStore interface {
	LoadState(baseDir, scope string) (DreamState, error)
	SaveStateAtomic(baseDir, scope string, state DreamState) error
	TryAcquireLease(baseDir, scope, runID string, ttl time.Duration) (Lease, bool, error)
	ReleaseLease(lease Lease) error
	SaveRunReportAtomic(baseDir, scope string, report dto.DreamRunReport) (jsonPath string, mdPath string, err error)
}

// CompletionRequest 是单次无工具提取请求的输入。
type CompletionRequest struct {
	SystemPrompt string
	UserPrompt   string
	MaxTokens    int
	Account      string
}

// CompletionResponse 是单次无工具提取请求的模型返回。
type CompletionResponse struct {
	Text         string
	InputTokens  int
	OutputTokens int
}

// Completer 是无工具单轮补全的窄端口（由 seelectx.QuickChat 适配实现）。
type Completer interface {
	Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}

// PathChecker 提供工作区相对路径的只读存在性核验。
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
