# application/promptopt

## 生态位

提示词优化服务（v30 D11/M4，[dots-v2-session-centric-im.md](../../docs/arch/dots-v2-session-centric-im.md)
§1.6「应用与优化」/ S17）的唯一 owner：把 `agents/prompt-optimizer/agent.md` 的改写
准则（识别指令冲突、冗余与模糊约束 → 更清晰、可测试、低 token）服务化，三目标
`dot_system` / `subagent_role` / `user_composer` 共用一份准则、各自的取景框。

调用方只有两处：宿主侧 `host.invoke` 单元方法（`boot/sessiondapp/sessiond_prompt_optimize.go`，
QuickChat 承载）与 GUI 桥 `Bridge.OptimizePrompt`（经板 `prompt.optimize` RPC 隧道）。

## 职责与非职责

职责：

- 三目标的系统提示词取景框（准则正文 `optimizerGuideline` 单一事实源）；
- 回执解析（JSON `{optimized, rationale}`，容忍 ``` 围栏；解析失败全文降级）；
- 词表封闭与空稿拒绝（判据在 `contract/dto`，本包消费）。

非职责：

- **不落笔**：只产出"原文 + 优化稿 + 理由"三元组；回填由用户在对比预览卡上确认
  （前端 `prompt-optimizer-card.js`），本包没有任何写目标输入框的能力。
- 不持 LLM 连接：`Completer` 是窄端口（生产 = `seelectx.QuickChat` 适配）。
- 不写 wire：请求/回执形状在 `contract/dto.PromptOptimize*`。

## 文件结构

| 文件 | 职责 |
|---|---|
| `service.go` | `Service.Optimize`（唯一入口）、`systemPromptFor`（三目标取景框）、`userPromptFor`、`parseReply`（围栏容错/全文降级）、`Completer` 端口 |
| `service_test.go` | 三目标取景分化、原文原样回传、围栏容错、空稿/未知目标/无补全面拒绝 |

## 数据流

```text
GUI 对比预览卡（三处入口）
  → Bridge.OptimizePrompt(sessionID, targetKind, draft)
  → 板 prompt.optimize（host.invoke 隧道）
  → 宿主 UnitMethodPromptOptimize → promptopt.Service.Optimize
  → QuickChat 改写 → {Original, Optimized, Rationale}
  → 卡片双栏（可再编辑）→ 确认回填 / 取消恢复
```

## 依赖方向

允许：标准库、`contract/dto`。禁止：`application/*` 其它包、`boot`、`store`、引擎实现
（LLM 经 `Completer` 端口由装配处注入）。

## 并发、存储与错误语义

零状态（每次调用一次 LLM 往返），无锁、无持久化。空优化稿、未知目标、空草稿、
无补全面一律显式报错——绝不返回一张空右栏的卡。

## 扩展方式

新增优化目标：`contract/dto/prompt_optimize.go` 的 `PromptOptimizeTargetKinds` 加词表
项 → 本包 `systemPromptFor` 加取景框 → 前端 `prompt-optimizer-card.js` 的
`OPTIMIZER_TARGET_LABELS` 加展示名 → 三处入口任一处挂 `data-optimize-prompt`。

## Review 指南

- 三目标的 system prompt 必须分化（同一份 = 取景框失效，用例钉住）。
- `Original` 必须原样回传（卡片左栏事实源；改写它会破坏"取消恢复原状"）。
- 本包不许出现任何回填/写输入框的代码路径。

## 验证

```bash
go test ./application/promptopt/ -count=1 -v
go test ./gui/ -run TestPromptOptimizerPreviewCardEditsAndSyncsAllThreeTargets -count=1
node --test gui/frontend/dist/prompt-optimizer-card.test.mjs
```
