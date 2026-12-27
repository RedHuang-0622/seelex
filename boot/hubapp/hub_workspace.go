package hubapp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/host/workspaceadapter"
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
		var unwired *hubWorkspaceBinder // 未指定 storePath 时不装配工作区绑定器
		return unwired, nil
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

// WorkspaceCatalog 是板自己回答 `workspace.read(op=catalog)` 的读面（可选端口
// `workspaceCatalogSource`，见 application/hub/server/account_read_rpc.go）。
//
// 为什么在板侧答：catalog 是**持久事实**（`workspace_index.json` 的项目清单 +
// 会话→工作区绑定表），不是会话宿主的运行态；走宿主就要过 invokeOwner→Wake，
// 冷启动首帧会凭空拉起一个空闲 sessiond（P0-3，gui/README.md）。
//
// 两条纪律：
//   - 投影走 internal/host/workspaceadapter 的 Port.List()——与宿主侧
//     `workspace.Projection()` 是同一份 store→protocol 转换（显示名回退、口令只
//     以 GitPasswordSet 出现），这里不写第二套；
//   - 投影前先 Refresh：绑定表是跨进程共享文件，会话进程可能刚写过（"绑定即绑定"），
//     不刷会把刚绑好的会话读成「未关联会话」。
func (b *hubWorkspaceBinder) WorkspaceCatalog() ([]protocol.WorkspaceInfo, map[string]string, error) {
	if b == nil || b.repo == nil {
		return nil, nil, errors.New("hub: workspace catalog source is not configured")
	}
	if err := b.repo.Refresh(); err != nil {
		return nil, nil, fmt.Errorf("refresh workspace repo: %w", err)
	}
	workspaces := workspaceadapter.Port{Repo: b.repo}.List()
	return workspaces, b.repo.AllBindings(), nil
}
