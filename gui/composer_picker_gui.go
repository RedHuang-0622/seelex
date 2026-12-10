//go:build gui

package gui

import "github.com/wailsapp/wails/v2/pkg/runtime"

// PickComposerFiles 打开原生多选文件对话框，返回所选文件的绝对路径。
//
// 为什么不用渲染层的 `<input type=file>`：WebView2 只给 File，微信/临时文件常读不到
// 字节；原生对话框给的是路径，前端拿到后与拖拽共用同一条链
// （InspectComposerPath → claim → AttachComposerPath，宿主当场读盘）。
//
// 过滤面是**所有文件**（2026-12-11 口径）：把 md、代码文件挡在对话框外，等于让
// 用户根本选不到自己要传的文件。默认筛选项不再按扩展名收窄；真正收不收仍由
// 大小线（软线 32 MiB 提示 / 硬线 100 MiB 拒绝）决定，与扩展名无关。
func (bridge *Bridge) PickComposerFiles() ([]string, error) {
	return runtime.OpenMultipleFilesDialog(bridge.requestContext(), runtime.OpenDialogOptions{
		Title: "选择附件",
		Filters: []runtime.FileFilter{{
			DisplayName: "所有文件",
			Pattern:     "*.*",
		}},
	})
}
