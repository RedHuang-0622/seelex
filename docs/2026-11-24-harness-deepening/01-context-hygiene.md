# 不让模型降智：上下文卫生（Context Hygiene）改进方案

> 状态：方案（未实施，未改任何代码）
> 依据：`backend/engine/context/seelectx/assembler.go`、`backend/limit/policy/decls.go`、`backend/tool/task/tools.go` 等实码
> 一句话：**模型不是被"难任务"打败的，是被我们每轮塞给它的东西稀释的。**

---

## 0. 先承认一件事

这个 harness 在"不降智"这件事上做对的部分，比大多数商业 harness 多：

- 上下文是**预算驱动**的，不是无限堆；
- 超大工具结果**归档成引用**（`result_ref`）而不是硬塞；
- `SanitizeProviderToolProtocol` 在 wire 出口做协议保证，且明确写了 `fabricate=false`——**绝不合成占位消息**（这是纪律，不是权宜）；
- 系统提示与 PromptBlocks **不写进 durable history**，只进请求（避免了污染持久化事实）；
- 窗口读取失败时"保守回退调用方历史"，不让请求失败。

所以下面的内容不是"你做得不好"，而是**这套已经相当克制的设计里，还剩几处结构性漏点**。它们不显眼，但每一处都在每轮、每个会话、每个子代理上重复扣分。

---

## 1. 降智的真实发生机制（先对齐概念）

"降智"不是模型变笨，是三件事的叠加：

| 机制 | 表现 | 在本 harness 里的对应物 |
|---|---|---|
| **注意力稀释** | 有效指令与噪音同处一个 context，模型给噪音分配了注意力预算 | 工具面 60+ 条 schema、6 对废弃别名、每条都带"请改用 X"的元指令 |
| **近因压制** | 请求末尾的内容权重最高，压过开头的中长期意图 | `tailStacks`（plan/task）被追加在 `WorkingHistory` **之后** |
| **有损转述** | 拿到的是上一轮的摘要，不知道哪句是事实哪句是推断 | compaction 摘要无`置信度/来源`标注 |
| **缓存断点抖动** | 前缀每轮变 → 模型看到"新"上下文 → 隐性重新推理 | 记忆块按 query 动态插入到前缀中段（详见 §2.1） |

---

## 2. 逐条病灶（每条都指向具体代码）

### 2.1 【最严重】按 query 动态选出的记忆块，被插在了稳定前缀段的中间

`backend/engine/context/seelectx/assembler.go` 定义的投影顺序是：

```
1. system prompt            （每轮动态生成）
2. project 块                （会话前预读，低频变化）
3. 记忆块                    ← 按“当前查询”从历史压缩段选取
4. 稳定前缀栈块（skill/compact）  ← 注释自称“前缀缓存稳定段”
5. 调用方静态块（plan authority / task checkpoint / evidence）
6. WorkingHistory（累积 context）
7. 动态尾部栈块（plan/task）
```

代码里的依赖签名写得很直白：

```go
// Memories 可选：按当前请求从历史压缩段选取相关记忆块（nil 不注入）。
// query 取 WorkingHistory 中最后一条非控制块 user 消息；返回 nil/空 → 不渲染记忆块。
Memories func(ctx context.Context, query string) []seelectx.PromptBlock
```

**问题**：`query` 随每条用户消息变化 → 记忆块内容变化 → 它**后面的一切**（第 4、5、6 段）在语义上都不再是"同一段前缀"。而第 4 段的名字就叫"稳定前缀栈块"、注释明确写着"构成前缀缓存稳定段"。

也就是说：**我们把一个高频变化的块，放在了唯一被声明为"稳定"的块之前。**

这是两个问题叠在一起：
- **缓存**：每次 query 变化，从记忆块之往后的全部内容失去前缀缓存（详见 `02-cache-hit.md` §2.2）；
- **降智**：模型每轮被喂进"与当前查询语义相关但历史位置错乱"的压缩碎片，这些碎片**没有来源标注、没有时间戳、没有"这是摘要"的标记**。模型无法区分"这是上一轮的原话"和"这是 30 轮前被压缩后的转述"。

**改法（三种，按侵入度排序）**：

| 方案 | 做法 | 代价 | 缓存收益 |
|---|---|---|---|
| A（推荐） | 记忆块移到 `tailStacks`，即请求末尾、当前输入之后 | 改 assembler 的拼接顺序 1 处 | 前缀完全稳定，命中率直接上去 |
| B | 记忆块改为**会话级固定**：会话开始选一次，整个会话不变 | 需引入"会话级 memory pin" | 前缀稳定，但记忆相关性下降 |
| C | 保留位置但加内容哈希短路：哈希不变则不重渲染 | 改动小 | 只在 query 语义未变时有效 |

A 的关键理由：**记忆的用途是"给当前这一步补充信息"，它天然属于尾部语义**，和 plan/task 栈帧是同一类东西。放在前缀中段是把尾部语义塞进了头部位置。

---

### 2.2 【严重】工具面上的 6 对废弃别名，占了 12 个槽位做 6 件事

`backend/tool/task/tools.go` 里是**真的注册了两个工具**，不是别名映射：

```go
t.deps.RegisterTool("todolist_init", ...)   // L66
t.deps.RegisterTool("todolist_add",  ...)   // L90
```

而 `backend/limit/policy/decls.go` L126-127 把两套名字并列写进白名单：

```go
"todolist_init", "todolist_add", "todolist_done", "todolist_status",
"task_add", "taskadd",
```

实际暴露给模型的成对冗余（以本会话实测工具面为准）：

| 冗余对 | 说明 |
|---|---|
| `todo_init` / `todolist_init` | 同一件事两个工具 |
| `todo_add` / `todolist_add` | 同上 |
| `todo_done` / `todolist_done` | 同上 |
| `todo_status` / `todolist_status` | 同上 |
| `task_add` / `taskadd` | 同上 |
| `switch_plugin` / `switch_mode` | 同一件事两种叫法 |

**代价被算在了三个地方**：

1. **每轮 token**：12 份 schema 常驻，其中 6 份的内容与另外 6 份重复；
2. **每轮判断**：模型在选择时必须先判断"这两个哪个是当前的"，这是一次纯浪费的推理；
3. **每轮噪音**：6 份描述里都带"deprecated 兼容旧名，请改用 X"——这是一条**元指令**，它不描述能力，只描述我们自己的迁移状态。模型被迫读我们的技术债。

更麻烦的是**白名单的多处复制**：同一批工具名在 `backend/limit/policy/decls.go`、`backend/limit/policy/policy.go`（L89、L140-141、L219）、`backend/tool/registry/policy.go`（L153）、`backend/tool/registry/router.go` 里各有清单。**增删一个工具要改 4–5 处**，漏一处就是权限或可见性 bug。

**改法**：
- 给注册层加 `Deprecated(string)` 记号 → 在 schema 生成时**过滤掉**（而非软保留）。工具面只保留一套名字。
- 保留兼容用一个 `alias` 表在**分发层**（名字 → handler）解决，不进 schema。
- 工具白名单从 4 份收敛为 1 份（`decls.go` 作 SSOT），其余引用它。

**预期**：工具数从 ~61 降到 ~55，但**理解成本降得比数字更多**——因为减少的全是"需要额外判断"的那部分。

---

### 2.3 【严重】compaction 摘要是"无标注的有损转述"

`backend/engine/context/seelectx/` 下 `dag.go`(28.7K)、`compressor.go`、`history_safety.go`(20.6K)、`gap.go`(11.6K) 构成压缩链，`docs/devlog/` 里 20+ 份记录佐证这条链反复迭代过。

但压缩后的产物进入 prompt 时，**没有带来源元信息**。模型看到的是一段看起来像"原始对话"的文本，实际是：

- 若干轮之前的对话被摘要过；
- 摘要由模型自己生成（有概率幻觉）；
- 摘要过程有丢弃（`gap` 概念的存在说明确实有"缺口"）。

**模型无法执行这条判断：「这句话是用户的原始要求，还是三轮前我自己总结的？」** 这就是降智的典型来源——不是信息少了，是**信息的可信度不可分辨**。

**改法（低成本、高收益）**：压缩块渲染时强制加上机器可读前缀，形如：

```
[compacted: turns 3–17 | by=summarizer v2 | confidence=derived | at=<ts>]
<摘要正文>
```

并在 `ResultRef` / `TaskCheckpoint` 的同族渲染里统一使用同一套标注语法。**只要模型能看见"这是摘要"，它的怀疑就会自动发生**，这比任何 prompt 指令都有效。

配套：`docs/devlog/compaction.md` 末尾的"当前实现"一节应明确列出**压缩保留什么、丢什么**（现在这个答案散在 20 份文档里）。

---

### 2.4 【中】`tailStacks` 的位置对，但它承载的东西过重

`assembler.go` 第 7 段把 plan/task 栈帧追加在 `WorkingHistory` **之后**，注释理由是"贴近当前输入、作为模型注意力焦点"——**这个理由是对的**。

但要注意它的副作用：plan/task 的完整栈帧（`plan_frame.go` 里有 `planFrameHash`、`planStack`、`replanInFlight`）如果体积过大，会构成**近因压制**——模型把注意力给了"计划目前长什么样"，压过了"用户此刻要什么"。

`kernel/task/coordinator.go` 的 `sessionTaskRuntime` 里同时挂着 `transcript`、`planStack`、`taskCheckpoints`、`pendingToolResults`、`memoryLedger`、`contextDraft`……这个结构本身就是"什么都能往里塞"的形状。

**改法**：给 tail 段加**硬预算**（比如不超过上下文预算的 15%），超了只渲染"栈顶 1 帧 + `(+N frames)` 摘要行。**尾部应该短而锋利，不该是第二个历史。**

---

### 2.5 【中】超大工具结果的截断线，会诱导"假完成"

GUI 侧单条工具输出超过 8000 字符只保留预览（README 已自陈），主链路侧有 `result_ref` / `big_tool_result` 机制。

危险不在截断本身，而在**截断没有在模型侧留下足够强的继续信号**。模型读到一段被截断的 README/日志，很可能认为"文件就这么多"，然后基于不完整事实给出结论——这是最贵的一种降智，因为它看起来完全成功。

**改法**：截断尾部必须由**系统生成**一行强标记，且包含"如何读回"的确切调用：

```
[truncated 34,210 chars — call read_file(path, start_line=812) to continue]
```

不是"已截断"这种描述，而是**下一步动作**。

---

### 2.6 【中】350 个 TODO/FIXME 会通过工具描述泄漏给模型

实测非测试源码中 `TODO|FIXME|XXX|HACK` 命中 **350 处**。它们本身不在 prompt 里，但工具描述、错误文案、配置说明是**手写的自然语言**，其中的不确定措辞（"暂不支持""部分实现""legacy 路径"）会以元指令形式进入模型视野。

**改法**：`e2e` 加一条门禁——**注册给模型的 description 不得包含"暂不支持/未实现/legacy/deprecated"以外的模糊措辞**，且 deprecated 必须走 §2.2 的过滤通道，不进 schema。

---

### 2.7 【轻】145 个 interface 与"锁序注释"：给人看的复杂度，也会消耗模型

20.7 万行 / 233 个包 / 145 个 interface 声明。`kernel/task/coordinator.go` 里 5 把锁（`stateMu`/`draftMu`/`requestMu`/`planMu`/`Core.ViewMu`）需要 6 行注释解释顺序。

这些不进 prompt，所以不直接降智。但它们让**本项目的 AI 维护者**（也就是正在读代码的那个模型）每次都要消耗大量 context 去重建锁序——这属于"间接降智"，会在长会话后段显著抬高出错率。

**改法**：把锁序、不变量做成**一份可被 embed 的短文档**（≤500 字），由工具在需要时按需读，而不是散落在 40 个文件的注释里。

---

## 3. 优先级与预期收益

| 序 | 动作 | 改动量 | 收益 |
|---|---|---|---|
| 1 | 记忆块移出前缀中段（§2.1 A） | 1 处拼接顺序 | 缓存命中↑↑，噪音↓ |
| 2 | 废弃别名从 schema 过滤（§2.2） | 注册层 + 白名单收敛 | 工具面 −6，判断成本↓ |
| 3 | 压缩块加来源标注（§2.3） | 1 个渲染函数 | 幻觉率↓，可审计 |
| 4 | tail 段硬预算（§2.4） | 1 处裁剪 | 近因压制↓ |
| 5 | 截断标记带下一步动作（§2.5） | 1 处文案 | 假完成↓ |
| 6 | description 措辞门禁（§2.6） | 1 个 e2e 测试 | 长期防腐 |

---

## 4. 一条不该做的建议

**不要引入"上下文压缩得更狠"这条路。**

现在的 harness 已经在做预算驱动的压缩，再加码只会把更多信息变成无标注的摘要——那是**用降智换 token**。正确的方向是"减少进入 context 的垃圾"（本节 §2.1/§2.2），而不是"把垃圾压得更小"。

同理，不要为了省 token 去砍工具描述。工具描述是模型唯一的 API 文档，砍它等于让人蒙着眼睛调接口。
