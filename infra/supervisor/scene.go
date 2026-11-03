package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 本文件是**现场台账**：上一次运行把哪个会话交给了哪个 pid。
//
// 为什么需要它（两条幂等判据里的一条）：落在磁盘上的"pid 还活着"比板上那一行更早可用——
// 宿主刚起来、host.register 还没写进板的路由表时，读板只会得到"没人承载"。
// 那次读如果直接触发第二次拉起，同一个会话就有两个宿主争同一份写权
// （lease fencing 会把较旧的那个踢掉，但那是"抖一下"，不是"正确"）。
//
// 台账也是**关机级联跨重启**能工作的前提：级联按台账里的 pid 逐个等退出/兜底杀，
// 进程句柄由传输面按 pid 重新造（见 Options.Process）。
//
// 落盘口径：一次写全量（temp + rename），不做追加——台账只有几十行，
// 全量写比增量写少一整套"半行 JSON"的修复逻辑。

// sceneVersion 是台账格式版本（形状变了才升；升了要能读老版本或显式拒绝）。
const sceneVersion = 1

// sceneEntry 是一个现场：会话 → 承载它的 pid。
type sceneEntry struct {
	SessionID string    `json:"session_id"`
	PID       int       `json:"pid"`
	SpawnedAt time.Time `json:"spawned_at,omitempty"`
}

// sceneFile 是台账的落盘形状。
type sceneFile struct {
	Version  int          `json:"version"`
	Sessions []sceneEntry `json:"sessions"`
}

// scene 是台账句柄（内存视图 + 落点）。空台账 = 干净地面。
type scene struct {
	path    string
	records map[string]sceneEntry
}

// scenePath 是台账落点：`<StateDir>/supervisor/scene.json`。
func scenePath(stateDir string) string {
	return filepath.Join(stateDir, "supervisor", "scene.json")
}

// newScene 读回既有台账（不存在 = 空台账；坏文件按空台账处理，原文件留着供排查）。
func newScene(path string) *scene {
	loaded := &scene{path: path, records: map[string]sceneEntry{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return loaded
	}
	var parsed sceneFile
	if json.Unmarshal(data, &parsed) != nil || parsed.Version != sceneVersion {
		return loaded
	}
	for _, entry := range parsed.Sessions {
		id := strings.TrimSpace(entry.SessionID)
		if id == "" {
			continue
		}
		loaded.records[id] = sceneEntry{SessionID: id, PID: entry.PID, SpawnedAt: entry.SpawnedAt}
	}
	return loaded
}

// pidOf 返回台账里记录的 pid（0 = 没有记录）。
func (s *scene) pidOf(sessionID string) int {
	if s == nil {
		return 0
	}
	if entry, ok := s.records[sessionID]; ok {
		return entry.PID
	}
	return 0
}

// record 记一个现场（同会话覆盖：一个会话只有一个承载者）。
func (s *scene) record(sessionID string, pid int, at time.Time) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	s.records[sessionID] = sceneEntry{SessionID: sessionID, PID: pid, SpawnedAt: at.UTC()}
}

// forget 抹掉一个现场（回退时用：这个会话现在没有承载者）。
func (s *scene) forget(sessionID string) {
	if s == nil {
		return
	}
	delete(s.records, sessionID)
}

// entries 按会话 ID 稳定排序返回全部现场（级联顺序要可引用、可断言）。
func (s *scene) entries() []sceneEntry {
	if s == nil {
		return nil
	}
	out := make([]sceneEntry, 0, len(s.records))
	for _, entry := range s.records {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out
}

// save 全量落盘（temp + rename：读者永远看到一份完整的台账）。
func (s *scene) save() error {
	if s == nil || strings.TrimSpace(s.path) == "" {
		return errors.New("supervisor: 台账没有落点")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("supervisor: 建台账目录失败: %w", err)
	}
	payload, err := json.MarshalIndent(sceneFile{Version: sceneVersion, Sessions: s.entries()}, "", "  ")
	if err != nil {
		return fmt.Errorf("supervisor: 台账序列化失败: %w", err)
	}
	temporary := s.path + ".tmp"
	if err := os.WriteFile(temporary, payload, 0o644); err != nil {
		return fmt.Errorf("supervisor: 写台账失败: %w", err)
	}
	if err := os.Rename(temporary, s.path); err != nil {
		return fmt.Errorf("supervisor: 换上台账失败: %w", err)
	}
	return nil
}

// clear 清掉全部现场并落盘（级联收完之后：下一次开机从干净的地面开始）。
func (s *scene) clear() error {
	if s == nil {
		return nil
	}
	s.records = map[string]sceneEntry{}
	return s.save()
}
