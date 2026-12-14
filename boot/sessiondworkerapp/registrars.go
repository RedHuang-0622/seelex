// registrars.go —— 工程会话宿主（seelex-sessiond）的额外工具注册面。
//
// 这些工具只服务 WorkerAgent / 普通工程会话，Dot 纯管家进程不链接它们
// （e2e 的 TestDotClosureExcludesEngineeringToolPackages 在链接级钉住）。
// 2026-12-11 归位：实现从 infra/sessiond 搬到 boot/sessiondworkerapp，infra 只
// 解析/装配/Run（docs/arch/infra-binaries-and-entries.md §0/§2）。
package sessiondworkerapp

import (
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

// Registrars 返回工程会话宿主注入 sessiondapp.SessiondOptions.ExtraToolRegistrars 的
// 注册函数表。顺序即装配顺序（computer use → web_search → 定时任务 → Agent Profile），
// 与归位前 infra/sessiond/main.go 的字面顺序逐字一致；入口不再 import assemble。
func Registrars() []func(*assemble.Runtime, string, shared.RoleAssembly) {
	return []func(*assemble.Runtime, string, shared.RoleAssembly){
		registerComputerTools,
		registerBrowserTools,
		registerWebSearchTool,
		registerScheduledTaskTools,
		registerAgentProfileTools,
	}
}
