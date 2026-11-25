package hubapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hub_dot_migrate.go —— T5 旧 Dot 注册表与旧 master 会话的一次性幂等导入
// （docs/arch/dots-storage-jurisdiction.md §4 T5 / D6）。
//
// 严格不删用户数据：旧 `dot/dots.json` 与旧 `sessions-json/...` 均保持只读不动；
// 只把消息事件导入 `dots/<dot_id>/dots_message/` 并在 `dots/<dot_id>/dot.json` 打上
// `legacy_import` 标记，重复启动幂等跳过。

// LegacyMigrationReport 是一次迁移扫描的回执。
type LegacyMigrationReport struct {
	ImportedRegistry int
	ImportedMasters  int
	ImportedEvents   int
}

// MigrateLegacyDots 一次性幂等导入旧 `dot/dots.json` 与旧 master 会话。
func MigrateLegacyDots(ctx context.Context, dataRoot string) (LegacyMigrationReport, error) {
	dataRoot = strings.TrimSpace(dataRoot)
	if dataRoot == "" {
		return LegacyMigrationReport{}, nil
	}
	dotStore := storedot.New()
	reg, err := dotStore.ReadLegacyRegistry(dataRoot)
	if err != nil {
		return LegacyMigrationReport{}, err
	}
	if !reg.Configured || len(reg.Dots) == 0 {
		return LegacyMigrationReport{}, nil
	}

	var report LegacyMigrationReport
	importedReg, err := dotStore.MigrateLegacyRegistry(dataRoot)
	if err != nil {
		return report, err
	}
	report.ImportedRegistry = importedReg

	var stores *store.Stores
	var workspaces *storeworkspace.Repo
	defer func() {
		if stores != nil {
			_ = stores.Router.Close()
		}
	}()

	for _, item := range reg.Dots {
		rec, exists, err := dotStore.ReadDotRecord(dataRoot, item.ID)
		if err != nil {
			return report, err
		}
		if !exists {
			rec = storedot.DotRecord{SchemaVersion: storedot.SchemaVersion, Dot: item}
		}
		// 已打过 legacy_import 标记 → 幂等跳过。
		if rec.LegacyImport != nil {
			continue
		}
		legacySessionID := strings.TrimSpace(item.MasterSessionID)
		targetSessionID := dto.DotConversationSessionID(item.ID)
		if legacySessionID == "" || legacySessionID == targetSessionID {
			continue
		}

		// 确定旧 master 会话所在的 projectID（先看 Dot.ProjectID，再查工作区绑定）。
		legacyProjectID := strings.TrimSpace(item.ProjectID)
		if legacyProjectID == "" {
			if workspaces == nil {
				if repo, openErr := storeworkspace.NewRepoWithStore(dataRoot); openErr == nil {
					workspaces = repo
				}
			}
			if workspaces != nil {
				if bound, ok := workspaces.SessionWorkspace(legacySessionID); ok {
					legacyProjectID = strings.TrimSpace(bound.ID)
				}
			}
		}
		if legacyProjectID == "" {
			continue
		}
		// 如果已经是指向 dot:<id> 虚拟工作区，则本身就在新布局下，无需导入。
		if _, isDotProj := storeroot.ParseDotConversationProject(legacyProjectID); isDotProj {
			continue
		}

		if stores == nil {
			stores, err = store.OpenStores(dataRoot)
			if err != nil {
				return report, fmt.Errorf("打开会话存储以导入旧 master 失败: %w", err)
			}
		}
		events, err := stores.Router.LoadEventTailWorkspace(legacyProjectID, legacySessionID, 16<<20, 100000)
		if err != nil {
			return report, fmt.Errorf("读取旧 master 会话 %s 失败: %w", legacySessionID, err)
		}

		targetProjectID := storeroot.DotConversationProject(item.ID)
		if len(events) > 0 {
			if err := store.NewCommitWriter(stores.Router).WriteMessages(ctx, targetProjectID, targetSessionID, events); err != nil {
				return report, fmt.Errorf("导入旧 master 会话 %s 到 dot %s 失败: %w", legacySessionID, item.ID, err)
			}
		}
		rec.LegacyImport = &storedot.LegacyImportMark{
			SourceSessionID: legacySessionID,
			SourceProjectID: legacyProjectID,
			ImportedAt:      time.Now().UTC(),
			ImportedEvents:  len(events),
		}
		rec.UpdatedAt = time.Now().UTC()
		if err := dotStore.WriteDotRecord(dataRoot, rec); err != nil {
			return report, err
		}
		report.ImportedMasters++
		report.ImportedEvents += len(events)
	}
	return report, nil
}
