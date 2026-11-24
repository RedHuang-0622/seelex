// Package node 承载子代理 AgentNode 的执行域：节点包装、节点级
// PromptBlocks、执行预算与 skill 匹配。运行时能力经 Deps 由根包注入，
// 域内不依赖装配根（避免循环依赖）。
package node

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/RedHuang-0622/Seele/seelectx"
	frameworkSession "github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/workplan/codec"
	frameworknode "github.com/RedHuang-0622/Seele/workplan/core/node"
	workplanTypes "github.com/RedHuang-0622/Seele/workplan/core/types"

	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/provider"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/snapshot"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/backend/multiagent/round"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
	"github.com/RedHuang-0622/seelex/kernel/prompt/assets"
)

// Deps 是 AgentNode 执行所需的运行时回调集合，由根包（Runtime）注入。
type Deps struct {
	CurrentAgentFactory func() frameworknode.AgentFactory
	// CurrentSceneScope 按场景 ID 解析执行作用域（角色、工作区、分支）。
	// fork 子代理与未来的后台工作单元共用它；node 域不再依赖 Plan 绑定。
	CurrentSceneScope     func(sceneID string) dto.SceneScope
	BeginNodeWorktree     func(scope dto.SceneScope, nodeID string) *worktree.NodeWorktree
	FinishNodeWorktree    func(ctx context.Context, nodeID string, wt *worktree.NodeWorktree) error
	ReleaseNodeWorktree   func(nodeID string)
	RegisterNodeSession   func(mainSessionID, nodeID string, sess *frameworkSession.Session, goal string)
	UnregisterNodeSession func(nodeID string)
	CompleteSubagentNode  func(nodeID, summary string, err error)
	NodeParentEvidence    func() *snapshot.ContextSnapshot
	MergeBackIntoParent   func(child *snapshot.ContextSnapshot) *snapshot.ContextSnapshot
	RecordNodeStage       func(nodeID string, log model.NodeStageLog)
	RecordNodeResult      func(nodeID string, result *model.NodeSemanticResult)
	// RecordNodeAssistant 在节点会话的 assistant 正文流式边界收到增量
	// （G7：ChatStream onChunk 转写；nodeID 即 live 事件路由键）。
	RecordNodeAssistant func(nodeID string, delta string)
	NodeBudget          func(input SeelexNodeInput) NodeBudgetInfo
	NodePromptBlocks    func(input SeelexNodeInput) []seelectx.PromptBlock
	Tracer              func() provider.TraceSource
}

// NodeBudgetInfo 是节点子代理的执行预算（渲染进 PromptBlock，并作为
// 节点 Session 的 SessionConfig 生效）。
type NodeBudgetInfo struct {
	MaxLoops        int
	MaxOutputTokens int
}

// AgentNode 是 plan kind:agent 节点的子代理执行包装（plan.md §3.3.1）。
// Run 时先注入节点作用域（SceneScope）与节点级 PromptBlocks，再委托节点
// 自己的 Session 执行。
type AgentNode struct {
	frameworknode.BaseNode
	input   SeelexNodeInput
	factory func() frameworknode.AgentFactory
	scope   func() dto.SceneScope // 惰性解析：执行前作用域已冻结
	blocks  func() []seelectx.PromptBlock
	deps    Deps
}

// NewAgentNode 构造子代理节点包装。scope/blocks 经闭包延迟解析，使执行前
// 解析的 SceneScope 与父证据都能被观察到。
func NewAgentNode(spec codec.NodeSpec[SeelexNodeInput], deps Deps) *AgentNode {
	taskID := spec.Input.TaskID
	return &AgentNode{
		BaseNode: frameworknode.NewBaseNode(spec.ID, frameworknode.KindAgent),
		input:    spec.Input,
		factory:  deps.CurrentAgentFactory,
		scope: func() dto.SceneScope {
			scope := SceneScopeFor(deps, spec.ID)
			scope.TaskID = taskID
			return scope
		},
		blocks: func() []seelectx.PromptBlock { return deps.NodePromptBlocks(spec.Input) },
		deps:   deps,
	}
}

// Input 返回节点输入（测试/诊断读取面）。
func (n *AgentNode) Input() SeelexNodeInput { return n.input }

// Scope 返回节点作用域解析器（测试/诊断读取面）。
func (n *AgentNode) Scope() func() dto.SceneScope { return n.scope }

// Blocks 返回节点 PromptBlocks 解析器（测试/诊断读取面）。
func (n *AgentNode) Blocks() func() []seelectx.PromptBlock { return n.blocks }

// traceSource 返回遥测追踪源（子代理 Findings/Decisions 提取）。
func (n *AgentNode) traceSource() provider.TraceSource {
	if n == nil || n.deps.Tracer == nil {
		return nil
	}
	return n.deps.Tracer()
}

// now 是时间戳提供者（测试可覆盖；Date.now 语义保持确定）。
var now = time.Now

// Run 注入节点作用域与节点级 PromptBlocks 后委托节点 Session 执行。
// worktree 生命周期（plan.md §3）：RoleSubAgent 节点先开 worktree 并把
// SceneScope.WorkspaceID 指向它，执行结束后变基仓库 + 合并审批 + merge + 清理。
// 收尾失败的处理分两类：rebase/merge/审批失败与 Chat 失败一样让节点失败；
// 而「子代理未提交改动」只降级为产出中的显式警告（现场保留、节点成功），
// 分类判定见下方 workunit.ClassifyFinish 分支。
func (n *AgentNode) Run(ctx context.Context, _ *workplanTypes.WorkflowContext) (string, error) {
	scope := n.scope()
	wt := n.deps.BeginNodeWorktree(scope, n.ID())
	if wt != nil {
		scope.WorkspaceID = wt.Path
	}
	ctx = dto.WithSceneScope(ctx, scope)
	if n.blocks != nil {
		ctx = WithNodePromptBlocks(ctx, n.blocks())
	}
	factory := n.factory()
	if factory == nil {
		return "", fmt.Errorf("agent node %q: agent factory is not configured", n.ID())
	}
	agent := factory.NewAgent(n.input.Input)
	sess, isFrameworkSession := agent.(*frameworkSession.Session)
	if isFrameworkSession {
		sess.SetMaxLoops(n.deps.NodeBudget(n.input).MaxLoops)
		n.deps.RegisterNodeSession(seetelemetry.SessionIDFromContext(ctx), n.ID(), sess, n.input.Input)
		defer n.deps.UnregisterNodeSession(n.ID())
		// 诊断/冒烟 seam：仅当显式设置 SEELEX_SUBAGENT_HOLD_MS 时，在节点注册
		// 后保持 running 一段时间，让外部驱动能稳定观测 active 残留记录。
		// 生产默认 0，不增加任何等待。
		if holdMS, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("SEELEX_SUBAGENT_HOLD_MS"))); holdMS > 0 {
			select {
			case <-time.After(time.Duration(holdMS) * time.Millisecond):
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		if n.deps.RecordNodeStage != nil {
			n.deps.RecordNodeStage(n.ID(), model.NodeStageLog{
				Stage: model.NodeStageSpawn, NodeID: n.ID(), SessionID: sess.SessionID(),
				Preview: truncateNodePreview(n.input.Input, nodePreviewMax),
			})
		}
	}
	// 这一轮由**共享执行核**跑（`backend/multiagent/round`）：子代理与 teammate 的
	// 回合协议是同一件事（一轮恰好一条记录、分片在跑的过程中扇出、跑挂也带原文），
	// 差别只落在注入的端口上——这里的分片落点是**进程内直连**的节点实时面。
	//
	// 两种 agent 形态都保留：节点 Session 是 frameworkSession.Session（注册面已断言），
	// 其 ChatStream 与 Chat 等价（chat.go: Chat = Run(...,nil)，ChatStream = Run(...,onChunk)），
	// 只是把流式正文分片交给 onChunk——经 Deps.RecordNodeAssistant 投进 node 实时面
	// （见 runtime_live.go），GUI 详情不再需要 2s 轮询拉会话记录；而非框架 Agent
	// （测试桩）只有 Chat，回退到它。
	record := round.RunRound(ctx, round.Ports{
		Open: func(context.Context, round.Request) (round.Engine, error) {
			return nodeRoundEngine{agent: agent, stream: n.streamFor(sess, isFrameworkSession)}, nil
		},
		Deltas: n.assistantDeltas(),
	}, round.Request{
		Scene: workunit.Scene{Kind: workunit.KindSubagent, NodeID: n.ID()},
		Task:  round.Task{Input: n.input.Input},
	})
	result, err := record.Output, record.Err
	n.deps.CompleteSubagentNode(n.ID(), result, err)
	// merge-back 不因 Chat 失败/超时而跳过：子代理在超时前可能已积累
	// Findings/Decisions（长时间静置场景），整块丢弃会造成"子代理跑完
	// 但父侧无产出"。合并本身幂等——失败时快照可能为空，merger 只保留
	// 父证据，无害（2026-08-10 C 修复）。
	n.mergeBack(ctx, agent, n.input.Input, nodeStatusForErr(err), result)
	if wt != nil {
		if err == nil {
			finishErr := n.deps.FinishNodeWorktree(ctx, n.ID(), wt)
			// 收尾分类只从契约取：workunit.ClassifyFinish 是 job/subagent/teammate
			// 三层唯一一份判据（本文件不再自己判 IsUncommittedChanges/IsMergeBlocked）。
			// 这里 err 已被上面守卫定为 nil，分类由「收尾那一维」单独决定。
			switch workunit.ClassifyFinish(workunit.Result{Err: err}, finishErr).Kind {
			case workunit.OutcomeSettled:
				n.deps.ReleaseNodeWorktree(n.ID())
			case workunit.OutcomeUncommitted:
				// 收尾协议未执行：子代理在自己 worktree 里留下未提交改动。
				// 该失败只说明"改动没有合并"，不说明节点结论无效——把整节点
				// 判失败会让 workplan fail-fast 连坐同批兄弟节点，并丢弃全部
				// 已完成产出（2026-09-11 事故）。这里降级为显式警告：
				//   1. 现场保留（不 Release），前端"工作区现场"仍可查、可人工恢复；
				//   2. 警告写进节点产出，父代理/用户明确知道改动未合并及现场路径；
				//   3. 节点按 Chat 结果判定成功，兄弟节点不再被连坐取消。
				result = withWorktreeUnmergedNotice(result, finishErr)
			case workunit.OutcomeMergeBlocked:
				// 合并被主工作区的在途改动挡住：与「未提交改动」同族——**不代表
				// 节点产出无效**，只是"这次没合进去"。处置动作是"先让主工作区
				// 干净（提交或暂存），再重试合并"；判死会让一份已完成产出连现场
				// 一起留在没人看的角落。现场同样保留（不 Release）。
				result = withWorktreeMergeBlockedNotice(result, finishErr)
			default:
				// OutcomeFailed：收尾真的失败了（rebase/审批/合并撞别的错）——判死。
				err = finishErr
			}
		}
	}
	return result, err
}

// withWorktreeUnmergedNotice 在节点产出末尾附加「未合并」警告。节点结论照常
// 交付，但父代理与用户必须知道子代理的 worktree 改动没有合并进主工作区、
// 以及现场位置（人工检查/提交的入口）。
// 注意：只作用于返回给调用方的产出文本；CompleteSubagentNode / mergeBack
// 仍使用原始结论（语义结果不被警告污染）。
func withWorktreeUnmergedNotice(result string, finishErr error) string {
	notice := "\n\n[收尾警告] 子代理在 worktree 留下未提交改动，本次改动未合并进主工作区；" +
		"现场已保留，可人工检查或补提交。原因：" + finishErr.Error()
	if strings.TrimSpace(result) == "" {
		return strings.TrimSpace(notice)
	}
	return result + notice
}

// withWorktreeMergeBlockedNotice 在节点产出末尾附加「合并被主工作区挡住」的警告。
// 与「未提交改动」同一处置口径：节点结论照常交付、现场保留（不 Release），只是
// 这次没合进去；可操作的动作是"先提交/暂存主工作区的在途改动，再重试合并"。
// 判死会让一份已完成产出连现场一起留在没人看的角落——挡路不是确定性失败。
func withWorktreeMergeBlockedNotice(result string, finishErr error) string {
	notice := "\n\n[收尾警告] 主工作区的在途改动挡住了本次合并，子代理的改动未合并进主工作区；" +
		"现场已保留，可先提交/暂存主工作区的在途改动再重试合并。原因：" + finishErr.Error()
	if strings.TrimSpace(result) == "" {
		return strings.TrimSpace(notice)
	}
	return result + notice
}

// nodeRoundEngine 把节点执行的两种 agent 形态折成共享执行核要的那一面
// （`round.Engine`：跑一轮 + 交正文分片）。
//
// 它**不**实现 SetSystemPrompt：节点会话的系统提示是装配期给的
// （`Deps.NodePromptBlocks` + SessionComponents），回合里改一次就是把装配结果覆盖成
// 第二份事实。共享核只在调用方给了提示时才要求这一格，所以这里"没有"就是"没有"——
// 给一个空的 SetSystemPrompt 反而会把错装配掩盖成成功。
type nodeRoundEngine struct {
	agent frameworknode.Agent
	// stream 非空 = 这一轮按流式跑（分片有落点）；空 = 走 agent.Chat（不产分片）。
	stream *frameworkSession.Session
}

func (e nodeRoundEngine) ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error) {
	if e.stream != nil {
		return e.stream.ChatStream(ctx, input, onChunk)
	}
	return e.agent.Chat(ctx, input)
}

// streamFor 选出这一轮的流式执行面：框架 Session **且** 分片有落点时才流式。
//
// 两个条件缺一不可：没有落点时 ChatStream 与 Chat 逐字节同效（框架定义），而少那一格
// 判断会让"没装配实时面"的运行多走一条不必要的分片回调路径。
func (n *AgentNode) streamFor(sess *frameworkSession.Session, isFrameworkSession bool) *frameworkSession.Session {
	if !isFrameworkSession || n.deps.RecordNodeAssistant == nil {
		return nil
	}
	return sess
}

// assistantDeltas 是这一轮正文分片的落点（未装配 = nil = 不扇出）。
func (n *AgentNode) assistantDeltas() func(delta string) {
	if n.deps.RecordNodeAssistant == nil {
		return nil
	}
	return func(delta string) { n.deps.RecordNodeAssistant(n.ID(), delta) }
}

// mergeBack 把子代理会话的结构化上下文（Findings/Decisions/Constraints/
// TokenEstimate）合并回父会话的 parentEvidence（后续子代理/嵌套 fork 可
// 累积看到），并登记结构化节点结果（NodeSemanticResult）。工作树 git
// merge 完成后，子代理产出由调用方以工具结果（tool-call 结果面）返回给
// 父代理；不再把合并信封 Format() 文本经 mailbox 回传——mailbox 内容不进
// 前端、引擎历史或 transcript。
func (n *AgentNode) mergeBack(ctx context.Context, agent frameworknode.Agent, goal, status, output string) {
	childSession, ok := agent.(*frameworkSession.Session)
	if !ok {
		return
	}
	child := seelexctx.ExportSnapshot(childSession, n.traceSource(), goal)
	if n.deps.MergeBackIntoParent(child) == nil {
		return
	}
	if n.deps.RecordNodeStage != nil {
		n.deps.RecordNodeStage(n.ID(), model.NodeStageLog{
			Stage: model.NodeStageResult, NodeID: n.ID(), SessionID: child.SourceSessionID,
			Preview: truncateNodePreview(output, nodePreviewMax), TokenEstimate: child.TokenEstimate,
		})
	}
	if n.deps.RecordNodeResult != nil {
		result := &model.NodeSemanticResult{
			SchemaVersion: model.NodeSemanticSchemaVersion,
			NodeID:        n.ID(),
			SessionID:     child.SourceSessionID,
			Status:        status,
			Goal:          goal,
			Summary:       truncateNodePreview(output, nodePreviewMax),
			Output:        truncateNodePreview(output, nodeOutputMax),
			Findings:      child.Findings,
			Constraints:   child.Constraints,
			PendingWork:   child.PendingWork,
			TokenEstimate: child.TokenEstimate,
		}
		for _, decision := range child.Decisions {
			result.Decisions = append(result.Decisions, model.SemanticDecision{
				What: decision.What, Why: decision.Why,
			})
		}
		n.deps.RecordNodeResult(n.ID(), result)
	}
}

const (
	nodePreviewMax = 200
	nodeOutputMax  = 2000
)

func truncateNodePreview(value string, max int) string {
	if len(value) <= max {
		return value
	}
	if max < 400 {
		return value[:max] + "…"
	}
	headMax := max * 3 / 10
	tailMax := max - headMax
	for headMax > 0 && (value[headMax]&0xc0) == 0x80 {
		headMax--
	}
	tailStart := len(value) - tailMax
	for tailStart < len(value) && (value[tailStart]&0xc0) == 0x80 {
		tailStart++
	}
	if tailStart <= headMax {
		return value[:max] + "…"
	}
	omitted := value[headMax:tailStart]
	omittedLines := strings.Count(omitted, "\n")
	return fmt.Sprintf("%s\n…[omitted %d bytes / %d lines; inspect full output via subagent tree or read_tool_result]…\n%s",
		value[:headMax], len(omitted), omittedLines, value[tailStart:])
}

// nodeStatusForErr 给出节点结论对应的**节点状态词**（引契约，不写字面量）。
func nodeStatusForErr(err error) string {
	if err != nil {
		return dto.NodeFailed.String()
	}
	return dto.NodeCompleted.String()
}

// SceneScopeFor 解析节点作用域：新执行模型下分支即节点（BranchID = NodeID），
// 角色按 binding 与 entry 判定（与分支账号路由语义一致）。
func SceneScopeFor(deps Deps, nodeID string) dto.SceneScope {
	scope := dto.SceneScope{SceneID: nodeID, BranchID: nodeID}
	if deps.CurrentSceneScope != nil {
		scope = deps.CurrentSceneScope(nodeID)
		if scope.SceneID == "" {
			scope.SceneID = nodeID
		}
		if scope.BranchID == "" {
			scope.BranchID = nodeID
		}
	}
	if scope.Role == "" {
		scope.Role = model.RoleSubAgent
	}
	return scope
}

type nodePromptBlocksContextKey struct{}

// WithNodePromptBlocks 把节点级 PromptBlocks（目标 + 父证据 + 预算）注入 ctx。
func WithNodePromptBlocks(ctx context.Context, blocks []seelectx.PromptBlock) context.Context {
	if ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, nodePromptBlocksContextKey{}, append([]seelectx.PromptBlock(nil), blocks...))
}

// NodePromptBlocksFromContext 读取 ctx 中的节点级 PromptBlocks（拷贝）。
func NodePromptBlocksFromContext(ctx context.Context) []seelectx.PromptBlock {
	if ctx == nil {
		return nil
	}
	blocks, _ := ctx.Value(nodePromptBlocksContextKey{}).([]seelectx.PromptBlock)
	return append([]seelectx.PromptBlock(nil), blocks...)
}

// NodeSubagentSystemCharter 返回静态通用的子代理系统章程（同批并行子代理
// 逐字节相同，供 system 段共享前缀缓存）。
func NodeSubagentSystemCharter() string {
	return promptassets.SubagentSystemCharter()
}

// NodeSubagentTask 渲染单子代理的动态任务负载（NodeID/Goal/预算/父证据），
// 作为首条 user 消息发送。
func NodeSubagentTask(input SeelexNodeInput, budget NodeBudgetInfo, evidence *snapshot.ContextSnapshot) string {
	data := promptassets.SubagentData{
		Goal:            input.Input,
		NodeID:          input.ID,
		MaxLoops:        budget.MaxLoops,
		MaxOutputTokens: budget.MaxOutputTokens,
	}
	if evidence != nil {
		data.Evidence = evidence.Format()
	}
	return promptassets.SubagentTaskPrompt(data)
}

// NodeSubagentCharter 渲染子代理章程（Claude Code 风格结构化提示词：
// Role/Context/Task/Investigation/Constraints/Verification）。提示词正文
// 收录在 kernel/prompt/assets/assets/subagent/{charter,task}.md（不硬编码），
// Go 侧只提供运行时事实（goal/预算/节点 ID/父证据）。
func NodeSubagentCharter(input SeelexNodeInput, budget NodeBudgetInfo, evidence *snapshot.ContextSnapshot) string {
	return NodeSubagentSystemCharter() + "\n\n" + NodeSubagentTask(input, budget, evidence)
}

// MatchNodeSkills 按节点目标匹配 skill：skill 名称（含分词：code-impl →
// code/impl）或描述中的英文词出现在目标文本中即匹配。
func MatchNodeSkills(input string, skills []skill.Skill) []skill.Skill {
	haystack := strings.ToLower(input)
	matched := make([]skill.Skill, 0, len(skills))
	for _, s := range skills {
		needle := strings.ToLower(s.Name)
		if strings.Contains(haystack, needle) {
			matched = append(matched, s)
			continue
		}
		for _, part := range strings.FieldsFunc(needle, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}) {
			if len(part) >= 3 && strings.Contains(haystack, part) {
				matched = append(matched, s)
				goto next
			}
		}
		for _, word := range strings.Fields(s.Description) {
			w := strings.Trim(strings.ToLower(word), "，。！？.!?:;()（）\"'")
			if len(w) >= 3 && strings.Contains(haystack, w) {
				matched = append(matched, s)
				break
			}
		}
	next:
	}
	return matched
}
