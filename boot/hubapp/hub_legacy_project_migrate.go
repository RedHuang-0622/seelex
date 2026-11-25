package hubapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hub_legacy_project_migrate.go —— M1 空项目（project-e3b0c44298fc1c14）存量数据
// 幂等归并器：把已绑定到真实项目的会话残留 `framework-events.json`（按 seq 去重合并）
// 与 `session-meta.json` 条目无损归并到目标 `project-<hash>/`。
//
// 纪律：严格不删用户数据；旧 `framework-events.json` 保留并写 `.migrated` 标记，
// `session-meta.json` 首次迁移前写 `.bak` 备份；重复执行幂等跳过。

// EmptyProjectMigrationReport 记录一次空项目存量归并的结果。
type EmptyProjectMigrationReport struct {
	MergedEventFiles    int
	MergedEventEntries  int
	MigratedSessionMeta int
}

type legacyEventsMigratedMark struct {
	TargetProjectID string    `json:"target_project_id"`
	SessionID       string    `json:"session_id"`
	MergedEntries   int       `json:"merged_entries"`
	MigratedAt      time.Time `json:"migrated_at"`
}

// MigrateLegacyEmptyProjectData 幂等归并 `sessions-json/project-<hash("")>` 中
// 已绑定到真实项目的会话 `framework-events.json` 与 `session-meta.json`。
func MigrateLegacyEmptyProjectData(ctx context.Context, dataRoot string) (EmptyProjectMigrationReport, error) {
	dataRoot = strings.TrimSpace(dataRoot)
	if dataRoot == "" {
		return EmptyProjectMigrationReport{}, nil
	}
	emptyProjectDir := filepath.Join(dataRoot, "sessions-json", "project-"+storeroot.Hash(""))
	if info, err := os.Stat(emptyProjectDir); err != nil || !info.IsDir() {
		return EmptyProjectMigrationReport{}, nil
	}

	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		return EmptyProjectMigrationReport{}, fmt.Errorf("打开工作区索引失败: %w", err)
	}
	bindings := workspaces.AllBindings()
	if len(bindings) == 0 {
		return EmptyProjectMigrationReport{}, nil
	}

	sessionIDs := make([]string, 0, len(bindings))
	for sessionID, projectID := range bindings {
		projectID = strings.TrimSpace(projectID)
		if strings.TrimSpace(sessionID) == "" || projectID == "" {
			continue
		}
		if _, isDot := storeroot.ParseDotConversationProject(projectID); isDot {
			continue
		}
		sessionIDs = append(sessionIDs, sessionID)
	}
	if len(sessionIDs) == 0 {
		return EmptyProjectMigrationReport{}, nil
	}
	sort.Strings(sessionIDs)

	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		return EmptyProjectMigrationReport{}, fmt.Errorf("打开会话存储以归并空项目残留失败: %w", err)
	}
	defer func() {
		_ = stores.Router.Close()
	}()

	metaStore := store.NewSessionMetaStore(stores.Router)
	emptyMetas, _ := metaStore.Meta("")
	metaBackedUp := false

	var report EmptyProjectMigrationReport
	for _, sessionID := range sessionIDs {
		projectID := strings.TrimSpace(bindings[sessionID])
		targetDir := filepath.Join(dataRoot, "sessions-json", "project-"+storeroot.Hash(projectID), "session-"+storeroot.Hash(sessionID))
		targetInfo, targetErr := os.Stat(targetDir)
		targetExists := targetErr == nil && targetInfo.IsDir()

		// 1. framework-events.json 按 seq 幂等合并（仅当目标会话目录已存在时）。
		if targetExists {
			legacyDir := filepath.Join(emptyProjectDir, "session-"+storeroot.Hash(sessionID))
			legacyFile := filepath.Join(legacyDir, "framework-events.json")
			markerFile := filepath.Join(legacyDir, "framework-events.json.migrated")
			if _, err := os.Stat(legacyFile); err == nil {
				if _, markErr := os.Stat(markerFile); os.IsNotExist(markErr) {
					mergedCount, err := mergeSessionFrameworkEvents(ctx, stores.Router, projectID, sessionID, targetDir, markerFile)
					if err != nil {
						return report, err
					}
					report.MergedEventFiles++
					report.MergedEventEntries += mergedCount
				}
			}
		}

		// 2. session-meta.json 归并（若空项目里有该会话条目）。
		if entry, ok := emptyMetas[sessionID]; ok && !entry.Empty() {
			if !metaBackedUp {
				backupLegacySessionMeta(emptyProjectDir)
				metaBackedUp = true
			}
			migrated, err := metaStore.MigrateSession("", projectID, sessionID)
			if err != nil {
				return report, err
			}
			if migrated {
				report.MigratedSessionMeta++
			}
		}
	}
	return report, nil
}

func mergeSessionFrameworkEvents(
	ctx context.Context,
	router *store.Router,
	projectID, sessionID, targetDir, markerFile string,
) (int, error) {
	legacyEntries, err := router.ReadFrameworkEventsWorkspace(ctx, "", sessionID)
	if err != nil {
		return 0, fmt.Errorf("读取空项目事件日志 (%s) 失败: %w", sessionID, err)
	}
	targetEntries, err := router.ReadFrameworkEventsWorkspace(ctx, projectID, sessionID)
	if err != nil {
		return 0, fmt.Errorf("读取目标项目事件日志 (%s/%s) 失败: %w", projectID, sessionID, err)
	}

	merged := make([]store.EventLogEntry, 0, len(legacyEntries)+len(targetEntries))
	seen := make(map[uint64]struct{}, len(legacyEntries)+len(targetEntries))
	for _, entry := range append(legacyEntries, targetEntries...) {
		if _, exists := seen[entry.Seq]; exists {
			continue
		}
		seen[entry.Seq] = struct{}{}
		merged = append(merged, entry)
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })

	var buf bytes.Buffer
	for _, entry := range merged {
		line, err := json.Marshal(entry)
		if err != nil {
			return 0, fmt.Errorf("序列化合并事件日志失败: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	targetFile := filepath.Join(targetDir, "framework-events.json")
	if err := storeroot.WriteAtomic(targetFile, buf.Bytes(), 0o600); err != nil {
		return 0, fmt.Errorf("写入合并事件日志 %s 失败: %w", targetFile, err)
	}

	markPayload, err := json.MarshalIndent(legacyEventsMigratedMark{
		TargetProjectID: projectID,
		SessionID:       sessionID,
		MergedEntries:   len(merged),
		MigratedAt:      time.Now().UTC(),
	}, "", "  ")
	if err != nil {
		return 0, err
	}
	markPayload = append(markPayload, '\n')
	if err := storeroot.WriteAtomic(markerFile, markPayload, 0o600); err != nil {
		return 0, fmt.Errorf("写入迁移标记 %s 失败: %w", markerFile, err)
	}
	return len(legacyEntries), nil
}

func backupLegacySessionMeta(emptyProjectDir string) {
	src := filepath.Join(emptyProjectDir, "session-meta.json")
	dst := filepath.Join(emptyProjectDir, "session-meta.json.bak")
	if _, err := os.Stat(dst); err == nil {
		return
	}
	payload, err := os.ReadFile(src)
	if err != nil {
		return
	}
	_ = storeroot.WriteAtomic(dst, payload, 0o600)
}

// RuntimeMigrationReport 记录一次旧瞬态目录（logs/、sessiond/inflight/）
// 幂等复制到 runtime/{logs,inflight}/ 的结果。
type RuntimeMigrationReport struct {
	CopiedLogs     int
	CopiedInflight int
}

// MigrateLegacyRuntimeDirs 无损复制旧 `<dataRoot>/logs/sessiond-launch-*.log` 与
// `<dataRoot>/sessiond/inflight/*.json` 到 `<dataRoot>/runtime/{logs,inflight}/`
// （目标已存在则跳过，旧文件保留不动）。
func MigrateLegacyRuntimeDirs(dataRoot string) (RuntimeMigrationReport, error) {
	dataRoot = strings.TrimSpace(dataRoot)
	if dataRoot == "" {
		return RuntimeMigrationReport{}, nil
	}
	var report RuntimeMigrationReport
	copiedLogs, err := copyMissingFiles(
		filepath.Join(dataRoot, "logs"),
		filepath.Join(dataRoot, "runtime", "logs"),
		func(name string) bool {
			return strings.HasPrefix(name, "sessiond-launch-") && strings.HasSuffix(name, ".log")
		},
	)
	if err != nil {
		return report, err
	}
	report.CopiedLogs = copiedLogs

	copiedInflight, err := copyMissingFiles(
		filepath.Join(dataRoot, "sessiond", "inflight"),
		filepath.Join(dataRoot, "runtime", "inflight"),
		func(name string) bool { return strings.HasSuffix(name, ".json") },
	)
	if err != nil {
		return report, err
	}
	report.CopiedInflight = copiedInflight
	return report, nil
}

func copyMissingFiles(srcDir, dstDir string, match func(string) bool) (int, error) {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	copied := 0
	for _, entry := range entries {
		if entry.IsDir() || !match(entry.Name()) {
			continue
		}
		dstPath := filepath.Join(dstDir, entry.Name())
		if _, err := os.Stat(dstPath); err == nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(srcDir, entry.Name()))
		if err != nil {
			return copied, err
		}
		if err := os.MkdirAll(dstDir, 0o700); err != nil {
			return copied, err
		}
		if err := storeroot.WriteAtomic(dstPath, data, 0o600); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}
