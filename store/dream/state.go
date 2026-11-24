package dream

import (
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

// Dream 三域作用域（与 store/memory 同构，互不碰撞）。
const (
	// ScopeProject 是项目作用域：落点 `<项目根>/.seelex/dream/project/`。
	ScopeProject = "project"
	// ScopeGlobal 是全局作用域：落点 `<数据根>/dream/global/`。
	ScopeGlobal = "global"
	// ScopeDot 是 Dot 专属作用域：落点 `<数据根>/dots/<dot_id>/dream/`。
	ScopeDot = "dot"
)

// 目录与文件名常量。
const (
	DirName      = "dream"
	StateFile    = "state.json"
	LockFile     = "dream.lock"
	RunsDir      = "runs"
	RunJSONFile  = "run.json"
	ReportMDFile = "report.md"
)

// SessionMark 记录单个会话被 Dream 巩固后的水位与内容摘要。
type SessionMark struct {
	SessionID   string    `json:"session_id"`
	HeadSeq     uint64    `json:"head_seq"`
	ContentHash string    `json:"content_hash"`
	ProcessedAt time.Time `json:"processed_at"`
	DreamID     string    `json:"dream_id"`
}

// State 是某作用域的 Dream 水位与幂等窗口状态。
type State struct {
	Scope             string                 `json:"scope"`
	LastSuccessAt     time.Time              `json:"last_success_at,omitempty"`
	LastWindowHash    string                 `json:"last_window_hash,omitempty"`
	WatermarkTS       time.Time              `json:"watermark_ts,omitempty"`
	ProcessedSessions map[string]SessionMark `json:"processed_sessions,omitempty"`
}

// NormalizeScope 校验并归一 Dream 作用域。
func NormalizeScope(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ScopeProject:
		return ScopeProject, nil
	case ScopeGlobal:
		return ScopeGlobal, nil
	case ScopeDot:
		return ScopeDot, nil
	case "":
		return "", fmt.Errorf("dream: scope 不能为空（%s / %s / %s）", ScopeProject, ScopeGlobal, ScopeDot)
	default:
		return "", fmt.Errorf("dream: 未知 scope %q（只接受 %s / %s / %s）",
			value, ScopeProject, ScopeGlobal, ScopeDot)
	}
}

// DotBaseDir 返回 Dot 专属基目录：`<dataRoot>/dots/<dotID>`。
func DotBaseDir(dataRoot, dotID string) string {
	return filepath.Join(strings.TrimSpace(dataRoot), "dots", strings.TrimSpace(dotID))
}

// Dir 返回作用域的 Dream 存储目录：
//   - project/global：`<baseDir>/dream/<scope>`
//   - dot：`<baseDir>/dream`（baseDir = `<dataRoot>/dots/<dotID>`）
func Dir(baseDir, scope string) string {
	normalized, err := NormalizeScope(scope)
	if err == nil {
		scope = normalized
	}
	if scope == ScopeDot {
		return filepath.Join(strings.TrimSpace(baseDir), DirName)
	}
	return filepath.Join(strings.TrimSpace(baseDir), DirName, scope)
}

// StatePath 返回作用域状态文件 `state.json` 路径。
func StatePath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), StateFile)
}

// LockPath 返回作用域租约锁文件 `dream.lock` 路径。
func LockPath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), LockFile)
}

// RunDir 返回单次 Dream 运行的报告目录 `runs/<dreamID>`。
func RunDir(baseDir, scope, dreamID string) string {
	return filepath.Join(Dir(baseDir, scope), RunsDir, strings.TrimSpace(dreamID))
}

// LoadState 读取作用域状态；文件不存在时遵循「缺失即状态」空值档，返回零值 State 且不建目录。
func LoadState(baseDir, scope string) (State, error) {
	if _, err := NormalizeScope(scope); err != nil {
		return State{}, err
	}
	data, err := storeroot.ReadSharedFile(StatePath(baseDir, scope))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return State{}, nil
		}
		return State{}, err
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("dream: decode state: %w", err)
	}
	return state, nil
}

// SaveStateAtomic 原子写入作用域状态文件 `state.json`。
func SaveStateAtomic(baseDir, scope string, state State) error {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return err
	}
	if state.Scope == "" {
		state.Scope = normalized
	}
	dir := Dir(baseDir, normalized)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("dream: encode state: %w", err)
	}
	data = append(data, '\n')
	return storeroot.WriteAtomic(StatePath(baseDir, normalized), data, 0o600)
}
