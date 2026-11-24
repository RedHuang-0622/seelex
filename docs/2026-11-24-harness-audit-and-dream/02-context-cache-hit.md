# 上下文缓存命中率深度审计与提升方案

> 状态：**只读代码审计（未修改代码）**　日期：2026-11-24
>
> 参考基准：[`docs/arch/context-prefix-stability-l1.md`](../arch/context-prefix-stability-l1.md)、[`kernel/context/prefix_key.go`](../../kernel/context/prefix_key.go)、[`backend/engine/context/seelectx/assembler.go`](../../backend/engine/context/seelectx/assembler.go)、[`backend/engine/assemble/runtime_context.go`](../../backend/engine/assemble/runtime_context.go)。

---

## 1. 现状盘点：Seelex 已经做对了什么？

在开源 Coding Agent 中，Seelex 对 KV-Cache 前缀物理学的理解处于很高水准，已经落地的正确机制包括：

1. **稳定前缀投影序**（`backend/engine/context/seelectx/assembler.go:71-123`）：
   `system → project → memory → prefixStacks(skill/compact) → request.Blocks → WorkingHistory → tailStacks(plan/task)`。
2. **显式六格前缀键 `prefix_key`**（`kernel/context/prefix_key.go:51-68`）：按 `SystemPrompt / ProjectVersion / MemoryEpoch / CompactSeq / ToolsEpoch / ToolSignatures / RetainedFrom` 判定 L1 复用与失效归因。
3. **工具集纪元冻结 + 哨兵块**（`kernel/context/prefix_key.go:85-194`）：会话内通过 `frozenToolsFor` 锁定 `ToolCatalog`，权限/可用性变化时不改顶层 `tools` 字段，而是在回合边界追加 `⟦toolset⟧` 内部事件。
4. **指针式压缩而非滑窗平移**（`kernel/context/coordinator.go:699-750`）：正常轮次直接沿 `truth[retained_from:]` 线性增长，仅在达到 95% 软阈值或强制压缩时移动 `retained_from` 并推进 `compact_seq`。
5. **DeepSeek 工具轮输出边界修复**（`Seele/CHANGELOG.md:142`、`docs/2026-10-21-deepseek-output-boundary-cache/`）：assistant 的 `content`、`reasoning_content`、`tool_calls` 完整写回 history 并原样回放。

---

## 2. 六个真实存在的缓存命中率缺口（C1–C6）

尽管设计文档极其严谨，但逐行核对 `Seelex` 与 `Seele` 源码后，发现 **6 处会显著拉低真实线上缓存命中率的缺口**：

### C1（P0 · 隐蔽 Bug）：`relatedMemoryBlocksForContext` 空记忆纪元未锁定，导致后续轮次退回动态 `LastUserQuery` 击穿整条前缀

- **代码位置**：[`backend/engine/assemble/runtime_context.go:193-250`](../../backend/engine/assemble/runtime_context.go#L193-L250)
- **源码实证**：
  ```go
  // runtime_context.go:193-212
  func (r *Runtime) relatedMemoryBlocksForContext(ctx context.Context, query string) []seelectx.PromptBlock {
      if sessionID := runtimeSessionID(ctx); sessionID != "" {
          r.contextEpochMu.RLock()
          content := r.memoryEpochBySID[sessionID]
          r.contextEpochMu.RUnlock()
          if content != "" { // ◄── 漏洞：空串时当作"未冻结"
              return []seelectx.PromptBlock{{Name: "memory", ...}}
          }
      }
      // ◄── 退回按本轮 LastUserQuery 动态检索！
      return contextruntime.RelatedMemoryBlocks(st.CompactStackSnapshot(), query)
  }
  ```
  而在 `SetMemoryEpoch`（line 244-246）：
  ```go
  if content == "" {
      delete(r.memoryEpochBySID, sessionID) // ◄── 冻结为空时直接删 key！
  }
  ```
- **对命中率的影响**：只要某纪元冻结时 `FreezeMemoryEpoch` 返回空串（例如第 1 轮还没命中任何历史压缩帧，这是最常见情况），`memoryEpochBySID` 里就没有该会话记录。此后**每一轮都会落回 `RelatedMemoryBlocks(..., LastUserQuery)`**；一旦第 $k$ 轮用户提到了某个词命中了旧压缩帧，位置 #3（位于 `PrefixStacks` 和整个 `WorkingHistory` **之前**！）突然冒出一个 `memory` 块，**从位置 #3 到请求末尾整条历史 KV-Cache 瞬间 100% 失效**；下一轮没命中又消失，再次 100% 失效！
- **改进方案**：将 `memoryEpochBySID` 的值改为结构体 `type frozenMemory struct { initialized bool; content string }`。调用 `SetMemoryEpoch(sid, "")` 时标记 `initialized: true, content: ""` 而非 `delete`，在 `relatedMemoryBlocksForContext` 中只要 `entry.initialized == true`，空串就直接返回 `nil`（绝不回退动态查询），仅在压缩滚动或会话卸载时清除。

### C2（P0）：`Seele` Anthropic 策略零 `cache_control` 断点（Claude 系列缓存命中率为 0%）

- **代码位置**：[`Seele/agent/core/api/strategy_anthropic.go:323-440`](../../../Seele/agent/core/api/strategy_anthropic.go#L323-L440)
- **源码实证**：全仓库 `Seele` 中 `git grep "cache_control"` 为 **0 命中**。与 OpenAI/DeepSeek/Gemini 的自动隐式前缀缓存不同，Anthropic Messages API **必须显式声明 `cache_control: {"type": "ephemeral"}`** 才会创建和命中 Prompt Cache。
- **对命中率的影响**：使用 Claude 模型时，无论 Seelex 上层把前缀做得如何逐字节稳定，实际缓存命中率恒为 **0%**，输入成本为理论最优值的 **5×–10×**（Anthropic 缓存读价格为原价 10%）。
- **改进方案**：在 `AnthropicStrategy.BuildRequest` 中植入标准 **4 断点滚动策略**（满足 Anthropic 最多 4 个 breakpoint 限制）：
  1. **Breakpoint 1**：`tools` 数组最后一个工具定义（锁定整套工具 schema）；
  2. **Breakpoint 2**：`system` block 数组的最后一个块（锁定 `identity + environment + plugin + instructions + skill catalog`）；
  3. **Breakpoint 3**：静态前缀块末尾（`project + memory@epoch + compact@seq`）；
  4. **Breakpoint 4（滚动断点）**：`messages` 中倒数第 2 条（或上一轮末尾）消息的最后一个 content block——随着多轮工具调用推进，每次只需把最新 1 轮增量写入缓存，前 $N-1$ 轮 100% 命中。

### C3（P0）：`Seele` `types.Usage` 彻底丢失缓存命中指标，缺乏观测闭环

- **代码位置**：
  - [`Seele/types/model.go:49-53`](../../../Seele/types/model.go#L49-L53)：`Usage` 仅有 `PromptTokens`、`CompletionTokens`、`TotalTokens` 三个字段。
  - [`Seele/agent/core/api/strategy_openai.go:34-38, 77-81`](../../../Seele/agent/core/api/strategy_openai.go#L34-L38)：未解析 OpenAI/Gemini 的 `prompt_tokens_details.cached_tokens` 与 DeepSeek 的 `prompt_cache_hit_tokens` / `prompt_cache_miss_tokens`。
  - `strategy_anthropic.go` 未解析 `cache_read_input_tokens` / `cache_creation_input_tokens`。
- **对命中率的影响**：「没有度量就没有优化」。目前 Seelex 虽有 `prefixprobe` 离线探针测试，但真实会话里无法感知缓存是否因为某次改动悄悄掉回 0%，GUI 上下文用量条（`context-usage-bar.js`）也无法给用户展示实时缓存命中率与节省费用。
- **改进方案**：
  - 在 `Seele/types.Usage` 新增 `CachedInputTokens int`、`CacheCreationInputTokens int`；
  - 在 OpenAI/DeepSeek/Anthropic/Gemini 策略中统一映射填入（DeepSeek 优先取 `prompt_cache_hit_tokens`，OpenAI/Gemini 取 `prompt_tokens_details.cached_tokens`，Anthropic 取 `cache_read_input_tokens`）；
  - 在 Seelex `kernel/context/usage_view.go` 计算滑动窗口命中率 `CacheHitRatio = CachedInputTokens / PromptTokens`，并在 `prefix_key` 变化时记录「失效归因字段 + 当轮命中率断崖」日志。

### C4（P1）：工具列表序列化顺序的跨进程/刷新确定性加固

- **代码位置**：
  - [`Seele/tools/tools.go:349`](../../../Seele/tools/tools.go#L349)（`for name, entry := range r.state.Entries`）
  - [`Seele/tools/holder/holder.go:67, 114`](../../../Seele/tools/holder/holder.go#L67)（map 遍历）
- **对命中率的影响**：Go 的 map 遍历顺序在每次运行都会随机化。虽然 `kernel/context/prefix_key.go:201` 在计算 key 时做了 `sort.Strings(names)`，但如果传给 `BuildRequest` 的 `[]types.Tool` 切片本身顺序未在传输出口强制按 `Function.Name` 字典序排序，那么进程重启恢复会话、或切换热备账号时，`tools` 数组顺序就会变化，**从第 0 个字节起整条缓存全部失效**。
- **改进方案**：在 `Seele/agent/core/api` 的 `BuildRequest` 入口（以及 `Seele/tools` 导出 `Definitions` 处）统一对 `[]types.Tool` 按 `Function.Name` 做稳定升序拷贝；Go `encoding/json` 对 `map[string]any` 已保证 key 字典序，排序切片后即可保证工具段跨重启逐字节一致。

### C5（P1）：并行 Subagent / `fork_subagents` 无法共享前缀缓存

- **代码位置**：[`kernel/prompt/assets/promptassets.go:123-125`](../../kernel/prompt/assets/promptassets.go#L123-L125)（`SubagentCharter(SubagentData{Goal, NodeID, MaxLoops, MaxOutputTokens, Evidence})`）
- **对命中率的影响**：当主代理通过 `fork_subagents` 并行派发 4 个只读调研子代理时，每个子代理的 `system` 提示词里都嵌入了不同的 `NodeID`、`Goal` 和 `Evidence`。因为差异出现在 `system` 段，**4 个并行子代理彼此之间、以及它们与主会话之间，均无法共享哪怕 1 个 token 的前缀缓存**。
- **改进方案**：
  - 将 `SubagentCharter` 拆为两部分：
    1. **静态 `system` 段**：固定不变的子代理通用章程 + 相同的工具集 schema + 项目知识块（所有子代理 100% 逐字节相同）；
    2. **首条 `user` 消息**：承载每个子代理独有的 `NodeID`、`Goal`、`MaxLoops`、`Evidence`。
  - 效果：并行派发 $N$ 个同类子代理时，第 1 个预热前缀缓存，其余 $N-1$ 个立即命中 `system + tools + project` 全部前缀。

### C6（P2）：`WorkingHistory` 尾部动态帧与 `composeRequestTail` 的字节落盘闭环

- **代码位置**：[`kernel/context/coordinator.go:658`](../../kernel/context/coordinator.go#L658) 与 [`docs/arch/context-prefix-stability-l1.md:24-25`](../arch/context-prefix-stability-l1.md#L24-L25)
- **现状核对**：`context-prefix-stability-l1.md` 的不变量 `I1`（已发字节原样入 truth，禁止重渲染）与 `I2`（只追加不回改）已有清晰设计，L1 缓存与 `WireMaterial` 已落地大部，但仍需确认 `composeRequestTail` 拼入的 `workTable`/`environment` 是否每轮变化且是否被重复注入同一位置。
- **改进方案**：
  - 仅在 `workTable` 或 `environment` 内容 hash 相对上次发送**真正发生变化**时，才在当轮用户输入前附带 `<system-reminder>` 增量块（diff-only）；未变化时省略，既减少重复 token 又保持前序历史完全不变。
  - 配合 H4，将 `plan/task` 尾部帧只在状态变化时作为追加事件落入 transcript，而非每轮在 `WorkingHistory` 末尾动态拼装后丢弃。

---

## 3. 预期收益与度量验证体系

| 改进项 | 适用 Provider | 预期缓存命中率提升 | 测量与门禁方式 |
|---|---|---|---|
| **C1** 锁定空记忆纪元 | 全部（DeepSeek/OpenAI/Anthropic/Gemini） | 消除长会话偶发 100% 击穿（+15%~40% 稳定性） | 扩展 `runtime_memory_epoch_test.go`：验证空冻结后后续任意 query 均返回 nil |
| **C2** Anthropic 4 断点 | Anthropic Claude 全系 | **0% → 75%~90%**（输入费用降 ~70%+） | `strategy_anthropic_test.go` 校验 4 个 `cache_control` 落点 |
| **C3** `Usage` 缓存指标 | 全部 | 建立实时基线与回归报警 | 实时记录 `session_cache_hit_ratio` + 暴露至 GUI `context-usage-bar.js` |
| **C4** 工具序确定性 | 全部 | 消除冷恢复/重启后的首轮 0% 命中 | 连续 100 次构包字节 hash 一致性单测 |
| **C5** Subagent 静动态分离 | 全部 | 并行 `fork_subagents` 首轮前缀命中率 **0% → 60%+** | 断言多子代理 `system + tools` SHA-256 完全相等 |
| **C6** 尾部块 diff-only | 全部 | 减少每轮冗余尾部重算 200–800 tokens | `prefixprobe` 逐轮前缀公共长度占比 ≥ 85% |
