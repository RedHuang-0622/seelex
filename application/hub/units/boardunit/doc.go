// Package boardunit 的搬迁台账（M3 `wi-m3-server-narrow` 的第二刀）。
//
// 按 `docs/2026-11-09-residency-and-startup/board-migration-plan.md` §2.2 的归位表，
// boardunit 拥有板自身的不变量：**在册 + 路由 + 租约 + 收尾**，且"不含任何领域判据"。
// 本轮端到端落地的是"板侧状态"里最干净的一块：**承载可观测**——两张登记表
// （`board.state` 的 `hosts[]` / `frontends[]`）。
//
// # 这一刀搬了什么
//
//   - `application/hub/server/presence.go` 的**状态与判据整体搬走**（`presence.go`）：
//     `hostPresence` 登记项类型、两张表、唯一的一把锁，以及它们自己的四条判据——
//     重注册沿用上次阶段、未知阶段不写、游标钳制后才有读数、快照按 ID 升序且
//     逐条深拷贝（读面拿不到登记表里的那张 map）。
//   - `server/presence.go` 原地退成 **9 个一条语句的方法**，只为既有判据
//     （`presence_test.go` / `board_shutdown_test.go` / `push_test.go` 直接调它们）
//     保住名字。谁在这些方法体里加第一个 `if`，谁就把判据复制成了第二份。
//
// # 这一刀**没搬**什么，以及为什么（宁可少搬，不许造第二份转发层）
//
//   - `server/lease.go` / `server/hostlink.go` / `server/lru.go`：租约与路由的判据
//     要读写 `*connState`、往连接上写帧（`DrainHost` / `KillHost`）、并在 `hosts`
//     路由表上做归属解析。搬它们就得把 conn 倒灌进 unit，那正是"传输层与领域混住"
//     要治的病；本包只在登记表这一层接管，**不认识连接与帧**。
//   - `server/board_shutdown.go` 的编排：`board.shutdown` 要逐宿主下发 drain/kill、
//     等清零、兜底强杀并发板级事件——每一步都是往连接上写帧，属传输执行面。
//     其中"收尾中重复受理要幂等"这条判据已经由 `*Server.draining` 与回执表达，
//     搬走它只会把顺序拆成两处。
//   - `server/sweep_timer.go`：定时器的判据只有"零值取出厂值、负值显式关闭"，
//     其余是 goroutine 生命周期与 `sweep` 的调用点；它读的是驻留 unit 的读数，
//     留在装配面才不制造第二份 tick 记账。
//
// # 反向纪律
//
// `boundary_test.go` 是机器判据：本包的直接 import 只许落在 `contract/*` 与
// `application/hub`，且**传递依赖**里不许出现 `application/hub/server`。
// 方向只有一个：server → boardunit。
package boardunit
