package sessiondapp

// sessiond_provenance.go —— 下级会话首次启动时把自己的溯源写进档案（B5 / E4）。
//
// 单写者纪律：溯源（guide 的 parents 与 launch）只由**下级进程自己**写；hub 与上级
// 进程都不写这一块。hub 按档案拉起下级时会带 `--parents`，本进程在装配完成、第一条
// 记录开跑之前把它落盘——这样 hub 重启后重建图索引时，即使上级的拓扑表还没同步，
// 边也已经有一侧在盘上。
//
// 幂等：整份覆盖同一份内容不改变事实；每次启动重写一遍也让"启动参数是权威来源"
// 这条纪律成立（档案里的一侧永远等于最近一次启动参数）。

import (
	"strings"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// writeLaunchProvenance 把启动参数里的溯源与启动信息写进本会话档案。
// 缺 store（内存装配 / 测试）或没有溯源时不写：不假装写过。
func (a *SessiondApp) writeLaunchProvenance() {
	parents := dto.NormalizeSessionParents(a.opts.Parents)
	if len(parents) == 0 {
		return
	}
	if a.assembly == nil || a.assembly.Store == nil || a.assembly.Store.Stores == nil ||
		a.assembly.Store.Stores.Layout == nil {
		return
	}
	projectID := sessionProjectID(a.assembly)
	if strings.TrimSpace(projectID) == "" {
		// 归属解析不出来时宁可不写：写到空项目里会让 hub 的图索引读出一份
		// "有溯源但找不到会话"的假事实。
		a.warnLine("[sessiond] 溯源未落盘：本会话的项目作用域解析为空（parents=" + strings.Join(parents, ",") + "）\n")
		return
	}
	sessionID := strings.TrimSpace(a.opts.SessionID)
	store := sessiontopology.New(a.assembly.Store.Stores.Layout, func(id string) (string, bool) {
		if strings.TrimSpace(id) != sessionID {
			return "", false
		}
		return projectID, true
	})
	provenance, ok := provenanceFromLaunch(parents, a.opts.Kind, a.wiring.RoleName,
		a.wiring.ToolsPolicy, a.opts.WorkspaceID, a.opts.Persistence)
	if !ok {
		return
	}
	if err := store.SetProvenanceIn(projectID, sessionID, provenance); err != nil {
		a.warnLine("[sessiond] 溯源落盘失败（session=" + sessionID + "）：" + err.Error() + "\n")
	}
}

// provenanceFromLaunch 把启动参数折成要落盘的溯源（纯函数，判据可测）。
// 空溯源返回 false：没有上级的会话不该写一块空 parents。
func provenanceFromLaunch(parents []string, kind, roleName, toolsPolicy, workspaceID, persistence string) (dto.SessionProvenance, bool) {
	normalized := dto.NormalizeSessionParents(parents)
	if len(normalized) == 0 {
		return dto.SessionProvenance{}, false
	}
	return dto.SessionProvenance{
		Parents: normalized,
		Launch: &dto.SessionLaunch{
			Kind:        strings.TrimSpace(kind),
			Profile:     strings.TrimSpace(roleName),
			ToolsPolicy: strings.TrimSpace(toolsPolicy),
			Workspace:   strings.TrimSpace(workspaceID),
			Persistence: dto.SubagentPersistence(strings.TrimSpace(persistence)),
		},
	}, true
}

// shouldWatchParent 决定本进程要不要盯父进程存活。
//
// 只有"旧派工路径"（父进程自己起子进程）才需要这道强杀兜底；hub 按档案拉起的下级
// （带 --parents）与父宿主没有进程从属关系，父被淘汰/重启时它必须继续跑（B5/D24），
// 盯父反而会把它误杀。角色表说不盯（顶层会话）时也一样不装。
func shouldWatchParent(role shared.RoleAssembly, parents []string) bool {
	return role.WatchesParentProcess && len(dto.NormalizeSessionParents(parents)) == 0
}
