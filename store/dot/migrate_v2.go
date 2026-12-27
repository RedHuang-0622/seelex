package dot

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// migrate_v2.go —— v30 M1 的**旧对话无损迁移**（docs/arch/dots-v2-session-centric-im.md
// §0.8 / §2.4）：旧 `<数据根>/dots/<dot_id>/dots_message/` 首次启动幂等迁入
// `<数据根>/chat_sessions/s-<dot_id>/` 后冻结；**原文件只读保留**（不删不改），
// 迁移 = 逐文件复制，重复启动幂等跳过（目标已有 guide.json 即视为已迁移）。
//
// 为什么复制而不是移动：会话引擎按 layout seam 解析物理根，进程可能仍持旧根的
// 句柄；"冻结旧根 + 新根生效"只在重启后干净成立。旧根从此再无写者（宿主绑定
// 迁到 `chat:s-<id>` 保留项目），成为纯只读的历史副本。
//
// 跨域编排（建 ChatSession 索引行、改写 workspace 绑定）不在这里——领域包互不
// import，编排归 boot/hubapp/hub_dot_migrate.go（组合根）。

// MigrateConversationToChatSessions 把每个 Dot 的旧对话分片树幂等复制到
// chat_sessions/。返回发生迁移的 dot_id 列表（幂等跳过的不在列）。
func MigrateConversationToChatSessions(dataRoot string) ([]string, error) {
	dotsRoot := filepath.Join(dataRoot, storeroot.DotsDirName)
	entries, err := os.ReadDir(dotsRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	migrated := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == AuditDir {
			continue
		}
		dotID := entry.Name()
		source := filepath.Join(dotsRoot, dotID, storeroot.DotMessageDirName)
		if _, err := os.Stat(filepath.Join(source, "metadata", "guide.json")); err != nil {
			continue // 没有会话分片（从未聊过）= 无可迁移
		}
		target := MigratedChatSessionPath(dataRoot, dotID)
		if _, err := os.Stat(filepath.Join(target, "metadata", "guide.json")); err == nil {
			continue // 已迁移（幂等跳过）
		}
		if err := copyTree(source, target); err != nil {
			return migrated, fmt.Errorf("store/dot: 迁移 dot %q 对话失败: %w", dotID, err)
		}
		migrated = append(migrated, dotID)
	}
	return migrated, nil
}

// LegacyChatSessionID 是旧 Dot 对话迁移后的聊天会话 ID（`s-<dot_id>`，与
// DotConversationSessionID 同一确定性映射——历史引用零破坏）。
func LegacyChatSessionID(dotID string) string {
	return "s-" + strings.TrimSpace(dotID)
}

// MigratedChatSessionPath 返回旧对话迁移目标的物理根（数据根下的
// chat_sessions/s-<id>/）。迁移复制与编排侧的存在性检查共用这一份路径判据
// ——chat_sessions 永远以数据根为基（layout seam 以 sessions-json 根推导到
// 同一位置，两侧只许这一种换算）。
func MigratedChatSessionPath(dataRoot, dotID string) string {
	return filepath.Join(dataRoot, storeroot.ChatSessionsDirName, LegacyChatSessionID(dotID))
}

// copyTree 逐文件复制目录树（0600/0700；目标目录不存在则建）。
func copyTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0o600)
	})
}
