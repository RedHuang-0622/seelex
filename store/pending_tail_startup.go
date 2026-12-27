package store

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// 启动 / 关闭时的草稿段（pending-tail）处置。
//
// 事实模型（与 store/pending_tail.go 同一套判据）：
//   - head.LastSeq 仍是**发布点**：seq > LastSeq 的行对读者不可见；
//   - head.PendingSeq / PendingSHA256 是写者留下的「完整提交意图」：
//     整段草稿 append+flush 成功后写入（见 markPendingTailLocked）；
//   - 启动扫描（reconcilePendingTails）：标记与盘上草稿段完全一致 → 发布；
//     否则 → 半截提交，显式丢弃并留日志诊断。旧 head（无标记）一律跳过，
//     继续由应用层冷加载的既有 pending-tail 协议处理（兼容路径）；
//   - 正常关闭（flushPendingTails）：对本进程写过草稿段的会话尽量发布完整段。
//
// 会话枚举只做 project-*/session-* 与 chat_sessions/*（Dot 旧目录只读冻结，
// 不产生新草稿段）。活租约（未过期的 holder）一律跳过：另一个进程可能仍在写。

// reconcilePendingTails 扫描数据根下所有带 pending 标记的 message head。
// scope 非 nil 且非全权时只处理本进程承载的会话（sessiond）。
func reconcilePendingTails(store *storeEngine) {
	if store == nil {
		return
	}
	roots, err := sessionRootsUnder(store.root)
	if err != nil {
		log.Printf("session storage: pending-tail 启动扫描失败（根=%s）：%v", store.root, err)
		return
	}
	if len(roots) == 0 {
		return
	}
	leases := NewLeaseEpochStore(store.root)
	now := time.Now()
	for _, sessionRoot := range roots {
		if !isLayoutSessionDir(sessionRoot) {
			continue
		}
		headFile, err := store.layout.ReadHeadAt(sessionRoot, moduleMessage)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			log.Printf("session storage: pending-tail 启动扫描跳过 %s（head 不可读）：%v", sessionRoot, err)
			continue
		}
		head, err := decodeHeadPayload[messageHead](headFile)
		if err != nil {
			log.Printf("session storage: pending-tail 启动扫描跳过 %s（payload 不可解）：%v", sessionRoot, err)
			continue
		}
		if head.PendingSeq == 0 || head.PendingSeq <= head.LastSeq {
			continue
		}
		if scope := store.scope; scope != nil && !scope.Unrestricted() && scope.SessionID != head.SessionID {
			continue
		}
		if row, readErr := leases.Read(head.SessionID); readErr == nil && row.Live(now) {
			// 有活持有者：草稿段可能正在被写，交给该进程的关闭 flush / 下次启动。
			continue
		}
		reconcilePendingTailAt(store, sessionRoot, head)
	}
}

// reconcilePendingTailAt 对一个会话执行「发布完整段 / 丢弃半截段」二选一。
func reconcilePendingTailAt(store *storeEngine, sessionRoot string, head messageHead) {
	dir := filepath.Join(sessionRoot, "message")
	rows, _, duplicate, err := scanPendingTailAt(dir, head)
	if err != nil {
		log.Printf("session storage: pending-tail 读取失败 session=%s：%v", head.SessionID, err)
		return
	}
	status, reason := storesession.ClassifyDeclaredPendingTail(head, rows, duplicate)
	now := time.Now().UTC()
	switch status {
	case PendingTailRecoverable:
		published, err := buildPendingTailPublish(dir, head, rows)
		if err != nil {
			log.Printf("session storage: pending-tail 重建分片索引失败 session=%s：%v", head.SessionID, err)
			return
		}
		if _, err := store.layout.PublishAt(sessionRoot, head.SessionID, moduleMessage, published.LastCommitID, published, now); err != nil {
			log.Printf("session storage: pending-tail 发布失败 session=%s：%v", head.SessionID, err)
			return
		}
		log.Printf("session storage: pending-tail 完整提交已发布 session=%s last_seq=%d..%d rows=%d",
			head.SessionID, head.LastSeq, published.LastSeq, len(rows))
	case PendingTailIncomplete, PendingTailGap:
		// 显式丢弃：截掉发布点之后的行（含崩溃残尾），再清标记——这一步是
		// 可观测的清理，不是读侧隐式提升。Gap（不连续/重复 seq）同样不可发布。
		if err := reapUnpublishedAt(dir, head); err != nil {
			log.Printf("session storage: pending-tail 丢弃失败 session=%s：%v", head.SessionID, err)
			return
		}
		cleared := head
		cleared.PendingSeq = 0
		cleared.PendingSHA256 = ""
		if _, err := store.layout.PublishAt(sessionRoot, head.SessionID, moduleMessage, cleared.LastCommitID, cleared, now); err != nil {
			log.Printf("session storage: pending-tail 清标记失败 session=%s：%v", head.SessionID, err)
			return
		}
		log.Printf("session storage: pending-tail 未完成草稿段已显式丢弃 session=%s pending_seq=%d 盘上=%s reason=%s",
			head.SessionID, head.PendingSeq, rowsRange(rows), reason)
	}
}

// flushPendingTails 在正常关闭时发布本进程写过的完整草稿段（半截段保留给
// 下一次启动扫描判定，关闭路径不隐式丢弃）。
func flushPendingTails(store *storeEngine) {
	if store == nil {
		return
	}
	store.registryMu.RLock()
	keys := make([]Key, 0, len(store.sessionMu))
	for _, locks := range store.sessionMu {
		if locks == nil || locks.draftTail.Load() == nil {
			continue
		}
		if strings.TrimSpace(locks.key.SessionID) == "" {
			continue
		}
		keys = append(keys, locks.key)
	}
	store.registryMu.RUnlock()
	sort.Slice(keys, func(i, j int) bool { return keys[i].SessionID < keys[j].SessionID })
	for _, key := range keys {
		report, err := store.recoverPendingTail(key)
		if err != nil {
			log.Printf("session storage: pending-tail 关闭 flush 失败 session=%s：%v", key.SessionID, err)
			continue
		}
		switch report.Status {
		case PendingTailRecovered:
			log.Printf("session storage: pending-tail 关闭时已发布完整草稿段 session=%s last_seq=%d..%d rows=%d",
				key.SessionID, report.HeadSeq, report.TailTo, report.RowCount())
		case PendingTailIncomplete:
			log.Printf("session storage: pending-tail 关闭时草稿段不完整，保留待下次启动判定 session=%s pending_seq=%d reason=%s",
				key.SessionID, report.PendingSeq, report.Reason)
		}
	}
}

// sessionRootsUnder 枚举数据根下的会话目录（project-*/session-* 与
// chat_sessions/*）。返回绝对/清洁路径，按字典序稳定排序。
//
// 为什么不像索引重建那样复用 SessionScanner：它读的是"身份/标题/最后 seq"事实
// 并做 chat 合并，不返回目录路径；启动恢复需要的是**物理会话根**（按目录读
// metadata/message.json）。两者长得像但判据不同、失败取向不同（扫描器逐条
// 收集失败供索引使用；这里对单条目录只跳过并留日志），刻意不合并。
func sessionRootsUnder(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read data root %q: %w", root, err)
	}
	roots := make([]string, 0, len(entries))
	for _, project := range entries {
		if !project.IsDir() || !strings.HasPrefix(project.Name(), "project-") {
			continue
		}
		projectDir := filepath.Join(root, project.Name())
		sessions, readErr := os.ReadDir(projectDir)
		if readErr != nil {
			log.Printf("session storage: pending-tail 扫描跳过项目目录 %s：%v", projectDir, readErr)
			continue
		}
		for _, session := range sessions {
			if session.IsDir() && strings.HasPrefix(session.Name(), "session-") {
				roots = append(roots, filepath.Join(projectDir, session.Name()))
			}
		}
	}
	chatRoot := storeroot.ChatSessionsRoot(root)
	if chats, chatErr := os.ReadDir(chatRoot); chatErr == nil {
		for _, entry := range chats {
			if entry.IsDir() && entry.Name() != "_index" {
				roots = append(roots, filepath.Join(chatRoot, entry.Name()))
			}
		}
	} else if !errors.Is(chatErr, fs.ErrNotExist) {
		log.Printf("session storage: pending-tail 扫描跳过聊天会话根 %s：%v", chatRoot, chatErr)
	}
	sort.Strings(roots)
	return roots, nil
}

// rowsRange 把草稿行压成「首..末」人读区间（诊断用；无行返回 "-"）。
func rowsRange(rows []Event) string {
	if len(rows) == 0 {
		return "-"
	}
	return fmt.Sprintf("%d..%d", rows[0].Seq, rows[len(rows)-1].Seq)
}
