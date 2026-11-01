# 孤儿审批的人工处置口（wi-p5-orphan）

P5 的第四件。承 `wi-p4-busy-durable`（审批事实落盘）与 `wi-p5-approval-truth`
（审批事实单一真相面 + 重启重建投影）：**盘上有一笔未结案审批，而开它的那一任宿主
已经死了**。这种卡今天的状态是"看得见但谁也答不了"：

- 裁决要投给持有该决策点的宿主（`host.resolve`）——宿主没了，`interaction.answer`
  只能回 `HOST_UNREACHABLE`；
- 它永远挡住会话：`awaiting_approval` 是五条"不可淘汰"理由之一，LRU 于是永远不敢
  碰这条会话，一个死掉的决策点能把板上名额一直占住。

本项给人两条路，**并且只给人**：作废（`void`）或重新挂上（`reattach`）。

## 两条红线（判据直接测它们）

1. **不替人拍板**：作废落的是 `approval.voided` + 账本 `orphan_dispose{void}`，
   **不是** `approval.closed{approve|deny}`。人说的是"这张卡我不等了"，不是"同意"。
   账本里连一条 `decision` 行都不该出现（e2e 用例显式断言这一条）。
2. **不静默过期**：代码里没有任何"开了 N 小时就作废"的分支。`OrphanApprovals`
   收 `now` 只用来盖 `ObservedAt` 这个读数，从不拿它筛条目。判据用例专门造了一张
   **45 天前**的孤儿卡——它必须仍然列得出来，重启后也一样。

## 落点

| 层 | 落点 | 性质 |
|---|---|---|
| 契约（线上方法） | `contract/hub/methods.go`：`orphan.list` / `orphan.dispose`（v4 新增） | 方法名是身份，旧板子必须显式回 `UNKNOWN_METHOD` |
| 契约（形状 + 判定） | `contract/hub/orphan.go`：`OrphanApproval` / `OrphanBasis` / `OrphanApprovals`（纯函数） | 判定只看两条事实：盘上未结案 + 开卡宿主不在活宿主表 |
| 契约（事实） | `contract/hub/hostevents.go`：`approval.voided` / `approval.reattached` 两种 action 事实；`ApprovalEventPayload.HostUPID`（v4，记开卡那一任宿主） | 处置必须落盘，否则重启后作废过的卡会复活 |
| 契约（投影重建） | `contract/hub/timeline.go`：`BusyFacts.OpenApprovals`（开点时刻 / 落盘 seq / 开卡宿主 / 是否已认领） | 一次扫描一个真相，读面不再各自捞 |
| 板侧 | `application/hub/server/orphan_rpc.go` | **先入账、再改状态**；账本写不进去 ⇒ 整次处置失败 |
| 账本映射 | `application/decision/orphan.go` | 提案行从盘上事实重建（缺投影就标 fog，不编）；处置行**不带** `ProposalDigest` |
| 账本折叠 | `store/decision/fold.go` | `void` 才结案；`reattach` 只标"人已认领"，卡片仍在「待你拍板」列 |
| 账本词表 | `contract/dto/decision_disposition.go` | `void` / `reattach` 封闭词表（外来词当场拒收） |
| 装配 | `boot/hub_decision.go`（+ `HubOptions.OrphanLedger` / `LedgerRoot`） | 落点 `<账本根>/.seelex/decisions/ledger.jsonl`，默认取 `--store-path` 的父目录 |
| 驱动面 | `driver/port/orphan.go` + `driver/hubclient/orphan.go` | 驱动只画板子给的依据，本地不重判、不缓存清单 |

### 为什么作废要单独一种事件

`approval.closed` 携带 `option_id`，语义是"人对着选项拍了板"。作废没有选项。把它
记成 closed 就等于替人写了一票（账本上会显示有人同意/拒绝过），这是本项最不能犯
的错。所以 `approval.voided` / `approval.reattached` 是两种新的事实，`OpenBusyFacts`
把 voided 当结案（卡消失）、把 reattached 当认领（卡还在）。

### 处置口不是裁决口的旁路

开卡宿主还活着 ⇒ `orphan.dispose` 显式拒绝并把人送回 `interaction.answer`
（读数见下 §⑥）。否则"作废"就成了绕开正常审批的后门，而它原本只为"没人能答的卡"
存在。

## 判据读数（本机，`go test ./test/ -run TestOrphanApprovalHumanDisposalSurface -v`）

现场造法（不注入假端口）：`boot.RunHub` 起真板（真 store / 真事件库 / 真租约 /
真账本落点），宿主走真协议帧，驱动走真管道；开出三张卡后**宿主进程消失、板子停掉**，
再用同一数据根起新板——这就是"宿主已死 + 盘上未结案"。

```text
orphan.list → 待处置 3 笔 [dec-orphan-stale dec-orphan-void dec-orphan-reattach]；已认领 0 笔；活宿主 0 个
  孤儿 dec-orphan-void：开于 2026-11-01T19:58:44Z（盘上 seq=1），开卡宿主=sess-orp-e1-p13752-...，当前活宿主=""
    判定依据：盘上未结案=true 开卡宿主不在=true；人看到的一句话＝「盘上未结案，且这条会话当前没有任何活宿主」
  孤儿 dec-orphan-reattach：同上
  孤儿 dec-orphan-stale：开于 2026-09-17T19:58:44Z（盘上 seq=1），开卡宿主=sess-orp-e1-p13752-...，当前活宿主=""
```

| 判据 | 读数（同一次运行） |
|---|---|
| ① 现场可被列出（带判定依据） | 上面那 3 行：`OnDiskUnclosed=true`、`OpenerHostDown=true`、开卡宿主 UPID 逐字在行里、盘上 seq=1 |
| ② 作废后 `awaiting_approval` 消失 | 作废前 `busy_reasons = [awaiting_approval]` → 作废后 `busy_reasons = []`；`session.snapshot.interaction = nil` |
| ③ 重新挂上后卡片仍在 | `interaction{id=dec-orphan-reattach question="允许覆盖 dist/ 产物吗？" options=2 risk=high}`；`busy_reasons` 仍含 `awaiting_approval`（人明确要求它继续等） |
| ④ 两种处置都落账本 | `ledger.jsonl` 共 4 行，其中两条 `orphan_dispose`：`id=approval-dec-orphan-void-orphan-void kind=orphan_dispose ref=approval-dec-orphan-void option=void actor=user/tui reason="宿主已经死了，这张卡我不等了"`；`id=approval-dec-orphan-reattach-orphan-reattach ... option=reattach actor=user/tui`。账本里**没有** `decision` 行 |
| ⑤ 无静默过期 | `dec-orphan-stale` 已开 45 天仍在清单里；重启后再列一次，它还在；`contract/hub` 单测把"10 年后"也跑了一遍 |
| ⑥ 不是裁决旁路 | 宿主活着时：`BAD_FRAME：会话 "sess-orphan-live" 的决策点 "dec-live-card" 不是孤儿：开它的宿主仍在活宿主表里（当前活宿主 1 个）` |
| 重启后不回退 | 待处置 `[dec-orphan-stale dec-live-card]`、已认领 `[dec-orphan-reattach]`；作废过的卡没复活；重新挂上的卡仍在 `session.snapshot.interaction` 里 |

配套单测：

```text
go test ./contract/hub/ -run 'TestOrphan|TestOpenBusyFactsHonors' -count=1   ok
  （需要两条事实才判孤儿、45 天/10 年都还在、老数据按期号判、void 让卡彻底消失、
    reattach 只标认领、处置结论词表封闭）
go test ./store/decision/ -count=1                                            ok
  （reattach 不算结案且仍在「待你拍板」列；认领后仍可 void；词表外结论当场拒收）
go test ./application/decision/ -count=1                                      ok
  （投影缺失标 fog 不编内容；处置行不带 digest；已有提案行时只追加处置行）
```

构建/回归：

```text
go build ./... = 0
go vet ./... = 0
go test ./contract/hub/ ./contract/dto/ ./application/hub/... ./application/decision/ \
        ./store/decision/ ./boot/ ./driver/... ./test/ -count=1
```

## 协议版本：3 → 4

升版理由只有"新增"，依旧只加不删：

- 两个新方法名 `orphan.list` / `orphan.dispose`（旧板子只能回 `UNKNOWN_METHOD`；
  让它显式回错，而不是把"没人管"读成"没有孤儿"）；
- `ApprovalEventPayload` 新增**可选** `host_upid`（孤儿判定要能指名"谁的卡"；
  缺席的老数据按期号判，判据写在 `openerHostDown` 里）；
- 两条新的事实 kind `approval.voided` / `approval.reattached`。
- 帧头、身份字段、13 个协议错误码零改动；旧版本握手仍一律 `VERSION_UNSUPPORTED`。

## 明确没做的（留给兄弟项，别当成漏项）

- **自动结案**：一条都没有，也不该有（见红线 2）。
- **孤儿卡的"重新问一次"**：`reattach` 只把卡挂回去并申请拉起宿主（本板没装
  启动器时如实写进回执：`rewoken=false`）；"让新宿主重新问出同一张卡"是 `wi-p5-proposal`
  那一侧的事（提案扩字段后要换新卡片 = 新 decision_id）。
- **GUI / TUI 的按钮**：本项只交驱动端口（`driver/port/orphan.go`）与客户端，
  界面挂载点由前端项接（同 `wi-p4-tui-swap` 的分工）。
- **账本里没有提案行时的"信息面保真"**：重建的提案行来自盘上 `approval.opened`
  载荷；老数据没带投影时只能标 fog 占位（不猜问题、不猜选项）。

## 已知红灯（接手时就在，不是本轮引入）

- `contract`: `TestBM001FileSizeBudget` —— 6 个既有超预算文件（`runtime.go`、
  `runtime_role_turn.go`、`policy.go`、`worktree_manager.go`、`contract/ports.go`、
  `protocol/state.go`）。本轮新增文件全部在 500 行预算内。
- `contract`: `TestBM005…` —— `backend/engine/assemble/runtime_tool_epoch.go` 未登记
  迁移归属（由 `6a118560` 引入）。
