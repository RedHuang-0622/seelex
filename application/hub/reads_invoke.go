package hub

// reads_invoke.go —— 会话读面在 `host.invoke` 隧道上的**形状**（W4）。
//
// 为什么单独立一份：读面原来由板进程自己链 store 回答（`boot/hub_reads.go` 的
// storeSessionReads），读的执行体在板里；W4 之后执行体在 sessiond，板只做路由。
// 于是"参数长什么样""回执长什么样"成了跨进程事实，必须**只有一处声明**——
// 板侧（`application/hub/server/host_reads.go`）与宿主侧（`boot/sessiond_reads.go`）
// 都引用这里的类型；各写一份就是下一个字段漂移源（审美 §5.2-2）。
//
// 注意这**不是**新增协议方法（D22）：方法名 `session.snapshot` / `session.history`
// 是宿主侧注册表认领的 unit 方法名，只出现在 `host.invoke` 的 params.method 里，
// 协议方法表与 ProtoVersion 都不动。

// 宿主侧注册的两个单元读方法名（`host.invoke` 的 params.method 取值）。
//
// 与协议方法 `session.snapshot` / `session.history` 同名不是巧合：它们是同一条
// 语义在两个层次上的名字——线路上的方法名由契约方法表定，宿主侧注册表要认的
// 是同一件事，另起一个名字只会让人误以为这是两个能力。
const (
	// UnitMethodSessionSnapshot 读最新 limit 行（对应 SessionReads.Snapshot）。
	UnitMethodSessionSnapshot = "session.snapshot"
	// UnitMethodSessionHistory 读以 before_seq 为最后一行的一页（含接缝行）。
	UnitMethodSessionHistory = "session.history"
	// UnitMethodSessionInputIndex 读整会话的全量用户输入索引（含未加载早期轮次）。
	UnitMethodSessionInputIndex = "session.input_index"
	// UnitMethodSessionEvents reads durable transcript rows after a source seq.
	UnitMethodSessionEvents = "session.events"
	// UnitMethodSubagentDetail 读子代理/后台作业详情（v25 线上方法
	// execution.subagent_detail 的隧道名；宿主侧落点 = subagentview.Coordinator，
	// 参数/回执形状 = contracthub.SubagentDetailParams → protocol.SubagentDetail）。
	UnitMethodSubagentDetail = "execution.subagent_detail"
)

// SessionReadInvokeParams 是一次单元读方法的参数。
//
// 两种方法共用一份形状：`Snapshot` 不看 `BeforeSeq`（它的语义就是"最新一页"），
// 为它单列一个类型只会多一处"哪个字段被忽略"的口径。`Limit` 必须由调用方按
// `contracthub.NormalizeReadLimit` 收敛后传进来——窗口口径不在宿主侧。
type SessionReadInvokeParams struct {
	SessionID string `json:"session_id"`
	// BeforeSeq 只对 `session.history` 有意义（0 = 最新一页）。
	BeforeSeq uint64 `json:"before_seq,omitempty"`
	// AfterSeq is exclusive for session.events (0 starts at the first row).
	AfterSeq uint64   `json:"after_seq,omitempty"`
	Kinds    []string `json:"kinds,omitempty"`
	Limit    int      `json:"limit"`
}
