// Package launcher 是过渡薄启动器（D18）的**纯判定部分**：解析属于启动器自己的开关、
// 找出 dist/bin 里真正要跑的那个产物、按旧路径推断目标、打印用法。
//
// 为什么单独成包而不是留在 `infra/legacy-launcher`：`test/infra_imports_test.go` 的
// `TestInfraFilesStayThin` 规定 infra 下每个文件 ≤ 200 行——那条门禁的意图是
// "业务逻辑不许往 infra 长"，不是"你多写几行就换个文件放"。启动壳加上
// `--gui/--tui/--help` 显式选择之后越了线（207 行），正确处置是把这批**可判定的
// 纯逻辑**搬出来，`infra/` 只留进程装配（`main` + 三路标准流与退出码的转发）。
//
// 为什么不搬进 `boot/`：`boot` 这一层的依赖闭包会带进 `application/assembly`，
// 而启动壳每次调用都要先起一个进程——把 30MB 的依赖图塞进一个 2MB 的转发壳，
// 换来的只是"文件在哪个目录"，代价是启动变慢、产物变大。这个包只依赖标准库。
package launcher

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// ChoiceGUI / ChoiceTUI 是 `--gui` / `--tui` 选中的目标名（不含扩展名）。
	ChoiceGUI = "seelex_gui"
	ChoiceTUI = "seelex_tui"
	// rootSearchDepth 是从旧路径向上找 `dist/bin` 的最大层数（dist/dev 与
	// dist/seelex-gui-dev 都在两层，留余量）。
	rootSearchDepth = 8
)

// ParseFlags 剥掉**属于启动器自己**的开关，剩下的原样交给目标产物。
//
//	--gui   启动 GUI（dist/bin/seelex_gui）
//	--tui   启动 TUI（dist/bin/seelex_tui）
//	--help  打印启动器用法并退出（不启动任何产物）
//
// 规则：**后出现者胜**，同时给两个不算错误但只认最后一个；除这三个之外的一切
// 参数（包括未知的 `--xxx`）都原样透传，避免壳悄悄吞掉目标程序自己的 flag。
func ParseFlags(args []string) (choice string, rest []string, help bool) {
	for _, argument := range args {
		switch strings.ToLower(argument) {
		case "--gui":
			choice = ChoiceGUI
		case "--tui":
			choice = ChoiceTUI
		case "--help", "-h", "--launcher-help":
			return "", nil, true
		default:
			rest = append(rest, argument)
		}
	}
	return choice, rest, false
}

// ResolveTarget 返回 `dist/bin` 里真正要跑的那个产物。
//
// `name` 为空时按启动器自身路径推断（见 InferTargetName）——这样即便有人手工把
// 启动器复制到别处，也不会立刻变成一个"什么也不说、直接退出"的黑洞。
func ResolveTarget(self, name string) (string, error) {
	root, err := FindRepoRoot(filepath.Dir(self))
	if err != nil {
		return "", err
	}
	if name == "" {
		name = InferTargetName(self)
	}
	target := filepath.Join(root, "dist", "bin", name+ExeSuffix())
	if st, err := os.Stat(target); err != nil || st.IsDir() {
		return "", fmt.Errorf("转发目标不存在：%s（先跑 scripts/build-dev.sh 重建 dist/bin）", target)
	}
	return target, nil
}

// FindRepoRoot 从 dir 起向上找第一个含 `dist/bin` 的目录。
//
// 不写死"上两级"是因为 dist/bin 是产物分区的唯一真源：判据应当是"哪个目录底下有
// dist/bin"，而不是"我认为你现在在第几层"。
func FindRepoRoot(dir string) (string, error) {
	current := dir
	for i := 0; i < rootSearchDepth; i++ {
		if st, err := os.Stat(filepath.Join(current, "dist", "bin")); err == nil && st.IsDir() {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return "", fmt.Errorf("从 %s 向上找不到 dist/bin（启动器被移出仓库了？旧路径必须在 dist/ 分区内）", dir)
}

// InferTargetName 是 ldflags 缺席时的退路：按旧路径自己的名字猜新产物。
func InferTargetName(self string) string {
	base := strings.ToLower(filepath.Base(self))
	parent := strings.ToLower(filepath.Base(filepath.Dir(self)))
	if strings.Contains(base, "gui") || strings.Contains(parent, "gui") {
		return ChoiceGUI
	}
	return ChoiceTUI
}

// ExeSuffix 返回当前平台的可执行文件扩展名。
func ExeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// PrintUsage 打印启动器自己的用法。**不启动任何产物**，所以可以安全地在命令行里
// 自测（不会弹窗）。
func PrintUsage(w io.Writer, self string) {
	fmt.Fprintf(w, "Seelex 启动器（过渡壳）\n\n")
	fmt.Fprintf(w, "用法：%s [--gui|--tui] [目标程序的参数...]\n\n", filepath.Base(self))
	fmt.Fprintf(w, "  --gui   启动 GUI（dist/bin/seelex_gui）\n")
	fmt.Fprintf(w, "  --tui   启动 TUI（dist/bin/seelex_tui）\n")
	fmt.Fprintf(w, "  --help  显示本说明\n\n")
	fmt.Fprintf(w, "不带开关时按启动器的名字/所在目录推断目标。\n")
}
