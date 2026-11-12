package port

// subagent_detail.go —— 子代理/后台作业**详情读**的线上窄面（v25 过界面）。
//
// 为什么它与 `subagent_inspect.go` 的 `SubagentInspector` 是两个接口而不是改后者：
//
//	SubagentInspector.Detail(ctx, nodeID)        ← mono 形态的进程内读法（无路由键）
//	SubagentInspector.ClearTree(ctx)             ← 本进程清理动作（有副作用）
//	SubagentDetailReader.SubagentDetail(ctx, sessionID, nodeID) ← 线上方法
//	                                              execution.subagent_detail（v25）
//
// 两者的不变量不同：详情过界后**必须带隧道路由键**（板按 session_id 把请求转发到
// 归属 sessiond），而进程内读法没有这个参数——给 `SubagentInspector` 加参数等于
// 改 mono 语义，另立窄面才是"两个概念两处声明"（D10 那句"契约没抽对"要禁止的
// 合成，在这里同样表现为不合并）。数据 owner 不变：sessiond 应用层的
// `subagentview.Coordinator.SubagentDetail` 是唯一实现，本接口只过界不复制判据。
//
// 线上现状（v25 起三处对照齐全）：契约方法 `execution.subagent_detail`
// （`contract/hub`） / 板侧 handler `application/hub/server.handleExecutionSubagentDetail`
// （host.invoke 隧道，session.snapshot 同一条 W4 尺） / 本包实现
// `driver/hubclient.(*Client).SubagentDetail`。台账 = `driver/hubclient/rest_faces.go`
// 的 `SubagentInspector` 格（Live 子集口径）与 `test/driver_ports_grade_test.go` 的
// portLedger `SubagentDetailReader` 行（portWired）。
// `ClearTree` 仍不过界：写面、无回执，split 形态下显式报"未接线"。

import (
	"context"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// SubagentDetailReader 是子代理/后台作业详情的线上读窄面。
//
// sessionID 只做隧道路由（板 → 归属宿主），宿主判据不读它；nodeID 是宿主侧行身份
// （`async:<句柄>` / 子代理节点 id）。作业不在册时回执 `Async.Found=false`，
// 不是错误——弹窗如实显示"不在册"。
type SubagentDetailReader interface {
	SubagentDetail(ctx context.Context, sessionID, nodeID string) (*protocol.SubagentDetail, error)
}
