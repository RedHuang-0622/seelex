package sessiondapp

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"gopkg.in/yaml.v3"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/bootseed"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

type permissionRuntime interface {
	SetPermissionConfig(toolspermission.PermissionConfig, toolspermission.ApprovalHandler)
	SetFullAccess(bool)
	SetPermissionProfileFor(sessionID, profile string) error
	SetSubagentWorktree(enabled bool, retainDays int)
}

// SetupPermissionGate 根据 -permission 标志安装权限门控与起始模式。
// 起始装 confirm 权责基线（路由组 + 缺位口径；规则表层已随权限 v2 S3b 删除），
// config/seele.yaml 的 permission 段只覆盖 Mode（其余旧键容忍解析但不参与判定）。
// 权限模式（confirm/auto_high/plan/full）只作为进程级默认启用；运行期由 GUI/CLI
// 按会话切换。旧档位值（manual/edit/auto/full）经唯一映射折算成模式。
func SetupPermissionGate(runtime permissionRuntime, approval application.ApprovalBroker, mode string) error {
	profile, err := startup.ParsePermissionProfile(mode)
	if err != nil {
		return err
	}
	cfg := policy.DefaultPermissionConfig()
	// permission 段与 subagents.worktree 段读的是同一份 config/seele.yaml。
	permissionPath := startup.EnsureConfigFile(bootseed.PermissionConfigName, bootseed.PermissionConfigPack())
	fileCfg, err := LoadPermissionConfig(permissionPath)
	if err != nil {
		return err
	}
	// subagents.worktree 是**授权**开关（不是运行参数）：默认关，与"从未建过 worktree"
	// 的现状一致。设置未开启时派发入参出现 worktree 一律显式拒绝。
	worktree, err := LoadSubagentWorktree(permissionPath)
	if err != nil {
		return err
	}
	runtime.SetSubagentWorktree(worktree.Enabled, worktree.RetainDays)
	// 迁移告警（权限 v2 S5）：旧键仍被 yaml 容忍解析，但不再参与判定。启动时配置
	// 只读一次，因此这里至多告警一条，不需要额外的"已告警"状态。
	if ignored := ignoredLegacyKeys(fileCfg); len(ignored) > 0 {
		log.Printf("permission: 已忽略旧配置键 %v（权限改由四模式 + 工具声明判定；请从 seele.yaml 的 permission 段删除）", ignored)
	}
	runtime.SetPermissionConfig(MergePermissionConfig(cfg, fileCfg), NewPermissionBridge(approval))
	if profile != "" && profile != string(dto.PermissionProfileConfirm) {
		if err := runtime.SetPermissionProfileFor("", profile); err != nil {
			return err
		}
	}
	return nil
}

// MergePermissionConfig 把 seele.yaml 的 permission 段叠加到默认权责配置上：只合并
// Mode，其余字段保持默认——规则 / 分组 / 主体 / 缺位口径都不再参与判定。
//
// 权限 v2 S5：旧 `permission.rules` / `permission.subjects` / `permission.groups` /
// `permission.missing_bit` 键仍被 yaml 容忍解析，**不报错、不参与判定**；启动时由
// ignoredLegacyKeys 检出并在 SetupPermissionGate 里告警一条（见 §4.1 S5）。
func MergePermissionConfig(base, override toolspermission.PermissionConfig) toolspermission.PermissionConfig {
	merged := base
	if override.Mode != "" {
		merged.Mode = override.Mode
	}
	return merged
}

// ignoredLegacyKeys 列出配置文件里"仍然存在但已不参与判定"的旧键名（稳定顺序），
// 供启动告警使用。只读配置快照，无副作用。
func ignoredLegacyKeys(override toolspermission.PermissionConfig) []string {
	var ignored []string
	if len(override.Rules) > 0 {
		ignored = append(ignored, "rules")
	}
	if len(override.Groups) > 0 {
		ignored = append(ignored, "groups")
	}
	if len(override.Subjects) > 0 {
		ignored = append(ignored, "subjects")
	}
	if override.MissingBit != "" {
		ignored = append(ignored, "missing_bit")
	}
	return ignored
}

// LoadPermissionConfig 读取 seele.yaml 的 permission 段（权限专用文件）。权限 v2
// S3b 起只有 `mode` 参与装配；旧的 rules / groups / subjects / missing_bit 键仍被
// 结构体接受（容忍解析、不报错、不参与判定，S5 改为忽略并告警一次）。文件缺失或
// permission 段缺失 → 零值配置（MergePermissionConfig 保持默认）；解析失败显式报错。
func LoadPermissionConfig(path string) (toolspermission.PermissionConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return toolspermission.PermissionConfig{}, nil
		}
		return toolspermission.PermissionConfig{}, fmt.Errorf("permission: read config: %w", err)
	}
	var file struct {
		Permission toolspermission.PermissionConfig `yaml:"permission"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return toolspermission.PermissionConfig{}, fmt.Errorf("permission: parse config: %w", err)
	}
	return file.Permission, nil
}

// LoadSubagentWorktree 读取 config/seele.yaml 的 subagents.worktree 段（授权开关）。
//
// 与 permission 段读同一份文件；缺失 → 零值（关闭，retain_days=0 → 出厂值）。
// 解析失败显式报错，不静默当关闭（那会让用户以为开了隔离）。
func LoadSubagentWorktree(path string) (assemble.SubagentWorktreeSetting, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return assemble.SubagentWorktreeSetting{}, nil
		}
		return assemble.SubagentWorktreeSetting{}, fmt.Errorf("subagents: read config: %w", err)
	}
	var file struct {
		Subagents struct {
			Worktree struct {
				Enabled    bool `yaml:"enabled"`
				RetainDays int  `yaml:"retain_days"`
			} `yaml:"worktree"`
		} `yaml:"subagents"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return assemble.SubagentWorktreeSetting{}, fmt.Errorf("subagents: parse config: %w", err)
	}
	return assemble.SubagentWorktreeSetting{
		Enabled:    file.Subagents.Worktree.Enabled,
		RetainDays: file.Subagents.Worktree.RetainDays,
	}, nil
}

// 每次工具触发审批时，阻塞等待用户在 TUI 交互面板中作出选择。
func NewPermissionBridge(broker application.ApprovalBroker) toolspermission.ApprovalHandler {
	return func(ctx *toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
		req := ctx.Request
		// HITL 十字段（wi-p5-proposal）：卡片必须自带「做什么 / 凭什么 / 最坏如何 /
		// 怎么撤」。提案在这里由**权限门手里的真实请求**填出来（参数 JSON 就是
		// "这次调用会碰什么"的第一手证据），随后立刻过契约校验——填不齐就**不开
		// 卡**：从这里返回错误等于这次调用被拒、工具不会执行。宁可少放行一次，
		// 也不给人一张只能凭语气点头的裸卡（hitl-control-plane §3.1 I2）。
		proposal, err := BuildPermissionProposal(req, time.Now())
		if err != nil {
			return nil, err
		}
		// 计划执行面（2026-11-20 沙箱改造 M5）：权限中间件把"这次调用会以什么方式
		// 落到宿主"写进 ctx；桥读出来附到卡上——人批准的是"命令 + 沙箱组合"。
		// 没带（非进程类 / 老面）= 不渲染执行面行，不编一张假卡。
		question := req.Preview
		executionSummary := (*dto.ExecutionSummary)(nil)
		if planned, ok := toolreg.PlannedExecutionFromContext(ctx.Context); ok {
			if line := toolreg.PlannedExecutionQuestionLine(planned); line != "" {
				question = req.Preview + "\n\n" + line
			}
			summary := planned.Summary
			executionSummary = &summary
		}
		appReq := application.ApprovalRequest{
			ID: req.ID,
			// 波 4 approval 会话级归属：权限审批的会话 ID 由 seelebridge
			// 权限中间件随调度 ctx 填充（registry_state.go）。
			SessionID: req.SessionID,
			Question:  question,
			Options:   host.ConvertPermissionOptions(req.Options),
			Risk:      req.Risk,
			ToolName:  req.ToolName,
			Preview:   req.Preview,
			// H1：审批卡能直接看 diff 的候选路径（只带路径，不带补丁）。
			DiffPaths:         approvalDiffPaths(req.Arguments),
			Timeout:           req.Timeout,
			PermissionRequest: true,
			Proposal:          &proposal,
			Execution:         executionSummary,
		}
		if err := appReq.Validate(); err != nil {
			return nil, fmt.Errorf("权限门拒绝开卡：%w", err)
		}
		decision, err := broker.Request(context.Background(), appReq)
		if err != nil {
			return nil, err
		}
		remember := decision.OptionID == "always"
		return &toolspermission.ApprovalResponse{
			RequestID: req.ID,
			Choice:    decision.OptionID,
			Remember:  remember,
		}, nil
	}
}
