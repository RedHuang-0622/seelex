package task_context

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

const (
	activeSkillVersion = "installed-v1"
	// ActiveSkillMarker 是激活技能正文事件的内部标记，与
	// context_runtime.ActiveSkillPrefix 同源字符串（task_context 不反向依赖
	// context_runtime）。它是一条 append-only 的 internal user 轮次，三件事的
	// 准确答法：
	//   - 落盘：**落**，但按 wire material 落——store 的
	//     providerRoleForEvent 对含本标记的行保持 user 角色（不折叠成 system），
	//     wire_assembler 以 user + Internal 回放 → resume 可回放、检索可回读；
	//   - 可见性：前端可见会话与「用户输入」视图里没有它（装配/存档/import 以
	//     IsActiveSkillContent 挡在可见会话之外，import 时跳过）；
	//   - 压缩：**会被压掉**。压缩窗口裁剪后正文从 wire 消失，同任务内再次
	//     skill_activate 不补写（去重基准是 ActiveSkills），只有运行态由投影
	//     重建的路径强制补写；长历史由压缩帧/会话存档检索承载。
	ActiveSkillMarker = "<!-- seelex:active-skill:v1 -->"
)

// ActivateTaskSkillsLocked 把请求级 skill 层投影进任务状态（调用方持有
// Core.ViewMu）。激活的技能正文以 internal 事件 append 进 transcript
// （append-only：同名同正文只落一次；后续轮次不再重建或改写）。
func (c *Coordinator) ActivateTaskSkillsLocked(state *TaskExecutionState, layers []dto.PromptLayer) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._ActivateTaskSkillsLocked(state, layers)
}

func (c *Coordinator) _ActivateTaskSkillsLocked(state *TaskExecutionState, layers []dto.PromptLayer) {
	if state == nil {
		return
	}
	st := c.sessionStateForTaskLocked(state)
	// append-only 去重基准 = 本任务既有激活记录（同名不再重复追加，避免同一
	// ReAct 循环内重复 skill_activate 产生重复指令正文）。不按 transcript 判重：
	// 上个任务遗留的同名技能事件属于历史轮次，新任务必须重新落一次自己的技能
	// 正文（跟随对话 append-only：正文出现在本任务激活时的 transcript 位置）。
	logged := make(map[string]struct{}, len(state.ActiveSkills))
	for _, active := range state.ActiveSkills {
		logged[active.SkillID] = struct{}{}
	}
	state.TrustedSkillLayers = append([]dto.PromptLayer(nil), layers...)
	state.ActiveSkills = make([]model.ActiveSkill, 0, len(layers))
	for _, layer := range layers {
		digest := sha256.Sum256([]byte(layer.Text))
		state.ActiveSkills = append(state.ActiveSkills, model.ActiveSkill{
			SkillID: layer.Name, Version: activeSkillVersion,
			ContentHash: hex.EncodeToString(digest[:]), Scope: "task",
			ActivatedAt: time.Now(), SourceEvent: st.transcriptSeq + 1,
		})
	}
	c.ensureActiveSkillEventsLocked(st, state.TrustedSkillLayers, logged)
	c.syncGoalSkillActiveLocked()
}

// ensureActiveSkillEventsLocked 只追加本任务尚未落盘的技能正文事件（logged 里
// 已存在的层名跳过）。事件作为 internal user 轮次进入 transcript（append-only：
// 每份正文只写一次，随定稿轮次作为稳定前缀缓存；压缩窗口裁剪后技能随旧轮次
// 自然消失，长历史由压缩帧/会话存档检索）。
func (c *Coordinator) ensureActiveSkillEventsLocked(st *sessionTaskRuntime, layers []dto.PromptLayer, logged map[string]struct{}) {
	for _, layer := range layers {
		text := strings.TrimSpace(layer.Text)
		if text == "" {
			continue
		}
		if logged != nil {
			if _, dup := logged[layer.Name]; dup {
				continue
			}
		}
		c.appendTranscriptEventLocked(st, model.TranscriptEvent{
			Role:    "user",
			Content: ActiveSkillMarker + "\n## Trusted Active Skill: " + layer.Name + "\n" + text,
		})
	}
}

// SyncGoalSkillActiveLocked 把任务级 skill 集投影到 lock-free 可见性值
// （Runtime.VisibleTools 消费；调用方持有 Core.ViewMu）。
func (c *Coordinator) SyncGoalSkillActiveLocked() {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._SyncGoalSkillActiveLocked()
}

func (c *Coordinator) _SyncGoalSkillActiveLocked() {
	c.syncGoalSkillActiveLocked()
}

func (c *Coordinator) syncGoalSkillActiveLocked() {
	c.goalSkillActive.Store(c.goalSkillActiveForLocked(c.activeSessionIDLocked()))
}

// AppendTranscriptEventLocked 追加一条 append-only transcript 事件（seq 自增；
// 调用方持有 Core.ViewMu）。事件归属会话由 event.TaskID 反查，缺省活跃会话。
func (c *Coordinator) AppendTranscriptEventLocked(event model.TranscriptEvent) model.TranscriptEvent {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._AppendTranscriptEventLocked(event)
}

func (c *Coordinator) _AppendTranscriptEventLocked(event model.TranscriptEvent) model.TranscriptEvent {
	st := c.activeSessionLocked()
	if event.TaskID != "" {
		if byRequest := c.sessionForRequestLocked(event.TaskID); byRequest != nil {
			st = byRequest
		}
	}
	// S19/D8：给模型看的内部材料（检查点渲染正文等）由生产方置
	// wire_material=true；否则重启后 internal 行进不了装配。
	if event.Kind == model.TranscriptEventKindInternal {
		event.WireMaterial = true
	}
	return c.appendTranscriptEventLocked(st, event)
}

// AppendTranscriptEventForLocked 追加一条指定会话的 transcript 事件（调用
// 方持有 Core.ViewMu；hook 等显式会话路径用）。
func (c *Coordinator) AppendTranscriptEventForLocked(sessionID string, event model.TranscriptEvent) model.TranscriptEvent {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._AppendTranscriptEventForLocked(sessionID, event)
}

// RoleRoundFor 返回指定会话当前的群聊轮次（user 行开启新 round；未开轮 = 0）。
// 调用方持有 Core.ViewMu。可见会话投影用它盖 round_id：与 transcript 的 R4
// 排序键同源，不另起一套编号，前端 R 徽标因此不会与事件行错位。
func (c *Coordinator) RoleRoundFor(sessionID string) uint64 {
	if c == nil {
		return 0
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.sessionStateLocked(sessionID).roleRoundID
}

// RetainedWindowFirstEventSeqFor 返回当前上下文保留窗口的首个事件序号。
//
// ContextRetainedFrom 是 transcript 数组下标，不是 EventSeq；消息可编辑性必须
// 使用这里换算后的序号。ok=false 表示整个 transcript 都已进入压缩前缀，当前
// 没有可编辑的保留窗口。未压缩会话返回 (0,true)。
func (c *Coordinator) RetainedWindowFirstEventSeqFor(sessionID string) (uint64, bool) {
	if c == nil {
		return 0, true
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	st := c.sessionStateLocked(sessionID)
	if st.taskExecution == nil {
		return 0, true
	}
	retainedFrom := st.taskExecution.ContextRetainedFrom
	if retainedFrom <= 0 {
		// 有成功压缩记录却推不出保留起点时，冷加载的尾部窗口可能不包含压缩
		// 边界。此时不能把 0 当成“未压缩”放行旧消息。
		for _, compaction := range st.taskExecution.ContextCompactions {
			if !compaction.Failed {
				return 0, false
			}
		}
		return 0, true
	}
	if retainedFrom < len(st.transcript) {
		return st.transcript[retainedFrom].Seq, true
	}
	if retainedFrom == len(st.transcript) {
		return 0, false
	}
	// 下标超出当前 transcript 是状态失配；宁可不给编辑入口，也不猜边界。
	return 0, false
}

// LatestTranscriptSeqFor 返回指定会话 transcript 的最新事件序号（空为 0）。
// 它是消息编辑 CAS 的会话级令牌，不受进程目录 revision 影响。
func (c *Coordinator) LatestTranscriptSeqFor(sessionID string) uint64 {
	if c == nil {
		return 0
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	transcript := c.sessionStateLocked(sessionID).transcript
	if len(transcript) == 0 {
		return 0
	}
	return transcript[len(transcript)-1].Seq
}

// SeedTranscriptSeqFor 把指定会话的内存 transcript 序号基线抬到既有事件
// 的最大序号（只增不减，幂等）。fork 子会话专用：子会话的磁盘快照继承了
// 父会话的事件序号区间，而内存状态可能没有任何基线（子引擎冷启动为空、
// 没有可导入的引擎历史），此时子会话自己产生的事件会从 seq 1 起算并与
// 继承区间**重叠**；落盘时 mergeTranscriptEventsBySeq 按 seq 覆盖，导致
// 顺序错乱、子会话自己的消息被旧行顶掉（2026-09-11 TC-A2-01 回归）。
//
// 只对齐序号基线，不复制内容——基线内容仍由落盘快照承载。
func (c *Coordinator) SeedTranscriptSeqFor(sessionID string, seq uint64) {
	if c == nil || strings.TrimSpace(sessionID) == "" || seq == 0 {
		return
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	st := c.sessionStateLocked(sessionID)
	if st.transcriptSeq < seq {
		st.transcriptSeq = seq
	}
}

func (c *Coordinator) _AppendTranscriptEventForLocked(sessionID string, event model.TranscriptEvent) model.TranscriptEvent {
	st := c.sessionStateLocked(sessionID)
	return c.appendTranscriptEventLocked(st, event)
}

// ImportEngineHistoryAsTranscriptLocked 把引擎既有历史导入活跃会话
// transcript（装配期/恢复路径；调用方持有 Core.ViewMu）。
func (c *Coordinator) ImportEngineHistoryAsTranscriptLocked(history []contract.EngineMessage) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._ImportEngineHistoryAsTranscriptLocked(history)
}

func (c *Coordinator) _ImportEngineHistoryAsTranscriptLocked(history []contract.EngineMessage) {
	st := c.activeSessionLocked()
	c.importEngineHistoryLocked(st, history)
}

func (c *Coordinator) importEngineHistoryLocked(st *sessionTaskRuntime, history []contract.EngineMessage) {
	for _, message := range history {
		if message.Role == "system" || c.isInternalContent(message.Content) {
			continue
		}
		event := model.TranscriptEvent{
			Role: message.Role, ReasoningContent: message.ReasoningContent, Content: message.Content,
			ToolCallID: message.ToolCallID, Name: message.Name,
		}
		if event.Role == "tool" && c.isOversized(event.Content, defaultToolResultLimit()) {
			stored := c.storeToolResultLocked(st, event.Name, event.Content)
			event.Content = c.oversizedWarning(event.Name, stored.Ref)
			event.ResultRef = stored.Ref
			st.resultRefsByToolCallID[event.ToolCallID] = stored.Ref
		}
		for _, call := range message.ToolCalls {
			event.ToolCalls = append(event.ToolCalls, model.TranscriptToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments})
		}
		c.appendTranscriptEventLocked(st, event)
	}
}

// applyTranscriptRoleFieldsLocked 给消息行盖群聊角色归属与排序键（R4）：
// user 行开启新 round；assistant/tool 行归 main；role_session_id 默认取本
// 会话 ID。显式已填字段不覆盖，给未来 agent-team 生产者留入口。
func (c *Coordinator) applyTranscriptRoleFieldsLocked(st *sessionTaskRuntime, event *model.TranscriptEvent) {
	if event.RoleName == "" {
		switch {
		case event.Role == "system":
			event.RoleName = "system"
		case event.Kind == model.TranscriptEventKindInternal:
			// internal/context 行是任务/plan/goal/subagent 状态材料，不是
			// 用户输入；provider role 仍走标准 role，逻辑归属登记为 system。
			event.RoleName = "system"
		case event.Role == "internal_user" || event.Role == "context":
			event.RoleName = "system"
		case event.Role == "user":
			event.RoleName = "user"
		case event.Role == "assistant" || event.Role == "tool":
			event.RoleName = "main"
		}
	}
	if event.RoleName == "" {
		return
	}
	if event.RoleSessionID == "" {
		event.RoleSessionID = st.sessionID
	}
	if event.RoundID == 0 {
		if event.RoleName == "user" {
			st.roleRoundID++
			st.roleUnitSeq = 0
		}
		event.RoundID = st.roleRoundID
	}
	st.roleUnitSeq++
	if event.UnitSeq == 0 {
		event.UnitSeq = st.roleUnitSeq
	}
}

func (c *Coordinator) appendTranscriptEventLocked(st *sessionTaskRuntime, event model.TranscriptEvent) model.TranscriptEvent {
	event.Kind = classifyTranscriptEventKind(event)
	c.applyTranscriptRoleFieldsLocked(st, &event)
	st.transcriptSeq++
	event.Seq = st.transcriptSeq
	if event.TaskID == "" && st.taskExecution != nil {
		event.TaskID = st.taskExecution.RequestID
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now()
	}
	event.TokenCount = c._CountTranscriptEvent(event)
	st.transcript = append(st.transcript, event)
	return event
}

// classifyTranscriptEventKind 返回事件的显式类别；调用方已标注 Kind 时原样保留，
// 否则按 Role/ToolCalls/内部标记回退，保证轨迹多线谱在旧事件上也有稳定分类。
func classifyTranscriptEventKind(event model.TranscriptEvent) string {
	if event.Kind != "" {
		return event.Kind
	}
	switch event.Role {
	case "user":
		if strings.HasPrefix(event.Content, "<!-- seelex:") {
			return model.TranscriptEventKindInternal
		}
		return model.TranscriptEventKindUserInput
	case "assistant":
		if len(event.ToolCalls) > 0 {
			return model.TranscriptEventKindToolCall
		}
		return model.TranscriptEventKindLLM
	case "tool":
		return model.TranscriptEventKindToolOutput
	case "system":
		return model.TranscriptEventKindSystem
	case "error":
		return model.TranscriptEventKindError
	default:
		return model.TranscriptEventKindNotice
	}
}

// CountTranscriptEvent 估算一条 transcript 事件的 token 数。
func (c *Coordinator) CountTranscriptEvent(event model.TranscriptEvent) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._CountTranscriptEvent(event)
}

func (c *Coordinator) _CountTranscriptEvent(event model.TranscriptEvent) int {
	message := contract.EngineMessage{
		Role: event.Role, ReasoningContent: event.ReasoningContent, Content: event.Content,
		ContentSet: true, ToolCallID: event.ToolCallID, Name: event.Name,
	}
	for _, call := range event.ToolCalls {
		message.ToolCalls = append(message.ToolCalls, contract.EngineToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments})
	}
	return c.tokenCounter.CountMessage(message)
}

// RecordLLMComplete 记录一次 LLM 完成（真实 usage 校准 + assistant 事件；
// 自行加锁）。ctx 携带会话 ID 时路由到对应会话。
func (c *Coordinator) RecordLLMComplete(ctx context.Context, info session.LLMInfo) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._RecordLLMComplete(ctx, info)
}

func (c *Coordinator) _RecordLLMComplete(ctx context.Context, info session.LLMInfo) {
	if info.Response == "" && len(info.ToolCalls) == 0 && info.Usage == nil {
		return
	}
	st := c.runtimeForContextLocked(ctx)
	state := st.taskExecution
	if state == nil {
		return
	}
	if info.Usage != nil {
		state.TokenAudit.ActualPromptTokens = info.Usage.PromptTokens
		state.TokenAudit.CachedInputTokens = info.Usage.CachedInputTokens
		state.TokenAudit.CacheCreationInputTokens = info.Usage.CacheCreationInputTokens
		state.TokenAudit.UpdatedAt = time.Now()
		// 用真实 usage 反馈校准估算因子（同一请求的估算与实际配对）。
		if counter, ok := c.tokenCounter.(*CalibratedTokenCounter); ok &&
			state.TokenAudit.EstimatedPromptTokens > 0 && info.Usage.PromptTokens > 0 {
			counter.Observe(state.TokenAudit.EstimatedPromptTokens, info.Usage.PromptTokens)
		}
	}
	if info.Response == "" && len(info.ToolCalls) == 0 {
		return
	}
	event := model.TranscriptEvent{Role: "assistant", Content: info.Response}
	for _, call := range info.ToolCalls {
		item := model.TranscriptToolCall{ID: call.ID, Name: call.Function.Name, Arguments: call.Function.Arguments}
		event.ToolCalls = append(event.ToolCalls, item)
		st.pendingProviderCalls = append(st.pendingProviderCalls, item)
	}
	c.appendTranscriptEventLocked(st, event)
}

// BackfillAssistantReasoning 在聊天回合结束后，用引擎历史中的 assistant
// 消息补齐 transcript 事件的推理草稿。原因：LoopHooks 的 LLMInfo 不携带
// reasoning（Seele 只回传 Response/ToolCalls/Usage），推理只在引擎历史
// assistant 消息上可见；若不回填，record/transcript 落盘后草稿丢失，重启
// 恢复的轨迹只剩工具痕迹（2026-09-08 实测：live reasoning=555/194 →
// store=0）。匹配以归一化 content + tool call ID 集合为准。
func (c *Coordinator) BackfillAssistantReasoning(sessionID string, history []contract.EngineMessage) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._BackfillAssistantReasoning(sessionID, history)
}

type reasoningCandidate struct {
	content   string
	reasoning string
	callIDs   map[string]bool
}

func (c *Coordinator) _BackfillAssistantReasoning(sessionID string, history []contract.EngineMessage) int {
	st := c.sessionStateLocked(sessionID)
	var candidates []reasoningCandidate
	for _, message := range history {
		if message.Role != "assistant" || strings.TrimSpace(message.ReasoningContent) == "" {
			continue
		}
		candidate := reasoningCandidate{
			content:   normalizeReasoningContent(message.Content),
			reasoning: message.ReasoningContent,
			callIDs:   make(map[string]bool, len(message.ToolCalls)),
		}
		for _, call := range message.ToolCalls {
			candidate.callIDs[call.ID] = true
		}
		candidates = append(candidates, candidate)
	}
	if len(candidates) == 0 {
		return 0
	}
	backfilled := 0
	for index := range st.transcript {
		event := &st.transcript[index]
		if event.Role != "assistant" || strings.TrimSpace(event.ReasoningContent) != "" {
			continue
		}
		candidate := findReasoningCandidate(candidates, event)
		if candidate == nil {
			continue
		}
		event.ReasoningContent = candidate.reasoning
		event.TokenCount = c._CountTranscriptEvent(*event)
		backfilled++
		candidates = removeReasoningCandidate(candidates, candidate)
	}
	return backfilled
}

func findReasoningCandidate(candidates []reasoningCandidate, event *model.TranscriptEvent) *reasoningCandidate {
	eventIDs := make(map[string]bool, len(event.ToolCalls))
	for _, call := range event.ToolCalls {
		eventIDs[call.ID] = true
	}
	for index := range candidates {
		candidate := &candidates[index]
		if len(candidate.callIDs) != len(eventIDs) {
			continue
		}
		idsMatch := true
		for id := range eventIDs {
			if !candidate.callIDs[id] {
				idsMatch = false
				break
			}
		}
		if !idsMatch {
			continue
		}
		if len(eventIDs) > 0 {
			// 工具轮 assistant 的 content、reasoning_content 与 tool_calls 都属于
			// provider 实际模型输出。事件侧正文在工具钩子边界归位，引擎侧正文
			// 同样保留（DeepSeek 在模型输出结束位置落缓存单元）。调用 ID 已唯一
			// 确定迭代，内容比较不再承担区分职责，避免可见流缓冲的时序差异造成
			// 推理草稿回填失配。
			if candidate.content != "" && candidate.content != normalizeReasoningContent(event.Content) {
				continue
			}
			return candidate
		}
		if normalizeReasoningContent(event.Content) != candidate.content {
			continue
		}
		return candidate
	}
	return nil
}

func removeReasoningCandidate(candidates []reasoningCandidate, target *reasoningCandidate) []reasoningCandidate {
	for index := range candidates {
		if &candidates[index] == target {
			return append(candidates[:index], candidates[index+1:]...)
		}
	}
	return candidates
}

func normalizeReasoningContent(content string) string {
	content = strings.TrimSpace(content)
	if content == "" || strings.HasPrefix(content, "<!-- seelex:") ||
		strings.HasPrefix(content, "[Seelex recovery note:") {
		return ""
	}
	return content
}

// AttributeToolNarrationLocked 把迭代说明正文归位到**产生它的那一次迭代**的
// assistant(tool_calls) 事件上（2026-09-11 归属修复；调用方持有 Core.ViewMu）。
//
// 背景：工具轮正文同时是 provider 模型输出和可见视图的一部分；引擎历史保留
// 正文后，durable 记录也必须按迭代写入相同文本，跨轮重投影才能完整命中
// DeepSeek 的模型输出缓存单元。归位必须**按迭代**进行：streamed 是本次请求
// 截至当前的可见流式正文（视图里同一条
// assistant 消息的累积），attributed 是本轮已经归位到 transcript 的前缀，二者
// 之差即这一迭代新增的说明文本。
//
// 旧实现（回合收尾 mergeStreamedToolNarration → 本域）是"事后填充"：候选 =
// 整个会话视图里的全部 assistant 正文，填充时从 transcript 头部找第一个空事件
// —— 每多一轮，叙述就再往更早的轮次上叠一层，最终每个工具轮事件的正文都属于
// 别的轮次（见
// docs/research/2026-09-11-seelex-vs-codex-context-strategy-control-group.md §4；
// 守卫用例 TestToolNarrationStaysWithOwningIteration）。
//
// 保守策略：streamed 不以已归位前缀开头时**不写**（视图滞后 / 跨请求混入）——
// 宁可缺正文，不可写错轮次：写错会让 record 与重启恢复把别的迭代的说明挂到本
// 工具调用上。已有正文的事件不覆盖（不做事后改写）。
func (c *Coordinator) AttributeToolNarrationLocked(sessionID string, call model.TranscriptToolCall, streamed string) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._AttributeToolNarration(sessionID, call, streamed)
}

func (c *Coordinator) _AttributeToolNarration(sessionID string, call model.TranscriptToolCall, streamed string) bool {
	if streamed == "" {
		return false
	}
	st := c.sessionStateLocked(sessionID)
	if st == nil {
		return false
	}
	index := emptyToolCallEventIndex(st.transcript, c.matchingPendingCallIDLocked(st, call))
	if index < 0 {
		return false
	}
	narration, ok := iterationNarrationDelta(st.transcript, index, streamed)
	if !ok || narration == "" {
		return false
	}
	event := &st.transcript[index]
	event.Content = narration
	event.TokenCount = c._CountTranscriptEvent(*event)
	return true
}

// matchingPendingCallIDLocked 返回本轮宣告里与该工具调用匹配的**框架真实调用
// ID**：匹配规则与 EnsureToolCallTranscriptLocked / RecordToolTranscriptLocked
// 完全一致（工具名 + 参数；pendingProviderCalls 只在此刻尚未被结果消费掉）。
// 桥接层传入的 ID 是合成值（Seele 的 ToolCallInfo 不带 call ID），而 transcript
// 宣告事件用的是框架的真实 ID —— 不解析就找不到要归位的事件。
func (c *Coordinator) matchingPendingCallIDLocked(st *sessionTaskRuntime, call model.TranscriptToolCall) string {
	for _, pending := range st.pendingProviderCalls {
		if call.ID != "" && pending.ID == call.ID && pending.Name == call.Name {
			return call.ID
		}
	}
	for _, pending := range st.pendingProviderCalls {
		if pending.Name != call.Name || (call.Arguments != "" && pending.Arguments != call.Arguments) {
			continue
		}
		return pending.ID
	}
	return call.ID
}

// emptyToolCallEventIndex 返回承载指定工具调用、且正文为空的 assistant 事件
// 下标（-1 = 不存在，或该调用的事件已有正文 —— 已有正文不覆盖）。
func emptyToolCallEventIndex(events []model.TranscriptEvent, callID string) int {
	for index := range events {
		event := events[index]
		if event.Role != "assistant" || len(event.ToolCalls) == 0 {
			continue
		}
		if strings.TrimSpace(event.Content) != "" {
			continue
		}
		for _, call := range event.ToolCalls {
			if call.ID == callID {
				return index
			}
		}
	}
	return -1
}

// iterationNarrationDelta 返回本次迭代新增的说明正文：streamed 去掉"本轮在
// target 之前已归位的事件正文"这一前缀。扫描以 transcript 的 user 事件为回合
// 边界（更早轮次的叙述不属于本次请求）；streamed 不以前缀开头时 ok=false。
func iterationNarrationDelta(events []model.TranscriptEvent, target int, streamed string) (string, bool) {
	attributed := ""
	for index := target - 1; index >= 0; index-- {
		event := events[index]
		if event.Role == "user" {
			break
		}
		if event.Role == "assistant" && len(event.ToolCalls) > 0 {
			attributed = event.Content + attributed
		}
	}
	if !strings.HasPrefix(streamed, attributed) {
		return "", false
	}
	return streamed[len(attributed):], true
}

// ToolCallProjection 是工具调用在 transcript 与可见会话之间的共享身份：
// CallID 是 provider/框架的真实调用 id，MessageID 是冷投影会派出的稳定行 id。
// 实时行必须使用同一对坐标，否则整份刷新会把同一次调用当成两条消息。
type ToolCallProjection struct {
	CallID    string
	MessageID string
}

// ToolResultProjection 是工具结果事件的可见投影身份。
type ToolResultProjection struct {
	Content   string
	ResultRef string
	CallID    string
	MessageID string
}

// EnsureToolCallTranscriptLocked 保证工具调用宣告已入指定会话 transcript
// （缺失时补一条 assistant 事件；调用方持有 Core.ViewMu），并返回冷/热共享身份。
func (c *Coordinator) EnsureToolCallTranscriptLocked(sessionID, name, fallbackID, arguments string) ToolCallProjection {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._EnsureToolCallTranscriptLocked(sessionID, name, fallbackID, arguments)
}

func (c *Coordinator) _EnsureToolCallTranscriptLocked(sessionID, name, fallbackID, arguments string) ToolCallProjection {
	st := c.sessionStateLocked(sessionID)
	if fallbackID != "" {
		if call, ok := st.claimedProviderCalls[fallbackID]; ok {
			return ToolCallProjection{
				CallID: call.ID, MessageID: transcriptToolCallMessageID(st.transcript, call.ID),
			}
		}
	}
	for _, call := range st.pendingProviderCalls {
		if call.Name != name || call.Arguments != arguments || providerCallClaimedLocked(st, call.ID) {
			continue
		}
		if fallbackID != "" {
			st.claimedProviderCalls[fallbackID] = call
		}
		return ToolCallProjection{
			CallID: call.ID, MessageID: transcriptToolCallMessageID(st.transcript, call.ID),
		}
	}
	call := model.TranscriptToolCall{ID: fallbackID, Name: name, Arguments: arguments}
	st.pendingProviderCalls = append(st.pendingProviderCalls, call)
	if fallbackID != "" {
		st.claimedProviderCalls[fallbackID] = call
	}
	event := c.appendTranscriptEventLocked(st, model.TranscriptEvent{Role: "assistant", ToolCalls: []model.TranscriptToolCall{call}})
	return ToolCallProjection{CallID: call.ID, MessageID: transcriptToolCallMessageID([]model.TranscriptEvent{event}, call.ID)}
}

func providerCallClaimedLocked(st *sessionTaskRuntime, callID string) bool {
	for _, claimed := range st.claimedProviderCalls {
		if claimed.ID == callID {
			return true
		}
	}
	return false
}

// transcriptToolCallMessageID mirrors ProjectConversationEvents: one assistant
// transcript event carrying a tool-calls batch expands to one visible row per
// call with the event sequence and batch index encoded in the row identity.
func transcriptToolCallMessageID(events []model.TranscriptEvent, callID string) string {
	if callID == "" {
		return ""
	}
	for eventIndex := len(events) - 1; eventIndex >= 0; eventIndex-- {
		event := events[eventIndex]
		for callIndex, call := range event.ToolCalls {
			if call.ID == callID {
				return fmt.Sprintf("message-%d-%d", event.Seq, callIndex)
			}
		}
	}
	return ""
}

// RecordToolTranscriptLocked 记录指定会话工具结果事件（错误呈现/超限引用；
// 返回可见内容与结果引用；调用方持有 Core.ViewMu）。
func (c *Coordinator) RecordToolTranscriptLocked(sessionID, name, fallbackID, arguments, result string, toolErr error) (string, string) {
	projection := c.RecordToolTranscriptProjectionLocked(sessionID, name, fallbackID, arguments, result, toolErr)
	return projection.Content, projection.ResultRef
}

// RecordToolTranscriptProjectionLocked 与 RecordToolTranscriptLocked 同义，但把
// canonical call id 与 result 的 transcript message id 一并返回给实时投影。
func (c *Coordinator) RecordToolTranscriptProjectionLocked(sessionID, name, fallbackID, arguments, result string, toolErr error) ToolResultProjection {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._RecordToolTranscriptProjectionLocked(sessionID, name, fallbackID, arguments, result, toolErr)
}

func (c *Coordinator) _RecordToolTranscriptProjectionLocked(sessionID, name, fallbackID, arguments, result string, toolErr error) ToolResultProjection {
	st := c.sessionStateLocked(sessionID)
	callID := fallbackID
	claimed := false
	if claimedCall, ok := st.claimedProviderCalls[fallbackID]; ok {
		callID = claimedCall.ID
		claimed = true
		delete(st.claimedProviderCalls, fallbackID)
		for index, call := range st.pendingProviderCalls {
			if call.ID == claimedCall.ID {
				st.pendingProviderCalls = append(st.pendingProviderCalls[:index], st.pendingProviderCalls[index+1:]...)
				break
			}
		}
	}
	if !claimed {
		for index, call := range st.pendingProviderCalls {
			if call.Name != name || (arguments != "" && call.Arguments != arguments) {
				continue
			}
			callID = call.ID
			st.pendingProviderCalls = append(st.pendingProviderCalls[:index], st.pendingProviderCalls[index+1:]...)
			break
		}
	}
	content := result
	// providerContent 非空 = 该事件的 wire 正文与视图呈现不同，必须分开记录。
	providerContent := ""
	resultRef := ""
	if toolErr != nil {
		content = c.presentToolError(name, toolErr)
		providerContent = frameworkToolErrorContent(toolErr)
	} else if c.isOversized(result, defaultToolResultLimit()) {
		stored := c.storeToolResultLocked(st, name, result)
		resultRef = stored.Ref
		content = c.oversizedWarning(name, resultRef)
		// wire 上框架 ToolResultProcessor 用的是内存归档器的引用形状
		// （model.WireToolResultRef(callID)）；记录侧归档引用是 "tr-<digest>"。
		// 两者只差引用，文本其余部分同款（见 seelexctx/processor.go
		// OversizedToolResultWarning 与框架 session/loop.go 的
		// toolResultProcessor.Process 调用）。两者都必须如实保存，不能合并。
		providerContent = c.oversizedWarning(name, model.WireToolResultRef(callID))
		st.resultRefsByToolCallID[callID] = resultRef
	}
	event := c.appendTranscriptEventLocked(st, model.TranscriptEvent{
		Role: "tool", Content: content, ProviderContent: providerContent,
		ToolCallID: callID, Name: name, ResultRef: resultRef,
	})
	return ToolResultProjection{
		Content: content, ResultRef: resultRef, CallID: callID,
		MessageID: fmt.Sprintf("message-%d", event.Seq),
	}
}

// frameworkToolErrorContent 返回框架在 wire 上为**失败工具**发出的正文：
// `{"error": %q}`。框架 `session/loop.go` 在 OnToolComplete 之后执行
// `out = fmt.Sprintf("{\"error\": %q}", dErr.Error())`，ToolResultProcessor
// 对错误结果原样透传（seelexctx/processor.go Process：`result.Err != nil` →
// `ToolResultView{Content: result.Raw}`）。因此 wire 上是这段 JSON，而不是应用
// 的分类呈现文本。记录侧按原样保存「已发出字节」，呈现文本（注入的 PresentToolError）
// 只留给视图。
//
// 与框架的这处字节级耦合由全链路 mock-provider 用例
// （prefix_invariant_fullchain_test.go
// ::TestFullChainPrefixInvariantToolErrorAcrossTurns，录真实 wire 字节）守卫：
// 框架若改这里的形状，该用例先红——不要只改断言、要同步这里。
func frameworkToolErrorContent(err error) string {
	if err == nil {
		return ""
	}
	return `{"error": ` + strconv.Quote(err.Error()) + `}`
}

// defaultToolResultLimit 返回工具结果字符预算（seelex.yaml limits 段
// max_tool_result_chars，出厂默认 60000）。
func defaultToolResultLimit() int {
	return limit.Get().MaxToolResultChars
}

// DefaultToolResultLimit 返回工具结果字符预算（导出面；根包兼容包装用）。
func DefaultToolResultLimit() int {
	return defaultToolResultLimit()
}

// StoreToolResultLocked 把超限工具结果以引用形式存储（活跃会话；内容 +
// 摘要元数据）。
func (c *Coordinator) StoreToolResultLocked(name, content string) model.StoredToolResult {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._StoreToolResultLocked(name, content)
}

func (c *Coordinator) _StoreToolResultLocked(name, content string) model.StoredToolResult {
	st := c.activeSessionLocked()
	return c.storeToolResultLocked(st, name, content)
}

// StoreToolResultForLocked 把超限工具结果以引用形式存储到指定会话。
func (c *Coordinator) StoreToolResultForLocked(sessionID, name, content string) model.StoredToolResult {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._StoreToolResultForLocked(sessionID, name, content)
}

func (c *Coordinator) _StoreToolResultForLocked(sessionID, name, content string) model.StoredToolResult {
	return c.storeToolResultLocked(c.sessionStateLocked(sessionID), name, content)
}

func (c *Coordinator) storeToolResultLocked(st *sessionTaskRuntime, name, content string) model.StoredToolResult {
	digest := sha256.Sum256([]byte(name + "\x00" + content))
	digestText := hex.EncodeToString(digest[:])
	result := model.StoredToolResult{
		ToolResultRef: model.ToolResultRef{
			Ref: "tr-" + digestText[:24], Tool: name, Digest: "sha256:" + digestText,
			Size: len([]byte(content)), TokenCount: c.tokenCounter.CountText(content), CreatedAt: time.Now(),
		},
		Content: content,
	}
	for _, existing := range st.toolResultRefs {
		if existing.Ref == result.Ref {
			return result
		}
	}
	st.toolResultRefs = append(st.toolResultRefs, result.ToolResultRef)
	st.pendingToolResults = append(st.pendingToolResults, result)
	return result
}

// EnsureFinalAssistantTranscript 在请求结束时补一条可见 assistant 终态事件
// （去重；自行加锁；requestID 反查会话）。
func (c *Coordinator) EnsureFinalAssistantTranscript(requestID, content string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._EnsureFinalAssistantTranscript(requestID, content)
}

func (c *Coordinator) _EnsureFinalAssistantTranscript(requestID, content string) {
	content = strings.TrimSpace(content)
	if content == "" {
		return
	}
	st := c.sessionForRequestLocked(requestID)
	if st == nil {
		st = c.activeSessionLocked()
	}
	if state := st.taskExecution; state == nil || state.RequestID != requestID {
		return
	}
	if len(st.transcript) > 0 {
		last := st.transcript[len(st.transcript)-1]
		if last.TaskID == requestID && last.Role == "assistant" && last.Content == content && len(last.ToolCalls) == 0 {
			return
		}
	}
	c.appendTranscriptEventLocked(st, model.TranscriptEvent{TaskID: requestID, Role: "assistant", Content: content})
}

// sessionStateForTaskLocked 返回任务状态所属会话的运行时（调用方持有
// Core.ViewMu）。
func (c *Coordinator) sessionStateForTaskLocked(state *TaskExecutionState) *sessionTaskRuntime {
	if state != nil {
		if st := c.sessionForRequestLocked(state.RequestID); st != nil {
			return st
		}
	}
	return c.activeSessionLocked()
}

// TaskProjectionLocked 构建指定会话任务的权威投影（会话归档用；调用方持有
// Core.ViewMu）。
func (c *Coordinator) TaskProjectionLocked(sessionID string) *model.TaskContextProjection {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._TaskProjectionLocked(sessionID)
}

func (c *Coordinator) _TaskProjectionLocked(sessionID string) *model.TaskContextProjection {
	st := c.sessionStateLocked(sessionID)
	state := st.taskExecution
	if state == nil {
		return nil
	}
	projectID := ""
	if c.Snapshot.CurrentWorkspace != nil {
		projectID = c.Snapshot.CurrentWorkspace.ID
	}
	checkpoint := c.buildTaskCheckpointLocked(st, state)
	objectiveRef := ""
	if checkpoint.CoversEventRange.Start != 0 {
		objectiveRef = fmt.Sprintf("event:%d", checkpoint.CoversEventRange.Start)
	}
	return &model.TaskContextProjection{
		SchemaVersion: model.TaskContextProjectionSchemaVersion,
		ProjectID:     projectID, SessionID: sessionID, TaskID: state.RequestID,
		Status: state.Status.String(), ObjectiveRef: objectiveRef,
		ActiveSkills: append([]model.ActiveSkill(nil), state.ActiveSkills...), ActivePlan: c._ActivePlanProjectionLocked(),
		Checkpoint: checkpoint, TokenAudit: state.TokenAudit, UpdatedAt: time.Now(),
	}
}

// BuildTaskCheckpointLocked 构建任务 checkpoint（调用方持有 Core.ViewMu）。
func (c *Coordinator) BuildTaskCheckpointLocked(state *TaskExecutionState) model.TaskCheckpoint {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._BuildTaskCheckpointLocked(state)
}

func (c *Coordinator) _BuildTaskCheckpointLocked(state *TaskExecutionState) model.TaskCheckpoint {
	st := c.sessionStateForTaskLocked(state)
	return c.buildTaskCheckpointLocked(st, state)
}

func (c *Coordinator) buildTaskCheckpointLocked(st *sessionTaskRuntime, state *TaskExecutionState) model.TaskCheckpoint {
	checkpoint := model.TaskCheckpoint{}
	if state.InheritedCheckpoint != nil {
		checkpoint = CloneTaskCheckpoint(*state.InheritedCheckpoint)
	}
	checkpoint.Version = state.ContextVersion
	checkpoint.CoversEventRange = extendEventRange(checkpoint.CoversEventRange, eventRangeForTask(st.transcript, state.RequestID))
	checkpoint.UpdatedAt = time.Now()
	keys := make([]string, 0, len(state.checkpoints))
	for key := range state.checkpoints {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		node := state.checkpoints[key]
		record := fmt.Sprintf("node=%s status=%s", node.NodeKey, node.Status)
		switch node.Status {
		case model.NodeCompleted.String():
			checkpoint.CompletedWork = AppendUniqueStrings(checkpoint.CompletedWork, record)
		case model.NodeFailed.String(), model.NodeAborted.String(), model.NodeCanceled.String(), model.NodePanicked.String():
			checkpoint.Failures = AppendUniqueStrings(checkpoint.Failures, record+boundedFailure(node.Failure))
		default:
			checkpoint.PendingWork = AppendUniqueStrings(checkpoint.PendingWork, record)
		}
		checkpoint.ChangedFiles = AppendUniqueStrings(checkpoint.ChangedFiles, node.ChangedFiles...)
		checkpoint.Artifacts = AppendUniqueStrings(checkpoint.Artifacts, node.Artifacts...)
	}
	if state.Terminal != nil {
		checkpoint.Artifacts = AppendUniqueStrings(checkpoint.Artifacts, state.Terminal.Artifacts...)
		checkpoint.Decisions = AppendUniqueStrings(checkpoint.Decisions, state.Terminal.DecisionQuestion)
	}
	for _, event := range st.transcript {
		if event.TaskID == state.RequestID && event.ResultRef != "" {
			checkpoint.ToolResultRefs = AppendUniqueStrings(checkpoint.ToolResultRefs, event.ResultRef)
		}
	}
	return checkpoint
}

func extendEventRange(existing, current model.EventRange) model.EventRange {
	if existing.Start == 0 {
		return current
	}
	if current.Start == 0 {
		return existing
	}
	if current.Start < existing.Start {
		existing.Start = current.Start
	}
	if current.End > existing.End {
		existing.End = current.End
	}
	return existing
}

func boundedFailure(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return " failure=" + BoundedEvidence(value)
}

func eventRangeForTask(events []model.TranscriptEvent, taskID string) model.EventRange {
	rangeForTask := model.EventRange{}
	for _, event := range events {
		if event.TaskID != taskID {
			continue
		}
		if rangeForTask.Start == 0 {
			rangeForTask.Start = event.Seq
		}
		rangeForTask.End = event.Seq
	}
	return rangeForTask
}

// AppendUniqueStrings 追加去重后的非空字符串。
func AppendUniqueStrings(values []string, incoming ...string) []string {
	for _, value := range incoming {
		value = strings.TrimSpace(value)
		if value != "" && !ContainsString(values, value) {
			values = append(values, value)
		}
	}
	return values
}

// ActivePlanProjectionLocked 返回活跃会话当前激活 Plan 的只读投影（调用方
// 持有 Core.ViewMu）。
func (c *Coordinator) ActivePlanProjectionLocked() *model.ActivePlanProjection {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ActivePlanProjectionLocked()
}

func (c *Coordinator) _ActivePlanProjectionLocked() *model.ActivePlanProjection {
	st := c.activeSessionLocked()
	return ActivePlanProjection(c.Snapshot.Runtime.Plan, st.activePlanID, st.planSequence)
}

func (c *Coordinator) restoreTaskProjectionLocked(st *sessionTaskRuntime, restored RestoredTaskState, sessionID string) {
	projection := restored.Projection
	c.prompt.ClearSkillLayers()
	if projection == nil {
		// 没有 projection **不等于**没有会话上下文事实：record.Execution.Task 里的
		// 压缩栈同样要落回 st.taskExecution，否则 VisibleTaskStateFor 恒 nil（右栏
		// 「上下文压缩」为空），下一次落盘（sessionRecordLocked → TaskStateFor）
		// 还会把 record 里的压缩历史写成空——磁盘上的历史被不可逆抹掉。
		//
		// 只在**确有压缩记录**时才造这份状态：记录为空时保持"无 projection 即无任务
		// 面"的旧行为，不凭空造一个任务面（冷读基线不因此改变）。
		if len(restored.ContextCompactions) == 0 {
			st.taskExecution = nil
			st.taskService = nil
			c.syncGoalSkillActiveLocked()
			return
		}
		state := NewTaskExecutionState("", sessionMaintenanceObjective(st.transcript), c.prompt.CurrentEffort())
		// 冷恢复后的会话没有在飞回合：状态取 StatusIdle、请求身份留空，不伪造一个
		// 已在进程重启时消失的回合身份（与 BeginSessionContextMaintenanceLocked 为
		// 冷加载会话建的"上下文状态"同一口径）。
		state.Status = model.TurnIdle
		state.ContextCompactions = append([]model.ContextCompaction(nil), restored.ContextCompactions...)
		state.ContextRetainedFrom = restored.ContextRetainedFrom
		// 上下文版本：projection 缺失时没有权威的 checkpoint 版本，但每条压缩记录
		// 都带着压缩那一刻的版本（record[].Version = 当时的 state.ContextVersion）。
		// 取最大值作**已确证达到过的下界**——至少不把版本号退回 1 而与既有记录重号；
		// 真值可能更高，这里不编。
		for _, compaction := range state.ContextCompactions {
			if compaction.Version > state.ContextVersion {
				state.ContextVersion = compaction.Version
			}
		}
		st.taskExecution = state
		st.taskService = newTaskService(sessionID, c, state, c.queuedInputRefs)
		c.syncGoalSkillActiveLocked()
		return
	}
	objective := c.resolveObjectiveRefLocked(st, projection.ObjectiveRef)
	if objective == "" {
		objective = strings.TrimSpace(restored.FallbackObjective)
	}
	state := NewTaskExecutionState(projection.TaskID, objective, c.prompt.CurrentEffort())
	state.Status = TurnStatusOfRecord(projection.Status)
	state.ContextVersion = projection.Checkpoint.Version
	if state.ContextVersion == 0 {
		state.ContextVersion = 1
	}
	// 会话上下文事实（压缩栈 / 保留窗口起点）从 record 还原：它们属于会话，不属于
	// 回合（2026-09-23 的进程内孪生见 continuationTaskExecutionState 的注释）。
	// 保留窗口起点推不出来时是 0——与"尚未压缩"同义，不会把不可见的前缀算错。
	state.ContextCompactions = append([]model.ContextCompaction(nil), restored.ContextCompactions...)
	state.ContextRetainedFrom = restored.ContextRetainedFrom
	checkpoint := CloneTaskCheckpoint(projection.Checkpoint)
	if HasSubstantiveCheckpoint(checkpoint) {
		state.InheritedCheckpoint = &checkpoint
	}
	state.ActiveSkills = append([]model.ActiveSkill(nil), projection.ActiveSkills...)
	state.TokenAudit = projection.TokenAudit
	if frame := ActivePlanFrame(st.planStack, st.activePlanID); frame != nil {
		state.PlanArguments = frame.Arguments
	}
	for _, active := range projection.ActiveSkills {
		skill, ok := c.Deps.Skills.Get(active.SkillID)
		if !ok {
			continue
		}
		digest := sha256.Sum256([]byte(skill.Prompt))
		if hex.EncodeToString(digest[:]) != active.ContentHash {
			continue
		}
		layer := dto.PromptLayer{Kind: "skill", Name: skill.Name, Text: skill.Prompt}
		state.TrustedSkillLayers = append(state.TrustedSkillLayers, layer)
		c.prompt.PushSkillLayer(layer.Kind, layer.Name, layer.Text)
	}
	st.taskExecution = state
	// 恢复补讲：会话存档的 transcript 不含 internal 技能事件（存档层按
	// isInternalContent 过滤），恢复后把仍激活的技能正文补 append 一次到
	// transcript 尾部 —— 恢复会话的下一次装配即携带技能，且仍是 append-only
	// 单次写入（只追加，不改写既有定稿轮次）。logged=nil 强制补落（恢复的
	// transcript 已被整键重建，无同任务事件可判重）。
	c.ensureActiveSkillEventsLocked(st, state.TrustedSkillLayers, nil)
	// taskService 绑定**被恢复的那个会话**：恢复后台会话时用活跃会话 ID 会让 plan
	// 投影 reader 读到别人的 plan 栈（会话域重构的口径：按会话路由）。
	st.taskService = newTaskService(sessionID, c, state, c.queuedInputRefs)
	c.syncGoalSkillActiveLocked()
}

func (c *Coordinator) resolveObjectiveRefLocked(st *sessionTaskRuntime, objectiveRef string) string {
	const eventPrefix = "event:"
	if !strings.HasPrefix(objectiveRef, eventPrefix) {
		return strings.TrimSpace(objectiveRef)
	}
	sequence, err := strconv.ParseUint(strings.TrimPrefix(objectiveRef, eventPrefix), 10, 64)
	if err != nil {
		return ""
	}
	for _, event := range st.transcript {
		if event.Seq == sequence && event.Role == "user" {
			return event.Content
		}
	}
	return ""
}

// RecordContextCompactionLocked 记录一次上下文压缩（运行中任务，或回合已收尾
// 但来源为显式要求的压缩；调用方持有 Core.ViewMu；requestID 反查会话）。
func (c *Coordinator) RecordContextCompactionLocked(requestID string, compaction model.ContextCompaction) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._RecordContextCompactionLocked(requestID, compaction)
}

func (c *Coordinator) _RecordContextCompactionLocked(requestID string, compaction model.ContextCompaction) bool {
	st := c.sessionForRequestLocked(requestID)
	if st == nil {
		st = c.activeSessionLocked()
	}
	state := st.taskExecution
	if state == nil || state.RequestID != requestID {
		return false
	}
	// 记录门槛：任务执行中的压缩一律可记；显式压缩（/compact、compact_context）
	// 在回合已收尾时同样记——压缩确实发生了（引擎历史已换成有界 checkpoint 帧
	// 并按会话落盘），只因为"记录只在 Running 时写"就查无实据，前端便完全看不到
	// 压缩（2026-09-23 实测：回合之间的 /compact 必落 compacted_without_record）。
	// 自动路径保持原口径：收尾后不补记，避免把上一回合的收尾状态误标成
	// "该回合压缩过"。例外是**会话级维护身份**（SessionMaintenanceRequestPrefix）：
	// 它是被动压缩异步兑换（v2 Phase B）等维护动作的显式载体，不是上一回合的
	// 收尾状态残留——其 auto origin 记录放行，否则兑换落盘后冷恢复的
	// ContextRetainedFrom 还原链断裂。
	if state.Status != model.TurnProgressing && !model.ExplicitCompactionOrigin(compaction.Origin) &&
		!strings.HasPrefix(state.RequestID, SessionMaintenanceRequestPrefix) {
		return false
	}
	state.ContextCompactions = append(state.ContextCompactions, compaction)
	switch task := c.Snapshot.Task; {
	case task != nil && task.RequestID == requestID:
		task.ContextCompactions = append([]model.ContextCompaction(nil), state.ContextCompactions...)
		task.UpdatedAt = compaction.CompactedAt
	case task == nil && c.isActiveSessionLocked(st.sessionID):
		// 快照里还没有任务面（冷恢复后直接显式压缩等）：按内存状态重建，否则记录
		// 只活在内存里、前端依旧空白——用户 2026-09-23 报告"状态里看不到压缩帧"
		// 的直接来路之一。任务面已存在但属于别的请求时不覆盖（那是另一个会话的
		// 在飞回合，其状态面归它自己）。
		c.Snapshot.Task = c._TaskStateFor(st.sessionID)
	}
	return true
}

// LastContextCompactionFor 返回某会话任务执行面里**最后一次**上下文压缩记录的副本。
//
// 为什么单开这个口：CurrentTaskExecutionFor 返回的是**在飞的活状态**（拿到指针时锁已
// 释放），在锁外读它的 ContextCompactions 会和 RecordContextCompactionLocked 的
// append 撞同一个 slice 头 —— -race 实测（CI run 37108929291，显式 /compact 与回合内
// 自动压缩并发）：write 在本文件 1033 行、read 在 context_runtime/coordinator.go 337 行。
// 要读"最后一次记录"这类字段，走这里拿快照，别去解引用活状态。
func (c *Coordinator) LastContextCompactionFor(sessionID string) (model.ContextCompaction, bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	state := c._CurrentTaskExecutionFor(sessionID)
	if state == nil {
		return model.ContextCompaction{}, false
	}
	items := state.ContextCompactions
	if len(items) == 0 {
		return model.ContextCompaction{}, false
	}
	return items[len(items)-1], true
}

// SetTaskStateLocked 把任务可见状态写入快照（调用方持有 Core.ViewMu；requestID
// 反查会话）。非活跃会话（后台并行执行）跳过共享快照写入，避免污染活跃
// 会话投影；任务内部状态由调用方独立维护。
func (c *Coordinator) SetTaskStateLocked(requestID string, status model.TurnStatus, summary string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._SetTaskStateLocked(requestID, status, summary)
}

func (c *Coordinator) _SetTaskStateLocked(requestID string, status model.TurnStatus, summary string) {
	sessionID := c._SessionIDForRequest(requestID)
	if !c.isActiveSessionLocked(sessionID) {
		return
	}
	st := c.sessionStateLocked(sessionID)
	var compactions []model.ContextCompaction
	if taskState := st.taskExecution; taskState != nil && taskState.RequestID == requestID {
		compactions = append([]model.ContextCompaction(nil), taskState.ContextCompactions...)
	}
	c.Snapshot.Task = &model.TaskState{
		RequestID:          requestID,
		Status:             status,
		Summary:            strings.TrimSpace(summary),
		ContextCompactions: compactions,
		UpdatedAt:          time.Now(),
	}
}

// isActiveSessionLocked 判定会话是否为共享快照归属会话（调用方持有
// Core.ViewMu）。
func (c *Coordinator) isActiveSessionLocked(sessionID string) bool {
	return sessionID == c.Snapshot.Session.ID
}

// InterruptTaskLocked 把任务置为中断（快照 + 内部状态；调用方持有 Core.ViewMu）。
func (c *Coordinator) InterruptTaskLocked(requestID, summary string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._InterruptTaskLocked(requestID, summary)
}

func (c *Coordinator) _InterruptTaskLocked(requestID, summary string) {
	c._SetTaskStateLocked(requestID, model.TurnInterrupted, summary)
	st := c.sessionForRequestLocked(requestID)
	if st == nil {
		st = c.activeSessionLocked()
	}
	if state := st.taskExecution; state != nil && state.RequestID == requestID {
		state.Status = model.TurnInterrupted
	}
}

// FailTaskLocked 把任务置为失败（快照 + 内部状态；调用方持有 Core.ViewMu）。
func (c *Coordinator) FailTaskLocked(requestID, summary string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._FailTaskLocked(requestID, summary)
}

func (c *Coordinator) _FailTaskLocked(requestID, summary string) {
	c._SetTaskStateLocked(requestID, model.TurnFailed, summary)
	st := c.sessionForRequestLocked(requestID)
	if st == nil {
		st = c.activeSessionLocked()
	}
	if state := st.taskExecution; state != nil && state.RequestID == requestID {
		state.Status = model.TurnFailed
	}
}

// ResumeTaskLocked 恢复被压缩/中断的任务（快照 + 内部状态 + epoch 推进；
// 调用方持有 Core.ViewMu）。
func (c *Coordinator) ResumeTaskLocked(requestID, summary string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._ResumeTaskLocked(requestID, summary)
}

func (c *Coordinator) _ResumeTaskLocked(requestID, summary string) {
	st := c.sessionForRequestLocked(requestID)
	if st == nil {
		st = c.activeSessionLocked()
	}
	state := st.taskExecution
	if state == nil || state.RequestID != requestID {
		return
	}
	state.Status = model.TurnProgressing
	state.ProgressEpoch++
	c._SetTaskStateLocked(requestID, model.TurnProgressing, summary)
}

// RememberCheckpointLocked 按 version 替换或追加活跃会话 checkpoint（调用
// 方持有 Core.ViewMu）。
func (c *Coordinator) RememberCheckpointLocked(checkpoint model.TaskCheckpoint) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._RememberCheckpointLocked(checkpoint)
}

func (c *Coordinator) _RememberCheckpointLocked(checkpoint model.TaskCheckpoint) {
	st := c.activeSessionLocked()
	for index := range st.taskCheckpoints {
		if st.taskCheckpoints[index].Version == checkpoint.Version && checkpoint.Version != 0 {
			st.taskCheckpoints[index] = checkpoint
			return
		}
	}
	st.taskCheckpoints = append(st.taskCheckpoints, checkpoint)
}

// BeginTask 为活跃会话当前请求创建任务执行状态与 TaskService（调用方持有
// Core.ViewMu）。
func (c *Coordinator) BeginTask(requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._BeginTask(requestID, objective, effort, previous, checkpoint)
}

func (c *Coordinator) _BeginTask(requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState {
	return c._BeginTaskFor(c.activeSessionIDLocked(), requestID, objective, effort, previous, checkpoint)
}

// BeginTaskFor 为指定会话当前请求创建任务执行状态与 TaskService（调用方
// 持有 Core.ViewMu）。
func (c *Coordinator) BeginTaskFor(sessionID, requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._BeginTaskFor(sessionID, requestID, objective, effort, previous, checkpoint)
}

func (c *Coordinator) _BeginTaskFor(sessionID, requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState {
	st := c.sessionStateLocked(sessionID)
	state := continuationTaskExecutionState(requestID, objective, effort, previous, checkpoint)
	st.taskExecution = state
	st.taskService = newTaskService(sessionID, c, state, c.queuedInputRefs)
	c.bindRequestLocked(requestID, sessionID)
	return state
}

// ContinuationSummary 返回活跃会话当前任务的恢复摘要（requestID 不匹配 →
// ""）。
func (c *Coordinator) ContinuationSummary(requestID string) string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ContinuationSummary(requestID)
}

func (c *Coordinator) _ContinuationSummary(requestID string) string {
	st := c.activeSessionLocked()
	state := st.taskExecution
	if state == nil || state.RequestID != requestID {
		return ""
	}
	return state.ContextSummary()
}

// ContinuationSummaryFor 返回指定会话当前任务的恢复摘要（requestID 不匹配
// → ""）。会话归档/恢复路径用（后台会话收尾不得读活跃会话摘要）。
func (c *Coordinator) ContinuationSummaryFor(sessionID, requestID string) string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ContinuationSummaryFor(sessionID, requestID)
}

func (c *Coordinator) _ContinuationSummaryFor(sessionID, requestID string) string {
	st := c.sessionStateLocked(sessionID)
	state := st.taskExecution
	if state == nil || state.RequestID != requestID {
		return ""
	}
	return state.ContextSummary()
}

// Transcript 返回活跃会话 append-only 事件。
func (c *Coordinator) Transcript() []model.TranscriptEvent {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._Transcript(

	// TranscriptFor 返回指定会话 append-only 事件。
	)
}

func (c *Coordinator) _Transcript() []model.TranscriptEvent {
	return c.activeSessionLocked().transcript
}

// TranscriptFor 返回指定会话 transcript 事件的独立深拷贝（外层切片与
// ToolCalls 均与内部状态隔离；调用方修改不会污染内部状态）。
func (c *Coordinator) TranscriptFor(sessionID string) []model.TranscriptEvent {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	events := c._TranscriptFor(

		// PendingToolResults 返回活跃会话尚未随会话原子提交的工具结果。
		sessionID)
	// 周期快照在另一 goroutine 上读取 transcript；返回独立副本，调用方
	// 不会与 stateMu 内的流式事件更新共享底层数组。
	return cloneTranscriptEvents(events)
}

// cloneTranscriptEvents 复制 transcript 切片及其可变 ToolCalls 子切片，保证
// 调用方与 stateMu 内的内部切片相互隔离。所有 ToolCalls 合并进同一块独立底层
// 数组（每段按 full-slice 表达式限 cap，调用方 append 不会越界覆盖邻段），把
// 逐事件的小分配收敛为 2 次分配。
func cloneTranscriptEvents(events []model.TranscriptEvent) []model.TranscriptEvent {
	if len(events) == 0 {
		return make([]model.TranscriptEvent, 0)
	}
	return cloneTranscriptEventsFiltered(events, 0, false)
}

// TranscriptAfterSeqFor 返回指定会话 transcript 中 Seq > afterSeq 的事件独立
// 副本（保持内部顺序）。草稿快照只持久化尚未落盘的尾部事件：按 Seq 过滤后
// 只复制这几条，不再为一条新事件整份复制全量 transcript 与 ToolCalls。
func (c *Coordinator) TranscriptAfterSeqFor(sessionID string, afterSeq uint64) []model.TranscriptEvent {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return cloneTranscriptEventsFiltered(c._TranscriptFor(sessionID), afterSeq, true)
}

func cloneTranscriptEventsFiltered(events []model.TranscriptEvent, afterSeq uint64, filter bool) []model.TranscriptEvent {
	eventCount, toolCount := 0, 0
	for _, event := range events {
		if filter && event.Seq <= afterSeq {
			continue
		}
		eventCount++
		toolCount += len(event.ToolCalls)
	}
	if eventCount == 0 {
		return nil
	}
	copied := make([]model.TranscriptEvent, 0, eventCount)
	var tools []model.TranscriptToolCall
	if toolCount > 0 {
		tools = make([]model.TranscriptToolCall, toolCount)
	}
	offset := 0
	for _, event := range events {
		if filter && event.Seq <= afterSeq {
			continue
		}
		out := event
		if count := len(event.ToolCalls); count > 0 {
			copy(tools[offset:offset+count], event.ToolCalls)
			out.ToolCalls = tools[offset : offset+count : offset+count]
			offset += count
		} else {
			out.ToolCalls = nil
		}
		copied = append(copied, out)
	}
	return copied
}

// TranscriptLenFor 返回指定会话 transcript 事件数量（只读判定，不复制）。
func (c *Coordinator) TranscriptLenFor(sessionID string) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return len(c._TranscriptFor(sessionID))
}

// TranscriptSeqAtFor 返回指定会话 transcript 指定下标事件的 Seq；越界返回
// ok=false（只读判定，不复制）。append-only 保证已存在下标的事件身份稳定。
func (c *Coordinator) TranscriptSeqAtFor(sessionID string, index int) (uint64, bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	events := c._TranscriptFor(sessionID)
	if index < 0 || index >= len(events) {
		return 0, false
	}
	return events[index].Seq, true
}

func (c *Coordinator) _TranscriptFor(sessionID string) []model.TranscriptEvent {
	return c.sessionStateLocked(sessionID).transcript
}

// StampAssistantRouteFor 把本轮请求的实际承接路由（config role / config model /
// 厂商类型）回填到该轮 assistant 的 transcript 事件行（真相源）。只有 TaskID
// 与 requestID 匹配、Role=assistant 且尚未带 model 信息的行才写（幂等：重复
// 调用不会覆盖已有路由，也不会串到别的轮次）。返回真正打上的行数。
func (c *Coordinator) StampAssistantRouteFor(sessionID, requestID, configRole, configModel, configProvider string) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	st := c.sessionStateLocked(sessionID)
	stamped := 0
	for index := range st.transcript {
		event := &st.transcript[index]
		if event.TaskID != requestID || event.Role != "assistant" || event.ConfigModel != "" {
			continue
		}
		event.ConfigRole = configRole
		event.ConfigModel = configModel
		event.ConfigProvider = configProvider
		stamped++
	}
	return stamped
}

func (c *Coordinator) PendingToolResults() []model.StoredToolResult {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._PendingToolResults(

	// PendingToolResultsFor 返回指定会话尚未随会话原子提交的工具结果。
	)
}

func (c *Coordinator) _PendingToolResults() []model.StoredToolResult {
	return c.activeSessionLocked().pendingToolResults
}

func (c *Coordinator) PendingToolResultsFor(sessionID string) []model.StoredToolResult {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._PendingToolResultsFor(

		// TaskCheckpoints 返回活跃会话任务 checkpoint 序列。
		sessionID)
}

func (c *Coordinator) _PendingToolResultsFor(sessionID string) []model.StoredToolResult {
	return c.sessionStateLocked(sessionID).pendingToolResults
}

func (c *Coordinator) TaskCheckpoints() []model.TaskCheckpoint {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._TaskCheckpoints(

	// TaskCheckpointsFor 返回指定会话任务 checkpoint 序列。
	)
}

func (c *Coordinator) _TaskCheckpoints() []model.TaskCheckpoint {
	return c.activeSessionLocked().taskCheckpoints
}

func (c *Coordinator) TaskCheckpointsFor(sessionID string) []model.TaskCheckpoint {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._TaskCheckpointsFor(

		// ToolResultRefs 返回活跃会话工具结果引用表。
		sessionID)
}

func (c *Coordinator) _TaskCheckpointsFor(sessionID string) []model.TaskCheckpoint {
	return c.sessionStateLocked(sessionID).taskCheckpoints
}

func (c *Coordinator) ToolResultRefs() []model.ToolResultRef {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ToolResultRefs(

	// ToolResultRefsFor 返回指定会话工具结果引用表。
	)
}

func (c *Coordinator) _ToolResultRefs() []model.ToolResultRef {
	return c.activeSessionLocked().toolResultRefs
}

func (c *Coordinator) ToolResultRefsFor(sessionID string) []model.ToolResultRef {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ToolResultRefsFor(

		// ToolResultRefByCallID 按工具调用 ID 查活跃会话结果引用（未找到 → ""）。
		sessionID)
}

func (c *Coordinator) _ToolResultRefsFor(sessionID string) []model.ToolResultRef {
	return c.sessionStateLocked(sessionID).toolResultRefs
}

func (c *Coordinator) ToolResultRefByCallID(callID string) string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ToolResultRefByCallID(

		// ToolResultRefByCallIDFor 按工具调用 ID 查指定会话结果引用（未找到 → ""）。
		callID)
}

func (c *Coordinator) _ToolResultRefByCallID(callID string) string {
	return c.activeSessionLocked().resultRefsByToolCallID[callID]
}

func (c *Coordinator) ToolResultRefByCallIDFor(sessionID, callID string) string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ToolResultRefByCallIDFor(sessionID,

		// CurrentRequestIDFor 返回指定会话当前任务的请求 ID（无任务 → ""）。
		callID)
}

func (c *Coordinator) _ToolResultRefByCallIDFor(sessionID, callID string) string {
	return c.sessionStateLocked(sessionID).resultRefsByToolCallID[callID]
}

// HasToolResultRef 报告活跃会话内存归档里是否存在该引用。
func (c *Coordinator) HasToolResultRef(resultRef string) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._HasToolResultRef(resultRef)
}

func (c *Coordinator) _HasToolResultRef(resultRef string) bool {
	for _, ref := range c.activeSessionLocked().toolResultRefs {
		if ref.Ref == resultRef {
			return true
		}
	}
	return false
}

// HasToolResultRefFor 是 HasToolResultRef 的指定会话版本。
func (c *Coordinator) HasToolResultRefFor(sessionID, resultRef string) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._HasToolResultRefFor(sessionID, resultRef)
}

func (c *Coordinator) _HasToolResultRefFor(sessionID, resultRef string) bool {
	for _, ref := range c.sessionStateLocked(sessionID).toolResultRefs {
		if ref.Ref == resultRef {
			return true
		}
	}
	return false
}

func (c *Coordinator) CurrentRequestIDFor(sessionID string) string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._CurrentRequestIDFor(sessionID)
}

func (c *Coordinator) _CurrentRequestIDFor(sessionID string) string {
	st := c.sessionStateLocked(sessionID)
	if st.taskExecution == nil {
		return ""
	}
	return st.taskExecution.RequestID
}

// TaskStateFor 返回指定会话当前任务的可见状态（会话归档用；后台会话收尾
// 不得读全局 Snapshot.Task——对应 L5/Execution.Task 串写修复）。
func (c *Coordinator) TaskStateFor(sessionID string) *model.TaskState {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._TaskStateFor(sessionID)
}

func (c *Coordinator) _TaskStateFor(sessionID string) *model.TaskState {
	st := c.sessionStateLocked(sessionID)
	state := st.taskExecution
	if state == nil {
		return nil
	}
	return &model.TaskState{
		RequestID:          state.RequestID,
		Status:             state.Status,
		ContextCompactions: append([]model.ContextCompaction(nil), state.ContextCompactions...),
		UpdatedAt:          time.Now(),
	}
}

// VisibleTaskStateFor 返回指定会话当前任务的**可见**状态（镜像收口用）：
// 优先取 TaskService 最近一次落地值（含 summary/decision 等展示字段），
// 任务已推进到新请求时回退 TaskStateFor 的构造值。调用方持有 Core.ViewMu。
func (c *Coordinator) VisibleTaskStateFor(sessionID string) *model.TaskState {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._VisibleTaskStateFor(sessionID)
}

func (c *Coordinator) _VisibleTaskStateFor(sessionID string) *model.TaskState {
	st := c.sessionStateLocked(sessionID)
	state := st.taskExecution
	if state == nil {
		return nil
	}
	if ts := st.taskService; ts != nil && ts.lastTaskState != nil &&
		ts.lastTaskState.RequestID == state.RequestID && ts.state == state {
		visible := *ts.lastTaskState
		return &visible
	}
	return c._TaskStateFor(sessionID)
}

// ResultRefsByCallID 返回活跃会话 callID → resultRef 全量拷贝（上下文拒绝
// 路径）。
func (c *Coordinator) ResultRefsByCallID() map[string]string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ResultRefsByCallID()
}

func (c *Coordinator) _ResultRefsByCallID() map[string]string {
	refs := make(map[string]string, len(c.activeSessionLocked().resultRefsByToolCallID))
	for callID, resultRef := range c.activeSessionLocked().resultRefsByToolCallID {
		refs[callID] = resultRef
	}
	return refs
}

// ResultRefsByCallIDFor 返回指定会话 callID → resultRef 全量拷贝。
func (c *Coordinator) ResultRefsByCallIDFor(sessionID string) map[string]string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ResultRefsByCallIDFor(sessionID)
}

func (c *Coordinator) _ResultRefsByCallIDFor(sessionID string) map[string]string {
	refs := make(map[string]string, len(c.sessionStateLocked(sessionID).resultRefsByToolCallID))
	for callID, resultRef := range c.sessionStateLocked(sessionID).resultRefsByToolCallID {
		refs[callID] = resultRef
	}
	return refs
}

// PlanStackFor 返回指定会话 plan 帧栈。
func (c *Coordinator) PlanStackFor(sessionID string) []model.SessionPlanFrame {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._PlanStackFor(

		// SessionIDForRequest 按 requestID 反查会话 ID（未绑定 → 活跃会话）。
		sessionID)
}

func (c *Coordinator) _PlanStackFor(sessionID string) []model.SessionPlanFrame {
	return c.sessionStateLocked(sessionID).planStack
}

func (c *Coordinator) SessionIDForRequest(requestID string) string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._SessionIDForRequest(requestID)
}

func (c *Coordinator) _SessionIDForRequest(requestID string) string {
	if requestID == "" {
		if c.currentSessionID != nil {
			return c.currentSessionID()
		}
		return c.activeSessionIDLocked()
	}
	c.requestMu.RLock()
	if sessionID, ok := c.requestToSession[requestID]; ok {
		c.requestMu.RUnlock()
		return sessionID
	}
	c.requestMu.RUnlock()
	if c.currentSessionID != nil {
		return c.currentSessionID()
	}
	return c.activeSessionIDLocked()
}

// ActivePlanProjectionLockedFor 返回指定会话激活 Plan 的只读投影（调用方
// 持有 Core.ViewMu）。
func (c *Coordinator) ActivePlanProjectionLockedFor(sessionID string) *model.ActivePlanProjection {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ActivePlanProjectionLockedFor(sessionID)
}

func (c *Coordinator) _ActivePlanProjectionLockedFor(sessionID string) *model.ActivePlanProjection {
	st := c.sessionStateLocked(sessionID)
	return ActivePlanProjection(c.Snapshot.Runtime.Plan, st.activePlanID, st.planSequence)
}

// SyncActivePlanFrameLocked 把当前快照 Plan 收敛进活跃会话激活帧（调用方
// 持有 Core.ViewMu）。
func (c *Coordinator) SyncActivePlanFrameLocked(now time.Time) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._SyncActivePlanFrameLocked(now)
}

func (c *Coordinator) _SyncActivePlanFrameLocked(now time.Time) {
	st := c.activeSessionLocked()
	if st.activePlanID == "" || len(st.planStack) == 0 {
		return
	}
	c.syncActivePlanFrameLocked(st, now)
	c.recordPlanFrameLocked(st)
}

// SyncActivePlanFrameLockedFor 把当前快照 Plan 收敛进指定会话激活帧（调用
// 方持有 Core.ViewMu）。会话归档/恢复路径用（后台会话收尾不得清活跃帧）。
// 遗留风险（P6）：Plan 投影仍来自全局 Snapshot.Runtime.Plan——阶段 1
// SessionScope 收口前，plan 投影尚未按会话隔离。
func (c *Coordinator) SyncActivePlanFrameLockedFor(sessionID string, now time.Time) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._SyncActivePlanFrameLockedFor(sessionID, now)
}

func (c *Coordinator) _SyncActivePlanFrameLockedFor(sessionID string, now time.Time) {
	st := c.sessionStateLocked(sessionID)
	if st.activePlanID == "" || len(st.planStack) == 0 {
		return
	}
	c.syncActivePlanFrameLocked(st, now)
	c.recordPlanFrameLocked(st)
}

func (c *Coordinator) syncActivePlanFrameLocked(st *sessionTaskRuntime, now time.Time) {
	if st.activePlanID == "" || len(st.planStack) == 0 {
		return
	}
	for index := range st.planStack {
		frame := &st.planStack[index]
		if frame.ID != st.activePlanID {
			continue
		}
		frame.Plan = model.CloneRuntimeState(model.RuntimeState{Plan: c.Snapshot.Runtime.Plan}).Plan
		frame.UpdatedAt = now
		return
	}
}

// PushLoadedPlanLocked 把 plan_load 参数追加为活跃会话新的激活帧（调用方
// 持有 Core.ViewMu）。
func (c *Coordinator) PushLoadedPlanLocked(arguments string, now time.Time) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._PushLoadedPlanLocked(arguments, now)
}

func (c *Coordinator) _PushLoadedPlanLocked(arguments string, now time.Time) {
	arguments = strings.TrimSpace(arguments)
	if arguments == "" || c.Snapshot.Runtime.Plan == nil {
		return
	}
	st := c.activeSessionLocked()
	st.planSequence++
	planID := fmt.Sprintf("plan-%d", st.planSequence)
	st.planStack = append(st.planStack, model.SessionPlanFrame{
		ID:        planID,
		Plan:      model.CloneRuntimeState(model.RuntimeState{Plan: c.Snapshot.Runtime.Plan}).Plan,
		Arguments: arguments,
		LoadedAt:  now,
		UpdatedAt: now,
	})
	st.activePlanID = planID
	// plan_load 也是计划状态写入：装载完立刻落帧，随后这一轮就能按记录位置看到它。
	c.recordPlanFrameLocked(st)
}

// RemoveCommittedToolResultsLocked 清理活跃会话已随会话快照提交的待定工具
// 结果。
func (c *Coordinator) RemoveCommittedToolResultsLocked(committed []model.StoredToolResult) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._RemoveCommittedToolResultsLocked(committed)
}

func (c *Coordinator) _RemoveCommittedToolResultsLocked(committed []model.StoredToolResult) {
	st := c.activeSessionLocked()
	c.removeCommittedToolResultsLocked(st, committed)
}

// RemoveCommittedToolResultsForLocked 清理指定会话已随会话快照提交的待定
// 工具结果。
func (c *Coordinator) RemoveCommittedToolResultsForLocked(sessionID string, committed []model.StoredToolResult) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._RemoveCommittedToolResultsForLocked(sessionID, committed)
}

func (c *Coordinator) _RemoveCommittedToolResultsForLocked(sessionID string, committed []model.StoredToolResult) {
	st := c.sessionStateLocked(sessionID)
	c.removeCommittedToolResultsLocked(st, committed)
}

func (c *Coordinator) removeCommittedToolResultsLocked(st *sessionTaskRuntime, committed []model.StoredToolResult) {
	if len(committed) == 0 || len(st.pendingToolResults) == 0 {
		return
	}
	refs := make(map[string]struct{}, len(committed))
	for _, result := range committed {
		refs[result.Ref] = struct{}{}
	}
	pending := st.pendingToolResults[:0]
	for _, result := range st.pendingToolResults {
		if _, ok := refs[result.Ref]; !ok {
			pending = append(pending, result)
		}
	}
	st.pendingToolResults = pending
}

// UnloadSessionState 释放指定会话的任务/plan 运行时状态（阶段 2 生命周期；
// 调用方持有 Core.ViewMu）。unload 后重开走 cold_load。
func (c *Coordinator) UnloadSessionState(sessionID string) {
	c.closeContextDraftActor(sessionID)
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._UnloadSessionState(sessionID)
}

func (c *Coordinator) _UnloadSessionState(sessionID string) {
	delete(c.sessionStates, sessionID)
	for requestID, sid := range c.requestToSession {
		if sid == sessionID {
			delete(c.requestToSession, requestID)
		}
	}
}

// TokenCounterName 返回当前 token 计数器标识。
func (c *Coordinator) TokenCounterName() string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock(

	// CountRequestTokens 估算一次完整请求 token 数。
	)
	return c._TokenCounterName()
}

func (c *Coordinator) _TokenCounterName() string {
	return c.tokenCounter.Name()
}

// TokenGeneration 返回当前请求估算器的校准代数；不提供代数的测试计数器返回 0，
// L1 据此跳过代数失效检查。
func (c *Coordinator) TokenGeneration() uint64 {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if counter, ok := c.tokenCounter.(interface{ Generation() uint64 }); ok {
		return counter.Generation()
	}
	return 0
}

func (c *Coordinator) CountRequestTokens(systemPrompt string, history []contract.EngineMessage, currentInput string, tools []model.Tool) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._CountRequestTokens(systemPrompt, history,

		// CountTextTokens 估算文本 token 数。
		currentInput, tools)
}

func (c *Coordinator) _CountRequestTokens(systemPrompt string, history []contract.EngineMessage, currentInput string, tools []model.Tool) int {
	return c.tokenCounter.CountRequest(systemPrompt, history, currentInput, tools)
}

// CountFixedTokens 估算固定装配（引擎级 system 前缀 + 工具 schema 信封）。
// 它不进压缩阀门：压缩动不了这部分，把它算进阀门会让判据随插件/工具面变长
// 而变成不可满足（见 RequestTokenCounter.CountFixed）。
func (c *Coordinator) CountFixedTokens(systemPrompt string, tools []model.Tool) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.tokenCounter.CountFixed(systemPrompt, tools)
}

// CountStreamTokens 估算压缩阀门真正管辖的对话流（历史协议单元 + 当轮输入）。
func (c *Coordinator) CountStreamTokens(history []contract.EngineMessage, currentInput string) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.tokenCounter.CountStream(history, currentInput)
}

func (c *Coordinator) CountTextTokens(value string) int {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.

		// VerifyAndApply 是终态/打点工具的入口（Registry handler 面）。ctx 携带
		// 会话 ID 时路由到对应会话，否则按活跃会话。
		_CountTextTokens(value)
}

func (c *Coordinator) _CountTextTokens(value string) int {
	return c.tokenCounter.CountText(value)
}

func (c *Coordinator) VerifyAndApply(ctx context.Context, kind, argsJSON string) (string, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._VerifyAndApply(ctx, kind, argsJSON)
}

func (c *Coordinator) _VerifyAndApply(ctx context.Context, kind, argsJSON string) (string, error) {
	ts := c.taskServiceForContextLocked(ctx)
	return ts.VerifyAndApply(ctx, kind, argsJSON)
}

// FinalizeTask 把自然停止转换为可审计完成/交接（OnChatEnd 入口；summary
// requestID 反查会话）。
func (c *Coordinator) FinalizeTask(ctx context.Context, summary ChatEndSummary) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._FinalizeTask(ctx, summary)
}

func (c *Coordinator) _FinalizeTask(ctx context.Context, summary ChatEndSummary) error {
	ts := c.taskServiceForRequestLocked(summary.RequestID)
	_, err := ts.OnChatEnd(ctx, summary)
	return err
}

// OnChatEnd 把自然停止转换为可审计完成/交接，返回可见任务状态。
func (c *Coordinator) OnChatEnd(ctx context.Context, summary ChatEndSummary) (model.TaskState, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._OnChatEnd(ctx, summary)
}

func (c *Coordinator) _OnChatEnd(ctx context.Context, summary ChatEndSummary) (model.TaskState, error) {
	ts := c.taskServiceForRequestLocked(summary.RequestID)
	return ts.OnChatEnd(ctx, summary)
}

// CurrentTaskResumeRecord 返回活跃会话当前任务的终态恢复记录。
func (c *Coordinator) CurrentTaskResumeRecord() TaskResumeRecord {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._CurrentTaskResumeRecord(

	// SetTaskProjectionFlushLocked 注入活跃会话 TaskService 的 Plan 投影 flush
	// 钩子（测试模拟延迟投影；调用方持有 Core.ViewMu）。
	)
}

func (c *Coordinator) _CurrentTaskResumeRecord() TaskResumeRecord {
	return c.currentTaskService().ResumeRecord()
}

func (c *Coordinator) SetTaskProjectionFlushLocked(flush func(context.Context) error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._SetTaskProjectionFlushLocked(flush)
}

func (c *Coordinator) _SetTaskProjectionFlushLocked(flush func(context.Context) error) {
	if ts := c.activeSessionLocked().taskService; ts != nil {
		ts.projection = &planProjectionReader{c: c, flush: flush}
	}
}

// ObserveTool 记录工具执行观测（调用方持有 Core.ViewMu；observation requestID
// 反查会话）。
func (c *Coordinator) ObserveTool(observation ToolObservation) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._ObserveTool(observation)
}

func (c *Coordinator) _ObserveTool(observation ToolObservation) {
	if st := c.sessionForRequestLocked(observation.RequestID); st != nil {
		ts := st.taskService
		state := st.taskExecution
		if ts == nil || ts.state != state {
			ts = newTaskService(c._SessionIDForRequest(observation.RequestID), c, state, c.queuedInputRefs)
		}
		ts.ObserveTool(observation)
		return
	}
	c.currentTaskServiceLocked().ObserveTool(observation)
}

// ObservePlanEvent 记录 plan 事件投影观测（调用方持有 Core.ViewMu；活跃会话）。
func (c *Coordinator) ObservePlanEvent(event PlanEvent) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c._ObservePlanEvent(event)

	// ObserveModelOutput 记录模型回复观测（自行加锁；output requestID 反查
	// 会话）。
}

func (c *Coordinator) _ObservePlanEvent(event PlanEvent) {
	c.currentTaskServiceLocked().ObservePlanEvent(event)
}

func (c *Coordinator) ObserveModelOutput(ctx context.Context, output ModelOutput) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c._ObserveModelOutput(ctx, output)
}

func (c *Coordinator) _ObserveModelOutput(ctx context.Context, output ModelOutput) error {
	ts := c.taskServiceForRequestLocked(output.RequestID)
	return ts.ObserveModelOutput(ctx, output)
}

// taskServiceForContextLocked 按 ctx 会话 ID 返回任务的 TaskService（未注入
// → 活跃会话；调用方持有 Core.ViewMu）。
func (c *Coordinator) taskServiceForContextLocked(ctx context.Context) *TaskService {
	if sessionID := SessionIDFromContext(ctx); sessionID != "" {
		return c.currentTaskServiceForLocked(sessionID)
	}
	return c.currentTaskServiceForLocked(c.activeSessionIDLocked())
}
