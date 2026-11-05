package port

// local.go —— **永不过界**的四格（plan §1 判定：Completion / Submitter / Prompts / PerfReader）。
//
// 它们仍然住在 `driver/port`，理由只有一个：**一个概念只有一处声明**。前端本地形态
// （mono）需要这四个面，跨进程形态不需要——把声明留在各前端包里会立刻长出第二份
// 同形接口（plan §6 的反模式：任何一个前端在自己的包内再声明一遍同形接口）。
//
// 不过界的理由逐条（plan §1 第 5/17/20/21 行）：
//
//	Completion  → 本地输入补全；split 使用快照里的权威候选目录本地过滤
//	Submitter   → "当前视图会话"是**前端本地状态**，解析留在前端
//	Prompts     → 私有指令前缀，不得下发给任何其它设备
//	PerfReader  → 本机进程指标；别的设备该读它自己那台
//
// 因此板侧不会有这四个 unit，协议里也不会出现对应方法——它们的存在不构成"漏搬"。
// split GUI 的 Completion 由 session.snapshot.runtime.input_suggestions 提供目录，
// 过滤仍在驱动本地完成；TUI 尚未接这份目录时会显式返回原因。
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）；`application.Suggestion` /
// `application.PromptLayer` 换回 `contract/dto` 的真身。
//
// D23：这四格**同样**带 `ctx` 作首参。它们不过界，所以 `ctx` 今天一定被丢弃——但
// "过不过界"是搬不搬的判据，不是"契约形状要不要统一"的判据：同一批端口里留四格异形，
// 下一个搬 `Suggestions` 上板的人还得先改形状。丢弃发生在 `boot` 的 mono 适配器
// 一行里，并写明理由。

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// Completion 是 composer 输入补全面（唯一 owner：`application/input` 的 Application）。
type Completion interface {
	// Suggestions 读三个补全目录（命令 / Skill / 插件）。目录是装配交进来的函数值，
	// 缺一个就是调用即 panic，所以它带 error（D21）：前端只需说"补全不可用"。
	Suggestions(ctx context.Context, value string) ([]dto.Suggestion, error)
}

// Submitter 把一条输入提交给当前视图会话（唯一 owner：`application/input` 的
// SubmissionApplication）。
type Submitter interface {
	Submit(ctx context.Context, text string) error
}

// Prompts 是 prompt 前缀层读数（唯一 owner：`application/prompt` 的
// PromptStack）。层内容不进快照（轨迹视图单独拉取，避免私有指令泄漏）。
type Prompts interface {
	// Layers 读的是 owner 已经备好的层列表（纯内存读，逐层切片），不返回
	// error（D21）；缺装配时 owner 给空列表，面板退场由装配表负责。
	Layers(ctx context.Context) []dto.PromptLayer
}

// PerfReader 是进程性能读数（唯一 owner：`application/observability` 的
// PerfApplication）：无内容指标，进不了会话快照。
type PerfReader interface {
	// PerfStats 在视图读锁内取快照并遍历工具结果引用，装配缺席时会在锁里 panic，
	// 所以它带 error（D21）：轮询失败显示"性能读数不可用"，不打崩界面。
	PerfStats(ctx context.Context) (protocol.PerfStats, error)
}

// —— 线上现状（wi-m4-rest-faces 记账，台账 = `driver/hubclient/rest_faces.go` 的四格）——
//
// 三处对照：端口在此（Completion / Submitter / Prompts / PerfReader，各 1 方法）；板侧
// **不该**有专属 handler、线上**不该有**专属方法。Completion 的候选目录搭会话快照
// 传输，不是补全 RPC；其余三格仍由前端本地状态/进程读数提供。
//
// 这与"mono 专有、待 W4"不是进度差别而是判据差别：这四格的数据分别是前端本地状态（Submitter）、
// 本地输入补全（Completion）、私有指令前缀（Prompts）、本机进程指标（PerfReader）——
// 搬上板等于把不该出门的东西发出去。所以它们**没有**"计划方法名"，台账里记的是
// "若有人误接线会用的名字"，判据钉的正是"这些名字在契约/板子/客户端三处都不存在"。
// `test/driver_ports_grade_test.go` 的 `portNeverBound` 描述“没有独立板侧方法”，
// 不等于“split 形态必须不可用”。
//
// D23 的 ctx：这四格同样带 ctx 作首参、今天一定被丢弃（丢弃点在 boot 的 mono 适配器一行里）
// ——过不过界是搬不搬的判据，不是契约形状要不要统一的判据。
