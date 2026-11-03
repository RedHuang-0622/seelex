# boardunit —— 板自身的板侧领域单元

`application/hub/units` 下的第二个 unit（`wi-m3-server-narrow` 立包）。按
`docs/2026-11-09-residency-and-startup/board-migration-plan.md` §2.1，boardunit 拥有板自身的
不变量：**在册 + 路由 + 租约 + 收尾**，并且"不含任何领域判据"。本轮先落地其中最先能搬、
也最该搬的一块：**承载可观测**（`board.state` 的 `hosts[]` / `frontends[]`）。

## 这个包里有什么

| 文件 | 职责 |
|---|---|
| `presence.go` | 两张登记表（宿主 / 前端）与它们自己的四条判据：重注册沿用上次阶段、未知阶段不写、`host.drained` 钉死阶段、快照按 ID 升序且逐条深拷贝 |
| `boundary_test.go` | 边界门禁：本 unit 只许依赖 `contract/*` 与 `application/hub`，传递依赖里不许出现 `application/hub/server` |
| `presence_test.go` | 上面四条判据的回归用例（搬走前后行为逐条不变） |
| `doc.go` | 包级搬迁台账：这一刀搬了什么、**没搬**什么以及为什么 |

## 口径

- **不是第二份真相**：hosts 只是"store 授予的 epoch + 心跳的阶段"的可读投影；
  写权判定永远只问 store（D9）。读面坏掉不许影响写权、路由或推送。
- **unit 不碰传输**：这里不认识连接、帧、写超时、路由表。要 conn 的判据（`DrainHost`、
  `KillHost`、归属解析）留在 `application/hub/server`，那是传输执行面，不是领域。
- **判据只有一份**：`server/presence.go` 只留零判据的转发名字（既有 `server` 包内测试
  直接调它们）。谁在那些方法体里加第一个 `if`，谁就把判据复制成了第二份。

## 测试

```bash
go test ./application/hub/units/boardunit/ -count=1
```

`presence_test.go` 逐条钉住"重注册不换阶段 / 未知阶段不写 / drained 钉死 / 快照是副本"；
`boundary_test.go` 是结构门禁，改目录结构时先看它。
