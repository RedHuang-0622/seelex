# store/pointer

## 生态位

会话指针核（store 机制包，位于 `store/pointer`）：指针记录、封闭的状态与操作词表、结构性拒绝码、
规整与折叠（`Normalize*` / `FoldPointers`），以及全仓**唯一**的管辖权判定链
`AuthorizePointerOp`。

设计来源：`docs/2026-12-12-child-session-management/plan.md` §4.4 B2-1（由 `store/dot`
原样下沉，行为零变化）；指针模型见 `docs/arch/dots-storage-jurisdiction.md` §1.3 / §2.4。

主要调用方：`store/dot`（Dot 会话指针的追加式账本与所有权 KV，落
`dots/<owner>/dots_pointer.jsonl`）与 `store/sessiontopology`（会话拓扑表的指针行，
两侧复用同一份词表与判定链）——后者正是把它从 `store/dot` 下沉出来的原因。

## 职责与非职责

**做**：

- 定义 `Pointer` 记录与 `active` / `end` / `orphan` / `session_gone` 封闭状态词表；
- 定义操作词表（`start` / `continue` / `end` / `delete` / `share` / `revoke`）与
  guest 授权词表（仅 `continue` / `end`，结构性禁止 `delete`）；
- 校验并规整指针与授权表（`NormalizePointer` / `NormalizeGrants` / `NormalizeGrantOps`）；
- 把追加式账本行折叠为 `ptr_id → 最新 Pointer`（`FoldPointers`）；
- 回答「这个调用方能不能对这条指针做这个操作」（`AuthorizePointerOp`）。

**刻意不做**：

- 不落盘、不认任何路径或文件格式：按 Dot 归属的账本与 KV 在 `store/dot`；
- 不认识 Dot、会话、角色等领域概念：调用方只传 `caller` 标识、`*Pointer` 与 `op`；
- 不产生审批卡：越权一律返回 `*JurisdictionError`（结构性拒绝）；
- 不 import 根 `store`、任何领域包、Application 或 Backend。

## 目录结构

| 文件 | 职责 |
|---|---|
| `pointer.go` | `Pointer` 记录、状态 / 操作 / 授权 / 拒绝码词表、`JurisdictionError`、`Normalize*`、`FoldPointers`、`AuthorizePointerOp` |
| `pointer_test.go` | 12 格判定矩阵（owner × guest × 无指针 × continue/end/delete/share）、grants 封闭词表、账本折叠、深拷贝 |

## 核心实现

- `Pointer{ID, SessionID, WorkspaceID, Owner, Grants, State, CreatedAt, UpdatedAt}`；
  `Grants` 是 `guest → []op`。`Clone` 深拷贝（调用方改副本不污染内部状态）。
- `HasGrant(guest, op)` 只认封闭词表内的动作；传入 `delete` 恒为 false。
- `NormalizeGrantOps` 去重并排序，空列表、`delete` 与未知动作显式报错；
  `NormalizeGrants` 另拒绝空 guest 与「owner 出现在 grants 里」；
  `NormalizePointer` 去首尾空白并要求 `id` / `session_id` / `owner` 非空、状态在词表内。
- `FoldPointers` 逐行 `NormalizePointer` 后按 `ID` 覆盖；后续行缺 `CreatedAt` 时沿用
  首次登记时间。
- `AuthorizePointerOp(caller, ptr, op)` 的分支顺序：
  1. `ptr == nil` 或调用方为空 → `not_in_jurisdiction`；
  2. `delete`：非 owner → `guest_cannot_delete`；`orphan` / `session_gone` 或非
     `active` / `end` → `pointer_not_active`；
  3. `start` / `continue` / `end`：`orphan` / `session_gone` → `pointer_not_active`；
     非 `active` 且不是 `end` → `pointer_not_active`；owner 放行；有对应 grant 放行；
     否则 `not_in_jurisdiction`；
  4. `share` / `revoke`：非 owner → `not_in_jurisdiction`；非 `active` →
     `pointer_not_active`；
  5. 未知操作 → `not_in_jurisdiction`。
- `JurisdictionCodeOf(err)` 用 `errors.As` 从错误链提取拒绝码；非管辖权拒绝返回空串。

## 数据流与生命周期

调用方从自己的账本读出一行 `Pointer` → 经 `FoldPointers` 得到最新状态 →
调 `AuthorizePointerOp` 判定 → 放行则由调用方追加下一行账本（状态或 `Grants` 的变更
都是追加一行新记录）。指针核自身无状态、无 IO、无 goroutine。

## 依赖方向

只依赖标准库与 `store/root`（仅 `RandomID`，供 `NewPointerID` 盖章）。
禁止 import 根 `store`、`store` 领域包、Application、Backend。

不放 `store/internal/` 的原因（2026-12-12 用户裁决）：板侧 `boot/hubapp` 必须直接
引用判定链且不许留转发层，而 internal 包只有 `store/...` 能 import。因此本包靠
门禁而非编译器守住边界：`store/pointer` 不 import 根 `store` 或任何领域包。

## 并发、存储与错误语义

- 纯函数、无共享状态，并发调用安全；加锁与写序由调用方（`store/dot.PointerStore`）负责。
- 校验失败返回 error 且不返回半份规整结果；读旧文件必须可读——不要往 `Normalize*`
  里加业务拒绝时机。
- 错误文本前缀沿用下沉前的 `store/dot: `（B2-1 要求行为逐字不变）；调用方只应依赖
  `JurisdictionError.Code`，不应匹配错误文本。

## 扩展方式

- 新增状态或操作：先在词表常量加字面量，再同步收紧 `IsKnownPointerState` /
  `IsKnownGrantOp` 与 `AuthorizePointerOp` 的分支，并补判定矩阵一格。
- 新的持有方（如会话拓扑表）直接 import 本包复用词表与判定链，**不许抄第二份**；
  它自己的落盘格式留在它自己的领域包。
- 判定链必须全仓唯一：`e2e/child_session_gate_test.go` 的
  `TestPointerJudgmentChainIsSingle` 钉住「只有一处定义，且在本包」。

## Review 指南

- `AuthorizePointerOp` 是否仍只有这一处定义？调用点有没有就地内联「owner 或 grant」判断？
- 新增分支是否保持了拒绝码优先级（`delete` 对 guest 先报 `guest_cannot_delete`，
  再看指针状态）？
- 有没有人把路径、文件名、锁或写序带进本包？
- 词表常量与 `IsKnown*` 是否同步变化？

## 测试与验证

```text
go test ./store/pointer/ ./store/dot/ -count=1
go test ./e2e/ -run 'PointerJudgment' -count=1 -v
grep -rn "func AuthorizePointerOp" store     # 只许命中 store/pointer
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### consistency_test.go

- `func dotPointer(t *testing.T, input consistencyInput) pointer.Pointer` — dotPointer 走 Dot 指针语义：按输入在追加式账本上真实执行 Register / Share / End，
- `func sessionPointer(t *testing.T, input consistencyInput) sessiontopology.Topology` — sessionPointer 走会话指针语义：同一份输入写成上级拓扑表里的指针行并落盘，
- `func (input consistencyInput) granted() bool`
- `func TestDotAndSessionPointersReachTheSameVerdict(t *testing.T)` — TestDotAndSessionPointersReachTheSameVerdict 逐格比对两种持有方语义下的判定链结论。
- `func TestSessionPointerAuthorizeUsesTheKernelRefusals(t *testing.T)` — TestSessionPointerAuthorizeUsesTheKernelRefusals 钉住会话侧入口不另造拒绝：

### pointer.go

- `func (e *JurisdictionError) Error() string`
- `func (e *JurisdictionError) JurisdictionCode() string` — JurisdictionCode 返回结构性拒绝码（结构满足 apphub.DotJurisdictionRefusal）。
- `func JurisdictionCodeOf(err error) string` — JurisdictionCodeOf 从错误链中提取管辖权拒绝码；不是管辖权拒绝则返回空串。
- `func NewPointerID() string` — NewPointerID 生成一条指针 ID（写侧盖章）。
- `func IsKnownPointerState(state string) bool` — IsKnownPointerState 判断状态是否在封闭词表内。
- `func IsKnownGrantOp(op string) bool` — IsKnownGrantOp 判断授权动作是否在封闭词表内（仅 continue / end，绝不含 delete）。
- `func (p Pointer) HasGrant(guestDotID, op string) bool` — HasGrant 检查 guestDotID 是否被授予指定 op（仅认封闭词表内动作）。
- `func (p Pointer) Clone() Pointer` — Clone 深拷贝 Pointer（避免调用方修改 Grants map 污染内部状态）。
- `func NormalizeGrantOps(ops []string) ([]string, error)` — NormalizeGrantOps 校验并归一单个 guest 的授权列表（封闭词表，显式拒绝 delete）。
- `func NormalizeGrants(owner string, raw map[string][]string) (map[string][]string, error)` — NormalizeGrants 校验并规整整张授权表。
- `func NormalizePointer(p Pointer) (Pointer, error)` — NormalizePointer 校验并规整单条指针记录。
- `func FoldPointers(rows []Pointer) (map[string]Pointer, error)` — FoldPointers 将追加式账本行按顺序折叠为 ptr_id → 最新 Pointer 映射。
- `func AuthorizePointerOp(callerDotID string, ptr *Pointer, op string) error` — AuthorizePointerOp 是全仓**唯一**的 Dot 会话管辖权判定链（§1.3）。

### pointer_test.go

- `func TestPointerAuthorizationMatrix12Cells(t *testing.T)` — TestPointerAuthorizationMatrix12Cells —— 行为矩阵（§4.1）：
- `func TestNormalizeGrantsRejectsDeleteAndUnknownOps(t *testing.T)` — TestNormalizeGrantsRejectsDeleteAndUnknownOps 钉 grants 封闭词表：
- `func TestFoldPointersKeepsFirstCreatedAtAndRejectsUnknownState(t *testing.T)` — TestFoldPointersKeepsFirstCreatedAtAndRejectsUnknownState 钉账本折叠：
- `func TestCloneDetachesGrantsMap(t *testing.T)` — TestCloneDetachesGrantsMap 钉深拷贝：改副本的 grants 不污染原记录。
