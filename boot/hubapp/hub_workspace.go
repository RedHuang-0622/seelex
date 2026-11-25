package hubapp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hubWorkspaceBinder 实现 apphub.SessionWorkspaceBinder：
// 复用 storeworkspace.NewRepoWithStore（与 reindex 同一数据根），
// 让 session.create 携带 workspace_id 时当场写进唯一持久绑定表（I3）。
type hubWorkspaceBinder struct {
	repo *storeworkspace.Repo
}

var _ apphub.SessionWorkspaceBinder = (*hubWorkspaceBinder)(nil)

func newHubWorkspaceBinder(storePath string) (*hubWorkspaceBinder, error) {
	if strings.TrimSpace(storePath) == "" {
		return nil, nil
	}
	repo, err := storeworkspace.NewRepoWithStore(filepath.Dir(storePath))
	if err != nil {
		return nil, fmt.Errorf("boot: 打开工作区绑定表失败: %w", err)
	}
	return &hubWorkspaceBinder{repo: repo}, nil
}

func (b *hubWorkspaceBinder) BindSessionWorkspace(_ context.Context, sessionID, workspaceID string) error {
	if b == nil || b.repo == nil {
		return errors.New("hub: workspace binder is not configured")
	}
	sid := strings.TrimSpace(sessionID)
	wid := strings.TrimSpace(workspaceID)
	if sid == "" {
		return errors.New("hub: session_id is required")
	}
	if err := b.repo.Refresh(); err != nil {
		return fmt.Errorf("refresh workspace repo: %w", err)
	}
	if wid == "" {
		return b.repo.BindSession(sid, "")
	}
	if _, ok := storeroot.ParseDotConversationProject(wid); !ok {
		if _, err := b.repo.Get(wid); err != nil {
			return fmt.Errorf("workspace %q not found: %w", wid, err)
		}
	}
	return b.repo.BindSession(sid, wid)
}

func (b *hubWorkspaceBinder) SessionWorkspace(_ context.Context, sessionID string) (string, bool) {
	if b == nil || b.repo == nil {
		return "", false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", false
	}
	_ = b.repo.Refresh()
	ws, ok := b.repo.SessionWorkspace(sid)
	if !ok {
		return "", false
	}
	return ws.ID, true
}
