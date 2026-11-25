package hubapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// TestLegacyMasterImportedOnce —— D6（docs/arch/dots-storage-jurisdiction.md §6）：
// 旧 dot/dots.json 与旧 master 会话（位于 sessions-json）在迁移时一次性导入到
// dots/<id>/dot.json + dots/<id>/dots_message/ 并打 legacy_import 标记；
// 重复运行完全幂等，且旧数据保持只读不删。
func TestLegacyMasterImportedOnce(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	dotID := "dot-legacy01"
	legacyProjectID := "proj-legacy-1"
	legacySessionID := "s-old-master-1"

	// 1. 构造旧注册表 dot/dots.json（指向旧 master 会话）。
	dotStore := storedot.New()
	legacyRegBytes, err := json.MarshalIndent(storedot.Registry{
		SchemaVersion: storedot.SchemaVersion,
		Dots: []storedot.Dot{{
			ID:              dotID,
			Name:            "atlas",
			PluginName:      "atlas",
			ProjectID:       legacyProjectID,
			MasterSessionID: legacySessionID,
			Status:          storedot.StatusBound,
			CreatedAt:       time.Now().UTC(),
			UpdatedAt:       time.Now().UTC(),
		}},
	}, "", "  ")
	if err != nil {
		t.Fatalf("marshal legacy registry: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(storedot.RegistryPath(dataRoot)), 0o700); err != nil {
		t.Fatalf("mkdir legacy dot dir: %v", err)
	}
	if err := os.WriteFile(storedot.RegistryPath(dataRoot), legacyRegBytes, 0o600); err != nil {
		t.Fatalf("write legacy registry: %v", err)
	}

	// 2. 构造旧 master 会话（落在 sessions-json/project-.../session-.../）。
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	if err := store.NewCommitWriter(stores.Router).WriteMessages(ctx, legacyProjectID, legacySessionID, []store.Event{
		{Seq: 1, MessageID: "m1", Role: "user", Kind: store.EventKindUserInput, Content: "旧对话第1条", CreatedAt: now},
		{Seq: 2, MessageID: "m2", Role: "assistant", Kind: store.EventKindLLM, Content: "旧回复第2条", CreatedAt: now},
	}); err != nil {
		_ = stores.Router.Close()
		t.Fatalf("WriteMessages(legacy): %v", err)
	}
	_ = stores.Router.Close()

	// 3. 第一次迁移：应导入注册表 + 2 条消息，并打 legacy_import 标记。
	first, err := MigrateLegacyDots(ctx, dataRoot)
	if err != nil {
		t.Fatalf("first MigrateLegacyDots: %v", err)
	}
	if first.ImportedRegistry != 1 || first.ImportedMasters != 1 || first.ImportedEvents != 2 {
		t.Fatalf("first report = %+v, want {1, 1, 2}", first)
	}

	// 验证 dots/<id>/dot.json 存在且带 legacy_import 标记。
	rec, ok, err := dotStore.ReadDotRecord(dataRoot, dotID)
	if err != nil || !ok || rec.LegacyImport == nil {
		t.Fatalf("ReadDotRecord = %+v ok=%v err=%v", rec, ok, err)
	}
	if rec.LegacyImport.SourceSessionID != legacySessionID || rec.LegacyImport.ImportedEvents != 2 {
		t.Fatalf("LegacyImport = %+v", rec.LegacyImport)
	}

	// 验证 dots/<id>/dots_message/ 已有导入的 2 条消息。
	guidePath := filepath.Join(dataRoot, "dots", dotID, "dots_message", "metadata", "guide.json")
	if _, err := os.Stat(guidePath); err != nil {
		t.Fatalf("dots_message guide missing: %v", err)
	}

	// 验证旧注册表与旧 master 会话保持完整只读（未删未改）。
	if _, err := os.Stat(storedot.RegistryPath(dataRoot)); err != nil {
		t.Fatalf("legacy dots.json must remain intact: %v", err)
	}

	// 4. 第二次迁移（重复启动）：必须完全幂等，导入数为 0，消息不重复。
	second, err := MigrateLegacyDots(ctx, dataRoot)
	if err != nil {
		t.Fatalf("second MigrateLegacyDots: %v", err)
	}
	if second.ImportedRegistry != 0 || second.ImportedMasters != 0 || second.ImportedEvents != 0 {
		t.Fatalf("second report = %+v, want all zeros (idempotent)", second)
	}

	stores2, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatalf("OpenStores(verify): %v", err)
	}
	defer func() { _ = stores2.Router.Close() }()
	rows, err := stores2.Router.LoadEventTailWorkspace(storeroot.DotConversationProject(dotID), dto.DotConversationSessionID(dotID), 1<<20, 100)
	if err != nil || len(rows) != 2 {
		t.Fatalf("dots_message rows = %d err=%v, want 2 (no duplicate import)", len(rows), err)
	}
}
