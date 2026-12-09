package startup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/store/root"
)

// -store（会话数据根）解析与 hub/sessiond 同源比对。
//
// 规则（唯一判据在本文件）：
//   - 相对路径按**启动根**（启动进程的 CWD，由调用方在最早的数据根 owner 处
//     捕获一次）解析成绝对路径；此后 hub 把绝对值传给 sessiond，下游不再按
//     自己的 CWD 二次解析；
//   - 已经绝对的路径原样返回（幂等），因此"同一相对 -store + 同一启动根"在
//     任意 CWD 下都落到同一个根；
//   - 旧相对路径用法必须告警（Warnings），数据根不存在时也明确说"首次写入
//     将新建"，不静默吞掉；
//   - hub 在自己 stateDir 的 session-root.json 记录权威根；sessiond 启动时
//     比对，不一致显式拒绝并点名两个根（防止从不同目录启动落到不同数据根）。

// SessionRootMarkerFileName 是 stateDir 下的数据根记录文件名（hub 写、sessiond 读）。
const SessionRootMarkerFileName = "session-root.json"

// SessionStorageRoot 是 -store 的解析结果。
type SessionStorageRoot struct {
	// Given 是命令行原始值（诊断用，可能是相对路径）。
	Given string
	// StorePath 是绝对化的 sessions 目录（下游只消费这个值）。
	StorePath string
	// DataRoot 是 StorePath 的父目录（数据根）。
	DataRoot string
	// LaunchRoot 是解析相对路径时使用的启动根。
	LaunchRoot string
	// Relative 表示原始值是否为相对路径（旧用法告警依据）。
	Relative bool
	// Missing 表示解析后的目录当前不存在（首次写入会新建）。
	Missing bool
}

// ResolveSessionStorageRoot 以当前进程 CWD 为启动根解析 -store。
func ResolveSessionStorageRoot(storePath string) (SessionStorageRoot, error) {
	launchRoot, err := os.Getwd()
	if err != nil {
		return SessionStorageRoot{}, fmt.Errorf("boot: 无法确定启动根（CWD）：%w", err)
	}
	return ResolveSessionStorageRootAt(storePath, launchRoot)
}

// ResolveSessionStorageRootAt 是可测内核：调用方显式给出启动根。
func ResolveSessionStorageRootAt(storePath, launchRoot string) (SessionStorageRoot, error) {
	given := strings.TrimSpace(storePath)
	if given == "" {
		return SessionStorageRoot{}, errors.New("boot: -store 不能为空（不落盘 = 会话变成一次性的）")
	}
	root := strings.TrimSpace(launchRoot)
	if root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return SessionStorageRoot{}, fmt.Errorf("boot: 无法确定启动根（CWD）：%w", err)
		}
		root = cwd
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return SessionStorageRoot{}, fmt.Errorf("boot: 启动根 %q 无法绝对化：%w", root, err)
	}
	resolved := given
	relative := !filepath.IsAbs(given)
	if relative {
		resolved = filepath.Join(absolute, given)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return SessionStorageRoot{}, fmt.Errorf("boot: -store=%q 无法绝对化：%w", given, err)
	}
	missing := false
	if _, statErr := os.Stat(resolved); errors.Is(statErr, os.ErrNotExist) {
		missing = true
	} else if statErr != nil {
		return SessionStorageRoot{}, fmt.Errorf("boot: -store=%q 不可读：%w", resolved, statErr)
	}
	return SessionStorageRoot{
		Given:      given,
		StorePath:  filepath.Clean(resolved),
		DataRoot:   filepath.Dir(filepath.Clean(resolved)),
		LaunchRoot: absolute,
		Relative:   relative,
		Missing:    missing,
	}, nil
}

// Warnings 返回启动时应打印的数据根说明（相对路径旧用法 + 目录不存在）。
func (root SessionStorageRoot) Warnings() []string {
	lines := make([]string, 0, 2)
	if root.Relative {
		lines = append(lines, fmt.Sprintf(
			"session storage: -store=%q 是相对路径（旧用法），已按启动根 %s 解析为 %s；此后由本进程传给下游，不再按各自 CWD 解析",
			root.Given, root.LaunchRoot, root.StorePath))
	}
	if root.Missing {
		lines = append(lines, fmt.Sprintf(
			"session storage: 数据根 %s 不存在，将在首次写入时新建（不静默改用别的目录）", root.StorePath))
	}
	return lines
}

// SessionRootMarker 是 `<stateDir>/session-root.json` 的内容：记录权威数据根
// 与写入方（hub/sessiond）。
type SessionRootMarker struct {
	StorePath  string    `json:"store_path"`
	DataRoot   string    `json:"data_root"`
	Writer     string    `json:"writer"`
	RecordedAt time.Time `json:"recorded_at"`
}

// SessionRootMarkerPath 返回数据根记录文件路径。
func SessionRootMarkerPath(stateDir string) string {
	return filepath.Join(stateDir, SessionRootMarkerFileName)
}

// WriteSessionRootMarker 原子发布数据根记录（失败即上报，不静默降级）。
func WriteSessionRootMarker(stateDir string, sessionRoot SessionStorageRoot, writer string) error {
	if strings.TrimSpace(stateDir) == "" {
		return nil
	}
	marker := SessionRootMarker{
		StorePath:  sessionRoot.StorePath,
		DataRoot:   sessionRoot.DataRoot,
		Writer:     writer,
		RecordedAt: time.Now().UTC(),
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return fmt.Errorf("boot: 编码数据根标记: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf("boot: 建 stateDir %s: %w", stateDir, err)
	}
	if err := root.WriteAtomic(SessionRootMarkerPath(stateDir), data, 0o600); err != nil {
		return fmt.Errorf("boot: 发布数据根标记: %w", err)
	}
	return nil
}

// ReadSessionRootMarker 读取数据根记录；文件不存在返回 os.ErrNotExist。
func ReadSessionRootMarker(stateDir string) (SessionRootMarker, error) {
	data, err := os.ReadFile(SessionRootMarkerPath(stateDir))
	if err != nil {
		return SessionRootMarker{}, err
	}
	var marker SessionRootMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return SessionRootMarker{}, fmt.Errorf("boot: 解析数据根标记 %s: %w", SessionRootMarkerPath(stateDir), err)
	}
	if strings.TrimSpace(marker.StorePath) == "" {
		return SessionRootMarker{}, fmt.Errorf("boot: 数据根标记 %s 缺 store_path", SessionRootMarkerPath(stateDir))
	}
	return marker, nil
}

// CheckSessionRootMarker 校验本进程解析出的根与 stateDir 里记录的权威根。
//
//   - stateDir 为空：没有共享板，跳过（独立进程/测试）；
//   - 标记不存在：由本进程写入（首次启动即建立权威根）；
//   - 与记录一致：放行（已绝对化的值等价比较）；
//   - 不一致：显式拒绝，点名两个根与双方身份——这正是"从不同目录启动落到
//     不同数据根"的事故形态。
func CheckSessionRootMarker(stateDir string, sessionRoot SessionStorageRoot, writer string) error {
	if strings.TrimSpace(stateDir) == "" {
		return nil
	}
	marker, err := ReadSessionRootMarker(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		return WriteSessionRootMarker(stateDir, sessionRoot, writer)
	}
	if err != nil {
		return err
	}
	if sameSessionRoot(marker.StorePath, sessionRoot.StorePath) {
		return nil
	}
	recordedBy := strings.TrimSpace(marker.Writer)
	if recordedBy == "" {
		recordedBy = "未知进程"
	}
	return fmt.Errorf(
		"boot: session storage root 不一致，拒绝启动：%s 记录的是 %s（写入方 %s），本进程（%s）解析到 %s；"+
			"hub 与 sessiond 必须使用同一个 -store（确认要切换数据根时删除 %s 后重试）",
		SessionRootMarkerPath(stateDir), marker.StorePath, recordedBy, writer, sessionRoot.StorePath,
		SessionRootMarkerPath(stateDir))
}

// sameSessionRoot 比较两个绝对根（Windows 路径大小写不敏感）。
func sameSessionRoot(left, right string) bool {
	left = filepath.Clean(left)
	right = filepath.Clean(right)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}
