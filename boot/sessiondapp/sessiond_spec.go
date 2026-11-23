package sessiondapp

// sessiond_spec.go — `--spec` 形状的**同身份兼容面**（v26 重排）。
//
// 形状的唯一事实源已下沉到 `boot/hostspec`（零依赖叶子：hub 的 launcher 生成
// spec、本包消费 spec，两个进程共读一份形状——留在本包会把整张引擎图拖进
// hub 二进制，违反 C6「hub 是网关不是引擎」）。本文件只保留同身份 alias 与
// 一层转发（登记：旧面 = 本包的 spec 形状；新面 = hostspec；调用方 = 仓库内
// 全部既有引用；删除里程碑 = 调用方全部直用 hostspec 后删 alias，归零命令
// `grep -rn "sessiondapp.Teammate\|sessiondapp.LoadTeammateSpec" --include=*.go`
// 仅命中本文件）。

import (
	"os"

	"github.com/RedHuang-0622/seelex/boot/hostspec"
)

// SpecHashPrefix 是写进会话首事件的哈希前缀（与"这是 sha256"一起构成可核对的事实）。
const SpecHashPrefix = hostspec.SpecHashPrefix

// TeammateSpec / 四段 / DotIdentity 是 hostspec 的同身份 alias（不是第二份形状）。
type (
	TeammateSpec      = hostspec.Spec
	TeammateSite      = hostspec.Site
	TeammateExecution = hostspec.Execution
	TeammateLease     = hostspec.Lease
	TeammateTask      = hostspec.Task
	DotIdentity       = hostspec.DotIdentity
)

// LoadTeammateSpec 读入一份 spec（读完即删；语义见 hostspec.LoadSpec）。
func LoadTeammateSpec(path string) (TeammateSpec, string, error) {
	return hostspec.LoadSpec(path)
}

// ReadSystemPromptFile 读一份员工提示词文件并校验它是 0600（不删；语义见 hostspec）。
func ReadSystemPromptFile(path string) (string, error) {
	return hostspec.ReadSystemPromptFile(path)
}

// OwnerOnlyProblem / OwnerOnlyEnforced 是 0600 判据（纯函数 + 平台开关）。
func OwnerOnlyProblem(perm os.FileMode) string { return hostspec.OwnerOnlyProblem(perm) }
func OwnerOnlyEnforced() bool                  { return hostspec.OwnerOnlyEnforced() }
