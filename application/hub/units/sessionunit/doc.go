// Package sessionunit 的搬迁台账（W3 units 分包的第一刀）。
//
// # 这一刀搬了什么
//
// 按 `docs/2026-11-09-residency-and-startup/board-migration-plan.md` §2.2 的归位表，
// sessionunit 承接 `application/session/*` 的**会话驻留**（hot/restoring/cold）判据。
// 本轮端到端落地的是"驻留事实"这一整块：
//
//   - `server/busy_restore.go`  → **整文件搬走**（`busy_facts.go`：未结案事实的
//     落盘、重建与读数。原文件已删）。
//   - `server/lru.go` 的 busy 记账簇 → 搬走（`residency.go`：五条"不可淘汰"理由的
//     记账、durable 身份、词表顺序与去重、未知理由的保守方向）。
//   - `server/read_rpc.go` 的待批卡投影簇 → 搬走（`residency.go`：`PendingPrompt`
//     取哪一张是按 ID 字典序，可复现）。
//
// # 这一刀**没搬**什么，以及为什么（宁可少搬，不许造第二份转发层）
//
//   - `server/lru.go` 剩下的执行面（`sweep`/`evictLocked`/`Wake`/`markDormant`）：
//     它的输入是**路由表**（哪条连接被告知持有这一版租约）与 `DrainHost`/`KillHost`
//     （往连接上写帧）。搬它就得把这些端口倒灌进 unit，unit 立刻需要 conn —— 那正是
//     "传输层与领域混住"要治的病。它们留在 server 是正确的：这里本来就是执行面。
//   - `server/lru_rpc.go`（`host.approval.*` / `host.subsession.*` 的处理器）：
//     handler 签名的第二参是 `*connState`，且要读 `s.hosts` 路由表判归属、写索引
//     投影。判断（busy 记什么）已经搬走，留下的是**协议编解码 + 路由**。
//   - `server/orphan_rpc.go`：同样挂在 `*Server` 上，且它要 Journal + OrphanLedger +
//     Launcher 三件端口配合"先入账再改状态"的**顺序**——顺序属于协议处置流程，
//     拆开搬会让"先入账"这条不变量分居两处（那比搬走更危险）。
//   - `server/recover.go`：hub 只记录 takeover；`turn.interrupted` 由新 sessiond
//     先落盘再扇出的路径（`appendHostEvents`），并且要读租约的 epoch 归属。它的
//     判据是"授予 epoch 与补写同一条 register 路径"，一半在租约面。
//   - `server/read_rpc.go` 剩下的 handler：`session.snapshot` / `session.history`
//     /`interaction.answer` 要 `sendHostFrame` 往宿主连接写下行帧。读窗口口径
//     （`readWindow`）与协议错误映射留在传输层是对的。
//
// # 反向纪律
//
// `boundary_test.go` 是机器判据：unit 的直接 import 只许落在 `contract/*` 与
// `application/hub`，且**传递依赖**里不许出现 `application/hub/server`。
// 方向只有一个：server → sessionunit。
package sessionunit
