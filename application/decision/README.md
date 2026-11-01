# application/decision

## 定位

把**真实审批记录**（`contract.ApprovalRequest` + 决议）映射成决策账本条目
（`contract/dto.DecisionEntry`）。这是 `docs/arch/hitl-control-plane.md` §5 H3
「决策账本」在应用层的适配口，不是第二套审批：待批集合仍归 `ApprovalBroker`。

## 为什么在这里而不在 store

`store/**` 的依赖闭包只许向下（`e2e/store_boundary_test.go` 的 I6），而审批形状
在 `contract` 根包、它自带 `kernel/event` 这条边。底座一旦 import 它，依赖方向就
倒过来了。于是职责三分：

| 包 | 管什么 | 不碰什么 |
|---|---|---|
| `store/decision` | 追加落盘、折叠、派生件（审计清单 / 待拍板列） | 不认识审批 |
| `application/decision`（本包） | 审批记录 → 账本条目的映射与字段推导 | 不碰盘、不结案 |
| 装配侧（后续 `boot` 回调） | `ApprovalBroker.SetObserver` 时调本包 + `store/decision.Append` | 不改审批判定 |

## 职责（不做什么）

- 映射是**纯函数**：不读盘、不取当前时间（`ApprovalMeta.At` 必须显式给）、
  不改任何审批/权限判定。
- 不替人拍板：`FromApproval` 只开决策点（proposal）；结案（decision）必须由
  `FromApprovalDecision` 带上人的选项与理由。
- 不给影响面编数：契约里缺的（意图 / 影响面 / 可逆性 / 证据）由调用方经
  `ApprovalMeta` 从客观事实填；填不到就 `unknown`，并在证据里补一条 `fog` 级
  说明"这一格是推测"。`Risk`（low/medium/high）只是**操作风险档**，退化用它当
  上界近似时必须有痕。

## 关键事实

- 条目 ID：`ProposalID(approvalID)` / `DecisionID(proposalID)`。同一张卡片被更正
  后指纹会变，结案会被账本拒绝，必须用**新的审批**重新问人（因此拿到新 ID）。
- `ProposalDigest` 只取信息面（问题 / 选项 / 证据 / 影响 / 可逆性 / 会话），
  不含时间与主体：同一个人晚 5 秒看到同样的信息，指纹必须一样。
- 选项从 `request.Options` 逐项搬运；没有选项的审批不构成决策点（`Validate` 拒）。

## 两个文件、两种来源

- `approval.go`：真实审批记录（`contract.ApprovalRequest`）→ 决策点 / 结案。
- `checkpoint.go`：`checkpoint.LedgerEntry`（回退动作）→ **两行**：恢复点坐标
  （`checkpoint`）+ 回退裁决（`rollback`，Ref 指向那个点）。`CheckpointRecorder`
  实现 `checkpoint.Recorder`，是本包替掉 checkpoint 过渡账本
  （`.seelex/decisions/ledger.jsonl`）的接入口——装配只需一行：

  ```go
  checkpoint.Service{Recorder: decision.CheckpointRecorder{Ledger: storedecision.NewLedger(root)}}
  ```

  同一个点被回退两次时不重复开点，但每次回退各留一行。

## 怎么验证

```text
go test ./test -run TestDecisionLedgerReconcilesRealApproval -v
```

那条用例开的是**真审批**（`ApprovalBroker.Request` → 真待批卡片 → `Resolve` 结案），
映射后落进真账本，再把磁盘上的每一行与审批记录逐字段对账（用例会打印 ✔ 对账表）。

## Review 指引

- 契约扩字段（H0 / `wi-p5-proposal`）后，`approvalImpact` 的退化分支必须删掉，
  改成直接取显式影响面；退化留着就等于默许"用操作风险冒充影响面"。
- 本包不得 import `store/**`（`application/testdata/application_wide_dependency_budget.json`
  的 concrete dependency 预算为 0）。
