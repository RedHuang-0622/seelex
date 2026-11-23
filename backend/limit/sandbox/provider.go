package sandbox

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// provider.go —— 沙箱 provider 与执行体生命周期的域内形状。
//
// 消费方端口（SandboxRunner / SandboxProcess）由 backend/tool/registry 自己声明
// （端口由消费者定义，见 AGENTS.md §10.2 第 3 条）；本包的 Provider / Instance 是
// **实现侧**的形状，二者结构满足、不互 import。装配在组合根（backend/engine/assemble）
// 完成：构造 Manager、注入 Deps.Sandbox，并放编译期断言钉住"结构满足端口"。

// Instance 是一次沙箱执行体：provider 启动进程后返回，调用方通过它等终态、
// 终止、释放。生命周期纪律：
//   - Wait 应恰好返回一次（正常退出 / 超时 / 取消三条路都必须收敛）；
//   - Stop 只请求终止（Job / 进程组），不等待收尾；
//   - Close 是唯一确定的回收点（Windows 上 KILL_ON_JOB_CLOSE 生效，带走漏网进程）。
type Instance interface {
	// Wait 等执行体终态。超时/取消由 provider 内部判（Start 收到的 ctx），
	// 返回值给出合成后的终态而不是裸 error。
	Wait() (dto.SandboxExit, error)
	// Stop 终止整棵执行树（Job Object / 进程组）。返回错误 = 没能确认终止，
	// 调用方不得谎报已杀。
	Stop() error
	// Close 释放 provider 持有的系统资源。收尾必做：不关就是每个执行体漏一个 Job。
	Close()
	// Degraded 报告隔离/终止能力是否退化（如 Job 建不出来，终止只及直接子进程）。
	// true 时调用方不得主张"已隔离/整树已终止"。
	Degraded() bool
}

// Provider 是一个沙箱后端：探测能力、按 Spec 启动命令。实现必须并发安全
// （一个 Manager 上的 provider 被并行会话共享）。
type Provider interface {
	// Name 是 provider 的稳定名（词表在 dto.SandboxProviderName）。
	Name() dto.SandboxProviderName
	// Probe 报告该 provider 在当前平台/环境下**实际能实施**的能力。返回错误 =
	// provider 当前不可用（环境缺失、权限不足）；不撒谎、不降级——Manager 据此
	// 做选择与 fail closed。
	Probe(ctx context.Context, spec dto.SandboxSpec) (dto.SandboxCapabilities, error)
	// Start 按 Spec 启动一条命令。spec.Mode=strict 时 Manager 已先做过能力裁决；
	// provider 自己仍需守住"能力不够就拒绝"的最后一条线。
	Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, error)
}
