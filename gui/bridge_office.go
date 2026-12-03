package gui

// bridge_office.go —— 「用 Office 打开」的宿主动作面。
//
// 分工（2026-12-03 裁决，Seelex 不做 office 预览/CRUD）：
//   - 前端只发**工作区相对路径**，不探测套件、不发绝对路径；
//   - 本文件负责找到插件根里的唯一打开脚本、起可见窗口；
//   - 套件优先级 / 能打开哪些扩展名 / 每种套件怎么起窗口，全部在
//     plugins/office/office.yaml + open/open_office.py 里——技能 `$open` 调的是
//     同一份脚本，这里不复制任何探测判据。
//
// 路径安全：先经既有受控读面（WorkspaceActions.FileContent，limit=1）确认该相对
// 路径在当前工作区内可读且不是目录/忽略项/敏感名（workspace 层是这条判据的 owner），
// 再把 **项目根 + 相对路径** 交给脚本；脚本自己再做一次真实路径围栏（agent 直接
// 调用脚本时没有本文件这道门）。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// officeOpenRelScript 是打开脚本在插件根下的相对位置（与 office 插件布局同源）。
var officeOpenRelScript = filepath.Join("office", "open", "open_office.py")

// officeOpenTimeout 覆盖"COM 起 Word/Excel"的冷启动；超时即报错，不无限挂住桥面。
const officeOpenTimeout = 90 * time.Second

// OpenWorkspaceFile 用本机 office 套件以可见窗口打开当前工作区内的文件。
//
// 返回成功文案（脚本 stdout，如「已用 WPS Office 打开：预算.xlsx（外部窗口）」）。
// 失败是显式的：没有工作区、路径不可读、插件/脚本缺失、Python 缺失、无套件、
// 套件启动失败，都会带可操作的错误文案回到前端（前端显示在面板里）。
func (bridge *Bridge) OpenWorkspaceFile(relPath string) (string, error) {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return "", errors.New("office: 文件路径不能为空")
	}
	ctx, cancel := context.WithTimeout(bridge.requestContext(), officeOpenTimeout)
	defer cancel()

	snapshot, err := bridge.deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		return "", fmt.Errorf("office: 读取当前工作区失败：%w", err)
	}
	root := ""
	if snapshot.CurrentWorkspace != nil {
		root = strings.TrimSpace(snapshot.CurrentWorkspace.RootPath)
	}
	if root == "" {
		return "", errors.New("office: 当前会话没有绑定工作区，无法定位文件")
	}

	// 复用 workspace 的既有判据做一次包含性/常规文件/敏感名检查（不另写一份）。
	if _, err := bridge.deps.WorkspaceActions.FileContent(ctx, relPath, 1); err != nil {
		return "", fmt.Errorf("office: 拒绝打开 %q：%w", relPath, err)
	}

	script, err := bridge.officeOpenScript()
	if err != nil {
		return "", err
	}
	python, err := officePython()
	if err != nil {
		return "", err
	}
	args := make([]string, 0, 6)
	if base := strings.ToLower(filepath.Base(python)); base == "py" || base == "py.exe" {
		// Windows launcher：显式要 Python 3，避免被配成 2.x 的默认。
		args = append(args, "-3")
	}
	// -I：隔离模式。脚本不需要 PYTHONPATH/用户 site-packages，且 CWD 里若有
	// 同名模块（json.py 之类）不应被 import 到。
	args = append(args, "-I", script, "--root", root, "--path", relPath)

	command := exec.CommandContext(ctx, python, args...)
	output, err := command.CombinedOutput()
	message := strings.TrimSpace(string(output))
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("office: 套件启动超时（%s）", officeOpenTimeout)
		}
		if message != "" {
			return "", errors.New(message)
		}
		return "", fmt.Errorf("office: 打开失败：%w", err)
	}
	if message == "" {
		message = "已交给本机 office 套件（外部窗口）。"
	}
	return message, nil
}

// officeOpenScript 在插件根责任链里找第一份存在的打开脚本。
func (bridge *Bridge) officeOpenScript() (string, error) {
	if len(bridge.pluginRoots) == 0 {
		return "", errors.New("office: 插件根未装配，无法定位打开脚本（plugins/office/open/open_office.py）")
	}
	tried := make([]string, 0, len(bridge.pluginRoots))
	for _, root := range bridge.pluginRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		candidate := filepath.Join(root, officeOpenRelScript)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate, nil
		}
		tried = append(tried, candidate)
	}
	return "", fmt.Errorf("office: 没有找到打开脚本；试过：%s", strings.Join(tried, "；"))
}

// officePython 按 SEELEX_PYTHON → 平台惯用名找 Python 3 解释器。
func officePython() (string, error) {
	if explicit := strings.TrimSpace(os.Getenv("SEELEX_PYTHON")); explicit != "" {
		return explicit, nil
	}
	candidates := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		candidates = []string{"py", "python", "python3"}
	}
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("office: 未找到 Python 3（装好并加入 PATH，或设置 SEELEX_PYTHON 指向解释器）")
}
