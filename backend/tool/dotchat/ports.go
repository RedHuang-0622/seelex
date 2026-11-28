// Package dotchat 注册 Dot 纯管家的**跨会话三阶白盒检索工具**（v30 D6，
// docs/arch/dots-v2-session-centric-im.md §1.4 伪代码 3 / S12）：
//
//	dot_session_digest_lookup → dot_chat_grep → dot_chat_inspect
//
// 三阶漏斗（Claude Code agentic search 同构）：先查个人主观 DreamDigest（含
// LRU+TTL 热脏池）定位候选会话 → 分片确定性 grep 精确命中 → 词法搜不到时对
// 目标会话做**只读总结**（服务端 QuickChat 完成，回灌管家的只有摘要 + QuoteRef，
// 零原文上下文污染）。零向量黑盒、零聊天前缀注入——摘要只出现在**工具结果**
// 里（模型按需读取），绝不进 System Prompt 或历史前缀（零注入门禁）。
//
// 依赖方向：允许 backend/tool/*（工具族同层）、store/dot、store/root、contract；
// 禁止根 store（分片读取经 TranscriptReader 端口注入，组合根适配——M10 ratchet）。
package dotchat

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// TranscriptRow 是跨会话检索读到的一行聊天记录（端口形状：组合根用会话引擎的
// 既有读路径适配；本包不解析分片文件）。
type TranscriptRow struct {
	// Seq 是事件行号（恒递增；QuoteRef 锚点的事实坐标）。
	Seq uint64
	// MessageID 是行身份（引擎事件行 id；空 = 适配器未提供，工具以 seq 合成）。
	MessageID string
	// Role 是 provider 角色（user/assistant；tool 行已被适配器裁剪）。
	Role string
	// Sender 是发送者展示名（群聊多主体；空 = 未标注）。
	Sender string
	// Text 是正文（assistant 的工具正文已由适配器裁剪）。
	Text string
}

// TranscriptReader 是"按聊天会话读回记录行"的窄端口（组合根适配）。
type TranscriptReader interface {
	Rows(sessionID string) ([]TranscriptRow, error)
}

// Summarizer 是"只读总结"的最小对话面（生产 = QuickChat 适配；服务端完成，
// 不占管家回合上下文）。
type Summarizer interface {
	SummarizeChat(ctx context.Context, question, transcript string) (string, error)
}

// ContentHashLookup 是 store/dot.SessionContentHashLookup 的同身份别名
// （脏池判据输入；与 Dream 的 transcript 摘要同一算法——判据单一，
// 见 store/dot.ownership_lru.go）。
type ContentHashLookup = storedot.SessionContentHashLookup

// Deps 是三个工具的装配依赖（组合根注入；nil 面显式报错不静默）。
type Deps struct {
	// Ownership 是 Dot 所有权/主观摘要存储（store/dot；本包直接消费领域包）。
	Ownership *storedot.Store
	// DataRoot 是数据根（dots/<dot_id>/ 的定位）。
	DataRoot string
	// Transcripts 是分片读端口（nil = grep/inspect 显式失败）。
	Transcripts TranscriptReader
	// Summarizer 是只读总结面（nil = inspect 显式失败，不静默降级成原文回灌）。
	Summarizer Summarizer
	// ContentHash 是脏池判据的指纹读面（nil = 脏池候选为空，只靠已巩固摘要）。
	ContentHash ContentHashLookup
	// MaxSessions / MaxHits / MaxInspectChars 是有界检索的预算（0 = 出厂值）。
	MaxSessions     int
	MaxHits         int
	MaxInspectChars int
}

const (
	defaultMaxSessions     = 20
	defaultMaxHits         = 30
	defaultMaxInspectChars = 16000
)

// RegisterTools 把三阶检索工具装进运行时（仅 Dot 管家装配点调用；dotID 从执行
// ctx 的 Dot 对话标记解析——WithDotConversation，D1 注入链）。
func RegisterTools(runtime toolRegistrar, deps Deps) {
	registerDigestLookupTool(runtime, deps)
	registerGrepTool(runtime, deps)
	registerInspectTool(runtime, deps)
}

// toolRegistrar 是"能注册内联工具"的最小面（*assemble.Runtime 结构性满足）。
type toolRegistrar interface {
	RegisterTool(name, description string, inputSchema map[string]interface{}, handler func(context.Context, string) (string, error))
}

// DotIDFromCtxForTools 是 Dot 身份解析的导出面（同包工具与 boot/sessiondapp 的
// dot_summon 共用；缺失 = 判据失败，不猜）。
func DotIDFromCtxForTools(ctx context.Context) (string, error) {
	return dotIDFromCtx(ctx)
}

// authorizeSessions 是跨会话检索的**管辖权判据**（S03）：目标会话必须在当前
// Dot 的所有权账本里（owner/coordinator/member 任一），否则结构性拒绝
// not_in_jurisdiction——管家读不到自己没参与会话的任何一行。
func authorizeSessions(deps Deps, dotID string, sessionIDs []string) error {
	if deps.Ownership == nil {
		return nil // 所有权存储未装配的装配面（测试桩）不做判据；生产装配必有
	}
	rows, err := deps.Ownership.ListOwnership(deps.DataRoot, dotID)
	if err != nil {
		return err
	}
	owned := map[string]struct{}{}
	for _, row := range rows {
		owned[row.SessionID] = struct{}{}
	}
	for _, id := range sessionIDs {
		if _, ok := owned[strings.TrimSpace(id)]; !ok {
			return fmt.Errorf("not_in_jurisdiction: dot %q 对会话 %q 没有所有权（跨会话检索只服务自己参与的会话）", dotID, id)
		}
	}
	return nil
}

// dotIDFromCtx 解析当前管家的 Dot 身份（缺失 = 判据失败，不猜）。
func dotIDFromCtx(ctx context.Context) (string, error) {
	dotID := toolmemory.DotIDFromContext(ctx)
	if dotID == "" {
		return "", fmt.Errorf("dotchat: 执行 ctx 缺少 Dot 对话标记（跨会话检索只服务 Dot 管家）")
	}
	return dotID, nil
}

// ── 第一阶：dot_session_digest_lookup ────────────────────────────────────────

type digestLookupInput struct {
	TopicKeywords   []string `json:"topic_keywords"`
	ExcludeSessions []string `json:"exclude_sessions,omitempty"`
}

// DigestHit 是一阶检索的一行结果（已巩固主观摘要 + 热脏候选）。
type DigestHit struct {
	SessionID  string `json:"session_id"`
	Role       string `json:"role,omitempty"`
	Matched    bool   `json:"matched"`
	Hot        bool   `json:"hot,omitempty"`
	Digest     string `json:"digest,omitempty"`
	LastActive string `json:"last_active_at,omitempty"`
}

// lookupDigests 是一阶检索的可测核心：主观摘要关键词匹配 + LRU/TTL 热脏兜底
// （裁决 1/2 的消费面；排除当前会话——在会话 1 查会话 2）。
func lookupDigests(deps Deps, dotID string, input digestLookupInput, now time.Time) ([]DigestHit, error) {
	if deps.Ownership == nil {
		return nil, fmt.Errorf("dotchat: 所有权存储未装配")
	}
	rows, err := deps.Ownership.ListOwnership(deps.DataRoot, dotID)
	if err != nil {
		return nil, err
	}
	excluded := map[string]struct{}{}
	for _, id := range input.ExcludeSessions {
		excluded[strings.TrimSpace(id)] = struct{}{}
	}
	keywords := make([]string, 0, len(input.TopicKeywords))
	for _, kw := range input.TopicKeywords {
		if kw = strings.ToLower(strings.TrimSpace(kw)); kw != "" {
			keywords = append(keywords, kw)
		}
	}
	hits := make([]DigestHit, 0, len(rows))
	for _, row := range rows {
		if _, skip := excluded[row.SessionID]; skip {
			continue
		}
		matched := false
		if len(keywords) == 0 {
			matched = true
		} else {
			digest := strings.ToLower(row.SubjectiveDreamDigest)
			for _, kw := range keywords {
				if strings.Contains(digest, kw) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		hits = append(hits, DigestHit{
			SessionID: row.SessionID, Role: row.Role, Matched: true,
			Digest: row.SubjectiveDreamDigest, LastActive: row.LastTouchedAt.Format(timeRFC3339),
		})
	}
	// 热脏兜底（裁决 2）：HeadHash != DigestHash 且 TTL 内且 Top-K；关键词为空时
	// 不兜底（全量脏池没有信息量），有关键词时附上最近活跃候选。
	if len(keywords) > 0 && deps.ContentHash != nil {
		dirty := make([]storedot.Ownership, 0, len(rows))
		for _, row := range rows {
			if _, skip := excluded[row.SessionID]; skip {
				continue
			}
			dirty = append(dirty, row)
		}
		maxCandidates := deps.MaxSessions
		if maxCandidates <= 0 {
			maxCandidates = defaultMaxSessions
		}
		selected := storedot.SelectHotDirtySessions(dirty, deps.ContentHash, now, storedot.DefaultDirtyTTL, maxCandidates)
		for _, row := range selected {
			hit := DigestHit{SessionID: row.SessionID, Role: row.Role, Hot: true,
				LastActive: row.LastTouchedAt.Format(timeRFC3339)}
			hits = append(hits, hit)
		}
	}
	return hits, nil
}

func registerDigestLookupTool(runtime toolRegistrar, deps Deps) {
	runtime.RegisterTool(
		"dot_session_digest_lookup",
		"按主题关键词查你自己（当前 Dot）在其它聊天会话里的主观记忆摘要：命中已巩固的"+
			"视角摘要，并附带刚聊完尚未巩固的热会话候选。第一步跨会话回忆：先定位"+
			"目标会话，再用 dot_chat_grep 精确取证；本工具只读你自己的摘要，读不到别人的。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"topic_keywords":   map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "主题关键词（与摘要词法匹配，可中英文）"},
				"exclude_sessions": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "要排除的会话（通常是当前会话自己）"},
			},
			"required": []string{"topic_keywords"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotIDFromCtx(ctx)
			if err != nil {
				return "", err
			}
			var input digestLookupInput
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_session_digest_lookup 参数解析失败: %w", err)
			}
			hits, err := lookupDigests(deps, dotID, input, time.Now().UTC())
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]interface{}{
				"dot_id": dotID, "hits": hits, "count": len(hits),
				"note": "摘要只出现在本工具结果里，绝不注入聊天上下文；下一步用 dot_chat_grep 取证",
			})
			if err != nil {
				return "", err
			}
			return string(payload), nil
		})
}

// ── 第二阶：dot_chat_grep ────────────────────────────────────────────────────

type grepInput struct {
	SessionIDs   []string `json:"session_ids"`
	Pattern      string   `json:"pattern"`
	Sender       string   `json:"sender,omitempty"`
	ContextLines int      `json:"context_lines,omitempty"`
	MaxHits      int      `json:"max_hits,omitempty"`
}

// GrepHit 是一次词法命中（带 QuoteRef 锚点与上下文行）。
type GrepHit struct {
	SessionID string   `json:"session_id"`
	Quote     QuoteRef `json:"quote"`
	Sender    string   `json:"sender,omitempty"`
	Role      string   `json:"role,omitempty"`
	Text      string   `json:"text"`
	Context   []string `json:"context,omitempty"`
}

// QuoteRef 是跨工具回传的引用锚（与 contract/dto.QuoteRef 同词表的字面量形状；
// 本包不 import contract——工具结果的 wire 形状由 DTO 在 GUI 消费面映射）。
type QuoteRef struct {
	SourceSessionID string `json:"source_session_id"`
	SourceMessageID string `json:"source_message_id"`
	SenderName      string `json:"sender_name,omitempty"`
	Excerpt         string `json:"excerpt,omitempty"`
}

// grepSessions 是二阶检索的可测核心：确定性大小写不敏感词法匹配 + 上下文行 +
// QuoteRef 锚点。空 pattern = 显式拒绝（不给"全量倒会话"留口子）。
func grepSessions(deps Deps, input grepInput) ([]GrepHit, error) {
	if deps.Transcripts == nil {
		return nil, fmt.Errorf("dotchat: 分片读端口未装配")
	}
	pattern := strings.ToLower(strings.TrimSpace(input.Pattern))
	if pattern == "" {
		return nil, fmt.Errorf("dotchat: pattern 不能为空（跨会话检索必须有明确取证目标）")
	}
	if len(input.SessionIDs) == 0 {
		return nil, fmt.Errorf("dotchat: session_ids 不能为空（先用 dot_session_digest_lookup 定位候选）")
	}
	maxHits := input.MaxHits
	if maxHits <= 0 {
		maxHits = capOf(deps.MaxHits)
	}
	contextLines := input.ContextLines
	if contextLines < 0 {
		contextLines = 0
	}
	sender := strings.ToLower(strings.TrimSpace(input.Sender))
	hits := make([]GrepHit, 0, 4)
	for _, sessionID := range input.SessionIDs {
		rows, err := deps.Transcripts.Rows(strings.TrimSpace(sessionID))
		if err != nil {
			return nil, fmt.Errorf("dotchat: 读会话 %s 失败: %w", sessionID, err)
		}
		for index, row := range rows {
			if sender != "" && strings.ToLower(row.Sender) != sender && strings.ToLower(row.Role) != sender {
				continue
			}
			if !strings.Contains(strings.ToLower(row.Text), pattern) {
				continue
			}
			hit := GrepHit{
				SessionID: sessionID,
				Sender:    row.Sender, Role: row.Role,
				Text: row.Text,
				Quote: QuoteRef{
					SourceSessionID: sessionID,
					SourceMessageID: row.MessageID,
					SenderName:      row.Sender,
					Excerpt:         excerpt(row.Text, pattern),
				},
			}
			if hit.Quote.SourceMessageID == "" {
				hit.Quote.SourceMessageID = fmt.Sprintf("e%d", row.Seq)
			}
			for offset := 1; offset <= contextLines; offset++ {
				if before := index - offset; before >= 0 {
					hit.Context = append(hit.Context, contextLine(rows[before]))
				}
			}
			hits = append(hits, hit)
			if len(hits) >= maxHits {
				sort.SliceStable(hits, func(i, j int) bool {
					if hits[i].SessionID != hits[j].SessionID {
						return hits[i].SessionID < hits[j].SessionID
					}
					return hits[i].Quote.SourceMessageID < hits[j].Quote.SourceMessageID
				})
				return hits, nil
			}
		}
	}
	return hits, nil
}

func registerGrepTool(runtime toolRegistrar, deps Deps) {
	runtime.RegisterTool(
		"dot_chat_grep",
		"在指定的聊天会话分片里做确定性词法检索（大小写不敏感），返回命中原文、上下文"+
			"与可定位的引用锚（QuoteRef）。第二阶跨会话回忆：候选会话来自 "+
			"dot_session_digest_lookup；只读你自己的管辖范围外的会话会被结构性拒绝。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"session_ids":   map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "候选聊天会话（来自一阶检索）"},
				"pattern":       map[string]interface{}{"type": "string", "description": "检索词（大小写不敏感子串）"},
				"sender":        map[string]interface{}{"type": "string", "description": "可选：按发送者/角色过滤"},
				"context_lines": map[string]interface{}{"type": "integer", "description": "命中行之前附带的上下文行数（缺省 0）"},
				"max_hits":      map[string]interface{}{"type": "integer", "description": "命中上限（缺省 30）"},
			},
			"required": []string{"session_ids", "pattern"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotIDFromCtx(ctx)
			if err != nil {
				return "", err
			}
			var input grepInput
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_chat_grep 参数解析失败: %w", err)
			}
			if err := authorizeSessions(deps, dotID, input.SessionIDs); err != nil {
				return "", err
			}
			hits, err := grepSessions(deps, input)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]interface{}{
				"hits": hits, "count": len(hits),
				"note": "命中带 QuoteRef（source_session_id + source_message_id）；回复引用请把它填进 im_send 的 quote",
			})
			if err != nil {
				return "", err
			}
			return string(payload), nil
		})
}

// ── 第三阶：dot_chat_inspect ─────────────────────────────────────────────────

type inspectInput struct {
	SessionID string `json:"session_id"`
	Question  string `json:"question"`
}

// inspectSession 是三阶检索的可测核心：词法搜不到时对目标会话做**只读总结**——
// 服务端 Summarizer 完成（QuickChat），回灌管家的只有结论 + QuoteRef 锚点，
// 原文绝不回灌（零上下文污染的落点）。
func inspectSession(ctx context.Context, deps Deps, input inspectInput) (map[string]interface{}, error) {
	if deps.Transcripts == nil || deps.Summarizer == nil {
		return nil, fmt.Errorf("dotchat: 总结面未装配（inspect 阶段不可用时不静默降级成原文回灌）")
	}
	sessionID := strings.TrimSpace(input.SessionID)
	question := strings.TrimSpace(input.Question)
	if sessionID == "" || question == "" {
		return nil, fmt.Errorf("dotchat: inspect 需要 session_id 与 question")
	}
	rows, err := deps.Transcripts.Rows(sessionID)
	if err != nil {
		return nil, fmt.Errorf("dotchat: 读会话 %s 失败: %w", sessionID, err)
	}
	transcript := renderForInspect(rows, capOf(deps.MaxInspectChars))
	summary, err := deps.Summarizer.SummarizeChat(ctx, question, transcript)
	if err != nil {
		return nil, fmt.Errorf("dotchat: 总结失败: %w", err)
	}
	quote := QuoteRef{SourceSessionID: sessionID}
	if len(rows) > 0 {
		first := rows[0]
		quote.SourceMessageID = first.MessageID
		if quote.SourceMessageID == "" {
			quote.SourceMessageID = fmt.Sprintf("e%d", first.Seq)
		}
		quote.SenderName = first.Sender
		quote.Excerpt = truncateRunes(first.Text, 120)
	}
	return map[string]interface{}{
		"session_id": sessionID,
		"summary":    strings.TrimSpace(summary),
		"quote":      quote,
		"note":       "总结在服务端完成，原文不回灌；引用锚已附（填进 im_send 的 quote）",
	}, nil
}

func registerInspectTool(runtime toolRegistrar, deps Deps) {
	runtime.RegisterTool(
		"dot_chat_inspect",
		"对一个目标聊天会话提出具体问题，由服务端只读总结并只回灌结论与引用锚"+
			"（原文不进你的上下文）。第三阶跨会话回忆：仅当 dot_chat_grep 词法搜不到时使用，"+
			"一次只针对一个会话。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"session_id": map[string]interface{}{"type": "string", "description": "目标聊天会话"},
				"question":   map[string]interface{}{"type": "string", "description": "要总结回答的具体问题"},
			},
			"required": []string{"session_id", "question"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotIDFromCtx(ctx)
			if err != nil {
				return "", err
			}
			var input inspectInput
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_chat_inspect 参数解析失败: %w", err)
			}
			if err := authorizeSessions(deps, dotID, []string{input.SessionID}); err != nil {
				return "", err
			}
			result, err := inspectSession(ctx, deps, input)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(result)
			if err != nil {
				return "", err
			}
			return string(payload), nil
		})
}
