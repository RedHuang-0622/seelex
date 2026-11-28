package sessiondapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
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
	registerIMSendToolOn(assembly.Runtime, assembly.LiveEvents, sessionID, dot)
	registerMediaParseToolOn(assembly.Runtime, assembly.Runtime.ComposerMedia(), sessionID)
}

// registerIMSendTool 注册 im_send（可测核心：吃窄接口，不绑完整装配）。
func registerIMSendToolOn(runtime dotToolRegister, liveEvents dotEventSink, sessionID string, dot DotIdentity) {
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
			send := protocol.DotSendEvent{
				DotID:     dot.ID,
				DotName:   dot.Name,
				Text:      input.Text,
				MediaRefs: append([]string(nil), input.MediaRefs...),
				ReplyTo:   strings.TrimSpace(input.ReplyTo),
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
	"im_send":              {},
	"media_parse":          {},
	"memory_write":         {},
	"memory_read":          {},
	"memory_search":        {},
	"memory_delete":        {},
	"get_time":             {},
	"read_tool_result":     {},
	"read_plan":            {},
	"read_compressed_turn": {},
	"search_history":       {},
	"compact_context":      {},
	"ask_approve":          {},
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
func (a *SessiondApp) applyDotStewardToolWhitelist(assembly *SessionAssembly) {
	if assembly == nil || assembly.Runtime == nil {
		return
	}
	removed := assembly.Runtime.RetainInlineTools(func(name string) bool {
		_, ok := dotStewardToolWhitelist[name]
		return ok
	})
	fmt.Fprintf(a.opts.Out, "Dot 纯管家工具白名单已生效：移除 %d 个非管家工具（物理拔手，注册表零残留）\n", len(removed))
}
