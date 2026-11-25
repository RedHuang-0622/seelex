package dot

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

// migrate.go —— T5 旧注册表与旧 master 会话的一次性幂等导入（docs/arch/dots-storage-jurisdiction.md §2.4 / D6）。
//
// 纪律：旧 `<数据根>/dot/dots.json` 与旧 master 会话**严格保留只读**，不删不改用户数据；
// 导入结果落在 `<数据根>/dots/<dot_id>/dot.json` 并携带 `legacy_import` 标记，重复启动幂等跳过。

const (
	// DotIdentityFile 是每个 Dot 独立目录里的身份文件名（`<数据根>/dots/<id>/dot.json`）。
	DotIdentityFile = "dot.json"
)

// LegacyImportMark 记录一次从旧 master 会话导入的幂等标记。
type LegacyImportMark struct {
	SourceSessionID string    `json:"source_session_id,omitempty"`
	SourceProjectID string    `json:"source_project_id,omitempty"`
	ImportedAt      time.Time `json:"imported_at"`
	ImportedEvents  int       `json:"imported_events"`
}

// DotRecord 是 `<数据根>/dots/<dot_id>/dot.json` 的落盘结构。
type DotRecord struct {
	SchemaVersion int               `json:"schema_version"`
	Dot           Dot               `json:"dot"`
	LegacyImport  *LegacyImportMark `json:"legacy_import,omitempty"`
	UpdatedAt     time.Time         `json:"updated_at,omitempty"`
}

// DotIdentityPath 返回 `<数据根>/dots/<dot_id>/dot.json`。
func DotIdentityPath(dataRoot, dotID string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, strings.TrimSpace(dotID), DotIdentityFile)
}

// ReadDotRecord 读取单个 Dot 的独立身份文件；不存在返回 (DotRecord{}, false, nil)。
func (s *Store) ReadDotRecord(dataRoot, dotID string) (DotRecord, bool, error) {
	path := DotIdentityPath(dataRoot, dotID)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return DotRecord{}, false, nil
		}
		return DotRecord{}, false, fmt.Errorf("store/dot: read %s: %w", path, err)
	}
	var rec DotRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return DotRecord{}, false, fmt.Errorf("store/dot: parse %s: %w", path, err)
	}
	return rec, true, nil
}

// WriteDotRecord 原子写入 `<数据根>/dots/<dot_id>/dot.json`（0600）。
func (s *Store) WriteDotRecord(dataRoot string, rec DotRecord) error {
	normDot, err := normalizeDot(rec.Dot)
	if err != nil {
		return err
	}
	rec.Dot = normDot
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = SchemaVersion
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}
	path := DotIdentityPath(dataRoot, normDot.ID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("store/dot: create dot dir: %w", err)
	}
	payload, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("store/dot: encode dot record: %w", err)
	}
	payload = append(payload, '\n')
	return storeroot.WriteAtomic(path, payload, 0o600)
}

// DeleteDotRecord 删除 `<数据根>/dots/<dot_id>/dot.json`（保留对话/记忆/指针目录不误删）。
func (s *Store) DeleteDotRecord(dataRoot, dotID string) error {
	path := DotIdentityPath(dataRoot, dotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	if err := os.Remove(path); err != nil {
		return err
	}
	return nil
}

// ReadLegacyRegistry 只读读取旧 `<数据根>/dot/dots.json`（仅用于启动迁移兜底）。
func (s *Store) ReadLegacyRegistry(dataRoot string) (Registry, error) {
	data, err := os.ReadFile(RegistryPath(dataRoot))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Registry{SchemaVersion: SchemaVersion}, nil
	case err != nil:
		return Registry{}, err
	}
	var registry Registry
	if err := json.Unmarshal(data, &registry); err != nil {
		return Registry{}, errors.New("store/dot: decode legacy dot registry")
	}
	if registry.SchemaVersion == 0 {
		registry.SchemaVersion = SchemaVersion
	}
	registry.Configured = true
	return registry, nil
}

// MigrateLegacyRegistry 把旧 `<数据根>/dot/dots.json`（只读）导入到 `dots/<id>/dot.json`，
// 并在目标审计流水不存在时一次性导入旧 `dot/dot-events.jsonl` 到 `dots/_audit/dot-events.jsonl`；
// 已有 `dots/<id>/dot.json` 时跳过（幂等），绝不删除或改写旧注册表。
func (s *Store) MigrateLegacyRegistry(dataRoot string) (int, error) {
	s.migrateLegacyEvents(dataRoot)

	reg, err := s.ReadLegacyRegistry(dataRoot)
	if err != nil {
		return 0, err
	}
	if !reg.Configured || len(reg.Dots) == 0 {
		return 0, nil
	}
	migrated := 0
	for _, item := range reg.Dots {
		if _, exists, err := s.ReadDotRecord(dataRoot, item.ID); err != nil {
			return migrated, err
		} else if exists {
			continue
		}
		if err := s.WriteDotRecord(dataRoot, DotRecord{
			SchemaVersion: SchemaVersion,
			Dot:           item,
			UpdatedAt:     time.Now().UTC(),
		}); err != nil {
			return migrated, err
		}
		migrated++
	}
	return migrated, nil
}

func (s *Store) migrateLegacyEvents(dataRoot string) {
	target := EventsPath(dataRoot)
	if _, err := os.Stat(target); err == nil {
		return
	}
	data, err := os.ReadFile(LegacyEventsPath(dataRoot))
	if err != nil || len(data) == 0 {
		return
	}
	mu := s.lock(target)
	mu.Lock()
	defer mu.Unlock()
	if _, err := os.Stat(target); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return
	}
	_ = storeroot.WriteAtomic(target, data, 0o600)
}
