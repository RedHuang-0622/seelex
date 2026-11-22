package sessiondapp

import (
	"context"
	"fmt"
	"os"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"gopkg.in/yaml.v3"

	"github.com/RedHuang-0622/seelex/application"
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
	SetPermissionTierFor(sessionID, tier string) error
}

// SetupPermissionGate 根据 -permission 标志安装权限门控与起始档位。
// 起始先装 manual 权责基线（分组 + 主体 + 缺位口径 + 默认规则），config/seele.yaml
// 的 permission 段按字段覆盖它（缺失/为空的字段保持默认，不再整体替换规则集）。
// 权限档位（manual/edit/auto/full）只作为进程级默认启用；运行期由 GUI/CLI 按会话切换。
func SetupPermissionGate(runtime permissionRuntime, approval application.ApprovalBroker, mode string) error {
	tier, err := startup.ParsePermissionMode(mode)
	if err != nil {
		return err
	}
	// 免打断的读命令白名单按**装配期解析出的实际壳**分派（2026-10-15 审计 D4）：
	// 白名单是按命令文本匹配的，而同一个字符串在 POSIX 壳与 PowerShell 下是两回事——
	// 写死 POSIX 形态会让 PowerShell 宿主上的命令"过闸即死"（放行 → 执行必失败）。
	cfg := policy.PermissionConfigForShell(toolreg.ResolveShellFact().Kind)
	fileCfg, err := LoadPermissionConfig(startup.EnsureConfigFile(bootseed.PermissionConfigName, bootseed.PermissionConfigPack()))
	if err != nil {
		return err
	}
	runtime.SetPermissionConfig(MergePermissionConfig(cfg, fileCfg), NewPermissionBridge(approval))
	if tier != "" && tier != dto.PermissionTierManual {
		if err := runtime.SetPermissionTierFor("", tier); err != nil {
			return err
		}
	}
	return nil
}

// MergePermissionConfig 把 seele.yaml 的 permission 段叠加到默认权责配置上：只覆盖
// 显式给出的字段，其余保持默认——分组表是产品口径（谁能用哪一族工具 / 前端目录），
// 不该因为一份只写了规则的旧配置就整块消失。
// 唯一强制保留的规则是委派点 ask（policy.DelegationAskRules），它追加在配置规则之后。
//
// 权限 v2 S3a：默认配置不再有主体授权表（Subjects 已删）。这里仍原样合并 override 的
// Subjects（旧配置键**不报错**），但判定不读它——"旧键忽略并告警一次"属 S5 迁移，
// 本批只保证不因旧键启动失败。
func MergePermissionConfig(base, override toolspermission.PermissionConfig) toolspermission.PermissionConfig {
	merged := base
	if len(override.Rules) > 0 {
		// 委派点 ask 是产品决定（2026-11-22 用户裁决）：配置文件的规则整体替换默认
		// 规则时，它必须被追加到**末尾**——LMRW 最后匹配胜出，同名配置规则不能把
		// "fork_subagents / team_plan / team_dispatch 先问人"这条静默关掉。
		merged.Rules = policy.AppendDelegationAskRules(append([]toolspermission.PermissionRule(nil), override.Rules...))
	}
	if len(override.Groups) > 0 {
		merged.Groups = override.Groups
	}
	if len(override.Subjects) > 0 {
		merged.Subjects = override.Subjects
	}
	if override.MissingBit != "" {
		merged.MissingBit = override.MissingBit
	}
	if override.Mode != "" {
		merged.Mode = override.Mode
	}
	return merged
}

// DefaultManualRules 是 manual 模式的默认白名单（seele.yaml 未配置规则时回退）。
func DefaultManualRules() []toolspermission.PermissionRule {
	return []toolspermission.PermissionRule{
		{ToolName: "grep_search", Action: toolspermission.ActionAllow},
		{ToolName: "read_file", Action: toolspermission.ActionAllow},
		{ToolName: "glob", Action: toolspermission.ActionAllow},
		{ToolName: "git_status", Action: toolspermission.ActionAllow},
		{ToolName: "git_log", Action: toolspermission.ActionAllow},
		{ToolName: "git_diff", Action: toolspermission.ActionAllow},
		{ToolName: "get_time", Action: toolspermission.ActionAllow},
		{ToolName: "mcp_load", Action: toolspermission.ActionAllow},
		{ToolName: "switch_plugin", Action: toolspermission.ActionAllow},
		{ToolName: "switch_mode", Action: toolspermission.ActionAllow},
		{ToolName: "ask_approve", Action: toolspermission.ActionAllow},
		{ToolName: "todolist_init", Action: toolspermission.ActionAllow},
		{ToolName: "todolist_add", Action: toolspermission.ActionAllow},
		{ToolName: "todolist_done", Action: toolspermission.ActionAllow},
		{ToolName: "todolist_status", Action: toolspermission.ActionAllow},
		{ToolName: "todo_init", Action: toolspermission.ActionAllow},
		{ToolName: "todo_add", Action: toolspermission.ActionAllow},
		{ToolName: "todo_done", Action: toolspermission.ActionAllow},
		{ToolName: "todo_status", Action: toolspermission.ActionAllow},
		{ToolName: "task_add", Action: toolspermission.ActionAllow},
		{ToolName: "taskadd", Action: toolspermission.ActionAllow},
		{ToolName: "task_complete", Action: toolspermission.ActionAllow},
		{ToolName: "task_failed", Action: toolspermission.ActionAllow},
		{ToolName: "task_needs_user_decision", Action: toolspermission.ActionAllow},
	}
}

// LoadPermissionConfig 读取 seele.yaml 的 permission 段（权限专用文件）：rules /
// groups / subjects / missing_bit / mode。文件缺失或 permission 段缺失 → 零值配置
// （MergePermissionConfig 保持默认）；解析失败显式报错。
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

// NewPermissionBridge 创建连接 permission.ApprovalHandler → ApprovalBroker 的桥接器。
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
