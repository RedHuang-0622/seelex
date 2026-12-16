package hub

import "github.com/RedHuang-0622/seelex/contract/dto"

// session.go —— 会话生命周期的**线上形状**（`session.create/resume/evict/pin/unpin`）。
//
// 这些形状原本散在板侧的 `application/hub/server/{methods,lru_rpc}.go` 里，只有板
// 自己知道；W4/M2 把驱动面接上之后，同一份 JSON 有了第二个读者（`driver/hubclient`），
// 于是按 §5.2-2（边界唯一性）把它们搬到这里：**线上一份形状，板与驱动都解它**。
// 搬的时候一个字节没改（json tag 逐字保留），所以协议版本不动（C3：只增方法不改形状）。

// SessionCreateParams 是 `session.create` 的参数。
//
// SessionID 缺省时由板子生成；Title 只是索引里的展示名；State 缺省 = dormant
// （新建的会话不该一上来就占一份驻留）；WorkspaceID 非空时建档当场写归属（I3）。
//
// Child（v34，可选）出现即表示「作为调用方的下级建档」：调用方带它来，板子就建一条下级
// 会话行，并按档案拉起。**上级是谁不从参数取**——v33 的 `parent_session_id` 是调用方自报
// 的（已删），自报的东西校验不了真假；上级一律由板子从连接身份取（宿主连接 / 派工账本）。
type SessionCreateParams struct {
	SessionID   string             `json:"session_id,omitempty"`
	Title       string             `json:"title,omitempty"`
	State       string             `json:"state,omitempty"`
	WorkspaceID string             `json:"workspace_id,omitempty"`
	Child       *ChildLaunchParams `json:"child,omitempty"`
}

// ChildLaunchParams 是下级会话的**建档段**（v34；`SessionCreateParams.Child`）。
//
// 每一格都是档案读数，不是行为开关；出现与否由 `SessionCreateParams.Child` 是否为 nil 表达，
// 所以整段字段都可省略。类型沿用仓库里同类字段的既有取法，不另造词表：
//   - Kind：`SubsessionKinds` 词表（subagent / teammate）；
//   - Persistence：`dto.SubagentPersistence`（ephemeral / bound）；
//   - ToolsPolicy：与 `dto.RoleSpec.ToolsPolicy` 同一格的沙箱档；
//   - Workspace：工作区 ID（与 `DotDispatchWorkerSpec.TargetWorkspaceID` 同义）。
//
// 嵌套闸门（下级不许再有下属）与每父配额是板子建档时的判据，不在形状里；板子按本段
// 建档的实现在后续里程碑进入，本步只落形状。
type ChildLaunchParams struct {
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	Profile     string `json:"profile,omitempty"`
	ToolsPolicy string `json:"tools_policy,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	// ParentCap 是**父会话对子代理的权限上限** = 父会话的权限档（四模式 id；解码与
	// 预设展开只在 backend/tool/registry；空 = 不设上限：父是主会话 / Dot master 或
	// 旧调用方）。板子建档时原样搬进档案的 `launch.parent_cap` 格，拉起下级时再原样
	// 带给装配面——本层不解读它。
	ParentCap   string                  `json:"parent_cap,omitempty"`
	Persistence dto.SubagentPersistence `json:"persistence,omitempty"`
	MilestoneID string                  `json:"milestone_id,omitempty"`
}

// SessionCreateResult 是 `session.create` 的回执：**索引里的那一行**（不是驱动
// 自己拼的）+ 是否真的新建（false = 同 ID 已存在时板子的行为，见 handler 注释）
// + 建档时落下的工作区归属（WorkspaceID）。
type SessionCreateResult struct {
	Session     SessionEntry `json:"session"`
	Created     bool         `json:"created"`
	WorkspaceID string       `json:"workspace_id,omitempty"`
}

// SessionRefParams 是只带一个会话 ID 的参数形状（evict / resume）。
type SessionRefParams struct {
	SessionID string `json:"session_id"`
}

// SessionEvictResult 是 `session.evict` 的回执：淘汰后板子看到的该会话状态。
type SessionEvictResult struct {
	Evicted bool   `json:"evicted"`
	Epoch   uint64 `json:"epoch"`
	State   string `json:"state"`
}

// SessionPinParams 是 `session.pin/unpin` 的参数。Reason 只进板日志/原因词表，
// 不参与判据（判据是"人钉的"这件事本身）。
type SessionPinParams struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason,omitempty"`
}

// SessionPinResult 是 pin / unpin 的回执（把结果行交回去，驱动不必再问一次）。
type SessionPinResult struct {
	Session SessionEntry `json:"session"`
	Pinned  bool         `json:"pinned"`
}

// SessionResumeResult 是 `session.resume` 的回执：唤醒后的会话、分配到的写权
// （UPID/epoch）与状态。
type SessionResumeResult struct {
	SessionID string `json:"session_id"`
	UPID      UPID   `json:"upid"`
	State     string `json:"state"`
	Epoch     uint64 `json:"epoch"`
}
