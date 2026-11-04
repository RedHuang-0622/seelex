package supervisorapp

import (
	"context"

	"github.com/RedHuang-0622/seelex/infra/supervisor"
)

// supervisor_ports.go —— **驱动侧适配器：只发命令**。
//
// 这里不许出现编排：没有一个 if、没有一个循环，也不决定"发哪条动作"。
// 理由不是洁癖，是**边界唯一性**（主文档 §5.2 第 2 条）：驱动侧一旦能表达
// "先 A 后 B、A 失败就直接退"，级联顺序就有了两份事实，而两份里先被改的那份
// 永远是注释。所以顺序、重试、回退全部只在 `infra/supervisor` 一处。
//
// `test/supervisor_driver_side_test.go` 反向钉住这条：本文件每个函数体里的
// 控制流语句数必须是 0，且编排面声明的每条动作都必须在传输面有映射（不许漏一条、
// 也不许在驱动侧自己造一条）。
//
// 三个动词就是全部权限：Ready 问板子在不在、Send 把一条动作送出去、Presence 读回执。
type supervisorDriver struct {
	// opts 是一条动作的连接参数（pipe / state_dir / driver id / 超时）。
	opts hostConnOptions
	// ready 是"板子能不能对话"的判据（复用兼容矩阵：探得通才算在）。
	ready func(ctx context.Context) error
}

// Ready 转发一次"板子还在不在"。
func (d supervisorDriver) Ready(ctx context.Context) error { return d.ready(ctx) }

// Send 把一条动作原样送去翻译（发什么、什么时候发，由编排面决定）。
func (d supervisorDriver) Send(ctx context.Context, order supervisor.Order) error {
	return supervisorSend(ctx, d.opts, order)
}

// Presence 读一次承载回执（板上这个会话由谁承载）。
func (d supervisorDriver) Presence(ctx context.Context, sessionID string) (supervisor.Presence, bool, error) {
	return supervisorPresence(ctx, d.opts, sessionID)
}

var _ supervisor.Driver = supervisorDriver{}
