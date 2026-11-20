// worktree_errors.go —— worktree 严格创建/收尾的类型化错误与分类判据。
// 从 worktree_manager.go 拆出（BM001 文件预算 1231>1153，2026-11-18）：纯代码搬移，不改行为。
package worktree

import (
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/workunit"
)

// WorktreeErrorCode 是严格创建路径的稳定失败分类。调用方据此决定是否请求
// 用户批准回退主工作区，不靠匹配 git 的自由文本。
type WorktreeErrorCode string

const (
	WorktreeErrorNotGitRepository WorktreeErrorCode = "worktree_not_git_repository"
	WorktreeErrorInvalidHead      WorktreeErrorCode = "worktree_invalid_head"
	WorktreeErrorPathConflict     WorktreeErrorCode = "worktree_path_conflict"
	WorktreeErrorBranch           WorktreeErrorCode = "worktree_branch_error"
	WorktreeErrorCreateFailed     WorktreeErrorCode = "worktree_create_failed"
	WorktreeErrorUnavailable      WorktreeErrorCode = "worktree_unavailable"
)

// WorktreeCreateError 是严格 worktree 创建失败的 Typed Error。它绝不把失败
// 伪装成 nil；ApprovalRequired 表示调用方可以显式请求用户批准后改用主工作区。
type WorktreeCreateError struct {
	Code             WorktreeErrorCode
	NodeID           string
	ApprovalRequired bool
	Err              error
}

func (e *WorktreeCreateError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return fmt.Sprintf("worktree %q: %s: %v", e.NodeID, e.Code, e.Err)
	}
	return fmt.Sprintf("worktree %q: %s", e.NodeID, e.Code)
}

func (e *WorktreeCreateError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func strictWorktreeError(nodeID string, code WorktreeErrorCode, err error) *WorktreeCreateError {
	return &WorktreeCreateError{Code: code, NodeID: nodeID, ApprovalRequired: true, Err: err}
}

// IsUncommittedChanges 判定 err 是否属于「未提交改动」类收尾失败。
//
// 转调契约那唯一一份判据（本包不再自己写 `errors.Is`）：卫语句留在这里只为"本包的调用点
// 不必都带 workunit 前缀"，判定本身只有一处。
func IsUncommittedChanges(err error) bool { return workunit.IsUncommittedChanges(err) }

// ErrMergeBlockedByMain 标记「合并被主工作区的在途改动挡住」这一类收尾失败：与
// ErrUncommittedChanges 同族——**不代表节点产出无效**，只是"这次没合进去"。典型
// 成因是主工作区里有未提交改动，正好压在本次合并要改的路径上（git 拒绝覆盖本地
// 改动而中止），或 .git 索引被别的 git 进程短暂占用。
//
// 处置口径（与"判死"的区别）：本错误只是**事实**（这次合并没有开始就被挡下）。
// 等待与重试属于生命周期实现（`workunit.Host` 的合并重试策略）；现场适配器把错误
// 交回去就结束这一轮。调用方（node 域）在预算耗尽后据此降级为显式警告：现场保留 +
// 产出照常交付，并把"先提交/暂存主工作区的在途改动，再重试合并"写进结果文本。
//
// 同 ErrUncommittedChanges：定义在契约里（`workunit.ErrMergeBlockedByMain`），这里是引用。
var ErrMergeBlockedByMain = workunit.ErrMergeBlockedByMain

// IsMergeBlockedByMain 判定 err 是否属于「被主工作区挡住」类收尾失败（转调契约那份判据）。
func IsMergeBlockedByMain(err error) bool { return workunit.IsMergeBlockedByMain(err) }

// errSceneFactsIncomplete 标记「现场登记缺栏」这一类收尾失败：现场登记里缺了收尾要用的
// 事实——`MainBranch`（这次合回哪条分支，即 M2 的判据）或 `BaseCommit`（变基与提交判定的
// 基线）。缺栏的唯一成因是**弱登记先到**（见 worktree_weak_registration_merge_test.go）。
var errSceneFactsIncomplete = errors.New("worktree scene registration is missing the facts finish needs")

// missingSceneFactsError 携带缺的是哪一栏与现场路径，Unwrap 到 errSceneFactsIncomplete。
type missingSceneFactsError struct {
	nodeID string
	path   string
	column string // MainBranch | BaseCommit
	why    string // 这一栏是干什么用的
}

func (e *missingSceneFactsError) Error() string {
	return fmt.Sprintf("worktree %q：现场登记缺栏 %s（%s）——收尾不猜；现场保留在 %s。"+
		"补栏的唯一办法是让**记录侧**把这一栏写全（teammate 记录只写 Path/Branch），或人工处理后再收尾",
		e.nodeID, e.column, e.why, e.path)
}

func (e *missingSceneFactsError) Unwrap() error { return errSceneFactsIncomplete }

// sceneMergeTargetKind 是「这次收尾要合回哪条分支」这一格的**唯一判据**（分类函数只有
// `classifySceneMergeTarget` 一处）：
//   - `sceneMergeTargetBranch`：有名分支 → 合并前把主工作区切回去（M2 真正装上）；
//   - `sceneMergeTargetDetached`：建现场时主工作区是游离 HEAD（`rev-parse --abbrev-ref HEAD`
//     就是 "HEAD"）→ 本来就没有分支可切，维持「合进当前 HEAD」的既有语义；
//   - `sceneMergeTargetMissing`：**空栏 = 登记不全**（弱登记先到）→ 不许猜，显式发声。
type sceneMergeTargetKind uint8

const (
	sceneMergeTargetMissing  sceneMergeTargetKind = iota // 空栏：登记不全
	sceneMergeTargetDetached                             // 游离 HEAD：本来就没有分支
	sceneMergeTargetBranch                               // 有名分支
)

// classifySceneMergeTarget 判定一条现场记录的合并目标归属（全包唯一一处）。
func classifySceneMergeTarget(mainBranch string) (sceneMergeTargetKind, string) {
	target := strings.TrimSpace(mainBranch)
	switch {
	case target == "":
		return sceneMergeTargetMissing, ""
	case target == "HEAD":
		return sceneMergeTargetDetached, target
	default:
		return sceneMergeTargetBranch, target
	}
}

// missingMergeTarget / missingBaseline 造「缺栏」诊断：说清缺的是哪一栏、这一栏收尾拿它干什么
// （人照着这句话就能修：记录侧把栏位写全，或人工处理后重收尾）。
func missingMergeTarget(nodeID string, wt *NodeWorktree) error {
	return &missingSceneFactsError{
		nodeID: nodeID, path: wt.Path, column: "MainBranch",
		why: "这次收尾要合回哪条分支（合并前对齐目标 = M2 的判据）",
	}
}

func missingBaseline(nodeID string, wt *NodeWorktree) error {
	return &missingSceneFactsError{
		nodeID: nodeID, path: wt.Path, column: "BaseCommit",
		why: "变基与「有没有提交要合回」判定的基线",
	}
}

// mergeBlockedError 携带 git 的原始证据（被挡住的路径/索引争用正文）与现场路径，
// Unwrap 到 ErrMergeBlockedByMain 供调用方分类。
type mergeBlockedError struct {
	nodeID string
	path   string
	detail string
}

func (e *mergeBlockedError) Error() string {
	return fmt.Sprintf("worktree %q: merge blocked by in-flight changes in the main workspace: %s（现场保留在 %s）", e.nodeID, e.detail, e.path)
}

func (e *mergeBlockedError) Unwrap() error { return ErrMergeBlockedByMain }

// mergeBlockedMarkers 是 git 的「主工作区挡路」判据（大小写不敏感子串）：
//
//   - 「本地改动会被覆盖」族：merge/checkout 拒绝覆盖未提交改动；
//   - 未跟踪文件会被覆盖：同样是"主工作区里有东西挡着"；
//   - 索引/引用锁争用：另一个 git 进程正在动同一个 .git（收尾串行化之后这一条
//     只应来自**主代理自己的 git 命令**，属可重试的瞬时态）。
//
// 判据全部来自"这次合并**没开始**就中止"，因此重试是安全的：主工作区没被改成
// 半成品（真冲突不在此列——它会把 MERGE_HEAD 与冲突索引留在主工作区，属确定性
// 失败，必须由人或主代理收拾）。
var mergeBlockedMarkers = []string{
	"would be overwritten by merge",
	"would be overwritten by checkout",
	"please commit your changes or stash them",
	"your local changes to the following files",
	"untracked working tree files would be overwritten",
	"index.lock",
	"cannot lock ref",
	"another git process seems to be running",
	"unable to create '",
}

// isMergeBlockedEvidence 判定一次失败的 git 调用是否属于「主工作区挡路」。
func isMergeBlockedEvidence(stderr string, callErr error) bool {
	evidence := strings.ToLower(stderr)
	if callErr != nil {
		evidence += " " + strings.ToLower(callErr.Error())
	}
	for _, marker := range mergeBlockedMarkers {
		if strings.Contains(evidence, marker) {
			return true
		}
	}
	return false
}
