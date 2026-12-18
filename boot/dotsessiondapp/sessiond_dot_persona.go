package dotsessiondapp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/tool/dotchat"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/startup"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// sessiond_dot_persona.go —— 同室多 Dot 人设切换的**宿主运行时**（v30 M2 尾巴，
// S02/S05 活体面；docs/arch/dots-v2-session-centric-im.md §2.2.1「同室多 Dot 按
// @ 切换人设与角色视角重映射」）。
//
// 群聊/传唤会话是一条 ChatSession 一个 seelex-dot-sessiond 进程（epoch 单写者
// 不变式不动）；本层在**回合内**按仲裁结论（WakeDots，hub 唯一判据）逐 Dot 串行
// 切人设跑子回合：
//
//	每棒 = ① 按该 Dot 合成系统提示词（composeDotStewardPrompt 唯一合成函数）
//	       ② 把共享分片按该 Dot 视角重投影并 arm 进引擎下一次请求装配
//	         （dotchat.ProjectEventsForDot 唯一投影判据；PrepareHistory 链）
//	       ③ 以该棒的人设跑一个子回合（各自落盘；TaskID=子回合号）
//
// 为什么投影走 PrepareHistory（Runtime.PrepareMainSessionHistory）而不是
// ReplaceHistory：框架 ReActLoop.Run 每回合都 restoreHistory → Load，prepared
// 恰好被消费一次——投影天然是"本回合请求体视图"，回合结束不回写（v8 布局
// ProviderHistory 不落盘，正文事实源是 message 事件行）；CompactStack 摘要归
// seelectx controller 栈块，与消息投影正交——压缩帧保真是结构性的，不靠小心。
//
// 多 @ 串行接力（S05/S06）：棒与棒之间的上下文通过共享分片传递——前一棒的
// 应答落盘后，下一棒的投影里就是 "[发言人: 前棒]" 的 user 行（fail-closed）。
// 一棒失败即停：后续棒不得在未知前缀上开工。

// personaHistoryArmer 是投影 arm 的窄端口（生产 = assemble.Runtime）。
type personaHistoryArmer interface {
	PrepareMainSessionHistory(sessionID string, messages []types.Message) bool
}

// personaPromptPinner 是人设切换的窄端口（生产 = application/prompt.Coordinator）：
// 每棒的人设经协调器**钉住**会话提示词，不绕过它直写引擎槽——否则回合起步的默认
// 合成（ApplyActiveTaskSystemPromptFor）会把 identity 提示词写回去。
type personaPromptPinner interface {
	PinSessionSystemPrompt(sessionID, prompt string)
}

// personaEventReader 是共享分片事件流的窄端口（生产 = store.Router）。
// 全量读（MaxInt 双限）：投影回合的窗口由投影结果本身承接——窗口外轮次仍由
// CompactStack 摘要承接，与普通回合同一语义。
type personaEventReader interface {
	LoadEventTailWorkspace(projectID, sessionID string, tokenBudget, maxUnits int) ([]protocol.TranscriptEvent, error)
}

// dotPersonaTurnRunner 是 Dot 回合执行器的人设切换层。只服务 master/dot-session
// 装配；非 master 装配不安装（无 WakeDots 的投递直通，旧行为逐字不变）。
type dotPersonaTurnRunner struct {
	Inner   sessiondapp.TurnRunner
	Runtime personaHistoryArmer
	Prompts personaPromptPinner
	Events  personaEventReader
	// Dots 是 Dot 注册表读面（成员 Dot 的身份与提示词来源）。
	Dots *storedot.Store
	// DataRoot 是数据根（dots/<id>/dot.json 与身份包读取的基准）。
	DataRoot string
	// Owner 是本宿主的默认人设（spec.dot）；OwnerBase 是身份包底座（wiring
	// systemPrompt：plugin.md 正文 + 技能段）。
	Owner     sessiondapp.DotIdentity
	OwnerBase string

	mu           sync.Mutex
	personaCache map[string]string // dotID → 已合成提示词（字节级确定，进程内缓存）
}

// RunTurn 按仲裁的有序 wake 列表串行切人设跑子回合；某棒外发的结构化 @（im_send
// 经接力收集器上报）排进后续棒（S06/S07 协商接力）。无 Dot 渠道上下文或无
// WakeDots（直聊旧路径/非仲裁投递）→ 逐字直通。
func (r *dotPersonaTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	if r == nil || r.Inner == nil {
		return errors.New("boot: dot persona 回合缺少执行器")
	}
	if r.Prompts == nil {
		return errors.New("boot: dot persona 回合缺少提示词协调器（无法钉住人设提示词）")
	}
	wake := wakeLegsFromContext(ctx)
	if len(wake) == 0 {
		return r.Inner.RunTurn(ctx, sessionID, turnID, input, emit)
	}
	queue := append([]string(nil), wake...)
	ran := make(map[string]bool, len(wake)+4)
	for legs := 0; len(queue) > 0; {
		dotID := queue[0]
		queue = queue[1:]
		if ran[dotID] {
			continue // 协商来回里重复 @ 同一 Dot：只跑一次
		}
		ran[dotID] = true
		legs++
		if legs > maxDotRelayLegs {
			// 协商封顶（设计文档 S06 的 MaxA2ATurns 兜底）：停火，不让协商
			// 无限来回——停火由本投递回合自然结束表达。
			break
		}
		followUp := legs > len(wake)
		legID := turnID
		if legs > 1 {
			// 子回合号：行落在共享分片时 TaskID 可区分棒次（发言归属审计与
			// 投影调试都靠它）；宿主时间线的 turn.started/terminal 仍只有
			// 投递回合那一对（受理面不变）。
			legID = fmt.Sprintf("%s#p%d", turnID, legs)
		}
		prompt, err := r.personaPrompt(dotID)
		if err != nil {
			return fmt.Errorf("boot: 第 %d 棒（%s）人设合成失败: %w", legs, dotID, err)
		}
		// 每棒的人设经协调器钉住会话提示词（单会话回合串行，无并发竞争）。
		r.Prompts.PinSessionSystemPrompt(sessionID, prompt)
		if err := r.armProjection(sessionID, dotID); err != nil {
			return fmt.Errorf("boot: 第 %d 棒（%s）共享分片投影失败: %w", legs, dotID, err)
		}
		legInput := input
		if followUp {
			legInput = negotiationLegInput(dotID, input)
		} else if legs > 1 {
			legInput = relayLegInput(legs, len(wake), dotID, input)
		}
		// 逐棒归并静默缓冲（S06/S07 协商闭环）：前棒的 im_send 消息已入房
		// （缓冲），本棒开工前必须读到。归并失败显式上抛（宁可这一棒不开工，
		// 不丢协商上下文）；空缓冲字节不变（与 pendingMerge 同一判据实现）。
		if strings.TrimSpace(r.DataRoot) != "" {
			merged, mergeErr := mergePendingChatContext(r.DataRoot, sessionID, legInput)
			if mergeErr != nil {
				return fmt.Errorf("boot: 第 %d 棒（%s）归并静默期消息失败: %w", legs, dotID, mergeErr)
			}
			legInput = merged
		}
		// 接力收集器：本棒外发的结构化 @ 排进后续棒（人设层唯一的接力来源）。
		var relayed []dto.MentionRef
		legCtx := withDotRelayCollector(contracthub.WithTurnSpeaker(ctx, dotID), func(mentions []dto.MentionRef) {
			relayed = append(relayed, mentions...)
		})
		if err := r.Inner.RunTurn(legCtx, sessionID, legID, legInput, emit); err != nil {
			return fmt.Errorf("boot: 第 %d 棒（%s）子回合失败: %w", legs, dotID, err)
		}
		for _, mention := range relayed {
			if mention.TargetKind != dto.MentionTargetDot {
				continue // 人/@all 不进接力（点名 Dot 才有"下一棒"）
			}
			if id := strings.TrimSpace(mention.TargetID); id != "" && !ran[id] {
				queue = append(queue, id)
			}
		}
	}
	return nil
}

// maxDotRelayLegs 是单次投递内接力棒次的封顶（S06 的 MaxA2ATurns 兜底在宿主侧
// 的落点）：初唤醒棒 + 协商往返都计入，超限即停火。
const maxDotRelayLegs = 8

// dotRelaySinkKey 是 ctx 上的接力收集器键（包私有；写读各一处）。im_send 在
// 聊天会话回合里把结构化 @ 交给它；人设层按棒安装、棒结束即读——收集器不跨棒。
type dotRelaySinkKey struct{}

func withDotRelayCollector(ctx context.Context, sink func([]dto.MentionRef)) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, dotRelaySinkKey{}, sink)
}

func dotRelaySinkFromContext(ctx context.Context) func([]dto.MentionRef) {
	sink, _ := ctx.Value(dotRelaySinkKey{}).(func([]dto.MentionRef))
	return sink
}

// dotRelayRoomFromContext 读本回合所属聊天会话（空 = 非聊天会话回合，im_send
// 不入房——外联渠道语义不变）。
func dotRelayRoomFromContext(ctx context.Context) string {
	if dot := contracthub.TurnDotContextFromContext(ctx); dot != nil {
		return strings.TrimSpace(dot.ChatSessionID)
	}
	return ""
}

// wakeLegsFromContext 读仲裁随输入送达的有序 wake 列表（判据唯一在
// application/hub/chat_arbiter.go——宿主绝不重算）。
func wakeLegsFromContext(ctx context.Context) []string {
	dot := contracthub.TurnDotContextFromContext(ctx)
	if dot == nil {
		return nil
	}
	legs := make([]string, 0, len(dot.WakeDots))
	for _, id := range dot.WakeDots {
		if id = strings.TrimSpace(id); id != "" {
			legs = append(legs, id)
		}
	}
	return legs
}

// personaPrompt 合成 dotID 这一棒的系统提示词（composeDotStewardPrompt 唯一合成
// 函数；owner 棒与装配时的字节逐字相同）。结果进程内缓存：身份包/自定义提示词
// 是会话级事实，回合内不再重算（与 applyTeammateWiring 的"钉一次"同一口径）。
func (r *dotPersonaTurnRunner) personaPrompt(dotID string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.personaCache == nil {
		r.personaCache = make(map[string]string)
	}
	if cached, ok := r.personaCache[dotID]; ok {
		return cached, nil
	}
	identity, base := r.Owner, r.OwnerBase
	if !strings.EqualFold(strings.TrimSpace(dotID), strings.TrimSpace(r.Owner.ID)) {
		dot, packBase, err := loadMemberDotIdentity(r.Dots, r.DataRoot, dotID)
		if err != nil {
			return "", err
		}
		identity, base = dot, packBase
	}
	prompt := sessiondapp.ComposeDotStewardPrompt(base, identity)
	if strings.TrimSpace(prompt) == "" {
		return "", fmt.Errorf("boot: Dot %q 的身份包与自定义提示词均为空（无人生设，宁失败不裸跑）", dotID)
	}
	r.personaCache[dotID] = prompt
	return prompt, nil
}

// loadMemberDotIdentity 读成员 Dot 的身份：dots/<id>/dot.json（CustomPrompt/
// RoutingSummary/PluginName）+ 身份包 plugin.md（plugin.NewLoader，与 hub 侧
// writeMasterSpec 同一读取配方）。无身份包的 Dot 以 CustomPrompt/RoutingSummary
// 独立成面；两者皆空时 personaPrompt 显式失败。
func loadMemberDotIdentity(dots *storedot.Store, dataRoot, dotID string) (sessiondapp.DotIdentity, string, error) {
	empty := sessiondapp.DotIdentity{}
	if dots == nil {
		return empty, "", errors.New("boot: Dot 注册表未装配（无法切换人设）")
	}
	registry, err := dots.Read(dataRoot)
	if err != nil {
		return empty, "", fmt.Errorf("boot: 读 Dot 注册表: %w", err)
	}
	for _, item := range registry.Dots {
		if !strings.EqualFold(strings.TrimSpace(item.ID), strings.TrimSpace(dotID)) {
			continue
		}
		projects := make([]dto.ProjectRouteEntry, 0, len(item.ProjectMap))
		for _, route := range item.ProjectMap {
			projects = append(projects, dto.ProjectRouteEntry{
				WorkspaceID:        route.WorkspaceID,
				ProjectName:        route.ProjectName,
				ResponsibilityNote: route.ResponsibilityNote,
			})
		}
		identity := sessiondapp.DotIdentity{
			ID:             item.ID,
			Name:           item.Name,
			CustomPrompt:   item.CustomPrompt,
			RoutingSummary: dto.FormatDotRoutingSummary(item.RoutingSummary, projects),
		}
		packName := strings.TrimSpace(item.PluginName)
		if packName == "" {
			return identity, "", nil
		}
		loaded, err := plugin.NewLoader(startup.PluginRoots("")...).LoadAll()
		if err != nil {
			return empty, "", fmt.Errorf("boot: 读身份包（plugin=%s）: %w", packName, err)
		}
		for _, item := range loaded {
			if item.Name == packName {
				return identity, item.Prompt, nil
			}
		}
		return empty, "", fmt.Errorf("boot: Dot %q 的身份包 %q 未定义（已装 %d 个身份包）", dotID, packName, len(loaded))
	}
	return empty, "", fmt.Errorf("boot: Dot %q 不在注册表中（唤醒了不存在的管家）", dotID)
}

// armProjection 把共享分片按 dotID 视角重投影并 arm 进引擎下一次请求装配。
// 投影失败显式上抛（宁可这一棒不开工，不给模型一份错视角的请求）。
func (r *dotPersonaTurnRunner) armProjection(sessionID, dotID string) error {
	if r.Runtime == nil || r.Events == nil {
		// 未装配投影面（legacy 测试替身）：跳过投影但不失败——人设切换仍然生效。
		return nil
	}
	events, err := r.Events.LoadEventTailWorkspace(
		storeroot.ChatSessionProject(sessionID), sessionID, math.MaxInt, math.MaxInt)
	if err != nil {
		return fmt.Errorf("boot: 读共享分片事件流（%s）: %w", sessionID, err)
	}
	projected := dotchat.ProjectEventsForDot(adaptDotChatEvents(events), dotID)
	if !r.Runtime.PrepareMainSessionHistory(sessionID, personaProviderMessages(projected)) {
		// 目标会话的 DurableHistory 绑定不存在（会话未激活）：与投影缺席同权——
		// 人设已切换，历史按引擎既有恢复路径走。
		return nil
	}
	return nil
}

// adaptDotChatEvents 把存储事件流适配成投影输入行（M10 根 store 适配纪律：只落
// 本文件）。归属传播：tool 回执行没有自己的发言者，跟随最近一条 assistant 声明行
// （判据与 provider wire 的单元切分一致）。正文取 provider wire 字节规则与框架
// Load 同源（store.ProviderContentForEvent——同一份判据，不复制）。
func adaptDotChatEvents(events []protocol.TranscriptEvent) []dotchat.EventRow {
	rows := make([]dotchat.EventRow, 0, len(events))
	lastSpeaker := ""
	for _, event := range events {
		role := storesession.ProviderRoleForEvent(event)
		sender := strings.TrimSpace(event.RoleName)
		switch role {
		case "assistant":
			lastSpeaker = sender
		case "tool":
			sender = lastSpeaker
		}
		calls := make([]dotchat.ToolCallRow, 0, len(event.ToolCalls))
		for _, call := range event.ToolCalls {
			calls = append(calls, dotchat.ToolCallRow{ID: call.ID, Name: call.Name, Arguments: call.Arguments})
		}
		rows = append(rows, dotchat.EventRow{
			Role:             role,
			Sender:           sender,
			Text:             storesession.ProviderContentForEvent(event),
			ReasoningContent: event.ReasoningContent,
			ToolCalls:        calls,
			ToolCallID:       event.ToolCallID,
			ToolName:         event.Name,
		})
	}
	return rows
}

// personaProviderMessages 把投影行折成 provider 请求消息（与框架 eventsToMessages
// 的字段映射同口径：正文指针、工具调用、思考段原样）。
func personaProviderMessages(rows []dotchat.EventRow) []types.Message {
	messages := make([]types.Message, 0, len(rows))
	for _, row := range rows {
		message := types.Message{Role: row.Role}
		switch row.Role {
		case "assistant":
			if row.Text != "" {
				message.Content = strPtrPersona(row.Text)
			}
			message.ReasoningContent = row.ReasoningContent
			for _, call := range row.ToolCalls {
				message.ToolCalls = append(message.ToolCalls, types.ToolCall{
					ID: call.ID, Type: "function",
					Function: types.ToolCallFunction{Name: call.Name, Arguments: call.Arguments},
				})
			}
		case "tool":
			message.Content = strPtrPersona(row.Text)
			message.ToolCallID = row.ToolCallID
			message.Name = row.ToolName
		default:
			message.Content = strPtrPersona(row.Text)
		}
		messages = append(messages, message)
	}
	return messages
}

func strPtrPersona(value string) *string { return &value }

// relayLegInput 是接力棒的输入框：原文自带（每棒自含，前棒失败也不丢指令），
// 并交代棒次与"避免与前棒重复"的接力纪律。
func relayLegInput(leg, total int, dotID, original string) string {
	header := fmt.Sprintf("[多 @ 接力] 这条消息同时点名了多位 Dot（共 %d 位）；你是第 %d/%d 棒（%s）。", total, leg, total, dotID)
	return relayBody(header, dotID, original)
}

// negotiationLegInput 是协商接力的输入框（S06/S07）：前棒在群里 @ 了你，请按
// 名录与对方商定边界后开工。
func negotiationLegInput(dotID, original string) string {
	header := fmt.Sprintf("[协商接力] 群内同事在本会话 @ 了你（%s）——上一棒的应答已在会话上方。", dotID)
	return relayBody(header, dotID, original)
}

func relayBody(header, dotID, original string) string {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("请处理你被点名的部分，不得与已完成的工作重复；范围或职责边界不清时，先对照 dot_roster 名录与对方商定边界再动手。\n\n原始消息：\n")
	b.WriteString(original)
	return b.String()
}
