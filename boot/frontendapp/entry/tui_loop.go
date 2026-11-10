//go:build !gui

package entry

import (
	"fmt"

	"github.com/RedHuang-0622/seelex/tui"
	tea "github.com/charmbracelet/bubbletea"
)

// StartTUI runs the terminal loop for an already assembled model.
func StartTUI(model tui.Model) error {
	program := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("TUI 错误: %w", err)
	}
	return nil
}
