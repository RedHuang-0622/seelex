//go:build gui

package gui

import "github.com/wailsapp/wails/v2/pkg/runtime"

// PickComposerFiles 打开原生多选文件对话框，返回所选文件的绝对路径。
//
// 为什么不用渲染层的 `<input type=file>`：WebView2 只给 File，微信/临时文件常读不到
// 字节；原生对话框给的是路径，前端拿到后与拖拽共用同一条链
// （InspectComposerPath → claim → AttachComposerPath，宿主当场读盘）。
//
// 过滤面与拖拽一致（图片 + 六种文档）；真正收不收仍由桥面判据决定，这里只是
// 对话框的默认筛选，用户仍可选"所有文件"，白名单外会拿到明确提示。
func (bridge *Bridge) PickComposerFiles() ([]string, error) {
	return runtime.OpenMultipleFilesDialog(bridge.requestContext(), runtime.OpenDialogOptions{
		Title: "选择附件",
		Filters: []runtime.FileFilter{{
			DisplayName: "图片与文档",
			Pattern:     "*.png;*.jpg;*.jpeg;*.webp;*.gif;*.bmp;*.xlsx;*.docx;*.pptx;*.pdf;*.csv;*.txt",
		}},
	})
}
