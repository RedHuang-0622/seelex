# 2026 Agent 记忆系统 SOTA 横向对比与 Seelex Memory v2 架构评估

状态：**调研与对比报告**　日期：2026-12-25  
关联架构事实源：[`docs/arch/memory-system-v2.md`](../arch/memory-system-v2.md)、[`test/memory_eval/README.md`](../../test/memory_eval/README.md)

---

## 1. 执行摘要与评估口径声明

2025–2026 年，AI Agent 长期记忆系统分化出四条主流技术路线：**① 外部向量/时态知识图谱（Zep/Graphiti、Mem0、Hindsight）**、**② 神经科学图索引（HippoRAG）**、**③ 零向量库稳定前缀观察日志（Mastra Observational Memory）**、**④ 本地分层 Markdown 与过程技能/独立守护进程（Nous Hermes、Claude Code Auto-Dream、Seelex Memory v2）**。

### 1.1 严守评估口径边界（Methodology Caveat）

在横向比较不同系统的公开指标前，必须严格区分两类不可直接划等号的评估口径：

1. **离线确定性基准（Offline Deterministic Benchmark）**：
   - 不调用远程 LLM，隔离生成模型与裁判模型波动，直接对**存储层、索引剪枝、冲突裁决、去重阈值、权限隔离、调度队列与安全门禁**进行 100% 可复现测试。
   - Seelex 的 [`test/memory_eval`](../../test/memory_eval/README.md)（116 条用例，8 大维度）属于此类，重点保证零幻觉回归与微秒/毫秒级确定性契约。
2. **在线端到端 LLM-as-a-Judge 基准（Live API LoCoMo / LongMemEval）**：
   - 包含真实长对话写入、后台提取/反思模型、在线检索与问答生成，以及外部裁判模型（如 GPT-4o / DeepSeek）打分。
   - 不同论文/厂商所用的**提取模型、回答模型、裁判提示词、Token 预算与样本子集**差异显著（例如 Mastra OM 94.87% 使用 `gpt-5-mini` + `gpt-4o` judge，而 Mem0 开源版与托管版在 LoCoMo 上相差超过 25 个百分点），因此数字只能在同一评测条件下作量级参考，不能脱离成本、延迟与运维前提单独排名。

### 1.2 Seelex Memory v2（方案 E+ / E++）实测快照

| 评估口径 | 样本与条件 | 核心结果 | 延迟与成本 |
|---|---|---|---|
| **离线确定性基准** (`test/memory_eval`) | 116 条用例 / 8 维度（覆盖 LoCoMo、LongMemEval、Mastra OM、Hermes、HippoRAG/Hindsight、对抗安全与回滚） | Single-Session Recall **94.4%**；Range 2-adic **100.0%**（平均块剪枝 **62.3%**）；Temporal Conflict **100.0%**；L2 MinHash **0.0% 误合并 / 11.1% 漏去重**；Dot 管辖 **0 违规（100%）**；ACT-R **100.0%**；Warm-Cache 调度 **100.0% 序准 / 88.9% 热命中**；Adversarial & Rollback **100.0%（0 凭证泄漏 / 100% 字节级无损回滚）** | 全套 116 用例总耗时 ~1.6s；整体 P95=30.91ms（含磁盘 fsync/rollback），纯内存索引查询 <0.05ms；**0 外部 DB / 0 LLM 成本** |
| **在线真实 API LoCoMo Round 1** (`locomo10.json`) | 30 条真实多会话 QA（默认提取提示词） | 准确率 **76.7%**（23/30） | 检索 P50=**5.6ms**，平均上下文 **3,426 tokens** |
| **在线真实 API LoCoMo Round 2** (`locomo10.json`) | 显式主语 + 绝对日期提取提示词修复后（第 15 题因 DeepSeek API `402` 余额上限中止） | 准确率 **92.9%**（13/14） | 检索 P50=**5.1ms**，平均上下文 **6,538 tokens** |

> [!NOTE]
> Round 2 仅完成 14 题即触发余额上限，统计方差高于全量集；其核心工程价值在于验证了“显式主语锚定 + 绝对时间归一化”在零向量库条件下对多会话问答召回的显著杠杆效应。

---

## 2. 九大主流 Agent 记忆系统全景对比矩阵

下表从存储底座、索引检索、时序冲突、KV-Cache 友好度、多会话并发隔离、过程记忆与公开指标 9 个维度对比 2026 年代表性系统：

| 系统 | 存储底座与运维形态 | 检索与索引机制 | 时序演化与冲突处理 | 前缀 KV-Cache 友好度 | 多会话并发与安全隔离 | 过程技能 / 用户画像 | 代表性公开口径（注明模型/条件） |
|---|---|---|---|---|---|---|---|
| **Seelex Memory v2（方案 E+ / E++）** | 本地零 DB（JSONL 账本 + 确定性 `MEMORY.md`）+ 独立常驻进程 `seelex-memoryd` | 2-adic 梅森素数（$2^{61}-1$）64-bit 位图区间索引 + Stern-Brocot 有理序键 + 32B MinHash + mini-IDF 双语分词 | 局部歧义修订保留 `[line_from, line_to]`；`observed > inferred` 置信度守门；跨层 `refs` 标脏；整批字节级无损回滚 | **极高**：`ReplayHistory` 只读透传，永不改写主会话前缀；3m 冷却 + EDF×$c\mu$ 热缓存优先队列 | **极强**：项目级串行单写 + 跨项目并发 + 并半格 `left_cursors` + OS 内核短锁 + Dot 双源单向隔离（0 反回流）+ SecretGuard | 已支持 L2 全局 `decision`/`gotcha`/`preference` 升格；过程技能自动结晶为 `SKILL.md` 属**规划演进项** | 离线 116 用例 110 PASS（安全/隔离/回滚 100%）；真实 API LoCoMo Round 1 **76.7%**（30 QA）/ Round 2 **92.9%**（13/14 QA），P50 ≈ 5.1ms |
| **Mastra Observational Memory (OM)** | 零向量 DB / 零外部 RAG；持久化观察日志文本 | 无传统检索；由后台 **Observer + Reflector** 代理持续将长工具输出与对话压缩为稳定观察日志前缀 | Reflector 周期性合并/重写旧观察段，保留时间顺序与高信号事实 | **极高**：核心卖点即前缀只追加/低频压缩，最大化 Provider Prompt Cache 命中率 | 偏向单会话/单线程上下文流，缺少跨项目多 Agent 管辖边界与 OS 锁语义 | 聚焦对话与工具输出蒸馏，不内置跨项目技能合成 | **94.87% LongMemEval**（`gpt-5-mini` + `gpt-4o` judge）；**84.23% LongMemEval**（`gpt-4o`，超越 Oracle）；BEAM 1M+ tokens |
| **Nous Research Hermes Agent Memory** | 本地分层 Markdown + SQLite FTS5 会话全文检索 | SQLite FTS5 关键词召回 + 分层静态/动态上下文加载 | 会话摘要与用户画像增量更新，缺少细粒度行号区间冲突修订 | **中-高**：核心画像与已加载技能稳定驻留前缀，按需 FTS5 检索避免全量塞入 | 单用户本地代理优先，多 Agent 跨项目管辖隔离弱于独立 Daemon 方案 | **行业标杆**：自进化过程记忆将高频多步工作流结晶为可复用 `SKILL.md` + 跨会话用户画像（*A Model of You*） | **Hermes Index**（Hermes Bench / TerminalBench / SkillsBench），以 `pass@1` 与单任务成本为核心口径 |
| **Hindsight** | PostgreSQL + `pgvector`（需独立数据库运维） | **四路并行检索**（稠密向量语义 + BM25 + 知识图谱 + 时序过滤）经 RRF 融合 + Cross-Encoder 重排 | 将记忆结构化拆分为 **World / Experience / Opinion / Observation** 四类，显式区分事实与观点演化 | **中**：每次按查询动态拼接 Top-K 记忆块，动态前缀易打断 KV-Cache | 依赖 Postgres 事务与多租户表隔离，重运维但并发扩展性好 | 通过 Experience / Opinion 分类显式建模主观偏好与经验教训 | 主打复杂多跳、时序推理与高准确率企业检索（重算力、需 Embedding + Reranker 管线） |
| **HippoRAG** | 知识图谱 + 轻量索引存储（灵感源自海马体索引理论） | 实体提取构建 KG + **个性化 PageRank（PPR）** 一次图传播完成多跳联合检索 | 增量图节点/边更新，缓解持续学习中的灾难性遗忘 | **中**：检索结果按查询动态注入，非固定观察前缀形态 | 面向知识库/RAG 检索层，本身不定义 Agent 进程与工作区权限边界 | 偏向声明式知识多跳推理，无原生过程技能生命周期 | 在多跳问答（MuSiQue / 2WikiMultiHopQA）上以显著低于迭代式 RAG 的成本实现高多跳召回 |
| **Zep (Graphiti)** | 托管/自建时态知识图谱引擎（Neo4j / 专用图存储） | 混合语义向量 + BM25 + 图遍历检索 | **双时态图（Bi-temporal KG）**：同时记录事件发生时间与系统入库时间，显式失效旧边 | **中**：动态子图摘要注入，前缀稳定性取决于应用层封装 | 支持多用户/多会话图分区，需运行独立图服务 | 侧重实体关系与用户事实图谱，不主打编码代理技能库 | **75.1%–94.7% LoCoMo**；**90.2%–94.2% LongMemEval**（依配置与模型版本变化） |
| **Mem0** | 托管云服务或开源混合栈（向量库 + 可选图库） | Embedding 向量相似度 + 可选图关系检索 | 提取阶段由 LLM 执行 `ADD / UPDATE / DELETE / NOOP` 事实冲突消解 | **中**：按轮动态召回注入，频繁变动检索片段影响前缀命中 | 租户/用户/Agent ID 逻辑隔离；本地零依赖部署体验不及纯文件方案 | 支持用户偏好与 Agent 记忆分桶，社区生态丰富 | **66.9% OSS / 92.5% Managed LoCoMo**；**94.4% LongMemEval**（托管版含专有重排与图增强） |
| **Letta (MemGPT + Sleep-time)** | 服务端状态库 + Core/Recall/Archival 分层存储 | Agent 自主调用工具读写 Core Memory，检索 Recall/Archival + 后台 Sleep-time 整理 | Agent 显式编辑 Core Memory 块 + Sleep-time 异步重整 | **中-高**：Core Memory 固定置顶，但频繁自编辑会触发前缀失效 | 服务端多 Agent 架构成熟，但本地桌面端轻量嵌入式成本偏高 | 支持 persona/human 块长期演化，Sleep-time 近似后台反思 | 社区 DMR 基准约 **~74%**；开创 OS 虚拟内存分页与睡眠整理范式 |
| **Claude Code (`MEMORY.md` + Auto-Dream)** | 本地纯 Markdown 文件（`MEMORY.md` + 主题文件） | 前缀直读 `MEMORY.md` 索引 + 按需文件读取 / grep | 离线 **Auto-Dream** 后台触发整理与去重，缺少细粒度行号区间冲突锚定 | **高**：启动时固定注入 `MEMORY.md` 摘要，会话内不主动改写主上下文 | 单工作区文件级隔离，缺乏多会话并半格水位、优先队列与多 Agent Dot 管辖 | 人工与自动混合维护项目规范与踩坑，生态简洁直观 | 无公开 LoCoMo/LongMemEval 榜分；在 Coding Agent 生产实践中以极低复杂度获得高可用性 |

---

## 3. 四条技术路线架构对照

```mermaid
flowchart LR
    subgraph RouteA["路线 A：外部向量 / 时态图库"]
        A1["Zep (Graphiti) / Mem0 / Hindsight"] --> A2["Embedding + BM25 + KG + Reranker"]
        A2 --> A3["强零重叠语义 / 多跳图推理\n代价：DB 运维 + 动态前缀抖动"]
    end

    subgraph RouteB["路线 B：零向量库观察前缀"]
        B1["Mastra OM"] --> B2["Observer + Reflector 后台压缩"]
        B2 --> B3["极高 KV-Cache 命中 / 长日志蒸馏\n代价：缺细粒度跨项目与多 Agent 隔离"]
    end

    subgraph RouteC["路线 C：分层 Markdown + 技能结晶"]
        C1["Nous Hermes / Claude Code"] --> C2["Markdown + FTS5 + SKILL.md 合成"]
        C2 --> C3["强过程记忆复用与用户画像\n代价：高并发多会话写锁与冲突精度弱"]
    end

    subgraph RouteD["路线 D：独立记忆进程 + 数论集合索引（Seelex v2）"]
        D1["seelex-memoryd + store/memory"] --> D2["ReplayHistory 热快照 + EDF×cμ + AoI"]
        D2 --> D3["2-adic 位图 + Stern-Brocot + 32B MinHash + 并半格"]
        D3 --> D4["微秒本地检索 + 零 DB + Dot 0 反回流 + 字节级回滚\n短板：零词面重叠跨语种稠密语义"]
    end
```

---

## 4. 深度架构权衡：借鉴、领先与诚实短板

### 4.1 Seelex 与 Mastra OM 的共鸣：零向量库与稳定前缀缓存

Mastra OM 在 LongMemEval（94.87%）与 BEAM 1M+ token 上的成功验证了一条反直觉的工程结论：**对于现代长上下文 LLM，破坏 KV-Cache 的高频动态 RAG 往往得不偿失；保持稳定、可缓存的压缩前缀，配合高信噪比日志蒸馏，能在大幅降低成本的同时击败传统向量检索。**

Seelex Memory v2 与 OM 在底层哲学高度一致，并在**多会话并发 Coding Agent** 场景上更进一步：
- **前缀零污染**：`seelex-memoryd` 仅消费 `sessiond` 透传的 `ReplayHistory` 只读快照，绝不回写主会话 `WorkingHistory`，确保主会话 `prefix_key` 100% 稳定。
- **把“缓存窗口”变成调度目标**：OM 关注单流日志压缩，而 Seelex 将 Provider 300s Prompt KV-Cache TTL 显式建模为 **EDF × $c\mu$ 优先队列** 与 **AoI 队内合并**（在 `test/memory_eval` 12 条调度用例中达到 100% 序准与 88.9% 平均热命中，超窗任务自动降级为仅传增量，杜绝冷读浪费）。
- **行号闭区间精准剪枝**：面对 OM 擅长的超长噪音工具输出（如 `rds-11` / `rds-12` 128 条噪音日志），Seelex 借助 2-adic 梅森素数位图实现 **>85% 的块剪枝率** 与微秒级区间定位，同时保留原文 `[line_from, line_to]` 审计锚点。

### 4.2 Seelex 向 Nous Hermes 学习的未来演进钩子（规划，尚未实现）

Nous Hermes 最具启发性的能力是**过程记忆自进化（Procedural Memory Crystallization）**与**跨会话用户画像（*A Model of You*）**：
- **当前已实现基线**：Seelex 已具备 L1→L2 即时升格（`GlobalFIFOQueue` + 32B MinHash 判重），可将跨项目高频复用的工程决策与踩坑（`decision` / `gotcha` / `preference`）沉淀至全局 L2 账本，并在 `actr-09` 中通过 ACT-R `+1.5` 保护加权抵御长期冷归档淘汰。
- **未来演进钩子（规划，尚未实现）**：
  1. **L2 高频 Gotcha/Decision → `SKILL.md` 候选提议**：当同一 L2 `decision`/`gotcha` 在 $\ge 3$ 个项目中被 `refs` 引用且 ACT-R 命中次数超过阈值时，由 `memoryd` 生成草稿提案，经用户确认后落盘为 [`plugins/`](../../plugins/) 下的标准 `SKILL.md`，直接接入现有 `backend/engine/skill/` 加载链路（不另造第二套技能系统）。
  2. **结构化用户画像视图**：在 L2 全局账本上提供按 `kind=preference` 聚合的只读确定性摘要段落，避免与项目技术决策混排。

### 4.3 Seelex 的核心工程护城河（Where Seelex Leads）

1. **零外部数据库 + 微秒级本地确定性检索**：无需部署 Postgres/pgvector、Neo4j 或 Qdrant，单一 Go 二进制即可在本地跑出微秒级 2-adic 区间剪枝与毫秒级端到端召回（真实 API LoCoMo 检索 P50=5.1ms）。
2. **多会话并发一致性与故障物理隔离**：独立常驻进程 `seelex-memoryd` 隔离内存抖动与崩溃；项目串行 + 跨项目并行消除写冲突；并半格 `left_cursors`（逐会话取 $\max$）天然免疫乱序与重试倒退；底层 2ms 临界区叠加 Windows `LockFileEx` / Unix `flock` 兜底。
3. **多 Agent Dot 双源管辖隔离（硬门禁 0 违规）**：在 `dot-01`..`dot-12` 中严格验证了 Owner/Guest 授权、撤销 Grant 拒绝、前缀仿冒拦截（`proj-alpha-admin`）、禁止直读 Worker 原始 transcript，以及 Dot 记忆向 L1/L2 的**零反回流**。
4. **安全底线与可审计无损回滚**：`SecretGuard` 在入库裁决前确定性拦截 `sk-*`、GitHub PAT、AWS `AKIA*`、PEM 私钥、`Bearer` Token 与带密码 DSN（`adv-01`..`adv-07` 0 泄漏、0 误杀）；`RollbackConsolidation` 在重负载混合 CRUD 变更后实现 `MEMORY.md` 与折叠状态的 **100% 字节级无损恢复**（`adv-08`..`adv-10`）。

### 4.4 诚实的短板与克制演进路线（Honest Gaps）

离线 116 用例评估中的 2 条 `FAIL` 与 4 条 `BORDERLINE` 精准暴露了纯词法/MinHash 路线的理论边界，值得如实记录：

1. **零词面重叠的跨语种/同义稠密语义召回（代表用例：`ssr-03`）**：
   - 当查询词为 `"ingredients excluded from dinner recipes"`，而记忆正文写的是 `"strictly avoids peanuts and shellfish"` 时，两者几乎无共享词元，纯词法 mini-IDF 无法召回（导致 `ssr-03` 召回率为 0，而外部向量库如 Hindsight/Mem0 在此场景占优）。
   - **缓解方向**：① 在写入提取阶段要求 LLM 生成显式上位词/同义标签（`tags`，已存在于 `Entry` 结构中，零新依赖）；② 未来如需突破零重叠上限，可通过**可选本地轻量 Embedding sidecar** 作为 `Search` 的二级回退通道，绝不破坏零 DB 默认运行模式。
2. **短文本 32B MinHash 量化方差（代表用例：`ded-01`/`ded-02`/`ded-04`/`ded-05`）**：
   - 32 字节（16×`uint16`）b-bit MinHash 在极短文本或中英混排且仅共享少量术语（如 `ded-05` 精确 Jaccard=0.138）时，量化步长为 $1/16 = 0.0625$，易在 `0.85` 阈值边缘落入 `light_merge`（0.8125），虽不引发误合并（FalseMerge 始终保持 **0.0%**），但会增加少量轻量合并开销。
   - **缓解方向**：保持当前 **0.0% FalseMerge** 的保守安全底线；仅在实测证明 `light_merge` 成为成本瓶颈时再评估扩大签名位数或引入词元归一化。
3. **深层隐式多跳图推理（HippoRAG / Hindsight 强项）**：
   - 当 3 跳因果链在词面上包含共享桥接实体（如 `ssr-15` 中的 `Ed25519`/`token-signer-b`）时，Seelex 词法检索可 100% 召回全部 3 跳；但若中间跳完全不共享桥接词面，纯倒排/位图索引无法自动执行类似 HippoRAG PPR 的隐式图扩散。
   - **缓解方向**：在提取阶段保留显式实体锚点与 `refs` 邻接边，优先靠确定性 `refs` 一跳展开覆盖工程级因果链，暂不引入重型外部图数据库。

---

## 5. 本地复现与验证命令

```text
gofmt -l test/memory_eval/
go vet ./test/memory_eval/...
go test -v ./test/memory_eval/... -run "TestDataset|TestMemoryV2BaselineEvaluation|TestDefaultSuiteIntegrityAndCounts" -count=1
```

## 6. 参考资料

- Mastra Observational Memory（OM）公开架构说明与 LongMemEval / BEAM 评测报告（2026）。
- Nous Research Hermes Agent 开源仓库与 Hermes Index（Hermes Bench / TerminalBench / SkillsBench）说明（2026）。
- Hindsight 多类别结构化记忆与四路 RRF + Reranker 架构资料（2026）。
- HippoRAG（*Neurobiologically Inspired Long-Term Memory for Large Language Models*，OSU NLP Group）。
- Zep / Graphiti 双时态知识图谱论文与 LoCoMo / LongMemEval 基准报告。
- Mem0（OSS 与 Managed）架构白皮书与 LoCoMo / LongMemEval 评测。
- Letta（原 MemGPT）虚拟上下文管理与 Sleep-time Compute 架构说明。
- Seelex 内部权威架构文档：[`docs/arch/memory-system-v2.md`](../arch/memory-system-v2.md)、[`test/memory_eval/README.md`](../../test/memory_eval/README.md)。
