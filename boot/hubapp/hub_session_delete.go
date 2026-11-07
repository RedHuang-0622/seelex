package hubapp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hubSessionDataDeleter 是 `session.delete` 的 hub 侧持久数据删除端（B-删除
// 改设计）：删除休眠会话**不唤醒 sessiond**——为一个删除拉起整个宿主进程
// 是凭空的性能热点。hub 直接按 project 作用域删掉会话目录，与子会话回收
// （hubReclaimSessionStore → Router.DeleteWorkspace）同一套机器。
type hubSessionDataDeleter struct {
	router     hubReclaimSessionStore
	workspaces *storeworkspace.Repo
}

var _ interface {
	DeleteSessionData(ctx context.Context, sessionID string) error
} = (*hubSessionDataDeleter)(nil)

func newHubSessionDataDeleter(router hubReclaimSessionStore, storePath string) (*hubSessionDataDeleter, error) {
	if router == nil {
		return nil, nil
	}
	workspaces, err := storeworkspace.NewRepoWithStore(filepath.Dir(storePath))
	if err != nil {
		return nil, fmt.Errorf("hub: open workspace bindings for session delete: %w", err)
	}
	return &hubSessionDataDeleter{router: router, workspaces: workspaces}, nil
}

// DeleteSessionData 按 workspace 绑定解析 project 作用域并删掉会话目录。
// 绑定缺失回 ErrSessionNotFound 语义（找不到作用域 = 找不到会话数据）。
func (d *hubSessionDataDeleter) DeleteSessionData(ctx context.Context, sessionID string) error {
	if d == nil || d.router == nil {
		return fmt.Errorf("hub: session data deleter is not assembled")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("hub: session delete requires a session id")
	}
	if err := d.workspaces.Refresh(); err != nil {
		return fmt.Errorf("hub: refresh workspace bindings: %w", err)
	}
	binding, ok := d.workspaces.SessionWorkspace(sessionID)
	if !ok || strings.TrimSpace(binding.ID) == "" {
		return fmt.Errorf("hub: 会话 %q 没有项目绑定（数据根里找不到它）", sessionID)
	}
	return d.router.DeleteWorkspace(binding.ID, sessionID)
}
