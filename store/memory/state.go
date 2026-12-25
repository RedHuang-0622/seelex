package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 状态与锁文件名。
const (
	// StateFile 是作用域并半格水位状态文件。
	StateFile = "memory_state.json"
	// LockFile 是 OS 内核级短排他写锁文件（~2ms 落盘临界区兜底）。
	LockFile = ".memory.lock"
)

// ScopeState 记录单个作用域的并半格会话左指针水位与最近一次收敛标识。
type ScopeState struct {
	Scope               string            `json:"scope,omitempty"`
	LeftCursors         map[string]uint64 `json:"left_cursors,omitempty"`
	LastConsolidationID string            `json:"last_consolidation_id,omitempty"`
	UpdatedAt           time.Time         `json:"updated_at,omitempty"`
}

// StatePath 返回作用域状态文件 memory_state.json 路径。
func StatePath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), StateFile)
}

// LockPath 返回作用域 OS 文件锁路径 `<scopeDir>/.memory.lock`。
func LockPath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), LockFile)
}

// JoinCursors 对两份会话左指针表执行并半格合并：(a ⊔ b)[s] = max(a[s], b[s])。
// 满足交换律、结合律、幂等律与单调不倒退；返回全新 map，不修改入参。
func JoinCursors(a, b map[string]uint64) map[string]uint64 {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make(map[string]uint64, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		if cur, ok := out[k]; !ok || v > cur {
			out[k] = v
		}
	}
	return out
}

// LoadScopeState 读取作用域并半格状态；文件不存在时返回空 ScopeState 且不建目录。
func LoadScopeState(baseDir, scope string) (ScopeState, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return ScopeState{}, err
	}
	return loadScopeStateUnlocked(baseDir, normalized)
}

func loadScopeStateUnlocked(baseDir, normalizedScope string) (ScopeState, error) {
	raw, err := storeroot.ReadSharedFile(StatePath(baseDir, normalizedScope))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ScopeState{Scope: normalizedScope}, nil
		}
		return ScopeState{}, fmt.Errorf("memory: 读取状态文件失败: %w", err)
	}
	var state ScopeState
	if err := json.Unmarshal(raw, &state); err != nil {
		return ScopeState{}, fmt.Errorf("memory: 解码状态文件失败: %w", err)
	}
	if state.Scope == "" {
		state.Scope = normalizedScope
	}
	return state, nil
}

// SaveScopeState 在 OS 短排他锁保护下原子写入 memory_state.json。
func SaveScopeState(ctx context.Context, baseDir, scope string, state ScopeState) error {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return fmt.Errorf("memory: %s 记忆缺少落点目录", normalized)
	}
	if state.Scope == "" {
		state.Scope = normalized
	}
	ledger := LedgerPath(base, normalized)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	return storeroot.WithFileLock(ctx, LockPath(base, normalized), func() error {
		return saveScopeStateUnlocked(base, normalized, state)
	})
}

func saveScopeStateUnlocked(baseDir, normalizedScope string, state ScopeState) error {
	dir := Dir(baseDir, normalizedScope)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("memory: 建状态目录失败: %w", err)
	}
	if state.Scope == "" {
		state.Scope = normalizedScope
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("memory: 编码状态文件失败: %w", err)
	}
	raw = append(raw, '\n')
	return storeroot.WriteAtomic(StatePath(baseDir, normalizedScope), raw, 0o600)
}
