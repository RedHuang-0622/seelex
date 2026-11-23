package sandbox

import (
	"os"
	"strings"
)

// env.go —— 沙箱**环境变量契约**的唯一实现：基础变量透传 + 凭据清洗。
//
// 判据自 2026-07-28 的 gate（backend/limit/gate/sandbox.go）下沉到这里（2026-11-20
// 沙箱改造 M4：旧 CommandSandbox 端口退役，清洗判据不能留第二份）。调用方：
//   - native provider（bash 工具的子进程环境）；
//   - backend/engine/schedule（定时任务白名单命令的子进程环境）——它们经本包
//     复用同一份判据，不再各自维护敏感名单。
//
// 环境透传契约（EnvPassthrough）：沙盒必须继承本地环境——PATH、HOME、SystemRoot
// 等基础变量与本地工具链（go/git/node/python/gcc 等）原样可用，只清洗凭据类变量。
// 沙盒不是"空环境"；剥夺本地工具链的沙盒视为能力降级，必须显式报告。

// ScrubEnvironment 清洗凭据类环境变量（子代理/主代理 bash 不得读取
// API key/secret/token）：名字包含敏感模式（大小写不敏感）的变量剔除，
// 其余保留（PATH/SystemRoot 等基础变量不变，Windows 兼容）。
func ScrubEnvironment(environ []string) []string {
	scrubbed := make([]string, 0, len(environ))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if isSensitiveEnvName(name) {
			continue
		}
		scrubbed = append(scrubbed, entry)
	}
	return scrubbed
}

// EnvironmentForAllowlist 按 SandboxSpec.EnvAllowlist 给出子进程环境：
//   - allowlist 为空 → 基础透传 + 凭据清洗（默认契约）；
//   - allowlist 非空 → **白名单模式**：只透传列出的变量（显式收紧面；
//     provider 没有第三条路——既不清洗又全透传的组合不存在）。
func EnvironmentForAllowlist(allowlist []string, environ []string) []string {
	if len(allowlist) == 0 {
		return ScrubEnvironment(environ)
	}
	allowed := make(map[string]bool, len(allowlist))
	for _, name := range allowlist {
		allowed[strings.TrimSpace(name)] = true
	}
	kept := make([]string, 0, len(allowed))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if allowed[name] {
			kept = append(kept, entry)
		}
	}
	return kept
}

// isSensitiveEnvName 判断环境变量名是否携带凭据（API key/secret/token/
// password/credential；如 OPENAI_API_KEY、ANTHROPIC_API_KEY、AWS_SECRET_ACCESS_KEY）。
func isSensitiveEnvName(name string) bool {
	upper := strings.ToUpper(name)
	for _, marker := range []string{"API_KEY", "SECRET", "TOKEN", "PASSWORD", "CREDENTIAL", "AWS_ACCESS"} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

// SystemEnviron 是 os.Environ 的间接层：测试注入用，生产恒等 os.Environ。
var SystemEnviron = os.Environ
