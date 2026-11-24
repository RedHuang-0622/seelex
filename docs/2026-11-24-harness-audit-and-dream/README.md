# Seelex 架构审计、Harness/缓存/动效/文档治理与 Dream 详细设计

> 产出日期：2026-11-24
>
> 状态：**只读审计与设计提案（未修改任何生产代码）**
>
> 适用范围：工作包一次性产出（遵循仓库根目录 [`AGENTS.md`](../../AGENTS.md) §2 与 §12）。所有结论均基于当前仓库 `g:\Program\go\seelex`（HEAD `bf5dad17`）及上游运行时 `github.com/RedHuang-0622/Seele` 的实际源码核对。

---

## 快速导航

| 产物 | 主题 | 核心内容 |
|---|---|---|
| [`preview.html`](preview.html) | **交互式静态预览网页** | 单文件零外链离线 HTML，内置总览仪表盘、Harness 防降智矩阵、KV-Cache 前缀可视化、可交互的 **Motion Lab**（实时弹簧物理求解 + 50ms 流式 cadence + Reduced Motion 切换）、Docs 治理看板与 **Dream 触发门禁模拟器** |
| [`01-evaluation-and-harness.md`](01-evaluation-and-harness.md) | **项目综合评价 & Harness 防降智改进方案** | 44.1 万行 Go 仓库的量化体检、工程亮点与结构债务；6 项基于源码定位的降智根因（H1–H6）及低入侵改进方案 |
| [`02-context-cache-hit.md`](02-context-cache-hit.md) | **上下文缓存命中率提升方案** | 逐字节前缀链路审计；定位 `relatedMemoryBlocksForContext` 空命中回退 bug、Anthropic `cache_control` 缺失、`Usage` 缓存字段丢失、工具序与子代理前缀共享（C1–C6） |
| [`03-frontend-motion-language.md`](03-frontend-motion-language.md) | **前端动画语言描述与设计** | 基于 `FRONTEND-CONSTITUTION.md`、`styles.css` 与 `spring-motion.js` 的实测审计；「精密仪器 · 阻尼机械」统一动效语言规范与 `A01–A17` 动作表 |
| [`04-docs-governance.md`](04-docs-governance.md) | **`docs/` 历史文档治理方案** | 156 个日期工作包、824 份 Markdown、287 条断链（20.3%）的量化审计；主题→权威映射、三态元数据、`docs/archive/` 归档方案与 CI 门禁 |
| [`05-dream-design.md`](05-dream-design.md) | **Dream 实现详细设计文档** | 严格遵循 `AGENTS.md` §12（0–4 固定章节）：空闲期记忆巩固机制的灵感模型、伪代码、Mermaid 架构/时序图、现状缺陷表与 M0–M5 里程碑测试矩阵 |

---

## 核心结论速览（60 秒版）

1. **项目总体评价**：Seelex 是一个工程纪律远高于同类开源 Agent 的本地 Coding Agent Harness（53.3% 测试文件占比、清晰的分层契约、`permission-model-v2` 与 `context-prefix-stability-l1` 等高水准架构设计），但正处于高速演进后的**收敛期**：6 个 >1,000 行上帝文件、83 处工具注册、上游 `Seele` 传输层细节缺口以及 156 个历史文档包正在抬高维护与模型认知成本。
2. **Harness 防降智（最紧迫 3 项）**：
   - **P0**：修复上游 `Seele/agent/core/api/strategy_openai.go:98-124` 静默丢弃 `opts.MaxTokens`/`opts.Temperature` 及 `strategy_anthropic.go:346-368` 多 system 覆盖与 thinking `signature` 缺失；
   - **P0**：瘦身 `kernel/prompt/assets/assets/system/instructions.md`（298 行 → <100 行），将 `seelex-html` 87 行渲染手册与前端规范下沉为按需 Skill，移除已退役 `plan_*` 的负向提示（粉红大象效应）；
   - **P1**：收窄 83 工具暴露面为「核心 14 工具 + 领域按需展开」，并调整 `composeRequestTail` / `RenderTailBlocks` 避免合成 JSON 成为最后一条 `user` 消息。
3. **上下文缓存命中率（最紧迫 3 项）**：
   - **P0**：修复 `backend/engine/assemble/runtime_context.go:193-213` 空记忆纪元未锁定导致后续每轮按 `LastUserQuery` 动态插入 memory 块、击穿整条 KV-Cache 前缀的隐蔽缺陷；
   - **P0**：在 `Seele` 侧补齐 Anthropic 显式 4 断点 `cache_control: {"type": "ephemeral"}` 与 `types.Usage` 缓存命中字段（DeepSeek/OpenAI/Anthropic/Gemini），先可观测再优化；
   - **P1**：拆分 `SubagentCharter` 静态头与动态任务体，使并行 `fork_subagents` 共享父级或同批前缀缓存。
4. **前端动效语言**：当前前端已完成极克制的工业级基座（0 处 `transition: all`、0 处布局属性动画、仅 3 个 `@keyframes`、5 组弹簧物理预设 + 自动化契约测试）。建议收敛唯一硬编码 `80ms`（`styles.css:846`）、将 `settle` 阻尼比从 $\zeta \approx 0.732$ 收紧至 $\ge 0.88$ 以贴合精密仪器气质、统一 CSS/WAAPI 双轨选型规则，并增补 `A17` 后台静默巩固态服务 Dream。
5. **文档治理**：156 个日期包中 70%+ 已完成或被取代，`docs/README.md` 仅索引 16%，相对链接失效率 20.3%。建议推行 `active / superseded / archived` front matter、将已结项工作包迁入 `docs/archive/YYYY-MM/`、清理根目录 6.5MB 临时覆盖率与 `_tmp` 残余，并用 CI 脚本守住链接与目录纪律。
6. **Dream（睡眠期记忆巩固）**：Seelex 已具备 80% 的地基（`store/memory` 确定性追加账本、`backend/engine/schedule` 周期调度、`boot/sessiondapp` 跨进程 subagent、`permission-model-v2` 不可改派工单）。Dream 应作为独立领域包（`store/dream` + `kernel/dream` + `backend/engine/dream`）在空闲期异步执行「Orient → Gather → Consolidate → Prune」四阶段只读巩固，**零侵入主会话热路径与 KV-Cache 前缀**。
