// Package approval 实现异步审批 broker（谁在等、等什么、谁解析了）。
//
// 端口形状与哨兵错误的**事实源在 `contract`**：`contract.ApprovalRequest` /
// `ApprovalDecision` / `PendingApproval` / `ErrInteractionNotFound` /
// `ErrInteractionResolved`。本包用本地别名引用它们（同一类型身份），
// 让实现体与端口签名完全一致；形状不在这里再定义一份。
package approval

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

var (
	ErrInteractionNotFound = contract.ErrInteractionNotFound
	ErrInteractionResolved = contract.ErrInteractionResolved
)

type (
	Interaction       = model.Interaction
	InteractionOption = model.InteractionOption

	// 端口形状的本地别名（事实源见 contract/approval.go）。
	ApprovalRequest  = contract.ApprovalRequest
	ApprovalDecision = contract.ApprovalDecision
	PendingApproval  = contract.PendingApproval
)

const (
	EventInteractionOpened = event.EventInteractionOpened
	EventInteractionClosed = event.EventInteractionClosed
)

type approvalPending struct {
	interaction model.Interaction
	sessionID   string
	alwaysAsk   bool
	result      chan ApprovalDecision
}

// approvalObserver 是一次待批变化的观察面（主槽位与叠加面同一形状）。
type approvalObserver func(sessionID, requestID string, interaction *model.Interaction)

type ApprovalBroker struct {
	mu       sync.Mutex
	pending  map[string]*approvalPending
	events   event.Hub
	observer approvalObserver
	// observers 是**叠加**观察面（wi-p5-approval-truth 缺口 ②）：主槽位
	// （observer，GUI 记账占用）之外，后来的读者（宿主上报口 → hub 记账）
	// 追加到这里。层序固定：主槽位先，追加的按注册顺序。
	observers []approvalObserver
	// autoApprovePermission 是**进程级**自动放行（无会话归属/legacy 面）。
	autoApprovePermission bool
	// autoApproveBySession 是会话级自动放行（GUI 全权按钮写入）：只放行该
	// 会话自己的权限请求，不替其它会话放行——审批面与执行门（PermissionGate
	// 的会话级全权）必须同源，否则 A 点全权会静默放行 B 会话需要用户点头的
	// 工具调用。
	autoApproveBySession map[string]bool
}

// NewApprovalBroker 构造异步审批 broker。events 可为 nil（无事件发布）。
// 参数是 event.Hub 窄接口，*event.EventHub 以及测试桩均可满足。
func NewApprovalBroker(events event.Hub) *ApprovalBroker {
	return &ApprovalBroker{pending: make(map[string]*approvalPending), events: events}
}

// SetObserver receives a copy of each newly opened/closed interaction together
// with its session attribution: open → (sessionID, requestID, interaction);
// close → (sessionID, requestID, nil). requestID 在结案时仍可区分同一会话
// 的多笔待批；sessionID 为空表示进程级/无会话审批（视图单格回退面）。
func (broker *ApprovalBroker) SetObserver(observer func(sessionID, requestID string, interaction *model.Interaction)) {
	broker.mu.Lock()
	broker.observer = observer
	broker.mu.Unlock()
}

// AddObserver 追加一个**可叠加**观察面。
//
// 为什么需要它（wi-p5-approval-truth 缺口 ②）：`SetObserver` 是**单槽位**，
// 早已被 GUI 记账（进程内的待批卡镜像，application/assembly）占用。审批事实
// 还有第二个合法读者——宿主上报口（`host.approval.open/closed`，把事实送进
// hub 的推送流与时间线）。让后来者 `SetObserver` 覆盖前者，等于后来者一接线
// 就把 GUI 的卡抹掉；让 GUI 改用 AddObserver 又会改动既有语义。
//
// 所以槽位语义不变（主槽位仍由 SetObserver 设置/清空），叠加面只追加。
// 两者拿到**同一次通知**：open 时 interaction 非 nil，close 时 nil——
// 与主槽位完全一致，不新增第二套回调形状。
//
// 不提供撤销：观察面与 broker 同生命周期（装配期注册，进程退出一起消失）。
// 真需要摘的时候，正确的做法是让被摘的一方自己在回调里判断（见 boot 的
// 会话归属过滤），而不是维护一张可变回调表。
func (broker *ApprovalBroker) AddObserver(observer func(sessionID, requestID string, interaction *model.Interaction)) {
	if broker == nil || observer == nil {
		return
	}
	broker.mu.Lock()
	broker.observers = append(broker.observers, observer)
	broker.mu.Unlock()
}

// fanoutApproval 把一次待批变化交给**全部**观察面（主槽位 → 叠加面），
// 返回是否有人接走（false = 没有观察面，调用方可以退回 events 广播）。
//
// 必须在锁外调用：观察面可能落盘/发帧（宿主上报口要过管道），
// 在 broker 的锁里做 I/O 会把审批开单连同别的会话一起卡住。
func (broker *ApprovalBroker) fanoutApproval(sessionID, requestID string, interaction *model.Interaction) bool {
	broker.mu.Lock()
	primary := broker.observer
	extra := make([]approvalObserver, len(broker.observers))
	copy(extra, broker.observers)
	broker.mu.Unlock()
	delivered := false
	if primary != nil {
		primary(sessionID, requestID, interaction)
		delivered = true
	}
	for _, observer := range extra {
		if observer == nil {
			continue
		}
		observer(sessionID, requestID, interaction)
		delivered = true
	}
	return delivered
}

// SetPermissionAutoApproval makes future permission-gate requests resolve
// without opening an interaction. It deliberately excludes non-permission
// approvals such as Plan/manual gates, which must always retain user control.
//
// 这是**进程级**开关（无会话归属路径/legacy 面）；GUI 全权按钮走
// SetPermissionAutoApprovalFor（会话级），不要用本方法替某个会话开全权。
func (broker *ApprovalBroker) SetPermissionAutoApproval(on bool) {
	broker.mu.Lock()
	broker.autoApprovePermission = on
	broker.mu.Unlock()
}

// SetPermissionAutoApprovalFor 按会话开启权限自动放行（GUI 全权按钮）。
// 只影响指定会话的权限请求；空会话 ID = 进程级面（等价
// SetPermissionAutoApproval）。
func (broker *ApprovalBroker) SetPermissionAutoApprovalFor(sessionID string, on bool) {
	if sessionID == "" {
		broker.SetPermissionAutoApproval(on)
		return
	}
	broker.mu.Lock()
	if broker.autoApproveBySession == nil {
		broker.autoApproveBySession = make(map[string]bool)
	}
	broker.autoApproveBySession[sessionID] = on
	broker.mu.Unlock()
}

// permissionAutoApprovedLocked 报告该归属的权限请求是否应自动放行：无会话
// 归属只认进程级开关（不猜会话），有归属按会话选择优先。
func (broker *ApprovalBroker) permissionAutoApprovedLocked(sessionID string) bool {
	if broker.autoApprovePermission {
		return true
	}
	if sessionID == "" {
		return false
	}
	return broker.autoApproveBySession[sessionID]
}

func (broker *ApprovalBroker) Request(ctx context.Context, request ApprovalRequest) (ApprovalDecision, error) {
	if request.ID == "" {
		request.ID = fmt.Sprintf("approval-%d", time.Now().UnixNano())
	}
	interaction := Interaction{ID: request.ID, SessionID: request.SessionID, Kind: "approval", Title: "操作审批", Question: request.Question, Risk: request.Risk, ToolName: request.ToolName, Preview: request.Preview, DiffPaths: append([]string(nil), request.DiffPaths...), Options: append([]InteractionOption(nil), request.Options...), OpenedAt: time.Now(), Timeout: request.Timeout, Proposal: request.Proposal, Execution: request.Execution}
	pending := &approvalPending{interaction: interaction, sessionID: request.SessionID, alwaysAsk: request.AlwaysAsk, result: make(chan ApprovalDecision, 1)}
	broker.mu.Lock()
	// full 档自动放行只覆盖普通权限请求；AlwaysAsk 是工具声明的结构性
	// "必须问一次"（im_send/memory_delete/dot_*/dot_dispatch_workers 等真正对外、
	// 不可逆或本地控制面动作），即使 full 也必须开卡等用户决议——Judge 在
	// ApprovalNever 下也会先返回 ask，卡不能在这里被自动吞掉。
	if request.PermissionRequest && !request.AlwaysAsk && broker.permissionAutoApprovedLocked(request.SessionID) {
		broker.mu.Unlock()
		// 自动放行返回 "allow"（**不**返回 "always"）：全权是会话级、可撤销
		// 的模式，不能顺手往共享 checker 里写一条永久 allow 规则——那会让
		// 用户关掉全权后，这条「自动同意」仍在其它会话静默生效（权限设置
		// 污染）。持久规则只由用户显式点 always 建立。
		return ApprovalDecision{OptionID: "allow"}, nil
	}
	if _, exists := broker.pending[request.ID]; exists {
		broker.mu.Unlock()
		return ApprovalDecision{}, fmt.Errorf("approval %q already pending", request.ID)
	}
	broker.pending[request.ID] = pending
	broker.mu.Unlock()
	if !broker.fanoutApproval(request.SessionID, request.ID, &interaction) && broker.events != nil {
		broker.events.Publish(EventInteractionOpened, 0, request.ID, interaction)
	}
	waitContext := ctx
	var cancel context.CancelFunc
	if request.Timeout > 0 {
		waitContext, cancel = context.WithTimeout(ctx, request.Timeout)
		defer cancel()
	}
	select {
	case decision := <-pending.result:
		return decision, nil
	case <-waitContext.Done():
		broker.remove(request.ID)
		return ApprovalDecision{}, waitContext.Err()
	}
}

func (broker *ApprovalBroker) Resolve(id string, decision ApprovalDecision) error {
	broker.mu.Lock()
	pending, ok := broker.pending[id]
	sessionID := ""
	if ok {
		sessionID = pending.sessionID
		delete(broker.pending, id)
	}
	broker.mu.Unlock()
	if !ok {
		return ErrInteractionNotFound
	}
	select {
	case pending.result <- decision:
	default:
		return ErrInteractionResolved
	}
	if !broker.fanoutApproval(sessionID, id, nil) && broker.events != nil {
		broker.events.Publish(EventInteractionClosed, 0, id, decision)
	}
	return nil
}

// ResolveAll completes every currently pending approval with the same
// explicit decision. It is used when the user enables full access while a
// tool is already waiting at the permission gate.
//
// 只结**无会话归属**（进程级/legacy）的待批：有归属的待批必须按会话结
// （ResolveAllFor），否则在 A 会话点全权会替 B 会话的工具点头。
func (broker *ApprovalBroker) ResolveAll(decision ApprovalDecision) int {
	return broker.ResolveAllFor("", decision)
}

// ResolveAllFor 结掉指定会话（空 = 进程级/无归属）当前全部待批审批，返回
// 结案笔数。归属严格相等：别的会话的待批不在此列（跨会话放行是污染）。
// AlwaysAsk 结构性必须询问，不能随 full 档一起被批量放行，留在待批等用户决议。
func (broker *ApprovalBroker) ResolveAllFor(sessionID string, decision ApprovalDecision) int {
	broker.mu.Lock()
	matched := make(map[string]*approvalPending)
	for id, request := range broker.pending {
		if request.sessionID != sessionID || request.alwaysAsk {
			continue
		}
		matched[id] = request
		delete(broker.pending, id)
	}
	broker.mu.Unlock()
	for id, request := range matched {
		select {
		case request.result <- decision:
		default:
			continue
		}
		if !broker.fanoutApproval(request.sessionID, id, nil) && broker.events != nil {
			broker.events.Publish(EventInteractionClosed, 0, id, decision)
		}
	}
	return len(matched)
}

// Pending 返回全部待批审批的会话归属快照（按审批 ID 排序，确定性）。
func (broker *ApprovalBroker) Pending() []PendingApproval {
	if broker == nil {
		return nil
	}
	broker.mu.Lock()
	defer broker.mu.Unlock()
	ids := make([]string, 0, len(broker.pending))
	for id := range broker.pending {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]PendingApproval, 0, len(ids))
	for _, id := range ids {
		entry := broker.pending[id]
		out = append(out, PendingApproval{
			SessionID:   entry.sessionID,
			Interaction: cloneInteraction(entry.interaction),
		})
	}
	return out
}

// PendingBySession 返回指定会话的待批审批（会话激活/镜像时补取用）。
func (broker *ApprovalBroker) PendingBySession(sessionID string) []model.Interaction {
	if broker == nil {
		return nil
	}
	all := broker.Pending()
	out := make([]model.Interaction, 0, len(all))
	for _, entry := range all {
		if entry.SessionID == sessionID {
			out = append(out, entry.Interaction)
		}
	}
	return out
}

func cloneInteraction(interaction model.Interaction) model.Interaction {
	interaction.Options = append([]model.InteractionOption(nil), interaction.Options...)
	// DiffPaths 是指针以外唯一被多方共享的切片：待批快照读者与事件载荷不能共享
	// 同一份底层数组（谁顺手 append 一下，另一个读者就看到半条数据）。
	interaction.DiffPaths = append([]string(nil), interaction.DiffPaths...)
	// Proposal 按**不可变值**对待（填好即冻结、读面只读）：这里只沿用指针，
	// 不为每份快照各拷一份切片——两份副本一改一不改，正是"两张卡说两套话"的入口。
	return interaction
}

func (broker *ApprovalBroker) Shutdown() {
	broker.mu.Lock()
	pending := broker.pending
	broker.pending = make(map[string]*approvalPending)
	broker.mu.Unlock()
	for _, request := range pending {
		select {
		case request.result <- ApprovalDecision{OptionID: "__CANCEL__"}:
		default:
		}
		broker.fanoutApproval(request.sessionID, request.interaction.ID, nil)
	}
}

// remove 是超时/兜底路径的结案。与 Resolve/ResolveAllFor 的结案语义同一条
// 纪律：观察面没接走（fanout 无人接）时必须退回 events 广播 interaction.closed
// ——否则超时结案对下游（hub 驻留/前端卡片）静默，残留的可点审批卡一点就是
// SESSION_NOT_FOUND（2026-11-14 QA run3）。选项内容同 Resolve：路径只报
// "结案了"，选了什么由裁决路径自己报。
func (broker *ApprovalBroker) remove(id string) {
	broker.mu.Lock()
	pending, ok := broker.pending[id]
	sessionID := ""
	if ok {
		sessionID = pending.sessionID
		delete(broker.pending, id)
	}
	broker.mu.Unlock()
	if ok && !broker.fanoutApproval(sessionID, id, nil) && broker.events != nil {
		broker.events.Publish(EventInteractionClosed, 0, id, nil)
	}
}
