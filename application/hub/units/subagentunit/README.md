# subagentunit —— 子代理投影单元的板侧实现

`application/hub/units` 下的第三个 unit（`wi-m3-server-narrow` 立包）。按
`docs/2026-11-09-residency-and-startup/board-migration-plan.md` §2.2 的归位表，
`server/subagent_rpc.go` 与 `server/subsession_progress.go` 归 subagentunit。

本轮先落地这两条协议面上**真正属于领域的判据**（投影成什么形状），handler 本身仍留在
`application/hub/server`——它们要读路由表、要 `*connState`，那是协议处置流程。

## 这个包里有什么

| 文件 | 职责 |
|---|---|
| `projection.go` | `ListProjection`（`execution.subagent_list` 回执形状：空集合回 `[]`、与索引行不共享底层数组）与 `MergeProgress`（`(sub_id, seq)` 幂等方向：`seq <= 已有` 一律不动，空 `state` 不覆盖已有阶段） |
| `boundary_test.go` | 边界门禁：本 unit 只许依赖 `contract/*` 与 `application/hub`，传递依赖里不许出现 `application/hub/server` |
| `projection_test.go` | 上面两条判据的回归用例（重投/乱序旧帧/空 state/副本隔离） |
| `doc.go` | 包级搬迁台账：这一刀搬了什么、**没搬**什么以及为什么 |

## 口径

- **不建第二份索引**：列表与进度都读索引行里的同一份 `Subsessions` 摘要投影；
  unit 只决定"投影成什么形状"，不持有索引。
- **进度不参与计数**：`SubsessionCount` 只由 `spawned`/`exited` 的 ±delta 维护
  （`server/lru_rpc.go`）；`MergeProgress` 一个字都不碰计数，也不需要索引骨架。
- **去重键只有一处口径**：`(sub_id, seq)`；`seq <= 已有` 是重投**或**乱序旧帧，
  两者同一个处置方向（进度只有"最新一格"的语义），实现只在 `projection.go`。

## 测试

```bash
go test ./application/hub/units/subagentunit/ -count=1
```

`projection_test.go` 覆盖空集合投影、副本隔离、重投与乱序丢弃、空 state 保留阶段；
`boundary_test.go` 是结构门禁，改目录结构时先看它。
