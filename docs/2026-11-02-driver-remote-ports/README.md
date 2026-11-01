# wi-p4-remote-ports：驱动端口实装（第一阶段）

> 里程碑 P4 / 角色 driver。实施依据：`docs/arch/session-split-implementation-spec.md` §4 P4。
> 日期：2026-11-02。

## 0. 三句话结论

1. **驱动侧的端口包与协议实现已落地**：新增 `driver/port`（只 import 标准库的端口 + 只读投影 DTO）与 `driver/hubclient`（`contract/hub` JSONL 上的实现），传递依赖闭包内**没有任何** seelex 实现包（`application` / `store` / `backend` … 全无）。
2. **原先"直连实现"的问题不在 `boot/frontend_tui.go` 那一行**：`tui.Dependencies` 的十个端口引用 `application.Snapshot` / `application.Subscription` 等**进程内共享类型**，`go list -deps ./tui` 因此把 `application/assembly`、`store/session`、`backend/engine/context/seelectx` 整张图拖进 TUI（§2 贴了实测输出）。只改写装配表一行换不出分层——必须先有 §3 的 DTO 边界。
3. **TUI 全量切到驱动端口被协议挡住了**：十个端口里只有 3 个（事件订阅 / 提交 / 中止）在既有线上方法表里，`Snapshot`、`History`、`Completion`、`Interaction`、`Effort`、`Queue`、`ToolRecord` 七项**没有任何线上方法**，其中 `interaction.answer` 只在契约表里声明、server 未实现（`application/hub/server/methods.go` 的 `methodHandlers` 无此键）。补方法 = 扩协议 = 必须升 `contract/hub.ProtoVersion`（§3 冻结项写明"改一个字母就是新增方法，新增方法必须先升版本"），这属于要拍板的设计变更，不在本工作项的单方面权限内。

## 1. 交付物

| 文件 | 作用 |
|---|---|
| `driver/port/port.go` | 驱动端口：`Catalog`（会话列表）、`Turns`（`turn.on`/`turn.off`）、`Observations`（观察者注册/推送/ack）+ 只读投影 DTO。**只 import 标准库** |
| `driver/hubclient/client.go` | `port` 在 `contract/hub` 帧上的实现：hello 握手、命令-回执关联、推送读循环、(session_id,seq) 去重、队满丢最新 + `local.gap` 标记、`observer.ack` |
| `test/driver_ports_test.go` | 端到端判据：真 hub（`boot.RunHub`，真数据根/真租约/真落盘）+ 真管道 + 真驱动连接 + 一条宿主连接，跑完 hello → session.list → observer.register → turn.on → host.deliver → host.append → 三个事件按 seq 升序到驱动端 |
| `test/driver_imports_test.go` | 分层判据：`go list -deps ./driver/...` 的**传递闭包**里不得出现实现包；同时要求 `contract/hub` 必须在（否则说明没走协议） |

传输为什么不进客户端：拨号与"拆双工"（Windows 上同一 `poll.FD` 读写会踩共享偏移）属于平台知识，留在装配层；`hubclient` 只收一个 `Link{Read, Write, Close}`。这样客户端才可能只 import `contract/hub` 而不是把 `application/hub/server` 拖进来。

## 2. 现状实测：TUI 的依赖闭包（判据 2 的"改之前"）

```text
$ go list -deps ./tui | Select-String 'seelex/(application|store|backend)'
… application/session/state
… application/session/viewstate
… store/root, store/session, store/project, store/board, store/context
… backend/engine/context/seelectx{,/snapshot,/compactor,/provider,/lifecycle,/memory}
… application/assembly, application/assembly/continuation
… application
```

即：**当前 TUI 二进制必然包含引擎装配与存储**。这批依赖的入口是 `tui/dependencies.go` 里 `application.Snapshot` / `application.Subscription` / `application.Suggestion` / `application.ToolRecordBoard` 四个类型。

改之后（本项新增的两个包）：

```text
$ go list -deps github.com/RedHuang-0622/seelex/driver/...
… (仅标准库) … github.com/RedHuang-0622/seelex/contract/hub
             … github.com/RedHuang-0622/seelex/contract
             … github.com/RedHuang-0622/seelex/driver/port
             … github.com/RedHuang-0622/seelex/driver/hubclient
```

断言由 `test/driver_imports_test.go` 执行（红/绿都直接给出上述清单）。

## 3. 十个端口的缺口表（按 spec §3.5 的口径逐条计）

| # | TUI 端口（owner） | 需要的数据 | 线上方法 | 状态 |
|---|---|---|---|---|
| 1 | `Snapshot`（session/viewstate 快照） | 当前会话的消息窗口、状态、待批 | **无** | 缺：需要新增只读方法（`session.snapshot`）+ 升 ProtoVersion |
| 2 | `Events`（视图订阅） | 事件流 | `observer.register` + `event`/`session_state`/`replay`/`gap`/`synced` | **有**，已实装（`Observations`） |
| 3 | `Submission`（提交输入） | 一条输入 | `turn.on` | **有**，已实装（`Turns.StartTurn`） |
| 4 | `Completion`（输入补全） | 补全候选 | **无** | 缺 |
| 5 | `Interaction`（裁决审批） | 决策点 + 选项 | `interaction.answer` **只在契约表里，server 未实现** | 缺（且属 P5 HITL 面，扩字段要按 `hitl-control-plane.md` 走） |
| 6 | `Lifecycle`（中止回合） | 中断当前回合 | `turn.off` | **有**，已实装（`Turns.StopTurn`） |
| 7 | `Effort`（档位切换） | 推理档位旋钮 | **无** | 缺 |
| 8 | `History`（历史翻页） | 更早/最新一窗 | **无** | 缺（`replay` 只补宿主事件，不含用户消息与工具记录，不能拿来当历史） |
| 9 | `Queue`（排队输入编辑） | 队列顺序/撤回 | **无** | 缺 |
| 10 | `ToolRecord`（工具记录看板） | 工具调用看板 | **无** | 缺 |

（会话列表不是 TUI 的十个端口之一，但驱动要能选会话，`session.list` 已在协议里，故纳入 `Catalog`。）

**"一次注入补齐"的做法明确不可取**：把 `application.Service` 或 `assembly.Components` 经 `Link` 塞进驱动，等于把引擎装回驱动进程，这一项的全部意义当场归零。

## 4. 判据对照

| 判据 | 状态 |
|---|---|
| 1) TUI 全流程可用（启动 → 列表 → 历史 → 发消息得回应） | **未达成**。列表/提交/事件三段已在真 hub 上跑通（`TestDriverPortsOverHubPipe` 贴了 `session.list`/`turn.on`/`event` 三段读数），"能看到历史"缺 §3 第 1/8 项方法；`boot/frontend_tui.go` 仍走进程内装配（行为零变化，见判据 3） |
| 2) 分层证明：驱动端口包不出现实现包 | **已达成**（`test/driver_imports_test.go` + §2 实测） |
| 3) TUI 可见行为零变化 | **已达成（平凡成立）**：本项没有改 `tui/`、没有改 `boot/frontend_tui.go` 的绑定，渲染/键位/状态栏一字未动 |
| 4) `go build ./...` = 0、`go test ./boot/ ./tui/... -race` 绿 | 见提交说明的实测输出 |

判据 1/3 的关系要写清楚：**在协议补齐前，把 TUI 真正切到远端必然改变可见行为**（历史与快照会空）。所以本项选择"先把驱动端口与协议实现建好，TUI 的绑定在下一阶段同一批切换"——这符合 spec §0 的"判据不可满足就不要标完成"。

## 5. 下一步（需要拍板的一件事）

**要不要为驱动读面扩协议**。若同意，最小方案（每项都只读、都不碰写权）：

1. `session.snapshot{session_id, limit}` → 复用既有会话窗口口径（`limits.history_window`，默认 200）返回消息行；板子侧只读 store，不参与写权。
2. `session.history{session_id, before_seq, limit}` → 供 `History` 前后翻页（与 `middle/switch/history` 的窗口重叠口径一致，避免 P0 那次"整窗翻页丢锚点"的老坑）。
3. `interaction.answer` 按既有契约实现（`contract/approval.go` 已有 `ApprovalRequest{ID, Options, Risk, Preview…}`），并同时扩 HITL 十字段（`hitl-control-plane.md` H0）。
4. `session.effort` / `session.queue.reorder|recall` / `session.toolrecords` 三项在 P5 之后再定：它们各自是"旋钮"与"看板"，没有它们 TUI 仍可用（灰置提示），不阻塞 P4。

配套的两件事（本项已验证过口径、只是没动手）：

- `contract/hub.ProtoVersion` 升版（新增方法必须升，D25）；
- `driver/port` 的 DTO 与 `application.Snapshot` 的字段对齐表（`Snapshot` 切过去时才需要，一次性做完比两边各写一份转换更省）。

## 6. 复现命令

```powershell
go build ./...
go test ./driver/... ./test/ -run 'TestDriverPortsOverHubPipe|TestDriverPackagesStayOutOfImplementationLayers' -v
go list -deps github.com/RedHuang-0622/seelex/driver/... | Select-String 'seelex/'
go list -deps ./tui | Select-String 'seelex/(application|store|backend)'   # 判据 2 的"改之前"
```
