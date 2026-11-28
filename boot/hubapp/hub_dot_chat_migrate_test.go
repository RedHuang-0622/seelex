package hubapp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hub_dot_chat_migrate_test.go —— v30 M1 对话迁移编排的判据（§0.8 / §2.4）：
//   - 旧 dots_message 分片树幂等复制到 chat_sessions/s-<id>/（原文件只读冻结）；
//   - 每个有对话的 Dot 登记默认直聊 ChatSession（SessionID = s-<id>，owner=该 Dot）；
//   - workspace 绑定改写 dot:<id> → chat:s-<id>（新写入走 chat: seam）；
//   - 重复启动零副作用（三重幂等各自独立成立）。

func seedLegacyDotConversation(t *testing.T, dataRoot, dotID string) {
	t.Helper()
	// 身份文件（生产上 Dot 必有；迁移遍历的是注册表）。
	if err := storedot.New().WriteDotRecord(dataRoot, storedot.DotRecord{
		SchemaVersion: storedot.SchemaVersion,
		Dot:           storedot.Dot{ID: dotID, Name: dotID, Status: storedot.StatusUnbound, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()},
	}); err != nil {
		t.Fatalf("写 dot.json: %v", err)
	}
	guide := filepath.Join(dataRoot, "dots", dotID, "dots_message", "metadata", "guide.json")
	if err := os.MkdirAll(filepath.Dir(guide), 0o700); err != nil {
		t.Fatalf("建旧对话树: %v", err)
	}
	if err := os.WriteFile(guide, []byte(`{"session_id":"`+storedot.LegacyChatSessionID(dotID)+`"}`), 0o600); err != nil {
		t.Fatalf("写旧 guide: %v", err)
	}
	messages := filepath.Join(dataRoot, "dots", dotID, "dots_message", "metadata", "message.json")
	if err := os.WriteFile(messages, []byte(`{"legacy":"旧对话正文事实"}`), 0o600); err != nil {
		t.Fatalf("写旧 message head: %v", err)
	}
}

func TestMigrateDotConversationsToChatSessionsIdempotent(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	seedLegacyDotConversation(t, dataRoot, "dot-1")
	seedLegacyDotConversation(t, dataRoot, "dot-2")

	// 旧绑定期形态：master 会话绑定在 dot:<id>。
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("开工作区索引: %v", err)
	}
	if err := workspaces.BindSession(storedot.LegacyChatSessionID("dot-1"), storeroot.DotConversationProject("dot-1")); err != nil {
		t.Fatalf("写旧绑定: %v", err)
	}

	report, err := MigrateDotConversationsToChatSessions(ctx, dataRoot)
	if err != nil {
		t.Fatalf("迁移: %v", err)
	}
	if report.MigratedShards != 2 || report.CreatedSessions != 2 || report.ReboundSessions != 1 {
		t.Fatalf("首迁移回执不符：%+v", report)
	}

	// 分片树落到新事实源；原 dots_message 只读保留。
	for _, dotID := range []string{"dot-1", "dot-2"} {
		target := storedot.MigratedChatSessionPath(dataRoot, dotID)
		data, err := os.ReadFile(filepath.Join(target, "metadata", "message.json"))
		if err != nil {
			t.Fatalf("新根缺 message head（%s）: %v", target, err)
		}
		if string(data) != `{"legacy":"旧对话正文事实"}` {
			t.Fatalf("迁移内容不符：%s", data)
		}
		legacy := storeroot.DotMessageRoot(filepath.Join(dataRoot, "sessions-json"), dotID)
		if _, err := os.Stat(filepath.Join(legacy, "metadata", "message.json")); err != nil {
			t.Fatalf("旧根必须只读保留（%s）: %v", legacy, err)
		}
	}

	// 默认直聊 ChatSession 行（owner=该 Dot）+ 所有权行由 Dream 链登记。
	chat := chatstore.New()
	row, found, err := chat.Get(dataRoot, storedot.LegacyChatSessionID("dot-1"))
	if err != nil || !found {
		t.Fatalf("默认直聊行缺失: %v found=%v", err, found)
	}
	if row.Kind != chatstore.KindDirect || row.OwnerDotID != "dot-1" {
		t.Fatalf("默认直聊行形状不符：%+v", row)
	}

	// 绑定已改写到 chat:（重开实例读盘上最新索引，避免旧实例的内存态）。
	fresh, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("重开工作区索引: %v", err)
	}
	bound, ok := fresh.SessionWorkspace(storedot.LegacyChatSessionID("dot-1"))
	if !ok || bound.ID != storeroot.ChatSessionProject(storedot.LegacyChatSessionID("dot-1")) {
		t.Fatalf("绑定应改写为 chat:s-<id>：%+v ok=%v", bound, ok)
	}

	// 重复启动零副作用。
	again, err := MigrateDotConversationsToChatSessions(ctx, dataRoot)
	if err != nil {
		t.Fatalf("重复迁移: %v", err)
	}
	if again.MigratedShards != 0 || again.CreatedSessions != 0 || again.ReboundSessions != 0 {
		t.Fatalf("重复迁移不幂等：%+v", again)
	}
}
