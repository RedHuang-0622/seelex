//go:build !im

package supervisorapp

import "fmt"

// product_frontends_default.go —— 非 im 产物的前端放行面（infra/tui 组合根按标签
// 构建：缺省产物只装 TUI）。im 产物（`-tags im`）的放行面见 product_frontends_im.go
// ——两份是**标签互斥的产物语义**（与 entry/ 的 splitWiredFrontends 同一取向：
// 「本产物缺什么」的口径只在各自标签文件里成立，不许合并）。
func productAllowsFrontend(frontend string) bool {
	return frontend == "tui"
}

// productFrontendRejection 是"本产物不包含该前端"的完整拒绝文案（D7：点名拿到
// 什么 + 能跑的那条命令/如实说明无产物）。文案语义由 tui_test.go 钉住。
func productFrontendRejection(frontend string) string {
	return "本产物只包含 TUI 前端（拿到 " + fmt.Sprintf("%q", frontend) + "）；GUI 请用 gui 产物" +
		"（-topology=split -frontend gui）；headless/backend 随 mono 产物退役" +
		"（2026-11-21）已无对应产物"
}
