## 生态位

`continuation` 是**自动续跑**的装配件：把装配根手里已有的事实源按续跑门需要的形状交出去，自己不做任何判定。唯一调用方是装配根的 `application/assembly/async_completion.go`（`Service.continuationGate`），它每次需要 gate 时调一次 `New`。设计口径见 [`docs/arch/goal-auto-continue.md`](../../../docs/arch/goal-auto-continue.md) §2.8.8。

## 职责

- 声明 `Ports`：续跑门要读/写哪些事实源（活状态、goal 栈、会话取消面、角色子会话目录、idle 判据、提交通道、审计账）。
- 把 `Ports` 翻译成 `execution.ContinuationHostDeps`，并保证缺项时**不默认放行**。
- 把「会话粒度的取消」接到既有取消面（`sessionstate.CancelRunningTurns`），而不是自己造一份运行中回合表。

## 非职责

- 不判定「该不该续跑」：判据与决策全在 `application/execution`（`ContinuationApplication` / `ContinuationHost`）。
- 不持有状态、不写盘、不发请求：一次 `New` 只返回一个 gate 值。
- 不解释限流/次数口径：`limits.continuation` 原样从 `application/policy` 读出后交出去，零值就是「关」。

## 文件

| 文件 | 职责 |
|---|---|
| `assembly.go` | 唯一文件：`Ports`（事实源清单）+ `New`（装配一次性完成） |

## 核心类型

- `Ports.Tasks`（`*taskcontext.Coordinator`）：会话活状态与上一回合终态 / requestID。
- `Ports.Goals`（`execution.ContinuationGoalPort`）：层一 goal 栈读面。
- `Ports.Sessions`（`*sessionstate.Domain`）：push 中断的真实取消面。
- `Ports.RoleSessions`（`contract.RoleSessionsPort`）：角色/teammate 子会话目录，是「中断谁」的来源。
- `Ports.Idle`：复用装配侧既有的 async idle 判据，不造第二份。
- `Ports.Submit`：与 CompletionApplication 同一条提交通道。
- `Ports.Audit`：续跑的 pause / continue / resume 写进 goal 审计账。

## 数据流

```text
limits.continuation (零值=关) ─┐
Ports.Tasks/Goals/Sessions ────┼─> continuation.New ─> execution.ContinuationHostDeps ─> ContinuationApplication
Ports.Idle / Submit / Audit ───┘        中断对象 = RoleSessions.ListRoleSessions ─> sessionstate.CancelRunningTurns
```

## 依赖方向

允许：`application/execution`、`application/execution/taskcontext`、`application/policy`、`application/session/state`、`contract`、`kernel/limit`。

禁止：被 `application/execution` 反向 import（判定层不许认识装配层）；不 import `store`、`backend`、`boot`。本包存在的原因之一就是装配根有规模预算——把这一层搬出根包，根包只留一行调用。

## 并发与错误语义

- `New` 不启动 goroutine、不开连接，可以在任意时刻在装配合成阶段调用。
- `Ports.RoleSessions` 为 nil 时退化成「没有子会话」，不 panic（该判据不成立）。
- 中断只经 `sessionstate.CancelRunningTurns`：本包不自己维护「哪些回合在跑」，否则会出现第二份真相。
- 开关关闭时 gate 存在但不动作——「关」是配置事实，不是装配缺项。

## 扩展方式

新增一条续跑判据所需的事实，先加到 `Ports`（带 doc 注释说明谁是事实源），再在 `New` 里映射到 `ContinuationHostDeps` 的对应字段；判定代码仍写在 `application/execution`。若某个事实在装配根里只有进程内视图，别把它塞进这里当参数——那是把状态机搬进装配件。

## Review 指南

- 有人在这个文件里写 `if ... return true` 的业务判定，就是分层塌了（本包只做形状翻译）。
- 新增 `Ports` 字段必须回答：这个事实的 owner 是谁？拿不到时缺省是「判据不成立」还是「放行」？后者一律不通过。
- 提交通道必须是同一条：另开一条会让续跑消息与用户消息走不同的记账路径。

## 测试与验证

```text
go build ./...
go test ./application/assembly/... -count=1
```

装配形状的集成判据在 `application/assembly/integration/goal_continuation_wiring_test.go`。
