// Command legacy-launcher 是实施规格 D18 的**过渡薄启动器**（两个版本周期后删除）。
//
// 背景：产物真身统一到 dist/bin/ 之后（D6），旧路径按"同一份字节复制"过渡了一轮：
//
//	dist/dev/seelex.exe                 -> dist/bin/seelex_tui.exe
//	dist/seelex-gui-dev/seelex-gui.exe  -> dist/bin/seelex_gui.exe
//
// 复制出来的是一份**看着完全合法的旧二进制**：它能跑、版本号也一样，于是没人会
// 发现自己还在打旧路径。所以旧路径改成一个转发壳：打印一行迁移提示，再把 argv /
// 环境 / 工作目录 / 退出码原样交给 dist/bin 里的新产物——**功能不降级**，但每次
// 调用都在提醒"该换路径了"。
//
// 本文件只留**进程装配**（读自身路径 → 转发 → 交退出码）；一切可判定的纯逻辑
// （开关解析、目标解析、推断、用法）在 `internal/launcher`。分家的理由写在那个包的
// 文档注释里：`test/infra_imports_test.go` 规定 infra 每个文件 ≤ 200 行，那条门禁
// 的意图是"业务逻辑不许往 infra 长"，而不是"换个文件放就没事"。
//
// 转发目标由 scripts/build-dev.sh 用 ldflags 注入（同一份源码建两次）：
//
//	-X main.targetName=seelex_tui   -> dist/dev/seelex.exe
//	-X main.targetName=seelex_gui   -> dist/seelex-gui-dev/seelex-gui.exe
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/RedHuang-0622/seelex/internal/launcher"
)

const (
	// exitNoTarget：找不到 dist/bin 里的新产物。必须非 0——旧路径"看起来跑起来了
	// 但什么也没干"是最坏的失败形态。
	exitNoTarget = 3
	// exitNotExec：目标存在但起不来（权限/被杀/句柄）。
	exitNotExec = 126
)

// targetName 是转发目标（不含 .exe）。构建脚本注入；空值 = 按路径推断。
var targetName = ""

func main() {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[seelex-legacy] 无法确定启动器路径：%v\n", err)
		os.Exit(exitNoTarget)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}

	choice, rest, help := launcher.ParseFlags(os.Args[1:])
	if help {
		launcher.PrintUsage(os.Stdout, self)
		os.Exit(0)
	}

	// 显式开关优先于 ldflags，ldflags 又优先于按文件名推断。
	if choice != "" {
		targetName = choice
	}

	target, err := launcher.ResolveTarget(self, targetName)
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

// forward 起新产物并**原样**转交三路标准流与退出码。
//
// Windows 上没有"替换自身进程"的 exec，所以这里只能起子进程再等；但界面/终端仍然
// 对着同一个控制台与同一份输出管道，用户视角与直接调用新产物一致。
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
