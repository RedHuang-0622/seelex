package worktree

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/actor"
	"github.com/RedHuang-0622/seelex/internal/model"
	"github.com/RedHuang-0622/seelex/internal/winhide"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// ─── 子代理 worktree 生命周期管理器（Runtime 装配件拆分 Step 1）───
//
// 原 Runtime 直接持有 wt *worktreeState（worktree.go）。本组件把 worktree 注册表
// 与 git 动作（begin → 单次 finish → release）收进独立组件；git 执行经可注入的 git
// 字段（默认 GitRunner，测试可替换为 fake），不依赖 Runtime / ProjectScope /
// PlanEventSink——项目根与可选诊断观察者经 WorktreeManagerDeps 注入，保持单向依赖。
//
// 串行化（2026-10-05 修正）：本组件曾经假设「git 子进程由调用方串行」，而调用方
// 恰好不串行——fork 的一批子代理是**并发收尾**的，两个节点同时 rebase/merge/cleanup
// 同一个主工作区就会撞 .git/index.lock、交错合并。收尾段（rebase → 提交判定 →
// merge → cleanup）因此收进 **finishActor 单写者**：同一时刻只有一个收尾在动主工作区。
//
// 本组件**只做 git 机械动作**：建现场 / 认领 / 在册 / 拆现场、rebase、提交与脏判定、
// 冲突文件读取、执行一次 merge / cleanup。要不要重试、挡路算不算失败、未提交算不算
// 落定，都是生命周期判据，唯一实现在 `backend/workunit/lifecycle.go` 的 Host；
// 这里只把事实与类型化错误交回去。
//
// 失败现场语义保留：Release 仅在成功路径由调用方触发；任何 Finish 错误返回后
// worktree 保留在磁盘，供前端“工作区现场”展示与手动恢复。
// NodeWorktree 是单个节点 / 工作项的 worktree 现场（从建现场到收尾/释放之间有效）。
type NodeWorktree struct {
	Path       string // worktree 工作目录（SceneScope.WorkspaceID 指向）
	Branch     string // seelex/<nodeID>
	BaseCommit string // 创建时 HEAD（合并提交判定基线）
	MainBranch string // 主工作区当前分支（rebase/merge 目标）
	// SessionKey 是这块现场**归属的会话**（现场落在它自己的项目根下）。
	// 空串 = 进程默认根（旧口径，兼容既有调用点与用例）。
	SessionKey string
	// Root 是建现场时用的项目根。回收（Prune）按它分组逐根跑 `git worktree list`，
	// 不能拿进程根去扫别的会话的现场。
	Root string
	// MergeTargetRoot / MergeTargetBranch 是**产出最终要合回到哪**（merge back 的落点）。
	//
	// 现场现在长在自己会话的根下，而"产出该回到哪儿"通常是另一个根（例如 teammate
	// 的 Work Item 现场合回主会话的项目）——两者不再能从同一个 repository 推出来，
	// 所以必须显式记录。空串 = 与 Root/MainBranch 同根（同仓库收尾的老语义）。
	MergeTargetRoot   string
	MergeTargetBranch string
}

// NodeWorktreeInfo 是节点 worktree 现场的只读摘要（恢复数据面）：
// 节点失败/合并被拒时现场保留且注册表不释放——路径就是人工恢复入口。
type NodeWorktreeInfo = dto.NodeWorktreeInfo

// ErrUncommittedChanges 标记「收尾协议未执行」这一类收尾失败：子代理在自己
// 的 worktree 里留下未提交改动（未跟踪或未暂存的产出/临时文件），且没有任何
// 提交。现场必须保留（绝不静默删除产出），但这类失败**不代表节点的产出无效**
// ——子代理的交付物是它的最终汇报，改动是否合并是框架的后续动作。调用方
// （node 域）据此把它降级为显式警告，避免把一个已完成节点的结论连同同批
// 兄弟节点的产出一起丢掉（2026-09-11 事故：lit-en 收尾失败 → fail-fast
// 连坐 lit-cn → 整个 fork 失败，两个子代理产出全丢）。
//
// **定义在契约里**（`workunit.ErrUncommittedChanges`，步骤③E）：这两个哨兵是收尾分类
// （`workunit.ClassifyFinish`）自己的词表，判据在哪、哨兵就在哪——否则契约包要反过来
// import 本包去认它们。这里是**引用**而不是定义，`errors.Is` 链上一路照旧。
var ErrUncommittedChanges = workunit.ErrUncommittedChanges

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

type WorktreeManagerDeps struct {
	Root func() string // 进程默认项目根（原 r.projectScope.Root）
	// RootFor 按**会话键**解析项目根：现场落在它自己会话的根下（一个会话一套工作台）。
	// 该键未绑定 / 未装配时回落 Root()。必须非空实现才能启用逐会话现场。
	RootFor func(sessionKey string) string
	// KnownRoots 返回本进程当前认得的全部会话根（去重由调用方/本包负责）。
	//
	// Prune 必须逐根回收：现场不再只长在一个进程根下，一个进程里会有**多份**
	// `git worktree list`（每个会话根一份）。只扫单一根 → 别的根下的孤儿永不回收；
	// 拿错根去判 → 删掉别的会话的现场。
	KnownRoots func() []string
	// Phase 是机械阶段的诊断观察者（可选）。生产装配不注入；留着供测试与本地诊断观察
	// rebase/merge 的进行位置。生命周期阶段（如 awaiting_merge）归 workunit.Host。
	Phase func(ctx context.Context, nodeID, status string)
}

// 收尾串行化常量。
const (
	// finishMailboxCap 是收尾命令待办上限：积压只可能来自"很多节点同时收工"。
	finishMailboxCap = 256
	// finishSubmitTimeout 是投递上限：actor 已关闭或队列异常时调用方不被无限挂住。
	finishSubmitTimeout = 2 * time.Second
)

// pruneInterval 是残留回收（Prune）的最小间隔。
//
// Prune 的代价不是一个函数调用，而是**两个 git 子进程**（`worktree list --porcelain`
// + `worktree prune`，每个还带 60s 超时与进程创建开销）。Windows 上实测：空闲 216ms，
// 与并发 git 活动撞车时可到 547ms 以上。它是一次 GC，产物只有一行日志——不该出现在
// 任何人等待的路径上（见 SchedulePrune）。
const pruneInterval = 30 * time.Second

// gitFn 是 worktree 包内的 git 注入点：组件走 w.git（测试可替换为 fake），包级入口
// 走 GitRunner。同一份实现同时服务"收尾自动释放"与"验收释放"两条入口，靠的就是把
// git 当参数传下去，而不是各写一份。
type gitFn func(root string, args ...string) (string, error)

type WorktreeManager struct {
	mu        sync.Mutex
	worktrees map[string]*NodeWorktree // nodeID → worktree（仅 RoleSubAgent 节点）
	// beginning 是**正在创建**的现场路径（`worktree add` 已发起、尚未在册）。Prune 跳过
	// 它们：创建窗口里现场「干净且不在册」，正好命中孤儿判据——后台回收与并发建现场
	// 撞上时，这个集合是唯一的护栏（见 Prune 的跳过条件）。
	beginning map[string]struct{}
	git       gitFn
	deps      WorktreeManagerDeps
	// finishActor 是收尾段的**单写者**：rebase / merge / cleanup 都要动主工作区的
	// 索引与 .git，而 fork 的一批子代理是**并发收工**的——谁都不排队就会撞
	// index.lock、交错合并、cleanup 撞车。唯一消费者 = 同一时刻只有一个收尾在跑。
	// （nil = 未装配 actor，直接执行；测试用它做"无串行化"对照。）
	finishActor *actor.Actor[finishCommand]

	// 残留回收的后台面（见 SchedulePrune）：pruneCh 容量 1 = 合并（已有待办就丢弃
	// 后来的请求），pruneStop/pruneDone 是关闭握手，pruneLast 是节流锚点。
	pruneCh   chan struct{}
	pruneStop chan struct{}
	pruneDone chan struct{}
	pruneMu   sync.Mutex
	pruneLast time.Time

	closeOnce sync.Once
}

// finishCommand 是投给 finishActor 的一条收尾命令。
type finishCommand struct {
	ctx    context.Context
	nodeID string
	wt     *NodeWorktree
	reply  chan error
}

func NewWorktreeManager(deps WorktreeManagerDeps) *WorktreeManager {
	manager := &WorktreeManager{
		worktrees: make(map[string]*NodeWorktree),
		beginning: make(map[string]struct{}),
		git:       GitRunner,
		deps:      deps,
		pruneCh:   make(chan struct{}, 1),
		pruneStop: make(chan struct{}),
		pruneDone: make(chan struct{}),
	}
	manager.finishActor = actor.New(manager.handleFinish, actor.WithCap(finishMailboxCap))
	go manager.pruneLoop()
	return manager
}

// handleFinish 是 finishActor 的唯一消费者：串行执行一次收尾并把结果回给投递方。
func (w *WorktreeManager) handleFinish(command finishCommand) {
	err := w.finishOnce(command.ctx, command.nodeID, command.wt)
	select {
	case command.reply <- err:
	default:
		// 投递方已放弃等待（超时/上下文取消）：不阻塞消费者。
	}
}

// submitFinish 把一次收尾投给单写者并等结果。
func (w *WorktreeManager) submitFinish(ctx context.Context, nodeID string, wt *NodeWorktree) error {
	if w.finishActor == nil {
		return w.finishOnce(ctx, nodeID, wt)
	}
	reply := make(chan error, 1)
	command := finishCommand{ctx: ctx, nodeID: nodeID, wt: wt, reply: reply}
	if !w.finishActor.SendTimeout(command, finishSubmitTimeout) {
		return fmt.Errorf("worktree %q: finish queue is closed or saturated", nodeID)
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-w.finishActor.Done():
		return fmt.Errorf("worktree %q: worktree manager is closed", nodeID)
	}
}

// SchedulePrune 把一次残留回收**排到后台**，立即返回。
//
// 为什么要异步：Prune 曾经直接挂在会话热挂载的 `RestoreSubagentAnchors` 里，于是每次
// 切会话都要等两个 git 子进程（实测空闲 216ms、嵌套会话并发跑工具时 263-547ms），
// 而它唯一的产出是一行日志。用户点一下切会话不该等一个 GC——实测归因：一次热切换
// 95%+ 的时间就花在这里，会话本身的内容装载是亚毫秒级。
//
// **顺序不变**：调用方仍须在「认领现场」之后再排回收。Prune 的判据是「不在册 + 干净」
// （见 Runtime.RestoreSubagentAnchors 与 runtime_teamwork_scene.go），认领晚了现场
// 就已经被当孤儿删掉了——异步只改变"什么时候跑"，不改变"跑之前谁必须在册"。
//
// 合并 + 节流：已有待办就丢弃本次（通道容量 1），距上次回收不足 pruneInterval 也不排队。
// 切十次会话只产生一次回收，且一次也不占切换线程。
func (w *WorktreeManager) SchedulePrune() {
	if w == nil {
		return
	}
	w.pruneMu.Lock()
	if !w.pruneLast.IsZero() && time.Since(w.pruneLast) < pruneInterval {
		w.pruneMu.Unlock()
		return
	}
	w.pruneMu.Unlock()
	select {
	case w.pruneCh <- struct{}{}: // 排上
	default: // 已有待办：合并掉本次
	}
}

// pruneLoop 是后台回收的唯一消费者：串行执行 Prune 并把结果记成日志。
// Prune 的结论（删了哪些孤儿、留了哪些脏现场）原本由调用方打印；改动只把等待挪走，
// 读数照旧留痕，只是落在 GC 自己的线程上。
func (w *WorktreeManager) pruneLoop() {
	defer close(w.pruneDone)
	for {
		select {
		case <-w.pruneStop:
			return
		case <-w.pruneCh:
			w.pruneMu.Lock()
			w.pruneLast = time.Now()
			w.pruneMu.Unlock()
			pruned, err := w.Prune()
			if err != nil {
				log.Printf("seelex: 回收 worktree 残留失败：%v", err)
				continue
			}
			if len(pruned.Removed) > 0 || len(pruned.Kept) > 0 {
				log.Printf("seelex: worktree 残留回收：删除 %d（孤儿），保留 %d（有未提交改动）",
					len(pruned.Removed), len(pruned.Kept))
			}
		}
	}
}

// Close 幂等关闭：先停后台回收（跑完手上那一次就退出），再停收尾单写者并等它收工。
func (w *WorktreeManager) Close() {
	if w == nil {
		return
	}
	w.closeOnce.Do(func() {
		close(w.pruneStop)
		<-w.pruneDone
		if w.finishActor != nil {
			w.finishActor.Close()
			w.finishActor.Wait()
		}
	})
}

// worktreeFor 返回节点的 worktree（无 → nil）。
func (w *WorktreeManager) worktreeFor(nodeID string) *NodeWorktree {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.worktrees[nodeID]
}

// RegisteredCount 返回当前注册的 worktree 数（测试/诊断读取面）。
func (w *WorktreeManager) RegisteredCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.worktrees)
}

// Begin 为节点创建 worktree（降级返回 nil）：
//   - entry 节点（RoleAgent）共享主工作区；
//   - 非 git 仓库 → 降级共享工作区；
//   - 创建成功 → 注册并返回；创建失败 → 降级（不阻断执行）。
func (w *WorktreeManager) Begin(scope dto.SceneScope, nodeID string) *NodeWorktree {
	if scope.Role != model.RoleSubAgent {
		return nil
	}
	return w.beginNamed(nodeID)
}

// SceneRequest 是建一块现场的完整请求（逐会话工作台的入口）。
//
// NodeID 决定路径与分支命名（`<repoBase>-seelex-<nodeID>` / `seelex/<nodeID>`）；
// SessionKey 决定**落在哪个项目根下**（现场归它自己的会话）；MergeTargetRoot /
// MergeTargetBranch 记"产出最终合回哪儿"，缺省回落 Root / MainBranch（同仓库收尾）。
type SceneRequest struct {
	NodeID            string
	SessionKey        string
	MergeTargetRoot   string
	MergeTargetBranch string
}

// BeginScene 按请求开一块现场（严格：任何失败都返回 typed error）。
//
// 这是**逐会话**入口：同一进程里不同会话各有自己的项目根，现场互不串根。
// 既有 `BeginNamed*` 系列保留为"进程默认根"的兼容 wrapper。
func (w *WorktreeManager) BeginScene(req SceneRequest) (*NodeWorktree, error) {
	req.NodeID = strings.TrimSpace(req.NodeID)
	if w == nil || req.NodeID == "" {
		return nil, strictWorktreeError(req.NodeID, WorktreeErrorUnavailable,
			errors.New("worktree manager or node id is empty"))
	}
	return w.beginScene(req)
}

// BeginNamed 为非子代理的**编排节点**创建 worktree：teammate 的每一个 Work Item 都是
// 这样一个节点（一 Work Item 一个 worktree）。它与 Begin 走同一条实现、同一套命名与
// 幂等规则，只是不要求调用方先构造一个 SceneScope——编排面只认"这件事的 id"。
func (w *WorktreeManager) BeginNamed(nodeID string) *NodeWorktree {
	wt, _ := w.BeginNamedStrict(nodeID)
	return wt
}

// BeginNamedStrict 是 teammate / Work Item 的严格创建入口：任何失败都返回 typed
// error，调用方不得自行降级。现有 BeginNamed 只保留为旧调用方的兼容 wrapper。
func (w *WorktreeManager) BeginNamedStrict(nodeID string) (*NodeWorktree, error) {
	nodeID = strings.TrimSpace(nodeID)
	if w == nil || nodeID == "" {
		return nil, strictWorktreeError(nodeID, WorktreeErrorUnavailable, errors.New("worktree manager or node id is empty"))
	}
	return w.beginNamedStrict(nodeID)
}

// WorktreeForNode 返回在册现场（无 → nil）。合并/释放按 id 取现场时用。
func (w *WorktreeManager) WorktreeForNode(nodeID string) *NodeWorktree { return w.worktreeFor(nodeID) }

// beginNamed 为 nodeID 开一个现场（幂等）。四种情况**分清楚**，任何一条路径都
// 不得对已存在的现场执行 `git worktree remove --force`：
//
//	① 目录已在本 repo 的 worktree 清单里 → 认领（重启后重派同一 nodeID 走这一条）；
//	② 目录在、却不是本管理器认得的工作树 → 不碰它，降级共享工作区；
//	③ 目录不在而 `seelex/<nodeID>` 分支已在 → 用**既有分支**建现场（不加 `-b`）；
//	④ 目录与分支都不在 → 新建（`-b`）。
//
// 修复前的第 ①/③ 两条都不存在：第 ① 条被当成"残留"（`worktree remove --force` 丢掉
// 未提交产出 + `branch -D`），第 ③ 条因 `add -b` 撞上已存在的分支而必然失败——两条合在
// 一起就是"重启后现场被当孤儿删掉 / 重派丢未提交产出"（F4/F5）。
func (w *WorktreeManager) beginNamed(nodeID string) *NodeWorktree {
	wt, _ := w.beginNamedStrict(nodeID)
	return wt
}

func (w *WorktreeManager) beginNamedStrict(nodeID string) (*NodeWorktree, error) {
	return w.beginScene(SceneRequest{NodeID: strings.TrimSpace(nodeID)})
}

// rootFor 解析会话键对应的项目根：优先按会话，未绑定/未装配回落进程默认根。
func (w *WorktreeManager) rootFor(sessionKey string) string {
	if w == nil || w.deps.RootFor == nil {
		return w.deps.Root()
	}
	if root := strings.TrimSpace(w.deps.RootFor(strings.TrimSpace(sessionKey))); root != "" {
		return root
	}
	return w.deps.Root()
}

// knownRoots 返回 Prune 要逐根扫的全部会话根：deps 报的根 ∪ 在册现场的根 ∪ 进程根。
//
// 去重后保序（先进程根，再各会话根），保证"漏扫某个根"不可能发生——漏扫 = 那个根下的
// 孤儿永不回收。
func (w *WorktreeManager) knownRoots() []string {
	seen := map[string]struct{}{}
	roots := make([]string, 0, 4)
	add := func(root string) {
		root = strings.TrimSpace(root)
		if root == "" {
			return
		}
		key := filepath.Clean(root)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		roots = append(roots, root)
	}
	if w.deps.Root != nil {
		add(w.deps.Root())
	}
	if w.deps.KnownRoots != nil {
		for _, root := range w.deps.KnownRoots() {
			add(root)
		}
	}
	w.mu.Lock()
	for _, wt := range w.worktrees {
		if wt != nil {
			add(wt.Root)
		}
	}
	w.mu.Unlock()
	return roots
}

// beginScene 是建现场的唯一实现。四种情况**分清楚**，任何一条路径都
// 不得对已存在的现场执行 `git worktree remove --force`：
//
//	① 目录已在本 repo 的 worktree 清单里 → 认领（重启后重派同一 nodeID 走这一条）；
//	② 目录在、却不是本管理器认得的工作树 → 不碰它，降级共享工作区；
//	③ 目录不在而 `seelex/<nodeID>` 分支已在 → 用**既有分支**建现场（不加 `-b`）；
//	④ 目录与分支都不在 → 新建（`-b`）。
//
// 修复前的第 ①/③ 两条都不存在：第 ① 条被当成"残留"（`worktree remove --force` 丢掉
// 未提交产出 + `branch -D`），第 ③ 条因 `add -b` 撞上已存在的分支而必然失败——两条合在
// 一起就是"重启后现场被当孤儿删掉 / 重派丢未提交产出"（F4/F5）。
func (w *WorktreeManager) beginScene(req SceneRequest) (*NodeWorktree, error) {
	nodeID := req.NodeID
	// 幂等：同一 nodeID 已有在册现场就直接复用，绝不重建。路径/分支只按 nodeID
	// 命名（`<repo>-seelex-<nodeID>` / `seelex/<nodeID>`），所以跨会话、跨批次同名
	// 的第二次 Begin 会指向**同一个目录**——重建前那句 `worktree remove --force`
	// 会把一个正在被使用的现场删掉。
	if existing := w.worktreeFor(nodeID); existing != nil {
		return existing, nil
	}
	root := w.rootFor(req.SessionKey)
	if root == "" {
		return nil, strictWorktreeError(nodeID, WorktreeErrorUnavailable, errors.New("project root is not configured"))
	}
	if !w.isGitRepository(root) {
		return nil, strictWorktreeError(nodeID, WorktreeErrorNotGitRepository, errors.New("project root is not a git repository"))
	}
	mainBranch, err := w.git(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || mainBranch == "" {
		return nil, strictWorktreeError(nodeID, WorktreeErrorInvalidHead, err)
	}
	baseCommit, err := w.git(root, "rev-parse", "HEAD")
	if err != nil {
		return nil, strictWorktreeError(nodeID, WorktreeErrorInvalidHead, err)
	}
	wtPath := w.scenePath(root, nodeID)
	branch := "seelex/" + nodeID

	// ① 既有现场：认领而不是重建。重启（新管理器、空注册表）之后重派同一个 nodeID
	//    走的就是这一条——旧目录与它里面的未提交产出原样留下。
	if adopted := w.adoptFor(req); adopted != nil {
		return adopted, nil
	}
	// 从这里往下会**新建现场目录**：先登记「正在创建」，让后台 Prune 在创建窗口里别把
	// 它当孤儿——此刻它既不在册、也没有未提交改动，正好命中孤儿的两条判据（见 Prune）。
	defer w.claimSceneCreation(wtPath)()
	// ② 目录在、却不在 `git worktree list` 里：那不是本管理器的资产（别人放的目录、
	//    或不是工作树的残留）。删它等于替人决定丢东西——不碰，显式失败。
	if _, statErr := os.Stat(wtPath); statErr == nil {
		return nil, strictWorktreeError(nodeID, WorktreeErrorPathConflict,
			fmt.Errorf("path already exists and is not a managed worktree: %s", wtPath))
	}
	// ③ 分支已在而目录不在：用**既有分支**建现场（`worktree add <path> <branch>`，
	//    不用 `-b`）。分支上已经提交的产出因此能找回，而不是被 `branch -D` 丢掉。
	if w.branchExists(root, branch) {
		if _, err := w.git(root, "worktree", "add", wtPath, branch); err != nil {
			return nil, strictWorktreeError(nodeID, WorktreeErrorBranch, err)
		}
		return w.register(nodeID, w.sceneRecord(req, root, wtPath, branch,
			w.baselineFor(branch, mainBranch), mainBranch)), nil
	}
	// ④ 目录与分支都不在：新建。
	if _, err := w.git(root, "worktree", "add", "-b", branch, wtPath, "HEAD"); err != nil {
		return nil, strictWorktreeError(nodeID, WorktreeErrorCreateFailed, err)
	}
	return w.register(nodeID, w.sceneRecord(req, root, wtPath, branch, baseCommit, mainBranch)), nil
}

// sceneRecord 造一条现场登记：归属会话、所在根、以及**产出最终合回哪儿**。
//
// 合回目标缺省回落"同根 + 同分支"（老的同仓库收尾语义）；一旦现场长在别的会话根下，
// 调用方必须显式给 MergeTargetRoot——两条根不同，推不出同一个 repository。
func (w *WorktreeManager) sceneRecord(
	req SceneRequest, root, path, branch, baseCommit, mainBranch string,
) *NodeWorktree {
	targetRoot := strings.TrimSpace(req.MergeTargetRoot)
	if targetRoot == "" {
		targetRoot = root
	}
	targetBranch := strings.TrimSpace(req.MergeTargetBranch)
	if targetBranch == "" {
		targetBranch = mainBranch
	}
	return &NodeWorktree{
		Path: path, Branch: branch, BaseCommit: baseCommit, MainBranch: mainBranch,
		SessionKey:        strings.TrimSpace(req.SessionKey),
		Root:              root,
		MergeTargetRoot:   targetRoot,
		MergeTargetBranch: targetBranch,
	}
}

// Adopt 认领一个**既有的**现场（按 nodeID）：把磁盘上已经建好、且确实是本 repo 的
// worktree 的目录重新登记进注册表——不重建、不 remove、不 branch -D。
//
// 为什么必须有它：Begin/beginNamed 的幂等只看内存注册表，而注册表是进程态。重启之后
// 一个"已经被建出来"的现场在新管理器眼里等于不存在（F4 探针实测：`worktree add -b`
// 因分支已存在而失败 → 落到残留清理分支 → 目录与 `seelex/<nodeID>` 分支一起没了）。
// 认领把它重新变成在册现场，下游两件事因此成立：`bindWorkerProjectRoot` 能拿到现场
// 路径（而不是回退主会话根），`Prune` 的"不在册"判据不再误判它是孤儿。
//
// 判据（三条都要成立，任一不成立一律返回 nil，绝不猜测、绝不清理）：
//   - 路径符合本管理器的命名（`<repoBase>-seelex-<nodeID>`）；
//   - 目录真的在；
//   - 它是本 repo 在 `git worktree list` 里的一行。
//
// 已在册 → 直接返回既有登记（幂等）。
func (w *WorktreeManager) Adopt(nodeID string) *NodeWorktree {
	return w.adoptFor(SceneRequest{NodeID: strings.TrimSpace(nodeID)})
}

// AdoptScene 按请求认领一块既有现场（逐会话版）：根按 req.SessionKey 解析，
// 归属与合回目标一并记进登记。恢复链（认领团队现场）走这一条。
func (w *WorktreeManager) AdoptScene(req SceneRequest) *NodeWorktree {
	req.NodeID = strings.TrimSpace(req.NodeID)
	return w.adoptFor(req)
}

func (w *WorktreeManager) adoptFor(req SceneRequest) *NodeWorktree {
	nodeID := req.NodeID
	if w == nil || nodeID == "" {
		return nil
	}
	if existing := w.worktreeFor(nodeID); existing != nil {
		return existing
	}
	root := w.rootFor(req.SessionKey)
	if root == "" || !w.isGitRepository(root) {
		return nil
	}
	wtPath := w.scenePath(root, nodeID)
	if !w.isManagedPath(root, wtPath) {
		return nil
	}
	// 认领也是「从磁盘认一条既有现场」：在 `worktreeEntryAt` 到 `register` 之间它同样
	// 干净且不在册，后台 Prune 若此刻跑就会把它当孤儿删掉。
	defer w.claimSceneCreation(wtPath)()
	entry, ok := w.worktreeEntryAt(root, wtPath)
	if !ok {
		return nil
	}
	branch := strings.TrimSpace(entry.branch)
	if branch == "" {
		branch = "seelex/" + nodeID
	}
	mainBranch, _ := w.git(root, "rev-parse", "--abbrev-ref", "HEAD")
	return w.register(nodeID, w.sceneRecord(req, root, wtPath, branch,
		w.baselineFor(branch, mainBranch), mainBranch))
}

// sceneNameInfix 是现场目录名的**唯一拼法**：`<repoBase>-seelex-<nodeID>`（分支同源，
// `seelex/<nodeID>`）。建现场（beginNamed/Adopt）、认现场（isManagedPath）都从这里拼，
// 不许再各写一遍字面量——两处各拼一遍的代价是改名时漏一处，现场立刻"没人认识"。
const sceneNameInfix = "-seelex-"

// sceneDirName 拼一个 nodeID 的现场目录名。
func sceneDirName(repoBase, nodeID string) string {
	return repoBase + sceneNameInfix + nodeID
}

// sceneDirPrefix 是"由本管理器命名的现场"目录名前缀（isManagedPath 的判据）。
func sceneDirPrefix(repoBase string) string {
	return repoBase + sceneNameInfix
}

// scenePath 返回 nodeID 的现场路径（与 beginNamed 同一条命名）。
func (w *WorktreeManager) scenePath(root, nodeID string) string {
	return filepath.Join(filepath.Dir(root), sceneDirName(filepath.Base(root), nodeID))
}

// claimSceneCreation 登记一个「正在创建」的现场路径，返回释放函数——释放即视为
// 创建窗口结束（此后该路径要么已 register 在册，要么创建失败）。用法：
//
//	defer w.claimSceneCreation(wtPath)()
//
// 作用域只有一件事：让 Prune 在创建窗口里跳过这条路径。窗口内的现场**干净且不在册**，
// 与孤儿的两条判据完全重合，后台回收若恰好此刻跑就会被误删。
func (w *WorktreeManager) claimSceneCreation(path string) func() {
	w.mu.Lock()
	w.beginning[path] = struct{}{}
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		delete(w.beginning, path)
		w.mu.Unlock()
	}
}

// sceneBeingCreated 报告某路径是否正处在创建窗口（`worktree add` 已发起、尚未在册）。
func (w *WorktreeManager) sceneBeingCreated(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.beginning[path]
	return ok
}

// register 把一份现场登记进注册表并返回它。
func (w *WorktreeManager) register(nodeID string, wt *NodeWorktree) *NodeWorktree {
	w.mu.Lock()
	w.worktrees[nodeID] = wt
	w.mu.Unlock()
	return wt
}

// worktreeEntryAt 返回某路径在 `git worktree list` 里的登记（目录不在或不在册 → false）。
//
// 这是"认领"与"扫目录"的分界：判据来自 git 自己的登记，而不是"磁盘上有个同名目录"。
func (w *WorktreeManager) worktreeEntryAt(root, path string) (worktreeEntry, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return worktreeEntry{}, false
	}
	entries, err := w.listWorktrees(root)
	if err != nil {
		return worktreeEntry{}, false
	}
	for _, entry := range entries {
		if worktreePathEqual(entry.path, path) {
			return entry, true
		}
	}
	return worktreeEntry{}, false
}

// branchExists 报告本地分支是否已存在。判据取"rev-parse 拿到了一个非空输出"：
// 分支不存在时 git 报错，形状因版本而异，空输出不算存在。
func (w *WorktreeManager) branchExists(root, branch string) bool {
	out, err := w.git(root, "rev-parse", "--verify", "refs/heads/"+branch)
	return err == nil && strings.TrimSpace(out) != ""
}

// baselineFor 返回分支与主分支的分叉点，作为合并判定基线（BaseCommit）。
// 算不出来（分支/主分支名缺失、git 不可用）→ 退回主分支 HEAD。
func (w *WorktreeManager) baselineFor(branch, mainBranch string) string {
	root := w.deps.Root()
	if root != "" && branch != "" && mainBranch != "" {
		if out, err := w.git(root, "merge-base", branch, mainBranch); err == nil {
			if trimmed := strings.TrimSpace(out); trimmed != "" {
				return trimmed
			}
		}
	}
	out, _ := w.git(root, "rev-parse", "HEAD")
	return strings.TrimSpace(out)
}

// Finish 执行**一次**收尾：由单写者 actor 串行执行 变基兜底 → 提交判定 → merge →
// 清理（同批子代理并发收工也不会撞 .git）。任何错误返回时 worktree 保留现场。
//
// 它只交回**事实 + 类型化错误**，不决定重试与成败分类：
//   - 现场有未提交改动（且没有提交）→ 包装 ErrUncommittedChanges；
//   - 主工作区挡路（合并尚未开始就被挡下）→ 包装 ErrMergeBlockedByMain；
//   - 其余错误 → 真实 git / 现场登记失败。
//
// 要不要等、等多久、挡路算不算失败，唯一实现在 `workunit.Host`。
func (w *WorktreeManager) Finish(ctx context.Context, nodeID string, wt *NodeWorktree) error {
	if wt == nil {
		return nil
	}
	return w.submitFinish(ctx, nodeID, wt)
}

// finishOnce 是单次收尾的实际实现：只由 finishActor 串行调用（同一时刻只有一个
// 收尾在改主工作区），因此这里不再自带互斥，也不重试。
func (w *WorktreeManager) finishOnce(ctx context.Context, nodeID string, wt *NodeWorktree) error {
	root := w.deps.Root()
	w.phase(ctx, nodeID, "rebasing")
	behind, err := w.branchBehindBase(nodeID, wt)
	if err != nil {
		return err
	}
	if behind {
		// 落后就在**子代理自己的现场**里变基：主工作区一动不动，不需要人出手。
		if out, rebaseErr := w.git(wt.Path, "rebase", wt.MainBranch); rebaseErr != nil {
			conflicts, _ := w.conflictFilesIn(wt.Path)
			return fmt.Errorf("worktree %q: rebase onto %s failed (resolve conflicts in %s): %v\n%s\n冲突文件: %v", nodeID, wt.MainBranch, wt.Path, rebaseErr, out, conflicts)
		}
	}
	commits, err := w.commitCountSince(nodeID, wt)
	if err != nil {
		return err
	}
	if commits == 0 {
		dirty, err := w.worktreeDirty(wt)
		if err != nil {
			return fmt.Errorf("worktree %q: check dirty state: %w", nodeID, err)
		}
		if dirty {
			return fmt.Errorf("worktree %q: subagent left uncommitted changes (finish protocol git add -A && git commit 未执行); files preserved in %s: %w", nodeID, wt.Path, ErrUncommittedChanges)
		}
		return w.cleanup(root, wt)
	}
	if err := w.alignMergeTarget(root, nodeID, wt); err != nil {
		return err
	}
	w.phase(ctx, nodeID, "merging")
	if out, mergeErr := w.git(root, "merge", "--no-edit", wt.Branch); mergeErr != nil {
		if isMergeBlockedEvidence(out, mergeErr) {
			// 合并**没开始就被主工作区挡下**：交回事实（可重试由生命周期实现决定；
			// 主工作区没被改成半成品，所以重试是安全的）。
			return &mergeBlockedError{nodeID: nodeID, path: wt.Path, detail: firstEvidenceLine(out, mergeErr)}
		}
		conflicts, _ := w.conflictFilesIn(root)
		return fmt.Errorf("worktree %q: merge %s into %s failed (resolve conflicts in the main workspace, or git merge --abort): %v\n%s\n冲突文件: %v", nodeID, wt.Branch, wt.MainBranch, mergeErr, out, conflicts)
	}
	return w.cleanup(root, wt)
}

// phase 在注入机械阶段观察者时转发。生产装配不注入（生命周期阶段归 workunit.Host），
// 因此这里保持 nil 安全。
func (w *WorktreeManager) phase(ctx context.Context, nodeID, status string) {
	if w == nil || w.deps.Phase == nil {
		return
	}
	w.deps.Phase(ctx, nodeID, status)
}

// alignMergeTarget 把主工作区切到**现场记录的那条收尾分支**（`wt.MainBranch`，建现场
// 时记下）再合并。
//
// 为什么必须有这一步：收尾段里有**三处**要用"这次合到哪条分支"这一个事实——
// 变基目标（`git rebase wt.MainBranch`）、落后判定（`HEAD..wt.MainBranch`）与合并目标。
// 前两处读的是现场记录，而 `git merge` 默认合进**主工作区当前所在的分支**：主工作区的
// 当前分支一旦在工作途中漂走（leader 切分支、另一次会话/人工把项目根绑到别的工作区、
// 人工 rebase），同一批里先收尾的就落在旧分支、后收尾的落在新分支——先前那份"已经合
// 回来"的产出被踢成另一个分支上的孤儿（2026-10-06 红灯用例：A 合进 side、B 合进 main，
// 收尾 B 之后主分支上只剩 B）。
//
// 判据只有一处：目标分支 = 现场记录的分支（`classifySceneMergeTarget`）；不一致就**先切回去
// 再合**。切不动（主工作区有在途改动挡路、分支已不存在）按既有的两类语义收口：挡路 →
// ErrMergeBlockedByMain（由生命周期实现决定是否等待重试），其余 → 硬失败并带上 git 原文
// （现场保留）。
//
// 空栏（登记不全）**不再静默**：过去这里 `return nil`，等于"没有可切的目标 → 合进当前 HEAD"，
// M2 在这条路上等于没装——而且上一步 `branchBehindBase` 会把空栏拼成 `HEAD..`（git 静默给 0），
// 于是一条"有产出没合回"的现场会被当成"没有提交"清理掉。现在缺栏一律显式发声（见
// `missingMergeTarget`），现场保留。
func (w *WorktreeManager) alignMergeTarget(root, nodeID string, wt *NodeWorktree) error {
	kind, target := classifySceneMergeTarget(wt.MainBranch)
	switch kind {
	case sceneMergeTargetMissing:
		return missingMergeTarget(nodeID, wt)
	case sceneMergeTargetDetached:
		// 建现场时主工作区是游离 HEAD：没有可切的目标，维持原语义（合并进当前 HEAD）。
		return nil
	}
	current, err := w.git(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		// 读不到当前分支：不新增失败面，交给下面的 merge 自己去失败/成功。
		return nil
	}
	if strings.TrimSpace(current) == target {
		return nil
	}
	if out, checkoutErr := w.git(root, "checkout", target); checkoutErr != nil {
		if isMergeBlockedEvidence(out, checkoutErr) {
			return &mergeBlockedError{nodeID: nodeID, path: wt.Path, detail: firstEvidenceLine(out, checkoutErr)}
		}
		return fmt.Errorf("worktree %q: 主工作区在分支 %q 上，本次收尾要合回现场记录的 %q，切不回去（现场保留在 %s）：%v\n%s",
			nodeID, strings.TrimSpace(current), target, wt.Path, checkoutErr, out)
	}
	return nil
}

// firstEvidenceLine 从 git 证据里取一行摘要（原文可能多行；诊断取首行）。
func firstEvidenceLine(stderr string, callErr error) string {
	for _, line := range strings.Split(stderr, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	if callErr != nil {
		return callErr.Error()
	}
	return "main workspace is not mergeable"
}

// Release 在节点结束时从注册表移除（成功路径已清理；失败路径保留现场但解除注册，
// 避免后续节点引用已失效路径）。
func (w *WorktreeManager) Release(nodeID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.worktrees, nodeID)
}

// Restore 从持久化记录重建 worktree 注册表（重启/恢复锚点）：
// 崩溃遗留节点的现场信息（path/branch/baseCommit）重新登记，
// NodeWorktreeInfoFor 恢复可用。
//
// **已不存在的目录不登记**：手工删掉目录（或它从未真正建成）后，把路径重新登记成
// 「现场」会造出幽灵条目——`Info` 会报一个不存在的路径，`team_close` 收口步 2 会对着
// 它跑 `git status` 而失败。恢复的判据是「锚点 + 目录真的在」。
//
// 登记进来的路径**按记录原样保存**（记录是持久化事实，不做改写）；**比较**一律走
// `worktreePathEqual`（`sceneRegistered` / `worktreeEntryAt` / `Prune` 的清单过滤）：
// git 输出的 `/` 与本地 `filepath.Join` 拼出的 `\`、盘符大小写都可能不同。
//
// **已在册的 nodeID 不覆盖**（U2）：现场有两个登记来源（`Adopt` 走计划/账本、本函数走记录
// 投影），而记录是**投影**——teammate 记录只写 Path/Branch（`teamUnitWorktreeRecord`），
// MainBranch/BaseCommit 天生是空的，而这两栏正是收尾要用的事实（`alignMergeTarget` 读
// MainBranch 决定合回哪条分支、变基读 BaseCommit）。本进程在册的那一份来自 `beginNamed` /
// `Adopt`（同一现场、更准），覆盖它等于把"合回现场记录的分支"静默降级成"合进当前 HEAD"
// ——所以这里与 `Adopt`/`beginNamed` 同一条判据：**谁先到都一样**，先到的那份留下。
func (w *WorktreeManager) Restore(records []storeworkunit.Record) {
	if w == nil || len(records) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, record := range records {
		wt := record.Worktree
		if record.NodeID == "" || wt.Path == "" || wt.Branch == "" {
			continue
		}
		if w.worktrees[record.NodeID] != nil {
			// 已在册：这一份比记录更接近现场（记录可能缺栏位、可能过期）。
			continue
		}
		if info, err := os.Stat(wt.Path); err != nil || !info.IsDir() {
			continue
		}
		w.worktrees[record.NodeID] = &NodeWorktree{
			Path:       wt.Path,
			Branch:     wt.Branch,
			BaseCommit: wt.BaseCommit,
			MainBranch: wt.MainBranch,
		}
	}
}

// Info 返回节点 worktree 现场信息（无现场 → false）。
func (w *WorktreeManager) Info(nodeID string) (NodeWorktreeInfo, bool) {
	wt := w.worktreeFor(nodeID)
	if wt == nil {
		return NodeWorktreeInfo{}, false
	}
	return NodeWorktreeInfo{Path: wt.Path, Branch: wt.Branch, MainBranch: wt.MainBranch, BaseCommit: wt.BaseCommit}, true
}

// sceneRegistered 报告某个 worktree 路径是否是本管理器**在册**的现场
// （可能正被某个节点使用，因此不是可以随手删掉的残留）。
//
// 比较走 `worktreePathEqual` 而不是逐字符相等：`git worktree list` 在 Windows 上输出的
// 分隔符（`/`）与盘符大小写可能与本地用 `filepath.Join` 拼出的路径（`\`）不同。逐字符比
// 会把一个**在册**的现场判成"不在册"——这正是"恢复出来的现场仍被 Prune 当孤儿删掉"的
// 第二个成因（第一个成因是现场根本没被登记，见 Adopt）。
func (w *WorktreeManager) sceneRegistered(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, wt := range w.worktrees {
		if worktreePathEqual(wt.Path, path) {
			return true
		}
	}
	return false
}

// PruneResult 是一次残留回收的读数：Removed = 已回收的孤儿 worktree 路径，
// Kept = 因有未提交改动而**故意保留**的现场路径。
type PruneResult struct {
	Removed []string
	Kept    []string
}

// Prune 回收**孤儿 worktree**：磁盘上仍是本仓库的 worktree（路径符合本管理器的
// 命名），但注册表里没有它。
//
// 为什么需要兜底清理器：worktree 只在成功收尾时 `git worktree remove`；失败/中断的
// 现场按设计「一律保留」（`Release` 只解除注册、不删磁盘），而全仓没有第二处清理——
// 每个残留 = 一份完整项目检出 + 一个 `seelex/<id>` 分支，磁盘随历史失败数无界增长。
//
// 判据（两条**都要**成立才删）：
//   - **不在册**：注册表（会话作用域的现场锚点）里没有它。恢复锚点必须先经 `Restore`
//     登记，否则恢复出来的现场会被这里当残留删掉——调用方务必先恢复、后清理。
//     （"在册"按 `sceneRegistered` 规范化后比较：git 输出的分隔符/盘符大小写与本地拼出的
//     路径可能不同，逐字符比会把在册现场误判成孤儿。）
//   - **不在创建窗口**：`claimSceneCreation` 登记过的路径跳过（见该函数）。
//   - **干净**：没有未提交改动。现场的未提交产出是人的资产，框架不替人做
//     「丢还是留」的决定（与 `ErrUncommittedChanges` 同一口径）。
//
// 本函数是**同步原语**（调用方等它跑完）：它要起 git 子进程，代价是百毫秒级，因此生产
// 路径**不该直接调它**——会话热挂载走 `SchedulePrune`（后台、合并、节流）。
// 这里保留同步形态，是因为「判定顺序」与「回收结论」需要能被测试直接观察。
//
// 未列在本仓库 worktree 清单里的路径一律不碰；`.git/worktrees` 里已经 prunable 的
// 元数据（手工删过目录）顺手用 `git worktree prune` 清掉。
func (w *WorktreeManager) Prune() (PruneResult, error) {
	result := PruneResult{}
	if w == nil {
		return result, nil
	}
	// 逐根回收：现场不再只长在一个进程根下。一个进程里有多少个会话根，就有多少份
	// `git worktree list` —— 漏扫 = 那个根下的孤儿永不回收；拿错根去判 = 删掉别的
	// 会话的现场。roots 来自 knownRoots()（进程根 ∪ deps 报的根 ∪ 在册现场的根）。
	var firstErr error
	for _, root := range w.knownRoots() {
		if root == "" || !w.isGitRepository(root) {
			continue
		}
		if err := w.pruneRoot(root, &result); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return result, firstErr
}

// pruneRoot 回收**某一个项目根**下的孤儿现场（Prune 的单根实现）。
func (w *WorktreeManager) pruneRoot(root string, result *PruneResult) error {
	entries, err := w.listWorktrees(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		// 主工作区（root 自己）不是现场：这一条比较同样走 worktreePathEqual——
		// git 输出的分隔符/盘符大小写与本地拼出的 root 可能不同，逐字符比会漏判。
		if worktreePathEqual(entry.path, root) || !w.isManagedPath(root, entry.path) || w.sceneRegistered(entry.path) {
			continue
		}
		// 正在创建（`worktree add` 已发起、尚未在册）的现场不是孤儿：它既不在册、
		// 也没有未提交改动，两条判据都会命中——这一段跳过必须留在 pathDirty 之前。
		if w.sceneBeingCreated(entry.path) {
			continue
		}
		dirty, dirtyErr := w.pathDirty(entry.path)
		if dirtyErr != nil || dirty {
			result.Kept = append(result.Kept, entry.path)
			continue
		}
		if _, removeErr := w.git(root, "worktree", "remove", "--force", entry.path); removeErr != nil {
			result.Kept = append(result.Kept, entry.path)
			continue
		}
		if entry.branch != "" {
			_, _ = w.git(root, "branch", "-D", entry.branch)
		}
		result.Removed = append(result.Removed, entry.path)
	}
	// 手删目录会留下 .git/worktrees 下的 prunable 元数据，且没有任何别的路径会清它。
	_, _ = w.git(root, "worktree", "prune")
	return nil
}

// worktreeEntry 是 `git worktree list --porcelain` 的一条读数。
type worktreeEntry struct{ path, branch string }

// listWorktrees 列出本仓库的全部 worktree（main + 各现场）。
func (w *WorktreeManager) listWorktrees(root string) ([]worktreeEntry, error) {
	out, err := w.git(root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktreeList(out), nil
}

// parseWorktreeList 解析 `git worktree list --porcelain` 的读数——**worktree 清单
// 只有这一份解析**（在册判定与列表都转调它，不再各自去啃人读格式）。
func parseWorktreeList(out string) []worktreeEntry {
	var entries []worktreeEntry
	current := worktreeEntry{}
	flush := func() {
		if current.path != "" {
			entries = append(entries, current)
		}
		current = worktreeEntry{}
	}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "worktree "):
			current.path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			current.branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		}
	}
	flush()
	return entries
}

// isManagedPath 判定一个 worktree 路径是否由本管理器命名（`<repoBase>-seelex-<nodeID>`，
// 与 Begin 同一条命名规则）。
func (w *WorktreeManager) isManagedPath(root, path string) bool {
	return strings.HasPrefix(filepath.Base(path), sceneDirPrefix(filepath.Base(root)))
}

// pathDirty 报告某个 worktree 是否有未提交改动。判据只有一份，见 pathDirtyWith。
func (w *WorktreeManager) pathDirty(path string) (bool, error) {
	return pathDirtyWith(w.git, path)
}

// PathDirty 报告某个工作区是否有未提交改动（包级入口：编排面用它）。
// 与组件内部（w.pathDirty / w.worktreeDirty）**同一份判据**，只是 git 注入点不同
// （GitRunner / w.git）。
func PathDirty(path string) (bool, error) {
	return pathDirtyWith(GitRunner, path)
}

// pathDirtyWith 是**脏判定的唯一实现**：`git status --porcelain` 非空即脏。
//
// ⚠ CRLF 幻影脏的**唯一修复点就是下面这一行**（`status --porcelain`）：本仓库
// `core.autocrlf=true`，行尾差异会让"内容其实一样"的文件被判成已修改。事故形状
// （见 docs/devlog/2026-08-11-agent-self-review.md）：收尾段这条判据在 worktree 里报 62 个"已修改"文件，
// 而 `git diff --ignore-cr-at-eol` 比完是空的、文件内容哈希 主工作区 == worktree。
// 要收窄这个判据（例如换成 `git diff --ignore-cr-at-eol --quiet`，或显式关掉
// autocrlf 再比）只在这里改一处——**但那是一次语义变更，得先有红灯用例**，
// 不许顺手改（本轮的 e2e/workunit_ports_test.go 那条"既有一律不动"的口径同样适用）。
func pathDirtyWith(git gitFn, path string) (bool, error) {
	out, err := git(path, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func (w *WorktreeManager) isGitRepository(root string) bool {
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		return true
	}
	_, err := w.git(root, "rev-parse", "--is-inside-work-tree")
	return err == nil
}

func (w *WorktreeManager) branchBehindBase(nodeID string, wt *NodeWorktree) (bool, error) {
	kind, target := classifySceneMergeTarget(wt.MainBranch)
	if kind != sceneMergeTargetBranch {
		if kind == sceneMergeTargetMissing {
			// 空栏**绝不拼** `HEAD..`：git 对空的一侧不报错、静默给 0（本机 git 2.51 实测
			// `git rev-list --count "HEAD.."` → `0`，exit 0），于是"缺栏"会被读成"没有落后"，
			// 一路静默走到 `cleanup` ——现场与分支一起被删、产出一个字节都没合回来，Finish 还报成功。
			return false, missingMergeTarget(nodeID, wt)
		}
		// 游离 HEAD：没有可比较的目标分支，不拼空 ref（合进当前 HEAD 的语义由 alignMergeTarget 维持）。
		return false, nil
	}
	out, err := w.git(wt.Path, "rev-list", "--count", "HEAD.."+target)
	if err != nil {
		return false, err
	}
	count, convErr := strconv.Atoi(strings.TrimSpace(out))
	if convErr != nil {
		return false, convErr
	}
	return count > 0, nil
}

func (w *WorktreeManager) commitCountSince(nodeID string, wt *NodeWorktree) (int, error) {
	if strings.TrimSpace(wt.BaseCommit) == "" {
		// 同 branchBehindBase：空栏**绝不拼** `..HEAD`（git 静默给 0）——否则"有产出要合回"会被
		// 读成"没有提交"，`finishOnce` 随即把现场当空现场 `cleanup` 掉。
		return 0, missingBaseline(nodeID, wt)
	}
	out, err := w.git(wt.Path, "rev-list", "--count", wt.BaseCommit+"..HEAD")
	if err != nil {
		return 0, err
	}
	count, convErr := strconv.Atoi(strings.TrimSpace(out))
	if convErr != nil {
		return 0, convErr
	}
	return count, nil
}

// worktreeDirty 报告某个现场是否有未提交改动：转调唯一实现（键 = wt.Path）。
func (w *WorktreeManager) worktreeDirty(wt *NodeWorktree) (bool, error) {
	return w.pathDirty(wt.Path)
}

func (w *WorktreeManager) conflictFilesIn(dir string) ([]string, error) {
	out, err := w.git(dir, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

// cleanup 是收尾自动释放的入口（Finish 的两条成功路径）。释放判据只有一份，见
// cleanupWorktreeWith：这里只把本组件的 git 注入点传下去。
func (w *WorktreeManager) cleanup(root string, wt *NodeWorktree) error {
	return cleanupWorktreeWith(w.git, root, wt)
}

// gitRunner 执行 git 命令（worktree 测试可用真实 git；命令经 ConfigureHiddenCommand
// 隐藏窗口，Windows 兼容）。60s 超时防挂起。
func GitRunner(root string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	winhide.Apply(cmd)
	cmd.Dir = root
	security.ConfigureHiddenCommand(cmd)
	var out, errOut strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("git %v: timed out after 60s", args)
	}
	if err != nil {
		return strings.TrimSpace(errOut.String()), fmt.Errorf("git %v: %w", args, err)
	}
	return strings.TrimSpace(out.String()), nil
}

// CleanupWorktree 删除 worktree 及其分支（合并完成后或无可合并提交时）。
// 包级薄包装：测试与宿主验收释放直接调用；组件内部走
// w.cleanup——两条入口转调**同一份实现**（cleanupWorktreeWith），只是 git 注入点不同
// （GitRunner / w.git），因此不可能再出现"同一个现场、两条入口两个结论"。
func CleanupWorktree(root string, wt *NodeWorktree) error {
	return cleanupWorktreeWith(GitRunner, root, wt)
}

// cleanupWorktreeWith 是**现场释放的唯一实现**：判据 = 「git 登记不在（或 remove 成功）
// = 已释放；登记还在而 `worktree remove --force` 失败 = 真失败，把 git 原文交回调用方」。
//
// **释放幂等**（2026-10-03 缺陷 A）：现场可能已被**上游**先收走——worker 回合结束的
// 自动尾插（MergeWorkspace → WorktreeManager.Finish → cleanup）在"有提交已合并 / 无
// 提交且干净"两条成功路径上都会 `git worktree remove`，但**没有**配一次 Release，于是
// 注册表与账本里的绑定还在、磁盘上的目录已经没了。随即 `team_accept` 的释放步骤对
// 同一份绑定**再动手一次**，就会对着一个已不存在的路径跑 `git worktree remove --force`，
// git 报 `exit status 128 / '<path>' is not a working tree`，把工作项卡在 review、
// 下游里程碑闸门打不开。
//
// 判据重复的代价（2026-10-06 收口）：幂等口径当时只落在包级那一份，收尾自动释放那一份
// 照旧非幂等，于是**同一个现场、两条入口两个结论**——见 worktree_release_judgment_test.go。
// 现在两条入口共用本函数。
//
// 真正的问题**不掩盖**：目录还在、且仍在 `git worktree list` 里，而 `git worktree
// remove --force` 失败时，照旧把 git 的原文（runner 的第一个返回值就是这条命令的
// stderr）带在报错里返回（调用方显式报错）。
func cleanupWorktreeWith(git gitFn, root string, wt *NodeWorktree) error {
	if wt == nil {
		return nil
	}
	// 顺序有意如此：**先动手、再按 git 登记判定**（不看 os.Stat）。
	// 权威不是"目录在不在"，而是"git 还认不认这份登记"：目录不在了而登记还在时，
	// `git worktree remove --force` 自己就把登记清掉（exit 0）；反过来，登记被
	// 上游收走了，这条命令会以 128 失败——那才是"已释放过"。把"目录不在了"当成
	// "已经放干净了"会漏掉真正的失败，也会让"收尾自动释放"与"验收释放"两条入口
	// 又分岔（2026-10-06 之前就是这样分岔的）。
	stderr, err := git(root, "worktree", "remove", "--force", wt.Path)
	if err == nil {
		deleteWorktreeBranchWith(git, root, wt.Branch)
		return nil
	}
	if !worktreeRegisteredWith(git, root, wt.Path) {
		// git 已不认识这个 worktree（登记被上游/手工收走，或本就没登记过）：
		// 这是"已释放过"，不是 remove 失败；只清可能残留的分支名。
		deleteWorktreeBranchWith(git, root, wt.Branch)
		return nil
	}
	return worktreeRemoveError(wt.Path, stderr, err)
}

// worktreeRemoveError 把 git 的原文留在报错里：注入的 runner 的第一个返回值就是这条
// 命令的 stderr（例如 `fatal: cannot remove a locked working tree; use 'remove -f -f'
// to override or unlock first`），只回 `exit status 128` 等于把"为什么没删掉"丢掉。
func worktreeRemoveError(path, stderr string, err error) error {
	if detail := strings.TrimSpace(stderr); detail != "" {
		return fmt.Errorf("git worktree remove --force %s: %s: %w", path, detail, err)
	}
	return fmt.Errorf("git worktree remove --force %s: %w", path, err)
}

// deleteWorktreeBranchWith 删除本地分支，忽略"分支不存在"（释放幂等的另一半：分支可能
// 已被上游一并删掉）。
func deleteWorktreeBranchWith(git gitFn, root, branch string) {
	if strings.TrimSpace(branch) == "" {
		return
	}
	_, _ = git(root, "branch", "-D", branch)
}

// gitWorktreeRegistered 报告某个路径是否仍在 `git worktree list` 的清单里
// （登记还在 = 还没释放；已不在 = 已释放，释放据此幂等）。包级薄包装：接线真实 git；
// 解析与比较只有一份（parseWorktreeList + worktreePathEqual）。
func gitWorktreeRegistered(root, path string) bool {
	return worktreeRegisteredWith(GitRunner, root, path)
}

// worktreeRegisteredWith 用注入的 git 判定"这条路径还在不在册"：清单按 porcelain 解析
// （唯一解析），路径比较统一走 worktreePathEqual。
func worktreeRegisteredWith(git gitFn, root, path string) bool {
	out, err := git(root, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	for _, entry := range parseWorktreeList(out) {
		if worktreePathEqual(entry.path, path) {
			return true
		}
	}
	return false
}

// worktreePathEqual 比较两个路径是否是同一个 worktree。
//
// 判据分两层：
//
//  1. **文件身份**（`os.SameFile`）：磁盘上指向同一个对象就算相等。这一层兜住字符串
//     抹不平的差异——最典型的是 Windows 的 8.3 短名：GitHub 的 Windows runner 把 TEMP
//     设成 `C:\Users\RUNNER~1\AppData\Local\Temp`，而 `git worktree list --porcelain`
//     打的是 `GetFinalPathNameByHandle` 解析后的长名（`C:\Users\runneradmin\…`）。两串
//     归一化后仍然不等，现场于是"没人认识"：认领失败 → 被当孤儿回收（真真机故障：
//     未提交产出连带现场一起被删）。文件身份不看这两串长什么样。
//  2. **字符串归一化**（分隔符 / 盘符大小写 / 尾部斜杠）：路径已经不在磁盘上时
//     （回收判定、`prune` 之后、手工移走的目录）身份层无从下手，退回这一层。
func worktreePathEqual(a, b string) bool {
	if sameFileIdentity(a, b) {
		return true
	}
	norm := func(p string) string {
		return strings.TrimRight(filepath.ToSlash(filepath.Clean(p)), "/")
	}
	return strings.EqualFold(norm(a), norm(b))
}

// sameFileIdentity 报告两个路径是否指向同一个文件系统对象（任一不存在 → false，
// 交给调用方退回字符串比较）。
func sameFileIdentity(a, b string) bool {
	aInfo, aErr := os.Stat(a)
	if aErr != nil {
		return false
	}
	bInfo, bErr := os.Stat(b)
	if bErr != nil {
		return false
	}
	return os.SameFile(aInfo, bInfo)
}

// ConflictFilesIn 列出目录（worktree 或主工作区）中的冲突文件
// （rebase/merge 失败后诊断用；rebase 冲突在 worktree，merge 冲突在主工作区）。
// 包级薄包装：worktree_test.go 直接调用；组件内部走 w.conflictFilesIn。
func ConflictFilesIn(dir string) ([]string, error) {
	out, err := GitRunner(dir, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}
