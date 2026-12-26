package assembly

import (
	"context"
	"encoding/json"
	applicationexecution "github.com/RedHuang-0622/seelex/application/execution"
	applicationtoolrecord "github.com/RedHuang-0622/seelex/application/execution/toolrecord"
	inputdispatch "github.com/RedHuang-0622/seelex/application/input/dispatch"
	limit "github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/application/prompt"
	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/kernel/state"
	"sync"
)

// serviceState is assembled from cohesive state groups. Components share the
// application lock (Core.ViewMu) where workflows must publish one coherent
// snapshot; the authoritative Snapshot and external ports live in the shared
// state kernel (Core), while each group still makes ownership and reset
// boundaries explicit.
type serviceState struct {
	*state.Core
	session.ApplicationRuntimeState
	commands        contract.CommandRegistryPort
	commandDispatch *inputdispatch.Application

	lifecycleRuntimeState
	promptRuntimeState

	// sessions 是会话域（阶段 B：会话资源唯一所有者；本状态只保留当前
	// 会话的只读视图指针 V，不再持有任何会话容器）。
	sessions *session.Domain

	// toolRecords owns the per-session accumulators, leaf stages, switch, snapshot
	// port and flush error. Host callbacks make draft and view policy explicit.
	toolRecords *applicationtoolrecord.Application
	// taskStates is the optional durable owner for the session-scoped
	// TaskRecord aggregate. nil preserves minimal-host and legacy behavior.
	taskStates applicationexecution.TaskStateStore

	// draft 是"新建会话"草稿槽位（Core.ViewMu 保护）：早分配 SID 的草稿
	// （HasSession=false，不建引擎 bundle）持有真实会话 ID 与工作区绑定；
	// 首次提交（materializeDraftSession）时消费并清空。
	draft *session.DraftSlot

	// goalContinuation 是**缓存的续跑 gate 实例**（⏸/⟳ 的写入口用它；workTableRuntime
	// 另有自己那份接线，两者都只读同一份事实源，因此行为一致）。
	// 缓存原因：写入口每次按键都现拼一遍 deps 只是白造闭包，且"同一实例"更好排查。
	goalContinuation   *applicationexecution.ContinuationApplication
	goalContinuationMu sync.Mutex

	// knobs 是 composer 底部两条**独立**拉条（推理强度 / 循环次数）的状态与判据：
	// 读数、按会话说强度租约与全部守卫都已随 M5-R-limitb 归位 `kernel/limit.Knobs`（plan §2.8）。
	// 宿主能力（视图锁、快照写面、引擎与档位读数）经 `serviceKnobsHost` 注入；
	// 加锁次序仍是 视图锁 → 组件锁（只单向），见该组件与适配的注释。
	knobs *limit.Knobs

	// permissionLegacyProfile 是旧档位值→四模式的注入映射（组合根经
	// ExternalPorts.PermissionLegacyProfile 提供唯一实现；nil = 不接受旧值）。
	permissionLegacyProfile func(raw string) (string, bool)
	memoryCommand           func(context.Context, []string) (string, error)
	dreamCommand            func(context.Context, []string) (string, error)
	turnContext             func(context.Context, string) context.Context

	// livePublishMu protects per-session live-lane failures until the next turn
	// starts. A failed tool event must not be cleared by a later event in the
	// same boundary.
	livePublishMu  sync.Mutex
	livePublishErr map[string]error

	settingsMu      sync.RWMutex
	settingsVersion uint64
	settingsValues  json.RawMessage
	settingsScopes  map[string]json.RawMessage
}

type lifecycleRuntimeState struct {
	idle     chan struct{}
	draining bool
	closed   bool
}

type promptRuntimeState struct {
	promptStack   *prompt.PromptStack
	effortManager *prompt.EffortManager
}
