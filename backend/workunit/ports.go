package workunit

import (
	"context"
	"errors"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

var (
	// ErrSubsessionSpawnerUnavailable 表示跨进程派生端口未装配：产品路径不静默回退同进程。
	ErrSubsessionSpawnerUnavailable = errors.New("workunit: subsession spawner is unavailable")
	// ErrNestedSubagentForbidden 是嵌套派生子代理的统一拒绝哨兵（工具面与进程深度闸共用）。
	ErrNestedSubagentForbidden = errors.New("workunit: nested subagent dispatch is forbidden")
)

// ports.go — 生命周期的**宿主注入面**（三格窄端口）。生命周期实现（lifecycle.go 的 `Host`）
// 只持它们，不认识具体宿主；三格的实现留在装配处
// （`backend/engine/assemble/workunit_assembly.go` 的 hostPorts），因此在那边 import
// `worktree` / `teamwork` / `store` 再合适不过——**具体类型只允许出现在装配处**。
//
// 为什么三格接口出声在契约包而不是各写一份：这是"同一件事只有一份实现"的结构证据——
// 生命周期实现里因此搜不到任何一个 `teamwork.` / `worktree.` / `store.` 限定符，也搜不到
// 按层分支（`e2e/workunit_ports_test.go` 的机械门禁按这个判，带阴性对照）。
//
// 三格的划法不是"按层"（不是 subagent 一格 / teammate 一格），而是**按宿主能力**：
// 现场 / 编排闸门 + 账本 / 会话记录。层与层之间的差别因此只剩注册点交进来的 `Unit` 读数与
// `FinishPolicy`（见 contract.go）——层差异只允许出现在装配表与策略的调用点上。

// SceneFace 是**现场端口**：一份活的现场（建 / 合并 / 认领 / 拆 / 在册）。
//
// 建与合并是两层的动作，由实现在内部按**归属读数**选路（团队托管的现场归 team，其余归
// worktree 端口）；认领、拆单体与在册读数是子代理那一侧的动作——team 托管的现场由编排端口
// 的 Reclaim 一并拆、由编排端口的 Recover 一并认领（那里是那份"整队收口"的唯一实现）。
type SceneFace interface {
	// BeginScene 建（或复用）这一份现场：返回现场身份（指派名 + 现场 nodeID）。
	// 幂等，且**不得**对已存在的现场动手（现场是人的资产）。
	BeginScene(ctx context.Context, own Ownership, nodeID, sessionPath string) (Scene, error)
	// MergeScene 把这一份现场的改动合回主工作区**一次**（合并失败原文交回调用方分类）。
	MergeScene(ctx context.Context, own Ownership, nodeID, sessionPath string) error
	// ReleaseScene 拆掉**没有团队归属**的那一份现场（幂等；team 托管的那一份由编排端口回收）。
	ReleaseScene(nodeID string)
	// AdoptScenes 认领本会话在册的现场（重启回灌；**必须在 Prune 之前**）。
	AdoptScenes(ctx context.Context, sessionPath string) error
	// SceneRegistered 报告这一份现场此刻是否还在册（读数，不动现场）。
	SceneRegistered(nodeID string) bool
}

// UnitFace 是**编排闸门 + 账本端口**：谁在编、哪一件、收尾往哪写、回收谁、重启怎么回灌。
//
// 它**不是**"第二份生命周期"：分类、重入、合并最多成功一次这些判据都在 `Host` 里，这一格只提供
// "编排面已有的读写"。方法面全部用契约词汇，`teamwork.WorkerRequest` 不出装配处。
type UnitFace interface {
	// Owned 报告这一份是不是**归团队托管**（编排里认得这一件）。
	Owned(ctx context.Context, sessionPath string, own Ownership) bool
	// Settled 报告这一件事在计划里是否已经收过尾（收口过 / 被重派）。
	Settled(ctx context.Context, sessionPath, itemID string) (bool, error)
	// SettleUnit 交回收尾结论（分类 + 计划状态 + 回执）；分类是编排面那一份，调用方不替它判。
	SettleUnit(ctx context.Context, sessionPath string, own Ownership, resultErr, mergeErr error) (Outcome, error)
	// ReclaimUnit 回收一个 teammate 单元（作业 → 现场 → 会话内容；幂等）。
	ReclaimUnit(ctx context.Context, sessionPath, role string) error
	// RecoverUnits 重启回灌本会话的团队单元（认领现场 + 账本读数 + 回灌 + 恢复说明）。
	RecoverUnits(ctx context.Context, sessionPath string) (Resume, error)
}

// RecordFace 是**会话记录端口**：一个工作单元 = 一条 `storeworkunit.Record`。
//
// 作用域的解析（团队账本键 vs 会话工作区绑定）只有这一格知道——它是"记录落在哪个项目/会话
// 目录"这件事的唯一一处实现（此前两个调用点各算一次，迟早算成两个目录）。
type RecordFace interface {
	// Status 读回本单元那一份记录的 status（found=false = 没有这一格事实）。
	Status(ctx context.Context, own Ownership, nodeID, sessionPath string) (string, bool, error)
	// Readout 按**会话路径**读回该会话的单元记录并折成回灌读数（Sessions / Interrupted）。
	Readout(ctx context.Context, own Ownership, nodeID, sessionPath string) (Resume, error)
	// SaveRecord 落一条本单元的记录（整条写；未托管/未装配 = no-op）。
	SaveRecord(ctx context.Context, own Ownership, nodeID, sessionPath, status, summary, stage string)
	// SettleRecord 把收尾分类落成记录终态（未托管/空结论 = no-op）。
	SettleRecord(ctx context.Context, own Ownership, nodeID, sessionPath string, outcome Outcome)
	// Clear 清掉本单元的记录（幂等；没有记录可清 = no-op）。
	Clear(ctx context.Context, own Ownership, nodeID, sessionPath string) error
}

// SubsessionSpawner 是**起子进程端口**：把一个 subsession 真的拉成一个独立进程，
// 而不是父进程里的一个 goroutine。
//
// **只服务 teammate（作业型 worker）**：它的生命周期可能超出父回合（契约见 `Scene` 与
// `KindTeammate`：现场与会话归 team 托管，`team_close` 才真正结束），所以要能独活、
// 能被外部寻址、能单独收尸并留自己的时间线。**subagent 不走此端口**——它是父进程内的
// 本地工具调用（一次调用、一次返回，生命周期不出父回合），进程边界对它只是开销
// （起一个真 sessiond 要装配 runtime 并加载插件，实测 spawn→注册 300–700ms）。
// 这条语义是产品决定（D9/D11），不是"还没接完"。
//
// 为什么它必须出声在契约包、实现留在装配处：
//   - "怎么起一个 `seelex-sessiond --role=subsession`"是一串**装配知识**——可执行文件在哪、
//     `--spec` 临时文件怎么写（读完即删）、`SEELEX_SUBSESSION_DEPTH` 怎么累加、
//     `host.subsession.spawned/exited` 往哪上报。这些全在 boot 那一侧；
//   - 而"该不该委派"是**执行面的判断**（`assemble.RunWorker` 的一行分支）。
//
// 于是这里只留一张窄口：执行面能"要求"起一个进程，但**不知道**进程是怎么起的。
// 反过来的写法（backend import boot）会让依赖方向反过来——backend 是引擎，boot 是组合根。
//
// nil = 未装配 = 保持父进程内的既有行为（逐字节等价，见 assemble 的 RunWorker 分支）。
type SubsessionSpawner interface {
	// Spawn 起一个子进程并交回它的句柄（实现失败 = 进程没起来，错误原文上抛由调用方分类）。
	Spawn(ctx context.Context, req SubsessionSpawnRequest) (SubsessionProcess, error)
	// ReadbackOf 取某个 sub_id 的回读结论；第二个返回值 = false 表示
	// "端口上没有这条结果"（未 spawn 过 / 未接线），**不是**存储故障
	// （后者走 SubsessionReadback.ReadErr）。
	//
	// 这是父侧**唯一**的读点：`Spawn` 返回的句柄 `Wait()` 之后调它一次。
	ReadbackOf(subID string) (SubsessionReadback, bool)
}

// SubsessionLivenessPort 报告某个子代理子进程是否仍存活。
//
// 为什么**独立成窄接口**，而不是往 SubsessionSpawner 上加一个 `Alive` 方法：
//   - `SubsessionSpawner` 是"起进程"那一格，方法集一变，所有实现方（装配层、测试替身、
//     跨进程派发器）都被打断——那是契约破坏，不是扩展。
//   - 存活读数与起进程是**两件事**（读 vs 写），消费方只有活性判据一处
//     （`backend/multiagent/subagent` 的 `ResolveLiveness`）。独立窄接口让实现方
//     **结构满足**即可（Go 的隐式接口），不需要继承、不需要适配层、不需要第二份登记表。
//   - 端口**未装配 = nil**：判据必须据此回落 `unobserved`（看不到 ≠ 已停），
//     绝不能回落 `dead`——把"读不到"折成"已停"正是旧口径的病根。
type SubsessionLivenessPort interface {
	// SubagentAlive 报告某个 sub_id 的子进程此刻是否仍存活。
	// 认不得的 sub_id（从未 spawn 过 / 已回收）返回 false。
	SubagentAlive(subID string) bool
}

// SubsessionSpawnRequest 起一个 subsession 进程的请求：**只带事实，不带行为**。
//
// 每一格都是派活现场**已经有的读数**（`teamwork.WorkerRequest` 的载荷 + 成员表那一行），
// 没有一格是为跨进程临时编出来的——两处各算一次身份/权限，迟早算成两个答案。
type SubsessionSpawnRequest struct {
	// ParentSessionID 是派发它的主会话（父 sessiond 承载的那个会话）。
	ParentSessionID string
	// SubSessionID 是子会话的稳定标识（沿用 `<role>-<itemID>` 的既有约定）：
	// 记录、看板、进程命名三处必须同一个键。
	SubSessionID string
	// Kind 是这一份子会话的层，**仅为记录/审计标注（`spawned`/`exited` 身份段的那一格），
	// 永不作判据**：执行面不按它分支——"要不要委派"的判据只有两条（注入了端口 +
	// 这一轮不是对话轮次），见 `runtime_subsession_spawner.go` 的 `delegateWorkerRound`。
	//
	// 值域里留着 `KindSubagent` 只为两件事，两件都不改变执行路径：今天唯一的生产者
	// `workerSubsessionSpawnRequest` 硬编码 `KindTeammate`；板子下发
	// `host.subsession.spawn` 时按 `SubsessionKinds()` 词表如实标注身份（`kindOf` 只把它
	// 折成子进程的 `--kind` 字面量，子进程用它自校验，父侧不据此选路）。
	// "subagent 也起进程"是**另一件事**（`runtime_subagent.go` 的进程内工具作业），
	// 不是本字段的开关。
	Kind Kind
	// Persistence 标明该子代理的持久化策略：ephemeral（临时）或 bound（绑定 WorkItem）。
	Persistence Persistence
	// ProfileID 与 ProfileHash 记录派发时解析出的不可变 Agent Profile 快照身份。
	ProfileID   string
	ProfileHash string
	// GoalID / PlanID / ItemID / BatchID 记录该派发归属的 Goal 聚合、计划与批次。
	GoalID  string
	PlanID  string
	ItemID  string
	BatchID string
	// RoleName 是角色名（或 subagent 节点名）。
	RoleName string
	// WorkItemID 是这一轮属于甘特图的哪个节点（空 = 非 Work Item 口径）。
	WorkItemID string
	// Member 是成员表那一行（权限 / 插件 / 提示词 / 模型档）：契约层 dto 已有，不新造第二份。
	Member dto.TeamMember
	// Worktree 是这一轮该落的现场绝对路径（空 = 无现场，落主会话项目根）。
	Worktree string
	// WorktreeRetainDays 是现场保留天数（subagents.worktree.retain_days；0 = 用出厂值）。
	WorktreeRetainDays int
	// Deadline 是这一轮的时间预算（0 = 不限）。
	Deadline time.Duration
	// Task 是父**要子进程跑完的那一轮正文**（阶段 4「把活交出去」，wi-m4-delegate）。
	//
	// 为什么它必须在请求上、随 `--spec` 走：子进程开跑后**没有别的入口**拿到这一轮要干什么
	// ——`host.deliver` 是板推来的，而派活那一刻板子并不知道这件活（父自己组的载荷）；
	// 子进程干等 deliver 的结果就是「等到 ctx 到期 → 父 kill → 补终态 failed」，
	// 委派分支永远不会得到 `done`。空 = 这一轮没有正文（子进程按既有口径等 host.deliver，
	// 逐字节保持旧行为）。
	Task string
	// TaskTurnID 是这一轮在子会话时间线上的回合号（空 = 子进程按自己的会话 ID 派生一个）。
	//
	// 做成父给的一格而不是子进程自己编：回合号是审计面的键（`turn.started` /
	// `host.item_delta` / `turn.completed` 都带它），两处各编一个就成了两条对不上的时间线。
	TaskTurnID string
	// OutputPath 是本轮正文的产品自有落点（绝对路径；空 = 无落点）。
	//
	// 它解决的是"正文只活在子进程内存里"这件事：记录（`Record.ResultJSON`）守着
	// 8KiB 内联口径，超限只留字节数+sha256（见 `boot/sessiondapp/sessiond_record.go`
	// 的 `subsessionResultInlineLimit`）。于是正文要么有个落点，要么在收口那一刻蒸发。
	// 这一格就是那个落点：子进程收口时把 `lastText` 全文写进去，父侧读它。
	OutputPath string
}

// SubsessionExit 是一个子进程的终态读数。
type SubsessionExit struct {
	PID      int
	ExitCode int
	// Err 是"没跑完就当没有结果"的那一格（起不来 / 被 Kill / Wait 自身失败）。
	Err error
}

// SubsessionProcess 是一个**已起来**的子进程句柄（父侧视角）。
// SubsessionReadback 是**回读投影**：父进程在 `cmd.Wait()` 之后，从盘上那份
// 子会话记录里读回来的结论，只带装配层真正要折进父回合的那几格。
//
// 为什么不直接给 `store/workunit.Record`：那是**磁盘形状**（会随落盘演进）。
// 把整个 Record 抬进端口包，等于把 store 的字段演进绑死到装配层。
// 这里只取"父回合要用的结论"，形状稳定得多。
//
// `Scene` 是现场名（子已收口 / 子未收口 / 未接线…），只用于**报错文案**，不参与判定。
// `ReadErr` 是回读本身遇到的故障（存储层坏了），nil = 回读成功；它与
// "子没写记录" 是两件事，必须分开报。
type SubsessionReadback struct {
	SubID      string
	Scene      string
	Status     string
	Summary    string
	ErrorText  string
	ExitCode   int
	EndedAt    time.Time
	Backfilled bool
	ReadErr    error
}

type SubsessionProcess interface {
	// PID 返回子进程号（0 = 还没起来，实现不得返回负数）。
	PID() int
	// Wait 阻塞到子进程退出。父 Shutdown 时必须可被打断：实现负责把父的 Kill 变成
	// 子进程的终止（不留孤儿），Wait 随后返回终态。
	Wait() SubsessionExit
	// Kill 终止子进程（幂等；已退出 = 无可终止，返回 nil）。
	Kill(reason string) error
}
