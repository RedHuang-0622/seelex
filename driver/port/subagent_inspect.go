package port

// subagent_inspect.go —— 子代理**详情与清理**面（owner：
// `application/execution.SubagentApplication`；板侧 unit：subagentunit）。
//
// 为什么它与 `subagent.go` 的 `Subagents` 是两个接口而不是一个：
//
//	Subagents.SubagentList(ctx, sessionID)  ← 线上方法 `execution.subagent_list`
//	                                          （板侧索引投影，跨设备可读）
//	SubagentInspector.Detail(ctx, nodeID)   ← 详情读（v25 起由 split 装配转发到
//	                                          窄面 `SubagentDetailReader`，数据在
//	                                          归属宿主；本接口形状不带路由键）
//	SubagentInspector.ClearTree(ctx)        ← 本进程的清理动作（有副作用，不过界）
//
// 两者的不变量不同：前者回答"这个会话名下有哪些子代理"（板的事实），后者是 GUI
// 内部的详情/清理面（详情的数据 owner 在宿主侧、经窄面过界；清理是本进程写面）。
// 合成一个接口会强迫板去实现清理（那是前端宿主的职责），也会强迫本地宿主去实现
// 线上列表（它没有那份投影）。这正是 D10 那句"契约没抽对"要禁止的合成；在这里
// 表现为**两个概念两处声明**。
//
// 形状来源：`gui/dependencies.go` 的 `Subagents`（那个名字已被 `subagent.go` 的
// 线上读面占用，故此处按能力改名为 `SubagentInspector`；这是一次**改名**，
// 接口方法签名与方法集不变）。

import (
	"context"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// SubagentInspector 是子代理详情与清理面。
type SubagentInspector interface {
	Detail(ctx context.Context, nodeID string) (*protocol.SubagentDetail, error)
	ClearTree(ctx context.Context) error
}

// —— 线上现状（wi-m4-rest-faces 记账，v25 起详情读已过界）——
//
// `Detail` 的线上通道是 v25 新增的窄面 `SubagentDetailReader`
// （`subagent_detail.go`：execution.subagent_detail，板按 session_id 走 host.invoke
// 隧道到归属宿主；数据 owner = sessiond 应用层 subagentview.Coordinator，判据
// 零复制）。本接口**保持不动**：它是 GUI 内部的详情/清理面（Detail 由 split 装配
// 转发给窄面，ClearTree 仍走 unwired），mono 测试夹具也仍按这个形状注入。
// `ClearTree` 不过界：写面、有副作用且无回执（已知欠账，见台账）——
// `test/driver_ports_grade_test.go` 的定性是 `portNeverBound`（"清理是写面，
// 线上没有 execution.subagent_clear"）。同 unit 里线上两格是 `subagent.go` 的
// `Subagents.SubagentList`（列表）与 `subagent_detail.go` 的
// `SubagentDetailReader.SubagentDetail`（详情），与本接口不互相顶替。
//
// 已知欠账（写进台账）：`ClearTree` 有副作用却没有回执——清了多少条在界面上不可见。
