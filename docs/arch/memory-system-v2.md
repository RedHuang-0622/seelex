# 记忆系统 v2（方案 E++）：独立记忆进程、热缓存优先队列与数论集合索引

状态：**已实现（方案 E++，M0–M5 全量落地并完成 54 场景压测重构与 pprof 调优）**　决策与落地日期：2026-12-25
适用范围：Seelex 全仓记忆体系重构——正式下线离线 Dream 模式，采用**独立记忆进程（`seelex-memoryd`）+ `seelex-hub` 统一调度**，实现「回合结束 3 分钟无交互异步触发 → `ReplayHistory` 热快照透传 → 项目粒度 EDF×$c\mu$ 优先串行队列 + AoI 同会话队内合并 → L1 整理即升格 L2（单 FIFO + 32B 16×`uint16` b-bit MinHash 同义去重 + L1 `OpAdd` MinHash 防重守门）→ Dot 双源管辖收敛 → 2-adic 梅森素数位图索引 + Stern-Brocot 有理序键 + 并半格左指针水位 + ACT-R 幂律冷归档 + 自动压实与 stat 校验读缓存」。

关联既有事实源：[`store/memory/README.md`](../../store/memory/README.md)、[`kernel/memory/consolidate/README.md`](../../kernel/memory/consolidate/README.md)、[`boot/memorydapp/README.md`](../../boot/memorydapp/README.md)、[`infra/memoryd/README.md`](../../infra/memoryd/README.md)、[`backend/tool/memory/README.md`](../../backend/tool/memory/README.md)、[`test/memory_eval/README.md`](../../test/memory_eval/README.md)、[`docs/research/memory-sota-comparison-2026.md`](../research/memory-sota-comparison-2026.md)、[`docs/arch/dots-storage-jurisdiction.md`](dots-storage-jurisdiction.md)、[`docs/arch/dots-v2-session-centric-im.md`](dots-v2-session-centric-im.md)、[`docs/arch/context-prefix-stability-l1.md`](context-prefix-stability-l1.md)、[`docs/arch/infra-binaries-and-entries.md`](infra-binaries-and-entries.md)。

---

## 0 工程纪律

1. **契约先行（`AGENTS.md §9`）**：先在 `contract/dto/memory_consolidation.go` 与 `contract/hub/memory.go` 定义条目扩展字段、收敛配置、报告、队列任务与行号区间查询 DTO，再由消费方定义窄端口；禁止把内部实现 struct 泄漏进契约层。
2. **先红后绿（`AGENTS.md §8/§9`）**：第 3 章列出的每条缺陷（`D1–D10`）必须先写会失败的红测，再落生产实现；禁止靠放宽断言让用例转绿。
3. **单一实现（`AGENTS.md §8`）**：
   - 长期记忆账本与确定性渲染**唯一复用 `store/memory`**，禁止另造第二套记忆文件或引入外部向量/图数据库；
   - 密钥守门 `ContainsSecret`、确定性归并裁决 `MergeCandidates`、冷路径摘要提取 `ExtractSessionDigest` 从 `kernel/dream` 整体收编至 `kernel/memory/consolidate`，**禁止两处并存**；
   - 水位、审计报告与短排他写锁从 `store/dream` 收编至 `store/memory`（OS 文件锁封装在 `store/root`），M5 归零删除 `store/dream` 与 `kernel/dream`；
   - 作用域隔离判定**唯一复用 `backend/tool/memory.ResolveMemoryScope`**，Dot 管辖权判定**唯一复用 `store/dot` 派工账本与指针所有权**。
4. **Store DDD 边界（`AGENTS.md §10`）**：所有新索引、位图、MinHash、并半格水位与报告均落在叶子包 `store/memory` 内；**严禁**在 `store` 根包、`Router`、`jsonRepository`、`storeEngine` 或 `SessionGranularStore` 上新增任何方法或字段。
5. **独立进程隔离 + 零热路径阻塞 + 零 KV-Cache 污染**：
   - 记忆收敛由独立常驻进程 `seelex-memoryd` 承载（遵循 [`infra-binaries-and-entries.md`](infra-binaries-and-entries.md)：薄壳在 `infra/memoryd`，组合根在 `boot/memorydapp`），由 `seelex-hub` 统一管控生命周期，崩溃与内存抖动与 `sessiond` 物理隔离；
   - 绝不为常态收敛新开重量级对话 `session`；`memoryd` 消费 `sessiond` 透传的 `ReplayHistory` 只读快照做**无状态前缀重放**，绝不回写主会话 `WorkingHistory`、transcript 或 `memory_update` 纪元表，保证主会话 `prefix_key` 零失效；
   - 底层 `store/memory` 落盘临界区（~2ms）仍保留 OS 内核排他文件锁（Windows `LockFileEx` / Unix `flock`）作为兜底，防止独立 CLI/测试绕过 `memoryd` 直写撞车。
6. **删除顺序与编译门槛**：先收编实现并建立新单测（M0–M1）→ 接入 `memoryd` + `hub` 优先队列与 L2/Dot 收敛（M2–M4）→ 校验旧符号零引用后再删除 `kernel/dream` 与 `store/dream`（M5）；每步必须通过 `gofmt`、`go build ./...`、`go vet ./...` 与受影响包单测。
7. **备份、破坏性变更与迁移告警义务**：
   - 本设计涉及**破坏性下线**：下线离线 Dream 调度器与 `/dream` 命令；
   - **绝不物理删除用户已有 `.seelex/memory/` 或 `.seelex/dream/` 历史文件**；旧 `memory.jsonl` 100% 向后兼容折叠（缺失新字段的旧行在 Fold 时按确定性规则补算默认值）；
   - `config/seelex.yaml` 中旧 `limits.dream` 保留一期兼容反序列化并打印显式弃用告警，引导迁移至 `limits.memory_consolidation`；`/dream` 命令保留一期弃用转发至 `/memory consolidate|status|rollback`，下一版本移除；
   - 任何涉及清理/迁移 `.seelex` 的操作必须先遵守根 `MEMORY.md` 危险操作铁律。
8. **Commit 边界**：按里程碑 M0–M5 分批提交，每个 commit 聚焦单一可解释能力，附带 `-v` 测试输出证据，未经用户明确要求不自动 push。

---

## 1 灵感 + 模型

### 1.1 外部灵感来源（数论 × 集合论 × 运筹管理学 × 认知动力学）

| 学科 | 论文 / 理论 | 核心机制 | Seelex 方案 E+ 采纳什么 / 刻意改造什么 |
|---|---|---|---|
| **数论** | **Fenwick (1994)**《*A New Data Structure for Cumulative Frequency Tables*》与 **2-adic 二进区间分解** | 利用 2-adic 赋值 $\nu_2(n)$ 将任意区间 $[L, R]$ 分解为至多 $2\lceil\log_2 N\rceil$ 个二进标准块 $[k\cdot 2^j, (k+1)\cdot 2^j)$ | 在逻辑行号 `[line_from, line_to]` 上叠加 2-adic 64-bit 词项位图聚合层，实现 $O(\log N)$ 范围关键词剪枝与最小冲突候选集召回。 |
| **数论** | **Extended Stern-Brocot Tree / Farey Sequence**（法里数列与中位数） | 任意两相邻既约分数 $\frac{a}{b} < \frac{c}{d}$ 间存在既约中位数 $\frac{a+c}{b+d}$ | 每条记忆附加轻量有理序键 `order_key=(p, q)`，条目拆分与多源并发归并实现 $O(1)$ 无冲突插槽、零行号漂移。 |
| **数论** | **梅森素数无偏哈希**（$p = 2^{61}-1$） | $h_r(x)=(a_r x + b_r)\bmod p$，碰撞率严格上界 $1/p$ | 统一支撑 `term_mask` 与 MinHash 签名，消除中文 2-gram 聚集冲突。 |
| **集合论 / 序理论** | **Shapiro et al. (2011)**《*Conflict-Free Replicated Data Types (CRDTs)*》**并半格（Join-Semilattice）** | 状态集配满足交换律、结合律、幂等律的合并算子 $\sqcup$ | 项目会话左指针表 `left_cursors: map[session_id]uint64` 按 $(V_1 \sqcup V_2)[s] = \max(V_1[s], V_2[s])$ 合并，重启/乱序/重试天然零倒退。 |
| **集合论** | **Andrei Z. Broder (1997)**《*On the resemblance and containment of documents*》**MinHash** | 用固定长度签名 $O(1)$ 无偏估算集合 Jaccard 相似度 $J(A, B)$ | 为 L2 全局记忆附加 32 字节 MinHash（8×`uint32`），在 L2 队列 1ms 写锁内精准拦截跨项目同义重复，零向量库。 |
| **管理学 / 运筹学** | **Liu & Layland (1973)** **EDF（最早截止期优先）** + 排队论 **$c\mu$-Rule** | 单机上 EDF 最小化截止期违约，$c\mu$-rule 最小化加权总惩罚 | 项目串行队列从死板 FIFO 升级为 **EDF×$c\mu$ 最大堆优先队列**：快过期且上下文越大的会话插队先算，保住热缓存。 |
| **管理学 / 排队论** | **Kaul et al. (2012)** **AoI（信息年龄）** + **Little (1961)** **Little's Law** | 队内覆盖陈旧状态更新（Coalescing）；$L=\lambda W$ 控制在途并发 | 同会话多次入队自动覆盖合并（2 次变 1 次）；`memoryd` 用动态并发槽保护 Provider RPM，不抢前台主会话配额。 |
| **在线算法 / 认知** | **Ski-Rental / *Mark Now, Sweep Later* (2026)** + **Honda et al. (2026) ACT-R** | 最优停时平衡打断浪费与 TTL 悬崖；幂律激活 $B_i = \ln \sum t_{i,k}^{-d}$ | 3 分钟（180s）基准冷却 + 自适应停时 $T^*$ 缝；容量逼近上限时按 ACT-R 热度冷归档琐事、保护核心决策。 |

### 1.2 寓言讲解：独立小楼里的「热茶档案馆」

> 想象一条工业街上有多座**工坊（项目仓库）**，每座工坊里有一群**工匠（`sessiond` 会话进程）**干活；街口有一位**调度总台（`seelex-hub`）**；总台旁边**单独建了一栋独立小楼——热茶档案馆（`seelex-memoryd` 独立进程）**；街尾还有管着多座工坊的**总管家（Dot）**。

1. **为什么把档案馆单独搬出一栋小楼（独立 `memoryd` + `hub` 调度）？**
   - 以前工匠自己半夜“做梦（Dream）”，草稿早凉透了（0% 缓存命中）；如果让工坊里 3 个工匠各自在屋里抢着写同一本台账，又要加锁又要打架重算。
   - 现在档案馆独立成楼：就算档案馆里偶尔停电崩溃，工坊里的工匠**纹丝不受影响**（故障隔离）。每座工坊在档案馆里**独占一个串行办事窗口**（项目串行队列），不同工坊的窗口同时开张（跨项目并发），同一工坊的工匠按序办事，**从根源消灭同项目双写打架**！
2. **热茶 3 分钟 + 谁的茶快凉了谁插队（3m 冷却 + EDF×$c\mu$ 优先队列 + AoI 合并）**
   - 工匠干完一轮活，桌上热茶还能保温 5 分钟（KV-Cache TTL）。先静等 3 分钟；期间只要工匠动笔（输入框心跳）就重新计时。
   - 3 分钟没人动笔，工匠拍一份桌面草稿快照（`ReplayHistory`）交给总台送到本工坊窗口——**馆长借着这份一模一样的快照去读，依然能蹭到热茶余温（~90% 缓存命中）**，而且工匠自己随时能继续干活，桌面上原稿一页没动。
   - 窗口排队不搞死板先来后到：如果工匠 A 的 60 页大草稿只剩 35 秒就凉透了，而工匠 B 的 5 页小草稿还能热 110 秒，窗口按 **EDF×$c\mu$ 急件号**让 A 插队先办！如果工匠 A 还没排到又交了新版草稿，窗口直接把旧号换成新号合并办（**AoI 队内覆盖**），绝不做无用功。
3. **不乱套的借书卡与红笔局部修订（并半格左指针 + 2-adic 抽屉签 + Stern-Brocot 活页夹）**
   - 馆长给每个工匠单独记一张**只进不退的页码卡（并半格 `left_cursors[session_id]`）**，不管重发几次通知，进度绝不倒退。
   - 发现第 `1..20` 页写着“初始化电商系统，时间用 string 存”，第 `41..60` 页新写了“时间用 timestamp 存”——馆长靠抽屉外贴的 **64 位二进制关键词印章（2-adic `term_mask`）**瞬间排除 90% 无关抽屉、拎出打架的第 `1..20` 页，用红笔划掉旧的“string 存”、保留“初始化电商系统”，原区间 `1..20` 纹丝不动；需要拆页或并发插页时，用**分数活页号（Stern-Brocot `(p, q)`）**在 $\frac{1}{1}$ 和 $\frac{2}{1}$ 间直接插 $\frac{3}{2}$，后面几百页零挪动。
4. **整理即提拔通则本 + 32 字节同义验重（L1→L2 即时升格 + L2 FIFO + MinHash）**
   - 馆长整理本工坊台账（L1）时，一眼认出跨工坊通用的经验，**当场投递给总通则本窗口（L2 单 FIFO 队列）**并在背面贴出处纸条（`refs`）。
   - L2 窗口绝不把人打回重排，而是按序 1 毫秒验一下 **32 字节同义指纹（MinHash）**：哪怕工坊 A 写“PowerShell 5.1 不支持 `&&`”、工坊 B 写“Windows 下 PowerShell 5 不能用 `&&` 串联”，指纹一碰相似度超线直接判重合并来源，不重复记账！如果 L1 以后把某条改了，顺着 `refs` 纸条立刻给 L2 贴“待复核”黄签。
5. **总管家 Dot 零浪费 + 翻阅热度冷归档（ACT-R）**
   - 总管家 Dot 只看两样东西：自己和老板的聊天（同样 3 分钟热茶整理）+ 管辖工坊馆长整理好的 L1 成品增量与交付单，绝不翻工坊废草稿。
   - 几百轮后台账快满时，按每页的**翻阅热度（ACT-R 幂律激活分）**把冷门旧琐事挪进冷档案箱，高频架构决策永留案头。

---

### 1.3 目标领域模型与数学公式（符号一对一讲解）

#### 1.3.1 核心数据结构（方案 E+ 权威实体）

在 `store/memory` 既有 `Entry`/`Row` 基础上演进（零值向后 100% 兼容旧账本）：

| 字段 | 类型 | 语义与不变式 |
|---|---|---|
| `id` | `string` | 稳定锚点 ID（`[a-z0-9][a-z0-9._-]{0,63}`），CRUD 主键 |
| `time` | `time.Time` | 首次观测/收敛时间（进账本与索引，不进确定性 `MEMORY.md`） |
| `line_from` / `line_to` | `uint64` | 域内逻辑闭区间 `[line_from, line_to]`（含端点、不重叠、由提交层确定性分配，修订不漂移） |
| `source_ref` | `SourceRef` | 原文溯源 `{session_id, event_from, event_to}`，钉死 `(session_id, 行号区间)` 坐标 |
| `body` / `title` / `kind` / `confidence` | `string` | 正文、标题、分类（`fact/decision/preference/gotcha/pointer`）、置信度（`observed/inferred`） |
| `revision` / `revised_by` / `revision_reason` | `int` / `string` | 修订版本号、触发修订的新条目 ID（如 `m-003`）、修订原因 |
| `source_kind` | `string` | `session` / `l1_promotion` / `dot_chat` / `managed_worker` |
| **`order_key`** | `RationalKey{P, Q uint64}` | Stern-Brocot 既约正有理数 $p/q$（$\gcd(p,q)=1$），支持 $O(1)$ 拆分与多源插槽 |
| **`term_mask`** | `uint64` | 梅森素数双哈希生成的 64-bit 词项位图，供 2-adic 树 $O(\log N)$ 剪枝 |
| **`minhash`** | `[8]uint32` | 32 字节 16×`uint16` b-bit MinHash 签名（严格仅哈希 `Title + Body`，杜绝 ID 污染），供 L1 `OpAdd` 与 L2 单 FIFO 队列 1ms 估算 Jaccard 集合相似度判重 |
| **`activation`** | `Activation{Hits uint32, LastUsedTS int64}` | ACT-R 幂律激活统计，用于容量逼近上限时的冷归档排序 |
| **`refs` / `needs_recheck`** | `[]string` / `bool` | 跨层溯源指针（如 `project:<ws_hash>:<entry_id>`）与底层改写反向标脏标记 |
| **项目状态 `left_cursors`** | `map[string]uint64` | 存于 `store/memory` 作用域状态文件，按并半格 $\max$ 单调推进每个会话的左指针 |

#### 1.3.2 核心公式与符号一对一讲解（8 组公式）

##### 公式 ①：热缓存异步最优停时（Ski-Rental / Prefix-Cache）

$$
\mathbb{E}[\text{Cost}(T)] = \alpha L \cdot P(T < X < T + \Delta(L)) + (1 - \alpha) L \cdot \mathbb{I}(T + W_q + \Delta(L) > T_{\text{ttl}}) + c_{\text{call}} \cdot \mathbb{I}(S < \theta)
$$

$$
T^* = \min\!\Big(T_{\text{ttl}} - W_q - \Delta(L) - \epsilon,\;\; T_{\text{base}}(L, S)\Big)
$$

| 符号 | 名称 | 物理意义与取值示例 |
|---|---|---|
| $T$ / $T^*$ | 冷却时长 / 最优停时 | 回合 `idle` 后等待触发的秒数（基准 $T_{\text{base}}=180\text{s}$）；$T^*$ 为最小期望成本停时 |
| $T_{\text{ttl}}$ | 缓存生存期 | Provider Prompt KV-Cache 有效时间窗（Anthropic=300s，OpenAI/DeepSeek≈300–600s） |
| $W_q$ | 项目队列预计等待 | 当前项目优先队列的预估排队耗时（常规 $0\text{–}15\text{s}$） |
| $L$ | 上下文长度 | `ReplayHistory` 只读快照的输入 token 数（如 $40\,000$） |
| $\alpha$ / $1-\alpha$ | 命中折扣 / 冷读惩罚 | 命中热缓存输入单价系数（$\alpha \approx 0.1$）；错过 TTL 多付的冷读惩罚比例（$0.9$） |
| $\Delta(L)$ / $\epsilon$ | 提取耗时 / 安全余量 | 单次异步前缀重放推理耗时（$3\text{–}15\text{s}$）；防网络抖动保护余量（$15\text{–}30\text{s}$） |
| $X$ | 用户真实停顿 | 随机变量：两轮对话之间用户不碰输入框的真实时长 |
| $S$ / $\theta$ / $c_{\text{call}}$ | 信号量 / 门槛 / 调用底价 | 0-LLM 预检信号分；$S < \theta$ 时延迟批合并，避免低信号空转 |

##### 公式 ②：项目串行队列优先级调度（EDF × $c\mu$-Rule）

$$
P_i(t) = \frac{(1 - \alpha)\, L_i}{\Delta(L_i) \cdot \max\!\big(T_{\text{expire}, i} - t,\; 1\big)}, \qquad T_{\text{expire}, i} = t_{\text{turn\_end}, i} + T_{\text{ttl}}
$$

| 符号 | 名称 | 物理意义与取值示例 |
|---|---|---|
| $P_i(t)$ | 任务 $i$ 在时刻 $t$ 的调度优先级 | 项目串行队列（最大堆）的出队排序键，值越大越先执行 |
| $T_{\text{expire}, i}$ | 热缓存截止期（Deadline） | 任务 $i$ 的上轮响应结束时刻 $t_{\text{turn\_end}, i}$ 加上 $T_{\text{ttl}}$ |
| $T_{\text{expire}, i} - t$ | 剩余热窗寿命（秒） | 越小说明热缓存越快过期，分母越小则 $P_i$ 越大（EDF 效应） |
| $(1-\alpha) L_i / \Delta(L_i)$ | 单位耗时挽回价值 | 相当于 $c\mu$-rule 中的 $c_i \mu_i$：过期亏得越惨、算得越快越优先 |
| 队尾保护判据 | 超窗降级条件 | 若出队时 $t + \Delta(L_i) > T_{\text{expire}, i}$，自动放弃全量重放、降级为仅传增量 `[left_ptr..right_ptr]` 摘要 |

##### 公式 ③：并半格左指针水位（Join-Semilattice CRDT）

$$
(V_1 \sqcup V_2)[s] = \max\!\big(V_1[s],\; V_2[s]\big), \qquad \forall s \in \text{Sessions}(P)
$$

| 符号 | 名称 | 物理意义与取值示例 |
|---|---|---|
| $V_1, V_2$ | 项目水位映射表 | `map[session_id]uint64`，记录项目 $P$ 内每个会话已收敛到的最大行号（左指针） |
| $\sqcup$ | 并半格合并算子（Join） | 逐键取最大值，满足交换律、结合律、幂等律 |
| $s$ | 会话标识（`session_id`） | 保证同项目多会话各自推进左指针，永不互相覆盖、永不因乱序/重试倒退 |

##### 公式 ④：2-adic 二进区间梅森素数位图聚合（Fenwick / Dyadic Intervals）

$$
h_r(w) = (a_r \cdot \text{fnv}(w) + b_r) \bmod (2^{61} - 1), \qquad \text{BlockMask}(k, j) = \bigvee_{i = k \cdot 2^j}^{\min(N,\, (k+1)\cdot 2^j) - 1} \text{term\_mask}_i
$$

$$
\text{Skip}(k, j, q) \iff \big(\text{BlockMask}(k, j) \mathbin{\&} \text{mask}(q)\big) = 0
$$

| 符号 | 名称 | 物理意义与取值示例 |
|---|---|---|
| $2^{61}-1$ | 梅森素数模数 | 大素数做无偏双哈希底座，消除中文 2-gram 聚集冲突 |
| $N$ / $j$ / $k$ | 条目数 / 二进层级 / 块下标 | 第 $j$ 层块大小 $2^j$，覆盖下标 $[k\cdot 2^j, (k+1)\cdot 2^j - 1]$ |
| $\text{term\_mask}_i$ / $\bigvee$ | 单条 64 位图 / 按位或 | 任意区间 $[L, R]$ 拆成至多 $2\lceil\log_2 N\rceil$ 个二进块；按位与为 $0$ 必零命中（零假阴性剪枝） |

##### 公式 ⑤：Stern-Brocot 法里中位数插槽（Farey Mediant）

$$
\text{Mediant}\!\left(\frac{p_1}{q_1},\; \frac{p_2}{q_2}\right) = \frac{p_1 + p_2}{q_1 + q_2}, \qquad p_2 q_1 - p_1 q_2 = 1 \implies \gcd(p_1+p_2, q_1+q_2)=1
$$

| 符号 | 名称 | 物理意义与取值示例 |
|---|---|---|
| $(p_1, q_1), (p_2, q_2)$ | 左右相邻有理序键 | 既约正分数；例如 $1/1$ 与 $2/1$ 间直接插入 $3/2$ |
| $\gcd$ | 最大公约数 | 恒为 $1$，保证 $O(1)$ 任意拆分与多源插槽零重排；当 $p, q > 2^{56}$ 时在 `CompactLedger` 顺带重平衡 |

##### 公式 ⑥：L1/L2 1ms 同义判重（16×`uint16` b-bit MinHash Jaccard）

$$
\hat{J}(A, B) = \frac{1}{m} \sum_{r=1}^{m} \mathbb{I}\!\big((\min_{w \in A} h_r(w) \bmod 2^{16}) = (\min_{w \in B} h_r(w) \bmod 2^{16})\big), \qquad m = 16
$$

| 符号 | 名称 | 物理意义与取值示例 |
|---|---|---|
| $A, B$ | 两条记忆的纯语义词项集合 | 仅对 `Title + Body` 经统一分词器（过滤轻停用词）生成，**绝不混入 `Entry.ID`** |
| $m = 16$ | b-bit 签名维度 | 16 组 `uint16` 紧致打包进 `[8]uint32`（仍占 32 字节，契约零破坏），量化步长从 $0.125$ 减半至 $0.0625$、估计方差减半 |
| $\hat{J}(A, B)$ | Jaccard 相似度估计值 | L2：$\ge 0.85$ 直接 0-LLM 合并 `refs`；$[0.35, 0.85)$ 轻量语义合并；$<0.35$ 确定不重复直写。L1 `OpAdd`：同 `Kind` 命中 $\ge 0.85$ 直接拦截为 `l1_minhash_duplicate` |

##### 公式 ⑦：ACT-R 幂律激活与 Little's Law 并发槽保护

$$
B_i(t) \approx \ln\!\left(\frac{h_i}{1 - d}\right) - d \cdot \ln(t - t_{i,\text{last}} + 1) + w_{\text{kind}}, \qquad C_{\max} = \min\!\big(C_{\text{cfg}},\; \lceil \lambda_{\text{budget}} \cdot \bar{\Delta} \rceil\big)
$$

| 符号 | 名称 | 物理意义与取值示例 |
|---|---|---|
| $B_i(t)$ / $h_i$ / $d$ / $w_{\text{kind}}$ | 激活热度 / 命中数 / 衰减率 / 类型加权 | $d=0.5$ 平方根幂律衰减；`decision`/`gotcha` 享正保护加权 $+1.5$，容量满时优先冷归档 $B_i$ 最低项 |
| $C_{\max}$ / $\lambda_{\text{budget}}$ / $\bar{\Delta}$ | 全局并发槽上限 / 后台 RPM 预算 / 平均耗时 | Little's Law 限制 `memoryd` 跨项目最大并发 LLM 调用数，确保前台主会话永不被限流拖慢 |

##### 公式 ⑧：五组方案 8 维量化评价向量与欧氏范数

$$
\mathbf{v} = (v_1, \dots, v_8) \in [0, 10]^8, \qquad \|\mathbf{v}\|_2 = \sqrt{\sum_{m=1}^{8} v_m^2}, \qquad \eta = \frac{\|\mathbf{v}\|_2}{\sqrt{800}} \times 100\%
$$

| 维度 | A（现状 Dream） | B（热窗+区间） | C（进程内 OCC） | D（纯独立队列） | **E+（定稿终版）** |
|---|---:|---:|---:|---:|---:|
| $v_1$ 缓存经济性 | 1.0 | 8.2 | 9.3 | 6.8 | **9.6** |
| $v_2$ 范围检索效率 | 3.0 | 6.5 | 9.2 | 8.5 | **9.2** |
| $v_3$ 歧义与并发一致性 | 2.5 | 7.5 | 9.2 | 9.0 | **9.8** |
| $v_4$ 全局 L2 & Dot 新鲜度 | 1.5 | 8.5 | 9.2 | 8.8 | **9.6** |
| $v_5$ 主链路隔离度 | 6.5 | 9.5 | 9.2 | 9.8 | **9.9** |
| $v_6$ 拆条与多源弹性 | 3.5 | 7.0 | 9.5 | 8.5 | **9.5** |
| $v_7$ 长期抗腐化 | 4.0 | 7.0 | 9.0 | 8.0 | **9.0** |
| $v_8$ 并发实现简洁度 | 5.0 | 7.5 | 6.8 | 9.0 | **9.5** |
| **$\|\mathbf{v}\|_2$（达成率 $\eta$）** | 10.68 (37.8%) | 21.97 (77.7%) | 25.35 (89.6%) | 24.29 (85.9%) | **26.92 (95.2%)** |

---

#### 1.3.3 Dot 与记忆 Agent（`seelex-memoryd`）的权责边界与治理模型

**核心裁决：`seelex-memoryd` 统一承担 Dot 的记忆收敛，但走物理隔离的 `dot:<dot_id>` 独立队列通道，由 `seelex-hub` 做唯一管辖权鉴权；`dot-sessiond` 绝不另起第二套记忆收敛实现。**

##### A. 三方权责划分（RACI）

| 维度 | **Dot（`seelex-dot-sessiond`）** | **记忆 Agent（`seelex-memoryd`）** | **Hub（`seelex-hub`）** |
|---|---|---|---|
| **核心定位** | **主权管家**：负责与人对话、多项目派工与收口，拥有 `dots_memory/` 的业务主权 | **无主权的后台记忆整理引擎**：负责整理、消歧、建索引、落盘；不与人对话、不派工、不自定管辖权 | **唯一调度与鉴权总台**：持有 `store/dot` 派工账本与指针所有权，签发带管辖权证明的只读任务包 |
| **对 `dots_memory/` 的权限** | 实时只读检索（`memory_read`/`memory_search`）+ 显式手工写入（`memory_write`/`memory_delete`） | 仅在 `dot:<dot_id>` 队列内执行异步收敛写（`dot_chat` + `managed_worker`） | 路由 `memory.enqueue` / `memory.status` / `memory.rollback` / 暂停恢复 |
| **对 `project` / `global` 的权限** | **严禁直接访问**（`ResolveMemoryScope` 双向隔离硬红线） | 队列严格隔离：`project:<pid>` 写 L1 并升格 L2；`dot:<dot_id>` **仅消费 Hub 鉴权投递的只读 L1 增量**，绝不反写 L1/L2 | 唯一管辖权裁判：校验 `AuthorizePointerOp(dotID, workerSID, Read)`，越权直接拒绝 `not_in_jurisdiction` |
| **故障与控制权** | 用户/Dot 可暂停、恢复或按 `consolidation_id` 回滚本 Dot 记忆 | 被动执行，进程崩溃重启绝不拖垮任何 `dot-sessiond` | 统一托管 `memoryd` 生命周期、并发配额与审计台账 |

##### B. 四条不可违反的治理红线

1. **红线 1 — 单向汇聚、严禁回流（No Reverse Leakage）**：
   - 允许的数据流仅有：`Worker L1 增量（经 Hub 鉴权） ──→ Dot 专属记忆`；
   - **绝对禁止** `Dot 记忆 ──→ L2 Global` 或 `Dot 记忆 ──→ Project L1`（防止 Dot 内的私人对话、联系人背景或跨项目机密反向泄漏到单一项目的 WorkerAgent）。
2. **红线 2 — 鉴权在 Hub，不在 `memoryd` 猜（Hub-Signed Jurisdiction）**：
   - `memoryd` 严禁自行扫描 `.seelex/sessions-json` 或推断项目归属；
   - 当某 Worker 完成一轮 L1 收敛时，由 `hub` 查 `store/dot` 所有权表，仅向拥有 Owner 或 `Read` Grant 的目标 `dot:<dot_id>` 队列投递只读增量包（仅含 L1 新增/修订条目 + 交付摘要，绝不含 Worker 原始对话）。
3. **红线 3 — 多 Dot 分享各记各账（Per-Dot Sovereignty）**：
   - 若同一 Worker 被分享给多个 Dot（Owner + Guest），`hub` 分别向 `dot:<owner_id>` 与 `dot:<guest_id>` 投递增量，各自按自身人设与职责视角收敛进各自的 `dots/<id>/dots_memory/`，绝不共用同一份 Dot 记忆。
4. **红线 4 — 同 Dot 双源同队列串行（Zero Race + Heat Priority）**：
   - 同一个 Dot 的两条输入流——① `dot_chat`（Dot 与用户对话 3m 热窗快照，带 300s TTL 截止期）与 ② `managed_worker`（管辖 Worker 的 L1 增量，无紧迫 TTL）——全部汇入 **`dot:<dot_id>` 同一个 EDF×$c\mu$ 串行优先队列**：
     - 天然零写竞争（对话收敛与 Worker 交付永不撞车）；
     - `dot_chat` 因携带紧迫 TTL 自动优先于 `managed_worker` 出队，稳吃热缓存。

##### C. 受 Dot 管辖 Worker 的双路异步并行扇出（L2 全局 vs Dot 管辖）

当受 Dot 管辖的 WorkerAgent 完成一轮对话与 3 分钟冷却后，**绝不对 Worker 原文跑两遍提取**，而是执行「**单次热缓存提取 → L1 落盘 → 双路异步并行扇出（Fan-Out）**」：

```mermaid
flowchart LR
    W["受 Dot 管辖的 Worker<br/>(3m 冷却到期)"] --> P["project:&lt;pid&gt; 队列<br/>单次热缓存提取 → 落盘 L1 项目记忆<br/>(生成 [line_from, line_to])"]

    P -->|"支路 A：去项目化通用规律<br/>(异步并行)"| L2["L2 Global FIFO 队列<br/>→ dataRoot/memory/global/<br/>(MinHash 1ms 去重)"]
    P -->|"支路 B：经 Hub 鉴权的项目增量+行号<br/>(异步并行)"| DOT["dot:&lt;dot_id&gt; 优先队列<br/>→ dataRoot/dots/&lt;id&gt;/dots_memory/<br/>(管理视角聚合)"]
```

两条支路**完全并行、完全独立、互不影响**：
1. **队列与物理存储彻底隔离**：支路 A 走 `L2 Global FIFO` 写 `dataRoot/memory/global/`，支路 B 走 `dot:<dot_id>` 写 `dataRoot/dots/<dot_id>/dots_memory/`；不同目录、不同锁，任一支路排队/失败/重试均不阻塞另一支路。
2. **只做一次热缓存提取**：`ReplayHistory` 热快照仅在 `project:<pid>` 队列消费一次；产出带 `[line_from, line_to]` 的 L1 增量与升格候选后直接扇出，零重复原文扫描。
3. **内容视角正交**：支路 A（L2）只收**去项目化的通用规律/工具链坑点/用户偏好**；支路 B（Dot）只收**经 Hub 鉴权的项目进展/关键决策/风险与交付态**（携带 `project_id + [line_from, line_to]` 锚点）。即便同一用户口径同时命中两路，也在各自域内独立演进、互不覆盖。
4. **修订并行标脏**：当 L1 条目后续被局部覆写或删除时，系统顺着 `refs` **并行异步**给引用该条目的 L2 与 Dot 条目打上 `needs_recheck=true`，两路各自在所属队列内消歧。

---

### 1.4 需要达到的效果（可验收口径）

1. **进程隔离与零阻塞**：记忆收敛在独立 `seelex-memoryd` 进程运行，由 `seelex-hub` 统一启停与路由；`memoryd` 崩溃重启不影响任何在线 `sessiond`；主会话发送消息 P99 延迟增量 $\le 2\text{ms}$，`prefix_key` 零失效。
2. **热缓存优先队列 + AoI 合并**：同项目串行排队（零项目内双写竞争），跨项目受 Little's Law 并发槽保护并行；快过期大上下文按 EDF×$c\mu$ 优先出队；同会话多次入队自动合并覆盖；超 TTL 队尾自动降级为增量摘要。
3. **L1 整理即升格 L2 + 1ms MinHash 判重**：L1 单次热缓存调用同时输出 L1 CRUD 与 L2 通用升格候选（零额外 LLM 调用）；L2 经单 FIFO 队列 + 32 字节 MinHash 在 1ms 内完成同义判重，绝不打回活锁。
4. **Dot 双源零浪费**：Dot 对话走 3m 热缓存收敛（`source_kind=dot_chat`）；管辖 Worker 仅消费已收敛的 L1 增量 + 最终交付摘要（`source_kind=managed_worker`），经 `store/dot` 严格鉴权，绝不重扫 Worker 原文。
5. **行号范围索引 + 局部歧义覆写**：支持 `[line_from, line_to]` 闭区间读回与 2-adic 位图剪枝的范围关键词搜索；电商 `1..20 / 21..40 / 41..60` 局部冲突修订保留原区间与未冲突事实、支持一键整批回滚，并经 `refs` 自动标脏上层 L2/Dot 条目。
6. **Dream 彻底退场**：M5 后 `kernel/dream`、`store/dream` 与旧调度逻辑零引用归零删除。

---

### 1.5 伪代码（关键判定链与调用链）

#### A. `memoryd` 项目串行队列（EDF×$c\mu$ 最大堆 + AoI 队内合并）

```go
func (q *ProjectPriorityQueue) Enqueue(task ConsolidationTask) {
    q.mu.Lock()
    defer q.mu.Unlock()
    // AoI 队内覆盖：同 session_id 已在排队 → 合并为最新快照与最新截止期
    if existing, ok := q.bySession[task.SessionID]; ok {
        existing.RightLine = max(existing.RightLine, task.RightLine) // 左指针保持原值
        existing.ReplaySnapshot = task.ReplaySnapshot
        existing.ExpireAt = task.ExpireAt
        existing.TokenEstimate = task.TokenEstimate
        heap.Fix(&q.heap, existing.heapIdx)
        return
    }
    heap.Push(&q.heap, &task)
    q.bySession[task.SessionID] = &task
    q.signalWakeup()
}

func (q *ProjectPriorityQueue) workerLoop(ctx context.Context) {
    for task := range q.popNextEDF(ctx) {
        q.globalSem.Acquire(ctx) // Little's Law 全局并发槽保护主会话配额
        // 超窗自动降级：若排队后已逼近 TTL，改用增量摘要避免冷读全量历史
        if time.Now().Add(estimateDur(task.TokenEstimate)).After(task.ExpireAt) {
            task.ReplaySnapshot = nil
        }
        report, err := q.consolidator.RunProjectTask(ctx, task)
        q.globalSem.Release()
        if err == nil && len(report.GlobalPromotions) > 0 {
            q.l2Queue.Enqueue(report.GlobalPromotions) // 整理即升格，送入 L2 单 FIFO 队列
        }
    }
}
```

#### B. 并半格左指针 + 单次热缓存提取 + 2-adic 最小冲突集

```go
func (c *Consolidator) RunProjectTask(ctx context.Context, task ConsolidationTask) (Report, error) {
    state, idx := c.ledger.LoadWithIndex(task.BaseDir, ScopeProject)
    leftLine := state.LeftCursors[task.SessionID] // 来自上一次项目记忆水位
    if task.RightLine <= leftLine {
        return Report{Skipped: "no_delta"}, nil
    }
    // 1. 2-adic 梅森素数位图召回最小冲突候选集（仅 2–12 条，非 200 条全量）
    conflictCandidates := idx.QueryByMask(0, math.MaxUint64, extractTermMask(task.DeltaText), 12)

    // 2. 无状态前缀重放（命中 ~90% KV-Cache），单次 JSON 同时产出 L1 CRUD + L2 升格候选
    plan, err := c.extractPlan(ctx, task, conflictCandidates)
    if err != nil { return Report{}, err }

    // 3. Go 确定性裁决（SecretGuard / observed>inferred / 闭区间与 Stern-Brocot 序键分配）
    batch := ArbitrateCRUDOps(plan.L1Ops, state.Entries, idx, task, c.checker)

    // 4. OS 文件锁（~2ms 兜底）内原子追加 memory.jsonl + 推进并半格水位 + 刷新索引与 MEMORY.md
    newCursors := JoinCursors(state.LeftCursors, map[string]uint64{task.SessionID: task.RightLine})
    receipts, err := c.ledger.ApplyBatchWithCursors(task.BaseDir, ScopeProject, batch.Changes, newCursors)
    if err != nil { return Report{}, err }

    // 5. 若有旧条目被改写/删除，按 refs 标脏上层 L2/Dot 的 needs_recheck
    if len(batch.ModifiedIDs) > 0 {
        c.markUpperRefsNeedsRecheck(task.ProjectID, batch.ModifiedIDs)
    }
    return buildReport(receipts, plan.GlobalPromotions), nil
}
```

#### C. L2 单 FIFO 队列 + 32 字节 MinHash 1ms 同义判重

```go
func (l2 *GlobalFIFOQueue) processOne(ctx context.Context, item PromotionCandidate) error {
    // 单 FIFO 顺序执行，无打回活锁
    state, idx := l2.ledger.LoadWithIndex(l2.dataRoot, ScopeGlobal)
    sig := ComputeMinHash(tokenize(item.Title + " " + item.Body))

    bestScore, bestEntry := idx.BestMinHashMatch(sig)
    switch {
    case bestScore >= 0.85:
        // 高度同义重复 → 0-LLM 直接合并 refs 引用来源，不重复写入
        return l2.ledger.AppendRefOnly(l2.dataRoot, ScopeGlobal, bestEntry.ID, item.SourceRef)
    case bestScore >= 0.35:
        // 局部相近 → 仅针对该 1 条旧记录做轻量语义合并/消歧
        merged := l2.mergeWithExisting(ctx, bestEntry, item)
        return l2.ledger.ApplyBatch(l2.dataRoot, ScopeGlobal, merged)
    default:
        // 100% 确定不重复 → 1ms 直接分配区间/SB序键落盘
        return l2.ledger.ApplyBatch(l2.dataRoot, ScopeGlobal, toAddChange(item, sig))
    }
}
```

---

### 1.6 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| **分区单写者（Per-Project Single-Writer Queue）** | 同项目串行、跨项目并行，彻底消灭项目内并发写竞争与复杂 OCC 重试 |
| **EDF×$c\mu$ 优先调度 + AoI 合并** | 保护快过期的大上下文热缓存，消除同会话重复排队 |
| **并半格状态合并（Join-Semilattice CRDT）** | 会话左指针天然幂等单调，免疫重试、重启与乱序 |
| **消费者定义窄端口 + 派生索引** | `store/memory` 零反向依赖；`memory.jsonl` 唯一真相源，`MEMORY.md`/`memory_index.json` 纯派生可重建 |
| **确定性 Go 裁决器（Deterministic Arbiter）** | 密钥拦截、`observed > inferred`、区间/SB 序键分配、MinHash 判重全在确定性代码层完成 |

---

### 1.7 需要改动的文件（分层清单）

**新增**

| 分层 | 文件 | 职责 |
|---|---|---|
| 契约层 | `contract/dto/memory_consolidation.go`、`contract/hub/memory.go` | 收敛配置/报告/队列任务/行号区间查询 DTO 与 Hub→`memoryd` RPC 契约 |
| 基础设施 | `store/root/file_lock_windows.go`、`file_lock_unix.go` | OS 内核级短排他文件锁（`LockFileEx` / `flock`） |
| 存储层 | `store/memory/index.go`、`minhash.go`、`range_ops.go` | 闭区间、Stern-Brocot `RationalKey`、梅森素数 `term_mask` + 2-adic 位图树、32B MinHash、`ReadLineRange`/`SearchInRange`、ACT-R 排序 |
| 存储层 | `store/memory/state.go`、`report.go` | 并半格 `left_cursors` 水位与审计报告（收编自 `store/dream`） |
| 领域层 | `kernel/memory/consolidate/{ports,idle_scheduler,project_queue,l2_queue,warm_replay,arbiter,dot_consolidator,secret_guard,extractor}.go` | 3m 防抖定时器、EDF×$c\mu$+AoI 项目队列、L2 FIFO+MinHash 队列、热快照重放、CRUD 裁决、Dot 双源收敛、收编密钥守门与冷兜底 |
| 独立进程 | `boot/memorydapp/{run,server,wiring}.go`、`infra/memoryd/main.go` | `seelex-memoryd` 独立常驻进程组合根与薄壳入口 |
| 提示词 | `kernel/prompt/assets/assets/memory/consolidate.md` | 增量 CRUD + 局部歧义修订 + 绝对日期 + 同次 L2 升格提取提示词 |

**修改**

| 分层 | 文件 | 改动 |
|---|---|---|
| 存储层 | `store/memory/memory.go`、`store.go`、`dream_ops.go`、`search.go` | 扩展条目新字段（零值兼容）、OS 短锁包裹 `ApplyBatchWithCursors`、泛化 `RollbackConsolidation` |
| 工具层 | `backend/tool/memory/memory.go` | `memory_read`/`memory_search` 增加 `line_from`/`line_to`/`contains`/`kind`/`source_kind` |
| 调度与桥接 | `boot/hubapp/`、`application/hub/server/` | 管控 `seelex-memoryd` 生命周期并路由 `memory.enqueue` / `memory.status` / `memory.rollback` |
| 会话宿主 | `boot/sessiondapp/`、`boot/dotsessiondapp/` | 回合终态 3m 防抖定时器 → 透传 `ReplayHistory` 快照至 Hub；Dot 接入双源收敛 |
| 配置/命令/前端 | `kernel/limit/limits.go`、`application/input/command/command.go`、`gui/frontend/dist/composer-input.js` | 新增 `memory_consolidation` 配置与 `/memory` 命令；前端 15s 节流上报 `composer_activity` |

**删除（M5 归零后）**

| 文件 / 目录 | 迁移去向 |
|---|---|
| `kernel/dream/`、`store/dream/` | 收编至 `kernel/memory/consolidate/` 与 `store/memory/` |
| `boot/sessiondapp/dream_wiring.go`、`boot/dotsessiondapp/dot_dream.go` | 替换为 `memory_consolidation_wiring.go` 与 `dot_memory_consolidation.go` |
| `contract/dto/dream.go`、`kernel/prompt/assets/assets/dream/extract.md` | 替换为 `contract/dto/memory_consolidation.go` 与 `memory/consolidate.md` |

---

## 2 调研依据与架构

### 2.1 外部调研与仓内硬事实摘要

- **外部共识**：本地 Markdown 索引（Claude Code / OpenClaw / Letta 2026）+ 四动词 CRUD（Mem0）+ 时效修订（Zep）是 Coding Agent 记忆最优解；EDF/$c\mu$/AoI/并半格/MinHash 为单写者分区队列提供了严格的数学最优性保证。
- **仓内硬事实**：
  - `store/memory` 已具备三域隔离、追加账本、`RollbackDream` 与 `CompactLedger`（`store/memory/memory.go:46-55`），当前仅有进程内 `sync.Mutex` 无跨进程 OS 锁（`store/memory/store.go`）；
  - `kernel/context/compaction_stack.go:63` 已具备 `ReplayHistory` 前缀重放机制；
  - `kernel/dream` 与 `store/dream` 写死了 24h 冷却与 15m 空闲（`contract/dto/dream.go:45-56`）；
  - `seelex-hub` 已承担所有 `sessiond` / `dot-sessiond` 的进程管理与跨进程路由（`docs/arch/session-split-implementation-spec.md`）。

### 2.2 包级与进程级架构图

```mermaid
flowchart TB
    subgraph FE["前端（GUI / TUI / IM）"]
        CI["composer-input.js<br/>15s 节流交互心跳"]
    end

    subgraph SessionProcs["会话进程群（多进程）"]
        SD["seelex-sessiond<br/>3m 冷却定时器 + ReplayHistory 快照"]
        DSD["seelex-dot-sessiond<br/>Dot 对话热窗 + 派工交付钩子"]
    end

    subgraph HubProc["seelex-hub（常驻控制板）"]
        HUB["boot/hubapp<br/>进程管控 + memory.enqueue 路由"]
    end

    subgraph MemProc["seelex-memoryd（独立记忆进程）"]
        MD["boot/memorydapp"]
        PQ["Per-Project & Per-Dot Queues<br/>project:&lt;pid&gt; / dot:&lt;dot_id&gt;<br/>EDF×cμ 优先堆 + AoI 合并<br/>(同域串行 / 跨域受 Little's Law 并行)"]
        L2Q["L2 Global FIFO Queue<br/>32B MinHash 1ms 同义判重"]
        KMC["kernel/memory/consolidate<br/>WarmReplay / Arbiter / DotConsolidator"]
    end

    subgraph Store["叶子存储（零反向依赖）"]
        SM["store/memory<br/>memory.jsonl + MEMORY.md + memory_index.json<br/>(2-adic 位图 / SB序键 / 并半格水位 / MinHash)"]
        SDOT["store/dot<br/>派工账本与指针管辖权"]
        SR["store/root<br/>WriteAtomic + OS 文件锁"]
    end

    CI --> SD
    SD -->|3m到期透传快照| HUB
    DSD -->|Dot对话/Worker交付| HUB
    HUB --> MD
    MD --> PQ
    PQ --> KMC
    KMC -->|L1整理即升格| L2Q
    KMC --> SM
    L2Q --> SM
    KMC --> SDOT
    SM --> SR
```

### 2.3 数据流与时序图（独立进程 + 优先队列 + 热缓存透传 + L2 FIFO MinHash）

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户 / Composer
    participant S as sessiond (主会话)
    participant H as seelex-hub
    participant Q as memoryd 项目队列 (EDF×cμ + AoI)
    participant C as Consolidator
    participant L1 as L1 store/memory
    participant L2 as L2 FIFO + MinHash

    U->>S: 完成本轮对话，进入 idle
    Note over S: 启动 3m 定时器（期间有 ComposerActivity 则 Reset）
    S->>H: 3m 到期：memory.enqueue(project_id, sid, right_line, ReplaySnapshot, expire_at)
    H->>Q: 路由至 project_id 专属串行优先队列
    Note over Q: 同 sid 在队则 AoI 覆盖合并；否则按 EDF×cμ 插入最大堆
    Q->>C: 出队（受 Little's Law 并发槽保护；超 TTL 则自动降级增量摘要）
    C->>L1: 读并半格左指针 left_cursors[sid] + 2-adic 位图召回最小冲突集
    C->>C: 无状态前缀重放（~90% 热缓存命中），单次产出 L1 CRUD + L2 升格候选
    C->>L1: OS 短锁（~2ms）内 ApplyBatch + 并半格 max 推进左指针 + 刷索引与 MEMORY.md
    C->>L2: L1 整理即升格：投递 L2 单 FIFO 队列（不打回）
    L2->>L2: 32B MinHash 1ms 估算 Jaccard：≥0.85 合并 refs / <0.35 直接写入
    Note over S,U: 全程 sessiond 无锁、无阻塞、prefix_key 零失效、故障物理隔离
```

---

## 3 现状与缺陷

### 3.1 现状结构

1. `store/memory` 仅有进程内 `sync.Mutex`（无跨进程 OS 锁），无行号范围索引、无 2-adic 位图、无 Stern-Brocot 序键、无 MinHash、无并半格左指针；
2. `kernel/dream` 写死 24h 冷却 + 15m 空闲 + 5 会话冷扫（0% 缓存命中），无 L1→L2 即时升格，无局部歧义覆写；
3. 尚无独立 `seelex-memoryd` 进程与 Hub 侧项目粒度串行队列，多 `sessiond` 并发写同项目 L1 与全局 L2 存在物理与逻辑双重写竞争；
4. `boot/dotsessiondapp/dot_dream.go` 仅手动重扫 `dots_message` 刷 digest，未接入管辖 Worker L1 增量与管辖权过滤。

### 3.2 编号缺陷表（`D1–D10`，每条配根因与红测）

| 编号 | 缺陷现象 | 根因（`文件:行`） | 能证明它的红测 |
|---|---|---|---|
| **D1** | 记忆巩固全部冷扫，KV-Cache 命中率为 0% 且默认 24h/15m 滞后 | `contract/dto/dream.go:45-56`；`boot/sessiondapp/dream_wiring.go:154-175` | `TestIdleSchedulerTriggersWarmReplayWithinCacheTTL` |
| **D2** | 3 分钟冷却期内输入框有交互时后端无感知，无法重置倒计时 | `gui/frontend/dist/composer-input.js` 与 `boot/sessiondapp` 缺少交互心跳通道 | `TestIdleSchedulerResetsTimerOnComposerActivity` |
| **D3** | L1 收敛后跨项目事实无法即时升格进 L2 全局记忆 | `kernel/dream/coordinator.go:70-170` 单次仅写单一作用域 | `TestL1ConsolidationPromotesGlobalFactsImmediately` |
| **D4** | 局部歧义无法保留未冲突事实与原区间，且缺跨层 `refs` 标脏 | `kernel/dream/merger.go:118-175` 仅整条替换 | `TestConflictRevisionPreservesRangeAndMarksUpperRefs` |
| **D5** | 不支持 `[line_from, line_to]` 范围读回与 2-adic 位图剪枝搜索 | `store/memory/search.go:30-75`、`backend/tool/memory/memory.go:258-340` | `TestDyadicRangeSearchMatchesExactScanWithPruning` |
| **D6** | 条目拆分或多源并发插入无有理序键，易发生序号冲突/漂移 | `store/memory/memory.go:150-190` 仅按 `ID` 字典序 | `TestSternBrocotOrderKeyInsertsWithoutReindexing` |
| **D7** | Dot 无法自动收敛管辖 Worker 的已收敛 L1 增量，仍重扫原始会话 | `boot/dotsessiondapp/dot_dream.go:21-60` | `TestDotDualSourceConsolidationRespectsJurisdiction` |
| **D8** | 离线 `kernel/dream` 与 `store/dream` 与新体系形成重复实现 | `kernel/dream/`、`store/dream/`、`application/input/command/command.go:394-397` | `TestLegacyDreamPackagesRemovedAndZeroReferences` |
| **D9** | 多 `sessiond` 并发写同项目 L1 缺独立进程串行队列、EDF×$c\mu$ 调度与 AoI 合并，且缺 OS 短锁兜底 | `store/memory/store.go:22-35` 仅进程内 mutex；无 `memoryd` 队列 | `TestProjectQueueEDFPriorityAndAoICoalescing` |
| **D10** | L2 并发写入缺单 FIFO 队列与 MinHash 同义去重；跨会话左指针缺并半格防倒退保障 | `store/memory/store.go` 无 MinHash 与 `left_cursors` 半格合并 | `TestL2FIFOMinHashDedupeAndSemilatticeCursors` |

---

## 4 里程碑与测试

### 4.1 里程碑（每步带硬验收门）

| 里程碑 | 核心交付 | 硬验收门 |
|---|---|---|
| **M0：契约与数论集合底座** | `contract/dto/memory_consolidation.go`、`contract/hub/memory.go`；`store/root` OS 短排他文件锁；`store/memory` 闭区间 + 梅森素数 2-adic 位图 + Stern-Brocot 序键 + 32B MinHash + 并半格 `left_cursors` + `ReadLineRange`/`SearchInRange`；升级 `memory_read`/`memory_search` | `D5`/`D6`/`D10`（半格与 MinHash 部分）红测转绿；2-adic 剪枝与暴力扫描 1000 次随机属性测试 100% 等价；旧 `memory.jsonl` 兼容折叠全绿；`store` 根包零改动 |
| **M1：资产收编与冲突裁决** | 收编 `SecretGuard`/`MergeCandidates`/`Extractor` 至 `kernel/memory/consolidate`、`State`/`Report` 至 `store/memory`；实现 CRUD 局部歧义修订 + `refs` 标脏 + ACT-R 激活排序；`/dream` 切弃用转发 | `D4` 红测转绿；电商 `1..20 / 21..40 / 41..60` 局部覆写 + 回滚逐字节还原全绿；`observed > inferred` 门禁全绿 |
| **M2：独立 `memoryd` 进程 + Hub 调度 + 3m 热缓存队列** | `boot/memorydapp` + `infra/memoryd`；项目粒度 EDF×$c\mu$ 优先串行队列 + AoI 队内合并 + Little's Law 并发槽；`sessiondapp` 3m 防抖定时器 + `ReplayHistory` 透传/超窗降级；GUI `composer-input.js` 15s 心跳 | `D1`/`D2`/`D9` 红测转绿；快过期 60k 上下文优先于 5k 上下文出队；同会话二次入队合并为 1 次；`memoryd` 强杀重启不中断主会话且 `prefix_key` 零变化；`-race` 全绿 |
| **M3：L1 整理即升格 L2（FIFO + MinHash）** | 单次热缓存调用同出 L1 CRUD 与 L2 升格候选；L2 单 FIFO 队列 + 32B MinHash 三档判重（≥0.85 合并 `refs` / 0.35–0.85 轻量合并 / <0.35 直写） | `D3`/`D10` 红测转绿；跨项目同义表达 0-LLM 判重拦截；L1 改写自动标脏 L2 `needs_recheck` |
| **M4：Dot 双源管辖收敛** | `boot/dotsessiondapp` 接入 Dot 对话 3m 热窗 + 管辖 Worker L1 增量与交付摘要投递 `memoryd`；整合替代 `RefreshDotOwnershipDigests` | `D7` 红测转绿；未管辖项目结构性拒绝；不读 Worker 原文；`TestDotClosureExcludesEngineeringToolPackages` 全绿 |
| **M5：Dream 退场与 E2E 总验收** | 删除 `kernel/dream`、`store/dream`、`dream_wiring.go`、`dot_dream.go`；补齐多进程并发/崩溃/缓存/回滚 E2E；更新模块 README | `D8` 红测转绿；全仓 `gofmt`/`go build`/`go vet`/`go test`/`node --test` 全绿 |

### 4.2 新增测试矩阵

- **数论与集合属性测试**（`store/memory/index_test.go`、`minhash_test.go`）：2-adic 剪枝等价性（1000 次随机区间，剪枝率 ≥ 75%）；Stern-Brocot 连续 64 次拆分的严格单调与 $\gcd=1$；MinHash 中英文同义句相似度分档校验；并半格 `left_cursors` 交换律/结合律/幂等律测试。
- **队列与调度测试**（`kernel/memory/consolidate/project_queue_test.go`、`l2_queue_test.go`）：EDF×$c\mu$ 插队保热窗、AoI 同会话覆盖合并、超 TTL 队尾自动降级、Little's Law 并发槽限流、L2 单 FIFO 无活锁验证。
- **歧义修订与多进程并发测试**（`kernel/memory/consolidate/arbiter_test.go`、`store/memory/file_lock_test.go`）：电商 `1..20 / 21..40 / 41..60` 局部覆写与回滚；多进程 OS 文件锁并发压测零损坏。

### 4.3 旧测试翻新清单

| 既有测试文件 | 处置 | 说明 |
|---|---|---|
| `store/memory/{memory,search,store,dot_memory}_test.go` | **保留 + 扩展** | 保留原契约，追加新字段零值兼容、范围检索、OS 短锁与并半格水位用例 |
| `store/memory/dream_ops_test.go` | **改写为 `consolidation_ops_test.go`** | 泛化为 `RollbackConsolidation` + `CompactLedger`（含索引重建校验） |
| `backend/tool/memory/{memory,scope_dot}_test.go` | **保留 + 扩展** | 追加 `memory_read`/`memory_search` 行号范围与过滤参数用例 |
| `store/dream/{lease,state}_test.go` | **迁移至 `store/memory/` 后删除** | 保留缺席读与多进程并发锁测试，租约升级为 OS 内核文件锁 |
| `kernel/dream/{extractor,merger}_test.go` | **迁移至 `kernel/memory/consolidate/` 后删除** | 保留冷摘要、密钥守门、`observed > inferred` 全部判据 |
| `kernel/dream/dream_test.go` | **删除（由 `idle_scheduler_test.go` 与 `project_queue_test.go` 替代）** | 24h/15m 离线门禁已下线 |
| `boot/dotsessiondapp/dot_dream_test.go` | **改写为 `dot_memory_consolidation_test.go`** | 覆盖 Dot 双源收敛与管辖权门禁 |
| `test/dream_e2e_test.go` | **改写为 `test/memory_consolidation_e2e_test.go`** | 覆盖 `sessiond` → `hub` → `memoryd` 全链路热缓存收敛、L2 升格、局部覆写与回滚 |

---

## 5 验证与保障

1. **Lint 与结构门禁**：`gofmt -l .`、`go vet ./...`、`go build ./...`、`go build -tags "gui,desktop,production" ./...`、`test/architecture_test.go`、`e2e/semantic_file_naming_gate_test.go`、`e2e/sessiond_role_closure_test.go`、`store` 根包 ratchet。
2. **性能基准与目标值**：
   - `BenchmarkDyadicSearchInRange`（200 条目）：**< 50 μs**，剪枝率 **≥ 75%**；
   - `BenchmarkL2MinHashDedupe`（200 条目）：**< 100 μs**（远低于 1ms 预算）；
   - `BenchmarkProjectQueueEDFPop`（100 排队任务）：**< 1 μs**；
   - `OnComposerActivity` 节流心跳：**< 500 ns**（零磁盘 I/O）。
3. **锁竞争**：项目内串行队列与 L2 单 FIFO 队列天然单写者无锁竞争；`store/memory` OS 文件锁仅覆盖 ~2ms 落盘临界区（崩溃由内核瞬间释放），16 进程/goroutine 压测零死锁、零损坏。
4. **数据竞争（`-race`）**：对 `./store/memory/...`、`./kernel/memory/...`、`./backend/tool/memory/...`、`./boot/{memorydapp,sessiondapp,dotsessiondapp,hubapp}/...` 跑 `go test -race -count=1`，覆盖并发入队 + AoI 覆盖 + 主会话发消息竞态面。
5. **上游接入口（防孤立实现）**：
   - `sessiondapp` 回合终态 → `hub` → `memoryd` 项目队列（`test/memory_consolidation_e2e_test.go`）；
   - GUI `composer-input.js` → `session.composer_activity` → 防抖定时器重置（`composer-input.test.mjs` + 桥接测试）；
   - `dotsessiondapp` 派工交付 → `hub` → `memoryd` Dot 收敛（`dot_memory_consolidation_test.go`）；
   - `memory_read`/`memory_search` → `store/memory` 2-adic 范围检索（`backend/tool/memory/memory_test.go`）。
6. **反孤立门禁**：新字段（`order_key`/`term_mask`/`minhash`/`activation`/`refs`/`left_cursors`）必须在写、折、查三端均有真实消费测试；M5 后 `git grep "kernel/dream\|store/dream"` 必须返回 **0 命中**。

---

## 6 红测复跑

| 缺陷编号 | 红测用例名 | 期望结果（行为变正确，非放宽断言） | 未转绿归属 |
|---|---|---|---|
| **D1** | `TestIdleSchedulerTriggersWarmReplayWithinCacheTTL` | 3m 无交互透传 `ReplayHistory` 命中热缓存且主会话 `prefix_key` 零变动 | `kernel/memory/consolidate` + `boot/sessiondapp` |
| **D2** | `TestIdleSchedulerResetsTimerOnComposerActivity` | 2m50s 收到输入框心跳后取消原定时器并重置 3m，期间 0 触发 | `kernel/memory/consolidate` + `gui/frontend` |
| **D3** | `TestL1ConsolidationPromotesGlobalFactsImmediately` | 单次 L1 整理同周期产出并升格全局 `observed` 事实至 L2 且带 `refs` | `kernel/memory/consolidate` |
| **D4** | `TestConflictRevisionPreservesRangeAndMarksUpperRefs` | 电商 `m-001 [1..20]` 局部修订保原区间、标脏上层 `refs`、回滚逐字节还原 | `kernel/memory/consolidate/arbiter.go` + `store/memory` |
| **D5** | `TestDyadicRangeSearchMatchesExactScanWithPruning` | 范围关键词检索与全扫 100% 一致，2-adic 位图剪枝 ≥75% | `store/memory/index.go` + `range_ops.go` |
| **D6** | `TestSternBrocotOrderKeyInsertsWithoutReindexing` | 连续拆分/并发插入生成合法既约分数键，全序递增、他条零改写 | `store/memory/index.go` |
| **D7** | `TestDotDualSourceConsolidationRespectsJurisdiction` | Dot 双源在 `dot:<dot_id>` 队列内串行收敛（`dot_chat` 优先于 `managed_worker`），越权返回 `not_in_jurisdiction`，绝不回流至 L1/L2，不读 Worker 原文 | `boot/dotsessiondapp` + `boot/hubapp` + `kernel/memory/consolidate` |
| **D8** | `TestLegacyDreamPackagesRemovedAndZeroReferences` | `kernel/dream`、`store/dream` 删除且全仓 0 引用 | M5 清理批次 |
| **D9** | `TestProjectQueueEDFPriorityAndAoICoalescing` | 快过期大上下文插队保热窗；同会话二次入队合并；OS 短锁并发零损坏 | `kernel/memory/consolidate/project_queue.go` + `store/root` |
| **D10** | `TestL2FIFOMinHashDedupeAndSemilatticeCursors` | L2 同义表达 1ms MinHash 判重不活锁；并半格左指针乱序重试零倒退 | `kernel/memory/consolidate/l2_queue.go` + `store/memory` |

复跑命令：

```text
go test -v ./store/memory/... ./kernel/memory/... ./backend/tool/memory/... ./boot/memorydapp/... ./boot/dotsessiondapp/... ./test/... -run "Memory|Consolidat|Dyadic|SternBrocot|IdleScheduler|ProjectQueue|L2FIFO|DotDualSource|LegacyDream" -count=1
go vet ./...
go build ./...
go build -tags "gui,desktop,production" ./...
node --test gui/frontend/dist/composer-input.test.mjs gui/frontend/dist/settings-memory-consolidation.test.mjs
```

---

## 7 方案 E++ 落地升级、54 场景压测重构与量化评测总览（已实现）

M0–M5 全量落地并删除 `kernel/dream`、`store/dream` 后，基于 72→116 条离线基准、真实 `pprof` CPU/Alloc 剖析、54 场景规模/资源压测（`TestMemoryV2ScaleAndResourceBenchmark50Plus`）以及真实 API LoCoMo（`locomo10.json`）评测，系统进一步演进为 **方案 E++（资源有界、零分配热路径、可观测可控）**。

### 7.1 方案 E++ 七项核心工程升级

| 升级项 | 落点文件 / 符号 | 解决的问题与机制 | 量化收益 |
|---|---|---|---|
| **1. 16×`uint16` b-bit MinHash + ID 污染修复** | `store/memory/minhash.go` (`ComputeEntryMinHash`)、`index.go`、`store.go`、`l2_queue.go` | 原 `[8]uint32` 步长 0.125 偏粗且 `store/memory` 曾把 `Entry.ID` 混入签名导致 `queue_J != direct_J`；升级为 16×`uint16` 紧致打包进同一 `[8]uint32`（仍为 32B，契约零破坏），严格仅哈希 `Title + Body` 并过滤轻停用词 | 量化步长 $0.125 \to 0.0625$（方差减半）；`queue_J == direct_J` **12/12 完全对齐**；`ded-07` 近义陷阱准确落回 `<0.35`，误合并率 **0.0%** |
| **2. 自动压实不变式 + `MaxRefsPerEntry=32`** | `store/memory/memory.go` (`MaxRefsPerEntry=32`)、`dream_ops.go` (`autoCompactLedgerUnlocked`)、`store.go` | 高频 `AppendRefOnly` 曾导致单条目 200 行（200× 膨胀、493.9 KB）；建立空间界不变式：批量写 $R \ge \max(64, \lceil 2.5 \cdot \max(N, 1) \rceil)$、`AppendRefOnly` $R \ge \max(3, \lceil 2.5 \cdot \max(N, 1) \rceil)$ 时在写锁内原子压实，并保留最新 `ConsolidationID` 尾段以确保 `RollbackConsolidation` 100% 字节级精确回滚；单条 `Refs` 去重封顶 32 | `l2_fifo_flood_200` 膨胀 **200.0× → 2.0×**、磁盘 **493.9 KB → 4.0 KB (-99.2%)**、P50 **29.5ms → 1.1ms (26.5×↑)** |
| **3. stat 校验 64-scope LRU 进程内读缓存** | `store/memory/index.go` (`ledgerReadCache`, `maxLedgerCacheEntries=64`)、`store.go` (`Load`, `LoadWithIndex`) | 每次 `LoadWithIndex` 反复全量读盘、反序列化 JSONL 并重建 2-adic 树导致 20 次查询分配 66.5 MB；按规范化 `ledgerPath` 缓存 `(State, *DyadicIndex)`，读时以 `os.Stat(mtime, size)` 校验（同进程写入即刷新/失效，跨进程写入由 `mtime/size` 捕获） | `scale_200_heavy_revise_3x` TotalAlloc **66.0 MB → 15.8 MB (4.2×↓)**（`clean_append` **7.0×↓**），20 次查询 P50 **12.0ms → <1ms**，P99 **20.5×↓** |
| **4. L1 `OpAdd` MinHash 同义防重守门** | `kernel/memory/consolidate/arbiter.go` (`l1MinHashDuplicateThreshold=0.85`) | `ArbitrateCRUDOps` 原仅按 `ID` 去重，模型为同义事实换新 ID 会导致 L1 堆积 240–678 对近重复；新增 `OpAdd` 同 `Kind` MinHash 校验，$\hat{J} \ge 0.85$ 直接跳过并记录 `l1_minhash_duplicate`（不影响显式 `OpUpdate`/`OpRevise`） | `l1_dup_rate30_t60` 近重复对 **678 → 13 (-98.1%)**、活条目 **46 → 12**、磁盘 **82.1 KB → 21.5 KB** |
| **5. `pprof` 调用栈扁平化与零分配流式分词** | `store/memory/search.go` (`ForEachToken`, mini-IDF 排序)、`index.go`、`range_ops.go`、`arbiter.go` | `pprof` 显示 `Tokenize` 占 92.99% 分配对象（`[]rune`/`strings.ToLower`/`dedupe` map）；改写为单遍零分配 `ForEachToken` 与栈上 `uint64` 位掩码匹配，并压平 `SearchInRange` 重复校验与中间转发 | `DyadicRangeSearch` **33,411 → 2,732 ns/op (12.2×↑)**、allocs **54 → 7 (-87%)**；`MinHashDedupe` **14,433 → 2,518 ns/op (5.7×↑)**、**0 B / 0 allocs (-100%)** |
| **6. 热重放输出预算与显式主语/绝对日期规则** | `kernel/memory/consolidate/warm_replay.go` (`defaultReplayMaxOutputTokens=4096`)、`kernel/prompt/assets/assets/memory/consolidate.md` | 避免长对话 JSON 提取被截断；强制提取显式人名/模块主语（禁用裸代词）并将所有相对时间归一化为绝对日期 `YYYY-MM-DD` | 真实 API LoCoMo（`deepseek-chat`）准确率从 **76.7% (23/30)** 跃升至 **92.9% (13/14)**，检索 P50 **5.1ms** |
| **7. GUI Web 设置开关与运行时覆盖层** | `gui/frontend/dist/index.html` (`#memory-consolidation-enabled-setting`)、`gui/bridge_memory.go`、`backend/limit/overlay/overlay.go` (`runtime-limits.json`) | 用户可在桌面/Web 设置页一键开关异步记忆收敛，持久化至数据根 `runtime-limits.json`（覆盖链：内置默认 ← `seelex.yaml` ← `runtime-limits.json`），关闭后暂停后台自动收敛并保留已有记忆只读 | 前端单测 `settings-memory-consolidation.test.mjs` 与 `gui/bridge_memory_test.go` 全绿 |

### 7.2 量化评测总表

#### A. 离线 116 用例 8 维度基准（`test/memory_eval`，0 外部 DB / 0 LLM 成本）

- **总计**：**110/116 PASS**（4 BORDERLINE，2 FAIL），全套运行约 1.6–2.1s；纯内存索引查询 `<0.05ms`；**0 Dot 管辖违规**、**0 SecretGuard 凭证泄漏**、**100% 字节级无损回滚**。

| 评估维度 | 用例数 | 核心指标 |
|---|---:|---|
| Single-Session Recall（含 OM 长噪音 / Hermes / HippoRAG 三跳） | 18 | Recall@K **94.4%** / Precision@K **94.4%** / F1 **94.4%** / MRR **0.944** |
| Range 2-adic Search（闭区间 + 2-adic 位图剪枝） | 16 | Recall@K **100.0%** / F1 **100.0%** / MRR **1.000** / 平均块剪枝 **62.3%**（128 条噪音日志 >85%） |
| Temporal Conflict Update（电商局部覆写 + 置信度守门） | 18 | Exact **100.0%** / PartialPreserve **100.0%** / Resolution **100.0%** |
| L2 MinHash Dedupe（三档裁决 + 10 条近义陷阱） | 20 | FalseMerge **0.0%** / DuplicateLeak **11.1%** |
| Dot Jurisdiction Isolation（Owner/Guest/越权/反回流） | 12 | Violations **0**（硬门禁 0）/ Pass **100.0%** |
| ACT-R Retention（幂律冷归档 + `decision`/`gotcha` 保护） | 10 | RetainRecall **100.0%** / ArchivePrecision **100.0%** |
| Warm-Cache Scheduling（EDF×$c\mu$ + AoI + TTL 降级） | 12 | OrderAcc **100.0%** / AoICoalesce **100.0%** / WarmHit **88.9%** |
| Adversarial & Rollback（SecretGuard + 重负载回滚） | 10 | Pass **100.0%** / SecretLeaks **0** / RollbackExact **100.0%** |

#### B. 真实 API LoCoMo（`locomo10.json`，`deepseek-chat`）与 9 系统 SOTA 横向定位

| 轮次 / 条件 | 样本数 | 准确率 | 检索延迟 P50 | 平均上下文 |
|---|---:|---:|---:|---:|
| **Round 1**（默认提示词） | 30 QA | **76.7%** (23/30) | **5.6 ms** | 3,426 tokens |
| **Round 2**（显式主语 + 绝对日期提示词修复；第 15 题遇 `402` 余额上限中止） | 14 QA | **92.9%** (13/14) | **5.1 ms** | 6,538 tokens |

完整 9 系统 SOTA 对比矩阵（Seelex Memory v2、Mastra OM、Nous Hermes、Hindsight、HippoRAG、Zep/Graphiti、Mem0、Letta/MemGPT、Claude Code Auto-Dream）及诚实短板分析见 [`docs/research/memory-sota-comparison-2026.md`](../research/memory-sota-comparison-2026.md)。
