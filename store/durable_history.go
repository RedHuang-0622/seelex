package store

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/RedHuang-0622/Seele/types"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// IsSessionNotFound is the root-package identity alias for the canonical
// store/session criterion.
var IsSessionNotFound = storesession.IsSessionNotFound

// GapCoverer 覆盖「滑动窗口与压缩内容之间」的真空区：事件流中最后一次
// 压缩（CompactStack 顶帧 To）之后、本次尾窗装载之前、从未被压缩的轮次，
// 既不在窗口也不在任何压缩帧——冷启动/恢复时若不覆盖即从请求中永久丢失。
//
// allEvents 是会话完整事件流（append-only，含已压缩轮次；未经尾窗选择），
// tailStartUnit 是本次尾窗第一个单元在 allEvents 单元空间中的下标（尾窗为空
// 时等于单元总数），因此 [栈顶To+1, tailStartUnit-1] 就是未覆盖区间，不必对
// 两个事件列表分别切单元后相减。实现通常把真空区轮次压缩为合并帧
// （PushCompact 到 state store）并可选归档原文；返回 error 时 Load 保守忽略
// （不因覆盖失败阻断请求）。
type GapCoverer func(ctx context.Context, allEvents []Event, tailStartUnit int) error

// DurableHistory 实现 seelectx.DurableHistory 契约，把 store.Router
// 适配为 Session 的持久化所有者。Session 每次 Chat 前 Load、结束后 Save；
// Reset 显式清空（对应旧 ClearHistory + store 清理）。
//
// 编排规则（plan.md §3.2）：
//   - Load  = ProviderHistory 全量读（Router.Load）
//   - Save  = ProviderHistory 原子写 + 会话状态 blob 持久化（SaveState 编排）
//   - Clear = Router.Delete 的 Reset 语义（显式、可失败）
//
// SessionRecord/TranscriptEvent/ToolResults 的持久化继续由 Router 的
// SaveCommit 负责；本适配器只编排 provider 消息与 state blob。
type DurableHistory struct {
	router      *Router
	sessionID   string
	stateStore  *SessionContextStore
	mu          sync.Mutex
	prepared    []types.Message
	preparedSet bool
	tail        *historyTailBudget // 滑动窗口读尾预算（nil = 全量加载，旧语义）
	gapCoverer  GapCoverer         // 真空区覆盖回调（nil = 不覆盖）
	// resolverMu 只保护 workspaceResolver：注入发生在会话创建/切换路径，
	// 读取发生在 Load/Save/Clear（可与写并发）。用独立锁而不是 mu，避免把
	// 解析器读写和 prepared/tail 的串行化缠在一起。
	resolverMu sync.RWMutex
	// workspaceResolver 返回本会话绑定的 workspace ID（"" = 默认）。nil 时
	// 回退 Router 当前 active write scope（旧语义；多会话并行下会造成
	// 键漂移——后台会话 ChatStream 结束时若 Router 已切走，历史串写他域）。
	workspaceResolver func() string
}

// historyTailBudget 是 Load 的滑动窗口读尾预算（token + 轮数；0 = 不限）。
type historyTailBudget struct {
	tokenBudget int
	maxUnits    int
}

// NewDurableHistory 创建绑定到指定会话的持久化适配器。
// router 为 nil 时退化为内存态（Load/Save 返回空、Clear 无操作）。
func NewDurableHistory(router *Router, sessionID string) *DurableHistory {
	return &DurableHistory{router: router, sessionID: sessionID}
}

// SetWorkspaceResolver 注入会话绑定 workspace 解析器：DurableHistory 的
// Load/Save/LoadEventTail/Clear 全部按显式 workspace 键落盘，不依赖 Router
// active write scope（R3 键漂移收敛）。
func (d *DurableHistory) SetWorkspaceResolver(resolver func() string) {
	d.resolverMu.Lock()
	d.workspaceResolver = resolver
	d.resolverMu.Unlock()
}

func (d *DurableHistory) workspace() string {
	d.resolverMu.RLock()
	resolver := d.workspaceResolver
	d.resolverMu.RUnlock()
	if resolver != nil {
		return resolver()
	}
	if d.router != nil {
		return d.router.Workspace()
	}
	return ""
}

// SetTailBudget 注入滑动窗口读尾预算（plan.md §3.7.2：Load 只装载窗口
// 区间——token + 轮数双上限；窗口外轮次由 CompactStack 摘要承接）。
// 未调用（nil）→ Load 保持全量（旧语义，兼容未接线的调用方）。
func (d *DurableHistory) SetTailBudget(tokenBudget, maxUnits int) {
	d.tail = &historyTailBudget{tokenBudget: tokenBudget, maxUnits: maxUnits}
}

// SetGapCoverer 注入真空区覆盖回调：每次尾窗 Load 时携带完整事件流与尾窗
// 起始单元下标调用；回调负责把「压缩点之后、窗口之前」的未压缩轮次压缩进
// CompactStack（不修改本适配器返回的历史）。
func (d *DurableHistory) SetGapCoverer(coverer GapCoverer) {
	d.gapCoverer = coverer
}

// SessionID 返回绑定的会话 ID。
func (d *DurableHistory) SessionID() string { return d.sessionID }

// PrepareNextLoad hands the application-assembled bounded history to the
// framework's next ChatStream restore. It is consumed exactly once so a
// subsequent request cold-loads the durable owner normally.
func (d *DurableHistory) PrepareNextLoad(messages []types.Message) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.prepared = append([]types.Message(nil), messages...)
	d.preparedSet = true
	d.mu.Unlock()
}

// Load 读取 ProviderHistory 消息。配置了窗口预算（SetTailBudget）时按
// token + 轮数读尾（滑动窗口加载区间，D1：只装载窗口，不拉全量）；
// 未配置 → 全量（旧语义）。新会话（尚无存储）返回空历史而非错误，
// 保证 Session 每次 Chat 前的 Load 可以正常开始。
func (d *DurableHistory) Load(ctx context.Context) ([]types.Message, error) {
	if d == nil {
		return []types.Message{}, nil
	}
	d.mu.Lock()
	if d.preparedSet {
		prepared := append([]types.Message(nil), d.prepared...)
		d.prepared = nil
		d.preparedSet = false
		d.mu.Unlock()
		return prepared, nil
	}
	d.mu.Unlock()
	if d.router == nil || d.sessionID == "" {
		return []types.Message{}, nil
	}
	if d.tail != nil && (d.tail.tokenBudget > 0 || d.tail.maxUnits > 0) {
		// 一次全读 + 进程内尾窗选择：ReadEventTail 各后端本就全读后选择，
		// 这里显式全读以便真空区覆盖回调拿到完整事件流（含已压缩轮次）。
		allEvents, err := d.loadAllEvents(ctx)
		if err != nil {
			return nil, err
		}
		tail, tailStartUnit := selectEventTailWindow(allEvents, d.tail.tokenBudget, d.tail.maxUnits)
		if d.gapCoverer != nil && len(allEvents) > 0 {
			if err := d.gapCoverer(ctx, allEvents, tailStartUnit); err != nil {
				// 覆盖失败保守忽略：窗口历史已可继续请求，真空区下次 Load
				// 重试；不因上下文增强失败阻断 Chat。
				_ = err
			}
		}
		return eventsToMessages(tail), nil
	}
	messages, err := d.router.LoadWorkspace(d.workspace(), d.sessionID)
	if err != nil {
		if IsSessionNotFound(err) {
			return []types.Message{}, nil
		}
		return nil, fmt.Errorf("durable history: load %q: %w", d.sessionID, err)
	}
	return messages, nil
}

// eventsToMessages 把完整协议单元事件流转为 types.Message（窗口读尾的
// 载荷转换；事件已保证轮次完整性，直接映射字段）。
func eventsToMessages(events []Event) []types.Message {
	if len(events) == 0 {
		return []types.Message{}
	}
	messages := make([]types.Message, 0, len(events))
	for _, event := range events {
		message := types.Message{
			Role:             providerRoleForEvent(event),
			ReasoningContent: event.ReasoningContent,
			Content:          strPtrOrNil(providerContentOrContent(event)),
			ToolCallID:       event.ToolCallID,
			Name:             event.Name,
		}
		for _, call := range event.ToolCalls {
			message.ToolCalls = append(message.ToolCalls, types.ToolCall{
				ID: call.ID, Type: "function", Function: types.ToolCallFunction{
					Name: call.Name, Arguments: call.Arguments,
				},
			})
		}
		messages = append(messages, message)
	}
	return messages
}

// ProviderRoleForEvent 是 providerRoleForEvent 的导出面（v30 M2 尾巴）：
// 共享会话的视角投影（backend/tool/dotchat 事件级投影，经宿主适配器消费）必须用
// **同一份** role 映射，否则投影回合与普通回合对同一存储行给出两种 provider 角色
// （判据漂移——AGENTS §8.3）。导出而不复制第二份映射。
func ProviderRoleForEvent(event Event) string {
	return providerRoleForEvent(event)
}

// providerRoleForEvent 把存储事实映射为 provider 可见 role（AT9）：
// 只有真实用户输入是 user；任务/plan/goal/subagent 的 internal/context
// 状态材料一律以 system 进入请求。存储行本身仍保留原 Role/Kind，供 UI、
// 审计和单元切分使用。
func providerRoleForEvent(event Event) string {
	if event.Role == "system" {
		return "system"
	}
	if strings.Contains(event.Content, "<!-- seelex:active-skill:") {
		// 激活技能正文沿用 internal user 轮次参与稳定前缀缓存；它不在
		// task/goal/plan/subagent 状态材料之列。
		return event.Role
	}
	if event.Kind == EventKindInternal || event.Role == "internal_user" || event.Role == "context" {
		return "system"
	}
	return event.Role
}

func strPtrOrNil(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// ProviderContentForEvent 是 providerContentOrContent 的导出面（v30 M2 尾巴）：
// 共享会话的视角投影必须取与框架 Load 同一份"已发出字节"，否则投影回合改写了
// provider 前缀、缓存自该点起失效。导出而不复制第二份判据。
func ProviderContentForEvent(event Event) string {
	return providerContentOrContent(event)
}

// providerContentOrContent 返回事件在 provider wire 上的真实正文：
// ProviderContent 非空时以它为准（记录侧保留的「已发出字节」），否则正文即
// Content。视图/轨迹仍读 Content（呈现文本），只有 provider 投影出口取这里
// ——两处出口的分工由 provider_content_test 与
// provider_wire_output_boundary_test 守卫。
func providerContentOrContent(event Event) string {
	if event.ProviderContent != "" {
		return event.ProviderContent
	}
	return event.Content
}

// Save 编排 ProviderHistory 持久化；若存在会话上下文存储则同步持久化
// state blob（WriteState），保证「历史 + 上下文栈」在同一会话边界落盘。
// v8 JSON 布局（D9/S11）：history.json 整段替换缓存已退役，ProviderHistory
// 不再落盘——正文事实源是 SaveCommit 的 message 事件行，Load 由行派生；
// Save 只负责 state blob。SQLite/Redis 等未 v8 化的后端沿用整段写。
func (d *DurableHistory) Save(ctx context.Context, messages []types.Message) error {
	if d == nil || d.router == nil || d.sessionID == "" {
		return nil
	}
	if err := d.router.SaveWorkspace(d.workspace(), d.sessionID, messages); err != nil {
		return fmt.Errorf("durable history: save %q: %w", d.sessionID, err)
	}
	if d.stateStore != nil {
		if err := d.stateStore.Persist(ctx); err != nil {
			return fmt.Errorf("durable history: save state %q: %w", d.sessionID, err)
		}
	}
	return nil
}

// loadAllEvents 读取会话完整事件流（MaxInt 双限 = selectEventTail 无截断，
// 返回全部完整协议单元事件；非单元事件不构成 provider 上下文）。
func (d *DurableHistory) loadAllEvents(ctx context.Context) ([]Event, error) {
	return d.LoadEventTail(ctx, math.MaxInt, math.MaxInt)
}

// LoadEventTail 按 token 预算 + 最大轮数读取最新完整协议单元（滑动窗口读，
// plan.md §3.7.2）。轮 = CompleteEventUnits 单元：窗口内轮次原样保留进入
// provider 请求，窗口外轮次才允许被 Controller 压缩（§3.7.4）。
func (d *DurableHistory) LoadEventTail(_ context.Context, tokenBudget, maxUnits int) ([]Event, error) {
	if d == nil || d.router == nil || d.sessionID == "" {
		return []Event{}, nil
	}
	events, err := d.router.LoadEventTailWorkspace(d.workspace(), d.sessionID, tokenBudget, maxUnits)
	if err != nil {
		if IsSessionNotFound(err) {
			return []Event{}, nil
		}
		return nil, fmt.Errorf("durable history: load event tail %q: %w", d.sessionID, err)
	}
	return events, nil
}

// Clear 是 Reset 语义：删除会话的 ProviderHistory 与状态 blob。
func (d *DurableHistory) Clear(_ context.Context) error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	d.prepared = nil
	d.preparedSet = false
	d.mu.Unlock()
	if d.router == nil || d.sessionID == "" {
		return nil
	}
	if err := d.router.DeleteWorkspace(d.workspace(), d.sessionID); err != nil {
		return fmt.Errorf("durable history: clear %q: %w", d.sessionID, err)
	}
	if d.stateStore != nil {
		d.stateStore.ResetCache()
	}
	return nil
}

// AttachStateStore 绑定会话上下文存储，使 Save 时同步编排 state blob。
func (d *DurableHistory) AttachStateStore(store *SessionContextStore) {
	d.stateStore = store
}
