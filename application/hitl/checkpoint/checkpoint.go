// Package checkpoint 实现 HITL 控制面的**可逆点**（checkpoint）：批准前把
// 「工作树 + 会话 revision」钉成一个恢复点，误批之后可以一键退回批准前。
// 设计见 docs/arch/hitl-control-plane.md §3.2 / §5 H2；工作项 wi-p5-checkpoint。
//
// 三个可核对的判据（也决定本包的结构）：
//  1. **恢复点是坐标，不是文件副本**：工作树侧用 git ref（`git add -A` 到临时索引
//     → `write-tree` → `commit-tree` → `update-ref`），不碰工作区、不改 HEAD、不动
//     用户未提交的改动；会话侧用 message 事件行的发布坐标（`last_seq`）。
//  2. **回退必须留账**：回退动作本身写一条 append-only 账本行（`Recorder`），
//     账本文件形状与 `wi-p5-ledger` 的决策账本同族（`{decision_id, at, actor,
//     kind, option, reason, outcome, rollback_of, ...}`），由它统一读取与导出。
//  3. **回退要能核对**：回退后 `git status` 必须与批准前一致（通常是干净），
//     会话 `last_seq/total_rows` 必须等于恢复点坐标；任何一项不符即报错，不留
//     "半截回滚"。
//
// 依赖方向：本包只依赖 `store`（会话侧窄面 `*store.SessionRewinder`）与 `git`
// 可执行文件；不依赖 GUI/TUI/后端具体实现。装配点见 `service.go` 的 `Service`。
package checkpoint

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// RefPrefix 是恢复点在工作树仓库里的 ref 命名空间。
//
// 放在 `refs/seelex/` 而不是分支/标签：它不该出现在 `git branch`/`git tag` 里被
// 用户误当成分支，也不会被 `git push` 默认带上。
const RefPrefix = "refs/seelex/checkpoints/"

var (
	// ErrPointNotFound 表示这个恢复点没有落盘记录（ID 错了，或被清理过）。
	ErrPointNotFound = errors.New("checkpoint: point not found")
	// ErrWorktreeMoved 表示回退目标根目录不是恢复点记录的那个工作树。
	// 跨工作树回退等于在别人的场地里 `reset --hard`，必须拒绝。
	ErrWorktreeMoved = errors.New("checkpoint: worktree root does not match the checkpoint")
	// ErrRollbackLeftDirty 表示回退后工作树残留改动（与批准前状态不一致）。
	ErrRollbackLeftDirty = errors.New("checkpoint: rollback left the worktree dirty")
	// ErrSessionRevisionMismatch 表示会话没回到恢复点坐标。
	ErrSessionRevisionMismatch = errors.New("checkpoint: session revision does not match the checkpoint")
	// ErrLedgerRequired 表示没有配置账本：回退**不许**不留账。
	ErrLedgerRequired = errors.New("checkpoint: rollback requires a ledger recorder")
	// ErrUntrackedUnknown 表示恢复点里没有"批准前已存在的未跟踪文件清单"（旧记录）。
	// 没有这份清单就分不清"执行期新建"和"人本来就放着的草稿"，而后者删了不可
	// 恢复，所以回退只能拒绝，不许按整树 `clean` 猜一把。
	ErrUntrackedUnknown = errors.New("checkpoint: point has no pre-approval untracked snapshot")
)

// Revision 是会话侧的恢复坐标（存储侧真相在 `dto.SessionRevision`）。
type Revision struct {
	ProjectID     string `json:"project_id"`
	SessionID     string `json:"session_id"`
	LastSeq       uint64 `json:"last_seq"`
	TotalRows     uint64 `json:"total_rows"`
	WatermarkSeq  uint64 `json:"watermark_seq"`
	LastMessageID string `json:"last_message_id,omitempty"`
}

// WorktreePoint 是工作树侧的恢复坐标：一个 ref + 它的基点提交 + 当时的状态。
type WorktreePoint struct {
	Root   string   `json:"root"`
	Ref    string   `json:"ref"`
	Commit string   `json:"commit"`
	Base   string   `json:"base_head"`
	Status []string `json:"status,omitempty"`
	// Untracked 是**立恢复点那一刻**工作树里已存在的未跟踪文件（相对工作树根，
	// 即 `git ls-files --others --exclude-standard` 的读数）。回退时只有它的补集
	// 才会被删：批准前就在那儿的草稿不在任何 tree/ref 里，删掉不可恢复。
	Untracked []string `json:"untracked,omitempty"`
	// UntrackedKnown 标记 Untracked 是**真读数**。旧记录没有这个字段 = 未知，
	// 回退必须拒绝（`ErrUntrackedUnknown`）：把"没记录"当成"当时没有未跟踪文件"，
	// 就会拿整树删除去删别人的草稿。
	UntrackedKnown bool `json:"untracked_known,omitempty"`
}

// Point 是一次恢复点的完整记录（落盘在 `<git-dir>/seelex/checkpoints/<id>.json`）。
type Point struct {
	ID        string        `json:"id"`
	CreatedAt time.Time     `json:"created_at"`
	Actor     string        `json:"actor"`
	Reason    string        `json:"reason,omitempty"`
	Worktree  WorktreePoint `json:"worktree"`
	Session   Revision      `json:"session"`
}

// RestoreReport 是工作树侧回退的读数（回退前后 HEAD、状态、被丢弃的提交数、
// 以及未跟踪文件的两个去向：删掉了哪些"新增"、原样留下了哪些"批准前就有"）。
type RestoreReport struct {
	HeadBefore       string   `json:"head_before"`
	HeadAfter        string   `json:"head_after"`
	StatusBefore     []string `json:"status_before,omitempty"`
	StatusAfter      []string `json:"status_after,omitempty"`
	DiscardedCommits int      `json:"discarded_commits"`
	// RemovedUntracked 是回退时删掉的未跟踪路径（立点之后才出现的）。
	RemovedUntracked []string `json:"removed_untracked,omitempty"`
	// PreservedUntracked 是批准前就存在、被原样留下的未跟踪路径（回执要贴给
	// 人看：哪些草稿没被动过）。
	PreservedUntracked []string `json:"preserved_untracked,omitempty"`
}

// RollbackResult 是一次回退的完整读数（贴给用户/账本的就是它）。
type RollbackResult struct {
	Point          Point            `json:"point"`
	At             time.Time        `json:"at"`
	Duration       time.Duration    `json:"duration_ns"`
	Worktree       RestoreReport    `json:"worktree"`
	SessionBefore  Revision         `json:"session_before"`
	SessionAfter   Revision         `json:"session_after"`
	DiscardedRows  uint64           `json:"discarded_rows"`
	DroppedShards  []string         `json:"dropped_shards,omitempty"`
	LedgerID       string           `json:"ledger_id"`
	SessionAgainst dto.RewindReport `json:"-"`
}

// SessionStore 是会话侧的窄依赖（`*store.SessionRewinder` 结构满足，无需适配器）。
type SessionStore interface {
	Capture(projectID, sessionID string) (dto.SessionRevision, error)
	Rewind(projectID, sessionID string, lastSeq uint64) (dto.RewindReport, error)
}

// Workspace 是工作树侧的窄依赖（`*Git` 结构满足；测试可用假实现钉死读法）。
type Workspace interface {
	Head(root string) (string, error)
	Status(root string) ([]string, error)
	Capture(root, id string) (WorktreePoint, error)
	Restore(point WorktreePoint) (RestoreReport, error)
}

// LedgerEntry 是回退动作的账本行。
//
// 字段口径与 `docs/arch/hitl-control-plane.md` §3.2 的 ledger 一致（ledger 是
// **人的裁决**，memory 是 agent 自己写的，两者不混）：`DecisionID` 是这次裁决的
// 身份，`RollbackOf` 指回被推翻的那次批准（有则填），`Outcome` 是执行结果。
type LedgerEntry struct {
	DecisionID string        `json:"decision_id"`
	At         time.Time     `json:"at"`
	Actor      string        `json:"actor"`
	Kind       string        `json:"kind"`
	Option     string        `json:"option"`
	Reason     string        `json:"reason,omitempty"`
	Outcome    string        `json:"outcome"`
	RollbackOf string        `json:"rollback_of,omitempty"`
	DurationNS int64         `json:"duration_ns"`
	Checkpoint Point         `json:"checkpoint"`
	Worktree   RestoreReport `json:"worktree"`
	Session    struct {
		Before Revision `json:"before"`
		After  Revision `json:"after"`
	} `json:"session"`
}

// Recorder 是账本的写入面（`*LedgerFile` 是默认实现）。
type Recorder interface {
	Append(entry LedgerEntry) (string, error)
}

// revisionOf 把存储侧 revision 折算成契约侧形状（只搬字段，不添语义）。
func revisionOf(source dto.SessionRevision) Revision {
	return Revision{
		ProjectID:     source.ProjectID,
		SessionID:     source.SessionID,
		LastSeq:       source.LastSeq,
		TotalRows:     source.TotalRows,
		WatermarkSeq:  source.WatermarkSeq,
		LastMessageID: source.LastMessageID,
	}
}

// describeStatus 把状态行拼成一行（错误信息与账本共用同一口径）。
func describeStatus(lines []string) string {
	if len(lines) == 0 {
		return "(clean)"
	}
	return strings.Join(lines, " | ")
}

// sameStatus 比较两份 `git status --porcelain` 读数（顺序无关）。
func sameStatus(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	left := append([]string(nil), a...)
	right := append([]string(nil), b...)
	sortStrings(left)
	sortStrings(right)
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

// canonicalRoot 规范化目录路径：存在时通过 filepath.EvalSymlinks 解析符号链接与
// Windows 8.3 短路径（如 RUNNER~1 → runneradmin），否则回退到 filepath.Clean。
func canonicalRoot(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(trimmed)
}

// sameRoot 比较两个目录是否是同一个工作树根（解析 8.3 短路径与符号链接，
// Windows 大小写不敏感、分隔符归一）。
func sameRoot(a, b string) bool {
	left := canonicalRoot(a)
	right := canonicalRoot(b)
	if left == "" || right == "" {
		return false
	}
	if filepath.Separator == '\\' {
		return strings.EqualFold(filepath.ToSlash(left), filepath.ToSlash(right))
	}
	return left == right
}

// emptyRevision 判断坐标是否"没有会话"（没绑定会话的恢复点只回退工作树）。
func emptyRevision(revision Revision) bool {
	return revision.SessionID == ""
}

func (point Point) validate() error {
	if strings.TrimSpace(point.ID) == "" {
		return errors.New("checkpoint: point id is required")
	}
	if strings.TrimSpace(point.Worktree.Root) == "" || strings.TrimSpace(point.Worktree.Ref) == "" {
		return fmt.Errorf("checkpoint: point %q has no worktree coordinate", point.ID)
	}
	return nil
}
