package port

// subagent_inspect.go —— 子代理**详情与清理**面（owner：
// `application/execution.SubagentApplication`；板侧 unit：subagentunit）。
//
// 为什么它与 `subagent.go` 的 `Subagents` 是两个接口而不是一个：
//
//	Subagents.SubagentList(ctx, sessionID)  ← 线上方法 `execution.subagent_list`
//	                                          （板侧索引投影，跨设备可读）
//	SubagentInspector.Detail(nodeID)        ← **本进程**的子代理记录详情
//	SubagentInspector.ClearTree()           ← **本进程**的清理动作（有副作用）
//
// 两者的不变量不同：前者回答"这个会话名下有哪些子代理"（板的事实），后者回答
// "这一棵子代理树在本进程里记了什么、能不能清"。合成一个接口会强迫板去实现
// 清理（那是前端宿主的职责），也会强迫本地宿主去实现线上列表（它没有那份投影）。
// 这正是 D10 那句"契约没抽对"要禁止的合成；在这里表现为**两个概念两处声明**。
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

// —— 线上现状（wi-m4-rest-faces 记账，台账 = `driver/hubclient/rest_faces.go` 的
// `SubagentInspector` 一格）——
//
// 三处对照：端口在此（2 方法）；板侧无 handler、线上无方法，而且**不该有**——这两条读的
// 是**本进程**的子代理树记录与清理动作（D19），`test/driver_ports_grade_test.go` 的定性是
// `portNeverBound`（"本进程记录；线上 subagent_list 是板侧投影，两个概念不合并"）。
// 同 unit 里线上那一条是 `subagent.go` 的 `Subagents.SubagentList`，两者状态不同、不互相顶替。
//
// 已知欠账（写进台账给 W4 的人）：`ClearTree` 有副作用却没有回执——清了多少条在界面上不可见。
