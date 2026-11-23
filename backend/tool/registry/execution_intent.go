package registry

// execution_intent.go —— 审批卡的**计划执行面**（PlannedExecution）的生成与投递。
//
// 方案事实源：docs/2026-11-20-tool-sandbox-permission/plan.md「权限强化点 2」：
// 审批卡显示命令、读写根、网络策略、沙箱模式和风险；**用户批准的是完整组合**，
// 不是一句命令正文。
//
// 为什么是中间件：执行期才解析的要素（workdir、根）在权限判定时还不知道，而
// 审批卡开在权限判定里。计划面只带**两边都算得出来**的安全判据（档位/网络/
// 哈希，见 sandbox.PolicyHash 的取舍），随调用 ctx 送到审批桥（boot/sessiondapp
// 的 NewPermissionBridge 读它）；实际面由执行网关随回执上报。计划面≠实际面时，
// 审计里的 policy_hash 会让差异可见——两张卡说两套话的入口从此有锚可查。

import (
	"context"

	frameworktools "github.com/RedHuang-0622/Seele/tools"

	"github.com/RedHuang-0622/seelex/backend/limit/sandbox"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// asMetaMiddleware 把不吃簇属的普通中间件提升为 MetaMiddleware（忽略 meta）。
// （2026-11-20 从 registry_state.go 归位：中间件链装配助手与计划执行面中间件同域。）
func asMetaMiddleware(mw frameworktools.Middleware) frameworktools.MetaMiddleware {
	if mw == nil {
		return nil
	}
	return func(name string, _ frameworktools.ToolMeta, next frameworktools.ToolHandler) frameworktools.ToolHandler {
		return mw(name, next)
	}
}

// PlannedExecutionStage 是装配入口（NewRegistryState 用）：解析配置档位并构造
// 投递中间件。档位解析错误在这里 fail fast——拼写错误不允许被静默当成"没配"。
func PlannedExecutionStage(sandboxMode string) frameworktools.MetaMiddleware {
	mode, err := dto.SandboxModeFor(sandboxMode)
	if err != nil {
		panic("registry: sandboxMode 非法: " + err.Error())
	}
	return PlannedExecutionMiddleware(mode)
}

// PlannedExecutionMiddleware 是计划执行面的投递中间件：在权限判定**之前**把
// 本次调用的计划执行面写进 ctx（审批桥据此渲染卡片）。它不判定、不拦截——
// 判定权仍在权限门；这里只负责"人点头的对象长什么样"。
func PlannedExecutionMiddleware(mode dto.SandboxMode) frameworktools.MetaMiddleware {
	return func(name string, _ frameworktools.ToolMeta, next frameworktools.ToolHandler) frameworktools.ToolHandler {
		return frameworktools.HandlerFunc(func(ctx context.Context, argsJSON string) (string, error) {
			return next.Execute(WithPlannedExecution(ctx, planForTool(name, mode)), argsJSON)
		})
	}
}

// planForTool 按工具名解析计划执行面。provider 恒报 auto：选谁由 Manager 按档位
// 与平台裁决，计划阶段不下结论（探测是执行期的事，审批路径不为它付一次真命令）。
func planForTool(toolName string, mode dto.SandboxMode) PlannedExecution {
	class := classForTool(toolName)
	spec := sandbox.BuildSpec(sandbox.SpecParts{Mode: mode, Network: dto.NetworkAll})
	return PlannedExecution{
		Tool:  toolName,
		Class: class,
		Spec:  spec,
		Summary: dto.ExecutionSummary{
			Provider:      string(dto.SandboxProviderAuto),
			Isolation:     string(mode),
			NetworkPolicy: spec.Network,
			EnvScrubbed:   true,
			PolicyHash:    sandbox.PolicyHash(spec),
		},
		Mode: mode,
	}
}

// PlannedExecutionQuestionLine 把计划执行面折成审批卡上的一行给人读的摘要
// （Question 的追加段；判据唯一落点——桥不再自己拼一遍措辞）。
func PlannedExecutionQuestionLine(planned PlannedExecution) string {
	if planned.Class != dto.ExecutionClassProcess {
		return ""
	}
	line := "执行面：" + planned.Tool + "（进程）· 沙箱档位 " + string(planned.Summary.Isolation) +
		" · provider " + planned.Summary.Provider + " · 网络策略 " + string(planned.Summary.NetworkPolicy)
	if planned.Summary.Isolation != string(dto.SandboxStrict) {
		line += "（非 OS 级隔离：命令自身仍可访问越界文件与网络）"
	}
	if planned.Summary.PolicyHash != "" {
		line += " · policy_hash=" + planned.Summary.PolicyHash
	}
	return line
}
