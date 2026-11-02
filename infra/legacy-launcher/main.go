// Command legacy-launcher 是实施规格 D18 的**过渡薄启动器**（两个版本周期后删除）。
//
// 背景：产物真身统一到 dist/bin/ 之后（D6），旧路径按"同一份字节复制"过渡了
// 一轮：
//
//	dist/dev/seelex.exe                 -> dist/bin/seelex_tui.exe
//	dist/seelex-gui-dev/seelex-gui.exe  -> dist/bin/seelex_gui.exe
//
// 复制出来的是一份**看着完全合法的旧二进制**：它能跑、版本号也一样，于是没人
// 会发现自己还在打旧路径；等到过渡期结束删掉复制逻辑，那些调用点才一起爆掉。
// 所以旧路径改成一个转发壳：打印一行迁移提示，再把 argv / 环境 / 工作目录 /
// 退出码原样交给 dist/bin 里的新产物——**功能不降级**，但每次调用都在提醒
// "该换路径了"，而且"壳"没有任何业务逻辑可漂移。
//
// 转发目标由 scripts/build-dev.sh 用 ldflags 注入（同一份源码建两次）：
//
//	-X main.targetName=seelex_tui   -> dist/dev/seelex.exe
//	-X main.targetName=seelex_gui   -> dist/seelex-gui-dev/seelex-gui.exe
//
// 留空时按自身路径推断（见 inferTargetName），这样即便有人手工把启动器复制到
// 别处，也不会立刻变成一个"什么也不说、直接退出"的黑洞。
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// exitNoTarget：找不到 dist/bin 里的新产物。必须非 0——旧路径"看起来跑起来了
	// 但什么也没干"是最坏的失败形态。
	exitNoTarget = 3
	// exitNotExec：目标存在但起不来（权限/被杀/句柄）。
	exitNotExec = 126
	// rootSearchDepth：从旧路径向上找 dist/bin 的最大层数（dist/dev 与
	// dist/seelex-gui-dev 都在两层，留余量）。
	rootSearchDepth = 8
)

// targetName 是转发目标（不含 .exe）。构建脚本注入；空值 = 按路径推断。
var targetName = ""

const (
	// exitUsage：启动器自己的开关用错了（例如 --gui 与 --tui 同时给）。
	exitUsage = 2
	choiceGUI = "seelex_gui"
	choiceTUI = "seelex_tui"
)

// parseLauncherFlags 剥掉**属于启动器自己**的开关，剩下的原样交给目标产物。
//
// 存在的理由：壳现在只按文件名推断目标（名字/目录含 "gui" 就起 GUI）。这在
// guidev 里够用，但它把"启动哪一个"变成了文件名的事——想从同一个入口起 TUI
// 或者起 GUI，就得复制一份并改名。所以给出显式选择：
//
//	--gui   启动 GUI（dist/bin/seelex_gui）
//	--tui   启动 TUI（dist/bin/seelex_tui）
//	--help  打印启动器用法并退出（不启动任何产物）
//
// 规则：**后出现者胜**，同时给两个不算错误但只认最后一个；除这三个之外的一切
// 参数（包括未知的 --xxx）都原样透传，避免壳悄悄吞掉目标程序自己的 flag。
func parseLauncherFlags(args []string) (choice string, rest []string, help bool) {
	for _, a := range args {
		switch strings.ToLower(a) {
		case "--gui":
			choice = choiceGUI
		case "--tui":
			choice = choiceTUI
		case "--help", "-h", "--launcher-help":
			return "", nil, true
		default:
			rest = append(rest, a)
		}
	}
	return choice, rest, false
}

func main() {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[seelex-legacy] 无法确定启动器路径：%v\n", err)
		os.Exit(exitNoTarget)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}

	choice, rest, help := parseLauncherFlags(os.Args[1:])
	if help {
		printLauncherUsage(os.Stdout, self)
		os.Exit(0)
	}

	// 显式开关优先于 ldflags，ldflags 又优先于按文件名推断。
	if choice != "" {
		targetName = choice
	}

	target, err := resolveTarget(self, targetName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[seelex-legacy] %v\n", err)
		os.Exit(exitNoTarget)
	}

	notice, release := noticeWriter()
	fmt.Fprintf(notice, "[seelex-legacy] 旧路径已迁移：%s → %s\n", self, target)
	fmt.Fprintf(notice, "[seelex-legacy] 本次只做转发（参数/环境/工作目录/退出码原样传递）；"+
		"请直接改用新路径，旧路径保留两个版本周期后删除。\n")
	release()

	os.Exit(forward(target, rest, os.Stdin, os.Stdout, os.Stderr))
}

// printLauncherUsage 打印启动器自己的用法。**不启动任何产物**，所以可以安全地
// 在命令行里自测（不会弹窗）。
func printLauncherUsage(w io.Writer, self string) {
	fmt.Fprintf(w, "Seelex 启动器（过渡壳）\n\n")
	fmt.Fprintf(w, "用法：%s [--gui|--tui] [目标程序的参数...]\n\n", filepath.Base(self))
	fmt.Fprintf(w, "  --gui   启动 GUI（dist/bin/seelex_gui）\n")
	fmt.Fprintf(w, "  --tui   启动 TUI（dist/bin/seelex_tui）\n")
	fmt.Fprintf(w, "  --help  显示本说明\n\n")
	fmt.Fprintf(w, "不带开关时按启动器的名字/所在目录推断目标。\n")
}

// resolveTarget 返回 dist/bin 里真正要跑的那个产物。
func resolveTarget(self, name string) (string, error) {
	root, err := findRepoRoot(filepath.Dir(self))
	if err != nil {
		return "", err
	}
	if name == "" {
		name = inferTargetName(self)
	}
	target := filepath.Join(root, "dist", "bin", name+exeSuffix())
	if st, err := os.Stat(target); err != nil || st.IsDir() {
		return "", fmt.Errorf("转发目标不存在：%s（先跑 scripts/build-dev.sh 重建 dist/bin）", target)
	}
	return target, nil
}

// findRepoRoot 从 dir 起向上找第一个含 dist/bin 的目录。
//
// 不写死"上两级"是因为 dist/bin 是产物分区的唯一真源（build-layout.ps1 的 P0）：
// 判据应当是"哪个目录底下有 dist/bin"，而不是"我认为你现在在第几层"。
func findRepoRoot(dir string) (string, error) {
	d := dir
	for i := 0; i < rootSearchDepth; i++ {
		if st, err := os.Stat(filepath.Join(d, "dist", "bin")); err == nil && st.IsDir() {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return "", fmt.Errorf("从 %s 向上找不到 dist/bin（启动器被移出仓库了？旧路径必须在 dist/ 分区内）", dir)
}

// inferTargetName 是 ldflags 缺席时的退路：按旧路径自己的名字猜新产物。
func inferTargetName(self string) string {
	base := strings.ToLower(filepath.Base(self))
	parent := strings.ToLower(filepath.Base(filepath.Dir(self)))
	if strings.Contains(base, "gui") || strings.Contains(parent, "gui") {
		return "seelex_gui"
	}
	return "seelex_tui"
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// forward 起新产物并**原样**转交三路标准流与退出码。
//
// Windows 上没有"替换自身进程"的 exec，所以这里只能起子进程再等；但界面/终端
// 仍然对着同一个控制台与同一份输出管道，用户视角与直接调用新产物一致。
func forward(target string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.Command(target, args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = os.Environ() // 显式继承：让"转发"这件事在读代码时就可核对

	err := cmd.Run()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
		return exitNotExec
	}
	fmt.Fprintf(stderr, "[seelex-legacy] 转发失败：%v\n", err)
	return exitNotExec
}
