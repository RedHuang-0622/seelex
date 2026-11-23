//go:build im

package supervisorapp

import "fmt"

// product_frontends_im.go —— im 产物的前端放行面（`-tags im` 构建的 seelex_im /
// seelex.exe：只装 im 驱动）。缺省产物的放行面见 product_frontends_default.go
// ——两份是**标签互斥的产物语义**（每产物只含自己的前端；拒绝文案在本产物里
// 才成立，不许合并）。
func productAllowsFrontend(frontend string) bool {
	return frontend == "im"
}

// productFrontendRejection 是 im 产物的完整拒绝文案。
func productFrontendRejection(frontend string) string {
	return "im 产物只包含 im 驱动（拿到 " + fmt.Sprintf("%q", frontend) + "）；" +
		"缺省产物只包含 TUI（seelex.exe / seelex_tui.exe，-tags tui）"
}
