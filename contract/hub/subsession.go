package hub

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 本文件是 subsession 三条线（读面 / 写探针 / 结果返回）的**线上形状**，
// 逐字落地 docs/2026-11-09-subsession-dataflow/README.md §3.1 与 §4.1。
//
// 三条取向先写在前面，实现阶段不要各写一遍（原文依据都在这份 docs 里）：
//
//  1. **身份字段全部可选**：新字段缺席一律按"事实在、投影不全"处理，
//     不报参数错（§3.2 的向后兼容论证：老宿主只发 sub_id，新板子照旧计数）。
//     因此 `SubsessionIdentity{}` 零值是**合法**形状，`Validate()` 不得拒它。
//  2. **两个字符串只差一个字母，方向相反**：`host.subsession.spawn`（板 → 宿主命令）
//     与既有的 `host.subsession.spawned`（宿主 → 板事实）不是同一件事的两个名字，
//     §4.3.4 把这一格点名为"最容易写错的地方"。判据在 hub_test.go
//     TestSubsessionSpawnCommandDistinctFromSpawned。
//  3. **hub 不解释 progress 的载荷**（§6 第 5 条"hub 是网关不是引擎"）：
//     这里只留 RawMessage，原样重放；解释权在读写两端。
//
// 依赖方向：本文件只依赖标准库与同层的 `contract/dto`（可见状态 / 回合状态两格词表，
// board 读数直接引用，不另写一份）。子进程种类词表（kind）刻意在此**再声明一次**，
// 而不是 import `backend/workunit`——契约不得反向依赖实现包。

// subsession 形状校验判据（Go 侧 sentinel，不属于线上 13 个协议错误码）。
var (
	ErrMissingSubID            = errors.New("hub: missing sub_id")
	ErrSubsessionPIDNegative   = errors.New("hub: subsession pid must not be negative")
	ErrUnknownSubsessionKind   = errors.New("hub: unknown subsession kind")
	ErrUnknownSubsessionState  = errors.New("hub: unknown subsession state")
	ErrBlankSubsessionField    = errors.New("hub: subsession field is blank")
	ErrInvalidProgressSeq      = errors.New("hub: subsession progress seq must be positive")
	ErrMissingWorkItemID       = errors.New("hub: missing work_item_id")
	ErrMissingSubSessionID     = errors.New("hub: missing sub_session_id")
	ErrMissingSpawnSpec        = errors.New("hub: missing subsession spec")
	ErrSubsessionSpecTooLarge  = errors.New("hub: subsession spec exceeds 256KiB")
	ErrInvalidSpawnDeadlineMS  = errors.New("hub: subsession deadline_ms must not be negative")
	ErrMissingSubsessionListID = errors.New("hub: missing subagent_list session_id")
)

// MaxSubsessionSpecBytes 是 `host.subsession.spawn` 内联 spec 的上限（§4.1 jsonc 注释：≤256KiB）。
//
// 上限必须落在契约里：父侧要落临时文件、子侧读完即删（§5.5），
// 没有上限就无法给"这条命令会不会把管子塞满"一个数。
const MaxSubsessionSpecBytes = 256 * 1024

// 子进程种类词表（与 `backend/workunit.Kind` 同词，§3.1 / §2.2）。
const (
	SubsessionKindSubagent = "subagent"
	SubsessionKindTeammate = "teammate"
)

// SubsessionKinds 返回全部合法子进程种类。
func SubsessionKinds() []string {
	return []string{SubsessionKindSubagent, SubsessionKindTeammate}
}

// IsKnownSubsessionKind 判断 kind 是否在词表内（空串另行放行：老宿主不带 = 未知，不是错）。
func IsKnownSubsessionKind(kind string) bool {
	for _, known := range SubsessionKinds() {
		if kind == known {
			return true
		}
	}
	return false
}

// 子会话运行态词表（§2.2：沿用 `store/workunit` 的 queued/running/done/failed，**不新增词**）。
const (
	SubsessionStateQueued  = "queued"
	SubsessionStateRunning = "running"
	SubsessionStateDone    = "done"
	SubsessionStateFailed  = "failed"
)

// SubsessionStates 返回全部合法运行态。
func SubsessionStates() []string {
	return []string{
		SubsessionStateQueued,
		SubsessionStateRunning,
		SubsessionStateDone,
		SubsessionStateFailed,
	}
}

// IsKnownSubsessionState 判断 state 是否在词表内（空串 = 尚未上报，不是错）。
func IsKnownSubsessionState(state string) bool {
	for _, known := range SubsessionStates() {
		if state == known {
			return true
		}
	}
	return false
}

// SubsessionIdentity 是子进程身份那一段（§3.1）。
//
// **全部可选**：老宿主只发 `sub_id`，新字段缺席时这里就是零值，`Validate()` 必须放行。
// 它同时是 `host.subsession.spawned`（宿主→板事实）与索引投影里的一格：
// 一份形状两处共用，是为了不再出现"两端各写一遍自由 map"这种漂移源（§3.1 末段）。
type SubsessionIdentity struct {
	SubID      string `json:"sub_id,omitempty"`       // 稳定标识（已有），去重与移除都按它
	PID        int    `json:"pid,omitempty"`          // 子进程 pid；0 = 未上报
	Epoch      uint64 `json:"epoch,omitempty"`        // 与宿主 epoch 同源，挡旧连接复活
	Role       string `json:"role,omitempty"`         // subagent 的 **Agent Profile id**（如 backend-coding；sessiond 的 role-name 也从这里来。显示名不由后端写，前端按 id 翻译）
	Kind       string `json:"kind,omitempty"`         // SubsessionKinds 词表
	ParentUPID string `json:"parent_upid,omitempty"`  // 父宿主完整 UPID（子 register 时同一事实）
	WorkItemID string `json:"work_item_id,omitempty"` // 这件活是谁
}

// IsZero 判断身份是否整段缺席（hub 见它为空只跳过"登记子进程"，计数照旧，§3.2）。
func (i SubsessionIdentity) IsZero() bool {
	return i == SubsessionIdentity{}
}

// Validate 校验身份段：**全空合法**；给了哪个字段就校验哪个字段的形状。
//
// 为什么对否定形状这么严：身份段是索引投影与"归属解析"的唯一钉子，
// 一个 pid=-1 或 kind="teammate "（尾随空格）不会当场报错，只会在运维读面上
// 静默变成一行看不懂的记录（同 BusyReason/SessionState 的既有取向）。
func (i SubsessionIdentity) Validate() error {
	for _, field := range []struct {
		name  string
		value string
	}{
		{"sub_id", i.SubID},
		{"role", i.Role},
		{"kind", i.Kind},
		{"parent_upid", i.ParentUPID},
		{"work_item_id", i.WorkItemID},
	} {
		if field.value != "" && strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("hub: subsession identity %s=%q: %w（空白值会被当成「已上报」）",
				field.name, field.value, ErrBlankSubsessionField)
		}
	}
	if i.PID < 0 {
		return fmt.Errorf("hub: subsession identity pid=%d: %w", i.PID, ErrSubsessionPIDNegative)
	}
	if i.Kind != "" && !IsKnownSubsessionKind(i.Kind) {
		return fmt.Errorf("hub: subsession identity kind=%q: %w（词表：%v）",
			i.Kind, ErrUnknownSubsessionKind, SubsessionKinds())
	}
	return nil
}

// HostSubsessionParams 是 `host.subsession.spawned` / `host.subsession.exited` 的参数（§3.1）。
//
// 方法名一个字不改，只加可选身份段：今天两端各写一遍自由 map
// （宿主 `boot/sessiond_host.go:479-481`、hub `application/hub/server/lru_rpc.go:290-296`），
// 就是这类字段最典型的漂移源。`UPID` 是父宿主身份，必填（hub 的解码只校验它）。
type HostSubsessionParams struct {
	UPID UPID               `json:"upid"`
	Sub  SubsessionIdentity `json:"sub,omitempty"`
}

// Validate 校验：父宿主身份必填且四段齐全；身份段可整段缺席（老宿主）。
func (p HostSubsessionParams) Validate() error {
	if p.UPID.IsZero() {
		return fmt.Errorf("hub: host subsession params: %w", ErrMissingSessionID)
	}
	if err := p.UPID.Validate(); err != nil {
		return fmt.Errorf("hub: host subsession params: %w", err)
	}
	if err := p.Sub.Validate(); err != nil {
		return fmt.Errorf("hub: host subsession params: %w", err)
	}
	return nil
}

// SubagentListParams 是 `execution.subagent_list`（驱动 → 板，纯读，幂等）的参数（§4.1）。
//
// 只按会话过滤，不接受"业务参数"：列表读的是板侧索引投影（有界、可重放），
// 摘要的增量由 `host.subsession.progress` 推送维护。
// 旧稿曾写"随步骤增长的详情走 host.query 的 op subagent.detail"——那条通道已被砍（2026-11-02），
// 不要恢复；详情的线上通道是正式协议方法 `execution.subagent_detail`（v25，见下方
// SubagentDetailParams）：板按 session_id 走 host.invoke 隧道转发归属宿主，
// 会话记录/上下文/打点与 async 作业输出尾只有宿主进程有，索引投影里没有。
type SubagentListParams struct {
	SessionID string `json:"session_id"`
}

// Validate 校验列表参数：会话 ID 必填（空 = 让板子猜"全部会话"，这条读面没有那个语义）。
func (p SubagentListParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: execution.subagent_list session_id=%q: %w",
			p.SessionID, ErrMissingSubsessionListID)
	}
	return nil
}

// SubagentListResult 是 `execution.subagent_list` 的回执。
//
// 空列表合法（该会话没有子进程），但 `Subsessions` 必须是非 nil 切片——
// nil 在 JSON 里是 null，驱动侧要为此多写一个分支，而"没有子进程"本来就是常态。
type SubagentListResult struct {
	SessionID   string                 `json:"session_id"`
	Subsessions []SubsessionSummary    `json:"subsessions"`
	Milestones  []dto.SessionMilestone `json:"milestones,omitempty"`
}

// Validate 校验列表回执：会话 ID 必填，每一条摘要自身必须合法。
func (r SubagentListResult) Validate() error {
	if strings.TrimSpace(r.SessionID) == "" {
		return fmt.Errorf("hub: execution.subagent_list result session_id=%q: %w",
			r.SessionID, ErrMissingSubsessionListID)
	}
	for index, summary := range r.Subsessions {
		if err := summary.Validate(); err != nil {
			return fmt.Errorf("hub: execution.subagent_list result subsessions[%d]: %w", index, err)
		}
	}
	return nil
}

// SubsessionSummary 是索引投影里的一行（§6.3：落点是索引行的可选 `subsessions` 摘要）。
//
// 身份段**内嵌** `SubsessionIdentity`（JSON 平铺，与 `spawned` 上报同一份形状），
// 摘要段只放"可由 store/workunit 的 List 重建"的进度投影：进度本身走
// `host.subsession.progress` 的推送，**不进** `host.append` 事件库（§6.3：高频小事件会撑爆时间线）。
type SubsessionSummary struct {
	SubsessionIdentity
	State string `json:"state,omitempty"` // SubsessionStates 词表；空 = 尚未上报
	Seq   uint64 `json:"seq,omitempty"`   // 最后一条 progress 的 seq（去重与"新不新"都看它）
	// UpdatedAt 是最后一次进度/状态更新的时刻，**指针**：nil = 从没更新过，不落键。
	//
	// 为什么不是 `time.Time`（阶段 3 实测过的 API 瑕疵）：`omitempty` 对 `time.Time`
	// 不生效（它是结构体，不是"空值"），零值会序列化成 `"0001-01-01T00:00:00Z"`，
	// 读面只能把"没有更新时间"渲染成一个具体时刻——那是凭空造事实。改指针后
	// nil 直接不落键，读侧见到"键不在"就知道是"没上报"。
	UpdatedAt *time.Time `json:"updated_at,omitempty"`

	// 以下五格（v34）是 board 要用的读数：会话 ID、标题、可见状态、最近一轮的终态、
	// 所属的里程碑。**全部可省略**——老宿主与进程内子代理不上报它们，缺席 = 「事实在、
	// 投影不全」，`Validate()` 不得因此拒掉条目（与文件头的第 1 条同向）。
	//
	// SessionID 是这一条对应的会话（下级会话建档后的身份）；它与 `sub_id` 是两格：
	// 当前流程里两者是同一个字面量，但不在这里钉死。
	//
	// Status 与 LastTurnStatus 用契约里已有的两格词表（`dto.SessionStatus` /
	// `dto.TurnStatus`），不另写词；`pending`（等待下级的上级）随前一格自带。
	// MilestoneID 是上级会话拓扑表里的里程碑；空 = 不挂在任何里程碑下。
	SessionID      string            `json:"session_id,omitempty"`
	Title          string            `json:"title,omitempty"`
	Status         dto.SessionStatus `json:"status,omitempty"`
	LastTurnStatus dto.TurnStatus    `json:"last_turn_status,omitempty"`
	MilestoneID    string            `json:"milestone_id,omitempty"`
}

// Validate 校验摘要：`sub_id` 必填（没有它就无法去重、无法按 id 移除），
// 身份段其余字段形状同 `SubsessionIdentity`，state 必须在词表内。
func (s SubsessionSummary) Validate() error {
	if strings.TrimSpace(s.SubID) == "" {
		return fmt.Errorf("hub: subsession summary sub_id=%q: %w（索引行靠它去重/移除）",
			s.SubID, ErrMissingSubID)
	}
	if err := s.SubsessionIdentity.Validate(); err != nil {
		return fmt.Errorf("hub: subsession summary: %w", err)
	}
	if s.State != "" && !IsKnownSubsessionState(s.State) {
		return fmt.Errorf("hub: subsession summary sub=%q state=%q: %w（词表：%v）",
			s.SubID, s.State, ErrUnknownSubsessionState, SubsessionStates())
	}
	return nil
}
