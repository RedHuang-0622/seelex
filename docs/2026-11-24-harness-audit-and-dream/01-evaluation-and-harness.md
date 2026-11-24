# 项目综合评价与 Harness 不给模型降智改进方案

> 状态：**只读代码审计（未修改代码）**　日期：2026-11-24
>
> 审计对象：`g:\Program\go\seelex`（HEAD `bf5dad17`）及上游 Go module `g:\Program\go\Seele`。

---

## 1. 项目整体评价（基于代码度量）

### 1.1 规模与工程健康度快照

| 指标 | 实测值 | 观察 |
|---|---|---|
| Go 源文件总数 | **2,848**（441,138 行） | 4 个月（2026-07-13 起）2,042 次 commit，迭代极快 |
| Go 测试文件数 | **1,519**（占比 **53.3%**） | 测试密度显著高于绝大多数开源 Agent 项目 |
| 前端代码形态 | 无打包器原生 ESM + 单 `styles.css`（7,648 行）+ `node --test` 契约测试 | 零构建链摩擦，但单 CSS 文件体量已接近维护拐点 |
| 文档文件数 | **1,186** 份 `.md`（其中 `docs/` 下 **824** 份，含 **156** 个日期工作包） | 极度重视设计留痕，但历史包堆积与断链已反噬可读性 |
| 工具注册点 | **83** 处 `RegisterTool(`（非测试代码） | 功能覆盖极全，但对模型注意力与固定 token 构成显著税负 |

### 1.2 核心亮点（值得坚持的工程资产）

1. **罕见的架构自觉与契约纪律**：`contract/` → `kernel/` → `middle/` → `application/` → `backend/` → `boot/` → `store/` 边界清晰，并通过结构测试（而非仅靠口头约定）守住依赖方向、单一实现与层叠阶梯。
2. **权限模型 v2（`docs/arch/permission-model-v2.md`）**：果断删除旧的多维主体/位向量/权限矩阵，收敛为「`SandboxMode × ApprovalPolicy` 两旋钮 + 工具自带 `Effect/Risk/AlwaysAsk/PathArgs` 声明 + 委派面不可改 mandate」，这是业界第一梯队的权限工程品味。
3. **前缀缓存工程意识**：已经抽象出 `prefix_key`（`kernel/context/prefix_key.go`）、工具目录纪元冻结（`frozenToolsFor` + `⟦toolset⟧` 哨兵）、`SanitizeProviderToolProtocol` 出口协议净化、DeepSeek 工具轮 `reasoning_content` + `content` 原样回放，以及 `store/memory` 确定性渲染（`TestRenderIsByteStable`）。
4. **前端宪法与可测性**：用 `motion-contract.test.mjs`、`layer-scale.test.mjs`、`style-baseline.test.mjs` 把视觉/动效规范变成自动化单测，而非停留在 PDF/Figma 里。

### 1.3 主要结构性债务

1. **巨型编排文件尚未完全收口**：
   - `kernel/task/task_context_state.go`（1,832 行）
   - `kernel/context/coordinator.go`（1,533 行）
   - `store/sessionstore.go`（1,457 行）
   - `gui/driver_deps.go`（1,249 行）
   - `boot/sessiondapp/tools.go`（1,104 行）
   - `backend/multiagent/teamwork/items.go`（1,103 行）
2. **上游 `Seele` 传输层与下游 `Seelex` 精细度失配**：`Seelex` 在上下文、缓存、权限、推演上已经做到非常细的工程控制，但 `Seele/agent/core/api/` 的 OpenAI/Anthropic 协议层存在参数丢弃、缓存断点缺失、Usage 字段不全等「底盘短板」，直接拖累上层效果。
3. **Harness 仪式感偏重**：系统提示词、工具数量、尾部合成帧和终态协议叠加在一起，容易在日常编码任务中对模型产生「降智（注意力分散 + 自我设限 + 输出截断）」。

---

## 2. Harness 不给模型降智的改进方案（H1–H6）

> 核心原则：**好 Harness 替模型扛机械约束，不替模型做多余的仪式感；把上下文留给代码与真实问题，而不是让模型背诵 300 行框架说明书。**

### H1（P0）：`Seele` 传输层静默丢弃 `MaxTokens`/`Temperature` 与 Anthropic Thinking `signature` 缺失

- **现象与代码位置**：
  1. [`Seele/agent/core/api/strategy_openai.go:98-124`](../../../Seele/agent/core/api/strategy_openai.go#L98-L124)：`client.go:523-532` 正确计算了 `opts.MaxTokens` 和 `opts.Temperature`，但 `OpenAIStrategy.BuildRequest` 构造 `openaiStreamRequest` / `openaiCompletionRequest` 时**只拷贝了 `opts.ReasoningEffort`，完全没有写入 `MaxTokens` 与 `Temperature`**！模型被迫回退到厂商默认值（如部分兼容端点默认 `max_tokens=4096`，长代码输出直接腰斩；或非推理模型使用偏高默认温度导致工具参数幻觉）。
  2. [`Seele/agent/core/api/strategy_anthropic.go:346-350`](../../../Seele/agent/core/api/strategy_anthropic.go#L346-L350)：遍历 `messages` 时遇到 `case "system"` 直接执行 `sys = *m.Content`，**后一条 system 消息会静默覆盖前一条**（若装配器或 `EnsureToolsetSentinelFor` 产生多条 `role: "system"`，前面整段 system prompt 会直接消失！）。
  3. [`Seele/agent/core/api/strategy_anthropic.go:366-368`](../../../Seele/agent/core/api/strategy_anthropic.go#L366-L368)：回放 `thinking` block 时仅写 `{"type": "thinking", "thinking": m.ReasoningContent}`，未透传 Anthropic Extended Thinking 要求的 `signature` 字段，导致 Claude 3.7+/4 多轮工具调用要么 400 报错、要么被迫丢弃推理链。
- **对模型智力的影响**：**直接降智**——输出被截断、系统指令丢失、多轮推理链断裂。
- **改进方案**：
  - 在 `OpenAIStrategy.BuildRequest` 中显式传递 `MaxTokens`（或针对新 OpenAI 推理模型映射 `max_completion_tokens`），并在非推理模型上传递 `Temperature`（推理模型按能力表跳过 `temperature`）。
  - `AnthropicStrategy.BuildRequest` 将所有 `role=="system"` 收集为 `[]anthropicSystemBlock`（保留多块且天然支持逐块挂 `cache_control`）；同时在 `types.Message` 增加 `ReasoningSignature string`，SSE 解析并原样回放。
  - 增加协议层 golden test：断言 `MaxTokens`、`Temperature`、多 `system` 块、`thinking.signature` 均出现在最终请求 JSON 中。

### H2（P0）：系统提示词过重、跨域混装与「粉红大象」负向指令

- **现象与代码位置**：
  - [`kernel/prompt/assets/assets/system/instructions.md:1-298`](../../kernel/prompt/assets/assets/system/instructions.md#L1-L298) 全文 **298 行**：
    - 第 161–247 行（**87 行，占 29%**）全篇是 `seelex-html` 沙盒 HTML/SVG/CSS token 编写细则；哪怕用户只是问一个 Go 并发 bug，模型每轮也要背着整份前端组件库手册。
    - 第 109–113 行把前端动效宪法硬编码进了全局 `instructions.md`，与非前端任务无关。
    - 第 93–95 行写着 *"Don't: call `plan_load` / `plan_run` / `plan_clear` / `plan_status`; the Plan tool family is retired"* ——这些工具早已退役不注册，在提示词里反复提它们的名字只会引发典型的**粉红大象效应**，浪费注意力并诱发幻觉调用。
    - 第 26–47 行（`Visible Intent Before Tools`）+ 第 135–160 行（`Task Terminal Protocol`）要求每次工具任务都要先写进度播报、结束必须调 `task_complete`/`task_failed`/`task_needs_user_decision`，对简单读文件/单步问答造成额外工具轮次与格式化心理负担。
- **对模型智力的影响**：系统提示词越长、规则越碎片化，模型在复杂推理时对真正关键约束的遵循度越低（Instruction Dilution），且额外 `task_complete` 调用会打断自然回答节奏并增加一次完整 LLM 往返延迟。
- **改进方案**：
  1. 将 `instructions.md` 瘦身至 **< 100 行**，只保留不可替代的 4 条核心原则：先读证后下结论、附件路径必须先读、简洁高效边界交付、安全与委派原则。
  2. 将 `seelex-html` 规范（87 行）抽离为按需激活的内置 Skill（或仅在 `skillCatalog` 中用 1 行摘要列出："需要可视化图表/对比时激活 `visual-answer`"），前端动效规则下沉到前端专属 Skill/插件。
  3. 删除已退役工具（`plan_load`/`plan_run`/`task_check_node`）的所有负向提醒——**工具不在 schema 里，模型本来就不会调**。
  4. 收窄 `Task Terminal Protocol` 适用范围：仅当会话存在显式 `Goal` 或多步 `Checklist` 时才要求调用 `task_complete`，普通对话直接以自然文本收尾。

### H3（P1）：工具面过宽（83 处注册）稀释工具选择准确率

- **现象与代码位置**：
  - 仓库非测试代码中共有 **83 处** `RegisterTool(` 调用（分布在 `boot/sessiondapp/tools.go`、`backend/engine/assemble/runtime_goal_tools.go`、`runtime_computer.go`、`backend/engine/agentprofile/tools.go` 等）。
  - `kernel/context/coordinator.go:671` 的 `CountFixedTokens(systemPrompt, tools)` 已经意识到工具 schema 会吃掉大量固定预算，但目前仍把大部分工具扁平地暴露给主会话模型。
- **对模型智力的影响**：研究表明工具数超过 ~20–25 个后，即便是旗舰模型的工具参数准确率与首轮选择准确率也会明显下降，同时 50+ 工具 schema 常占掉 8k–15k 固定 token。
- **改进方案**：
  - **两级工具暴露（保持会话内 catalog 冻结以保护缓存）**：
    - **核心常驻组（≤15 个）**：文件读写/搜索/编辑、Shell、`memory_search/write`、`subagent_dispatch`、`bg_manage`、`skill_activate`、`tool_search`（元工具）。
    - **领域能力组（按 Profile / Plugin / 显式激活进入）**：`computer_*`（仅开启桌面操控开关时进入）、`goal_*` 6 个治理工具（仅开启长任务 Goal 模式时进入）、`agent_*` profile 管理工具（合入管理能力或按需展开）。
  - 配合 `prefix_key.go` 的 `ToolsEpoch`：只有当用户切换模式或激活能力包时才 bump `ToolsEpoch` 并追加 `⟦toolset⟧` 哨兵。

### H4（P1）：请求尾部合成 `role: "user"` 帧抢占模型近因注意力

- **现象与代码位置**：
  - [`kernel/context/coordinator.go:658`](../../kernel/context/coordinator.go#L658) 调用 `composeRequestTail(currentInput, workTable, environment)` 把工作表和环境块拼在用户输入前后。
  - [`backend/engine/context/seelectx/assembler.go:120-122`](../../backend/engine/context/seelectx/assembler.go#L120-L122) 和 `RenderTailBlocks`（lines 223–239）在 `WorkingHistory`（含当前用户输入）**之后**，又追加了 1–2 条 `Role: "user"` 的裸 JSON 控制消息（`## 当前计划 (now using plan)\n{"plan_id":...}`、`## 当前任务 (now using task)\n{...}`）。
- **对模型智力的影响**：Transformer 的近因偏置（Recency Bias）对最后一条 `user` 消息极其敏感。当最后一条 `user` 消息不是用户的真实问题，而是机器生成的 JSON 状态块时，模型更容易把回复锚定在「更新任务/计划状态」上，而非直接回答用户。
- **改进方案**：
  - 保持「动态尾部帧在历史最末以保护 KV-Cache 前缀」这一正确物理位置，但将 `workTable`、`environment` 与 `plan/task` 帧合并为**结构化 `<system-reminder>` 块并放在当轮用户输入正文之前**（同一条 `user` 消息内：`[reminders]\n\n[user prompt]`），让用户的真实意图永远位于整条请求的**绝对最末位置**。
  - 对于历史回放（进入 truth 后），仍按 `I1` 字节冻结原则保留已发字节，不重渲染。

### H5（P2）：超长工具输出与子代理产物截断丢失尾部关键信息

- **现象与代码位置**：
  - `kernel/limit/limits.go:491` 设置 `MaxToolResultChars = 60000`（相比 `Seele` 默认 4000 已非常合理，且支持归档 `result_ref` + `read_tool_result` 回读）。
  - 但在子代理产物汇聚处（`backend/engine/assemble/fork_hash_judgment_test.go:60` 的 `forkNodeOutputMax` + `…`）仍采用**纯前缀截断**（保留开头、砍掉结尾）。
- **对模型智力的影响**：编译器报错汇总、`go test` 失败清单、Stack Trace 根因几乎总是出现在输出的**最后 20%**。纯前缀截断会让模型看不到失败结论，被迫反复重跑命令或盲猜根因。
- **改进方案**：
  - 统一所有工具/子代理截断策略为 **Head + Tail 保留（如 30% Head + 70% Tail）**，并在中间省略处明确标注：`[... omitted N chars / M lines; full output archived at result_ref=..., use read_tool_result(offset, limit) to inspect ...]`。

### H6（P2）：Effort 档位与底层模型参数映射透明化

- **现象与代码位置**：
  - `kernel/prompt/assets/promptassets.go:109-118` 已经做了一件非常正确的事——把四档 effort 提示词合并为一份，避免模型看到「我是 lite」就自我降智。
  - 但不同 provider 的推理参数语义差异很大（OpenAI `reasoning_effort` vs Anthropic `thinking.budget_tokens` vs DeepSeek 切换 `deepseek-reasoner` vs Gemini `thinking_budget`），目前 `Seele` 仅在 OpenAI 策略里透传了 `ReasoningEffort`。
- **改进方案**：在 `Seele` 各 Provider Strategy 中建立统一的 `Effort → Provider Reasoning Params` 映射表，确保用户调高 Effort 时模型真的获得了更多思考算力，而不仅是增加了 loop 上限。

---

## 3. 优先级路线图

| 优先级 | 编号 | 改动面 | 预期对模型质量收益 | 回归风险 |
|---|---|---|---|---|
| **P0** | H1 | `Seele/agent/core/api/strategy_{openai,anthropic}.go` | 消除截断、system 丢失与 thinking 断链 | 低（协议层单测可完全覆盖） |
| **P0** | H2 | `kernel/prompt/assets/assets/system/instructions.md` + Skill | 减少 ~65% 系统提示词噪音，降低无效工具轮次 | 低 |
| **P1** | H3 | `boot/sessiondapp/tools.go` + `backend/limit/policy` | 减少 50%+ 工具 schema 固定 token，提升选工具准确率 | 中（需同步 `tool_meta_declaration_test.go`） |
| **P1** | H4 | `kernel/context/coordinator.go` + `seelectx/assembler.go` | 恢复用户问题在最后位置的近因焦点，不损 KV-Cache | 中（需同步 `tail_frame_position_test.go`） |
| **P2** | H5/H6 | 截断策略 + `Seele` Effort 映射 | 减少测试失败定位轮次，释放高档位推理能力 | 低 |
