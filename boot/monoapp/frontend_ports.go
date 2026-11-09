package monoapp

// frontend_ports.go 是后端诊断台的装配表：一行一个端口，右值是拥有该用例的
// 组件指针。
//
// 绑定语句本身就是编译期结构断言（左端字段类型是 consumer 接口、右端是具体 owner
// 指针），因此这里不写适配器，也不再需要 `_ console.X = (*owner)(nil)` 一行。
// 每一行右值都是拥有该用例的 owner；不存在中间转发层或运行时能力探测。
//
// headless 控制面的装配表已随 2026-11-08 mono 前端形态退役删除（headless 只走
// split 驱动面，`boot/frontendapp*` 与 `entry/`）。

import (
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	"github.com/RedHuang-0622/seelex/console"
)

func consoleDependencies(components componentgraph.Components) console.Dependencies {
	return console.Dependencies{
		Submission: components.Conversation.Submission,
		Turn:       components.Runtime.Lifecycle,
		Events:     components.Session.View,
	}
}
