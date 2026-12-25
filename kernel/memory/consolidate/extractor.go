package consolidate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const defaultMaxSessionTokens = 8000

// SessionMeta 描述候选会话的只读元数据。
type SessionMeta struct {
	SessionID   string
	SessionKind string
	HeadSeq     uint64
	UpdatedAt   time.Time
	Active      bool
}

// CompactFrame 表示会话已压缩的上下文帧（只取 Chapter2 摘要）。
type CompactFrame struct {
	Chapter2 string
	ToSeq    uint64
}

// ToolCallSummary 表示一次工具调用的最小摘要（不包含 tool output 正文）。
type ToolCallSummary struct {
	Name string
	OK   bool
}

// SessionEvent 表示单条会话事件，裁剪器会彻底忽略 tool 正文与 Reasoning。
type SessionEvent struct {
	Seq       uint64
	Role      string
	Text      string
	ToolCalls []ToolCallSummary
	Reasoning string
}

// SessionTranscript 是单个会话的只读信号快照（供 TTL 过期时的冷路径增量摘要兜底）。
type SessionTranscript struct {
	Meta          SessionMeta
	CompactFrames []CompactFrame
	Events        []SessionEvent
}

// SessionDigest 是单个会话经确定性裁剪后的高信噪比摘要。
type SessionDigest struct {
	SessionID       string
	HeadSeq         uint64
	UserTurns       int
	DigestText      string
	EstimatedTokens int
	ContentHash     string
}

// ExtractSessionDigest 对单个会话执行确定性信号裁剪（冷路径兜底）：
//   - 若有 CompactFrames：保留各帧 Chapter2 摘要 + 尾窗未压缩事件；
//   - 否则保留全部 user 消息 + assistant 末尾结论段 + tool call 名称与 ok/err；
//   - 彻底跳过 tool output 正文与 reasoning_content，并强制封顶在 maxTokens 内。
func ExtractSessionDigest(transcript SessionTranscript, maxTokens int) (SessionDigest, error) {
	if maxTokens <= 0 {
		maxTokens = defaultMaxSessionTokens
	}
	var b strings.Builder
	var compactToSeq uint64
	if len(transcript.CompactFrames) > 0 {
		b.WriteString("[Compacted Chapters]\n")
		for _, frame := range transcript.CompactFrames {
			if frame.ToSeq > compactToSeq {
				compactToSeq = frame.ToSeq
			}
			ch := strings.TrimSpace(frame.Chapter2)
			if ch != "" {
				b.WriteString(ch)
				b.WriteByte('\n')
			}
		}
	}

	userTurns := 0
	for _, ev := range transcript.Events {
		if compactToSeq > 0 && ev.Seq <= compactToSeq {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(ev.Role))
		switch role {
		case "user":
			text := strings.TrimSpace(ev.Text)
			if text == "" {
				continue
			}
			userTurns++
			fmt.Fprintf(&b, "[turn %d user] %s\n", ev.Seq, text)
		case "assistant":
			if len(ev.ToolCalls) > 0 {
				calls := make([]string, 0, len(ev.ToolCalls))
				for _, tc := range ev.ToolCalls {
					status := "err"
					if tc.OK {
						status = "ok"
					}
					calls = append(calls, fmt.Sprintf("%s(%s)", strings.TrimSpace(tc.Name), status))
				}
				fmt.Fprintf(&b, "[turn %d tools] %s\n", ev.Seq, strings.Join(calls, ", "))
			}
			// 彻底跳过 ev.Reasoning，仅保留末尾结论段。
			conclusion := extractConclusion(ev.Text)
			if conclusion != "" {
				fmt.Fprintf(&b, "[turn %d assistant] %s\n", ev.Seq, conclusion)
			}
		case "tool":
			// 彻底跳过 tool output 正文。
			continue
		}
	}

	digestText := strings.TrimSpace(b.String())
	digestText = truncateToTokenBudget(digestText, maxTokens)
	estTokens := estimateTokens(digestText)

	sum := sha256.Sum256([]byte(digestText))
	contentHash := hex.EncodeToString(sum[:])

	return SessionDigest{
		SessionID:       transcript.Meta.SessionID,
		HeadSeq:         transcript.Meta.HeadSeq,
		UserTurns:       userTurns,
		DigestText:      digestText,
		EstimatedTokens: estTokens,
		ContentHash:     contentHash,
	}, nil
}

// ComputeWindowHash 对本批会话摘要集合计算确定性窗口哈希（按 SessionID 排序）。
func ComputeWindowHash(digests []SessionDigest) string {
	if len(digests) == 0 {
		return ""
	}
	ordered := make([]SessionDigest, len(digests))
	copy(ordered, digests)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].SessionID < ordered[j].SessionID
	})
	var b strings.Builder
	for _, d := range ordered {
		fmt.Fprintf(&b, "%s:%d:%s\n", d.SessionID, d.HeadSeq, d.ContentHash)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func extractConclusion(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "\n\n")
	for i := len(parts) - 1; i >= 0; i-- {
		p := strings.TrimSpace(parts[i])
		if p != "" {
			return p
		}
	}
	return trimmed
}

func estimateTokens(text string) int {
	if text == "" {
		return 0
	}
	return (len(text) + 3) / 4
}

func truncateToTokenBudget(text string, maxTokens int) string {
	if maxTokens <= 0 || estimateTokens(text) <= maxTokens {
		return text
	}
	const marker = "\n[truncated]"
	maxBytes := maxTokens*4 - len(marker)
	if maxBytes <= 0 {
		return "[truncated]"
	}
	if len(text) <= maxBytes {
		return text
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return strings.TrimSpace(text[:cut]) + marker
}
