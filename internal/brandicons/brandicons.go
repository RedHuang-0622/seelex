// Package brandicons 拥有**运行期**品牌图标资源（B 类）：托盘图标的外置目录解析、
// 完整性校验与内置兜底。
//
// 为什么单独成一个包：仓库里有**两处**托盘（GUI 自带托盘 gui/tray_systray.go 与
// hub 常驻托盘 boot/hubapp/tray.go），"图标从哪来、找不到怎么办"是同一个判据，
// 只许有一份实现（AGENTS.md §8.3）。两处都吃第三方
// github.com/energye/systray/icon 的内嵌字节时，运行期谁也换不掉托盘图标。
//
// 为什么在 internal/brandicons 而不是 gui/icons 或 internal/startup：
//  1. hub 的闭包门禁（test/runtime_topology_baseline_test.go 的
//     TestHubHasNoFrontendOrEngineDependencies 与 hubForbiddenDeps）禁止 infra/hub
//     依赖任何 `gui/*` 包——放进 gui/icons 会让 hub 门禁直接红；
//  2. gui 的生产闭包被 TestGUIClosureIsContractOnly 钉在
//     contract/* + driver/{boardview,port} + gui + gui/terminal，import
//     internal/startup 会把 backend/engine/plugin、store/root、kernel/prompt/assets
//     拖进 GUI 产物；本包是零依赖叶子，因此登记进允许集是安全的；
//  3. 内置兜底必须 //go:embed 一份 .ico，而 go:embed 不能跨目录引用
//     gui/icons/seelex.ico（那是 A 类链的资产，位置不动）。因此本目录放一份
//     **由 scripts/make-icon.sh 生成的副本**，并由
//     TestEmbeddedFallbackIsTheRepositoryIcon 钉成与 gui/icons/seelex.ico 逐字节相同
//     ——生成物副本 + 字节同一性门禁，不是第二份实现。
//
// 本包只 import 标准库。
//
// A 类（exe 自身图标）不在这里：Windows 只能在链接期经 .rc/.syso 注入，
// 换法是改 gui/icons/seelex-logo.png 后跑 scripts/make-icon.sh。
package brandicons

import (
	"bytes"
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// embedded 是内置兜底：gui/icons/seelex.ico 的生成副本（scripts/make-icon.sh 写出）。
//
//go:embed seelex.ico
var embedded embed.FS

const (
	// EnvDir 是外置图标根的环境变量（责任链第二 rung）。
	EnvDir = "SEELEX_ICON_DIR"
	// DirName 是 exe 同目录 / 上级目录下的图标目录名（第三、四 rung）。
	DirName = "icons"
	// TrayICO / TrayPNG 是外置托盘图标的文件名：同一根内 .ico 优先，其次 .png。
	TrayICO = "tray.ico"
	TrayPNG = "tray.png"
)

// RootChain 返回运行期图标根的候选（按优先级）：
//
//  1. explicit            宿主显式注入的目录（gui.Options.IconRoot）
//  2. $SEELEX_ICON_DIR    环境变量（容器/CI/多份发行包并存时的注入点）
//  3. <exe>/icons         交付树自带（发行包：二进制旁边放一个文件就换图标）
//  4. <exe>/../icons      交付树上一级（stage 布局：exe 落在子目录里）
//  5. 内置兜底            链上全不可用时用内嵌图标（见 ResolveTray）
//
// 刻意**不查 CWD**：CWD 可能是用户的项目目录，图标不是项目资源。
// 刻意**不去重**：本链的产物是"第一个可用文件"，链上重复项对结果无影响；
// 插件根链（startup.PluginRootChain）去重是因为它要按根计数出读数，判据不同故不并。
func RootChain(explicit, env, exePath string) []string {
	roots := make([]string, 0, 4)
	if root := strings.TrimSpace(explicit); root != "" {
		roots = append(roots, root)
	}
	if root := strings.TrimSpace(env); root != "" {
		roots = append(roots, root)
	}
	if exe := strings.TrimSpace(exePath); exe != "" {
		dir := filepath.Dir(exe)
		roots = append(roots, filepath.Join(dir, DirName), filepath.Join(dir, "..", DirName))
	}
	return roots
}

// Roots 用真实环境（宿主显式值 / $SEELEX_ICON_DIR / 可执行文件位置）解析责任链。
func Roots(explicit string) []string {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return RootChain(explicit, os.Getenv(EnvDir), exe)
}

// Tray 是一次托盘图标解析的结果。
type Tray struct {
	// Data 是交给 systray.SetIcon 的字节：永不为空（兜底失败只可能是构建被破坏）。
	Data []byte
	// Source 说明字节从哪来："external:<路径>" 或 "embedded"。
	Source string
	// Degraded 为真表示外置未命中或不可用，本次用的是内置兜底。
	Degraded bool
	// Reason 是降级原因（未降级时为空）。
	Reason string
}

// ResolveTray 解析托盘图标：**任何分支都返回可用字节**，因为托盘起不来会把
// "关窗=隐藏"变成"关不掉也退不出"。
//
// 降级与出声口径（与插件树缺件口径一致，不静默）：
//   - 显式/环境变量指定的根不存在或不是目录 → 记一条并继续往下一 rung 找；
//   - 文件存在但不是 ICO/PNG 容器（损坏） → 记一条并继续；
//   - 链上全不可用 → 用内嵌图标，Degraded=true，并写一行终端日志。
func ResolveTray(explicit string) Tray {
	roots := Roots(explicit)
	env := strings.TrimSpace(os.Getenv(EnvDir))
	want := strings.TrimSpace(explicit)

	notes := make([]string, 0, 4)
	for _, root := range roots {
		configured := root == want || root == env
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			if configured {
				notes = append(notes, fmt.Sprintf("指定的图标根不可用：%s", root))
			}
			continue
		}
		for _, name := range []string{TrayICO, TrayPNG} {
			path := filepath.Join(root, name)
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			if !isIconBytes(data) {
				notes = append(notes, fmt.Sprintf("图标文件损坏（不是 ICO/PNG 容器）：%s", path))
				continue
			}
			if len(notes) > 0 {
				log.Printf("icon: %s；仍采用外置图标 %s", strings.Join(notes, "；"), path)
			} else {
				log.Printf("icon: 托盘图标取自外置文件 %s", path)
			}
			return Tray{Data: data, Source: "external:" + path}
		}
	}

	reason := "责任链上没有可用的外置图标"
	if len(notes) > 0 {
		reason = strings.Join(notes, "；")
	}
	log.Printf("icon: %s（试过 %d 个根）；使用内置图标 internal/brandicons/seelex.ico", reason, len(roots))

	data, err := embedded.ReadFile("seelex.ico")
	if err != nil {
		log.Printf("icon: 内置图标读取失败（构建产物被破坏）：%v", err)
		return Tray{Source: "embedded", Degraded: true, Reason: reason + "；内置图标读取失败"}
	}
	return Tray{Data: data, Source: "embedded", Degraded: true, Reason: reason}
}

// isIconBytes 校验图标容器头：只认 ICO 与 PNG，其余一律按损坏处理。
func isIconBytes(data []byte) bool {
	if len(data) >= 4 && data[0] == 0x00 && data[1] == 0x00 && data[2] == 0x01 && data[3] == 0x00 {
		return true
	}
	return bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
}
