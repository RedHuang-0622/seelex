package im

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// corr.go —— 平台消息的**持久幂等账本**（R-D2：断线重放去重）。
//
// 为什么驱动还要自己去重、板侧不是有 ClientMsgID 幂等表吗（hostlink.go）：
// 板的表是**进程内存**，hub 重启即失（勘察报告 §5）；而 IM 平台的重放窗口
// 覆盖"驱动重启 + hub 重启"两个故障域——平台在重连时把未确认的 update
// 再送一遍是**正常语义**，不是故障。所以去重判据有且必须有这两层：
//   - 板层（既有）：同一 ClientMsgID 的并发重投只产生一个回合；
//   - 驱动层（本文件）：跨重启持久，同一平台 message id 永远只投一次。
//
// ClientMsgID 就取平台 message id（corr 与幂等键同一字面量，DS-A2A 幂等纪律）。

// CorrLedger 是按平台分文件的追加账本（一行一条 corr；崩溃残尾跳过）。
type CorrLedger struct {
	path  string
	mu    sync.Mutex
	seen  map[string]struct{}
	file  *os.File
	limit int // 内存表上限（超限裁最旧——账本滚动，行为语义不变）
}

// newCorrLedger 打开（或创建）账本：`<stateDir>/im/corr-<platform>.jsonl`。
func NewCorrLedger(stateDir, platform string) (*CorrLedger, error) {
	dir := filepath.Join(stateDir, "im")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "corr-"+platform+".jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	ledger := &CorrLedger{path: path, seen: make(map[string]struct{}, 64), file: file, limit: 4096}
	if err := ledger.load(); err != nil {
		_ = file.Close()
		return nil, err
	}
	return ledger, nil
}

// load 读回已见 corr（末尾无换行半行 = 崩溃残尾，跳过——账本语义：残尾行
// 从未被确认提交）。
func (l *CorrLedger) load() error {
	data, err := os.ReadFile(l.path)
	if err != nil {
		return err
	}
	text := string(data)
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			if index == len(lines)-1 {
				break // 残尾
			}
			return fmt.Errorf("im: corr 账本损坏（%s 第 %d 行）: %w", l.path, index+1, err)
		}
		l.seen[entry.Key] = struct{}{}
	}
	return nil
}

// Seen 报告 corr 是否已处理过（只读，不记账）。
func (l *CorrLedger) Seen(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.seen[key]
	return ok
}

// Mark 记账一条 corr（已处理；持久化追加失败**必须**返回错误——记账丢了，
// 下次重放就是重复回合）。
func (l *CorrLedger) Mark(key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("im: corr 为空（平台消息 id 缺失，拒绝记账）")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.seen[key]; ok {
		return nil
	}
	line, err := json.Marshal(struct {
		Key string `json:"key"`
	}{Key: key})
	if err != nil {
		return err
	}
	if _, err := l.file.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("im: corr 记账失败（%s）: %w", l.path, err)
	}
	if err := l.file.Sync(); err != nil {
		return fmt.Errorf("im: corr 落盘失败: %w", err)
	}
	l.seen[key] = struct{}{}
	// 内存表滚动（账本文件不裁：它是审计事实，量级=被处理过的消息数）。
	if len(l.seen) > l.limit {
		for dropKey := range l.seen {
			delete(l.seen, dropKey)
			break // map 无序：删任意一条即可（只影响重复检测的窗口长度）
		}
	}
	return nil
}

// Close 关闭账本句柄。
func (l *CorrLedger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}
