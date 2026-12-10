package assemble

// runtime_subsession_spawner.go — **起子进程端口**在执行面的落点（阶段 4：结果折回父回合）。
//
// 本文件做四件事：注入点（Set/With + RuntimeDeps）、一条"要不要委派"的判断、
// 委派之后**等它结束**、最后把子进程写下的那份结果**原样折回父回合的 worker 结果**。
//
// 它**既不实现起进程，也不实现回读**：`exec.Command` / `--spec` 临时文件 /
// `SEELEX_SUBSESSION_DEPTH` 累加 / 上报，以及"子退出后读哪一份、四类现场怎么判"
// 全是装配层（boot）的知识（见 `boot/subsession_spawn.go`、
// `boot/subsession_readback.go`）。这里出现一句 `exec.Command` 或**自己再开一份
// store 读**就是越界：前者反转依赖方向，后者会造出第二个读点与第二套键口径
// （子写记录的键是 `--session-id`，父读的键必须是同一个 `SubSessionID`）。
//
// 未装配（nil）时一个字也不经过这里：`RunWorker` 走原来那条进程内路径，
// 逐字节等价（判据是 `go test ./backend/... -count=1` 全绿 + 本文件的分支用例）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/RedHuang-0622/Seele/jobs"
	teamdomain "github.com/RedHuang-0622/seelex/backend/multiagent/team"
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

// ErrSubsessionReadbackUnavailable 是"注进来的起进程端口给不出子进程那份结果"的显式结论。
//
// 它**不再**表示"结果回读未接线"（那件事已经在 `delegateWorkerSubsession` 里做完了）。
// 仍然会命中它的只有两类真实现场：
//   - 注入的实现**没有** `ReadbackOf`（端口只做到了 Spawn）——父回合没有正文可交；
//   - 子进程退出后端口上**没有**它的回读结果（读点为空 = 没读到）。
//
// 两种都必须显式失败：返回 nil 等于对收口说"这一轮成功了"而正文是空的（**伪造成功**），
// 返回空正文则让人以为模型没输出（**静默回空**）。留着这个哨兵是为了让"装配缺一格"
// 与"子真的失败了"在同一层就能分开（前者要装配者去补，后者要人去看子进程的记录）。
var ErrSubsessionReadbackUnavailable = errors.New("subsession: 端口给不出子进程那份回读结果")

// SetSubsessionSpawner 注入**起子进程端口**（nil = 撤下 = 回到父进程内执行）。
//
// 与其它启动期注入同形（SetTurnArchiver / SetSkillRegistry…）：装配点写一次，
// 运行期只读；读写都过同一把锁，因为回合跑在并发作业里。
func (r *Runtime) SetSubsessionSpawner(spawner workunit.SubsessionSpawner) {
	if r == nil {
		return
	}
	r.subsessionSpawnerMu.Lock()
	r.subsessionSpawner = spawner
	r.subsessionSpawnerMu.Unlock()
}

// WithSubsessionSpawner 是 SetSubsessionSpawner 的链式形态（装配点读起来像一句配置）。
func (r *Runtime) WithSubsessionSpawner(spawner workunit.SubsessionSpawner) *Runtime {
	r.SetSubsessionSpawner(spawner)
	return r
}

// currentSubsessionSpawner 取当前装配的端口（nil = 未装配）。
func (r *Runtime) currentSubsessionSpawner() workunit.SubsessionSpawner {
	if r == nil {
		return nil
	}
	r.subsessionSpawnerMu.RLock()
	defer r.subsessionSpawnerMu.RUnlock()
	return r.subsessionSpawner
}

// delegateWorkerRound 是 `RunWorker` 入口上那条**要不要委派**的判断（本文件自述的第二件事）。
//
// 判据只有两条：注入了端口（`spawner != nil`）且这一轮不是对话轮次（`DialogueOnly`）。
// 返回 delegated=false 时这一层什么都不做：`RunWorker` 继续走那条**逐字节不变**的
// 进程内路径，判据仍是 `go test ./backend/... ./boot/... -count=1` 全绿。
//
// 对话轮次（team_message 的 DialogueOnly）**不委派**：它的返回值就是这一轮对 leader
// 的答复，必须在同一次调用里交回来；而子进程那条路只在**作业收口**时把子写的结果折回来
// （正文落在记录/输出文件里），答复型回合没有那个落点，委派出去等于把"员工没回话"
// 当成答复（静默回空）。
func (r *Runtime) delegateWorkerRound(ctx context.Context, request teamwork.WorkerRequest, mainSessionID string, sink jobs.Sink) (bool, error) {
	spawner := r.currentSubsessionSpawner()
	if spawner == nil || request.DialogueOnly {
		return false, nil
	}
	return true, r.runDelegatedWorker(ctx, spawner, request, mainSessionID, sink)
}

// writeWorkerFailureOutput 是"这一轮失败"的正文落点，进程内与委派两条路**共用一处**。
//
// 产品自有输出文件时，失败正文也得落进这个文件：框架在这种形态下**不写**外部输出
// （externalOutput.write 是空操作），不写就等于"这一轮出过错"这件事在正文里没有痕迹
// ——而正文正是收口时被读的那份证据。写失败不上抛：原文由调用方上抛，这里只留痕。
func (r *Runtime) writeWorkerFailureOutput(request teamwork.WorkerRequest, err error) {
	if path := strings.TrimSpace(request.OutputPath); path != "" {
		_ = r.writeWorkerOutput(path, "worker 回合失败："+err.Error()+"\n")
	}
}

// runDelegatedWorker 是委派分支的**执行面**：委派 → 拿到子进程写的那份结果 →
// 按结果落到父回合的三个出口上（产品输出文件 / sink 回显 / 失败上抛）。
//
// 三个出口与进程内那条路径**同一处落点、同一套纪律**：
//   - 有产品自有输出文件：正文由执行体自己写（框架在这种形态下不写外部输出）；
//     **逐字**写子写下的 `Summary`，不补标题、不重算、不摘要；
//   - 没有输出文件：退回 sink 回显（与进程内路径同一格式）；
//   - 失败：错误原文上抛，并且（有输出文件时）把失败正文也落进那个文件——
//     不写就等于"这一轮出过错"在正文里没有痕迹。
func (r *Runtime) runDelegatedWorker(ctx context.Context, spawner workunit.SubsessionSpawner, request teamwork.WorkerRequest, mainSessionID string, sink jobs.Sink) error {
	result, err := r.delegateWorkerSubsession(ctx, spawner, request, mainSessionID)
	if err != nil {
		r.writeWorkerFailureOutput(request, err)
		return err
	}
	if path := strings.TrimSpace(request.OutputPath); path != "" {
		// 子进程收口时已把**全文**写进这条落点（spec 的 `execution.output_path`）。
		// 这里只确认它写成没有：写成了就**什么都不做**——再用 `Summary` 覆盖一遍
		// 等于把全文换回 8KiB 预览，那正是本次要修的病。
		if _, ok := readSubsessionOutput(path); ok {
			return nil
		}
		// 没写成（老 spec 没带落点 / 子进程写失败）：退回旧行为，把预览写进去。
		return r.writeWorkerOutput(path, result.Summary)
	}
	if trimmed := strings.TrimSpace(result.Summary); trimmed != "" && sink != nil {
		sink.Note(trimmed + "\n")
	}
	return nil
}

// delegateWorkerSubsession 把这一轮 teammate 作业**委派给子进程**（spawner != nil 的那条分支）。
//
// 组件顺序是刻意的：**先起进程、再等它结束、最后按端口上那份回读如实回报**——中间不写本单元的
// 运行期记录（`markTeamUnitRunning`）。那份记录是"这一轮跑到哪"的事实源，跨进程之后由子进程
// 自己写（它在同一个 `store/workunit` 会话面里记自己），父再写一遍就是两份事实互相覆盖。
//
// 结果只从端口那一个入口取（`ReadbackOf`，boot 侧的**唯一读点**是 `Wait()` 之后那一次）：
// 本层不自己开第二份 store 读。取回来的是子进程写下的那条记录，`Status/Summary/Error/EndedAt`
// 逐格搬运——**不重算 Summary、不把 failed 裦成成功**（判据见 settleWorkerSubsessionResult）。
//
// 返回值的形态：
//   - 起不来：错误原文上抛（进程没起来，收口按失败分）；
//   - 起来了但没正常结束（被 Kill / Wait 自身失败）：带原因的错误；
//   - 回读失败（环境故障类：存储读不动、坐标缺一格、端口没入口）：显式错误 + 原因，绝不当成功；
//   - 读到记录且记录不是成功：`*subsessionFailure`（带子写的 Status/Error 原文）；
//   - 读到记录且记录是成功：那一份结果，由 runDelegatedWorker 交给父回合的出口。
func (r *Runtime) delegateWorkerSubsession(ctx context.Context, spawner workunit.SubsessionSpawner, request teamwork.WorkerRequest, mainSessionID string) (workerSubsessionResult, error) {
	spawnRequest := workerSubsessionSpawnRequest(request, mainSessionID)
	// teamwork 域的 WorkerRequest.Worktree 是**指派名**；跨进程 spec 要的是现场绝对路径。
	// 这里复用进程内绑根的同一条判据（workItemScenePath + 主会话根回落），不另写映射。
	spawnRequest.Worktree = r.workerSiteWorktree(request, mainSessionID)
	// 子进程拿到的系统提示与进程内那条路**同一份组装**（角色提示词 + 作业纪律）：
	// 换进程不改口径——否则"收尾前必须提交"这类纪律会在委派路径上悄悄消失，
	// 而消失的方式是"子进程看起来跑完了，但没按员工的口径收尾"。
	// 恢复说明（`consumeTeamResumeNote`）**不在这里消费**：那是父自己那本账的续接材料，
	// 父替子读一次只会把它从父账本上取走、又交不到子进程的上下文里。
	if strings.TrimSpace(spawnRequest.Member.SystemPrompt) == "" {
		spawnRequest.Member.SystemPrompt = teamdomain.ComposeWorkerSystemPrompt(
			r.roleTurnSystemPrompt(request.Role), "")
	}
	process, err := spawner.Spawn(ctx, spawnRequest)
	if err != nil {
		return workerSubsessionResult{}, fmt.Errorf("teamwork: 起 subsession 进程失败（%s）: %w", spawnRequest.SubSessionID, err)
	}
	exit := waitSubsessionExit(ctx, process)
	if exit.Err != nil {
		return workerSubsessionResult{}, fmt.Errorf("teamwork: subsession %s（pid %d）未正常结束: %w",
			spawnRequest.SubSessionID, exit.PID, exit.Err)
	}
	result, err := readSubsessionResult(spawner, spawnRequest.SubSessionID)
	if err != nil {
		// 回读本身失败 = 环境故障（存储坏了/坐标缺一格/端口没有回读入口）：父回合必须
		// 显式失败并带原因。这里**不**去看退出码——退出码解释不了"读不动"。
		return workerSubsessionResult{}, fmt.Errorf("teamwork: subsession %s（pid %d）结果回读失败: %w",
			spawnRequest.SubSessionID, exit.PID, err)
	}
	result.ExitCode = exit.ExitCode
	if err := settleWorkerSubsessionResult(result); err != nil {
		return workerSubsessionResult{}, err
	}
	return result, nil
}

// workerSubsessionResult 是委派分支折回父回合的那一份结果：**逐格来自子进程写的那条记录**。
//
// 它是搬运结果，不是再造：这里出现的每个字段都是子写下的原文，父回合拿到的就是那一份
// （`ExitCode` 是唯一一格父自己观察到的事实——退出码只有父手上有）。
type workerSubsessionResult struct {
	SubSessionID string
	Status       string
	Summary      string
	// ErrorText 是记录里那一格 `Error`（不叫 Error 是因为本包要能同时给出 Error() 方法）。
	ErrorText string
	EndedAt   time.Time
	ExitCode  int
	// Backfilled = 这条终态是回读层**补**的（子崩在写出收口之前），不是子自己写的。
	Backfilled bool
}

// subsessionFailure 把"子进程那条记录说这一轮没成"原样交给父回合（`Status`/`Error` 逐字）。
//
// 用类型而不是一句 fmt.Errorf：父回合的收口要能读到子写的那几格（status、error、ended_at、
// exit），而不是从一句拼接文本里再解析回来。`ErrorText` 那一格**原样**带着子写的正文——
// 改写它就等于替子进程重写失败原因。
type subsessionFailure struct {
	SubSessionID string
	Status       string
	ErrorText    string
	EndedAt      time.Time
	ExitCode     int
	Backfilled   bool
	// Reason 是记录里没写 Error 时父侧用来解释"为什么不算成功"的那一句
	// （例如"状态词不认识"、"记了 done 但收口时刻是零值"）。
	Reason string
}

// Error 把这一轮的失败面写清：状态词、退出码、子写的失败原文（没有就用父侧那句判据）。
func (f *subsessionFailure) Error() string {
	if f == nil {
		return "teamwork: subsession 未成功（结论为空）"
	}
	reason := strings.TrimSpace(f.ErrorText)
	if reason == "" {
		reason = strings.TrimSpace(f.Reason)
	}
	if reason == "" {
		reason = "子进程没有留下失败原因"
	}
	return fmt.Sprintf("teamwork: subsession %s 未成功（status=%s，exit=%d）：%s",
		f.SubSessionID, f.Status, f.ExitCode, reason)
}

// SubAgentStatus 把子进程记录的非成功状态映射到子代理树终态（interrupted 保留，其余为 failed）。
func (f *subsessionFailure) SubAgentStatus() dto.SubAgentNodeStatus {
	if f == nil {
		return dto.SubAgentFailed
	}
	if state, ok := dto.ParseSubAgentNodeStatus(strings.TrimSpace(f.Status)); ok && state == dto.SubAgentInterrupted {
		return dto.SubAgentInterrupted
	}
	return dto.SubAgentFailed
}

// settleWorkerSubsessionResult 是"子那条记录算不算这一轮成功"的**唯一判据**。
//
// 判据两条都要：状态词是 `done`，**且**收口时刻（`EndedAt`）非零。只认词会把一条
// "词写了但没写时刻"的半条记录当成收口；只认时刻会把 `running`（子每回合刷 UpdatedAt，
// 但 EndedAt 仍是零）误判成收口。词表从 `contract/dto` 读回——落盘状态与子代理树节点
// 状态是同一份词，这里不另立字面量。
//
// 不算成功的一律折成 `*subsessionFailure`：父回合拿到的就是子写的那一份，既不重算，
// 也不许把 failed 裦成成功。
func settleWorkerSubsessionResult(result workerSubsessionResult) error {
	state, known := dto.ParseSubAgentNodeStatus(strings.TrimSpace(result.Status))
	if known && state == dto.SubAgentDone && !result.EndedAt.IsZero() {
		return nil
	}
	failure := &subsessionFailure{
		SubSessionID: result.SubSessionID,
		Status:       result.Status,
		ErrorText:    result.ErrorText,
		EndedAt:      result.EndedAt,
		ExitCode:     result.ExitCode,
		Backfilled:   result.Backfilled,
	}
	switch {
	case !known:
		failure.Reason = fmt.Sprintf("子进程记录的状态词不认识（status=%q）", result.Status)
	case state == dto.SubAgentDone:
		failure.Reason = "子进程记了 done，但收口时刻是零值（半条记录，不算收口）"
	default:
		failure.Reason = "子进程把这一轮记为 " + strings.TrimSpace(result.Status)
	}
	return failure
}

// readSubsessionResult 从端口读回子会话的结论。
//
// 这一格以前是**反射**搭的桥：boot 的结论类型未导出，而 boot 又 import 本包，
// 反向 import 会成环。于是按方法名找入口、按字段名取值，字段一改名就运行时炸。
// 现在结论类型已提到 `backend/workunit.SubsessionReadback`（两边都能 import 的
// 端口包），编译期就知道字段对不对——反射整段删掉。
func readSubsessionResult(spawner workunit.SubsessionSpawner, subID string) (workerSubsessionResult, error) {
	subID = strings.TrimSpace(subID)
	if spawner == nil {
		return workerSubsessionResult{}, fmt.Errorf("%w：子进程端口未装配", ErrSubsessionReadbackUnavailable)
	}
	readback, ok := spawner.ReadbackOf(subID)
	if !ok {
		return workerSubsessionResult{}, fmt.Errorf("%w：subsession %s 已退出，但端口的 ReadbackOf 没有它的回读结论（%T）",
			ErrSubsessionReadbackUnavailable, subID, spawner)
	}
	// 回读**自身**失败（存储层坏了 / 记录缺一格）与"子没写记录"是两件事：
	// 后者已由 boot 侧补写/补终态处理过。分开报，别混成一团。
	if readback.ReadErr != nil {
		return workerSubsessionResult{}, fmt.Errorf("teamwork: subsession %s 结果回读失败（%s）：%w",
			subID, readback.Scene, readback.ReadErr)
	}
	return workerSubsessionResult{
		SubSessionID: subID,
		Status:       readback.Status,
		Summary:      readback.Summary,
		ErrorText:    readback.ErrorText,
		EndedAt:      readback.EndedAt,
		Backfilled:   readback.Backfilled,
	}, nil
}

// ctx 结束时先 Kill 再等：只 Kill 不 Wait 会留一个僵尸（那正是"父退出留孤儿"的前半段），
// 只 Wait 不 Kill 则父的取消传不到子进程（父在等一个永远不会结束的东西）。Kill 的语义
// 由端口保证（`SubsessionProcess.Kill` 幂等且已退出=no-op），所以等待一定会回来。
func waitSubsessionExit(ctx context.Context, process workunit.SubsessionProcess) workunit.SubsessionExit {
	done := make(chan workunit.SubsessionExit, 1)
	go func() { done <- process.Wait() }()
	select {
	case exit := <-done:
		return exit
	case <-ctx.Done():
		_ = process.Kill(ctx.Err().Error())
		exit := <-done
		if ctxErr := ctx.Err(); ctxErr != nil {
			if exit.Err == nil {
				exit.Err = ctxErr
			} else if !errors.Is(exit.Err, ctxErr) {
				exit.Err = fmt.Errorf("%w: %w", ctxErr, exit.Err)
			}
		}
		return exit
	}
}

// workerSubsessionSpawnRequest 把一次派活的载荷翻成"起一个子进程"的请求。
//
// 每一格都是**搬运**，不是重算：身份（SubSessionID）去 teamwork 的命名函数取，权限/插件/
// 提示词/模型档去成员表那一行取（`dto.TeamMember` 是契约层已有的那一条），**这一轮正文**
// 去同一份 `workerRoundInput`（进程内那条路用的就是它）。这种"只搬运"是这一层的职责边界——
// 在这里重算一次身份，就会在重启回灌时算出第二个会话号；重写一次正文，就会让"派活时说的"
// 与"子进程真跑的"变成两份话。
func workerSubsessionSpawnRequest(request teamwork.WorkerRequest, mainSessionID string) workunit.SubsessionSpawnRequest {
	role := strings.TrimSpace(request.Role)
	subID := subsessionIDFor(role, request.WorkItemID)
	return workunit.SubsessionSpawnRequest{
		ParentSessionID: strings.TrimSpace(mainSessionID),
		SubSessionID:    subID,
		Kind:            workunit.KindTeammate,
		RoleName:        role,
		WorkItemID:      strings.TrimSpace(request.WorkItemID),
		Member: dto.TeamMember{
			RoleName:         role,
			RoleSessionID:    request.RoleSessionID,
			ToolsPolicy:      request.ToolsPolicy,
			SystemPrompt:     request.SystemPrompt,
			PermissionGroups: request.PermissionGroups,
			Plugins:          request.Plugins,
		},
		Worktree: strings.TrimSpace(request.Worktree),
		// 这一轮交给子进程**自己跑**（阶段 4「把活交出去」，wi-m4-delegate）：
		// 正文走进程内那条路同一个组装函数（`teamwork.RoundInput`），回合号按
		// 子会话稳定标识派生（一进程一活 → 该进程只有这一轮）。不带这两格的话，
		// 子进程开跑后只能干等 `host.deliver`，而父自有回合里没人投——结果是等到
		// ctx 到期被 kill，委派分支永远拿不到 `done`。
		Task:       workerRoundInput(request),
		TaskTurnID: subsessionTurnID(subID),
		// 正文落点：原样搬派活现场那一格（`WorkerRequest.OutputPath` 同时给了
		// `jobs.Spec.OutputPath`，两边指同一个文件）。空 = 无落点，收口走旧行为。
		OutputPath: strings.TrimSpace(request.OutputPath),
	}
}

// subsessionTurnID 派生子进程那一轮的回合号：一个子进程只跑一轮，所以是 `<sub>-turn-1`。
//
// 由**父**给出（不是子进程自己编）：回合号是审计面的键（turn.started / item_delta /
// turn.completed 都带它），两端各编一个就是两条对不上的时间线。
func subsessionTurnID(subID string) string {
	return strings.TrimSpace(subID) + "-turn-1"
}

// subsessionIDFor 派生子会话的稳定标识：Work Item 口径 = `<role>-<itemID>`（既有约定，
// 换算只走 teamwork.SceneNodeID 一处），非 Work Item 口径 = 角色名本身。
//
// 空 itemID 时**不**拼成 `<role>-`：那个尾巴会让"同一个角色在老口径下的两轮"变成两个
// 身份，记录与看板都对不上。
func subsessionIDFor(role, itemID string) string {
	if strings.TrimSpace(itemID) == "" {
		return role
	}
	return teamwork.SceneNodeID(role, itemID)
}

// computeProfileHash 为派发快照计算确定性摘要（M2 D11；若调用方已给 hash 则原样透传）。
func computeProfileHash(item dto.SubagentDispatchItem) string {
	if h := strings.TrimSpace(item.ProfileHash); h != "" {
		return h
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimSpace(item.Profile),
		strings.TrimSpace(item.ToolsPolicy),
		strings.Join(item.Plugins, ","),
	}, "|")))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

// DispatchSubagentUnit 是 M2 统一的跨进程子代理执行入口（单一路径，强制走 SubsessionSpawner）：
// 未装配 spawner 时显式返回 workunit.ErrSubsessionSpawnerUnavailable，不静默回退同进程。
func (r *Runtime) DispatchSubagentUnit(ctx context.Context, item dto.SubagentDispatchItem) (string, error) {
	spawner := r.currentSubsessionSpawner()
	if spawner == nil {
		return "", workunit.ErrSubsessionSpawnerUnavailable
	}
	subID := strings.TrimSpace(item.ID)
	if subID == "" {
		return "", errors.New("subagent: dispatch item id is required")
	}
	// worktree 授权：设置未开启时出现 worktree 即显式拒绝（唯一判据在 fork 域）。
	if item.Worktree && !r.subagentWorktreeEnabled() {
		return "", ErrSubagentWorktreeNotPermitted
	}
	persistence := workunit.PersistenceEphemeral
	if item.Persistence == dto.SubagentPersistenceBound {
		persistence = workunit.PersistenceBound
	}
	profileID := strings.TrimSpace(item.Profile)
	if profileID == "" {
		profileID = "general-purpose"
	}
	profileHash := computeProfileHash(item)
	member := dto.TeamMember{
		RoleName:    profileID,
		ToolsPolicy: strings.TrimSpace(item.ToolsPolicy),
		Plugins:     append([]string(nil), item.Plugins...),
	}
	if profiles := r.currentAgentProfiles(); profiles != nil {
		resolved, err := profiles.ResolveForDispatch(profileID)
		if err != nil {
			return "", err
		}
		profileHash = resolved.PromptHash
		// 装配裁决走**唯一实现**（P4）：显式声明优先、Profile 兜底，提示词归 Profile。
		// 收成一处之后，fork 面与 team 面是同一份判据——同一个角色不会在两条路上拿到
		// 两套工具面。
		member = teamdomain.ResolveMemberAssembly(member, resolved)
	}
	// 派发期拒绝未知插件（spawn 之前）：名字不在本进程的可见性投影里，子进程只会
	// Faulted 成一个空工具面。这里显式失败，让调用方拿到"哪个角色、缺哪个插件"。
	if err := validateDispatchPlugins(r.plugins, member.RoleName, member.Plugins); err != nil {
		return "", err
	}
	parentSID := strings.TrimSpace(seetelemetry.SessionIDFromContext(ctx))
	if parentSID == "" && r != nil {
		parentSID = strings.TrimSpace(r.MainSessionID())
	}
	req := workunit.SubsessionSpawnRequest{
		ParentSessionID: parentSID,
		SubSessionID:    subID,
		Kind:            workunit.KindSubagent,
		Persistence:     persistence,
		ProfileID:       profileID,
		ProfileHash:     profileHash,
		ItemID:          strings.TrimSpace(item.ItemID),
		WorkItemID:      strings.TrimSpace(item.ItemID),
		RoleName:        member.RoleName,
		Member:          member,
		Task:            item.Goal,
		TaskTurnID:      subsessionTurnID(subID),
		// 正文落点：fork 面今天没有任何产品自有输出面（那是 teammate 的 OutputStore），
		// 于是正文超 8KiB 就只剩 sha256。这里按 subagent id 从同一个产品面分配一份，
		// 子进程收口写全文，父侧（本函数）读回来交给调用方。
		OutputPath: r.allocateSubagentOutputPath(ctx, subID),
	}
	// 真建 worktree（复用 backend/tool/worktree）：设置开启且入参要求时，把子进程的
	// 场地绑到该 worktree 的绝对路径。建不出来则保持主工作区，不伪造隔离。
	if item.Worktree {
		r.beginNodeWorktree(r.currentNodeSceneScope(subID), subID)
		if wt := r.nodeWorktreeFor(subID); wt != nil {
			req.Worktree = wt.Path
			req.WorktreeRetainDays = r.subagentWorktree.RetainDays
		}
	}
	r.ensureDispatchedSubagentNode(ctx, parentSID, subID, item.Goal, member.RoleName)
	proc, err := spawner.Spawn(ctx, req)
	if err != nil {
		r.completeDispatchedSubagent(subID, "", err)
		return "", err
	}
	r.markDispatchedSubagentRunning(subID)
	exit := waitSubsessionExit(ctx, proc)
	if exit.Err != nil {
		r.completeDispatchedSubagent(subID, "", exit.Err)
		return "", exit.Err
	}
	readback, ok := spawner.ReadbackOf(subID)
	if !ok {
		err := fmt.Errorf("%w: sub=%s", ErrSubsessionReadbackUnavailable, subID)
		r.completeDispatchedSubagent(subID, "", err)
		return "", err
	}
	if readback.ReadErr != nil {
		r.completeDispatchedSubagent(subID, "", readback.ReadErr)
		return "", readback.ReadErr
	}
	res := workerSubsessionResult{
		SubSessionID: subID,
		Status:       readback.Status,
		Summary:      readback.Summary,
		ErrorText:    readback.ErrorText,
		EndedAt:      readback.EndedAt,
		ExitCode:     exit.ExitCode,
		Backfilled:   readback.Backfilled,
	}
	if err := settleWorkerSubsessionResult(res); err != nil {
		r.completeDispatchedSubagent(subID, res.Summary, err)
		return "", err
	}
	// 正文全文在落点文件里（子进程收口时写的）；读不到才退回记录里那份预览，
	// 并把"退回了"这件事说清楚——静默给预览等于让调用方以为拿到了全文。
	out := res.Summary
	if full, ok := readSubsessionOutput(req.OutputPath); ok {
		out = full
	}
	r.completeDispatchedSubagent(subID, out, nil)
	return out, nil
}

// ensureDispatchedSubagentNode 确保跨进程派发的子代理已在 SubagentTree 中登记。
func (r *Runtime) ensureDispatchedSubagentNode(ctx context.Context, mainSessionID, subID, goal, role string) {
	if r == nil || r.subagentTree == nil {
		return
	}
	parentID := dto.MainAgentNodeID
	if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.Role == model.RoleSubAgent {
		parentID = scope.SceneID
	}
	r.subagentTree.EnsureNode(mainSessionID, parentID, subID, goal, subID)
	r.subagentTree.EnsureNodeRole(subID, role)
}

// markDispatchedSubagentRunning 在子进程成功 Spawn 后把树与任务状态推进为 running。
func (r *Runtime) markDispatchedSubagentRunning(subID string) {
	if r == nil {
		return
	}
	if r.node != nil {
		r.node.MarkStarted(subID)
	}
	if r.subagentTree != nil {
		r.subagentTree.MarkRunning(subID)
	}
}

// completeDispatchedSubagent 把跨进程子代理的终态（done/failed/interrupted）收口到树与任务面。
func (r *Runtime) completeDispatchedSubagent(subID, summary string, runErr error) {
	if r == nil {
		return
	}
	if r.node != nil {
		r.node.CompleteSubagentNode(subID, summary, runErr)
		return
	}
	if r.subagentTree != nil {
		r.subagentTree.CompleteSubagentNode(subID, summary, runErr)
	}
}

// allocateSubagentOutputPath 给一条 subagent 派发分配正文落点（空 = 产品面未装配）。
//
// 复用 teammate 那套产品自有输出面（`teamwork.JobOutputs`，落 `<sessionRoot>/teamwork/jobs`），
// 键从角色名换成 subagent id：两条路同一处分配、同一处清理（`ClearJobOutputs`），
// 不新造第二套目录约定。
func (r *Runtime) allocateSubagentOutputPath(ctx context.Context, subID string) string {
	key := strings.TrimSpace(subID)
	if key == "" {
		return ""
	}
	outputs := r.teamworkJobOutputs()
	if outputs == nil {
		return ""
	}
	path, err := outputs.JobOutputPath(ctx, key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(path)
}

// readSubsessionOutput 读回子进程写下的一份正文；空路径 / 读不到 / 空文件 = false
// （调用方按"无落点"降级，不把空当成一份正文）。
func readSubsessionOutput(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return "", false
	}
	return string(data), true
}
