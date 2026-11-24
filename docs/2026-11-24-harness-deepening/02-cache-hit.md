# 上下文缓存命中提升方案

> 状态：方案（未实施，未改任何代码）
> 依据：`backend/engine/context/seelectx/assembler.go`、`kernel/task/context_l1.go`、`backend/tool/registry/registry_state.go`、`docs/arch/context-prefix-chain.md`
> 前提：你们的 prefix 结构**已经设计对了**，问题不在设计，在**一处位置错误 + 没有归因闭环**。

---

## 0. 结论先给

命中率提升不需要新架构。三件事：

1. **挪一个块**（记忆块从第 3 段移到尾部）——这是唯一的结构性断点；
2. **加一个归因**（每次未命中，记录"从第几段开始不一致"）；
3. **收一个边界**（插件切换不应发生在会话中途）。

前两件是改代码，第三件是改约束。都不大。

---

## 1. 现状：前缀结构其实是教科书级的

`assembler.go` 的投影顺序（从稳定到易变）：

| 段 | 内容 | 变化频率 | 是否应参与前缀 |
|---|---|---|---|
| 1 | system prompt（effort/skill 生成） | 低频 | ✅ |
| 2 | project 块（会话前预读缓存） | 会话级 | ✅ |
| 3 | **记忆块（按 query 选取）** | **每条消息** | ❌ **却被放在了这里** |
| 4 | 稳定前缀栈块（skill/compact，栈顶=now using） | 低频 | ✅ |
| 5 | 调用方静态块（plan authority / checkpoint / evidence） | 中频 | ⚠️ |
| 6 | WorkingHistory（累积 context） | 每轮追加 | — |
| 7 | 动态尾部栈块（plan/task） | 高频 | ❌（**但位置正确**，在末尾） |

这个排序的意图非常清楚：**前面稳定吃缓存，后面变化不伤前缀**。第 7 段把高频内容放末尾，是完全正确的做法。

两个支撑它成立的好细节（值得保留）：

- **工具面顺序稳定**：`backend/tool/registry/registry_state.go` L141 有 `sort.Strings(names)`。工具按名字排序生成 schema，顺序不会因为 map 遍历而漂移。这一条看着小，实际是命中率的地基——**工具面只要顺序抖一次，整条前缀就废一条**。
- **历史逐字不变**：`SanitizeProviderToolProtocol` 的注释明确写了"合法历史逐字不变（投影 == 已发出字节，前缀缓存不失效）"。这个约束是对的，不要动它。

---

## 2. 断点清单（按影响排序）

### 2.1 【唯一结构性问题】第 3 段记忆块

```go
Memories func(ctx context.Context, query string) []seelectx.PromptBlock
```

`query` = WorkingHistory 中最后一条非控制块 user 消息。

**每次用户换话题，`query` 变 → 记忆块变 → 第 4/5/6 段全部失去前缀。**

而第 4 段的名字就是"稳定前缀栈块"，注释写着"构成前缀缓存稳定段"。**我们把易变块放在了稳定段前面，等于给稳定段判了缓刑。**

保守估计：一次会话里用户消息 20 条，话题切换 5 次 → **5 次全量前缀重建**。每次重建的成本是「整个 system prompt + project + prefixStacks + 全部历史」的输入 token。

**修法**：挪到 `tailStacks`（与 plan/task 同段），或做成会话级固定块。

理由不只是缓存：记忆的语义就是"补充当前这一步"，它和第 7 段是同一类东西。**放在末尾既不伤缓存，又更贴近注意力焦点——两个目标同向，没有取舍。**

---

### 2.2 【设计性】插件切换 = 前缀全断

`switch_plugin` 会替换整块工具面。而工具面在请求里的位置是**最靠前**的（工具定义先于 system prompt 发送）。

所以一次 `switch_plugin` 调用：

```
工具面变 → system prompt 变 → 之后全部失效
```

这不只是"这一轮不命中"，而是**上下文里所有历史 token 都要按新前缀重新计费一次**。如果用户在长会话中途切了插件，代价是整段历史。

**修法（不改实现，改约束）**：
- 插件切换视为**会话边界事件**：切换后建议开新会话（或在新会话里继承一个"会话摘要"而不是继承全部历史）；
- 若必须原地切换，在 UI 上明确提示"切换插件会使上下文缓存失效，本轮成本上升"——**把这个事实告诉用户，比偷偷吞掉它更诚实**；
- 工具面本身应视为**一个 versioned blob**（哈希 → 内容），切换时记一条 `toolface_version` 事件，便于事后归因。

---

### 2.3 【中】第 5 段"调用方静态块"名不副实

注释写着"静态块（plan authority / task checkpoint / evidence）"。但：

- `task checkpoint` 随任务推进变化；
- `evidence` 随工具结果变化；
- `plan authority` 随 replan 变化。

**它们不是静态的**。它们被放在第 5 段（稳定段之后、历史之前），一旦变化，后面的历史全部失配。

**修法**：把 checkpoint/evidence 归到第 7 段（尾部）。真正静态的只有 `plan authority` 的**结构声明**部分——那部分可以留在第 5 段，把**内容**移到尾部。

原则：**留在第 5 段的东西，必须满足"整个会话不变"**。

---

### 2.4 【缺失】没有断点归因

现状是：`kernel/task/context_l1.go` L193 已经在消费 `cached_tokens`（provider usage），`contract/dto/context_usage.go` 也在做 usage 记录，`L1Snapshots` 有 `l1Stats`（命中/重建/失效归因）。

**但归因停在"L1 层"，没有到"段"层。** 也就是说：系统知道"这次没命中"，但不知道"从第几段开始不一致"。

**修法（这是本方案里性价比最高的一件）**：

给 7 个段各算一个稳定哈希，串成链：

```
segHash[1] = H(system)
segHash[2] = H(segHash[1] + project)
...
chainHash  = segHash[7]
```

每轮请求时拿 `chainHash` 与上一轮比较，记录**第一个不同的段号**，写进 `l1Stats`（它已经存在，只是粒度不够）：

```
prefix_break_at: 3   (memory block)
prefix_break_at: 5   (task checkpoint)
```

有了这个，`docs/arch/context-prefix-chain.md` 里那些"前缀失效归因"的推断，就不必再靠人读日志猜了。

**验收**：跑一次真实的多话题会话，输出一张"断点直方图"，看清到底是谁在打断。**在拿到这张图之前，任何优化都是猜。**

---

### 2.5 【缺失】provider 侧没有显式缓存标记

代码里 `cached_tokens` 是**读**出来的（消费 provider 回报），但没有任何 `cache_control` 类的**写**标记。

- 若主力是 **DeepSeek / OpenAI 系**：自动前缀缓存，无需标记，当前实现没问题；
- 若支持 **Anthropic 系**：需要在 system 与工具面上打 `cache_control: {type:"ephemeral"}`，否则命中率天然吃亏。

**修法**：在 `middle/protocol/` 的 strategy 层加一个能力位 `supportsExplicitCacheMarkers`，由 provider 决定是否给第 1、2、4 段打标记。**这是 provider 适配问题，不是上下文问题**——不要为了它改 assembler。

---

## 3. 想验证命中率，先得有一个能复现的对照

现在无法证明任何优化有效，因为：

- `README.md` 自陈"性能基线是 2026-08-05 的历史数据，当前代码尚未按同一口径复跑"；
- 没有固定 scenario 的命中率断言。

**建议加一个离线可跑的对照（不需要真实模型）**：

```
e2e/prefix_cache_test.go
  ├─ 构造一个固定 session（10 轮对话，含 3 次话题切换）
  ├─ 用 fake provider 记录每次请求的完整 prefix 字节
  ├─ 断言：第 N 轮与第 N-1 轮的最长公共前缀 ≥ 上一轮的 95%
  └─ 输出 prefix_break_at 直方图
```

用 fake provider 就够了——**前缀是否相同是纯字节问题，不需要真实模型参与**。这条测试一旦存在，任何破坏前缀的改动都会当场变红。

这也顺手解决了 `README.md` 里"没有可复现基线"的老问题。

---

## 4. 优先级

| 序 | 动作 | 改动量 | 命中率收益 |
|---|---|---|---|
| 1 | 记忆块移出第 3 段 | 1 处 | **高**（消除唯一结构性断点） |
| 2 | 加段级哈希 + `prefix_break_at` 归因 | ~100 行 | 中（但让后续所有优化可度量） |
| 3 | 第 5 段瘦身（checkpoint/evidence 移尾部） | 中 | 中 |
| 4 | `e2e/prefix_cache_test.go` 对照 | ~150 行 | 中（防回归） |
| 5 | provider 显式缓存标记 | 小 | 视 provider |
| 6 | 插件切换作为会话边界（约束/提示） | 小 | 中 |

**先做 1 和 2。** 1 是唯一的真 bug，2 是唯一让"优化"变成"工程"的东西。

---

## 5. 别做的事

- **不要为了命中率把工具描述砍短**。省下的 token 会以"模型不会用工具"的形式十倍还回来。
- **不要引入"前缀伪造"**——例如补空消息让两轮前缀对齐。`SanitizeProviderToolProtocol` 已经立了 `fabricate=false` 的规矩，别在这里破例。
- **不要在会话中途重排历史**（压缩除外）。历史逐字不变是当前设计里最值钱的一条不变量。
