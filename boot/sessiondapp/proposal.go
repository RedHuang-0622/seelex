package sessiondapp

// 本文件是 HITL 十字段的**生产侧填充点**（`docs/arch/hitl-control-plane.md`
// §5 H0，wi-p5-proposal）：把权限门手里真实的审批请求（工具名、参数 JSON、
// 预览、风险档、超时）翻成一张能回答「做什么 / 凭什么 / 最坏如何 / 怎么撤」
// 的卡片。
//
// 两条口径，写在最前面因为它们决定了实现的"松紧"：
//
//  1. **能取到的必须是客观事实，取不到的必须显式 `unknown`**。
//     这里绝不替模型编影响面：读不到的格一律 `unknown`，绝不用 Risk 档
//     冒充"最坏会怎样"（§3.4 的信息三档：Fog/Fact/Proof，Risk 近似只能当 Fog）。
//  2. **填充不改变判定**。提案只是把已有的事实摆到卡片上；它不放行也不拒绝
//     任何调用——放行与否仍由 broker 决定，超时仍由 broker 返回错误。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// 证据档位（§3.4 信息三档）：卡片上每条引用自带档位，人一眼能分出
// "这是模型猜的"与"这是可重跑的读数"。
const (
	evidenceGradeFog   = "fog"
	evidenceGradeFact  = "fact"
	evidenceGradeProof = "proof"
)

// readOnlyTools 是"纯只读、无副作用"的工具集合：只有它们才允许在
// `reversibility` 上写 `reversible`（其余一律 unknown，由人自己判断）。
//
// 为什么用白名单而不是黑名单：`reversible` 是一句保证，保证错了的代价
// 比说"不知道"高得多。白名单漏了某个只读工具，卡片只会显示 unknown——
// 那是**正确的保守**；黑名单漏了一个会写盘的工具，卡片就会骗人。
var readOnlyTools = map[string]bool{
	"read_file":          true,
	"glob":               true,
	"grep_search":        true,
	"get_time":           true,
	"git_status":         true,
	"git_log":            true,
	"git_diff":           true,
	"list_dir":           true,
	"todo_status":        true,
	"skills_list":        true,
	"mcp_list":           true,
	"plugins_list":       true,
	"goal_status":        true,
	"project_board_read": true,
	// ask_approve 只**问**一句话：它自己不改工作区、不发外部副作用（工具体只有
	// approval.Request + 回一句 JSON），因此是白名单里唯一不是"读"的那一格。
	// 被问的那件事若要落地，会另走一次权限门（那张卡有自己的提案）。
	"ask_approve": true,
}

// commandTools 是"参数就是一段要执行的命令"的工具：它们的命令面直接摆在
// `touches.commands` 上（这是卡片上最要紧的一格——人点同意前必须看到跑什么）。
var commandTools = map[string]bool{
	"bash":        true,
	"bash_bg":     true,
	"run_command": true,
	"terminal":    true,
	"shell":       true,
	"powershell":  true,
}

// pathArgumentKeys 是工具参数里表示"会碰到哪些路径"的键（按出现顺序取，去重）。
var pathArgumentKeys = []string{"path", "file_path", "filePath", "paths", "files", "dir", "root", "target"}

// maxTouchEntries / maxTouchRunes 是触面四格的预算：卡片是"一屏一拍板"的
// 东西，把一整棵目录树摊上去就等于没给信息（§6 反模式 2：报告越长越没人看）。
const (
	maxTouchEntries = 4
	maxTouchRunes   = 120
)

// BuildPermissionProposal 用权限门手中的真实请求填出一张十字段提案。
//
// 输入只认 `ApprovalRequest` 里已有的事实（ToolName / Arguments / Preview /
// Risk / SessionID / Timeout），不额外读盘、不查权限表：参数就是"这次调用
// 会碰什么"的第一手证据，比任何推断都强。会话标识只以 sha256 短摘要进入
// 提案（lineage 与 idempotency_key），UI 文本不出现裸 session id。
// 会碰什么"的第一手证据，比任何推断都强。
//
// 返回的提案**总是完整**（每个填不出的格都显式 `unknown`），所以它的
// `Validate()` 也不会因为本函数而失败；真正需要拒绝的场景是"有人绕开
// 本函数手搓了一张缺格的卡"，那由 `ApprovalRequest.Validate()` 在门内拦。
func BuildPermissionProposal(request toolspermission.ApprovalRequest, at time.Time) (model.Proposal, error) {
	tool := strings.TrimSpace(request.ToolName)
	preview := strings.TrimSpace(request.Preview)
	args := strings.TrimSpace(request.Arguments)
	argsDigest := digestText(args)

	proposal := model.Proposal{
		Intent:  permissionIntent(tool, preview),
		Lineage: permissionLineage(request, argsDigest),
		Touches: permissionTouches(tool, args, preview),
		// Risk 是**操作风险档**（工具簇的上界近似），不是"最坏会怎样"；
		// 拿它当影响面只能算 Fog，必须在正文里说清这一点。
		BlastRadius:    permissionBlastRadius(tool, request.Risk),
		Reversibility:  permissionReversibility(tool),
		RollbackPlan:   permissionRollbackPlan(tool),
		EvidenceRefs:   permissionEvidence(tool, preview, argsDigest, request.Risk),
		Cost:           permissionCost(tool, request.Timeout),
		IdempotencyKey: permissionIdempotencyKey(request, argsDigest),
		ExpiresAt:      permissionExpiresAt(request.Timeout, at),
	}
	if err := proposal.Validate(); err != nil {
		return model.Proposal{}, fmt.Errorf("boot: 权限门生成的提案不完整（这是缺陷，不是配置问题）：%w", err)
	}
	return proposal, nil
}

// BuildAskApproveProposal 给 ask_approve 这类**只有一句问题**的人工决策点填提案
// （契约口径与权限门同一份：`BuildPermissionProposal`，不另写第二套词表）。
//
// 为什么必须填（2026-12 现场）：此前 ask_approve 直接 `broker.Request` 一张
// 无提案的卡，前端照 I2 如实渲染成"本卡没有提案"——人只能凭问题本身拍板。
// 提案填不齐就不开卡（返回错误 = 这次询问被拒），与权限门同一条纪律。
func BuildAskApproveProposal(question, sessionID string, at time.Time) (model.Proposal, error) {
	return BuildPermissionProposal(toolspermission.ApprovalRequest{
		ToolName:  "ask_approve",
		Preview:   strings.TrimSpace(question),
		SessionID: strings.TrimSpace(sessionID),
		Risk:      "low",
	}, at)
}

func permissionIntent(tool, preview string) string {
	if tool == "" && preview == "" {
		return model.Unknown
	}
	head := firstLine(preview)
	if head == "" {
		return fmt.Sprintf("调用工具 %s（本次调用没有给出预览）", tool)
	}
	if tool == "" {
		return "执行一次工具调用：" + head
	}
	return fmt.Sprintf("调用工具 %s：%s", tool, head)
}

func permissionLineage(request toolspermission.ApprovalRequest, argsDigest string) []string {
	lineage := make([]string, 0, 3)
	if tool := strings.TrimSpace(request.ToolName); tool != "" {
		lineage = append(lineage, evidenceGradeFact+":tool:"+tool)
	}
	// 审批卡是用户可见文本，不得出现裸 session id：只放不可读的 sha256 短摘要，
	// 既能跨卡核对同一次会话的提案，又读不出原始会话标识。
	if sessionDigest := digestText(request.SessionID); sessionDigest != model.Unknown {
		lineage = append(lineage, evidenceGradeFact+":session-sha256:"+sessionDigest)
	}
	if argsDigest != model.Unknown {
		// 参数指纹：同一个指纹能让"上次批的是不是同一件事"可核对，
		// 也让幂等键有据可依（见 permissionIdempotencyKey）。
		lineage = append(lineage, evidenceGradeProof+":args-sha256:"+argsDigest)
	}
	if len(lineage) == 0 {
		return []string{model.Unknown}
	}
	return lineage
}

func permissionTouches(tool, args, preview string) model.Touches {
	touches := model.Touches{}
	if commandTools[strings.ToLower(tool)] {
		if preview != "" {
			touches.Commands = []string{truncateRunes(preview, maxTouchRunes)}
		} else if args != "" {
			touches.Commands = []string{truncateRunes(args, maxTouchRunes)}
		}
	}
	touches.Paths = argumentPaths(args)
	// 档位（§3.4）：带值的格是从**这次调用的参数/预览**里读出来的，属事实；
	// 空着的格申报的是"我说不清"，如实标 fog（不是给影响面判"推测"，而是
	// 承认这一格没有论断）。契约侧只对**带值**的格拒绝 fog。
	touches.Grades = map[string]string{
		model.TouchCommands:    evidenceGradeFog,
		model.TouchPaths:       evidenceGradeFog,
		model.TouchHosts:       evidenceGradeFog,
		model.TouchPermissions: evidenceGradeFog,
	}
	if len(touches.Commands) > 0 {
		touches.Grades[model.TouchCommands] = evidenceGradeFact
	}
	if len(touches.Paths) > 0 {
		touches.Grades[model.TouchPaths] = evidenceGradeFact
	}
	// 主机面与权限面在权限门手里没有客观来源（调用参数里没有"连哪台机"，
	// 权限位也不在这个结构上）。宁可如实说不知道，也不猜一个看着像的。
	if len(touches.Commands) == 0 {
		touches.Unknown = append(touches.Unknown, model.TouchCommands)
	}
	if len(touches.Paths) == 0 {
		touches.Unknown = append(touches.Unknown, model.TouchPaths)
	}
	touches.Unknown = append(touches.Unknown, model.TouchHosts, model.TouchPermissions)
	return touches
}

// argumentPaths 从工具参数 JSON 里取出会被碰到的路径（只认明确的路径键，
// 不递归猜：猜出来的路径比没有路径更危险）。
func argumentPaths(args string) []string {
	if args == "" {
		return nil
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(args), &decoded); err != nil {
		return nil
	}
	out := make([]string, 0, maxTouchEntries)
	seen := make(map[string]bool, maxTouchEntries)
	add := func(value string) {
		cleaned := strings.TrimSpace(value)
		if cleaned == "" || seen[cleaned] || len(out) >= maxTouchEntries {
			return
		}
		seen[cleaned] = true
		out = append(out, truncateRunes(cleaned, maxTouchRunes))
	}
	for _, key := range pathArgumentKeys {
		value, ok := decoded[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			add(typed)
		case []any:
			for _, item := range typed {
				if text, ok := item.(string); ok {
					add(text)
				}
			}
		}
	}
	return out
}

func permissionBlastRadius(tool, risk string) string {
	riskLabel := orUnknown(strings.TrimSpace(risk))
	if readOnlyTools[strings.ToLower(tool)] {
		return fmt.Sprintf("只读：不改工作区、不发外部副作用（工具 %s 在只读白名单内）。", tool)
	}
	// Fog：这是近似，不是影响面申报；卡面必须让这句话读起来像"估计"。
	return fmt.Sprintf("未申报具体影响面：%s 可能改动工作区文件或外部状态；"+
		"这里只有工具簇的风险档 Risk=%s 作为上界近似（属推测，非事实）。", orUnknown(tool), riskLabel)
}

func permissionReversibility(tool string) string {
	if readOnlyTools[strings.ToLower(tool)] {
		return model.ReversibilityReversible
	}
	// 写/执行类工具能不能退，取决于它具体做了什么——权限门手里没有这个事实。
	return model.ReversibilityUnknown
}

func permissionRollbackPlan(tool string) string {
	if readOnlyTools[strings.ToLower(tool)] {
		return "无需回滚：只读调用不产生可回滚的副作用。"
	}
	return "未申报回滚方案（可逆性 unknown）。放行前的正确做法是先立可逆点：" +
		"wi-p5-checkpoint 的 worktree ref + 会话 revision 一建立，本动作就能一键回到批准前。"
}

func permissionEvidence(tool, preview, argsDigest, risk string) []string {
	evidence := make([]string, 0, 4)
	if preview != "" {
		evidence = append(evidence, evidenceGradeFact+":tool-preview:"+truncateRunes(preview, maxTouchRunes))
	}
	if argsDigest != model.Unknown {
		evidence = append(evidence, evidenceGradeProof+":args-sha256:"+argsDigest)
	}
	if risk != "" {
		evidence = append(evidence, evidenceGradeFog+":risk-label:"+risk)
	}
	if tool != "" {
		evidence = append(evidence, evidenceGradeFact+":permission-gate:"+tool)
	}
	if len(evidence) == 0 {
		return []string{model.Unknown}
	}
	return evidence
}

func permissionCost(tool string, timeout time.Duration) string {
	cost := fmt.Sprintf("1 次工具调用（%s）", orUnknown(tool))
	if timeout > 0 {
		cost += fmt.Sprintf("；等人的窗口 %s，超时后默认不执行。", timeout)
	}
	return cost
}

func permissionIdempotencyKey(request toolspermission.ApprovalRequest, argsDigest string) string {
	if argsDigest == model.Unknown {
		return model.Unknown
	}
	// 幂等键同样进卡片文本：会话段使用不可读摘要，保持同请求稳定、不同会话可区分，
	// 但绝不拼入原始 session id。
	return fmt.Sprintf("tool:%s|session-sha256:%s|args:%s",
		orUnknown(strings.TrimSpace(request.ToolName)),
		digestText(request.SessionID),
		argsDigest)
}

func permissionExpiresAt(timeout time.Duration, at time.Time) string {
	if timeout <= 0 || at.IsZero() {
		// 没有超时窗口 = 没有客观到期时刻，如实标注（不要拿"永不过期"冒充）。
		return model.Unknown
	}
	return at.Add(timeout).Format(time.RFC3339)
}

// digestText 给参数算一个可核对的短指纹（sha256 前 16 位十六进制）。
// 空参数返回 `unknown`：空串的哈希是常量，写上去等于假装有证据。
func digestText(value string) string {
	if strings.TrimSpace(value) == "" {
		return model.Unknown
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

// orUnknown 是诊断占位词的包内旧名（实现随 M2 下沉 boot/shared.OrUnknown，
// 词表 contract/protocol.Unknown）。
var orUnknown = shared.OrUnknown

func firstLine(value string) string {
	if index := strings.IndexAny(value, "\r\n"); index >= 0 {
		return strings.TrimSpace(value[:index])
	}
	return strings.TrimSpace(value)
}

func truncateRunes(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
