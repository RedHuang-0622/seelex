package session

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RedHuang-0622/Seele/tools"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// SubagentToolEvent 是 Runtime 对子代理工具调用的稳定投影，不暴露 Seele
// 内部 hook 类型。Application 负责截断并写入 Snapshot/EventHub。
// 结构体本体以 contract/dto 为单源（与 application 快照投影同一
// 形状），本包用别名保持运行态引用面兼容。
type SubagentToolEvent = dto.SubagentToolEvent

// ToolEventState 是子代理工具事件的分发器（回调 + 序号），由根包注入
// 工具注册表 middleware。
type ToolEventState struct {
	mu       sync.RWMutex
	callback func(SubagentToolEvent)
	// kindOf 是工具能力/权限类别（kind）的判据端口：唯一判据在
	// backend/tool/registry.KindOf，由引擎装配处（Runtime）注入。
	// 本包不复制前缀判断（依赖预算 ratchet 也不允许新增这条边）；
	// 未注入（nil）⇒ 事件 Kind 回退空串（旧事件无 kind 的兼容态）。
	kindOf      func(toolName string) string
	seq         atomic.Uint64
	observerSeq int64
	observers   map[int64]func(SubagentToolEvent)
}

// NewToolEventState 构造子代理工具事件分发器。
func NewToolEventState() *ToolEventState {
	return &ToolEventState{observers: make(map[int64]func(SubagentToolEvent))}
}

// SetToolKindOf 注入工具类别判据（唯一判据在 backend/tool/registry.KindOf）。
func (s *ToolEventState) SetToolKindOf(kindOf func(toolName string) string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.kindOf = kindOf
	s.mu.Unlock()
}

// SetCallback 注入子代理工具活动观察者。主代理工具仍由 ToolHookBridge
// 投影，避免同一次调用重复上报。
func (s *ToolEventState) SetCallback(callback func(SubagentToolEvent)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.callback = callback
	s.mu.Unlock()
}

// Subscribe 注册额外的工具事件观察者（多消费者：main 的 SetCallback 之外，
// Runtime 实时流等可并行订阅）。返回取消函数（幂等）。
func (s *ToolEventState) Subscribe(fn func(SubagentToolEvent)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.observerSeq++
	id := s.observerSeq
	s.observers[id] = fn
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.observers, id)
			s.mu.Unlock()
		})
	}
}

// Publish 派发一条子代理工具事件（无观察者则丢弃）。
func (s *ToolEventState) Publish(event SubagentToolEvent) {
	if s == nil {
		return
	}
	s.mu.RLock()
	callback := s.callback
	observers := make([]func(SubagentToolEvent), 0, len(s.observers))
	for _, observer := range s.observers {
		observers = append(observers, observer)
	}
	s.mu.RUnlock()
	if callback != nil {
		callback(event)
	}
	for _, observer := range observers {
		observer(event)
	}
}

// sceneToolEventsNodeKey 是"这一轮的工具步要作为场景活动投影"的 ctx 标记。
//
// 它单独存在（而不复用 `dto.SceneScope`）是刻意的：`SceneScope.Role` 在别处有
// 读者——账号路由（`backend/engine/account/manager.go` 的 `nodeRequest`）、工具
// 可见性（`backend/tool/registry/policy.go`）、主体类（`backend/tool/registry/
// permission_policy.go` → `policy.ClassForSceneScope`）、路由通告标签
// （`internal/stream/stream.go`）——往"隔离出去的子会话回合"里塞一个
// `Role: RoleSubAgent` 会连着改掉那几处。这枚标记**只有本文件的读法一处**。
type sceneToolEventsNodeKey struct{}

// WithSceneToolEvents 把本回合标成"场景内活动"，并指定事件挂在哪个节点上。
//
// 谁需要它：隔离出去的子会话进程（`boot/sessiond_teammate.go` 的回合执行器）。
// 那里跑的是一轮**普通会话**，本来就没有、也不该有 `SceneScope`；结果是
// `Middleware` 一次也不 `Publish`，子进程真的跑完工具步、板上却 0 帧
// （`test/subsession_turn_progress_test.go` 钉的就是这一格）。
//
// 空 nodeID 不标记：事件没有 NodeID 就没有产物引用（`(node_id, event_id)` 是读面
// 回查的键），发出去只是垃圾帧。
func WithSceneToolEvents(ctx context.Context, nodeID string) context.Context {
	if ctx == nil {
		return nil
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return ctx
	}
	return context.WithValue(ctx, sceneToolEventsNodeKey{}, nodeID)
}

// SceneToolEventsNodeID 读回 WithSceneToolEvents 放的节点 ID（未标记 = ("", false)）。
func SceneToolEventsNodeID(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	nodeID, ok := ctx.Value(sceneToolEventsNodeKey{}).(string)
	if !ok || nodeID == "" {
		return "", false
	}
	return nodeID, true
}

// sceneToolEventNodeID 回答"这次工具调用属于哪个场景节点"（空 = 不投影）。
//
// 两条路，顺序即优先级：
//  1. **真场景作用域**（in-process 子代理节点）：`SceneID` 非空且 `Role` 是 subagent
//     ——判据与改动前逐字一致，老路径的行为一格不动；
//  2. **专用标记**（隔离出去的子会话进程）：`WithSceneToolEvents`。
//
// 只**增加**来源，不收窄任何一条：标记路径上的每个工具步都照常投影
// （"只统计子代理作用域内的工具调用"那种收窄就是自降指标）。
func sceneToolEventNodeID(ctx context.Context) string {
	if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.Role == dto.RoleSubAgent {
		return scope.SceneID
	}
	if nodeID, ok := SceneToolEventsNodeID(ctx); ok {
		return nodeID
	}
	return ""
}

// Middleware 从 SceneScope（或场景标记）识别子代理调用并投影 started/completed。
// 中间件包在权限门外层，因此权限拒绝也会以 completed/error 返回前端。
func (s *ToolEventState) Middleware() tools.Middleware {
	return func(name string, next tools.ToolHandler) tools.ToolHandler {
		return tools.HandlerFunc(func(ctx context.Context, argsJSON string) (string, error) {
			nodeID := sceneToolEventNodeID(ctx)
			if nodeID == "" {
				return next.Execute(ctx, argsJSON)
			}
			startedAt := time.Now()
			id := fmt.Sprintf("subtool-%d", s.seq.Add(1))
			toolKind := ""
			s.mu.RLock()
			kindOf := s.kindOf
			s.mu.RUnlock()
			if kindOf != nil {
				toolKind = kindOf(name)
			}
			s.Publish(SubagentToolEvent{
				ID: id, NodeID: nodeID, Name: name, Arguments: argsJSON,
				// Kind 来自注入的判据端口（唯一判据在 backend/tool/registry.KindOf）。
				Kind:   toolKind,
				Status: dto.ToolEventRunning, StartedAt: startedAt,
			})
			result, err := next.Execute(ctx, argsJSON)
			completed := SubagentToolEvent{
				ID: id, NodeID: nodeID, Name: name, Arguments: argsJSON,
				// Kind 与 started 帧同源同值（同一次调用的两帧同一类别）。
				Kind:   toolKind,
				Result: result, Status: dto.ToolEventSuccess, StartedAt: startedAt,
				Duration: time.Since(startedAt),
			}
			if err != nil {
				completed.Status = dto.ToolEventError
				completed.Error = err.Error()
			}
			s.Publish(completed)
			return result, err
		})
	}
}
