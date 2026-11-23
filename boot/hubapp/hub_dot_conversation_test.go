package hubapp

// hub_dot_conversation_test.go —— D1：Dot 的对话不挂在任何项目的 sessions-json 下，
// 而是 `dots/<dot_id>/dots_message/`（docs/arch/dots-storage-jurisdiction.md §6）。
// 链路：registry.BindMaster（写工作区会话绑定到 dot:<id>）→ 宿主按绑定解析出项目键
// → 会话引擎写入 → 物理落点。

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

func TestDotConversationIsNotUnderSessionsJSON(t *testing.T) {
	dataRoot := t.TempDir()
	registry := newHubDotRegistry(dataRoot, 0)
	ctx := context.Background()
	view, err := registry.Create(ctx, dto.DotSpec{Name: "atlas"}, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionID := dto.DotConversationSessionID(view.ID)
	if _, err := registry.BindMaster(ctx, view.ID, sessionID); err != nil {
		t.Fatalf("BindMaster: %v", err)
	}

	// 宿主侧：按会话的工作区绑定解析项目键（与 sessiondapp.sessionKeyFor 同口径）。
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	bound, ok := workspaces.SessionWorkspace(sessionID)
	if !ok || bound.ID == "" {
		t.Fatal("BindMaster 必须把 Dot 对话会话绑定到 dot:<id>（绕过真实工作区）")
	}

	stores, err := store.OpenStores(dataRoot) // 落点口径：<数据根>/sessions-json
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Router.Close() })
	err = store.NewCommitWriter(stores.Router).WriteMessages(ctx, bound.ID, sessionID, []store.Event{
		{Seq: 1, MessageID: "u1", Role: "user", Kind: store.EventKindUserInput, Content: "hi", CreatedAt: time.Now()},
	})
	if err != nil {
		t.Fatalf("WriteMessages: %v", err)
	}

	guide := filepath.Join(dataRoot, "dots", view.ID, "dots_message", "metadata", "guide.json")
	if _, err := os.Stat(guide); err != nil {
		t.Fatalf("Dot 对话必须在 dots/<id>/dots_message：%v", err)
	}
	_ = filepath.WalkDir(filepath.Join(dataRoot, "sessions-json"), func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && entry.Name() == "guide.json" {
			t.Fatalf("sessions-json 下不得出现 Dot 对话：%s", path)
		}
		return nil
	})
}

func TestDotConversationSessionIDIsStableAcrossRestart(t *testing.T) {
	if a, b := dto.DotConversationSessionID("dot-1"), dto.DotConversationSessionID("dot-1"); a != b || a == dto.DotConversationSessionID("dot-2") {
		t.Fatal("Dot 对话会话 ID 必须是 Dot ID 的确定性函数")
	}
}
