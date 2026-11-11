package launcher

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

const (
	StartupGUI = "gui"
	StartupTUI = "tui"
)

// StartupSpec 是启动项 exe 唯一需要的进程装配数据。
type StartupSpec struct {
	Target string
	Dir    string
	Args   []string
}

// ResolveStartup 把 guidev 根目录下的启动项解析成同目录 bin/ 里的前端产物。
// split 参数放在用户参数之前，保证默认行为正确，同时仍允许用户显式覆盖。
func ResolveStartup(self, mode string, userArgs []string) (StartupSpec, error) {
	var targetName string
	switch mode {
	case StartupGUI:
		targetName = ChoiceGUI
	case StartupTUI:
		targetName = ChoiceTUI
	default:
		return StartupSpec{}, fmt.Errorf("未知启动模式：%s（只接受 gui 或 tui）", mode)
	}

	dir := filepath.Dir(self)
	target := filepath.Join(dir, "bin", targetName+ExeSuffix())
	st, err := os.Stat(target)
	if err != nil || !st.Mode().IsRegular() {
		return StartupSpec{}, fmt.Errorf("启动目标不存在：%s（先重建 guidev 的 bin/ 产物）", target)
	}
	args := append([]string{"-topology=split"}, userArgs...)
	return StartupSpec{Target: target, Dir: dir, Args: args}, nil
}

// Start 启动目标后立即释放进程句柄，让启动项 exe 本身退出，行为与原来的
// `start "" ...` 一致。它与 legacy-launcher 的 Forward 刻意不合并：后者必须
// 等待子进程并原样交回退出码，这里的启动项只负责发车。
func Start(spec StartupSpec, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.Command(spec.Target, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = os.Environ()
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
