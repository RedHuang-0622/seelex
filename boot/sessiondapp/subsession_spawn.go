package sessiondapp

// subsession_spawn.go — **真把 subsession 拉成一个进程**（wi-m1-spawn，阶段 1 的核心）。
//
// 本文件是 `workunit.SubsessionSpawner` 的实现。端口留在 backend/workunit/ports.go
// （执行面只"要求"起一个进程，不知道进程怎么起），实现只能落在装配层——只有这里
// 知道可执行文件在哪、`--spec` 临时文件怎么写、`SEELEX_SUBSESSION_DEPTH` 怎么累加、
// `host.subsession.spawned|exited` 往哪发。
//
// 四条纪律写在这里，因为它们是这个文件存在的理由：
//
//  1. **层数只有一个累加点**（`childEnv`）：父先剔除继承来的同名项，再**显式**写
//     "子进程的祖先层数"= `subsessionDepth()` + (本进程是 subsession ? 1 : 0)。
//     语义是"我有几层 subsession 祖先"（闸的判据是 >= 1 即拒），**不是**"我是第几层"
//     ——顶层 session 起的子得 0（它自己是第 1 层，祖先 0），subsession 起的孙得 1
//     （wi-m1d-depth 修的正是这一格；详见 childEnv）。
//     绝不"子进程自己 Setenv 再靠默认继承"（m0 文档 §5.2/§5.3）：
//     累加散在两处时，只要有一次实现用 `cmd.Env = []string{...}` 显式构造就漏继承，
//     而漏继承的表现是"永远第 1 层"——闸静默失效，最坏的失效方向。
//     **第五道（早拒）**：本进程已是 subsession 时 `Spawn`/`SpawnCommand` 直接报错
//     （见 start），让父在自己这一侧拿到可归因的错误，而不是一个"立刻退出、只留几行
//     stderr"的子进程；环境闸仍守着"别人手工设出来的层数"，两道并存。
//  2. **禁止 `defer os.Unsetenv(SEELEX_SUBSESSION_DEPTH)`**（m0 文档 §5.4）：环境变量
//     是进程私有的，随进程消亡；父 unset 不影响任何**已启动**的子进程，只会在父自己
//     下一次 spawn 时把层数算低——那正是"绕过闸"的写法。清理责任在操作系统进程生命周期。
//  3. **不留孤儿**：每个句柄的 `Wait()` 一定被调（显式调用，或由 Shutdown 代劳）；
//     父 Shutdown 先 Kill 全部活着的子进程，再用**有限 deadline** 等收尸。只 Kill 不
//     Wait 会留僵尸进程，只 Wait 不 Kill 则收不了尸（子在等一个永远不会来的结束）。
//     **强杀路径（wi-m1c-reap）**：父被 taskkill /F 时上面两条 Go 代码都不会执行，
//     所以另有两道 OS 级/进程级兜底——① 父持有的 Job（`security.ProcessTree`，
//     KILL_ON_JOB_CLOSE：父的句柄随父死关闭 → Job 里的子进程全被杀）；② 子侧父存活
//     监控（`subsession_parentwatch.go`：子自己发现父没了就 drain 退出）。
//     两道都不是"新机制"，是仓库里已有能力的接线；Job 不可用时回显与逐次 spawn 的
//     告警会**明说**只剩第 ② 道与 drain/Shutdown，不假装收得住强杀。
//  4. **强制跨进程（M2 起，无同进程回退）**：`SEELEX_SUBSESSION_PROCESS` 产品开关已退役。
//     装配分两格：**构造并安装**在本侧（`sessiond.go` 的 `attachSubsessionSpawner` →
//     `install.SetSubsessionSpawner`），**注入引擎**在 `SetSubsessionSpawner`；未装配时
//     执行面显式返回 `workunit.ErrSubsessionSpawnerUnavailable`。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/boot/shared"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/fsretry"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/internal/winhide"
)

// subsessionProcessEnv 是**已退役**的"委派要不要真起进程"产品开关名。
//
// M2 起跨进程派生是**强制产品路径**（无同进程回退）：`sessiond.go` 的
// `attachSubsessionSpawner` 无条件装配，`subsessionProcessEnabled` 已随之删除。
// 本常量只剩一个用途——`childEnv` 把继承来的这一项**剔除**，不让它漏进子进程。
//
// 装配链有两格（注释里点错半格就会让人以为"没接"）：**构造并安装**在本侧
// （`sessiond.go` 的 `attachSubsessionSpawner` → `install.SetSubsessionSpawner`），
// **注入引擎**在 `backend/engine/assemble/runtime_deps.go` 的 `SetSubsessionSpawner`，
// **委派判据**在 `runtime_subsession_spawner.go` 的 `delegateWorkerRound`（只看
// "端口装了没" + "是不是对话轮次"，不含 Kind）。`ErrSubsessionReadbackUnavailable`
// 只用于**真实现场**——端口没有入口（只做到 Spawn）、或端口上没有那条结果——
// 不是"这根线还没接"。
const subsessionProcessEnv = "SEELEX_SUBSESSION_PROCESS"

// subsessionSpecDirName 是 `--spec` 临时文件在 `--state-dir` 下的落点目录。
//
// 为什么落在 state-dir 而不是系统临时目录：spec 里有提示词与权限（D4），
// 落点必须与"谁有权读它"同一个治理面（state-dir 的 ACL 由人收紧），
// 系统临时目录是全机可写的。
const subsessionSpecDirName = "subsession-spec"

// subsessionReapDeadline 是父等子进程收尸的上限（不许无限等：父也可能被要求立刻死）。
const subsessionReapDeadline = 5 * time.Second

// SubsessionReports 是**唯一上报点**的两个入口：宿主既有的
// `ReportSubsessionSpawned` / `ReportSubsessionExited`（boot/sessiond_host.go）。
//
// 用接口而不是 `*SessiondHost`：本文件的进程句柄只需要"报一声起来了/报一声没了"，
// 不该为了这一件事把整个宿主拖进来（测试也不必先连上一个板）。
//
// 导出（wi-m1c-reap）：它出现在 `SubsessionSpawnerOptions.Reports` 上，装配面能从这里
// 给上报口——否则 test 包只能构造一个"接不上父身份与上报口"的半成品 spawner，
// 那正好是"生产入口不可驱动"这件事的一半。
//
// **两个入口都带身份**（wi-m2-identity）：载荷是 `contracthub.SubsessionIdentity` 而不是
// 一个裸 sub_id。带上它，板子的索引投影才有 pid/role/kind/parent_upid/work_item_id
// 这几格可读（§3.4：`exited` 不带身份也合法，但新宿主该带——hub 按 sub_id 对账移除）。
// 身份的来源逐格见 subsessionWho。
type SubsessionReports interface {
	ReportSubsessionSpawned(identity contracthub.SubsessionIdentity) error
	ReportSubsessionExited(identity contracthub.SubsessionIdentity) error
}

// subsessionWho 是一次派工的**装配身份**：除 pid 之外的每一格（pid 只能等
// `cmd.Start()` 成功之后才有）。
//
// 每格的来源（不许猜、不许占位）：
//   - Role：Spawn 取 `teammateSpecFor` 写进 spec 的那一格（= req.RoleName，缺了它
//     直接报错，所以这里必然非空）；SpawnCommand 取板子下发的 `params.RoleName`
//     （spec 的解释权在子进程，父不多解释一遍，也不从 spec 里抠第二遍）；
//   - Kind：Spawn 走 `kindOf(req.Kind)`、SpawnCommand 走 `params.Kind`，与
//     `backend/workunit.Kind`、`contract/hub.SubsessionKinds()` 同词（subagent|teammate）；
//   - WorkItemID：req.WorkItemID / params.WorkItemID（这件活是谁）。
//
// 空字符串 = **没有来源**（派工现场没给）：宁可不报也不填占位值，
// `SubsessionIdentity.Validate()` 对空值放行正是为这一种情形留的口子。
type subsessionWho struct {
	Role       string
	Kind       string
	WorkItemID string
}

// identity 把装配身份 + 已起的 pid + 父宿主身份拼成上报载荷里的那一格。
//
// Epoch 取父宿主的 epoch（`parent.Epoch`）：它就是"这一任宿主"的那一期，
// 与子进程 register 时板子记下的 epoch 同源，旧连接复活时靠它分辨。
func (w subsessionWho) identity(subID string, pid int, parent contracthub.UPID) contracthub.SubsessionIdentity {
	return contracthub.SubsessionIdentity{
		SubID:      strings.TrimSpace(subID),
		PID:        pid,
		Epoch:      parent.Epoch,
		Role:       strings.TrimSpace(w.Role),
		Kind:       strings.TrimSpace(w.Kind),
		ParentUPID: parent.Key(),
		WorkItemID: strings.TrimSpace(w.WorkItemID),
	}
}

// SubsessionSpawnerOptions 是一次 spawner 装配的输入（全部由宿主进程给）。
type SubsessionSpawnerOptions struct {
	// Binary 是 seelex-sessiond 的可执行文件路径（空则按 SEELEX_SESSIOND_BIN /
	// 同目录 seelex-sessiond(.exe) 探测，与 hub_launch.go 同一范式）。
	Binary string
	// StorePath 是数据根下的 sessions 目录（与父宿主 `--store` 同一口径）：
	// 子进程必须写**同一份** store，否则父按 §2.3 读结果时读到的是另一棵树。
	StorePath string
	// StateDir 是 install_id 派生根（与板子同一个），`--spec` 临时文件落在它下面。
	StateDir string
	// PipePath 覆盖默认管道（空则交给子进程自己解析默认值）。
	PipePath string
	// Env 是子进程环境的**基准**（nil = os.Environ()）。层数由本文件唯一累加。
	Env []string
	// Out / ErrOut 是父侧回显（子进程的 stderr 也接在 ErrOut：起不来的原因必须看得见）。
	Out    io.Writer
	ErrOut io.Writer
	// Now 可注入（测试用），零值 = time.Now。
	Now func() time.Time

	// OnChildSpawned 是派发成功后的单点回调（子进程已 Start、已在册）。上级进程用它
	// 往自己的拓扑表追加指针行（B5 步骤 4）；nil = 不记录（测试/旧装配）。
	OnChildSpawned func(childSessionID string)
	// SelfIsSubsession 说明**本进程自己**是不是 subsession（wi-m1d-depth）。
	//
	// 层数的语义是"我有几层 subsession 祖先"（`normalizeSessiond` 的判据是 `>= 1` 即拒），
	// 所以第 1 层 subsession 的**祖先层数是 0**——它的父是 session 角色，不是 subsession。
	// 于是"子得几层"这件事不能只看环境里的值：还要看本进程自己是不是一层。
	// 这个事实来自 `SessiondOptions.Role`（装配时就知道），**不从环境变量推测**：
	// 环境里那一项只回答"我有几层祖先"，回答不了"我自己算不算一层"。
	SelfIsSubsession bool

	// WorkUnits 是**父侧读结果**要的那一格（阶段 4 父侧，wi-m4-parent-read）：
	// 会话作用域的 node 记录面（`assembly.Store.WorkUnits`，与子进程写的是同一棵树）。
	//
	// 为什么要走到选项上而不是留个未导出的 attach：读结果的坐标（项目键 + 主会话 ID）
	// 是在 `start()` 里跟父身份一起定下来的，装配面（含 `test/` 那条真进程基座）
	// 没有别的口子把它交进来。nil = 不接线：`Wait()` 之后的回读会**如实报"未接线"**，
	// 不静默当成功（静默的后果是把"没读到结果"读成"这一轮没正文"）。
	WorkUnits SubsessionRecordLedger

	// Parent / Reports 是**父身份与上报口**（wi-m1c-reap）：给了就在装配时接上。
	//
	// 为什么放进选项而不是留一个未导出的 attach：`Spawn` / `SpawnCommand` 的前置条件
	// 是"父身份已接上"，而 attach 只有会话宿主（register 拿到 epoch 之后的
	// `(*SessiondHost).attachSubsessions`）能调——于是装配面（含 test 包）只能构造出
	// 一个"接不上父身份"的半成品 spawner。把注入面放到选项上，这种半成品状态在**类型**
	// 上就不再是唯一选择：给了身份就是可驱动的完整 spawner。
	//
	// 生产路径仍走 `attachSubsessions`（父身份要等 register 才有，装配那一刻还不知道），
	// 两条都调 `attach`，后到的覆盖先到的（同一个宿主只会有一个身份）。
	Parent  contracthub.UPID
	Reports SubsessionReports
}

// SubsessionSpawner 是 `workunit.SubsessionSpawner` 的真进程实现。
//
// 一个进程一份（挂在会话宿主上）：它同时是**活着的子进程登记簿**——父 Shutdown 时
// 靠它就是"谁还没收尸"的全部事实，不需要另建一张表。
type SubsessionSpawner struct {
	opts SubsessionSpawnerOptions

	mu      sync.Mutex
	parent  contracthub.UPID
	reports SubsessionReports
	live    map[int]*subsessionProcess
	// readbacks 是**子退出后读到的那一份结果**（按 sub_id 索引，最后一次为准）。
	// 存在的理由：`SpawnCommand` 那条路是 fire-and-forget（`go process.Wait()`），
	// 句柄当场就丢了——没有这一格，那条路上父读到的结果只剩回显里的一行字，谁也取不到。
	// 有界性：键是 sub_id（一次派工一个），同一进程里的派工数量远小于任何值得担心的量级。
	readbacks map[string]subsessionReadback
	seq       int
	// tree 是**父持有的 Job**：父被强杀时由操作系统关句柄（KILL_ON_JOB_CLOSE）
	// 带走 Job 里剩下的进程。它必须留在父这边——交给子进程的 Job 做不到"父死子亡"。
	tree *security.ProcessTree
	// jobBackstop = "这台机器上这个 Job 真能当父死子亡的兜底"（Windows 且 Job 建成）。
	// 非 Windows / Job 建不出来时它是 false，回显与逐次 spawn 的告警据此说真话。
	jobBackstop bool
}

var _ workunit.SubsessionSpawner = (*SubsessionSpawner)(nil)

// 编译期钉子：本 spawner **结构上**满足活性窄端口（父侧活进程登记簿的另一个读法）。
// 引擎因此不需要另一次装配——装上 spawner 就同时装上了"子进程还活着吗"这一格；
// 未装配 spawner 时判据回落 unobserved（读不到 ≠ 已停）。
var _ workunit.SubsessionLivenessPort = (*SubsessionSpawner)(nil)

// NewSubsessionSpawner 装配 spawner。
//
// 二进制探测与 hub_launch.go 同一范式（`SEELEX_SESSIOND_BIN` → 同目录
// `seelex-sessiond(.exe)`）；两条都不成立就显式失败——一个永远拉不起子进程的
// spawner 比没有 spawner 更难查。
//
// 装配时同时做两件事，都写在回显里（"这次到底靠什么收尸"必须是人能看见的事实）：
//  1. 建**父持有的 Job**（`backend/limit/gate` 的 ProcessTree，带
//     JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE）；父被强杀时 OS 关句柄，Job 里的子进程
//     全被带走——这条是"强杀父进程也不留孤儿"的唯一 OS 级保证；
//  2. 若给了 `Parent` / `Reports`（装配面已知父身份），在这里就 attach：
//     Spawn / SpawnCommand 的前置条件因此可以被装配面满足，不必等会话宿主 register。
func NewSubsessionSpawner(opts SubsessionSpawnerOptions) (*SubsessionSpawner, error) {
	binary, err := startup.ResolveSessiondBinary(opts.Binary)
	if err != nil {
		return nil, err
	}
	opts.Binary = binary
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ErrOut == nil {
		opts.ErrOut = os.Stderr
	}
	if opts.Env == nil {
		opts.Env = os.Environ()
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	// **回显写者必须串行**：同一个 Writer 既接父侧逐条回显，又接子进程的 stderr
	// （`command.Stderr = opts.ErrOut`，os/exec 在**另一个 goroutine** 里往它写）。
	// `*bytes.Buffer` 一类写者不是并发安全的：两个写者交错会把已写下的行**丢掉**
	// （实测：`收尸面退化` 那行偶发整行消失，`-race` 直接报 DATA RACE——
	// `TestSubsessionDegradedSpawnSaysSo` 因此长期随机红）。
	// 一把锁串起 Out/ErrOut 两个适配器：用例常把同一个缓冲同时接给两者。
	echo := &sync.Mutex{}
	opts.Out = lockedWriter{mu: echo, inner: opts.Out}
	opts.ErrOut = lockedWriter{mu: echo, inner: opts.ErrOut}
	// 退化不是错误（受限环境/组策略下建不出 Job 也得能起子进程），但**必须**在回显里
	// 说清：那样父被强杀就没有 OS 级兜底，只剩子侧父存活监控与 drain/Shutdown 两条路。
	tree := security.NewProcessTree()
	spawner := &SubsessionSpawner{
		opts:        opts,
		live:        make(map[int]*subsessionProcess),
		readbacks:   make(map[string]subsessionReadback),
		tree:        tree,
		jobBackstop: subsessionJobBackstop(runtime.GOOS, tree.Degraded()),
	}
	_, _ = fmt.Fprintf(opts.Out, "子进程收尸面：%s\n", subsessionReapingFace(runtime.GOOS, tree.Degraded()))
	spawner.attach(opts.Parent, opts.Reports)
	return spawner, nil
}

// subsessionJobBackstop 判"这次装配的 Job 能不能当父死子亡的兜底"。
//
// 两个条件缺一不可：Windows（KILL_ON_JOB_CLOSE 是 Windows 的 Job 语义；POSIX 变体的
// `NewProcessTree` 根本不建 Job，`Close` 是空操作）与 Job 建成（`Degraded() == false`）。
// 判据写成纯函数是为了能直接测：判错方向的后果是"对外主张了一个不成立的保证"。
func subsessionJobBackstop(goos string, degraded bool) bool {
	return goos == "windows" && !degraded
}

// subsessionReapingFace 是"这次靠什么收尸"的那句回显（纯函数，判据可测）。
//
// 两种形态说得清，不假装：
//   - Job 可用：父死子亡由 OS 保证（立即，不等轮询）；
//   - Job 退化/非 Windows：**只剩**子侧父存活监控（轮询，有延迟）与 drain/Shutdown；
//     强杀那一刻没有 OS 级兜底，这一句必须写出来，否则读回显的人会以为已经收得住。
func subsessionReapingFace(goos string, degraded bool) string {
	if subsessionJobBackstop(goos, degraded) {
		return "Job Object（KILL_ON_JOB_CLOSE）：父被强杀时由系统带走 Job 内全部子进程；" +
			"另加子侧父存活监控兜底（轮询，防 Job 漏网）"
	}
	return "退化：Job 不可用（非 Windows 或建不出来）——父被强杀时**没有** OS 级兜底，" +
		"只剩子侧父存活监控（轮询，有延迟）与 drain/Shutdown 两条路"
}

// lockedWriter 把每一次写串行化（一把共享锁可串起多个目标）。
//
// 为什么需要它：spawner 的回显面有**两个写者**——父侧逐条打印（本 goroutine），以及
// os/exec 为子进程 stderr 起的拷贝 goroutine（`command.Stderr = opts.ErrOut`）。
// 写者不是并发安全的类型（用例里的 `*bytes.Buffer`）时，交错会丢行：
// 现场表现是"父该说的那句话整行不见了"，查起来完全不像并发问题。
type lockedWriter struct {
	mu    *sync.Mutex
	inner io.Writer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	if w.inner == nil {
		return len(p), nil
	}
	if w.mu == nil {
		return w.inner.Write(p)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.inner.Write(p)
}

// attach 把父身份与上报口接上（父 register 拿到 epoch 之后才能调：UPID 里有 epoch）。
func (s *SubsessionSpawner) attach(parent contracthub.UPID, reports SubsessionReports) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.parent = parent.Normalize()
	s.reports = reports
	s.mu.Unlock()
}

// parentIdentity 取已接上的父身份（未接上 = 零值）。
func (s *SubsessionSpawner) parentIdentity() (contracthub.UPID, SubsessionReports) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.parent, s.reports
}

// Spawn 是端口实现：把一个 `SubsessionSpawnRequest` 折成 spec 文件 + argv + env，
// 真的 exec 一个子进程，交回句柄。
func (s *SubsessionSpawner) Spawn(ctx context.Context, req workunit.SubsessionSpawnRequest) (workunit.SubsessionProcess, error) {
	if s == nil {
		return nil, errors.New("boot: 未装配 subsession spawner")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("boot: 起 subsession 前父已取消: %w", err)
		}
	}
	parent, reports := s.parentIdentity()
	if parent.IsZero() {
		return nil, errors.New("boot: 起 subsession 前必须先接上父身份与上报口（attach）")
	}
	subID := strings.TrimSpace(req.SubSessionID)
	if subID == "" {
		return nil, errors.New("boot: 起 subsession 缺少 SubSessionID（记录/看板/进程命名三处必须同一个键）")
	}
	parentWorkspaceID := ""
	if s.opts.WorkUnits != nil {
		parentWorkspaceID = strings.TrimSpace(s.opts.WorkUnits.ProjectID())
	}
	spec, err := teammateSpecFor(req, parent, parentWorkspaceID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("boot: subsession spec 序列化失败（sub=%s）: %w", subID, err)
	}
	return s.start(subID, subsessionWho{
		Role: spec.RoleName, Kind: kindOf(req.Kind), WorkItemID: req.WorkItemID,
	}, raw, parent, reports)
}

// SpawnCommand 处理板下发的 `host.subsession.spawn`（板 → 宿主命令，§4.1）。
//
// 与 Spawn 的差别只有 spec 的来源：这里板子给的 `params.Spec` **原样**落盘
// （不在父侧再解释一遍——解释权在子进程的 `LoadTeammateSpec`，父多解释一次
// 就是第二份 spec 语义）。
func (s *SubsessionSpawner) SpawnCommand(ctx context.Context, params contracthub.HostSubsessionSpawnParams) (contracthub.HostSubsessionSpawnResult, error) {
	var result contracthub.HostSubsessionSpawnResult
	if s == nil {
		return result, errors.New("boot: 未装配 subsession spawner")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return result, fmt.Errorf("boot: 起 subsession 前父已取消: %w", err)
		}
	}
	if err := params.Validate(); err != nil {
		return result, err
	}
	parent, reports := s.parentIdentity()
	if parent.IsZero() {
		return result, errors.New("boot: 起 subsession 前必须先接上父身份与上报口（attach）")
	}
	subID := strings.TrimSpace(params.SubSessionID)
	process, err := s.start(subID, subsessionWho{
		Role: params.RoleName, Kind: params.Kind, WorkItemID: params.WorkItemID,
	}, params.Spec, parent, reports)
	if err != nil {
		return result, err
	}
	// 板子这条命令没有回执通道（下行帧是 fire-and-forget）：进程在后台收尸，
	// `exited` 由 Wait 里的同一个上报点发出去（§2.3 的唯一触发点是 Wait 返回）。
	go process.Wait()
	result.SessionID = params.SessionID
	result.SubSessionID = subID
	result.PID = process.PID()
	return result, nil
}

// start 是两条入口的公共底：写 spec 临时文件 → exec → 登记 → 上报 spawned。
//
// `who` 是一次派工的装配身份（role/kind/work_item_id）；pid 由这里 `cmd.Start()` 拿到后
// 补进身份段——**这是 pid 的唯一来源**，不去猜、不从 argv/spec 反解。
func (s *SubsessionSpawner) start(subID string, who subsessionWho, spec []byte, parent contracthub.UPID, reports SubsessionReports) (*subsessionProcess, error) {
	// **早拒（belt and braces，wi-m1d-depth）**：本进程已是 subsession 就不再派生。
	//
	// 环境闸（normalizeSessiond）也会拒，但它的报错发生在**孩子进程里**——父只看得到
	// "一个立刻退出、退出码非零的子进程"和几行 stderr，查起来要人去翻子进程的输出。
	// 早拒让父在**自己这一侧**拿到一条干净、可归因的错误。两道并存，不二选一：
	// 环境闸守的是"别人手工设出来的层数"，早拒守的是"我们自己的派生面"。
	if s.opts.SelfIsSubsession {
		return nil, fmt.Errorf(
			"%w: boot: subsession 不得再派生（本进程 role=%s）：需要更深的分工请回父会话派生（sub=%s）",
			workunit.ErrNestedSubagentForbidden, shared.SubsessionChildRole, subID)
	}
	specPath, err := s.writeSpecFile(subID, spec)
	if err != nil {
		return nil, err
	}
	command := exec.Command(s.opts.Binary, s.argv(subID, who.Kind, specPath)...)
	winhide.Apply(command)
	command.Env = childEnv(s.opts.Env, s.opts.SelfIsSubsession)
	// 子进程的正常回显（一行装配读数）不进父的控制台，但**错误必须看得见**：
	// 起不来的原因（深度闸拒、spec 非法、插件未定义）只在 stderr 上。
	command.Stdout = nil
	command.Stderr = s.opts.ErrOut
	if err := command.Start(); err != nil {
		// 进程没起来：临时文件是垃圾（子进程根本没读它），立刻删掉再说。
		_ = os.Remove(specPath)
		return nil, fmt.Errorf("boot: 启动 subsession 进程失败（sub=%s, %s）: %w", subID, s.opts.Binary, err)
	}
	// **父死子亡的唯一 OS 级实现**：把刚起的子进程放进父持有的 Job。
	// 父被强杀（taskkill /F、崩溃）时没有任何 Go 代码会被执行，只有 OS 关句柄这一件事
	// 会发生——Job 的 KILL_ON_JOB_CLOSE 就挂在那上面。Attach 失败不阻断 spawn
	// （那样反而把"能起进程"变成"起不了"），但要如实记一行：这个孩子父死不会跟着死。
	if attachErr := s.tree.Attach(command.Process.Pid); attachErr != nil || s.tree.Degraded() {
		detail := "Job 不可用（未建成或已被关闭）"
		if attachErr != nil {
			detail = attachErr.Error()
		}
		_, _ = fmt.Fprintf(s.opts.ErrOut,
			"[sessiond] 收尸面退化：子进程 pid=%d（sub=%s）未在可用的 Job 内，父被强杀时可能留孤儿"+
				"（只剩子侧父存活监控与 drain/Shutdown）: %s\n",
			command.Process.Pid, subID, detail)
	}
	// 身份段在这里成型：pid 是上面 `cmd.Start()` 交回的那个进程号，其余几格来自
	// 装配身份 `who` 与父宿主身份 `parent`。同一份身份同时交给句柄（`exited` 沿用）
	// 与 `spawned` 上报——两处用同一个值，就不会出现"起了报一个 pid、退了报另一个"。
	identity := who.identity(subID, command.Process.Pid, parent)
	process := &subsessionProcess{
		cmd: command, pid: command.Process.Pid, subID: subID, specPath: specPath, identity: identity,
		report: reports, done: make(chan struct{}), spawner: s, out: s.opts.Out, errOut: s.opts.ErrOut,
		// 父侧回读的坐标系在**起进程这一刻**就定下来（与 argv 里那几个键同源）：
		// 之后再改（换工作区/换父身份）也不该把这一条读到他处去。
		readback: s.readbackPlanFor(parent),
		now:      s.opts.Now,
	}
	s.track(process)
	if s.opts.OnChildSpawned != nil {
		s.opts.OnChildSpawned(subID)
	}
	// 身份不全时**如实说一句**：空着的那几格是"派工现场没给"，不是"报了 0"。
	// 不说这一句，读回显的人会把空 role 当成 bug 去查一个不存在的编码错误。
	if identity.Role == "" || identity.Kind == "" || identity.WorkItemID == "" {
		_, _ = fmt.Fprintf(s.opts.Out,
			"子进程身份不全：sub=%s role=%q kind=%q work_item_id=%q（空 = 派工现场没给，不当占位值报）\n",
			subID, identity.Role, identity.Kind, identity.WorkItemID)
	}
	if reports != nil {
		if reportErr := reports.ReportSubsessionSpawned(identity); reportErr != nil {
			// 上报失败不等于进程不存在：如实记一行，进程照旧活着（由 Wait 收尸）。
			_, _ = fmt.Fprintf(s.opts.ErrOut,
				"[sessiond] host.subsession.spawned 上报失败（sub=%s pid=%d）：%v（板子这一刻看不到它）\n",
				subID, process.pid, reportErr)
		}
	}
	_, _ = fmt.Fprintf(s.opts.Out, "子进程已起：sub=%s kind=%s pid=%d spec=%s\n",
		subID, who.Kind, process.pid, specPath)
	return process, nil
}

// argv 拼子进程的参数。逐项对应 m0 文档 §2.3 与 §5.7，不多带一个"自称"：
// 层数走环境（argv 里的自称可以不带），角色名走 spec（spec 是那一份唯一的装配）。
func (s *SubsessionSpawner) argv(subID, kind, specPath string) []string {
	parent, _ := s.parentIdentity()
	args := []string{
		"--role=" + shared.SubsessionChildRole,
		"--kind=" + kind,
		"--session-id=" + subID,
		// `--parent-upid` 用 UPID.Key()：唯一**无损**的字符串形态。
		// UPID.String() 会把会话 ID 截成 8 位（只能给人看），拿它当身份就是造一个假 UPID。
		"--parent-upid=" + parent.Key(),
		"--spec=" + specPath,
	}
	if s.opts.StorePath != "" {
		args = append(args, "--store="+s.opts.StorePath)
	}
	if s.opts.StateDir != "" {
		args = append(args, "--state-dir="+s.opts.StateDir)
	}
	if s.opts.PipePath != "" {
		args = append(args, "--pipe-path="+s.opts.PipePath)
	}
	return args
}

// writeSpecFile 把 spec 落成 0600 临时文件，返回路径（子进程读完即删，父不缓存）。
func (s *SubsessionSpawner) writeSpecFile(subID string, raw []byte) (string, error) {
	stateDir := strings.TrimSpace(s.opts.StateDir)
	if stateDir == "" {
		return "", errors.New("boot: 起 subsession 需要 --state-dir（spec 临时文件落在它下面，不落系统临时目录）")
	}
	dir := filepath.Join(stateDir, subsessionSpecDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("boot: spec 临时目录不可用（%s）: %w", dir, err)
	}
	s.mu.Lock()
	s.seq++
	seq := s.seq
	s.mu.Unlock()
	name := fmt.Sprintf("spec-%s-%d-%d.json", safeFileToken(subID), os.Getpid(), seq)
	path := filepath.Join(dir, name)
	// O_EXCL：同名文件存在时**不覆盖**（覆盖别人的 spec = 把一次装配换成另一次）。
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("boot: spec 临时文件写不了（%s）: %w", path, err)
	}
	if _, err := file.Write(raw); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("boot: spec 临时文件写入失败（%s）: %w", path, err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("boot: spec 临时文件关闭失败（%s）: %w", path, err)
	}
	return path, nil
}

// track / forget 维护活着的子进程登记簿（Shutdown 的全部事实来源）。
func (s *SubsessionSpawner) track(process *subsessionProcess) {
	s.mu.Lock()
	s.live[process.pid] = process
	s.mu.Unlock()
}

func (s *SubsessionSpawner) forget(pid int) {
	s.mu.Lock()
	delete(s.live, pid)
	s.mu.Unlock()
}

// SubagentAlive 实现 workunit.SubsessionLivenessPort：报告某个 sub_id 的子进程此刻是否仍存活。
//
// 事实来源是**既有的活进程登记簿**（本文件的 live 表）——父 Shutdown 时靠它知道"谁还没
// 收尸"，这里是同一份事实的另一个读法（不新建第二张表、不另起一次装配）。
//
// 读数语义：子进程退出并被 Wait 收尸后会从表里摘掉，所以"不在表里"= 已经不在了；
// 认不得的 sub_id（从未 spawn 过 / 已回收）同样返回 false——那一格的确没有活着的进程。
func (s *SubsessionSpawner) SubagentAlive(subID string) bool {
	if s == nil {
		return false
	}
	subID = strings.TrimSpace(subID)
	if subID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, process := range s.live {
		if process != nil && process.subID == subID {
			return true
		}
	}
	return false
}

// Live 返回当前还活着的子进程数（诊断与用例用）。
func (s *SubsessionSpawner) Live() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.live)
}

// snapshot 取一份活着的子进程清单（复制：等待期间登记簿还会变）。
func (s *SubsessionSpawner) snapshot() []*subsessionProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*subsessionProcess, 0, len(s.live))
	for _, process := range s.live {
		out = append(out, process)
	}
	return out
}

// KillAll 立刻终止全部子进程（不等收尸）：Kill 是"最后手段"，父自己都要立刻死了。
func (s *SubsessionSpawner) KillAll(reason string) {
	if s == nil {
		return
	}
	for _, process := range s.snapshot() {
		_ = process.Kill(reason)
		// 收尸继续在后台做：Kill 只让进程停下来，句柄仍要 Wait 才还给操作系统。
		go process.Wait()
	}
}

// Shutdown 是父 Shutdown 路径上的收尸：Kill 全部 → 等全部 Wait 返回（有限 deadline），
// 最后关掉父持有的 Job 句柄（剩下还在里面的由系统带走）。
//
// 顺序不能反：先 Kill 才能让卡在 Wait 上的回合立刻回来（一个回合可能正等着子进程）；
// 等不到也只是**如实记一行**，不假装收干净了。
//
// KillAll 与 Close 不矛盾，两道都要：KillAll 是**有序**收（每个孩子都落下可读终态、
// 上报 exited），Close 是**兜底**（KILL_ON_JOB_CLOSE：此刻还在 Job 里的一律被系统带走，
// 含孩子自己岔出的孙进程）。只做前者时，一个不肯退的孩子会把 deadline 用满再留一条孤儿。
func (s *SubsessionSpawner) Shutdown(reason string, deadline time.Duration) error {
	if s == nil {
		return nil
	}
	// defer 覆盖"零活进程"那条早退：Job 句柄不关就是每个宿主漏一个 Job。
	defer s.closeTree()
	processes := s.snapshot()
	if len(processes) == 0 {
		return nil
	}
	if deadline <= 0 {
		deadline = subsessionReapDeadline
	}
	for _, process := range processes {
		_ = process.Kill(reason)
	}
	var failures []error
	for _, process := range processes {
		// Wait 幂等：这里调一次，保证"有人收尸"（哪怕调用方从没 Wait 过）。
		go process.Wait()
		select {
		case <-process.done:
			exit := process.Exit()
			_, _ = fmt.Fprintf(s.opts.Out, "子进程已收尸：sub=%s pid=%d exit=%d\n", process.subID, exit.PID, exit.ExitCode)
		case <-time.After(deadline):
			failures = append(failures, fmt.Errorf(
				"boot: 子进程 pid=%d（sub=%s）在 %s 内没有收尸（Kill 已发，仍在等系统回收）",
				process.pid, process.subID, deadline))
		}
	}
	return errors.Join(failures...)
}

// closeTree 关掉父持有的 Job 句柄：KILL_ON_JOB_CLOSE 会带走任何还在里面的进程。
//
// 幂等（ProcessTree.Close 自己认 closed），且**只由父调用**：句柄在父这边，
// 这才是"父死子亡"能成立的原因（子自己建 Job 管不到父的生死）。
func (s *SubsessionSpawner) closeTree() {
	if s == nil || s.tree == nil {
		return
	}
	s.tree.Close()
}

// teammateSpecFor 把一次派工的请求折成 `--spec` 文件的内容。
//
// 逐项都是**搬运**，不新造语义：成员表那一行（`dto.TeamMember`，契约层已有）平铺成
// `TeammateSpec` 的内嵌段，场地/执行面两段只填"派工现场已经有读数"的那几格。
func teammateSpecFor(req workunit.SubsessionSpawnRequest, parent contracthub.UPID, parentWorkspaceID string) (TeammateSpec, error) {
	if req.Kind != workunit.KindSubagent && req.Kind != workunit.KindTeammate {
		return TeammateSpec{}, fmt.Errorf("boot: 起 subsession 的 kind=%q 非法（只接受 subagent|teammate）", req.Kind)
	}
	spec := TeammateSpec{TeamMember: req.Member}
	if roleName := strings.TrimSpace(req.RoleName); roleName != "" {
		spec.RoleName = roleName
	}
	if strings.TrimSpace(spec.RoleName) == "" {
		return TeammateSpec{}, errors.New("boot: 起 subsession 缺少角色名（权限与提示词都按角色名落地）")
	}
	// 档位与子进程的缺省值同一个（teammate 只接受 readonly|readwrite）：
	// 写进 spec 是让"父以为给的"与"子认定的"逐字相同，不是替子进程做决定。
	if strings.TrimSpace(spec.ToolsPolicy) == "" {
		spec.ToolsPolicy = ToolsPolicyReadOnly
	}
	spec.Site.Worktree = strings.TrimSpace(req.Worktree)
	spec.Site.RetainDays = req.WorktreeRetainDays
	spec.Execution = TeammateExecution{
		SessionID: req.SubSessionID,
		// 与 argv 的 `--parent-upid` 同一个无损形态（见 argv 的注释）：
		// spec 里这一格是"派工的人以为交给了谁"的存档，两份不能写两个形状。
		ParentUPID: parent.Key(),
		// 这件活是谁：派工方**此刻手上**的那一格（`SubsessionSpawnRequest.WorkItemID`），
		// 原样搬进 spec——阶段 4 的子进程要自己写 `Record.Subsession.WorkItemID`，
		// 而它手上没有这一格（反推 `<role>-<itemID>` 在角色名含 `-` 时会算错）。
		// 空 = 非 Work Item 口径（子进程那边就空着，不占位）。
		WorkItemID: strings.TrimSpace(req.WorkItemID),
		// 父当前项目格：子进程在任何 store 写入前据此设置 Router 写作用域，
		// 保证父侧 readbackPlanFor 与子的落盘目录同源。
		ParentWorkspaceID: strings.TrimSpace(parentWorkspaceID),
		// subsession **必须显式 0**：单层分工是这套模型的边界（D2）。
		MaxSubsessions: 0,
		// 本轮正文的产品自有落点：原样搬父给的那一格（空 = 无落点、旧行为逐字节不变）。
		// 子进程收口时把全文写到这里，父侧从这条路径读回——记录里的 Summary 仍是
		// 有界预览，不因此变胖。
		OutputPath: strings.TrimSpace(req.OutputPath),
	}
	// 这一轮要干什么：**原样**写进 spec（阶段 4「把活交出去」，wi-m4-delegate）。
	// 空 = 没有正文（子进程按既有口径等 host.deliver，旧行为逐字节不变）。
	spec.Task = TeammateTask{
		TurnID:   strings.TrimSpace(req.TaskTurnID),
		Input:    req.Task,
		BudgetMS: int(req.Deadline / time.Millisecond),
	}
	return spec, nil
}

// kindOf 把 workunit.Kind 折成 sessiond 的 --kind 字面量（两个包同词，不换算）。
func kindOf(kind workunit.Kind) string {
	switch kind {
	case workunit.KindTeammate:
		return SessiondKindTeammate
	default:
		return SessiondKindSubagent
	}
}

// childEnv 构造子进程环境：**层数的唯一累加点**（m0 文档 §5.2）。
//
// 先剔除继承来的同名项，再显式写"子进程的祖先层数"。
//
// **层数的语义（wi-m1d-depth，原来这里写错了）**：`SEELEX_SUBSESSION_DEPTH` 回答的是
// "本进程有几层 subsession 祖先"，`normalizeSessiond` 的判据是 `>= 1` 即拒（文案里的
// `depth+1` 才是"第几层"）。所以：
//   - 顶层 session（祖先 0、自己不是 subsession）→ 子得 **0**：子进程自己是第 1 层
//     subsession，但它的**祖先**层数是 0，启动必须通过 —— 生产路径能真起 subsession
//     就靠这一格；
//   - subsession（祖先 0、自己是 subsession）→ 子得 **1**：孙进程的祖先里有 1 层
//     → 被 `normalizeSessiond` 拒（"已是第 2 层"），与单层分工（D2）一致。
//
// 于是累加不看"环境里是几"一件事，还要看**本进程是不是本身也算一层**——那个事实来自
// `SubsessionSpawnerOptions.SelfIsSubsession`（装配时由 `role` 决定），不从环境推测。
//
// 另两条纪律不变：
//   - 不剔除继承项会让环境里出现两个同名键，哪个生效取决于平台与顺序（Windows 先写优先，
//     Linux 后写优先）——"同一个父在不同平台起出不同层数"是最难查的一种不一致；
//   - 剔除委派开关：开关是**顶层装配的选择**，子进程是 subsession，深度闸已经拒掉它的
//     任何派生（本文件还有一道早拒）；让它继承只会多一条"看起来能派"的路。
func childEnv(base []string, selfIsSubsession bool) []string {
	env := dropEnvKey(base, subsessionDepthEnv)
	env = dropEnvKey(env, subsessionProcessEnv)
	depth := subsessionDepth()
	if selfIsSubsession {
		depth++
	}
	return append(env, subsessionDepthEnv+"="+strconv.Itoa(depth))
}

// dropEnvKey 删掉 env 里所有 `key=` 项（不改动入参切片；键名大小写不敏感：
// Windows 的环境变量名是大小写无关的）。
func dropEnvKey(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, item := range env {
		if len(item) >= len(prefix) && strings.EqualFold(item[:len(prefix)], prefix) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// safeFileToken 把子会话 ID 折成文件名可用的一段（ID 里的 \/:* 不能进文件名）。
func safeFileToken(value string) string {
	token := strings.Map(func(r rune) rune {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*', ' ':
			return '_'
		}
		return r
	}, value)
	if token == "" {
		return "sub"
	}
	return token
}

// subsessionProcess 是一个**已起来**的子进程句柄（父侧视角）。
type subsessionProcess struct {
	cmd      *exec.Cmd
	pid      int
	subID    string
	specPath string
	// identity 是**起进程那一刻**就定下来的身份段（pid 来自 cmd.Start）：
	// `spawned` 与 `exited` 两个上报点共用它，所以退出时能带着同一份身份上报
	// （hub 按 sub_id 对账移除那条投影，pid/role/kind 让读面不必回头翻上一次上报）。
	identity contracthub.SubsessionIdentity
	spawner  *SubsessionSpawner
	report   SubsessionReports
	out      io.Writer
	errOut   io.Writer
	// readback 是**父侧读结果**的坐标系（起进程那一刻定下，见 start），
	// result 是 `Wait()` 之后读到的那一份（`Wait()` 之前为零值 = 现场 `live` = 没读）。
	readback subsessionReadbackPlan
	now      func() time.Time

	waitOnce sync.Once
	killOnce sync.Once
	mu       sync.Mutex
	exit     workunit.SubsessionExit
	result   subsessionReadback
	killWhy  string
	done     chan struct{}
}

var _ workunit.SubsessionProcess = (*subsessionProcess)(nil)

// PID 返回子进程号（>0：能拿到句柄就说明 Start 成功了）。
func (p *subsessionProcess) PID() int { return p.pid }

// Wait 阻塞到子进程退出，**并把"子已死"这条事实交给唯一的上报点**
// （§2.3：唯一触发点是 Wait 返回之后）。
//
// 幂等（`sync.Once`）：同一个句柄被多个读者等（回合线程 + Shutdown）时，
// 收尸与上报都只发生一次——重复 Wait 会让同一次退出被报成两次。
func (p *subsessionProcess) Wait() workunit.SubsessionExit {
	p.waitOnce.Do(func() {
		exit := workunit.SubsessionExit{PID: p.pid, ExitCode: -1}
		err := p.cmd.Wait()
		if state := p.cmd.ProcessState; state != nil {
			exit.ExitCode = state.ExitCode()
		}
		var exitErr *exec.ExitError
		switch {
		case errors.As(err, &exitErr):
			// 子进程**自己退出**（含非零码）：这是退出码，不是"没跑完"。
			exit.ExitCode = exitErr.ExitCode()
		case err != nil:
			// Wait 自身失败（句柄坏了）：这一格是"没跑完就当没有结果"。
			exit.Err = err
		}
		if reason := p.killReason(); reason != "" {
			// 被父杀掉：终态**必须**带原因，否则父回合读到的是一个无解的非零退出码。
			exit.Err = fmt.Errorf("subsession 被父进程终止：%s", reason)
		}
		p.mu.Lock()
		p.exit = exit
		p.mu.Unlock()

		// ── 阶段 4 父侧（wi-m4-parent-read）：**唯一读点** ──────────────────────
		//
		// `p.cmd.Wait()` 刚返回 = "子已死"的唯一事实。记录文件是原子替换的
		// （`store/workunit/store.go:70`），此刻读到的必然是一份完整 JSON。
		// 键用**子进程自己那个**（`--session-id` = `p.subID` = `SubSessionID`），
		// 不是 `RoleSessionID`——为什么、怎么钉住的见 subsession_readback.go 的头注。
		//
		// 时序也在这里：读发生在 `ReportSubsessionExited` **之前**（§2.3 的顺序），
		// 而且只在这个 once 里读一次（`Wait` 幂等，重复 Wait 不会再读一遍）。
		readback := p.readback.read(p.subID, exit, p.clock())
		p.mu.Lock()
		p.result = readback
		p.mu.Unlock()
		readback.report(p.out, p.errOut)
		if p.spawner != nil {
			p.spawner.rememberReadback(readback)
		}

		// spec 的清理：teammate 由子进程"读完即删"，但 subagent 那条路不读 spec
		// （resolveTeammateWiring 只对 teammate 生效）——不在这儿兜一把，
		// 提示词与权限就会留在盘上。删不掉不算失败（子是零退出还是崩了都要删）。
		if p.specPath != "" {
			if removeErr := fsretry.Remove(p.specPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				_, _ = fmt.Fprintf(p.errOut, "[sessiond] subsession spec 残留（%s）：%v\n", p.specPath, removeErr)
			}
		}
		if p.report != nil {
			// 带身份上报（§3.4）：`exited` 与 `spawned` 用同一份身份段，
			// hub 侧按 sub_id 对账移除，pid/role/kind 在同一行就能认出是谁退了。
			if reportErr := p.report.ReportSubsessionExited(p.identity); reportErr != nil {
				_, _ = fmt.Fprintf(p.errOut,
					"[sessiond] host.subsession.exited 上报失败（sub=%s pid=%d）：%v\n", p.subID, p.pid, reportErr)
			}
		}
		if p.spawner != nil {
			p.spawner.forget(p.pid)
		}
		close(p.done)
	})
	<-p.done
	return p.Exit()
}

// Exit 读已经落下的终态（Wait 没跑完时是零值：pid 有、exit=-1 表示"还在跑"）。
func (p *subsessionProcess) Exit() workunit.SubsessionExit {
	p.mu.Lock()
	defer p.mu.Unlock()
	exit := p.exit
	if exit.PID == 0 {
		exit.PID = p.pid
		exit.ExitCode = -1
	}
	return exit
}

// Readback 取"子退出后父读到的那一份结果"（阶段 4 父侧）。
//
// `Wait()` 之前调用返回的是**现场 `live`**（Scene 零值 = 没读）：子还活着时唯一的正确
// 处理就是不读，这里不拿盘上那份 `running` 假装结论。`Wait()` 之后重复调用返回同一份
// （读只发生在 `waitOnce` 里一次）。
func (p *subsessionProcess) Readback() subsessionReadback {
	if p == nil {
		return subsessionReadback{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.result
}

// clock 取可注入的时刻源（零值 = 当前时刻；用例要钉时刻才注入）。
func (p *subsessionProcess) clock() time.Time {
	if p == nil || p.now == nil {
		return time.Now().UTC()
	}
	return p.now()
}

// ReadbackOf 取某个 sub_id 在子退出后读到的那一份结果（第二返回值 = 还没读到）。
//
// 与 `(*subsessionProcess).Readback()` 的分工：`Spawn` 那条路的调用方手上还有句柄，
// 走句柄；`SpawnCommand` 那条路是 fire-and-forget（`go process.Wait()`），句柄当场丢掉，
// 结果只能从这里取。
func (s *SubsessionSpawner) ReadbackOf(subID string) (workunit.SubsessionReadback, bool) {
	if s == nil {
		return workunit.SubsessionReadback{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	readback, ok := s.readbacks[strings.TrimSpace(subID)]
	if !ok {
		return workunit.SubsessionReadback{}, false
	}
	return readback.projection(), true
}

// rememberReadback 记下一条回读结果（按 sub_id 覆盖：同一个 sub_id 的派工以最后一次为准）。
func (s *SubsessionSpawner) rememberReadback(readback subsessionReadback) {
	if s == nil || strings.TrimSpace(readback.SubID) == "" {
		return
	}
	s.mu.Lock()
	if s.readbacks == nil {
		s.readbacks = make(map[string]subsessionReadback)
	}
	s.readbacks[readback.SubID] = readback
	s.mu.Unlock()
}

// readbackPlanFor 折出"父读哪一份"的坐标（唯一一处）。
//
// 两个来源都跟子进程那侧同一个：
//   - 项目键 = `WorkUnits.ProjectID()`（子进程写时也是这一格）；
//   - 主会话 ID = `--parent-upid` 的第一段（子进程用同一个函数折，见
//     `mainSessionIDFromUPID`；两边同函数同输入，所以必然指同一个目录）。
func (s *SubsessionSpawner) readbackPlanFor(parent contracthub.UPID) subsessionReadbackPlan {
	plan := subsessionReadbackPlan{
		Ledger:        s.opts.WorkUnits,
		MainSessionID: mainSessionIDFromUPID(parent.Key()),
	}
	if plan.Ledger != nil {
		plan.ProjectID = plan.Ledger.ProjectID()
	}
	return plan
}

// Kill 终止子进程（幂等；已退出 = 无可终止，返回 nil）。
//
// `reason` 只记**第一次**那一句：真实原因比"后来又被叫了一次"更有价值。
func (p *subsessionProcess) Kill(reason string) error {
	if p == nil {
		return nil
	}
	var killErr error
	p.killOnce.Do(func() {
		p.mu.Lock()
		p.killWhy = strings.TrimSpace(reason)
		p.mu.Unlock()
		if p.cmd == nil || p.cmd.Process == nil {
			return
		}
		if err := p.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			killErr = fmt.Errorf("boot: 终止子进程 pid=%d 失败: %w", p.pid, err)
		}
	})
	return killErr
}

// killReason 取"为什么被杀"（空 = 没被杀过）。
func (p *subsessionProcess) killReason() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killWhy
}
