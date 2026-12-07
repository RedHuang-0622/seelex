# 微信开源账号操作项目调研与 Seelex 外部渠道参数适配评估

> 调研日期：2026-12-06 · 状态：**调研结论（未进入生产实现）**
>
> 关联架构：[`im/README.md`](../../im/README.md) · [`contract/dto/dot.go`](../../contract/dto/dot.go) · [`docs/2026-11-20-seelex-dot-im/plan.md`](../2026-11-20-seelex-dot-im/plan.md)

---

## 0. 核心结论（先说答案）

目标场景：**由 Dot Master Agent 操控与用户交互的微信账号，Worker Agent 在后台继续独立工作并在完成后回传结果**。

1. **架构拓扑完全契合**：Seelex 现有的「`im/` 第四前端驱动（可生灭） ↔ `seelex-hub` ↔ `seelex-sessiond`（Dot Master 常驻会话） ↔ `teamwork` Worker（独立上下文、零人类审批卡）」天然支持「Master 管微信交互、Worker 后台持续干活」的分工，无需改动会话宿主或派发链路。
2. **当前参数与契约是否支持**：
   - **路由键层面（`DotChannel{Platform, ChatID, Title}`）基本够用**：`platform` 放平台标识、`chat_id` 放平台侧会话/用户 ID、`title` 放展示备注，符合 Seelex「`ChatID` 只是路由索引、`DotID` 是唯一主键」的纪律。
   - **连接与协议态层面尚不支持，存在 4 处明确缺口**：
     1. **凭据与登录态**：`config/im.yaml`（[`im/config.go`](../../im/config.go)）目前只支持 `platforms.telegram`，且个人微信官方通道（iLink Bot API）采用**扫码登录动态换取 `bot_token`**，不是静态手填 token。
     2. **协议会话态（`context_token` / `sync_buf`）**：个人微信 iLink 协议出站回复**强制携带最近一次入站消息下发的 `context_token`**，且长轮询需要持久化游标 `sync_buf`；目前 `im/` 只有 `corr` 幂等账本，没有适配器级会话态存储。
     3. **主动推送限制**：Worker 异步执行完毕后，Master 需要主动推送进展/结果到微信。iLink 协议的 `context_token` 存在时效窗口（约 24h）与频控，超时后无法无条件主动推送；而企业微信（WeCom）智能机器人 WebSocket 长连接 + 应用/客服互通支持更稳定的群聊与主动触达。
     4. **GUI 交互形态**：当前「外部渠道」表单只有手填 `平台 / Chat ID / 备注`，缺少平台下拉、iLink 扫码配对入口与绑定态诊断（如 token 过期 `-14` 提示）。
3. **选型建议（优先级从高到低）**：
   - **个人微信号（轻量化、免公网 IP、低封号风险）**：优先适配 **腾讯 iLink Bot API**（参考 `Tencent/openclaw-weixin`、`m1heng/claude-plugin-weixin`），接受「仅 1:1 单聊 + 受 `context_token` 窗口约束」的边界。
   - **团队/生产级（需要群聊 + 流式回复 + 稳定主动推送 + 与个人微信互通）**：优先适配 **企业微信智能机器人 API（WebSocket 长连接）+ 微信客服/外部联系人互通**（参考 `wecom-openclaw-plugin`、`LangBot`、`AstrBot`）。
   - **本地个人全功能实验（必须操作真实微信群且无视窗口限制）**：仅作为备选实验评估 **WeChat 4.x UIA/本地库方案**（`wxauto4` / `fanyuantaier/wechatauto-replica`），不推荐作为常驻生产通道。
   - **明确排除**：`itchat`（Web 微信停服）、`WeChatFerry (wcferry)`（核心仓库已于 2026-07 归档，绑定旧版 3.x Hook）、`Ntchat` 及各类非官方 iPad 协议逆向（如 `Gewechat` 衍生方案，强对抗风控、封号风险高）。

---

## 1. 开源微信账号操作项目全景对比（2025–2026）

随着微信桌面端全面切向 **4.x 自绘架构**（传统 3.x 内存 Hook 失效）以及 2025–2026 年 AI Agent 网关（OpenClaw / Claude Code / LangBot）的普及，开源微信接入生态已分化为四条技术路线：

| 路线 | 代表开源项目 | 技术原理 | 单聊 / 群聊 | 主动推送（Worker 完工播报） | 封号 / 合规风险 | 2026 维护状态 |
|---|---|---|---|---|---|---|
| **① 腾讯 iLink Bot API（个人微信官方/半官方通道）** | `Tencent/openclaw-weixin`、`m1heng/claude-plugin-weixin`、`sorrycc/wechatbot`、`zhuxi-czx/claude_wechat_bot`、`AceDataCloud/WeChatClaudeCode` | HTTP Long-Poll（`/ilink/bot/getupdates`）+ 扫码换 `bot_token`；免公网 IP | **仅 1:1 单聊**（`chatTypes: ["direct"]`） | **受限**：必须回传近期入站的 `context_token`（约 24h 窗口 + 频控） | **低**（官方插件/扫码通道） | **高度活跃（主流）** |
| **② 企业微信智能机器人 + 个人微信互通** | `wecom-openclaw-plugin`、`@yanhaidao/wecom`、`LangBot`、`AstrBot` | 官方 **WebSocket 长连接**（`Bot ID + Secret`，免公网 Webhook）；可叠加企微外部联系人/微信客服与个人微信互通 | 单聊 + 内部群聊（流式回复） | **强**（可结合企微应用/客服通道兜底主动推送） | **零**（完全合规） | **高度活跃（生产首选）** |
| **③ PC 客户端 UIA / 本地库 RPA（WeChat 4.x）** | `cluic/wxauto4`、`AngeCoo/wxauto-4.0`、`fanyuantaier/wechatauto-replica`、`wxauto-mcp` | Windows UI Automation / OCR 模拟操作 + SQLCipher 4 本地库只读解析 | 单聊 + 群聊（等同人工操作） | **强**（只要本机微信在线即可主动发） | **中**（无内存注入，但高频自动化仍可能触发风控；且强依赖桌面前台/不锁屏） | 社区活跃，随微信 4.x 小版本频繁适配 |
| **④ 传统 Hook / Web / iPad 协议逆向** | `WeChatFerry (wcferry)`、`itchat`、`Ntchat`、`Gewechat`、`Wechaty`（旧 Puppet） | DLL 注入 Hook、Web 微信模拟、iPad 私有协议逆向 | 单聊 + 群聊 | 强（但通道极不稳定） | **极高**（封号/协议失效/法律风险） | `wcferry` 已于 2026-07 归档；`itchat` 已失效；`Gewechat` 协议维护受阻 |

### 1.1 关键协议深挖：iLink Bot API（最贴近个人微信直连）

- **基础地址**：`https://ilinkai.weixin.qq.com`（配对后可能路由至账号所属 IDC 子域）。
- **必带请求头**：`AuthorizationType: ilink_bot_token`、`Authorization: Bearer <bot_token>`、`X-WECHAT-UIN: <base64(random_uint32)>`。
- **核心端点**：
  - 扫码配对：`GET /ilink/bot/get_bot_qrcode?bot_type=3` → 轮询 `GET /ilink/bot/get_qrcode_status?qrcode=...` 拿到 `bot_token`。
  - 长轮询入站：`POST /ilink/bot/getupdates`（约 30–35s 长轮询，携带并更新 `sync_buf` 游标）。
  - 出站发送：`POST /ilink/bot/sendmessage`（需 `to_user_id`、`context_token`、`content`）。
  - 输入中状态：`POST /ilink/bot/sendtyping`（配合 `getconfig` 的 typing ticket，适合 Master 思考/派发时给用户反馈）。
  - 媒体上传：`POST /ilink/bot/getuploadurl`。
- **已知硬限制**：
  1. `bot_token` 过期返回错误码 `-14`，需要重新扫码；
  2. 出站**必须带有效 `context_token`**，否则服务端报错或静默丢弃（日志显示 HTTP 200 但用户收不到消息）；
  3. 官方通道能力集目前只开放单聊（`direct`），不支持拉入微信群。

---

## 2. 对照 Seelex 现有参数与代码基线的逐项体检

当前 Seelex 外部渠道链路涉及三处核心定义：

| 层次 | 现有代码位置 | 当前字段 / 接口 | 对微信的适配评估 |
|---|---|---|---|
| **Dot 绑定契约** | [`contract/dto/dot.go`](../../contract/dto/dot.go#L52-L56) | `DotChannel{Platform, ChatID, Title}` | **路由层够用**。`Platform` 可扩展为 `weixin-ilink` / `wecom` / `wechat-uia`；`ChatID` 映射 `to_user_id`（iLink）/ 企微会话 ID / 微信联系人或群标识；`Title` 做展示备注。无需把敏感 token 塞进 `DotChannel`。 |
| **IM 驱动抽象** | [`im/adapter.go`](../../im/adapter.go#L30-L77) | `Adapter{Platform, Updates, Send, Close}` + `Incoming` / `Outgoing` | **骨架高度契合**（与 Telegram 长轮询同构），但缺两项能力：① 适配器级持久化状态（iLink 的 `sync_buf` 与 `chat_id → context_token` 映射）；② 明确的**登录失效/会话窗口过期**错误语义，供 driver 上报给用户重新扫码或暂存待播报消息。 |
| **IM 凭据配置** | [`im/config.go`](../../im/config.go#L18-L50) | `Config.Platforms.Telegram`；`BuildAdapter` 只装配单个平台 | **当前不支持微信**。需新增 `Platforms.WeixinILink` / `Platforms.WeCom` 配置段，并允许同时挂载多平台适配器（而非只能二选一）。 |
| **GUI 外部渠道表单** | [`gui/frontend/dist/dot-view.js`](../../gui/frontend/dist/dot-view.js#L720-L732) | 三个文本输入：`平台`（默认 `telegram`）、`Chat ID`、`备注` + `保存绑定` | **仅满足静态参数绑定**。若接 iLink，用户无法在绑定前手填 `to_user_id` 或完成扫码；若接企微，需区分「平台级机器人凭据（在 `im.yaml`）」与「Dot 级会话路由（`platform + chat_id`）」。 |

---

## 3. 「Master 控微信 + Worker 后台工作」场景的协议适配分析

在 Seelex 架构中，这一场景的真实数据流如下：

```mermaid
sequenceDiagram
    participant U as 用户（微信）
    participant IM as im/ 驱动（WeChat Adapter）
    participant Hub as seelex-hub
    participant M as Dot Master（sessiond）
    participant W as Worker Agent（独立上下文）

    U->>IM: 发消息："重构 store 分片并跑测试"
    IM->>IM: 落盘 context_token + corr 去重 + 白名单校验
    IM->>Hub: turn.on（按 platform:chat_id 反查 Dot）
    Hub->>M: 投递聊天回合
    M->>W: dispatch（独立 worktree + 任务上下文）
    M-->>IM: 立即回复："已派发给工程 Worker，完成后回报"
    IM-->>U: sendmessage（携带 context_token）
    Note over M,W: 用户可继续在微信和 Master 闲聊/追问，Worker 后台持续执行
    W->>Hub: 回合终态 + OutputStore 产出
    Hub->>M: TeammateQueue 尾插 / 看板结算
    M-->>IM: dot.send 主动汇总汇报
    alt context_token 仍在有效窗口内
        IM-->>U: sendmessage 主动送达结果
    else context_token 已过期（跨 24h / 定时任务）
        IM->>IM: 记录待播报队列 + GUI 托盘/面板提示
        U->>IM: 下次任意消息刷新 context_token
        IM-->>U: 自动补发或由 Master 回合带出
    end
```

### 3.1 必须前置解决的 3 个工程问题

1. **Worker 异步完工后的主动推送可靠性**：
   - 若选 **iLink Bot API**：必须在适配器内部把 `chat_id → {context_token, updated_at}` 与 `sync_buf` 原子落盘到 `<stateDir>/im/ilink-state.json`（与 `corr-weixin.jsonl` 同目录）。短中程任务（数分钟至数小时）可直接用缓存的 `context_token` 主动推送；超长任务/隔夜定时任务需做**过期兜底**（不静默吞掉结果）。
   - 若选 **企业微信智能机器人（WebSocket 长连接）+ 微信互通**：不存在个人号 `context_token` 失效陷阱，更适合「后台 Worker 跑几小时后主动发报告 / 群内协作」的强运维场景。
2. **一账号对多 Dot 还是单 Dot**：
   - iLink 单聊模式下，一个微信账号与 ClawBot 只有**一条 1:1 对话流**（一个 `chat_id`），天然对应**一个总管 Dot Master**（由该 Master 通过 `project_map` 统筹派发多个项目的 Worker，恰好契合当前 Dot 的多项目管辖设计）。
   - 若想让多个不同身份的 Dot 分别在微信里独立对话，则需：要么每个 Dot 对应一个独立企微智能机器人，要么在群聊中用 `@Dot名` 路由（此时需企微或 UIA 路线，iLink 单聊不支持）。
3. **媒体与长文本**：
   - Worker 产出常含代码 diff、日志或报告。微信单条消息长度有限且不支持复杂 Markdown 表格，适配器层需做**分段发送 + Markdown 轻量化**（驱动侧策略，不进 hub 协议），后续再接 `media.attach` 上传文件/图片。

---

## 4. 最小接入演进建议（不破坏现有架构）

遵循 Seelex「契约先行、凭据不进 DTO、平台差异不漏进 `im/driver.go` 主循环」的纪律，建议分阶段推进：

1. **阶段 1（最小可用后端，零改 `DotChannel` 契约）**：
   - 在 `im/` 新增 `weixin_ilink.go`（或 `wecom_ws.go`），实现既有 `im.Adapter` 接口；
   - 在 `im/config.go` 增加 `platforms.weixin_ilink` / `platforms.wecom` 配置段与 `config/im.example.yaml` 占位示例；
   - 适配器内部维护 `<stateDir>/im/<platform>-state.json`（持久化 `sync_buf`、`context_token`、`bot_token`），不污染 `DotChannel` 与 `im/driver.go`。
2. **阶段 2（GUI 外部渠道体验补齐）**：
   - 将「外部渠道」的 `平台` 输入升级为可选词表（`telegram` / `weixin-ilink` / `wecom`），随平台切换 `Chat ID` 占位提示；
   - 为 `weixin-ilink` 增加「扫码配对」触发入口与状态指示（已在线 / token 过期需重扫 / 窗口内可主动推送）。
3. **阶段 3（多平台并发与长任务补发）**：
   - 将 `im/config.go` 的单适配器装配扩展为多适配器并行运行（同一 `seelex-im` 进程可同时服务 Telegram + 微信）；
   - 为 `dot.send` 增加「渠道窗口过期 → 标记待补发并通知 GUI」的显式反馈，避免 Worker 完工报告静默丢失。

---

## 5. 参考来源

- `Tencent/openclaw-weixin`（`@tencent-weixin/openclaw-weixin`）：腾讯 iLink Bot API 官方通道插件实现（QR 登录、`/ilink/bot/getupdates` 长轮询、`context_token` 规则、`chatTypes: ["direct"]` 限制）
- `m1heng/claude-plugin-weixin` / `sorrycc/wechatbot` / `zhuxi-czx/claude_wechat_bot` / `AceDataCloud/WeChatClaudeCode`：基于 iLink Bot API 的 Claude/Agent 微信桥接参考
- `wecom-openclaw-plugin` / `@yanhaidao/wecom` / `LangBot` / `AstrBot`：企业微信智能机器人 WebSocket 长连接与流式回复开源实现
- `cluic/wxauto4` / `fanyuantaier/wechatauto-replica` / `wxauto-mcp`：WeChat 4.x Windows UIA / 本地数据库自动化方案
- `lich0821/WeChatFerry`：GitHub 归档状态（2026-07-10 转为只读）
