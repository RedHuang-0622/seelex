package hubclient

// rest_faces.go —— 其余六面（account / local / subagent / goal / media / ssh）的三处对照台账
// （wi-m4-rest-faces）。
//
// 与 `mono_only.go`（policy/workspace 两组）和 `conversation_faces.go`（conversation 五组）同一把尺：
// 每一个 `driver/port` 接口在**三处**的状态必须一致——端口声明 / 板侧 handler / 线上方法——
// 且这三处的事实由 `test/driver_rest_faces_test.go` 逐格钉在一条**真管道**上（真板 + 真客户端）。
//
// 这批的六面**状态不齐**，所以台账先自报属于哪一类，再逐格给证据：
//
//	| 面 | 端口声明 | 板侧 handler | 线上方法 | 本包实现 | 结论 |
//	|---|---|---|---|---|---|
//	| `Accounts`(7) | `driver/port/account.go` | `account.*` | `account.{list,details,select,balance,upsert,delete,window}` | **AccountActions / AccountViewActions 实现** | 已上线 |
//	| `Completion`(1) | `driver/port/local.go` | 无（也不该有） | 无，且**永不会有** | 无 | **永不过界**（plan §1 #5） |
//	| `Submitter`(1) | 同上 | 同上 | 同上 | 无 | **永不过界**（plan §1 #17） |
//	| `Prompts`(1) | 同上 | 同上 | 同上 | 无 | **永不过界**（plan §1 #20） |
//	| `PerfReader`(1) | 同上 | 同上 | 同上 | 无 | **永不过界**（plan §1 #21） |
//	| `Subagents`(1) | `driver/port/subagent.go` | `handleExecutionSubagentList` | `execution.subagent_list`（v7 起就在） | **实现**（`subagent.go`） | **已上线** |
//	| `SubagentInspector`(2) | `driver/port/subagent_inspect.go` | Detail 走 `handleExecutionSubagentDetail`（v25）；ClearTree 无（也不该有） | `execution.subagent_detail`（v25，Live 子集）；`execution.subagent_clear` 永不会有 | Detail 经窄面 `SubagentDetailReader` **实现**（`subagent.go`）；ClearTree 无 | **部分上线**（Live/LiveIface 口径；清理写面永不过界） |
//	| `Goals`(2) | `driver/port/goal.go` | 无 | 无（plan 留 `goal.{pause,continue}`） | 无 | **mono 专有，待 W4** |
//	| `ComposerMedia`(4) | `driver/port/media.go` | `media.*` | `media.{attach,resolve,read}` | **MediaActions 实现** | **三格已上线；MediaFilePath 永不过界** |
//	| `SessionSSH`(3) | `driver/port/ssh.go` | `ssh.user_spaces/set` | `ssh.{user_spaces,set}` | 实现本接口 | 已上线（只含非秘密状态） |
//
// **十格 = 六面**：`local` 那一面在 `driver/port/local.go` 里是**四个**独立接口（Completion /
// Submitter / Prompts / PerfReader），`subagent` 那一面是**两个**（线上读面 `Subagents` +
// 本进程的 `SubagentInspector`）。它们各自的不变量不同，所以逐个入账而不是并成一行。
//
// **为什么"永不过界"的格也要入账**：这三类格不进 `boot.DriverPorts`、不进协议，判据
// `test/driver_ports_grade_test.go` 把它们记成 `portNeverBound`。若只写"它们不过界"而不钉住
// "线上确实还没有"，那么哪天有人给它们接了一条方法（或摆了个空壳实现），就没人会发现——
// 而"空壳"比"没有"更糟：驱动会以为这一面接上了，事实是每次调用都失败，失败点还离真因很远。
//
// 口径（C3）：**本批不新增协议方法**（`contract/hub` 的 `ProtoVersion` 仍是 8，方法表一字未动），
// 也不给 `boot.DriverPorts` 加字段（D17：字段有了、线上没实现 = 恒 nil 装饰字段）。
//
// 这份台账什么时候该删：四个 `RestFaceMonoOnly` 格的 `Planned` 全部进 `contract/hub` 的那一天。
// 第一个信号是 `test/driver_rest_faces_test.go` 变红——**先接线（端口实现 + `boot.DriverPorts`
// 字段 + 关键/边缘定性 + 升 ProtoVersion），再改本文件**；顺序反过来会造出"台账说没接、
// 线上已经接了"的第三种状态。

import "github.com/RedHuang-0622/seelex/driver/port"

// RestFaceState 是这一面今天在线上**属于哪一类**（不是"搬了几成"）。
type RestFaceState string

const (
	// RestFaceOnline：线上真有方法，且四处在（契约 / 板侧 handler / hello.implemented / 本包实现）。
	// 判据要求：`Online` 里每条方法三处同时为真，本包类型 `Implements` 这个接口。
	RestFaceOnline RestFaceState = "served_by_client"
	// RestFaceMonoOnly：端口已声明、线上一条方法都没有——mono 专有，等 W4 接线。
	RestFaceMonoOnly RestFaceState = "mono_only"
	// RestFaceEdge：**永不过界**（plan §1 的判定），线上不该有、也永不会有对应方法。
	// 与 mono_only 的区别不是"进度"，是"这一面根本不该搬"：它的数据是前端本地状态 /
	// 本机读数 / 私有前缀 / 本进程记录。
	RestFaceEdge RestFaceState = "edge"
)

// RestFace 是这六面里的一格。
type RestFace struct {
	// Iface 是该接口的 typed nil 指针（`(*port.Goals)(nil)`）：只用来取 reflect 类型。
	// 本包**没有**任何类型实现除 `Subagents` 以外的这些接口——判据把这条事实当判据用。
	Iface any
	// Name 与 `driver/port` 里的类型名逐字一致（判据按它报错）。
	Name string
	// Area 是工作项里的那六面之一（`account`/`local`/`subagent`/`goal`/`media`/`ssh`）：
	// 判据按它核对"六面都入账了"，也按它分组报数。
	Area string
	// Owner 是唯一 owner 包：判据长在那里，不是它搬到板上的位置。
	Owner string
	// Unit 是板侧 unit（`board-migration-plan.md` §2.1 的映射表）；"—" = 不属于任何 unit。
	Unit string
	// PortMethods 是端口的方法数。判据拿 reflect 与接口真实的 `NumMethod()` 对账：
	// 接口加了方法而台账没跟，"这一面要过界多少"就会静默变化而没人复核。
	PortMethods int
	// Live is the delivered subset when the broad interface is still not
	// wire-compatible. LiveIface is the narrow action interface that carries it.
	Live      []string
	LiveIface any
	// State 见 RestFaceState。
	State RestFaceState
	// Grade 是 D17 台账（`test/driver_ports_grade_test.go` 的 `portLedger`）对这一格的定性：
	// `portWired` / `portNextBatch` / `portNeverBound`。判据逐格与那份台账对账——本文件是
	// 同一事实在客户端侧的证词，不是第二份判据（两处漂了会互相打红）。
	Grade string
	// Online：State=online 时**必须存在**的线上方法名。判据要求每一条在契约、板侧
	// `hello.implemented`、本包实现三处同时为真。
	Online []string
	// Planned：State≠online 时**必须不存在**的方法名。
	//
	//   - mono_only：plan §3 给这一面留的线上方法（今天未定义）——判据拿它们分别撞契约
	//     （`IsKnownMethod`）、客户端（`Call` 本地拒绝）、板子（原始帧被 UNKNOWN_METHOD 拒绝）；
	//   - edge：若有人误把它接上线会用的名字（判据同样钉住"它不存在"）——这是"永不过界"
	//     唯一能被机器检查的一面。
	Planned []string
	// Debt 是这一格已知的形状债（写给人看，也给 W4 的人一个起点）：不是判据，是事实。
	Debt string
}

// RestFaces 是六面十格的全部台账（一格一行，顺序即报告顺序）。
func RestFaces() []RestFace {
	return []RestFace{
		{
			Iface:       (*port.Accounts)(nil),
			Name:        "Accounts",
			Area:        "account",
			Owner:       "application/admin（AccountApplication）",
			Unit:        "accountunit",
			PortMethods: 7,
			State:       RestFaceMonoOnly,
			Grade:       "portNextBatch",
			Live: []string{
				"account.list", "account.select", "account.balance",
				"account.details", "account.upsert", "account.delete", "account.window",
			},
			LiveIface: (*port.AccountActions)(nil),
			Debt: "受限搬：凭据永不出主机（C9），只下发 dto 的非秘密投影；三格（Details/Update/Delete）" +
				"回执同形已是读写合一的第一处欠账，SelectAccount 无回执、SetAccountWindow 返回裸 int " +
				"是第二、三处——W4 接线时要先定写面回执口径，否则板侧会长出三个近似方法",
		},
		{
			Iface:       (*port.Completion)(nil),
			Name:        "Completion",
			Area:        "local",
			Owner:       "application/input（Application）",
			Unit:        "—",
			PortMethods: 1,
			State:       RestFaceEdge,
			Grade:       "portNeverBound",
			Planned:     []string{"input.suggestions"},
			Debt: "本地输入补全（plan §1 #5）：补全目录是装配交进来的函数值，跨进程下发没有意义；" +
				"缺装配时前端只需说\"补全不可用\"",
		},
		{
			Iface:       (*port.Submitter)(nil),
			Name:        "Submitter",
			Area:        "local",
			Owner:       "application/input（SubmissionApplication）",
			Unit:        "—",
			PortMethods: 1,
			State:       RestFaceEdge,
			Grade:       "portNeverBound",
			Planned:     []string{"input.submit"},
			Debt: "\"当前视图会话\"是前端本地状态（plan §1 #17）：跨进程提交已有 `turn.on{session_id}` 承载，" +
				"本格解析出 session_id 的动作留在前端",
		},
		{
			Iface:       (*port.Prompts)(nil),
			Name:        "Prompts",
			Area:        "local",
			Owner:       "application/prompt（PromptStack）",
			Unit:        "—",
			PortMethods: 1,
			State:       RestFaceEdge,
			Grade:       "portNeverBound",
			Planned:     []string{"prompt.layers"},
			Debt: "私有指令前缀不得下发给任何其它设备（plan §1 #20）；层内容也不进快照，" +
				"轨迹视图单独拉取",
		},
		{
			Iface:       (*port.PerfReader)(nil),
			Name:        "PerfReader",
			Area:        "local",
			Owner:       "application/observability（PerfApplication）",
			Unit:        "—",
			PortMethods: 1,
			State:       RestFaceEdge,
			Grade:       "portNeverBound",
			Planned:     []string{"perf.stats"},
			Debt:        "本机进程指标（plan §1 #21）：别的设备该读它自己那台；此读数无内容指标，进不了会话快照",
		},
		{
			Iface:       (*port.Subagents)(nil),
			Name:        "Subagents",
			Area:        "subagent",
			Owner:       "application/execution（SubagentApplication）",
			Unit:        "subagentunit",
			PortMethods: 1,
			State:       RestFaceOnline,
			Grade:       "portWired",
			Online:      []string{"execution.subagent_list"},
			Debt: "面板的\"进度\"不是第二条驱动方法：`host.subsession.progress`（host→board）把 " +
				"state/seq 维护进同一份索引投影，所以列表与详情是同一份读数；详情读面已在 v25 过界" +
				"（`execution.subagent_detail`，见下一格 SubagentInspector 的 Live 子集），" +
				"SubagentInspector 读的是本进程清理面，两者不许合并",
		},
		{
			Iface:       (*port.SubagentInspector)(nil),
			Name:        "SubagentInspector",
			Area:        "subagent",
			Owner:       "application/execution（SubagentApplication）",
			Unit:        "subagentunit",
			PortMethods: 2,
			State:       RestFaceEdge,
			Grade:       "portNeverBound",
			Live:        []string{"execution.subagent_detail"},
			LiveIface:   (*port.SubagentDetailReader)(nil),
			Planned:     []string{"execution.subagent_clear"},
			Debt: "v25 起详情读已过界（窄面 SubagentDetailReader，Live 子集口径；数据 owner = " +
				"sessiond 应用层 subagentview.Coordinator，判据零复制）。本格剩下的 ClearTree 是" +
				"写面、有副作用且无回执——清了多少条在界面上不可见，这是本格唯一的已知欠账；" +
				"板上没有 execution.subagent_clear，split 形态下显式不接线",
		},
		{
			Iface:       (*port.GoalActions)(nil),
			Name:        "GoalActions",
			Area:        "goal",
			Owner:       "application/goal（Application）",
			Unit:        "goalroute",
			PortMethods: 2,
			State:       RestFaceOnline,
			Grade:       "portWired",
			Online:      []string{"goal.pause", "goal.continue"},
			Debt: "只搬 **pull 通道**（写位 → 下一次轮边界读位）：按 ⏸ 不打断用户正在跑的回合、" +
				"按 ⟳ 也不立即起一轮；push 通道的 PauseAndInterrupt/Resume 语义不同，不许混为一谈；" +
				"两个方法都不返回回执，可点性靠快照里每帧的 can_pause/can_continue",
		},
		{
			Iface:       (*port.ComposerMedia)(nil),
			Name:        "ComposerMedia",
			Area:        "media",
			Owner:       "backend/tool/io/media（SessionMedia，经 Runtime.ComposerMedia 注入）",
			Unit:        "mediaunit",
			PortMethods: 4,
			State:       RestFaceMonoOnly,
			Grade:       "portNextBatch",
			Live:        []string{"media.attach", "media.resolve", "media.read"},
			LiveIface:   (*port.MediaActions)(nil),
			Debt: "4 格 → 线上 3 条：`MediaFilePath` 不上线（把主机绝对路径下发到另一台设备没有意义，" +
				"渲染层要的是 `media.read` 的字节，路径不回渲染层）；手机端是主场景，" +
				"接线必须带大小上限与流式，不许 base64 一把梭",
		},
		{
			Iface:       (*port.SessionSSH)(nil),
			Name:        "SessionSSH",
			Area:        "ssh",
			Owner:       "application/session（SSHApplication）",
			Unit:        "sshunit",
			PortMethods: 3,
			State:       RestFaceOnline,
			Grade:       "portWired",
			Online:      []string{"ssh.user_spaces", "ssh.set"},
			Debt: "受限搬：凭证永不出主机（C9），线上只装白名单与选择结果（`protocol.SessionSSHInfo`）；" +
				"3 格 → 线上 2 条（State 归 user_spaces 读，SetAllowed/SetEnv 归 set 写）；" +
				"plan §1 #35 的\"方法\"列记 6 而代码是 3——以代码为准",
		},
	}
}
