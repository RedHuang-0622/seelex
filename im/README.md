# im — 第四前端驱动（IM 平台 ↔ Dot master 会话）

## 生态位

`im/` 是与 `gui/`、`tui/`、`headless/` 平级的第四个前端驱动（plan.md §1/§2.1，
2026-11-20 Dot-IM 设计的 M1 交付）：把一个 IM 平台（首发 Telegram）接到 hub 的
驱动端口上，让一个**常驻的 Dot master 会话**通过聊天软件被人驱动与观察。

主要调用方：`boot/frontendapp/entry/split_frontend_im.go`（`im` build tag 产物
`seelex-im.exe`）是唯一入口；hub 是唯一命令/事件对端（板侧 Dot 注册表 +
observer 推送）。设计事实源：[`docs/2026-11-20-seelex-dot-im/plan.md`](../docs/2026-11-20-seelex-dot-im/plan.md)。

## 职责与非职责

**做**：

- 平台抽象（`Adapter`）与首发平台实现（`telegram.go`，裸 HTTP 长轮询）；
- 鉴权（发送者白名单，fail-closed——plan §6.4 红线 1：鉴权在驱动）；
- corr 幂等账本（`corr.go`，R-D2：平台消息 id 跨重启去重）；
- 渠道路由（dot.list → `platform:chatID → master 会话`）与回合提交
  （`turn.on`，ClientMsgID = corr）；
- 事件消费与转呈（`turn.completed` 摘要、`dot.send` 主动发送经
  application.event 隧道）；
- IM 审批卡（M3）：`approval.opened` → 编号卡片 → 数字回复 →
  `interaction.answer`（OptionID 逐字取 options[].id；『取消』= `__CANCEL__`，
  与 TUI 同一字面量）；
- `/activity`（M2）：master 会话快照 View 投影（`runtime.teamwork_board`）→
  In progress / Scheduled / Completed 三段（对齐 OpenAI Activity View，用既有
  投影，不新造任务列表判据——plan §3.6）。

**刻意不做**（写明防止误并/误扩）：

- 不做 agent 循环、不复制业务状态机（会话/回合/审批的真相在板与宿主）；
- 不持有渠道绑定（绑定唯一事实源是 `store/dot` 注册表，驱动只反查）；
- 不做流式节流推送（M1 只发受理回执 + 完成段；逐 token 编辑是后续驱动侧策略，
  不进协议——plan §3.3）；
- 不做媒体上传/下载（M3 首批只投文本；媒体经既有 media.attach/media.read
  链路的驱动侧实现是后续批次）；
- 不上传媒体（M3：经既有 `media.attach`/`media.read`，本包不碰文件存储）。

## 目录结构

| 文件 | 职责 |
|---|---|
| `adapter.go` | `Adapter` 接口 + `Incoming`/`Outgoing` 平台消息形状 |
| `telegram.go` | Telegram Bot API 适配器（长轮询 + sendMessage；httptest 可注入） |
| `config.go` | `config/im.yaml` 凭据配置读取（token 不进日志/示例） |
| `corr.go` | 平台消息幂等账本（`<stateDir>/im/corr-<platform>.jsonl`） |
| `driver.go` | 主循环：路由 / 提交 / 事件转呈 |

## 核心实现

- **Driver**（`driver.go`）：`Run(ctx, deps, adapter, opts, ledger)` 阻塞主循环。
  `Deps` 是窄端口（`port.Dots` / `port.Turns` / `port.Observations`），
  缺任一格显式失败（不摆 nil）。
- **routes**：`dot.list` 投影的进程内缓存（`platform:chatID → route` 与
  `master sessionID → route`）；未知 chat 触发一次刷新（渠道刚绑定的现场）。
- **CorrLedger**：追加账本，一行一条 corr；崩溃残尾跳过；`Mark` 失败返回错误
  （记账丢了 = 下次重放重复回合，绝不静默）。
- **审批卡**：只认**已绑定的 master 会话**（`routeForSession`）。被委派执行面
  （worker / teammate / subagent 会话）零人类审批（2026-11-22 用户裁决）；即使上游
  误发一条 `approval.opened`，也不会被渲染到人类聊天里。

## 数据流与生命周期

```
入站：平台长轮询 → 白名单 → corr 去重 → 反查 Dot → turn.on{corr, Input.Dot}
出站：observer（master 会话）→ turn.completed（摘要转呈）/ dot.send（→ 平台）
```

驱动进程可随时生灭（R1/R2 常驻铁律）：崩溃/断线不影响 master 会话照跑；
平台侧 store-and-forward + corr 去重保证重连不重投、不丢消息。

## 依赖方向

允许：标准库、`contract/*`、`driver/port`、`driver/hubclient`、`gopkg.in/yaml.v3`。
禁止：`application/*`、`backend/*`、`store/*`、`boot/*`、`gui/tui/headless/infra`
（机器判据：`test/im_imports_gate_test.go`，`go list -deps` 传递闭包）。

## 并发与错误语义

- 主循环单线程消费（updates / events 两路 select），单条入站处理带
  `incomingTimeout` 兜底——一个坏消息不卡死主循环；
- 长轮询失败退避 2s 重试（平台消息没丢，offset 未推进）；
- corr 账本按平台分文件，路径锁单写者；事件流断开 = 驱动退出（出站全瞎
  是致命态，交给 supervisor 重拉）。

## 扩展方式

新增平台：实现 `Adapter`（新文件 `slack.go` 等）+ `config.go` 的 BuildAdapter
登记 + `config/im.example.yaml` 增段。**不改** driver.go 的主循环（平台差异
不漏进路由/提交/转呈）。媒体与审批（M3）扩展点在 `handleEvent` 与
`Outgoing`，不新增第二套消费。

## Review 指南

- corr 与 ClientMsgID 是否同一字面量（platform:messageID）？漂了幂等就失效；
- 白名单是 fail-closed 吗（空 = 全拒）？改禁改成 allow-by-default 直接退回；
- 路由唯一键是 DotID（chat id 只是索引）？任何"按 chat id 写状态"都是越界；
- 事件消费是否只翻译不判据（turn 终态/dot.send 的业务判定都在宿主）？

## 测试与验证

```text
go test ./im/ -count=1                     # 路由/corr/adapter/driver 全量（hermetic）
go test ./test/ -run "TestIM" -count=1     # R-D9 分层门禁
go build -tags im ./...                    # im 产物编译自洽
make build-im                              # 产 dist/seelex-im.exe
```

真机联调（需要 bot token）：`make build-im` → hub 起板 →
`dist/seelex-im.exe -topology=split -frontend im -im-config config/im.yaml`。

> v30 D5：`Incoming/Outgoing` 补 `Quote *dto.QuoteRef` 与 `Mentions []dto.MentionRef`
> （引用回复与显式 @ 的防腐契约）：平台 adapter 按各自 API 解析/渲染；外部新平台
> （飞书/钉钉/企微）接入时消费同一份形状，零破坏挂载。