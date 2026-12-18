// Package session 的端口契约层（9.1）：EnginePort 与 SessionUnit 骨架。
// 会话性归 Seele（seelebridge 实现 EnginePort），seelex 只做薄封装；生命周期
// 热/冷判定由 HasSession 驱动，本包不重造 COLD/PREPARED/LIVE 状态机
// （thin-wrapper-session-design.md §3.2、mbd-models.md §2）。会话粒度存储
// 契约不再经本包暴露（StorePort 已删除：适配职责由 wiring/adapters 承担，
// 消费端口定义在 application/assembly/session_runtime/ports.go）。
package sessionstate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// 会话粒度类型以 store 为单一事实源（存储模块定义，端口层别名；
// store 不得反向依赖本包，见 session_granular.go 说明）。
type (
	SessionStatus  = dto.SessionRecordStatus
	SessionRecord  = dto.SessionIndexRecord
	ToolResultRef  = dto.SessionToolResultRef
	ContextStack   = dto.SessionContextStack
	SessionInfo    = dto.SessionInfo
	SessionBinding = dto.SessionBinding
)

const (
	KindMain               = dto.SessionRecordKindMain
	KindSubagent           = dto.SessionRecordKindSubagent
	StatusDraft            = dto.SessionRecordStatusDraft
	StatusActive           = dto.SessionRecordStatusActive
	StatusIdle             = dto.SessionRecordStatusIdle
	StatusRunning          = dto.SessionRecordStatusRunning
	StatusQueued           = dto.SessionRecordStatusQueued
	StatusAwaitingApproval = dto.SessionRecordStatusAwaitingApproval
	StatusArchived         = dto.SessionRecordStatusArchived
)

// EngineHandle 是引擎/loop 句柄（E_i，opaque：seelebridge bundle 持有
// Seele Session，seelex 只经 EnginePort 消费，不直接触碰）。
type EngineHandle any

// QueuedInput 是输入队列元素（Q_i）：seq 有序，Payload 不透明（执行内核
// 的 chatRequest），保持会话域解耦。
type QueuedInput struct {
	Seq          uint64
	Text         string
	ClientMsgIDs []string
	Payload      any
}

// InputQueue 是会话输入队列（Q_i）：seq 递增、线程隔离、只属本会话。
type InputQueue struct {
	mu    sync.Mutex
	seq   uint64
	items []QueuedInput
}

// NewInputQueue 构造空输入队列。
func NewInputQueue() *InputQueue {
	return &InputQueue{}
}

// Enqueue 追加一条输入并分配递增 seq。
func (queue *InputQueue) Enqueue(text string, payload any) QueuedInput {
	return queue.EnqueueWithClientMsgIDs(text, nil, payload)
}

// EnqueueWithClientMsgIDs appends one queued input while preserving the stable
// client submission identities that created it.
func (queue *InputQueue) EnqueueWithClientMsgIDs(text string, clientMsgIDs []string, payload any) QueuedInput {
	if queue == nil {
		return QueuedInput{} // nil 句柄：不 panic、丢弃输入（B1）
	}
	queue.mu.Lock()
	queue.seq++
	item := QueuedInput{
		Seq: queue.seq, Text: text,
		ClientMsgIDs: append([]string(nil), clientMsgIDs...),
		Payload:      payload,
	}
	queue.items = append(queue.items, item)
	queue.mu.Unlock()
	return item
}

// Dequeue 弹出队首输入；空队列返回 false。
func (queue *InputQueue) Dequeue() (QueuedInput, bool) {
	if queue == nil {
		return QueuedInput{}, false
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if len(queue.items) == 0 {
		return QueuedInput{}, false
	}
	item := queue.items[0]
	queue.items = queue.items[1:]
	return item, true
}

// Clear 清空队列（幂等重建 Q_i 用）。
func (queue *InputQueue) Clear() {
	if queue == nil {
		return
	}
	queue.mu.Lock()
	queue.items = nil
	queue.mu.Unlock()
}

// Len 返回队列长度。
func (queue *InputQueue) Len() int {
	if queue == nil {
		return 0
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	return len(queue.items)
}

// Snapshot 返回队列只读拷贝（seq 有序）。
func (queue *InputQueue) Snapshot() []QueuedInput {
	if queue == nil {
		return nil
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	return append([]QueuedInput(nil), queue.items...)
}

// RemoveAt 移除并返回指定下标的排队输入（撤回编辑用；载荷随元素一起返回，
// 调用方负责丢弃或复用）。下标越界或 nil 队列返回 false，不 panic。
func (queue *InputQueue) RemoveAt(index int) (QueuedInput, bool) {
	if queue == nil {
		return QueuedInput{}, false
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if index < 0 || index >= len(queue.items) {
		return QueuedInput{}, false
	}
	item := queue.items[index]
	queue.items = append(queue.items[:index], queue.items[index+1:]...)
	return item, true
}

// Move 把 from 下标的输入移动到 to 下标（调换排队顺序；等价于先删除 from
// 再插入到 to 位置——from<to 时前置元素左移，from>to 时后置元素右移）。Seq
// 是入队时分配的元素身份，随元素一起移动、不重排号；队列位置只由切片顺序
// 表达。任一越界或 nil 队列返回 false；from==to 视为成功的空操作。
func (queue *InputQueue) Move(from, to int) bool {
	if queue == nil {
		return false
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	length := len(queue.items)
	if from < 0 || from >= length || to < 0 || to >= length {
		return false
	}
	if from == to {
		return true
	}
	moved := queue.items[from]
	queue.items = slices.Insert(slices.Delete(queue.items, from, from+1), to, moved)
	return true
}

// SessionMetaPort 是会话端口的可选扩展：读写会话展示元数据（置顶/别名/排序位，
// 持久化在项目级 meta blob）。未实现时应用层返回明确错误，目录照常枚举（元数据
// 取零值），因此测试桩与最小宿主不受影响。
type SessionMetaPort interface {
	SetSessionMeta(sessionID string, meta model.SessionMeta) error
	SessionMeta(sessionID string) (model.SessionMeta, error)
}

// SessionSettingPort 是会话端口的可选扩展：读写**会话级用户设置**（主会话权限
// 模式与「允许操作电脑」开关）。
//
// 与 SessionMetaPort 共用同一份项目级 blob（物理存储同一处），但读面刻意分开：
// 会话级设置不参与目录展示，也不该被展示元数据的写入（取消置顶/改别名）顺手清掉。
// 未实现时应用层按"该会话从未选择"处理（模式退回内存态，不阻断切模式）——最小宿主
// 与测试桩因此不受影响。空模式 = 从未选择，运行时回退进程默认模式。
//
// 旧档位值由消费方（kernel/limit/profile 注入的映射函数）折算成模式，本端口只做
// 原样存取：`SessionPermissionProfile` 在只有旧 `permission_tier` 时返回旧值。
type SessionSettingPort interface {
	SessionPermissionProfile(sessionID string) (string, error)
	SetSessionPermissionProfile(sessionID, profile string) error
	SessionPermissionAllowDesktop(sessionID string) (bool, error)
	SetSessionPermissionAllowDesktop(sessionID string, allow bool) error
	SessionPermissionAllowNet(sessionID string) (bool, error)
	SetSessionPermissionAllowNet(sessionID string, allow bool) error
}

// SessionUnit 是会话资源单元骨架：S_i=(id,K,parent,E,V,Q,C,B)。
// 热/冷由执行内核的 HasSession 判定；可见状态由 ProjectVisibleStatus
// 从运行期事实纯投影，不在单元上保存第二份 status/loaded。
type SessionUnit struct {
	ID       string
	Kind     dto.SessionRecordKind
	ParentID string
	Title    string

	mu sync.Mutex
	// approvalIDs 是本会话待批审批（波 4 approval 会话级归属：observe 按
	// sid 记账；非空时可见状态投影为 awaiting_approval——INV-G8 驱逐守卫面）。
	approvalIDs []string
	// resident 是引擎 bundle 驻留标记（G6：驱逐释放 bundle 后 false，
	// 单元与视图保留；重开走 cold_load——驱逐后再进 = 冷）。
	resident bool

	// Runtime 是该会话的运行时投影槽（G1：每会话一份）。进程级只读原件
	// （model/plugins/accounts/...）在 G3 分型前先整份拷贝进槽，之后随
	// SessionSnapshot/ProcessSnapshot 分家只存会话专属字段。
	Runtime model.RuntimeState
	// Revision 是该会话的快照修订号（INV-G5：与进程 revision 互不相干；
	// 会话事件推进自己的 revision，不碰 Snapshot.Revision）。
	Revision uint64

	// Composer 是该会话的未发送输入草稿（G4 先行：草稿会话早分配 SID，
	// Composer 随 record 持久化、跨重启恢复；提交成功后清空）。
	Composer model.ComposerDraft
	// Effort 是该会话选择的 effort 级别（G4：归属进 Unit；未选择时为空，
	// 回退进程级默认 effortManager.Current）。
	Effort string
	// permissionProfile 是该会话的**权限模式**（G4：归属进 Unit；未选择时回退
	// 进程默认——chat 起点按目标会话的生效模式同步门，后台会话不继承别的
	// 会话的遗留模式）。四模式取代旧的档位阶梯：full = 旧的全权。
	permissionProfile    string
	permissionProfileSet bool
	// permissionAllowDesktop 是该会话的「允许操作电脑」收窄开关（默认 false）。
	// 它不是第五个模式：关掉时宿主在 Judge 之外拒绝 Desktop 效果的调用。
	permissionAllowDesktop bool
	// permissionAllowNet 是该会话的「允许联网」开关（默认 false）。它不是第五个模式：
	// 只决定 workspace_write 档的沙箱效果表是否含 Net（上游唯一效果表）。
	permissionAllowNet bool

	// 聊天运行态（9.5 收口：原 ChatRuntime 平行容器已删除，直接收进单元；
	// 执行态归 Seele loop，这里只留 seelex 侧的投影/取消/流/队列桥）。
	Chat    model.ChatState
	Cancel  context.CancelFunc
	Stream  VisibleOutputSink
	Batcher StreamBatcherSink

	// queueHeld / paused 是**急停**在会话粒度上的两个事实（2026-12-03 急停
	// 语义重构），二者只能由停止/开新回合这两类写点改动：
	//
	//   - queueHeld：队列被"暂停"——回合收尾时 PromoteLocked 不得把 pending
	//     提升成下一轮（第一次停止的语义）。第二次停止丢弃 pending，位保持；
	//   - paused：会话处于暂停态——它是**可读事实**，不是"没在跑"的推断：
	//     释放面（LRU/内容卸载）把它当"忙"，暂停的会话因此不被淘汰（保留
	//     上下文与进程）。
	//
	// **所有会话同等适用（含主会话）**：2026-12-03 用户裁决——"停止"就是把
	// 这个会话连同它的上下文一起留着，不因它是主会话还是子代理而分叉。不要把
	// 这条判据收窄成"只 pin 派生/子代理会话"：那会让主会话停止后仍被 LRU 卸载。
	//
	// 两者都由"用户再发一条消息"（显式提交）复位：用户的动作即恢复。
	queueHeld bool
	paused    bool

	Engine  EngineHandle
	View    *View
	Queue   *InputQueue
	Context *ContextStack
	Binding SessionBinding
}

// NewSessionUnit 构造会话单元骨架；空 ID 拒绝（B2 边界）。
func NewSessionUnit(id string, opts ...func(*SessionUnit)) (*SessionUnit, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("session: session ID is required")
	}
	unit := &SessionUnit{
		ID:      strings.TrimSpace(id),
		Kind:    KindMain,
		Chat:    model.ChatState{},
		View:    &View{},
		Queue:   NewInputQueue(),
		Context: &ContextStack{},
	}
	for _, apply := range opts {
		if apply != nil {
			apply(unit)
		}
	}
	return unit, nil
}

// NewDraftUnit 构造草稿槽会话单元（ID 为空：未物化的新会话占位；不参与
// 持久化与引擎绑定，物化时经 NewSessionUnit 重建为真实会话）。
func NewDraftUnit() *SessionUnit {
	return &SessionUnit{
		Kind:    KindMain,
		Chat:    model.ChatState{},
		View:    &View{},
		Queue:   NewInputQueue(),
		Context: &ContextStack{},
	}
}

// WithKind 设置会话种类（main/subagent）。
func WithKind(kind dto.SessionRecordKind) func(*SessionUnit) {
	return func(unit *SessionUnit) {
		unit.Kind = kind
		unit.Binding.Kind = kind
	}
}

// WithParent 设置子代理归属主会话（main 为空）。
func WithParent(parentID string) func(*SessionUnit) {
	return func(unit *SessionUnit) {
		unit.ParentID = parentID
		unit.Binding.ParentID = parentID
	}
}

// WithTitle 设置会话标题。
func WithTitle(title string) func(*SessionUnit) {
	return func(unit *SessionUnit) {
		unit.Title = title
	}
}

// AddApproval 登记一条本会话待批审批（会话级归属记账；幂等去重）。
func (unit *SessionUnit) AddApproval(requestID string) {
	if unit == nil || requestID == "" {
		return
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	for _, existing := range unit.approvalIDs {
		if existing == requestID {
			return
		}
	}
	unit.approvalIDs = append(unit.approvalIDs, requestID)
}

// RemoveApproval 移除一条待批审批（结案/超时/取消；幂等）。
func (unit *SessionUnit) RemoveApproval(requestID string) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	for index, existing := range unit.approvalIDs {
		if existing == requestID {
			unit.approvalIDs = append(unit.approvalIDs[:index], unit.approvalIDs[index+1:]...)
			return
		}
	}
}

// ApprovalIDs 返回本会话待批审批 ID 拷贝（快照/目录行数据源）。
func (unit *SessionUnit) ApprovalIDs() []string {
	if unit == nil {
		return nil
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return append([]string(nil), unit.approvalIDs...)
}

// PendingApprovalCount 返回本会话待批审批数（awaiting_approval 判定源）。
func (unit *SessionUnit) PendingApprovalCount() int {
	if unit == nil {
		return 0
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return len(unit.approvalIDs)
}

// Resident 返回引擎 bundle 是否驻留（G6 驱逐/诊断/目录 Resident 列）。
func (unit *SessionUnit) Resident() bool {
	if unit == nil {
		return false
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.resident
}

// SetResident 更新驻留标记（冷加载/激活置 true；驱逐/卸载置 false）。
func (unit *SessionUnit) SetResident(on bool) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	unit.resident = on
	unit.mu.Unlock()
}
