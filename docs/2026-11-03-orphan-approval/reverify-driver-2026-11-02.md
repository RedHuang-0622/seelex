# 复核读数 · 孤儿审批人工处置口（`wi-p5b-orphan`，driver 独立复跑）

本文件不改代码、不改判据，只记录**本轮 driver 独立复跑**的读数（与本目录 `README.md`
里 leader 验收时的读数分开存放，便于逐项对照）。复跑发生在提交 `32a66c6e`
（`merge: wi-p5-orphan`）上的独立 worktree `seelex/driver-wi-p5b-orphan`，
时间 2026-11-02 04:19–04:21（+0800）。

## 复跑命令与结果

```text
go build ./...                                             → exit=0
go test ./contract/hub/ ./contract/dto/ ./application/hub/... \
        ./application/decision/ ./store/decision/ ./boot/ ./driver/... -count=1
  ok  github.com/.../contract/hub            2.140s
  ok  github.com/.../contract/dto            2.003s
  ok  github.com/.../application/hub         2.577s
  ok  github.com/.../application/hub/server  19.062s
  ok  github.com/.../application/decision    3.264s
  ok  github.com/.../store/decision          5.079s
  ok  github.com/.../boot                    5.157s
  ?   github.com/.../driver/hubclient        [no test files]
  ?   github.com/.../driver/port             [no test files]
go test ./test/ -run TestOrphanApprovalHumanDisposalSurface -count=1 -v
  --- PASS  4.701s
```

## 六条判据逐条对读数

现场由 `boot.RunHub` 起真板（真 store / 真事件库 / 真租约 / 真账本落点），开出三张卡后
**停掉宿主进程**，再用同一数据根起新板 —— 即「宿主已死 + 盘上未结案」。

| # | 判据 | 本轮读数（摘自上面那次 PASS 的用例输出） |
|---|---|---|
| 1 | 现场可被列出、带判定依据 | `orphan.list → 待处置 3 笔 [dec-orphan-stale dec-orphan-void dec-orphan-reattach]；已认领 0 笔；活宿主 0 个`；每行含 `开卡时间 2026-11-01T20:19:26Z（盘面 seq=1）`、`开卡宿主 sess-orp-e1-p13448-2026-11-01T20:19:26Z`、`当前活宿主=""`、`判定依据：盘上未结案=true 开卡宿主不在=true` |
| 2 | 作废后不再被挡 | `作废前 sess-orphan-void busy_reasons = [awaiting_approval]` → `作废后 busy_reasons = []`；`作废后 session.snapshot.interaction = nil` |
| 3 | 重新挂上后卡片仍可见 | `重新挂上后 session.snapshot.interaction{id=dec-orphan-reattach question="允许覆盖 dist/ 产物吗？" options=2 risk=high}`，`busy_reasons` 仍含 `awaiting_approval`（人明确要求继续等） |
| 4 | 两种处置都落账本 | 账本 `…/.seelex/decisions/ledger.jsonl` 共 4 行，其中 `id=approval-dec-orphan-void-orphan-void kind=orphan_dispose ref=approval-dec-orphan-void option=void actor=user/tui`、`id=approval-dec-orphan-reattach-orphan-reattach … option=reattach actor=user/tui`；账本里**没有** `decision` 行 |
| 5 | 无静默过期 | `dec-orphan-stale` 已开 45 天仍在清单里（`observed_at=2026-11-01T20:19:26Z`）；重启后再列它还在（`待处置 [dec-orphan-stale dec-live-card]`）；`contract/hub` 单测 `TestOrphanApprovalsNeverExpiresByAge` 覆盖 24h / 45 天 / 10 年三档 |
| 6 | 构建与相关测试 | 见上方 `go build ./... = 0` 与九个包 `ok` / `[no test files]` |

## 顺手复核的两条红线

- **不替人拍板**：`application/hub/server/orphan_rpc.go` 里作废走 `emitApprovalFact`
  的 `HostEventApprovalVoided` + 账本 `RecordOrphanDispose`（同文件 L133/L153–157），
  代码里不存在把作废写成 `approval.closed{approve|deny}` 的路径；用例对 `decision`
  行的断言为空即为证据。
- **不是裁决旁路**：开卡宿主还活着时 `orphan.dispose` 被显式拒（读数：
  `BAD_FRAME：会话 "sess-orphan-live" 的决策点 "dec-live-card" 不是孤儿：开它的宿主仍在活宿主表里（当前活宿主 1 个）`）。
- **时间不进判定**：`contract/hub/orphan.go` 的 `OrphanApprovals` 里 `now` 只写进
  `Basis.ObservedAt`；在 `contract/hub`、`application/hub/server/orphan_rpc.go`、
  `driver/hubclient/orphan.go` 全文检索 `expire / 太久 / Hour( / 24 *`，无「按时间作废」分支
  （`timeline.go` 命中的 `decodeApprovalPayload` 是解码函数，与过期无关）。

## 已知红灯（与本目录 README 一致，非本轮引入）

- `contract`: `TestBM001FileSizeBudget` — 6 个既有超预算文件（`runtime.go`、
  `runtime_role_turn.go`、`policy.go`、`worktree_manager.go`、`contract/ports.go`、
  `protocol/state.go`）。
- `contract`: `TestBM005…` — `backend/engine/assemble/runtime_tool_epoch.go` 未登记迁移归属；
  本轮复核确认该文件由 `6a118560`（`feat(context): 完成前缀L1与纪元持久化`）引入，
  与 `wi-p5-orphan` 无关。

本项未做、也不该做的：任何「开卡 N 小时自动作废」；`reattach` 之后由新宿主重问同一张卡
（属 `wi-p5-proposal` 侧，需换新的 decision_id）；GUI/TUI 的界面挂载点（本项只交驱动端口）。
