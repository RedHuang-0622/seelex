package chatsession

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// pending.go —— 群聊**静默记账旁路缓冲**（v30 D4，S04）：群聊处于 dormant/或
// 宿主忙时，人类未 @ 任何 Dot 的消息由 Hub 写入会话级
// `chat_sessions/<id>/pending_context.jsonl`——**零进程、零 LLM**；下次唤醒时
// 宿主（唯一写者）首步 Drain 归并进正式分片。写序与索引账本同一口径：
// 追加 + Sync；读侧容忍崩溃半行；Drain = 读回 + 截断清空（幂等）。

// PendingContextFile 是缓冲文件名。
const PendingContextFile = "pending_context.jsonl"

// PendingContextEntry 是缓冲的一行。
type PendingContextEntry struct {
	// At 是入账时刻（RFC3339Nano）。
	At string `json:"at"`
	// SenderName 是发送者展示名（防裸 id）。
	SenderName string `json:"sender_name,omitempty"`
	// Text 是消息正文。
	Text string `json:"text"`
	// Quote 是可选引用锚（随消息透传）。
	QuoteSourceSessionID string `json:"quote_source_session_id,omitempty"`
	QuoteSourceMessageID string `json:"quote_source_message_id,omitempty"`
	QuoteExcerpt         string `json:"quote_excerpt,omitempty"`
}

// PendingContextPath 返回缓冲文件物理路径。
func PendingContextPath(dataRoot, sessionID string) string {
	return filepath.Join(dataRoot, storeroot.ChatSessionsDirName, strings.TrimSpace(sessionID), PendingContextFile)
}

// AppendPendingContext 入账一条静默消息（追加 + Sync；不触碰正式分片）。
func (s *Store) AppendPendingContext(dataRoot, sessionID string, entry PendingContextEntry) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("store/chatsession: pending 需要 session_id")
	}
	entry.Text = strings.TrimSpace(entry.Text)
	if entry.Text == "" {
		return errors.New("store/chatsession: pending 消息正文为空")
	}
	if entry.At == "" {
		entry.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	path := PendingContextPath(dataRoot, sessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return err
	}
	return file.Sync()
}

// DrainPendingContext 读回全部未归并消息并清空缓冲（宿主唤醒/回合开始的首步；
// 幂等：再次 Drain 返回空）。崩溃半行随截断丢弃（该行从未提交）。
func (s *Store) DrainPendingContext(dataRoot, sessionID string) ([]PendingContextEntry, error) {
	path := PendingContextPath(dataRoot, sessionID)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []PendingContextEntry{}, nil
		}
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	entries := make([]PendingContextEntry, 0, len(lines))
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry PendingContextEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			if index == len(lines)-1 {
				break // 崩溃残尾：从未提交，随清空丢弃
			}
			return nil, fmt.Errorf("store/chatsession: decode pending row: %w", err)
		}
		entries = append(entries, entry)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return entries, nil
}
