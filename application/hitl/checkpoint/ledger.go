// 回退账本：append-only JSONL。
//
// 与 `wi-p5-ledger` 的关系（刻意只做"写一行 + 给统一口径"，不做第二套账本）：
//   - 本文件只负责**落一行**：`{decision_id, at, actor, kind, option, reason,
//     outcome, rollback_of, duration_ns, checkpoint, worktree, session}`；
//   - 目录与文件名是 ledger 的默认落点（`<project>/.seelex/decisions/ledger.jsonl`，
//     见 docs/arch/hitl-control-plane.md §3.2/§8 末条），ledger 是这条流的**唯一**
//     读取者（导出、审计、看板"待你拍板"列都从它派生）；
//   - 本包不读回自己的行，也不做索引/轮转：账本一旦被写入不得改写（append-only
//     是它的全部价值），要改只能追加新行。
package checkpoint

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DefaultLedgerPath 是决策账本的默认落点（相对项目根）。
const DefaultLedgerPath = ".seelex/decisions/ledger.jsonl"

// LedgerFile 是 Recorder 的默认实现：单文件 append-only JSONL。
type LedgerFile struct {
	// Path 是账本文件绝对路径（空 = 由 projectRoot + DefaultLedgerPath 推出）。
	Path string
	// Now 可注入时钟（测试用；生产为 nil = time.Now().UTC()）。
	Now func() time.Time
	mu  sync.Mutex
}

// NewLedgerFile 用工作树（或数据根）作为项目根构造账本写入面。
func NewLedgerFile(projectRoot string) *LedgerFile {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return &LedgerFile{Path: ""}
	}
	return &LedgerFile{Path: filepath.Join(root, filepath.FromSlash(DefaultLedgerPath))}
}

// Append 追加一行并 fsync：回滚的账必须在进程崩掉后也还在。
func (ledger *LedgerFile) Append(entry LedgerEntry) (string, error) {
	if ledger == nil || strings.TrimSpace(ledger.Path) == "" {
		return "", ErrLedgerRequired
	}
	now := time.Now().UTC()
	if ledger.Now != nil {
		now = ledger.Now().UTC()
	}
	if strings.TrimSpace(entry.DecisionID) == "" {
		entry.DecisionID = "decision-" + now.Format("20060102T150405.000000000Z")
	}
	entry.At = now
	payload, err := json.Marshal(entry)
	if err != nil {
		return "", fmt.Errorf("checkpoint: encode ledger entry: %w", err)
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(ledger.Path), 0o700); err != nil {
		return "", err
	}
	file, err := os.OpenFile(ledger.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err := file.Write(append(payload, '\n')); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	return entry.DecisionID, nil
}
