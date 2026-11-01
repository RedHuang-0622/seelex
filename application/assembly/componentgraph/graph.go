// Package componentgraph 承载**装配完成后对外可见的组件图投影**类型。
//
// 落点沿革（2026-11 P6 预算收口）：这批类型原本与映射函数一起住在
// `application/assembly/components.go`。它们只是"装配结果长什么样"的声明面
// —— 每个字段都是别的 application 子域对象或 contract 端口，不持有 Service、
// 不参与装配 —— 却让母包的生产代码一直顶在行数预算上。把声明面挪到本包后，
// 母包只剩一个 `ComponentsFor` 映射函数（唯一胶水），谁拥有这张图也一目了然：
// 装配根负责**填**，前端装配层（boot）与测试负责**读**。
//
// 本包刻意只依赖其它 application 子域与 contract/kernel 端口，不反向依赖
// `application/assembly`（导入方向单一，无环）。
package componentgraph

import (
	"sync"

	applicationadmin "github.com/RedHuang-0622/seelex/application/admin"
	applicationscheduler "github.com/RedHuang-0622/seelex/application/admin/scheduler"
	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	conversationcontext "github.com/RedHuang-0622/seelex/application/conversation/context"
	applicationedit "github.com/RedHuang-0622/seelex/application/conversation/edit"
	conversationsearch "github.com/RedHuang-0622/seelex/application/conversation/search"
	applicationexecution "github.com/RedHuang-0622/seelex/application/execution"
	subagentview "github.com/RedHuang-0622/seelex/application/execution/subagentview"
	applicationtable "github.com/RedHuang-0622/seelex/application/execution/table"
	task_context "github.com/RedHuang-0622/seelex/application/execution/taskcontext"
	applicationtoolhooks "github.com/RedHuang-0622/seelex/application/execution/toolhooks"
	applicationtoolrecord "github.com/RedHuang-0622/seelex/application/execution/toolrecord"
	applicationgoal "github.com/RedHuang-0622/seelex/application/goal"
	applicationhistory "github.com/RedHuang-0622/seelex/application/history"
	applicationinput "github.com/RedHuang-0622/seelex/application/input"
	applicationlifecycle "github.com/RedHuang-0622/seelex/application/lifecycle"
	applicationobservability "github.com/RedHuang-0622/seelex/application/observability"
	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	applicationprompt "github.com/RedHuang-0622/seelex/application/prompt"
	applicationreference "github.com/RedHuang-0622/seelex/application/reference"
	applicationreview "github.com/RedHuang-0622/seelex/application/review"
	applicationsession "github.com/RedHuang-0622/seelex/application/session"
	applicationsessionhistory "github.com/RedHuang-0622/seelex/application/session/history"
	applicationsessionquery "github.com/RedHuang-0622/seelex/application/session/query"
	sessionresidency "github.com/RedHuang-0622/seelex/application/session/residency"
	sessionruntime "github.com/RedHuang-0622/seelex/application/session/runtime"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	applicationworkspace "github.com/RedHuang-0622/seelex/application/workspace"
	switchworkspace "github.com/RedHuang-0622/seelex/application/workspace/switch"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/kernel/board"
)

type Components struct {
	Admin        AdminComponents
	Conversation ConversationComponents
	Session      SessionComponents
	Execution    ExecutionComponents
	Workspace    WorkspaceComponents
	Policy       PolicyComponents
	Runtime      RuntimeComponents
}
type AdminComponents struct {
	Account     *applicationadmin.AccountApplication
	Goal        *applicationgoal.Application
	GoalRuntime *applicationgoal.Coordinator
	Review      *applicationreview.Application
	Perf        *applicationobservability.PerfApplication
}
type ConversationComponents struct {
	Unified          *applicationconversation.UnifiedApplication
	Queue            *applicationconversation.QueueApplication
	Stream           *applicationconversation.StreamRuntime
	Input            contract.InputDispatcher
	Submission       *applicationinput.SubmissionApplication
	Completion       *applicationinput.Application
	Context          *conversationcontext.EngineCoordinator
	ProviderRecovery *conversationcontext.RecoveryApplication
	Compaction       *conversationcontext.Application
	CompactionGate   *conversationcontext.CompactionGate
	ContextHistory   *conversationcontext.EngineHistoryCoordinator
	History          *applicationhistory.Application
	HistorySearch    *conversationsearch.Application
	EditFork         *applicationedit.EditApplication
	Annotation       *applicationedit.AnnotationApplication
	TurnStart        *applicationconversation.TurnStartApplication
	TurnBudget       *applicationconversation.TurnBudgetFinalizerApplication
	PromptStack      *applicationprompt.PromptStack
	Prompts          *applicationprompt.Coordinator
	TurnProjection   *applicationtoolhooks.ProjectionApplication
	Reference        *applicationreference.Application
}
type SessionComponents struct {
	Query                *applicationsessionquery.Application
	Interaction          *applicationsession.InteractionApplication
	InteractionObserver  *applicationsession.InteractionObserverApplication
	Fork                 *applicationsession.ForkApplication
	Submit               *applicationsession.SubmitApplication
	Archive              *applicationsession.ArchiveApplication
	Delete               *applicationsession.DeleteApplication
	DraftEntry           *applicationsession.DraftEntryApplication
	DraftSubmission      *applicationsession.DraftSubmissionApplication
	DraftMaterialization *applicationsession.DraftMaterializationApplication
	Lifecycle            *applicationsession.LifecycleApplication
	Meta                 *applicationsession.MetaApplication
	Resume               *applicationsession.ResumeApplication
	SSH                  *applicationsession.SSHApplication
	Release              *applicationsession.ReleaseApplication
	HistoryRuntime       *applicationsessionhistory.Runtime
	Domain               *sessionstate.Domain
	Residency            *sessionresidency.Runtime
	Runtime              *sessionruntime.Coordinator
	View                 *view_state.Coordinator
	Snapshot             *view_state.SnapshotApplication
}
type ExecutionComponents struct {
	WorkItem         *applicationexecution.WorkItemApplication
	RoleActivity     *applicationexecution.RoleActivityApplication
	ProjectBoard     *applicationexecution.ProjectBoardApplication
	ProjectBoardSink *ProjectBoardSinkPort
	WorkTable        *applicationtable.Runtime
	Subagent         *applicationexecution.SubagentApplication
	SubagentView     *subagentview.Coordinator
	Tasks            *task_context.Coordinator
	TerminalHandler  *task_context.TerminalHandlerApplication
	ToolRecords      *applicationtoolrecord.Application
}
type WorkspaceComponents struct {
	Projects *applicationworkspace.Application
	Switch   *switchworkspace.UseCase
}
type PolicyComponents struct {
	Switch        *applicationpolicy.SwitchApplication
	Role          *applicationpolicy.RoleApplication
	RoleSessions  contract.RoleSessionsPort
	EffortManager *applicationprompt.EffortManager
	Knobs         *applicationpolicy.Knobs
}
type RuntimeComponents struct {
	Runtime          *applicationadmin.RuntimeApplication
	Commands         contract.CommandRegistryPort
	Scheduler        *applicationscheduler.SchedulerApplication
	ScheduledRun     *applicationscheduler.RunApplication
	ScheduledSession *applicationscheduler.SessionApplication
	Lifecycle        *applicationlifecycle.Application
	FaultGuard       *applicationlifecycle.FaultGuardApplication
}

// ProjectBoardSinkPort 是项目看板订阅口（board.ProjectBoardSink）的**可变槽位**：
// 装配期交接一次、此后每回合读一份（读多写一，单独一把锁，不碰 Core.ViewMu）。
// 注入走组件自己的 Store 方法，不再由装配快照携带一份闭包。
//
// 它跟组件图其余部分同寿命、同所有权（`Execution.ProjectBoardSink` 就是它），
// 所以随组件图声明面一起住在本包；装配根只负责在装配期 new 一个空槽位。
type ProjectBoardSinkPort struct {
	mu   sync.RWMutex
	sink board.ProjectBoardSink
}

func (port *ProjectBoardSinkPort) Store(sink board.ProjectBoardSink) {
	port.mu.Lock()
	port.sink = sink
	port.mu.Unlock()
}

// Load 返回当前订阅口（未注入时 nil）。装配根每回合读一次；槽位本身可能
// 尚未装配（Service 零值/测试基座），因此对 nil 接收者也返回 nil。
func (port *ProjectBoardSinkPort) Load() board.ProjectBoardSink {
	if port == nil {
		return nil
	}
	port.mu.RLock()
	defer port.mu.RUnlock()
	return port.sink
}
