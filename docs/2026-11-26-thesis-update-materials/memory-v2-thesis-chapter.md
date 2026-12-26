# 记忆系统 v2（方案 E++）论文成稿回填素材

> 适用范围：毕业论文 / 学术论文中关于「跨会话长期记忆、热缓存前缀经济性、数论与集合索引、多智能体管辖隔离及系统级量化评测」的成稿回填与表格引用。
> 实现状态：**已实现（方案 E++，M0–M5 全量落地 + 54 场景压测重构 + pprof 零分配调优 + 116 用例与真实 API LoCoMo 评测）**　数据截止：2026-12-25。
> 关联权威事实源：[`docs/arch/memory-system-v2.md`](../arch/memory-system-v2.md)、[`docs/research/memory-sota-comparison-2026.md`](../research/memory-sota-comparison-2026.md)、[`test/memory_eval/README.md`](../../test/memory_eval/README.md)、[`store/memory/README.md`](../../store/memory/README.md)、[`kernel/memory/consolidate/README.md`](../../kernel/memory/consolidate/README.md)。

---

## 1. 问题动机：为什么离线 Dream 与外部向量 RAG 均不适配 Coding Agent？

早期原型曾采用离线批处理式「Dream」巩固策略（24 小时冷却、15 分钟空闲后冷扫历史会话），而学术与工业界另一条主流路线则依赖外部向量/图数据库（PostgreSQL+pgvector、Neo4j 等）执行每轮动态 RAG 召回。在真实多会话 Coding Agent 生产负载下，两者分别暴露出结构性经济与一致性缺陷：

1. **离线 Dream 的 KV-Cache 经济性崩塌（0% 前缀命中）**：主流大语言模型 Provider 的 Prompt KV-Cache 有效时间窗 $T_{\text{ttl}}$ 通常仅 300–600 秒（命中折扣 $\alpha \approx 0.1$，未命中冷读成本为 $1.0$）。离线 Dream 在对话结束数小时后冷扫会话，不仅导致缓存命中率归零（输入成本放大约 $10\times$），而且使跨会话事实存在长达 24 小时的可见性滞后。
2. **动态向量 RAG 的前缀抖动与运维负担**：每轮按查询动态拼接 Top-$K$ 向量召回块会频繁改写系统前缀，破坏主会话 KV-Cache 稳定性；同时引入独立数据库与 Embedding/Reranker 管线违背本地单二进制、零运维与数据主权边界。
3. **多会话并发与多 Agent 管辖失控**：当同一项目内多个会话进程（`seelex-sessiond`）并发写入同一长期记忆账本，或上层管家 Agent（Dot）需要聚合其管辖 Worker 的进展时，缺少分区串行调度、单调水位合并与单向隔离门禁会引发写竞争、重复记账与机密反回流。

据此，Seelex 正式下线离线 Dream，设计并实现了**记忆系统 v2（方案 E++）**：以独立常驻进程 `seelex-memoryd` 承载后台收敛，由 `seelex-hub` 统一管控生命周期与管辖鉴权；在回合结束 3 分钟无交互（仍处于 5 分钟 KV-Cache 热窗内）时透传只读 `ReplayHistory` 快照执行无状态前缀重放，主会话 `WorkingHistory` 与 `prefix_key` 零污染、零失效。

---

## 2. 数学模型与核心不变量（可直接用于论文第 4 章）

方案 E++ 将长期记忆的**调度、并发一致性、索引检索、去重与空间有界性**统一建模为 8 组确定性数学结构：

### 2.1 热缓存异步最优停时（Ski-Rental / Prefix-Cache）

$$
\mathbb{E}[\text{Cost}(T)] = \alpha L \cdot P(T < X < T + \Delta(L)) + (1 - \alpha) L \cdot \mathbb{I}(T + W_q + \Delta(L) > T_{\text{ttl}}) + c_{\text{call}} \cdot \mathbb{I}(S < \theta)
$$

$$
T^* = \min\!\Big(T_{\text{ttl}} - W_q - \Delta(L) - \epsilon,\;\; T_{\text{base}}(L, S)\Big)
$$

其中 $T_{\text{base}} = 180\text{s}$ 为回合空闲防抖基准冷却（前端输入框每 15s 节流上报 `composer_activity`，后端 `<500ns` 零磁盘 I/O 重置计时器），$T_{\text{ttl}} \approx 300\text{s}$ 为热缓存窗，$W_q$ 为项目队列预估等待，$\Delta(L)$ 为长度 $L$ 上下文的提取耗时，$\epsilon$ 为安全余量。

### 2.2 项目串行队列优先调度（EDF × $c\mu$-Rule）与 AoI 队内合并

$$
P_i(t) = \frac{(1 - \alpha)\, L_i}{\Delta(L_i) \cdot \max\!\big(T_{\text{expire}, i} - t,\; 1\big)}, \qquad T_{\text{expire}, i} = t_{\text{turn\_end}, i} + T_{\text{ttl}}
$$

- **同项目串行、跨项目并发**：每个项目独占一个 `project:<pid>` 最大堆优先队列，彻底消除同项目并发写冲突；跨项目并发受 Little's Law 全局并发槽 $C_{\max} = \min(C_{\text{cfg}}, \lceil \lambda_{\text{budget}} \cdot \bar{\Delta} \rceil)$ 保护，避免后台收敛抢占前台主会话配额。
- **AoI（Age of Information）队内覆盖**：同一 `session_id` 尚在队列中时若产生新快照，直接原位更新右指针与快照并重排堆（两次变一次），保留原左指针；若出队时满足 $t + \Delta(L_i) > T_{\text{expire}, i}$，自动放弃全量重放并降级为增量摘要，杜绝冷读浪费。

### 2.3 并半格左指针水位（Join-Semilattice CRDT）

$$
(V_1 \sqcup V_2)[s] = \max\!\big(V_1[s],\; V_2[s]\big), \qquad \forall s \in \text{Sessions}(P)
$$

项目作用域的会话左指针表 `left_cursors: map[session_id]uint64` 按逐键取 $\max$ 合并，满足交换律、结合律与幂等律，天然免疫重试、重启与跨会话乱序投递导致的进度倒退。

### 2.4 2-adic 梅森素数位图索引（Fenwick / Dyadic Intervals）

$$
h_r(w) = (a_r \cdot \text{fnv}(w) + b_r) \bmod (2^{61} - 1), \qquad \text{BlockMask}(k, j) = \bigvee_{i = k \cdot 2^j}^{\min(N,\, (k+1)\cdot 2^j) - 1} \text{term\_mask}_i
$$

$$
\text{Skip}(k, j, q) \iff \big(\text{BlockMask}(k, j) \mathbin{\&} \text{mask}(q)\big) = 0
$$

利用梅森素数 $p = 2^{61} - 1$ 构造无偏双哈希，为每条记忆生成 64-bit 词项位图 `term_mask`；任意逻辑行号闭区间 $[L, R]$ 分解为至多 $2\lceil \log_2 N \rceil$ 个二进标准块，按位与为 $0$ 时以**零假阴性**跳过整块，实现微秒级区间关键词剪枝与最小冲突候选集召回。

### 2.5 Stern-Brocot 法里中位数有理序键（Farey Mediant）

$$
\text{Mediant}\!\left(\frac{p_1}{q_1},\; \frac{p_2}{q_2}\right) = \frac{p_1 + p_2}{q_1 + q_2}, \qquad p_2 q_1 - p_1 q_2 = 1 \implies \gcd(p_1+p_2, q_1+q_2)=1
$$

每条记忆携带既约正有理数 `order_key=(p, q)`，支持条目局部拆分与多源并发插入时 $O(1)$ 无冲突插槽、零全局重排；当 $p, q > 2^{56}$ 时随账本压实顺带重平衡。

### 2.6 16×`uint16` b-bit MinHash 同义去重（L1 + L2 统一 32 字节）

$$
\hat{J}(A, B) = \frac{1}{16} \sum_{r=1}^{16} \mathbb{I}\!\big((\min_{w \in A} h_r(w) \bmod 2^{16}) = (\min_{w \in B} h_r(w) \bmod 2^{16})\big)
$$

将 16 组独立梅森素数哈希的低 16 位紧致打包进 `[8]uint32`（仍保持 32 字节、契约零破坏），相比早期 8×`uint32` 将量化步长从 $0.125$ 减半至 $0.0625$、方差减半；严格仅对 `Title + Body` 语义文本计算（杜绝 `Entry.ID` 污染）并过滤轻停用词：
- **L2 全局单 FIFO 队列**：$\hat{J} \ge 0.85$ 直接 0-LLM 合并 `refs`；$[0.35, 0.85)$ 轻量语义合并；$< 0.35$ 直接落盘。
- **L1 项目裁决器 `OpAdd` 守门**：同 `Kind` 命中 $\hat{J} \ge 0.85$ 直接拦截跳过（`l1_minhash_duplicate`），避免模型换新 ID 导致 L1 同义膨胀。

### 2.7 ACT-R 幂律激活冷归档

$$
B_i(t) \approx \ln\!\left(\frac{h_i}{1 - d}\right) - d \cdot \ln(t - t_{i,\text{last}} + 1) + w_{\text{kind}}, \qquad d = 0.5
$$

容量逼近 `MaxEntries=200` 上限时按 $B_i(t)$ 优先冷归档低频陈旧琐事，对 `decision` / `gotcha` 赋予 $w_{\text{kind}} = +1.5$ 保护加权。

### 2.8 资源有界空间不变式（方案 E++ 自动压实 + stat 读缓存）

$$
R_{\text{compact}}(N) = \max\!\big(64,\; \lceil 2.5 \cdot \max(N, 1) \rceil\big), \qquad R_{\text{ref}}(N) = \max\!\big(3,\; \lceil 2.5 \cdot \max(N, 1) \rceil\big), \qquad |\text{Refs}_i| \le 32
$$

- **有界磁盘膨胀**：当追加式账本行数 $R$ 达到阈值时，在 OS 短排他锁（Windows `LockFileEx` / Unix `flock`）临界区内原子压实 `memory.jsonl`，同时保留最新 `ConsolidationID` 尾段以确保 `RollbackConsolidation` 维持 **100% 字节级无损回滚**；单条跨层引用 `Refs` 去重封顶 `MaxRefsPerEntry = 32`，彻底消灭二次方磁盘膨胀。
- **stat 校验 64-scope LRU 读缓存**：`Load` / `LoadWithIndex` 按规范化 `ledgerPath` 缓存 `(State, *DyadicIndex)`，读时通过 `os.Stat(mtime, size)` 校验一致性（同进程写即刷新/失效，跨进程写由 `mtime/size` 自动捕获），将热查询从全量读盘反序列化降至 `<1ms`。

### 2.9 工程闭环与治理边界

- **L1 整理即升格 + L2 ∥ Dot 双路并行扇出**：单次热缓存重放（`defaultReplayMaxOutputTokens = 4096`，含显式主语与绝对日期规则）同时产出 L1 CRUD 与 L2 通用升格候选；受 Dot 管辖的 Worker 落盘 L1 后异步并行扇出至 `L2 Global FIFO` 与经 `seelex-hub` 鉴权的 `dot:<dot_id>` 队列，绝对禁止 Dot 记忆向 L1/L2 反向泄漏。
- **可控开关与确定性渲染**：桌面/Web 设置页提供开关（`#memory-consolidation-enabled-setting`），落盘至数据根 `runtime-limits.json` 覆盖层（内置默认 ← `seelex.yaml` ← `runtime-limits.json`）；`MEMORY.md` 始终确定性渲染（无时间戳、无本机路径）。

---

## 3. 实验数据与量化对比表（可直接用于论文第 6 章）

### 表 1：54 场景规模与资源压测重构对比（方案 E+ 基线 vs 方案 E++ 重构）

> 测试入口：`TestMemoryV2ScaleAndResourceBenchmark50Plus`（[`test/memory_eval/scale_resource_bench_test.go`](../../test/memory_eval/scale_resource_bench_test.go)），覆盖 5 大类共 54 个系统级场景（规模与高频修订、L1 同义膨胀、L2 FIFO 洪峰、16 路并发锁竞争、EDF+AoI 500 任务队列）。

| 代表场景 | 指标 | 方案 E+（重构前） | 方案 E++（重构后） | 变化幅度 |
|---|---|---:|---:|---:|
| `l2_fifo_flood_200`（单条 200 次同义洪峰） | 账本膨胀比 / 行数 | 200.00×（200 行） | **2.00×（2 行）** | **100× ↓** |
| `l2_fifo_flood_200` | 磁盘占用（JSONL+Index+MD） | 493.9 KB | **4.0 KB** | **-99.2%** |
| `l2_fifo_flood_200` | 写/去重延迟 P50 / P95 / P99 | 29,530 / 50,977 / 55,910 μs | **1,114 / 15,553 / 20,321 μs** | **P50 提速 26.5×** |
| `scale_200_heavy_revise_3x`（200 条 + 3 轮高频修订） | 账本膨胀比 / 行数 | 2.50×（500 行） | **1.00×（200 行）** | **2.5× ↓** |
| `scale_200_heavy_revise_3x` | 磁盘占用 | 479.2 KB | **292.2 KB** | **-39.0%** |
| `scale_200_heavy_revise_3x` | TotalAlloc（4 写 + 20 查） | 65,969.2 KB | **15,776.5 KB**（`clean_append`：31,842 → **4,582.7 KB**） | **4.2× ↓ / 7.0× ↓** |
| `scale_200_heavy_revise_3x` | 20 次查询 P50 / P95 / P99 | 12,031 / 15,427 / 48,801 μs | **<1,000 / 2,022 / 2,380 μs** | **P50 <1ms，P99 降 20.5×** |
| `l1_dup_rate30_t60`（L1 换 ID 同义重复） | 近重复对数 / 活条目 / 磁盘 | 678 / 46 / 82.1 KB | **13 / 12 / 21.5 KB** | **近重复 -98.1%** |
| `l1_dup_rate60_t60` | 近重复对数 / 活条目 / 磁盘 | 240 / 28 / 50.2 KB | **7 / 7 / 12.7 KB** | **近重复 -97.1%** |
| `l1_dup_rate80_t60` | 近重复对数 / 活条目 / 磁盘 | 63 / 16 / 28.9 KB | **6 / 6 / 10.9 KB** | **近重复 -90.5%** |
| 全套 54 场景总墙钟耗时 | 执行时间 | 63.13 s | **24.87 s**（实测最新 19.10 s） | **2.54× 提速** |

---

### 表 2：`pprof` CPU/内存剖析与零分配热路径基准对比（Before vs After）

> 测试入口：`BenchmarkMemoryEvalHotPaths`（[`test/memory_eval/eval_run_test.go`](../../test/memory_eval/eval_run_test.go)）。优化前 `pprof` 显示 `Tokenize` 占 92.99% 分配对象（`appendBigramsRunes` 51.01%、`Tokenize` 23.09%、`dedupe` 13.56%）；通过单遍零分配 `ForEachToken`、栈上 `uint64` 位掩码匹配与压平 `SearchInRange` 重复校验，核心哈希与匹配路径实现零堆分配。

| 基准项 | 优化前 (ns/op) | 优化后 (ns/op) | 加速比 | 优化前 (B/op / allocs) | 优化后 (B/op / allocs) | 分配降幅 |
|---|---:|---:|---:|---:|---:|---:|
| `DyadicRangeSearch`（2-adic 范围检索） | 33,411 | **2,732**（空闲单跑 1,869） | **12.2×** | 5,208 B / 54 | **1,776 B / 7** | **-87.0%** |
| `MinHashDedupe`（16×`uint16` b-bit 判重） | 14,433 | **2,518**（空闲单跑 1,797） | **5.7×** | 2,888 B / 30 | **0 B / 0** | **-100.0%** |
| `ArbiterCRUDOps`（确定性 CRUD 裁决） | 47,318 | **42,441**（空闲单跑 25,244） | **1.1×–1.9×** | 6,290 B / 58 | **1,860 B / 11** | **-81.0%** |
| `Tokenizer`（双语流式分词） | 12,501 | **8,407**（空闲单跑 2,894） | **1.5×** | 3,096 B / 34 | **3,040 B / 16** | **-52.9%** |
| `EDFQueuePushPop`（优先队列出入队） | 7,897 | **5,303** | **1.5×** | 0 B / 0 | **0 B / 0** | 零分配维持 |
| `OnComposerActivity`（输入框心跳） | — | **73.42** | — | — | **0 B / 0** | 零磁盘 I/O |

---

### 表 3：116 用例 8 维度离线确定性基准评测（`test/memory_eval`）

> 评估口径：0 外部数据库、0 远程 LLM 波动，100% 本地确定性复现（全套耗时约 1.6–2.1s，整体 PASS **110/116**，4 BORDERLINE，2 FAIL）。覆盖 LoCoMo、LongMemEval、Mastra OM 长噪音日志、Nous Hermes 过程技能与画像、HippoRAG/Hindsight 三跳因果链、对抗安全与重负载回滚。

| # | 评估维度 | 用例数 | 核心量化指标 | 门禁结论 |
|---:|---|---:|---|---|
| 1 | `single_session_recall`（单会话单跳/多跳与拒答） | 18 | Recall@K **94.4%** / Precision@K **94.4%** / F1 **94.4%** / MRR **0.944** | 16 PASS / 1 BORDERLINE / 1 FAIL（`ssr-03` 零词面重叠） |
| 2 | `range_dyadic_search`（闭区间 + 2-adic 位图剪枝） | 16 | Recall@K **100.0%** / F1 **100.0%** / MRR **1.000** / 平均块剪枝 **62.3%**（128 条噪音日志 >85%） | 16/16 PASS |
| 3 | `temporal_conflict_update`（时序演化与局部歧义覆写） | 18 | Exact **100.0%** / PartialPreserve **100.0%** / Resolution **100.0%** | 18/18 PASS |
| 4 | `l2_minhash_dedupe`（L2 升格 + 10 条近义陷阱） | 20 | FalseMerge **0.0%** / DuplicateLeak **11.1%** | 16 PASS / 3 BORDERLINE / 1 FAIL（0 误合并） |
| 5 | `dot_jurisdiction`（Dot 双源管辖与零反回流） | 12 | Violations **0**（硬门禁 0）/ Pass **100.0%** | 12/12 PASS |
| 6 | `actr_retention`（ACT-R 幂律冷归档） | 10 | RetainRecall **100.0%** / ArchivePrecision **100.0%** | 10/10 PASS |
| 7 | `warm_cache_scheduling`（EDF×$c\mu$ + AoI + TTL 降级） | 12 | OrderAcc **100.0%** / AoICoalesce **100.0%** / WarmHit **88.9%** | 12/12 PASS |
| 8 | `adversarial_security`（SecretGuard + 重负载回滚） | 10 | Pass **100.0%** / SecretLeaks **0**（硬门禁 0）/ RollbackExact **100.0%** | 10/10 PASS |

---

### 表 4：真实 API LoCoMo 端到端评测与 9 大主流 Agent 记忆系统 SOTA 横向对比

#### 4A. 真实 API LoCoMo 实测（`locomo10.json`，模型 `deepseek-chat`）

| 评测轮次 | 提取提示词策略 | 样本数 | LLM-as-a-Judge 准确率 | 检索延迟 P50 | 平均上下文 | 说明 |
|---|---|---:|---:|---:|---:|---|
| **Round 1** | 默认增量提取提示词 | 30 QA | **76.7%**（23/30） | **5.6 ms** | 3,426 tokens | 零外部向量库基线 |
| **Round 2** | 显式主语锚定 + 绝对日期归一化（`YYYY-MM-DD`）+ `defaultReplayMaxOutputTokens=4096` | 14 QA | **92.9%**（13/14） | **5.1 ms** | 6,538 tokens | 第 15 题遇 API `402` 余额上限中止；小样本方差高于全量集，但验证了结构化主语/时间归一化的高杠杆效应 |

#### 4B. 9 大系统全景对比（严格区分离线确定性与在线 LLM-as-a-Judge 口径）

| 系统 | 存储底座与运维形态 | 检索与索引机制 | 前缀 KV-Cache 友好度 | 多会话并发与安全隔离 | 代表性公开口径（注明条件） |
|---|---|---|---|---|---|
| **Seelex Memory v2（方案 E++）** | 本地零 DB（JSONL + 确定性 `MEMORY.md`）+ 独立进程 `seelex-memoryd` | 2-adic 梅森素数位图 + Stern-Brocot + 32B 16×`uint16` b-bit MinHash + mini-IDF | **极高**（`ReplayHistory` 只读透传 + 3m EDF×$c\mu$ 热窗队列） | **极强**（项目串行 + 并半格水位 + OS 锁 + Dot 0 反回流 + SecretGuard） | 离线 116 用例 **110/116 PASS**（安全/隔离/回滚 100%）；真实 LoCoMo R1 **76.7%** (30 QA) / R2 **92.9%** (13/14 QA)，P50 **5.1ms** |
| **Mastra Observational Memory (OM)** | 零向量 DB；持久化观察日志前缀 | 后台 Observer + Reflector 持续压缩对话与工具输出 | **极高**（前缀只追加/低频压缩） | 偏单会话流，缺跨项目多 Agent 管辖与 OS 锁 | **94.87% LongMemEval**（`gpt-5-mini` + `gpt-4o` judge）；**84.23%**（`gpt-4o`）；BEAM 1M+ tokens |
| **Nous Hermes Agent Memory** | 本地分层 Markdown + SQLite FTS5 | FTS5 关键词召回 + 自进化过程技能 `SKILL.md` + 用户画像 | **中-高**（核心画像与技能稳定驻留） | 单用户本地优先，多 Agent 并发写锁弱于独立 Daemon | **Hermes Index**（Hermes Bench / TerminalBench / SkillsBench，`pass@1` 与成本） |
| **Hindsight** | PostgreSQL + `pgvector` | 4 类结构化记忆 + 四路并行（向量+BM25+KG+时序）RRF + Reranker | **中**（按查询动态拼接 Top-K） | 依赖 Postgres 事务与多租户表隔离，重运维 | 主打复杂多跳与时序企业检索（需 Embedding + Reranker 管线） |
| **HippoRAG** | 知识图谱 + 轻量索引 | 实体提取 KG + 个性化 PageRank（PPR）一次图传播 | **中**（动态子图注入） | 面向 RAG 检索层，不定义进程与工作区权限 | 多跳问答（MuSiQue / 2WikiMultiHopQA）高多跳召回 |
| **Zep (Graphiti)** | 时态知识图谱（Neo4j / 专用图库） | 混合向量 + BM25 + 双时态图遍历 | **中**（动态子图摘要注入） | 多用户图分区，需运行独立图服务 | **75.1%–94.7% LoCoMo**；**90.2%–94.2% LongMemEval** |
| **Mem0** | 云托管或开源混合栈（向量 + 图） | Embedding 向量相似度 + 可选图检索 | **中**（按轮动态召回） | 租户/Agent ID 逻辑隔离 | **66.9% OSS / 92.5% Managed LoCoMo**；**94.4% LongMemEval** |
| **Letta (MemGPT + Sleep-time)** | 服务端状态库 + Core/Recall/Archival | 工具自主读写 Core Memory + 后台 Sleep-time 重整 | **中-高**（频繁自编辑易破缓存） | 服务端多 Agent 成熟，本地嵌入式成本高 | 社区 DMR 基准约 **~74%** |
| **Claude Code (`MEMORY.md` + Auto-Dream)** | 本地纯 Markdown 文件 | 前缀直读 `MEMORY.md` + 按需文件读/grep + 离线 Auto-Dream | **高**（启动固定注入 `MEMORY.md`） | 单工作区文件隔离，缺并半格水位与多 Agent Dot 管辖 | 无公开榜分；极低复杂度高可用 |

---

## 4. 诚实短板与讨论（可直接用于论文「局限性与未来工作」）

1. **零词面重叠的跨语种/隐喻稠密语义召回（代表用例：`ssr-03`）**：纯词法 mini-IDF 在查询与正文无共享词元时召回率为 0；工程上优先通过提取阶段生成上位词/同义 `tags` 缓解，未来可引入**可选本地轻量 Embedding sidecar** 作为二级回退通道，保持默认零 DB 形态不变。
2. **短文本 32B MinHash 量化步长边界**：16×`uint16` b-bit MinHash 将步长减半至 $0.0625$ 并保持 **0.0% 误合并**，但极短双语片段在 `0.85` 阈值边缘仍可能退化为 `light_merge`（0.8125）而非 `0-LLM merge_refs`。
3. **过程记忆向 `SKILL.md` 自动结晶（规划，尚未实现）**：借鉴 Nous Hermes，未来可在同一 L2 `decision`/`gotcha` 跨 $\ge 3$ 个项目被 `refs` 引用且 ACT-R 命中达标时生成 `SKILL.md` 草案，经用户确认后落入 [`plugins/`](../../plugins/) 复用现有 `backend/engine/skill/` 加载链路。
