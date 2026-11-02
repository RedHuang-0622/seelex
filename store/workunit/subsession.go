package workunit

// subsession.go — 子进程身份那一格（阶段 4「结果返回」的落盘形状）。
//
// 为什么单独一份而不是复用线上的 `contract/hub.SubsessionIdentity`：**落盘形状与协议形状
// 各自演进**。线上载荷跟着板子的兼容窗口走（加字段不能破老板子），数据文件跟着恢复/排查
// 的需要走；把两者绑成一份，改协议就得动已经躺在盘上的历史记录。形状看着像，取舍不同格。
//
// 与 `Record.Unit`（`UnitRecord`）**同词不同格**，不要合并：
//   - `Unit.Kind` 说"这一类单元怎么装配"（plugins / system prompt / 角色装配面）；
//   - `Subsession.Kind` 说"这个进程是谁"（一个真实存在的操作系统进程的身份）。
//
// 全部字段 `omitempty`，据此 `SchemaVersion` 保持 1（`record.go`）：老记录读回是 nil，
// 新记录多出的键对老读侧是"未知字段照旧忽略"，不需要任何读侧分支。

// SubsessionStamp 是子进程身份（谁把这条记录写下来的）与它那件活的标识。
//
// 谁填、何时填：由**子进程自己**在开跑前填写（`PID`/`Role`/`Kind`/`ParentUPID`/`WorkItemID`），
// 收口时补 `ExitCode`；父进程只在"子崩在写记录之前"时补写最小终态，不伪造身份。
//
// `Kind` 的词表沿用 `backend/workunit.Kind`（subagent / teammate）；本包只存 wire 串，
// 不 import 上层包（依赖方向见 `README.md`：本包只认识标准库、`store/root` 与路径端口），
// 词表的唯一事实源留在那一处，两边靠同一个字符串对齐。
type SubsessionStamp struct {
	PID        int    `json:"pid,omitempty"`          // 子进程号（运行时的事实，重启后仅供排查）
	Role       string `json:"role,omitempty"`         // 角色名（teammate 的 `<role>-<itemID>` 前半；subagent 为空）
	Kind       string `json:"kind,omitempty"`         // subagent | teammate（backend/workunit.Kind 同词）
	ParentUPID string `json:"parent_upid,omitempty"`  // 父宿主完整 UPID（子 register 时的同一事实）
	WorkItemID string `json:"work_item_id,omitempty"` // 这件活是谁：编制身份，不与 `Record.NodeID`（计划节点身份）合并
	ExitCode   int    `json:"exit_code,omitempty"`    // 退出码：失败原因里唯一不能靠文本复现的一格
}

// 注意 `ExitCode` 的 0 缺席：`omitempty` 下成功（0）与未记（0）在盘上不可分辨。这是刻意的
// ——终态判据是 `Status` 已终态且 `EndedAt` 非零（见 `MarkTerminal` 的既有纪律，
// 以及 `docs/2026-11-09-subsession-dataflow/README.md` §2.4），退出码只用于"为什么失败"，
// 不作为是否收口的判据。要让 0 变成可分辨的事实，就得改判据，那不属于本格的事。
