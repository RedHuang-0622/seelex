// Package continuation 是自动续跑的装配件（docs/arch/goal-auto-continue.md §2.8.8）。
//
// 它是应用装配层的一个子包：装配根只负责把既有组件作为**端口值**交进来，判据与
// 决策全部留在 application/execution，事实源留在各自的域（kernel/task 的会话活状态、
// application/goal 的 goal 栈、会话域的取消面、角色子会话目录）。
//
// 为什么要落在这里而不是直接写在装配根里：装配层规模预算只许持平或下降；把
// "哪些事实按什么形状喂给续跑门"这一层搬出根包，根包只留一行调用。
package continuation

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/execution"
	taskcontext "github.com/RedHuang-0622/seelex/application/execution/taskcontext"
	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// Ports 是装配根交出的事实源（缺一项 = 该判据不成立，从不默认放行）。
type Ports struct {
	// Tasks 持有会话粒度的续跑活状态与上一回合终态/requestID。
	Tasks *taskcontext.Coordinator
	// Goals 是层一（goal 栈）读面（application/goal.Application）。
	Goals execution.ContinuationGoalPort
	// Sessions 是会话域：push 通道的**真实取消面**，也是"在飞 role/teammate 回合"
	// 唯一可信的枚举来源（见下面对 RoleSessions 的说明）。
	Sessions *sessionstate.Domain
	// RoleSessions 是角色会话的**存储读面**（审计/草稿/快照用）。
	//
	// 它不再作为 push 通道的中断对象来源：`ListRoleSessions` 返回的是
	// `role_<hash>/goal_<hash>` 目录名（`store/role` 的路径规则，哈希不可逆），
	// 与执行面使用的 role session ID 不是同一个东西——拿它当 children 会让中断
	// 永远匹配不到在飞回合。保留字段是因为装配根仍按既有形状注入，且读面本身
	// 有其它消费者。
	RoleSessions contract.RoleSessionsPort
	// Idle 复用装配侧既有的 async 触发 idle 判据（不造第二份）。
	Idle func(sessionID string) bool
	// Submit 与 CompletionApplication 走同一条提交通道。
	Submit func(ctx context.Context, sessionID, prompt string) error
	// Audit 把续跑 pause/continue/resume 写入 goal 审计账。
	Audit func(sessionID string, entry execution.ContinuationAudit)
}

// New 组装续跑 gate（开关读 limits.continuation：零值 = 关）。
func New(ports Ports) *execution.ContinuationApplication {
	// push 通道的子会话来源 = 会话域的**活登记表**（不是存储目录名）。这样
	// "枚举到的 ID" 与 `CancelRunningTurns` 查的键同源，空闲角色不在表里。
	var children func(string) ([]string, error)
	if ports.Sessions != nil {
		children = func(mainSessionID string) ([]string, error) {
			return ports.Sessions.LiveRoleTurnIDs(mainSessionID), nil
		}
	}
	deps := execution.ContinuationHostDeps{
		Goals:       ports.Goals,
		SessionIdle: ports.Idle,
		Submit:      ports.Submit,
		Interrupt: execution.InterruptChildSessions(children, func(sessionIDs []string) []string {
			return sessionstate.CancelRunningTurns(ports.Sessions, sessionIDs)
		}),
		Audit:  ports.Audit,
		Limits: func() limit.ContinuationLimits { return applicationpolicy.Get().Continuation },
	}
	// Tasks 是可缺省的事实源：typed nil 指针塞进接口会变成"非 nil 的空实现"，
	// facts 里直接解引用就会 panic（部分装配/测试基座）。缺省 = 该判据不成立。
	if ports.Tasks != nil {
		deps.State = ports.Tasks
		deps.Turns = ports.Tasks
	}
	return execution.NewContinuationHost(deps)
}
