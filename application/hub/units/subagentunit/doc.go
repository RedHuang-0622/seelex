// Package subagentunit 的搬迁台账（M3 `wi-m3-server-narrow` 的第三刀）。
//
// 按 `docs/2026-11-09-residency-and-startup/board-migration-plan.md` §2.2 的归位表，
// `server/subagent_rpc.go` 与 `server/subsession_progress.go` 归 subagentunit。
// 本轮端到端落地的是这两条协议面上**真正属于领域的判据**（投影成什么形状），
// 而不是 handler 本身。
//
// # 这一刀搬了什么
//
//   - `server/subagent_rpc.go` 的 `nonNilSubsessions` → `projection.go` 的
//     `ListProjection`：`execution.subagent_list` 回执里"没有子进程回 `[]` 而不是
//     `null`"、且回执与索引行不共享底层数组，这两条都是投影判据（契约注释写死），
//     不是编解码。
//   - `server/subsession_progress.go` 的 `applySubsessionProgress` 内层判定 →
//     `projection.go` 的 `MergeProgress`：**幂等键 `(sub_id, seq)` 的去重方向**
//     （`seq <= 已有` 一律不动投影、空 state 不覆盖已有格）是进度的唯一语义，
//     原来写在 `Get/改/Put` 骨架的闭包里，取不出来也测不到边界。
//
// # 这一刀**没搬**什么，以及为什么（宁可少搬，不许造第二份转发层）
//
//   - 两个 handler 本身（`handleExecutionSubagentList` / `handleHostSubsessionProgress`）：
//     签名第二参是 `*connState`，要读 `s.hosts` 路由表判归属（`hostOrigin`）、
//     要 `s.sessionEntry` 取索引行、要 `s.logf` 留痕。这些是**协议处置流程 +
//     路由**，搬走就得把 conn 与索引端口倒灌进 unit。
//   - `upsertSubsessionWith` / `mergeSubsessionIdentity` / `bumpSubsessionCount`
//     （`lru_rpc.go`）：它们是索引行的 Get/改/Put 骨架与计数维护，与 `spawned`/
//     `exited` 共用同一份写入路径。只把判定交出来、骨架留在原地，才能保证
//     "进度绝不参与计数"这条不变量仍只有一个执行点。
//   - `formatProgressAt`：只用于日志格式，属传输层留痕，不是领域判据。
//
// # 反向纪律
//
// `boundary_test.go` 是机器判据：本包的直接 import 只许落在 `contract/*` 与
// `application/hub`，且**传递依赖**里不许出现 `application/hub/server`。
// 方向只有一个：server → subagentunit。
package subagentunit
