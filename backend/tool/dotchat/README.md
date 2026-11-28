# backend/tool/dotchat

## 生态位

`backend/tool/dotchat` 是 Dot 纯管家的**跨会话三阶白盒检索工具**（v30 D6，
[docs/arch/dots-v2-session-centric-im.md](../../docs/arch/dots-v2-session-centric-im.md)
§1.4 伪代码 3 / S12）的唯一 owner：`dot_session_digest_lookup`（一阶：主观摘要 +
LRU/TTL 热脏池定位候选）→ `dot_chat_grep`（二阶：分片确定性词法取证，带 QuoteRef）→
`dot_chat_inspect`（三阶：词法未命中时的服务端只读总结，原文零回灌）。调用方只有
`boot/sessiondapp` 的 Dot 装配点（registerDotTools）。

## 职责与非职责

职责：

- 三阶检索工具的注册面、参数校验与有界预算（MaxSessions/MaxHits/MaxInspectChars）。
- 判据消费：Dot 身份从执行 ctx 的 Dot 对话标记解析（`toolmemory.DotIDFromContext`，
  D1 注入链的唯一来源）；脏池判据复用 `store/dot.SelectHotDirtySessions`（同一算法）。
- QuoteRef 锚点合成（source_session_id + source_message_id/事件行序号 + 摘录）。

非职责：

- **不解析会话分片文件**：分片读取经 `TranscriptReader` 端口由组合根适配
  （`boot/sessiondapp/application.go` 的 routerDotChatTranscriptReader，走根 store
  既有读路径——M10 根 store import ratchet）。
- **不注入任何上下文**：摘要/检索结果只出现在工具结果里；本包没有任何
  system prompt 写入口（零注入门禁，宿主级测试钉住）。
- 不做管辖权协议翻译（越权拒绝码的 RPC 语义归 handler 层）。

## 文件结构

| 文件 | 职责 |
|---|---|
| `ports.go` | 三个工具的注册面与可测核心（lookupDigests / grepSessions / inspectSession）、端口（TranscriptReader / Summarizer / ContentHashLookup）、Deps 预算 |
| `helpers.go` | 纯函数辅助：有界裁剪、摘录截取、上下文渲染 |
| `projection.go` | S02 视角重映射唯一判据：`ProjectForDot`（裁剪过的读面行）与 `ProjectEventsForDot`（完整事件流——引擎请求体装配；自己的工具链原样保留、别人的发言折叠为带 `[发言人: X]` 标注的 user 行、工具正文零出现、fail-closed 不冒充） |
| `dotchat_test.go` | 三阶漏斗端到端（S12）、零回灌断言、判据边界 |

## 数据流

```text
Dot 回合（ctx 带 Dot 对话标记）
  → dot_session_digest_lookup（store/dot 主观摘要 + 热脏池）→ 候选会话
  → dot_chat_grep（TranscriptReader 端口 → 确定性词法）→ 命中原文 + QuoteRef
  → 词法未命中 → dot_chat_inspect（TranscriptReader + QuickChat 服务端总结）
       → 只回灌结论 + QuoteRef（原文零回灌）

同室多 Dot 人设切换（v30 M2 尾巴）：`ProjectEventsForDot` 被 seelex-dot-sessiond
宿主在逐棒切人设时调用——共享分片按当前说话 Dot 视角重映射后 arm 进引擎下一次
请求装配（投影是请求体视图，零落盘）。
```

## 依赖方向

允许：标准库、`backend/tool/memory`（Dot 对话标记唯一来源，BM001 预算表已登记）、
`store/dot`、`store/root`。禁止：根 `store`（端口反转给组合根）、`application`、
`boot`、`contract`（工具结果形状的字面量在本包声明，GUI 消费面映射）。

## Review 指南

- inspect 的原文**绝不回灌**：任何"把分片原文塞进工具结果"的改动都破坏零污染门禁。
- 脏池判据只准经 `store/dot.SelectHotDirtySessions`（不许第二套 LRU/TTL）。
- 预算缺省（20 会话 / 30 命中 / 16k 总结字符）改动需同步 README 与测试。

## 验证

```bash
go test ./backend/tool/dotchat/ -count=1 -v
go test ./boot/sessiondapp/ -run TestDotSessionSystemPromptNeverContainsOwnershipDigests -v -count=1
```
