# im — 第四前端驱动（IM 平台 ↔ Dot master 会话）

## 生态位

`im/` 是与 `gui/`、`tui/`、`headless/` 平级的第四个前端驱动（plan.md §1/§2.1，
2026-11-20 Dot-IM 设计的 M1 交付）：把一个 IM 平台（Telegram；个人微信经
**进程外 OneBot v11 WebSocket 网关**）接到 hub 的驱动端口上，让一个**常驻的
Dot master 会话**通过聊天软件被人驱动与观察。

主要调用方：`boot/frontendapp/entry/split_frontend_im.go`（`im` build tag 产物
`seelex-im.exe`）是唯一入口；hub 是唯一命令/事件对端（板侧 Dot 注册表 +
observer 推送）。设计事实源：[`docs/2026-11-20-seelex-dot-im/plan.md`](../docs/2026-11-20-seelex-dot-im/plan.md)。

## 职责与非职责

**做**：

- 平台抽象（`Adapter`）、Telegram 实现（`telegram.go`，裸 HTTP 长轮询）与
  个人微信实现（`wechat.go`，进程外 OneBot v11 WebSocket 网关正向 WS 客户端）；
- 鉴权（发送者白名单 fail-closed；微信另有可选群白名单——plan §6.4 红线 1：
  鉴权在驱动）；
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
  链路的驱动侧实现是后续批次）；微信文本批次忽略图片/文件/语音等非文本段，
  不碰文件存储；
- **不做微信客户端破解 / DLL Hook / 逆向协议**：个人微信只走进程外 OneBot v11
  WebSocket 网关（见 `docs/arch/dots-v2-session-centric-im.md` §2.1），由独立
  桥进程隔离腾讯协议风控；本包只消费标准 WS 事件帧与 action 响应；
- 不实现 BotCard / BotFile 等平台卡片/文件协议扩展（设计稿已存在，后续批次）。

## 目录结构

| 文件 | 职责 |
|---|---|
| `adapter.go` | `Adapter` 接口 + `Incoming`/`Outgoing` 平台消息形状 |
| `telegram.go` | Telegram Bot API 适配器（长轮询 + sendMessage；httptest 可注入） |
| `wechat.go` | 个人微信适配器（进程外 OneBot v11 WS 网关；文本收发 + @ 映射 + 白名单） |
| `config.go` | `config/im.yaml` 凭据配置读取（token 不进日志/示例；`BuildAdapter` 装配） |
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
- **个人微信（`wechat.go`）**：
  - 配置 `platforms.wechat`：`ws_url`（`ws://`/`wss://` 网关地址，必填）、
    `access_token`（可选；仅内存使用，握手时以 `Authorization: Bearer` 请求头发送，
    不进日志/错误文案/示例）、`allowed_users`（发送者 QQ/`user_id` 白名单，**空 =
    全部拒绝** fail-closed）、`allowed_groups`（可选；**空 = 不额外限制群**，非空时
    只放行列出的群号，私聊不受它限制；发送者白名单始终必查）。
  - 平台词表 `Platform() == "wechat"`（`WechatPlatform`）；`ChatID` 约定
    `private:<user_id>` / `group:<group_id>`（全局唯一，避免私聊/群聊数字碰撞；
    Dot 渠道绑定 `ChannelRef.ChatID` 填同一字面量）；`MessageID` 为平台
    `message_id` 字符串（corr 幂等键）；`SenderID` 为发送者 `user_id`；
    `ChatTitle` 取群名/昵称（缺省为 `微信群 · …后缀` / `微信用户 · …后缀`，不暴露
    裸长 id）；`SenderName` 群聊优先 `sender.card`，私聊优先 `sender.nickname`。
  - 入站只处理 `post_type=="message"` 且 `message_type` 为 `private`/`group` 的
    非自身消息（`user_id == self_id` 或 sender 匹配自身时忽略）；解析段数组或
    CQ/字符串消息的 `text`/`at`/`reply`。`at qq=all` → `MentionTargetAll`，其他
    数字 qq → `MentionTargetHuman{TargetID:qq, DisplayName:昵称}`；QQ 无法反查
    DotID，故不臆造 `MentionTargetDot`。`reply` 段只有平台 message_id，现有
    `QuoteRef` 需要内部会话/消息 id，无法可靠映射，故不构造 `QuoteRef`（只解析
    记录，不编造非法引用锚）。
  - 出站 `Send` 按 ChatID 前缀调用 `send_private_msg`（`user_id`）/
    `send_group_msg`（`group_id`），`message` 为 OneBot 段数组：`ReplyTo` 为数字
    平台消息 id 时加 `reply` 段；`Mentions` 的 `all` → `at qq=all`、数字
    `human` target → `at qq=<id>`、非数字 target 与 `dot`（内部 DotID 无法反查
    QQ）跳过；文本段必带；空文本/未知 ChatID 前缀/非数字目标显式失败。等待同
    `echo` 的 action 响应：`retcode != 0` 或 `status=="failed"` 报错（错误文案
    不含 token），支持 ctx 取消、超时、断线/Close 唤醒。
  - 审批/问询交互沿用既有 Driver 编号文本卡片（`approvalCardText` → 编号回复
    → `interaction.answer`，『取消』= `__CANCEL__`），`/activity` 文本命令同样
    走既有 Driver，不建第二套状态机。

## 数据流与生命周期

```
入站：平台长轮询（Telegram）/ OneBot v11 WS 事件帧（微信）→ 白名单
      → corr 去重 → 反查 Dot → turn.on{corr, Input.Dot}
出站：observer（master 会话）→ turn.completed（摘要转呈）/ dot.send（→ 平台）
      → Telegram sendMessage / OneBot v11 send_private_msg|send_group_msg（等 echo 响应）
```

驱动进程可随时生灭（R1/R2 常驻铁律）：崩溃/断线不影响 master 会话照跑；
平台侧 store-and-forward + corr 去重保证重连不重投、不丢消息（Telegram 靠
getUpdates offset；微信靠网关事件重连 + 平台 message_id 幂等账本）。

## 依赖方向

允许：标准库、`contract/*`、`driver/port`、`driver/hubclient`、`gopkg.in/yaml.v3`、
`github.com/gorilla/websocket`（OneBot v11 WS 客户端，纯第三方不在禁用前缀）。
禁止：`application/*`、`backend/*`、`store/*`、`boot/*`、`gui/tui/headless/infra`
（机器判据：`test/im_imports_gate_test.go`，`go list -deps` 传递闭包）。

## 并发与错误语义

- 主循环单线程消费（updates / events 两路 select），单条入站处理带
  `incomingTimeout` 兜底——一个坏消息不卡死主循环；
- 长轮询失败退避 2s 重试（平台消息没丢，offset 未推进）；
- 微信连接循环（`wechat.go`）：正向 WS 拨号（握手超时 10s，带 ctx），读循环
  区分事件帧/action 响应（按 `echo` 匹配）；断线/读失败按 1s 起指数退避到
  30s 重连，ctx/Close 可终止；`Close` 幂等（关连接、唤醒挂起 Send、终止
  连接/泵 goroutine，不泄漏）；入站事件经无界队列 + 独立泵进 updates 通道，
  读循环不因通道满阻塞（避免 driver 在 Send 等响应时与读循环互等）；
  action 默认等待 15s，ctx 取消/连接断开/关闭/超时均返回明确错误；
- corr 账本按平台分文件，路径锁单写者；事件流断开 = 驱动退出（出站全瞎
  是致命态，交给 supervisor 重拉）。

## 扩展方式

新增平台：实现 `Adapter`（新文件 `slack.go` 等）+ `config.go` 的 BuildAdapter
登记 + `config/im.example.yaml` 增段。**不改** driver.go 的主循环（平台差异
不漏进路由/提交/转呈）。`BuildAdapter` 一次只装配一个平台；同时配置
`platforms.telegram` 与 `platforms.wechat` 时显式报错（不静默选优先级）。
媒体与审批（M3）扩展点在 `handleEvent` 与 `Outgoing`，不新增第二套消费。

## Review 指南

- corr 与 ClientMsgID 是否同一字面量（platform:messageID）？漂了幂等就失效；
- 白名单是 fail-closed 吗（空 = 全拒）？改禁改成 allow-by-default 直接退回；
- 路由唯一键是 DotID（chat id 只是索引）？任何"按 chat id 写状态"都是越界；
- 事件消费是否只翻译不判据（turn 终态/dot.send 的业务判定都在宿主）？

## 测试与验证

```text
go test ./im/ -race -count=1               # 路由/corr/adapter/driver 全量（hermetic）
go test ./im/ -run Wechat -count=1         # 仅微信适配器（httptest + gorilla Upgrader 假网关）
go test ./test/ -run "TestIM" -count=1     # R-D9 分层门禁
go build -tags im ./...                    # im 产物编译自洽
make build-im                              # 产 dist/seelex-im.exe
```

真机联调（需要 bot token）：`make build-im` → hub 起板 →
`dist/seelex-im.exe -topology=split -frontend im -im-config config/im.yaml`。
个人微信需要先自行部署合规的**进程外 OneBot v11 WebSocket 网关**（本仓库不提供
客户端破解/逆向桥），再把 `platforms.wechat.ws_url` / `access_token` /
`allowed_users`（以及可选 `allowed_groups`）填进 `config/im.yaml`。

> v30 D5：`Incoming/Outgoing` 补 `Quote *dto.QuoteRef` 与 `Mentions []dto.MentionRef`
> （引用回复与显式 @ 的防腐契约）：平台 adapter 按各自 API 解析/渲染；外部新平台
> （飞书/钉钉/企微）接入时消费同一份形状，零破坏挂载。