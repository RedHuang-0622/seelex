package hubapp

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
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

// MigrateDotConversationsToChatSessions 是 v30 M1 的对话迁移编排
// （docs/arch/dots-v2-session-centric-im.md §0.8 / §2.4）：
//
//  1. 旧 `dots/<id>/dots_message/` 分片树幂等复制到 `chat_sessions/s-<id>/`
//     （store/dot 的纯复制件；原文件只读保留，迁移后冻结）；
//  2. 每个有对话的 Dot 登记一条**默认直聊 ChatSession**（SessionID = s-<id>，
//     Kind=direct，Owner=该 Dot；幂等：已有索引行跳过）；
//  3. workspace 绑定改写：`dot:<id>` → `chat:s-<id>`——新写入从此走 chat: seam
//     落 chat_sessions/，旧 `dot:` 前缀只剩兼容读（layout 对它的映射不再有写者）。
//
// 幂等性由三个独立判据各自保证（分片目标已存在 / 索引行已存在 / 绑定已是 chat:），
// 重复启动零副作用。
func MigrateDotConversationsToChatSessions(ctx context.Context, dataRoot string) (ChatMigrationReport, error) {
	report := ChatMigrationReport{}
	dotStore := storedot.New()
	migrated, err := storedot.MigrateConversationToChatSessions(dataRoot)
	if err != nil {
		return report, err
	}
	report.MigratedShards = len(migrated)

	chat := chatstore.New()
	registry, err := dotStore.Read(dataRoot)
	if err != nil {
		return report, err
	}
	migratedSessions := make([]chatstore.Session, 0, len(registry.Dots))
	for _, item := range registry.Dots {
		sessionID := storedot.LegacyChatSessionID(item.ID)
		session, found, getErr := chat.Get(dataRoot, sessionID)
		if getErr != nil {
			return report, getErr
		}
		if !found {
			// 只有真的存在对话分片的 Dot 才需要默认直聊行（没聊过的 Dot 等 first use）。
			if _, err := os.Stat(storedot.MigratedChatSessionPath(dataRoot, item.ID)); err != nil {
				continue
			}
			session, err = chat.Create(dataRoot, chatstore.CreateInput{
				SessionID:  sessionID,
				Kind:       chatstore.KindDirect,
				Title:      item.Name,
				OwnerDotID: item.ID,
			})
			if err != nil {
				return report, fmt.Errorf("登记 dot %s 的默认直聊会话失败: %w", item.ID, err)
			}
			report.CreatedSessions++
		}
		migratedSessions = append(migratedSessions, session)
	}

	// workspace 绑定改写：dot:<id> → chat:s-<id>（幂等：已是 chat: 的跳过）。
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		return report, fmt.Errorf("打开工作区索引以改写 Dot 绑定失败: %w", err)
	}
	for sessionID, workspaceID := range workspaces.AllBindings() {
		dotID, ok := storeroot.ParseDotConversationProject(workspaceID)
		if !ok {
			continue
		}
		target := storeroot.ChatSessionProject(storedot.LegacyChatSessionID(dotID))
		if workspaceID == target {
			continue
		}
		if err := workspaces.BindSession(sessionID, target); err != nil {
			return report, fmt.Errorf("改写会话 %s 的 Dot 绑定失败: %w", sessionID, err)
		}
		report.ReboundSessions++
	}
	// 绑定改写计数完成后，统一同步所有迁移会话的 chat:<id> 绑定与所有权行（幂等）。
	for _, session := range migratedSessions {
		if err := syncChatSessionBindingsAndOwnership(ctx, dataRoot, nil, dotStore, session, nil, false); err != nil {
			return report, fmt.Errorf("同步迁移会话 %s 所有权失败: %w", session.SessionID, err)
		}
	}
	return report, nil
}

// ChatMigrationReport 是 v2 对话迁移的回执（启动日志读数）。
type ChatMigrationReport struct {
	MigratedShards  int
	CreatedSessions int
	ReboundSessions int
}
