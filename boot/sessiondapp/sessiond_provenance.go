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
	// projectID == "" 是未绑定项目的合法作用域（store/layout 固定哈希到
	// project-e3b0c44298fc1c14，Reindex 扫描全部 project-* 目录）。
	projectID := strings.TrimSpace(sessionProjectID(a.assembly))
	sessionID := strings.TrimSpace(a.opts.SessionID)
	store := sessiontopology.New(a.assembly.Store.Stores.Layout, func(id string) (string, bool) {
		if strings.TrimSpace(id) != sessionID {
			return "", false
		}
		return projectID, true
	})
	provenance, ok := provenanceFromLaunch(parents, a.opts.Kind, a.wiring.RoleName,
		a.wiring.ToolsPolicy, a.opts.WorkspaceID, a.opts.Persistence, a.wiring.ParentCap)
	if !ok {
		return
	}
	if err := store.SetProvenanceIn(projectID, sessionID, provenance); err != nil {
		a.warnLine("[sessiond] 溯源落盘失败（session=" + sessionID + "）：" + err.Error() + "\n")
	}
}

// provenanceFromLaunch 把启动参数折成要落盘的溯源（纯函数，判据可测）。
// 空溯源返回 false：没有上级的会话不该写一块空 parents。
//
// profileID 必须是 **Agent Profile id**（如 `backend-coding`），不是显示名。它取自
// 本进程的装配面（wiring.RoleName），来源链只有一条：hub 的 writeChildSpec 把
// resolved.ID 写进 spec（boot/hubapp/hub_launch.go）→ 本进程读 spec 得 RoleName。
// 显示名只在前端按 id 查表渲染，档案/线缆里不出现（用户裁决 2026-12）。
//
// parentCap 是**父会话的权限档**（父子封顶的上限，四模式 id；空 = 不设上限）。它必须
// 跟着落盘：hub 拉起下级时读的就是档案里的 `launch`（lru.go 的
// `ChildLaunch = Graph.LaunchOf`），而本函数是这份 `launch` 在盘上的唯一写者——漏了
// 它，hub 重启 reindex 之后 `Graph.LaunchOf` 拿不到上限，父子封顶静默失效（fail-open
// 回"不设上限"）。
func provenanceFromLaunch(parents []string, kind, profileID, toolsPolicy, workspaceID, persistence, parentCap string) (dto.SessionProvenance, bool) {
	normalized := dto.NormalizeSessionParents(parents)
	if len(normalized) == 0 {
		return dto.SessionProvenance{}, false
	}
	return dto.SessionProvenance{
		Parents: normalized,
		Launch: &dto.SessionLaunch{
			Kind:        strings.TrimSpace(kind),
			Profile:     strings.TrimSpace(profileID),
			ToolsPolicy: strings.TrimSpace(toolsPolicy),
			Workspace:   strings.TrimSpace(workspaceID),
			ParentCap:   strings.TrimSpace(parentCap),
			Persistence: dto.SubagentPersistence(strings.TrimSpace(persistence)),
		},
	}, true
}
