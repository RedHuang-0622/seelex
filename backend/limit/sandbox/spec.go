package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// spec.go —— SandboxSpec 的构造与**策略哈希**判据。
//
// PolicyHash 是"审批组合 = 执行组合"核对链的锚：审批卡（PlannedExecution）与
// 执行审计（ExecutionSummary）都带它，两者不等说明"批准的东西"和"跑的东西"
// 不是同一条。哈希只覆盖**安全判据字段**（档位、网络策略、根、排除路径、环境
// 声明、资源上限、desktop 声明）——Workdir 在根内由路径门把关，刻意不参与哈希，
// 否则审批卡（无法预知解析后的 workdir）与执行审计永远对不上。

// BuildSpec 从一次工具调用的执行要素构造 SandboxSpec。这是**唯一**的构造入口：
// 网关（执行时）与权限门中间件（审批卡骨架）都调它，保证两边算出的是同一份形状。
func BuildSpec(parts SpecParts) dto.SandboxSpec {
	network := dto.NetworkAll
	if parts.Network != "" {
		network = parts.Network
	}
	return dto.SandboxSpec{
		SessionID:         parts.SessionID,
		ProjectID:         parts.ProjectID,
		WorkspaceRoot:     parts.WorkspaceRoot,
		WorkspaceRevision: parts.WorkspaceRevision,
		Network:           network,
		DenyPaths:         append([]string(nil), parts.DenyPaths...),
		EnvAllowlist:      append([]string(nil), parts.EnvAllowlist...),
		Resources:         parts.Resources,
		Mode:              parts.Mode,
		Desktop:           parts.Desktop,
	}
}

// SpecParts 是 BuildSpec 的入参（键控结构而不是位置参数：字段增长时调用方不破）。
type SpecParts struct {
	SessionID         string
	ProjectID         string
	WorkspaceRoot     string
	WorkspaceRevision uint64
	Network           dto.NetworkPolicy
	DenyPaths         []string
	EnvAllowlist      []string
	Resources         dto.ResourceLimits
	Mode              dto.SandboxMode
	Desktop           string
}

// PolicyHash 计算 SandboxSpec 安全判据字段的稳定短哈希（sha256 前 16 hex）。
//
// 只取**审批卡（计划面）与执行审计（实际面）都能算出来**的字段：档位、网络
// 策略、排除路径、环境声明、资源上限、desktop 声明。刻意不参与的两类：
//   - 归属键（SessionID/ProjectID）：A 会话的卡不能替 B 会话执行这件事由审批的
//     会话归属负责，不靠哈希；
//   - WorkspaceRoot / Workdir：审批卡在权限中间件生成（那时 workdir 还没解析，
//     根也由路径门在执行链上解析）——根的把关人是路径门 + 审批的**逐调用内联**
//     语义（一次审批只对一次确定的调用生效，同 ctx 同根），不需要哈希重复绑定。
func PolicyHash(spec dto.SandboxSpec) string {
	// 用一个显式的哈希视图而不是直接序列化 spec：字段集的变化必须在这里
	// 显式表态（新安全字段进来时忘了加，哈希就会对"改了判据"装聋）。
	view := struct {
		Mode         string             `json:"mode"`
		ReadRoots    []string           `json:"read_roots,omitempty"`
		WriteRoots   []string           `json:"write_roots,omitempty"`
		DenyPaths    []string           `json:"deny_paths,omitempty"`
		Network      dto.NetworkPolicy  `json:"network"`
		AllowNetwork []string           `json:"allow_network,omitempty"`
		EnvAllowlist []string           `json:"env_allowlist,omitempty"`
		Resources    dto.ResourceLimits `json:"resources"`
		Desktop      string             `json:"desktop,omitempty"`
	}{
		Mode:         string(spec.Mode),
		ReadRoots:    spec.ReadRoots,
		WriteRoots:   spec.WriteRoots,
		DenyPaths:    spec.DenyPaths,
		Network:      spec.Network,
		AllowNetwork: spec.AllowNetwork,
		EnvAllowlist: spec.EnvAllowlist,
		Resources:    spec.Resources,
		Desktop:      spec.Desktop,
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		// 序列化失败不该发生（纯数据结构）；退回空哈希让"两份卡对不上"显式化，
		// 而不是编一个假锚。
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:8])
}
