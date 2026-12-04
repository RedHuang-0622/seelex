# WP-1：提交链身份贯通（G1b）

> 工作包契约：一波流完成，不问后续问题；遇到"未决语义/文件冲突/契约跨包变化"立即停止并在交付里报告（AGENTS §11.8）。
> Token 预算：~200k。产出 ≤600 行生产改动、公开接口 ≤20 个。**禁止 commit/push**。

## 1. 目标（一句话）

会话提交链上的每一次输入都携带**前端生成的唯一 client_msg_id**，从 GUI 一路走到宿主回合入口，任何一环不得再用静态/重造的 id。

## 2. 寓言（当前 vs 目标）

当前：寄信人每次去邮局，柜员都把信封上的收件编号涂掉，统一盖一个戳"session-123:submit"。邮局的幂等台账按编号去重——于是寄出的**第二封一模一样的信被当成第一封的重放，直接烧掉**；而信到了收件人手里，因为信封上没有寄信回执号，收件人没法把"我寄过它"这件事对上账。

目标：每个信封都有一个唯一挂号号（前端生成、全程不涂改），邮局台账按挂号号幂等，收件人签收时回执号原样登记——重复的信烧得有据，回执对得上账。

## 3. 领域模型

- 归属：**提交用例（Submission）**——一条用户输入从 GUI 到宿主回合入口的身份传递。
- 不变式：一条用户输入 = 一个稳定的 client_msg_id；id 由输入的**产生方**（前端/提交面）生成，中间层只透传不改写；hub 幂等表按此 id 去重。
- 刻意不属于：持久队列身份（已由 G1a 完成，见 `contract/dto.QueueItem.ClientMsgIDs`）；前端收敛语义（WP-2）。

## 4. 契约（先于实现确定）

| 契约 | 变更 | 兼容 |
|---|---|---|
| `application/conversation.Request` | 已有 `ClientMsgIDs` 字段（勿动），本包让它从提交链一路填进来 | 无 wire 变化 |
| `application/assembly` `RunHostTurn` 签名 | 增加 clientMsgIDs 参数（或 Request 直传） | boot/sessiondapp 调用方同步 |
| `boot/sessiondapp` `HostTurnApplication` 接口 | `RunHostTurn` 增参 | 接口唯一实现是 assembly.Service |
| `driver/hubclient` p4 提交参数 | `conversation.chat` 的 ClientMsgID 从调用方传入，删除 `sessionID+":submit"` 静态值 | hub 幂等表语义不变（按 id 去重）；id 值变化 = 修复"同文第二次被当重放" |
| `gui` `startTurn`（driver_deps.go） | 透传前端传入的 id，不再重新生成 | 渲染层已有 client id 生成（`submit-<uuid>`） |

## 5. 文件面（独占车道，其他代理不得碰）

| 文件 | 动作 | 效果 |
|---|---|---|
| `driver/hubclient/workspace.go`（:333 附近） | 改 | 静态 `ClientMsgID: sessionID+":submit"` 改为从提交参数取，缺省时才回退静态值并打点 |
| `gui/driver_deps.go`（:1103-1120 startTurn） | 改 | 透传前端 client id（当前重造为 `seelex-gui:turn:<random>:1`，红测已证实） |
| `application/assembly/host_turn.go` | 改 | `RunHostTurn` 接受身份并塞进 `Request.ClientMsgIDs` |
| `boot/sessiondapp/sessiond_assembly.go` / `sessiond.go`（:222 附近 TurnRunner） | 改 | 接口与调用点同步增参 |
| `boot/sessiondapp/sessiond_host.go`（:38-40 接口、:608 runTurn） | 改 | `TurnRunner.RunTurn` 增 `clientMsgIDs []string`；`params.ClientMsgID` 塞单元素切片传入；`RunDeliveredTurn`（:559-567）自起回合无 id 留空（缺席语义，不宿主侧重造） |
| `boot/sessiondapp/sessiond_record.go:432`、`sessiond_teammate.go:250`、`subsession_scene_tool_events.go:54` | 改 | 三个装饰实现透传 |
| `boot/sessiondapp` 测试假身（`subsession_parent_register_test.go:74`、`subsession_scene_tool_events_test.go:34`、`sessiond_record_test.go:240`） | 同步 | 假身签名跟随 |
| `application/assembly/integration`（`host_turn_test.go:18,57,102`、`host_turn_projection_once_test.go:57`） | 同步 | `RunHostTurn` 调用点增参 |
| `boot/sessiondapp/README.md` | 增 | 身份贯通段（AGENTS §5.4） |
| hubclient p4 测试、`gui/driver_deps_test.go` | 先红后绿 | 红测：同会话两条同文提交 → 两个不同 ClientMsgID 到达宿主；静态 id 不再出现 |

> 车道扩充记录（2026-11-08，调度层裁决）：首轮执行器按 §11.8 停标，指出宿主侧唯一身份丢失点 `sessiond_host.go` 不在原车道；经核实属实，§2.2 清单全部并入。首轮红测证据与修法清单见 `WP-1-report.md`（保留作为第一轮交付）。

## 6. 验证命令（必须全绿后才能交付）

```text
gofmt -l .
go build ./...
go vet ./driver/... ./gui/... ./application/assembly/... ./boot/sessiondapp/...
go test ./driver/hubclient/ ./gui/ ./application/assembly/... ./boot/sessiondapp/ -count=1
```

## 7. 交付格式（写入本目录 `WP-1-report.md`）

1. 首次失败证据（红测输出）+ 修复后结果；
2. 变更文件清单（文件:行 → 改了什么）；
3. 契约核对表（上表逐行确认）；
4. 删除/合并清单（静态 id 判据删除位置）；
5. 阻塞与未触碰文件。

## 8. 红线

- 不碰 `gui/frontend/dist/*`（WP-2 车道）；
- 不碰 `boot/monoapp/*`、`driver/hubclient/mono_only.go`（WP-3 车道）；
- 不改 hub 侧幂等表语义（`application/hub`）——id 治理只在提交侧；
- 发现 `turn.started` raw 帧 request_id 与 client id 的对齐问题超出本包时，记录到报告，不扩范围。
