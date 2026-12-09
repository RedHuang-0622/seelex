//go:build !gui

package gui

import "errors"

// PickComposerFiles stub：非 GUI 构建没有原生文件对话框。
func (bridge *Bridge) PickComposerFiles() ([]string, error) {
	return nil, errors.New("文件选择仅支持桌面 GUI 模式")
}
