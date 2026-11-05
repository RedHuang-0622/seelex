# 运行拓扑架构对照

> 状态：当前实现对照。目标图的事实源是
> [`../arch/session-split-implementation-spec.md`](../arch/session-split-implementation-spec.md)
> §2「目标架构（终态）」；本文不另造目标口径。

## 1. 迁移前（单体）

```mermaid
flowchart TB
  UI["GUI / TUI / headless"] --> MONO["单个 Seelex 进程"]
  MONO --> APP["Application + Backend + Runtime"]
  MONO --> STORE[("store")]
```

前端和会话执行共用同一个进程与组合根；没有独立的会话所有者、租约路由和
观察者扇出。一次会话运行会阻塞或耦合其它前端操作。

## 2. 当前实现（T0–T7 后）

```mermaid
flowchart TB
  subgraph FE["前端进程"]
    GUI["GUI"]
    TUI["TUI"]
    HEAD["headless"]
  end

  HUB["seelex-hub<br/>索引 · 路由 · 租约 · LRU · 观察者扇出"]

  subgraph HOST["每会话宿主"]
    SD["seelex-sessiond --role=session<br/>Application · Runtime · Store"]
    SUB["seelex-sessiond --role=subsession"]
  end

  STORE[("store<br/>会话事件 / 快照 / epoch")]
  GUI & TUI & HEAD -->|"命名管道 / Unix socket<br/>JSONL 全双工"| HUB
  HUB -->|"host.deliver / resolve / interrupt"| SD
  SD --> SUB
  SD -->|"会话内容唯一写者"| STORE
  HUB -->|"索引 / lease epoch"| STORE
  SD -->|"host.append 先落盘"| HUB
  HUB -->|"observer event / replay<br/>按会话保序"| GUI & TUI & HEAD
```

关键收敛：

- GUI 启动时拉起 hub；hub 再按会话拉起 sessiond。Windows 上这两层子进程都经
  `internal/winhide` 启动，不创建控制台窗口。
- hub 不再编译 Application、Runtime、执行工具或前端；sessiond 是会话运行和
  持久化的唯一 owner。
- 实时正文走 `turn.started` / `item.delta`，工具、子代理、团队、运行态与交互
  走 `application.event` 信封；GUI/TUI 在收到事件后增量更新并回 `observer.ack`。
- 快照只用于首次装载、恢复、重连、明确缺口和回合终局权威对账。
- 用户恢复请求是 `frontend → hub → sessiond`；hub 只做路由、租约和崩溃接管
  补写 `turn.interrupted`，不装载会话正文。

## 3. 与目标图的差异

| 目标项 | 当前状态 | 结论 |
|---|---|---|
| GUI/TUI/headless → hub 的 JSONL 驱动面 | 已实现，命名管道 / Unix socket 长期全双工 | 一致 |
| hub 唯一拥有索引、路由、租约、LRU、观察者扇出 | 已实现 | 一致 |
| 每会话一 `seelex-sessiond`，子会话复用同一二进制 | 已实现 | 一致 |
| store 保有事件/快照与 lease epoch | 已实现；sessiond 写会话内容，hub 读索引并仲裁 epoch | 一致 |
| hub 内置 debug 驱动 | 当前 `headless` 仍是独立前端入口，经同一驱动协议连接 hub | **未完全达到目标图** |
| `bot / dot` 后续驱动 | 尚不存在 | 目标中的后续项，不计为本轮缺口 |
| 前端只消费事件、不靠快照刷新正文 | 已实现；快照返回恢复与权威对账 | 一致 |

因此，当前实现已经达到目标图的进程拆分、所有权和事件转发主链；剩余明确差异
只有“把 headless/debug 驱动内置进 hub”这一项。
