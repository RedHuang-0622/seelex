package hubapp

import (
	"fmt"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
)

// hub_roles.go —— hub 侧的派发期角色（Agent Profile）校验面。
//
// dot.dispatch.create 一次批量派发多个 Worker，每个 Worker 带 role_id（工种 = 子代理
// 角色）。语法检查 + 目录存在性 + 回退通用子代理的唯一判据在
// backend/tool/registry.ResolveSubagentRole；本文件只负责把「数据根旁的 Agent Profile
// 目录」接成它需要的 resolve 函数——与 hub 拉起下级（boot/hubapp/hub_launch.go 的
// writeChildSpec）读的是同一份目录。
//
// 目录按调用打开、不缓存：agent_* 工具写进 <数据根>/agents 的新角色下一次派发即可见。

type hubRoleResolver struct {
	dataRoot string
}

func newHubRoleResolver(dataRoot string) *hubRoleResolver {
	return &hubRoleResolver{dataRoot: strings.TrimSpace(dataRoot)}
}

// ResolveSubagentRole 是 hubsrv.Options.ResolveSubagentRole 的实现：返回实际生效的
// 角色（未知/非法回退 general-purpose）与一句违规说明（空 = 角色合法）。
func (r *hubRoleResolver) ResolveSubagentRole(roleID string) (string, string) {
	userDir := ""
	if r != nil && r.dataRoot != "" {
		userDir = filepath.Join(r.dataRoot, "agents")
	}
	return toolreg.ResolveSubagentRole(roleID, func(id string) error {
		profiles, err := agentprofile.NewRegistry(agentprofile.ResolveBuiltinDir(), userDir, "")
		if err != nil {
			return fmt.Errorf("打开 Agent Profile 目录失败: %w", err)
		}
		_, resolveErr := profiles.ResolveForDispatch(id)
		return resolveErr
	})
}

// hubWorkerPluginCatalog 是 apphub.WorkerPluginCatalog 的生产实现：已安装插件目录
// 的唯一解析入口复用 lookupInstalledPlugin（与 master spec / Dot 身份包存在性校验
// 同一份加载实现）。名字按 loader 的确定性排序返回；不缓存（派发期按需读取）。
type hubWorkerPluginCatalog struct {
	pluginsDir string
}

var _ apphub.WorkerPluginCatalog = (*hubWorkerPluginCatalog)(nil)

func newHubWorkerPluginCatalog(pluginsDir string) *hubWorkerPluginCatalog {
	return &hubWorkerPluginCatalog{pluginsDir: strings.TrimSpace(pluginsDir)}
}

// InstalledWorkerPlugins 返回当前已安装插件名（空名不参与校验）。
func (c *hubWorkerPluginCatalog) InstalledWorkerPlugins() ([]string, error) {
	if c == nil {
		return []string{}, nil
	}
	_, names, _, err := lookupInstalledPlugin(c.pluginsDir, "")
	if err != nil {
		return nil, err
	}
	return names, nil
}
