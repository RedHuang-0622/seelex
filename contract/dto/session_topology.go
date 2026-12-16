package dto

import (
	"errors"
	"sort"
	"strings"
	"time"
)

// session_topology.go —— 会话指针图的稳定跨层值（docs/arch/session-lineage.md）。
//
// 上级会话与下级会话组成一张双向无环图，两侧各自落盘：
//   - 溯源：下级会话档案（guide）里的 `parents` 与 `launch`；
//   - 拓扑表：上级会话目录里的模块头 `session_topology`，一行一条指针加一份里程碑清单。
//
// 这里的类型是两侧读数在 **hub 端口**上的形状：hub 只读两侧落盘数据建内存图索引，
// 不认识存储布局。指针记录本体、状态词表与判定链在 `store/pointer`（指针核）；
// 本文件不复制词表，只携带读数。

// SessionLaunch 是下级会话档案里的启动信息：hub 按档案拉起下级时所需的读数。
//
// 字段与 `hub.ChildLaunchParams` 的档案格对齐（kind / profile / tools_policy /
// workspace / persistence / parent_cap）；建档段里的标题与里程碑不是启动信息，
// 不在这里。全部可省略：旧档案没有这一块，读入不受影响。
type SessionLaunch struct {
	Kind        string `json:"kind,omitempty"`
	Profile     string `json:"profile,omitempty"`
	ToolsPolicy string `json:"tools_policy,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	// ParentCap 是**父会话对子代理的权限上限** = 父会话的**权限档**（四模式 id：
	// confirm / auto_high / plan / full；空 = 不设上限。解码与预设展开在
	// backend/tool/registry 的 parentCapFromString / applyParentCap）。本层只搬运、
	// 不解读。
	ParentCap   string              `json:"parent_cap,omitempty"`
	Persistence SubagentPersistence `json:"persistence,omitempty"`
}

// SessionMilestone 是上级会话拓扑表里的一条里程碑（标题、依赖、状态）。
//
// 它取代 teamwork 计划里的里程碑：计划里程碑是可选项，下级可以不带里程碑直接
// 派发。状态词表随里程碑闸门一并定稿，本类型此刻不另立词表。
type SessionMilestone struct {
	ID        string   `json:"id"`
	Title     string   `json:"title,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Status    string   `json:"status,omitempty"`
}

// SessionPointerEdge 是图索引里的一条边：上级（ParentID）→ 下级（ChildID）。
//
// 它是上级拓扑表里一行指针在端口上的读数，不是指针记录的第二份声明：
// 指针 ID 用于关机时回写该行，MilestoneID 记这条边属于哪个里程碑。
// Active 由存储侧按指针核的状态词表判定（`active` 即在册），hub 不比对状态字符串。
type SessionPointerEdge struct {
	PointerID   string `json:"pointer_id,omitempty"`
	ParentID    string `json:"parent_id"`
	ChildID     string `json:"child_id"`
	MilestoneID string `json:"milestone_id,omitempty"`
	Active      bool   `json:"active"`
}

// SessionTopologyView 是一个上级会话的拓扑表读数（全部指针行，含已结束的）。
type SessionTopologyView struct {
	Edges []SessionPointerEdge `json:"edges,omitempty"`
}

// SessionProvenance 是一个下级会话的溯源读数：我的上级是谁、按什么启动信息拉起。
type SessionProvenance struct {
	// Parents 是上级会话 ID（去重、升序）；顶层会话为空。
	Parents []string       `json:"parents,omitempty"`
	Launch  *SessionLaunch `json:"launch,omitempty"`
}

// NormalizeSessionParents 去首尾空白、去空、去重并升序。溯源两侧与图索引共用这一份。
func NormalizeSessionParents(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		id := strings.TrimSpace(item)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// SessionTopologyChange 是对上级拓扑表的一次整批变更。本阶段只有一种变更：
// 关闭上级时把它到下属的指针行置 `end`（此时该上级的宿主已停，hub 是唯一写者）。
// 上级进程追加指针行与里程碑的写入不经过这个端口（它直接写自己的会话目录）。
type SessionTopologyChange struct {
	EndPointerIDs []string  `json:"end_pointer_ids,omitempty"`
	At            time.Time `json:"at,omitempty"`
}

// ErrSessionDirectoryNotFound 表示会话目录在盘上不存在（没有档案）。图遍历据此
// 区分「没有东西可关」与「存储故障」：前者跳过，后者中止。
var ErrSessionDirectoryNotFound = errors.New("session storage: session directory not found")
