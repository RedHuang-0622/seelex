package security

import (
	"os"
	"path/filepath"
	"strings"
)

// fsutil.go —— 壳/文件探测的小工具（原 sandbox.go 退役后留下的非沙箱判据）。
//
// 2026-11-20 沙箱改造：CommandSandbox 端口、旧 SandboxCapabilities、
// commandShell/commandShellArgs（与 registry shell_fact 的第二份壳探测判据）一并
// 退役——壳探测的唯一事实源在 backend/tool/registry/shell_fact.go，环境清洗判据
// 下沉到 backend/limit/sandbox。本文件只留这两个无归属争议的探测工具：
// FileExists（docker 工具链探测、shell_fact 复用）与 IsWSLBash（WSL 启动器识别）。

// IsWSLBash 报告路径是否为 WSL bash 启动器（System32/Sysnative/WindowsApps
// 下的 bash.exe）。WSL bash 是子系统启动器：冷启动可能数秒、会弹控制台、
// 输出 localhost 代理警告，不得作为 bash 工具的默认 shell（无 git-bash 的
// 机器上 LookPath("bash") 会命中它，导致工具超时/黑窗）。
func IsWSLBash(path string) bool {
	lower := strings.ToLower(filepath.Clean(path))
	return strings.HasSuffix(lower, `\system32\bash.exe`) ||
		strings.HasSuffix(lower, `\sysnative\bash.exe`) ||
		strings.HasSuffix(lower, `\windowsapps\bash.exe`)
}

// FileExists 报告路径是否存在（供 shell 探测/工具链查找复用）。
func FileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// _ 保持 exec 引用（未来 shell 相关探测工具的既有 import 面）。
