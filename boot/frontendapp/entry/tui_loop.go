//go:build tui

package entry

import (
	"fmt"

	"github.com/RedHuang-0622/seelex/tui"
	tea "github.com/charmbracelet/bubbletea"
)

// tui_loop.go 随 `split_frontend_tui.go` 走 `tui` 标签（M1 标签矩阵：tui 产物只装
// TUI；终端循环不属于 mono / gui 产物）。`StartTUI` 的身份逐字不变，只随文件换标签。

// StartTUI runs the terminal loop for an already assembled model.
func StartTUI(model tui.Model) error {
	program := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("TUI 错误: %w", err)
	}
	return nil
}
