package sessiondapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/Seele/seelectx"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/tool/dotchat"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// sessiond_dot_tools.go —— Dot master 的**专属工具面**（v26，plan.md §3.2/§3.5；
// 只在 wiring.IsMaster() 时装配——工具面差异走装配点，不在实现里按主体分支）。
//
//   - im_send：把一条消息发给本 Dot 绑定的 IM 渠道。出口复用**既有**
//     application.event 隧道（LiveEvents → host.publishLive → 板落盘 → 观察者
//     扇出），不新增 hub 方法、不新增宿主事件 kind——im 驱动按 EventDotSend
//     消费（见 contract/protocol/dot.go 的为什么不走 RPC）。
//   - media_parse：把一个媒体 ref 读回成模型可读的文本。图片走**既有** vision
//     解析（HostInput.Attachments 的 ResolveImages，本工具不复制它）；这里管
//     文本类（text/*、json）与"读回元数据"兜底。
//
// 权限分封见 backend/limit/policy 的组表行（im_send → ctl、media_parse → ro，
// 各带定级理由）；未分封 = 不可路由（K-0 口径）。

// imSendInput 是 im_send 的入参形状。
type imSendInput struct {
	// Text 是正文（必填，除非只发媒体引用）。
	Text string `json:"text"`
	// ReplyTo 是回复锚点（平台消息 id；缺省 = 当前回合的来信）。
	ReplyTo string `json:"reply_to,omitempty"`
	// MediaRefs 是随消息发送的媒体 ref（media.read 可解析；im 驱动取回上传平台）。
	MediaRefs []string `json:"media_refs,omitempty"`
	// Quote 是结构化引用回复（v30 D5）：指向另一条聊天消息（支持跨窗口），
	// 消费端渲染引用块并定位原文。nil = 不带引用。
	Quote *dto.QuoteRef `json:"quote,omitempty"`
	// Mentions 是显式 @ 点名（v30 D5）：对特定成员/Dot 说话的结构化形式。
	Mentions []dto.MentionRef `json:"mentions,omitempty"`
}

// mediaParseInput 是 media_parse 的入参形状。
type mediaParseInput struct {
	// Ref 是媒体 ref（turn.on 媒体引用或 media.attach 的产物）。
	Ref string `json:"ref"`
}

// dotToolReply 是两个工具回执的统一形状（模型可读的 JSON 文本）。
type dotToolReply struct {
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// dotToolRegister 是"能注册内联工具"的最小面（*assemble.Runtime 结构性满足）。
type dotToolRegister interface {
	RegisterTool(name, description string, inputSchema map[string]interface{}, handler func(context.Context, string) (string, error))
}

// dotEventSink 是"发一条会话事件"的最小面（*LiveBridge 结构性满足；
// contract.LiveEventPublisher 的同形窄口）。
type dotEventSink interface {
	PublishLive(event kernelevent.Event) error
}

// dotMediaReader 是"按 ref 读回媒体字节"的最小面（*toolmedia.SessionMedia
// 结构性满足）。
type dotMediaReader interface {
	ReadUserImage(ctx context.Context, sessionID, ref string) (dto.ComposerImageData, error)
}

// registerDotTools 把 master 工具面装进运行时。非 master / 无运行时 = 装配点
// 直接跳过（普通 main 会话与 subsession 不带这两个工具——面即身份）。
func (a *SessiondApp) registerDotTools(assembly *SessionAssembly) {
	if assembly == nil || assembly.Runtime == nil || !a.wiring.IsMaster() {
		return
	}
	dot := a.wiring.Dot
	sessionID := strings.TrimSpace(a.opts.SessionID)
	registerIMSendToolOn(assembly.Runtime, assembly.LiveEvents, sessionID, dot, a.dataRoot())
	// v30 M2 尾巴（裁决 9）：DotRoster 公共职责名录——只读名录走**工具结果**
	// 通道（零注入门禁只豁免工具结果，严禁进 system prompt / 历史前缀）。
	registerDotRosterTool(assembly.Runtime, storedot.New(), a.dataRoot())
	registerMediaParseToolOn(assembly.Runtime, assembly.Runtime.ComposerMedia(), sessionID)
	// v30 D6：跨会话三阶检索（摘要定位 → 分片 grep → 服务端只读总结）。
	// 分片读面走根 store 的既有读路径（application.go 的适配落点）。
	if assembly.Store != nil && assembly.Store.Router != nil {
		dotchat.RegisterTools(assembly.Runtime, dotchat.Deps{
			Ownership:   storedot.New(),
			DataRoot:    a.dataRoot(),
			Transcripts: newRouterDotChatTranscriptReader(assembly.Store.Router),
			Summarizer:  quickChatSummarizer(assembly.Runtime),
		})
	}
	// v30 S08/M3：管家上行链（一条懒拨号连接，dot_summon 与派发四工具共用）。
	boardLink := &stewardBoardLink{
		dotID:     dot.ID,
		pipePath:  a.opts.PipePath,
		stateDir:  a.opts.StateDir,
		sessionID: sessionID,
	}
	registerDotSummonTool(assembly.Runtime, &stewardSummonUplink{link: boardLink})
	// v30 Batch 2：管家侧群管理白名单工具（建群/拉人/退群；删除保留给人类或 Owner 显式操作）。
	registerDotChatManageTools(assembly.Runtime, boardLink)
	// v30 M3：任务派发四工具（看板读面 / 派发 / 级联刹停 / 人类锚点续跑）。
	registerDotDispatchTools(assembly.Runtime, boardLink)
}

// registerDotChatManageTools 注册管家侧群管理三工具（dot_chat_create / dot_chat_invite /
// dot_chat_leave）：共用 stewardBoardLink 上行通道，板侧 store/chatsession 兜底管辖权。
func registerDotChatManageTools(runtime dotToolRegister, link *stewardBoardLink) {
	runtime.RegisterTool(
		"dot_chat_create",
		"新建私聊或项目群聊（owner 默认当前 Dot）：可指定 kind=direct|group、title、member_dot_ids 及可选 coordinator_dot_id。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"kind":               map[string]interface{}{"type": "string", "description": "direct 或 group（默认 group）"},
				"title":              map[string]interface{}{"type": "string", "description": "群聊或会话标题"},
				"coordinator_dot_id": map[string]interface{}{"type": "string", "description": "可选：指定统筹 Coordinator Dot ID（必须在 member_dot_ids 内）"},
				"member_dot_ids":     map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "首批入群成员 Dot ID 列表"},
			},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input struct {
				Kind             string   `json:"kind"`
				Title            string   `json:"title"`
				CoordinatorDotID string   `json:"coordinator_dot_id"`
				MemberDotIDs     []string `json:"member_dot_ids"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_chat_create 参数解析失败: %w", err)
			}
			kind := strings.TrimSpace(input.Kind)
			if kind == "" {
				kind = string(dto.DotChatKindGroup)
			}
			if link == nil {
				return "", fmt.Errorf("dot_chat_create: 上行通道未装配")
			}
			return link.call(ctx, contracthub.MethodDotChatCreate, contracthub.DotChatCreateParams{
				OwnerDotID:       dotID,
				Kind:             dto.DotChatKind(kind),
				Title:            strings.TrimSpace(input.Title),
				CoordinatorDotID: strings.TrimSpace(input.CoordinatorDotID),
				MemberDotIDs:     input.MemberDotIDs,
			})
		},
	)

	runtime.RegisterTool(
		"dot_chat_invite",
		"把另一个 Dot 拉进当前或指定群聊（仅 owner/coordinator 有 manage 权，越权由板侧结构性拒绝）。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"session_id": map[string]interface{}{"type": "string", "description": "目标群聊 session_id"},
				"dot_id":     map[string]interface{}{"type": "string", "description": "要拉入群的 Dot ID"},
				"role":       map[string]interface{}{"type": "string", "description": "成员角色（member|coordinator，缺省 member）"},
			},
			"required": []string{"session_id", "dot_id"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			actorDotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input struct {
				SessionID string `json:"session_id"`
				DotID     string `json:"dot_id"`
				Role      string `json:"role"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_chat_invite 参数解析失败: %w", err)
			}
			if link == nil {
				return "", fmt.Errorf("dot_chat_invite: 上行通道未装配")
			}
			return link.call(ctx, contracthub.MethodDotChatInvite, contracthub.DotChatInviteParams{
				SessionID:  strings.TrimSpace(input.SessionID),
				ActorDotID: actorDotID,
				DotID:      strings.TrimSpace(input.DotID),
				Role:       strings.TrimSpace(input.Role),
			})
		},
	)

	runtime.RegisterTool(
		"dot_chat_leave",
		"退出指定群聊（若当前 Dot 是 owner，板侧自动触发 S25 顺位继承）。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"session_id": map[string]interface{}{"type": "string", "description": "要退出的群聊 session_id"},
			},
			"required": []string{"session_id"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_chat_leave 参数解析失败: %w", err)
			}
			if link == nil {
				return "", fmt.Errorf("dot_chat_leave: 上行通道未装配")
			}
			return link.call(ctx, contracthub.MethodDotChatLeave, contracthub.DotChatLeaveParams{
				SessionID: strings.TrimSpace(input.SessionID),
				DotID:     dotID,
			})
		},
	)
}

// quickChatSummarizer 把 Runtime.QuickChat 折成 dotchat.Summarizer（服务端只读
// 总结面；原文不回灌管家上下文）。
func quickChatSummarizer(runtime quickChatSource) dotchat.Summarizer {
	return dotChatSummarizerFunc(func(ctx context.Context, question, transcript string) (string, error) {
		qc, err := runtime.QuickChat()
		if err != nil {
			return "", fmt.Errorf("dotchat: quickchat unavailable: %w", err)
		}
		system := "你是 Dot 管家的只读会话总结员：根据给定聊天记录与问题，回答 3-8 行结论；" +
			"只给结论、口径、悬而未决的问题，不写客套话。原文不会回灌提问方。"
		user := "问题：" + question + "\n聊天记录：\n" + transcript
		msg, err := qc.Complete(ctx, seelectx.QuickChatRequest{
			Messages: []types.Message{
				{Role: "system", Content: &system},
				{Role: "user", Content: &user},
			},
		})
		if err != nil {
			return "", err
		}
		return msg.Text(), nil
	})
}

// quickChatSource 是"能拿 QuickChat"的最小面（*assemble.Runtime 结构性满足）。
type quickChatSource interface {
	QuickChat() (seelectx.QuickChat, error)
}

// dotChatSummarizerFunc 是 Summarizer 的函数适配。
type dotChatSummarizerFunc func(ctx context.Context, question, transcript string) (string, error)

func (f dotChatSummarizerFunc) SummarizeChat(ctx context.Context, question, transcript string) (string, error) {
	return f(ctx, question, transcript)
}

// dataRoot 返回本进程的数据根（dots/<id>/ 的定位；StorePath 的父目录）。
func (a *SessiondApp) dataRoot() string {
	return filepath.Dir(a.opts.StorePath)
}

// registerIMSendTool 注册 im_send（可测核心：吃窄接口，不绑完整装配）。
// dataRoot 非空时（v30 M2 尾巴，S06/S07 活体）：聊天会话回合里的 im_send 除了
// 外联事件面（IM 驱动消费），还把消息**入房**——追加进群聊静默缓冲（宿主唯一
// 写者语义不变：下一棒/下一回合开始时首步归并进正式分片），协商内容因此对
// 其它驻群 Dot 可见；同时把结构化 @ 交给本回合的接力收集器（人设层消费）。
func registerIMSendToolOn(runtime dotToolRegister, liveEvents dotEventSink, sessionID string, dot DotIdentity, dataRoot string) {
	runtime.RegisterTool(
		"im_send",
		"把一条消息发给本 Dot 绑定的 IM 渠道（Telegram 等）。text 必填（除非只发 media_refs）；"+
			"reply_to 是要回复的平台消息 id（缺省=当前来信）；media_refs 是随发的媒体 ref 列表。"+
			"未绑定渠道的 Dot 会发送失败并说明原因。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"text":       map[string]interface{}{"type": "string", "description": "消息正文"},
				"reply_to":   map[string]interface{}{"type": "string", "description": "回复锚点（平台消息 id，可选）"},
				"media_refs": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "随发的媒体 ref（可选）"},
				"quote":      map[string]interface{}{"type": "object", "description": "结构化引用回复（source_session_id + source_message_id 必填；专门回复某条历史消息时用）"},
				"mentions":   map[string]interface{}{"type": "array", "description": "显式 @ 点名（target_kind=dot|human|all；专门对某人/Dot 说话时用）"},
			},
			"required": []string{"text"},
		},
		func(ctx context.Context, argument string) (string, error) {
			var input imSendInput
			if err := json.Unmarshal([]byte(argument), &input); err != nil {
				return "", fmt.Errorf("im_send 参数解析失败: %w", err)
			}
			input.Text = strings.TrimSpace(input.Text)
			if input.Text == "" && len(input.MediaRefs) == 0 {
				return "", fmt.Errorf("im_send 需要 text 或 media_refs（空消息不发送）")
			}
			if len([]rune(input.Text)) > maxIMSendTextRunes {
				return "", fmt.Errorf("im_send 正文超长（%d > %d runes；IM 平台按段发是驱动侧策略，这里不截断——请分段发送）",
					len([]rune(input.Text)), maxIMSendTextRunes)
			}
			// v30 D5：引用与 @ 是一等公民——形状校验在此显式拒绝（坏锚点宁可
			// 报错，不静默降级成普通消息让接收方丢失定位）。
			if input.Quote != nil {
				if err := input.Quote.Validate(); err != nil {
					return "", fmt.Errorf("im_send quote 非法: %w", err)
				}
			}
			for _, mention := range input.Mentions {
				if err := mention.Validate(); err != nil {
					return "", fmt.Errorf("im_send mentions 非法: %w", err)
				}
			}
			send := protocol.DotSendEvent{
				DotID:     dot.ID,
				DotName:   dot.Name,
				Text:      input.Text,
				MediaRefs: append([]string(nil), input.MediaRefs...),
				ReplyTo:   strings.TrimSpace(input.ReplyTo),
				Quote:     input.Quote,
				Mentions:  append([]dto.MentionRef(nil), input.Mentions...),
			}
			// 入房（聊天会话回合）：渠道上下文在 ctx（host.deliver 边界注入）——
			// 群聊/传唤会话里 Dot 的外发消息必须进共享上下文，否则协商内容只有
			// 外部渠道看得见。入房失败不吞：显式失败优于"发了但房里没有"。
			if room := dotRelayRoomFromContext(ctx); room != "" && strings.TrimSpace(dataRoot) != "" {
				if err := chatstore.New().AppendPendingContext(dataRoot, room, chatstore.PendingContextEntry{
					SenderName: dot.Name, Text: input.Text,
				}); err != nil {
					return "", fmt.Errorf("im_send 消息入房失败: %w", err)
				}
			}
			// 接力收集器（v30 M2 尾巴）：本回合外发的结构化 @ 交给宿主人设层，
			// 由它按序协商接力（S06/S07）；无收集器（非接力回合）= 丢弃，零影响。
			if sink := dotRelaySinkFromContext(ctx); sink != nil && len(send.Mentions) > 0 {
				sink(send.Mentions)
			}
			payload, err := json.Marshal(send)
			if err != nil {
				return "", err
			}
			// 经既有 application.event 隧道（单实现）：LiveBridge 未绑定（还没
			// register）时报错——那时消息还没有消费者，诚实失败而不是假装发过。
			if liveEvents == nil {
				return "", fmt.Errorf("im_send 事件面未装配（LiveBridge 缺席）")
			}
			if err := liveEvents.PublishLive(kernelevent.Event{
				Kind:      kernelevent.EventDotSend,
				SessionID: sessionID,
				Payload:   payload,
			}); err != nil {
				return "", fmt.Errorf("im_send 发送失败: %w", err)
			}
			return encodeDotToolReply(dotToolReply{
				Status: "sent",
				Detail: fmt.Sprintf("已交投 IM 驱动（dot=%s media=%d）", dot.Name, len(send.MediaRefs)),
			})
		})
}

// maxIMSendTextRunes 是单条 im_send 的正文上限（诚实失败而不是静默截断；
// 平台分段是 im 驱动的策略，不是工具的）。
const maxIMSendTextRunes = 8000

// registerMediaParseTool 注册 media_parse（可测核心：吃窄接口，不绑完整装配）。
func registerMediaParseToolOn(runtime dotToolRegister, media dotMediaReader, sessionID string) {
	runtime.RegisterTool(
		"media_parse",
		"把一个媒体 ref 读回成模型可读文本：text/* 与 application/json 返回正文（有界截断）；"+
			"图片返回元数据（原图已随回合经 vision 通道解析，不需要再用本工具读图）；"+
			"其它二进制类型如实报告未接线。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"ref": map[string]interface{}{"type": "string", "description": "媒体 ref"},
			},
			"required": []string{"ref"},
		},
		func(ctx context.Context, argument string) (string, error) {
			var input mediaParseInput
			if err := json.Unmarshal([]byte(argument), &input); err != nil {
				return "", fmt.Errorf("media_parse 参数解析失败: %w", err)
			}
			ref := strings.TrimSpace(input.Ref)
			if ref == "" {
				return "", fmt.Errorf("media_parse 需要 ref")
			}
			if media == nil {
				return "", fmt.Errorf("media_parse 媒体面未装配")
			}
			image, err := media.ReadUserImage(ctx, sessionID, ref)
			if err != nil {
				return "", fmt.Errorf("media_parse 读回失败（%s）: %w", ref, err)
			}
			mime := strings.ToLower(strings.TrimSpace(image.MimeType))
			switch {
			case strings.HasPrefix(mime, "image/"):
				// 图片：vision 通道（Attachments 解析）是唯一解析面——这里给元数据，
				// 不给第二份字节（模型要再看图，让用户重发或用 media.read 的 ref）。
				encoded, err := encodeDotToolReply(dotToolReply{
					Status: "image",
					Detail: fmt.Sprintf("ref=%s mime=%s bytes=%d（图片已随回合经 vision 通道解析；本工具不重复读图）",
						image.Ref, image.MimeType, image.Bytes),
				})
				if err != nil {
					return "", err
				}
				return encoded, nil
			case strings.HasPrefix(mime, "text/") || mime == "application/json" || mime == "application/yaml":
				raw, err := base64.StdEncoding.DecodeString(image.DataBase64)
				if err != nil {
					return "", fmt.Errorf("media_parse 解码失败: %w", err)
				}
				text := string(raw)
				truncated := false
				if len(text) > maxMediaParseTextBytes {
					text = text[:maxMediaParseTextBytes]
					truncated = true
				}
				reply := dotToolReply{
					Status: "text",
					Detail: fmt.Sprintf("ref=%s mime=%s bytes=%d", image.Ref, image.MimeType, image.Bytes),
				}
				encoded, err := json.Marshal(reply)
				if err != nil {
					return "", err
				}
				if truncated {
					return fmt.Sprintf("%s\n\n--- 正文（截断到 %d 字节）---\n%s",
						encoded, maxMediaParseTextBytes, text), nil
				}
				return fmt.Sprintf("%s\n\n--- 正文 ---\n%s", encoded, text), nil
			default:
				return "", fmt.Errorf("media_parse：mime %q 的解析能力尚未接线（文本类与图片已支持；"+
					"PDF/DOCX 转换链是独立工作项），原始 ref=%s bytes=%d", mime, image.Ref, image.Bytes)
			}
		})
}

// maxMediaParseTextBytes 是文本类媒体读回的界（超过截断并如实标注）。
const maxMediaParseTextBytes = 64 * 1024

// encodeDotToolReply 是工具回执的统一编码。
func encodeDotToolReply(reply dotToolReply) (string, error) {
	encoded, err := json.Marshal(reply)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// composeDotStewardPrompt 合成 Dot 的系统提示词：身份包底座（plugin.md）+
// 自定义提示词（D10）+ 多项目派工路由说明（D9）。空段跳过、字节级确定性；
// 判据唯一（S16），宿主装配点调用。
func composeDotStewardPrompt(base string, dot DotIdentity) string {
	const blankLine = "\n\n"
	sections := make([]string, 0, 2)
	if text := strings.TrimSpace(dot.CustomPrompt); text != "" {
		sections = append(sections, "## Dot 自定义提示词"+blankLine+text)
	}
	if text := strings.TrimSpace(dot.RoutingSummary); text != "" {
		sections = append(sections, "## 多项目派工路由说明"+blankLine+text)
	}
	if len(sections) == 0 {
		return base
	}
	out := strings.TrimSpace(base)
	for _, section := range sections {
		if out != "" {
			out += blankLine
		}
		out += section
	}
	return out
}

// dotStewardToolWhitelist 是 Dot 纯管家进程（--role=dot-session，v30 D8）的
// **唯一工具白名单**。装配点（applyDotStewardToolWhitelist）按它对注册表做
// 物理拔手：白名单之外的工具在注册表里连定义都不存在——Dot 本体绝不看代码、
// 不跑命令（Capability Stripping，docs/arch/dots-v2-session-centric-im.md §1.5）。
//
// 白名单的准入语义（M0 面；M2/M3 的管家工具 dot_summon / dot_dispatch_workers /
// dot_chat_* / dot_cancel_dispatch / dot_resume_worker 落地时随各自里程碑加入）：
//   - im_send / media_parse：Dot 身份工具（registerDotTools 的那两把）；
//   - memory_*：Dot 独占记忆（D1 判定链把作用域钉在 dots/<id>/dots_memory）；
//   - get_time：基础环境事实；
//   - read_tool_result / read_plan / read_compressed_turn / search_history /
//     compact_context：本会话对话自身的读面与压缩（聊天长会话必需，全部不触项目文件）；
//   - ask_approve：向用户发问的通道（主代理面审批呈现）。
//
// 禁运清单（S15：100% 不含）：read_file / write_file / edit_file / bash 族 /
// glob / grep_search / computer_* / fork_subagents / 工程运维面。
var dotStewardToolWhitelist = map[string]struct{}{
	"im_send":                   {},
	"media_parse":               {},
	"dot_session_digest_lookup": {},
	"dot_roster":                {},
	"dot_chat_grep":             {},
	"dot_chat_inspect":          {},
	"dot_summon":                {},
	"dot_chat_create":           {},
	"dot_chat_invite":           {},
	"dot_chat_leave":            {},
	"dot_task_board":            {},
	"dot_dispatch_workers":      {},
	"dot_cancel_dispatch":       {},
	"dot_resume_worker":         {},
	"memory_write":              {},
	"memory_read":               {},
	"memory_search":             {},
	"memory_delete":             {},
	"get_time":                  {},
	"read_tool_result":          {},
	"read_plan":                 {},
	"read_compressed_turn":      {},
	"search_history":            {},
	"compact_context":           {},
	"ask_approve":               {},
}

// DotStewardToolWhitelist 返回 Dot 纯管家工具白名单（读面；测试与门禁用）。
func DotStewardToolWhitelist() map[string]struct{} {
	whitelist := make(map[string]struct{}, len(dotStewardToolWhitelist))
	for name := range dotStewardToolWhitelist {
		whitelist[name] = struct{}{}
	}
	return whitelist
}

// applyDotStewardToolWhitelist 把纯管家白名单落到装配产物上（物理拔手，仅
// --role=dot-session 的装配点调用；role=session 的既有 master 面不受影响）。
// 除内联工具外，同步移除非内联工程 provider（seele_jobs 的 jobs_manage 与
// seelex-task-terminal），防止非管家工具绕过 RetainInlineTools 泄漏进 Dot 工具面。
func (a *SessiondApp) applyDotStewardToolWhitelist(assembly *SessionAssembly) {
	if assembly == nil || assembly.Runtime == nil {
		return
	}
	removed := assembly.Runtime.RetainInlineTools(func(name string) bool {
		_, ok := dotStewardToolWhitelist[name]
		return ok
	})
	for _, provider := range []string{"seele_jobs", "seelex-task-terminal"} {
		if err := assembly.Runtime.UnregisterToolProvider(provider); err == nil {
			removed = append(removed, "provider:"+provider)
		}
	}
	// 纯管家进程停用宿主全局激活插件，防止默认工程插件（如 software-engineering）
	// 的 include 规则在 PluginFilter 阶段把 dot_* / memory_* 过滤掉。
	if assembly.Plugins != nil {
		_ = assembly.Plugins.Deactivate(context.Background())
	}
	_, _ = fmt.Fprintf(a.opts.Out, "Dot 纯管家工具白名单已生效：移除 %d 个非管家工具/提供者（物理拔手，注册表零残留）\n", len(removed))
}
