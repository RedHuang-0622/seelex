package hub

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
// ParentSessionID 是**所属对象**（v33 新增，可选）：非空时板子校验父会话存在、
// 按每父配额放行，并把关系写进索引行的 `parent_session_id`。这是「开子 agent」的
// 唯一表达——不新增 spawn 方法。
type SessionCreateParams struct {
	SessionID       string `json:"session_id,omitempty"`
	Title           string `json:"title,omitempty"`
	State           string `json:"state,omitempty"`
	WorkspaceID     string `json:"workspace_id,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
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
