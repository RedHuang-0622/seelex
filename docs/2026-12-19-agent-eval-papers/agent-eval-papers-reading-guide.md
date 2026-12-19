# Agent 评测论文导读：从 SWE-bench 到 trace health

> 调研日期：2026-12-19。范围：LLM Agent / 软件工程 Agent 的基准与评测方法学，核心 10 篇按统一模板展开，另附 7 篇延伸（简表）。
>
> 核验方式：先 `web_search` 定位，再抓一手页面。抓取的 arXiv abstract 页 17 个（`https://arxiv.org/abs/<id>`），arXiv HTML 正文 8 篇（用于核对数据集规模、指标定义与实验数字），OpenAI 博客 1 篇，会议 / OpenReview 页面若干（用于核对 venue）。文中数字全部来自这些页面；**标注「未核实」的条目表示没有取得一手证据**。
>
> 读法提示：同一篇论文的 arXiv 版与会议版常给出不同规模（本次调研遇到 4 处），下文按「vN 写什么、会议版写什么」分别标注。

**核验记录（核心 10 篇）**

| 论文 | 一手页面 | 读到的版本 | 核对内容 |
|---|---|---|---|
| SWE-bench | arxiv.org/abs/2310.06770 | v3（2024-11-11） | 摘要、2,294 / 12 仓库、1.96%、Lite 300 |
| SWE-bench Verified | openai.com/index/introducing-swe-bench-verified | 页面标注 Updated 2025-02-24 | 93 名标注者、1,699 抽样、500 入选、38.3% / 61.1% / 68.3%、33.2% |
| SWE-bench Live | arxiv.org/abs/2505.23419（+ arXiv HTML v2） | v2（2025-06-01） | 1,319 / 93、Docker、Lite 子集 7.00%–17.67% |
| Multi-SWE-bench | arxiv.org/abs/2504.02605（+ arXiv HTML v1） | v1（2025-04-03） | 1,632 / 7 语言 / 68 标注者 / 2,456 候选；会议版 2,132 / 8 语言 |
| AgentBench | arxiv.org/abs/2308.03688（+ arXiv HTML v3） | v3（2025-10-04） | 8 环境、29 个 LLM、OA 加权规则 |
| WebArena | arxiv.org/abs/2307.13854（+ arXiv HTML v4） | v4（2024-04-16） | 812 任务、241 模板、14.41% / 78.24% |
| τ-bench | arxiv.org/abs/2406.12045（+ arXiv HTML v1） | v1（2024-06-17） | 115 + 50 任务、pass^k 定义、61% / 35% / 25% |
| Agent-as-a-Judge | arxiv.org/abs/2410.10934（+ arXiv HTML v2） | v2（2024-10-16） | 55 任务、365 需求、88.52% / 83.88% / 90.44%、30.58 美元 |
| JudgeBench | arxiv.org/abs/2410.12784（+ arXiv HTML v2） | v2（2025-04-05） | 350 对、154 / 98 / 56 / 42、GPT-4o ≈50% |
| pass@k（Codex） | arxiv.org/abs/2107.03374（+ ar5iv 正文） | v2（2021-07-14） | 164 题、7.7 测试 / 题、n=200、k≤100、28.8%、70.2% |
| AI Agents That Matter | arxiv.org/abs/2407.01502（+ arXiv HTML v1） | v1（2024-07-01） | 53% / 41% 成本降幅、1,350 任务回本点 |

---

## ① 快速结论（5 条）

1. **软件工程基准的分数已经不能直接引用。** SWE-bench 原版最强 1.96%（2023-10），人工修订后的 Verified 上 GPT-4o 到 33.2%；但同批抽样里 68.3% 被判为描述欠定或判分不公。换到新鲜基准，最优方法又落回 17.67%（SWE-bench-Live Lite 子集）与 19.32%（Multi-SWE-bench）。分数差异的大头来自基准版本、环境构建与脚手架，不是模型能力的净变化。

2. **判分正在从「看终态」走向「看过程」，但判官本身要先被评测。** Agent-as-a-Judge 与人类多数意见的一致率是 83.88%–90.44%，同条件下 LLM-as-a-Judge 是 60.38%–84.15%，而成本只要 30.58 美元（人评按 15 美元时薪折算约 1,297.50 美元）。另一面，JudgeBench 上 GPT-4o 做判官只有约 50%，与随机猜无异，换一个 prompt 才到 56%。

3. **统计口径决定结论。** pass@k 是「k 次里至少一次成功」的无偏估计（n=200、k≤100），面向部署的 τ-bench pass^k 是「k 次全都成功」。gpt-4o 在 τ-retail 的 pass^1 约 61%，pass^8 只剩约 25%。只报 pass@1 或只报高 k 的 pass@k，都会把可靠性说反。

4. **成本与准确率必须同时报，而且基准可以被捷径刷分。** 联合优化在精度不变的前提下把变量成本降低 41%–53%（Llama-3-70B / GPT-3.5）；WebArena 上存在利用基准特征的捷径 agent。没有 holdout、没有成本口径的分数，支撑不了选型决策。

5. **污染与新鲜度是结构性问题。** SWE-Bench Illusion 用两个反直觉的诊断任务发现：模型只看 issue 描述就能以最高 76% 命中 bug 文件路径，在 SWE-bench 之外的仓库只有 53%；函数复现的逐字相似度也是 35% vs 18%。对策不是换更难的题，而是活基准 + 冻结分片 + 版本化快照 + 判官校准这一套评测治理。

---

## ② 逐篇导读

> 统一模板：① 出处 ② 要解决的问题 ③ 方法与基准设计 ④ 核心指标与公式 ⑤ 主要结论与数字 ⑥ 局限、争议或误用风险 ⑦ 对 Seelex / 软件工程 Agent 评测的启示。
>
> 核心 10 篇（下文 1–10）覆盖题目点名的全部基准与方法；trace health、安全、污染、长程成本四类相关性最强的 7 篇放在本节末尾的延伸表。

### 1. SWE-bench / SWE-bench Verified

**① 出处**

- 题目：SWE-bench: Can Language Models Resolve Real-World GitHub Issues?
- 作者/机构：Carlos E. Jimenez\*、John Yang\*（共同一作）、Alexander Wettig、Shunyu Yao、Kexin Pei、Ofir Press、Karthik Narasimhan；Princeton University / Princeton Language and Intelligence，Kexin Pei 属 University of Chicago
- 年份与发表：arXiv 2023-10-10（v1），2024-11-11（v3）；ICLR 2024
- 链接：<https://arxiv.org/abs/2310.06770> ｜ OpenReview <https://openreview.net/forum?id=VTF8yNQM66> ｜ 主页 <https://www.swebench.com/original>
- 修订子集：OpenAI《Introducing SWE-bench Verified》，2024-08-13，<https://openai.com/index/introducing-swe-bench-verified/>

**② 要解决的问题**

HumanEval 式的代码评测只给函数签名与 docstring，考单文件补全，当时已饱和。真实软件工程的难点是在大仓库里定位问题、跨文件修改、让仓库自带的回归测试重新变绿。SWE-bench 要把「issue → patch → 测试」整条链路做成可执行、可自动判分的评测。

**③ 方法与基准设计**

- 任务：给定 issue 文本和仓库快照，输出能应用的补丁。
- 构建：从 12 个流行 Python 仓库的 issue/PR 对做三阶段筛选（PR 关联 issue、改动涉及测试、可执行验证），得 2,294 个实例；Lite 子集 300 个（覆盖 11/12 仓库）；另发布 SWE-bench-train，19,000 个非测试实例、37 个仓库。
- 环境：每个实例一个 Docker 镜像，仓库在 PR 的基线 commit 上装好。
- 判分：Fail-to-Pass 测试在打补丁后必须全部通过，Pass-to-Pass 测试不能被破坏，测试用仓库自带框架执行。
- Verified 修订：OpenAI 与 SWE-bench 作者合作，93 名有 Python 经验的开发者人工筛查 1,699 个随机样本（标注三栏：issue 是否欠定、判分标准是否公平、其他问题），留 500 个组成 SWE-bench Verified，并声明它取代原 SWE-bench 与 SWE-bench Lite 的测试集；同时放出全部标注，可按难度切片（easy 196 个、hard 45 个）。

**④ 核心指标与公式**

`% Resolved = (1/N) · Σ 1[该实例的 FAIL_TO_PASS 与 PASS_TO_PASS 全部通过]`。没有部分分，一次提交一个补丁，等价于 pass@1 的口径。评测成本主要花在镜像构建与测试执行，而不是模型调用。

**⑤ 主要结论与数字**

- 原版：最好的 Claude 2 解决 1.96%（BM25 检索、13k 上下文）；SWE-Llama 7B 0.70%；上下文从 13k 放宽到 27k，Claude 2 反而降到 1.87%。检索是瓶颈之一：BM25 在 13k 下对 oracle 文件的平均召回只有 29.58%。
- Verified：38.3% 的样本被判为 issue 描述欠定，61.1% 被判为单元测试可能把正确解判错，合计 68.3% 被过滤。GPT-4o 在 Verified 上解决 33.2%（简单脚手架），开源脚手架 Agentless 从 16% 翻倍。

**⑥ 局限、争议或误用风险**

- 只有 Python、12 个仓库，任务以 bug fix 和小功能为主，无法代表多语言与跨构建系统的工程现场。
- 环境与测试是主要误差源：镜像装不上、测试抖动、断言过严，都会把正确补丁判错。Verified 就是为此而做，其作者也承认 68.3% 的过滤「可能偏严」（overzealous）。
- 全或无判分：过了测试不等于按 issue 意图修好，也不等于没有引入新问题。
- 污染：issue/PR 来自公开仓库，训练语料大概率覆盖。SWE-Bench Illusion（ICSE-SEIP 2026）的量化证据是：仅凭 issue 描述猜 bug 文件路径，在 SWE-bench 上最高 76%，非 SWE-bench 仓库只有 53%。
- Verified 与原版、Lite 的分数不可互比；同一模型在不同 scaffold、不同 harness 版本下的分差可以到两位数。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 对外报分用 Verified 或更新版子集，并写清版本、分片、harness 版本；跨版本比较没有意义。
2. 自建内部评测集时，该抄的是 Verified 的**抽样流程**（多人标注 → 剔除欠定与不公平判分），不是它的题目。不做这一步，68% 的噪声会把真实改进淹没。
3. 报告里把「补丁错」与「环境失败」分开计（apply 失败、镜像坏、测试超时单独成列），否则修环境会被记成修代码。

### 2. SWE-bench Live

**① 出处**

- 题目：SWE-bench Goes Live!
- 作者/机构：Linghao Zhang、Shilin He、Chaoyun Zhang、Yu Kang、Bowen Li、Chengxing Xie、Junhao Wang、Maoquan Wang、Yufan Huang、Shengyu Fu、Elsie Nallipogu、Qingwei Lin、Yingnong Dang、Saravan Rajmohan、Dongmei Zhang；微软（官方仓库 `microsoft/swe-bench-live`）
- 年份与发表：arXiv 2025-05-29（v1），2025-06-01（v2）；NeurIPS 2025 Datasets & Benchmarks（OpenReview `OGWkr7gXka`）
- 链接：<https://arxiv.org/abs/2505.23419> ｜ 项目页 <https://swe-bench-live.github.io/> ｜ 数据 <https://huggingface.co/SWE-bench-Live>

**② 要解决的问题**

静态基准三个毛病：发布后不再更新、仓库覆盖窄、实例与环境靠人工搭建。结果既不可扩展，又给过拟合和污染留下入口。

**③ 方法与基准设计**

- 一条自动构建流水线，从新 issue 一路做到可执行 Docker 镜像，去掉人工瓶颈，使数据集能持续追加。
- 规模：arXiv v2 报 1,319 个任务、93 个仓库，issue 创建时间在 2024 年之后；NeurIPS 2025 版摘要把数字更新为 1,890 个任务、223 个仓库。引用必须带版本与日期。
- 判分沿用 SWE-bench 协议（FAIL_TO_PASS），每个任务一个独立镜像。
- 维护节奏：项目仓库 2025-09-17 公告称每月向 full split 新增 50 个核验过的 issue，lite 与 verified 分片冻结供排行榜横向比较（此条为项目仓库自述，非论文数字）。

**④ 核心指标与公式**

resolved rate 为主；另报 Apply%（补丁能干净应用的比例）与 Loc. Success%（定位到正确文件/函数的比例），构成「定位—应用—通过」三段诊断。

**⑤ 主要结论与数字**

- Lite 子集：OpenHands+GPT-4o 7.00%，SWE-agent+GPT-4.1 16.33%，Claude 3.7 Sonnet 在两个框架下都是 17.67%。
- 论文横向对比：Multi-SWE-bench 上最强方法 19.32%，OmniGIRL 最高 8.6%。静态 Python 基准上的高分有明显「基准熟悉度」成分。

**⑥ 局限、争议或误用风险**

- 自动构建换来规模，可能牺牲测试质量；环境失败样本怎么处理会直接影响分数，论文没有把它标准化成通用协议。
- 「live」意味着不可完全复现：不同月份跑出来的题目集合不同，只有冻结的 lite/verified 分片能做纵向比较。
- 仓库难度差异大，平均分掩盖长尾；语言与操作系统仍以 Python/Linux 为主（多语言分片是后续工作）。
- 数字随版本变化（1,319 → 1,890），二手引用经常混用，需回到对应版本的摘要。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 内部评测集要做成「活」的：定期从真实 issue 补新题，同时冻结一个小分片做纵向回归。Seelex 可以在 goal 收口时把新踩到的真实任务沉淀为样本。
2. 报告必须带「基准快照日期 + 分片名」两个字段，缺一个就不可比。
3. 把 resolved 拆成定位 / 应用 / 通过三段来报，失败时能区分是搜索问题还是编辑问题。

### 3. Multi-SWE-bench

**① 出处**

- 题目：Multi-SWE-bench: A Multilingual Benchmark for Issue Resolving
- 作者/机构：Daoguang Zan、Zhirong Huang、Wei Liu、Hanwu Chen 等 19 位作者；ByteDance Seed
- 年份与发表：arXiv 2025-04-03（v1）；NeurIPS 2025 Datasets & Benchmarks
- 链接：<https://arxiv.org/abs/2504.02605> ｜ 仓库 <https://github.com/multi-swe-bench/multi-swe-bench>
- 版本差异：arXiv v1 摘要为 1,632 个实例、7 种语言（Java、TypeScript、JavaScript、Go、Rust、C、C++），从 2,456 个候选中由 68 名标注者筛出；NeurIPS 2025 正式版结论页写 2,132 个实例、8 种语言（增加 Python），并设 Multi-SWE-bench Mini 400 题（8 语言各 50 题）。

**② 要解决的问题**

issue-resolving 基准几乎全是 Python。各语言的构建工具、测试框架、依赖管理差别很大，跨语言能力不能用 Python 分数外推。

**③ 方法与基准设计**

- 多语言候选 issue 收集 → 可执行环境（Docker）→ 人工核验 + 难度标注。难度按人类修复所需时间分档：easy ≤15 分钟、medium 15 分钟–1 小时、hard ≥1 小时（原版 SWE-bench 按补丁长度分档，这里改成时间）。
- 评测三种方法：Agentless、SWE-agent、OpenHands；论文评了 12 个模型。
- 附带 Multi-SWE-RL 训练集：4,723 个实例、7 种语言、76 个仓库，环境全容器化。
- 公开完整数据生产流水线与教程，靠社区扩展。

**④ 核心指标与公式**

resolved rate；外加按难度、issue 描述长度、补丁长度、跨文件数量切片的分析。泄漏检验用知识截止日前后分桶对比。

**⑤ 主要结论与数字**

- 最优方法在 Multi-SWE-bench 上的 resolved 为 19.32%（SWE-bench-Live 论文引用的同一数字）。
- issue 描述超过 600 tokens 的题，resolved 比短于 200 tokens 的题低约 50%；补丁超过 1,000 tokens 的题 resolved 趋近 0；跨文件修改越多越低。
- Claude-3.5-Sonnet（知识截止 2024-04-01）在截止日前后没有显著差异，作者据此认为该基准的泄漏影响有限。

**⑥ 局限、争议或误用风险**

- 标注成本极高，作者自述这套高质量实例做了大约一年，因此样本量难以快速扩张。
- 各语言样本量不均衡；Mini 版只有 400 题，抽样方差大，不适合当主榜。
- 仍只测单次 patch，不测多轮交互与澄清；难度分档依赖标注者主观估时。
- 版本间规模不一致（1,632 / 7 语言 vs 2,132 / 8 语言），引用需指明来源版本。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 要评 Go 项目上的能力（Seelex 本体是 Go），得自建 Go 子集并公开构建脚本；Python 基准的结论不能外推。
2. 难度分层用人类耗时，比补丁行数更贴近工程直觉，也更容易让产品侧理解。
3. 泄漏检验可以简化成「知识截止日前后分桶对比」，成本低、能写进报告。

### 4. AgentBench

**① 出处**

- 题目：AgentBench: Evaluating LLMs as Agents
- 作者/机构：Xiao Liu、Hao Yu、Hanchen Zhang 等 22 位作者；清华大学等多机构（arXiv 正文标注 Tsinghua University 等）
- 年份与发表：arXiv 2023-08-07（v1），2025-10-04（v3）；ICLR 2024
- 链接：<https://arxiv.org/abs/2308.03688> ｜ 仓库 <https://github.com/THUDM/AgentBench>

**② 要解决的问题**

把 LLM 当 agent 用，需要「在交互环境里多轮决策」的评测。当时的工作多是单轮问答或单环境，给不出跨场景的整体判断。

**③ 方法与基准设计**

- 8 个环境，三类 grounding：Code（Operating System、Database、Knowledge Graph）、Game（Digital Card Game、Lateral Thinking Puzzles、House-Holding）、Web（Web Shopping、Web Browsing）；其中 5 个是首次构建。
- 每个环境有独立任务集与成功判据（如 OS 的确定性命令序列、数据库的 SQL 查询结果、网页购物的订单状态）。
- 推理统一 temperature=0（贪心解码）以利复现。

**④ 核心指标与公式**

各环境用 Success Rate（SR）。总体 OA 是加权平均，但权重不是题数比例：作者先把每个环境的平均分在全部参评模型上「缩放到均值为 1」，再按权重相乘后取平均。因此 OA 不是百分数，不能与单环境 SR 混读（论文 Table 3 中 gpt-4 的 OA 为 4.01，而其在 OS 环境上的 SR 是 42.4%）。

**⑤ 主要结论与数字**

- v3 正文测试了 29 个 API 与开源 LLM；v1 摘要写的是 25 个 LLM（已抓 v1 摘要页核对），引用时注意版本。
- gpt-4 在 8 个环境中的 6 个最好，House Holding 成功率 78%；商业模型与 ≤70B 开源模型差距明显。
- 失败主因：长程推理、决策、指令跟随能力弱；作者发现「代码训练」对不同 agent 任务的影响是矛盾的（ambivalent），并非普遍有利。

**⑥ 局限、争议或误用风险**

- 环境偏合成与游戏化，与真实软件工程距离远；没有轨迹级过程判分。
- SR 全或无；各环境最大步数与难度不同，跨环境直接比分数不成立。
- OA 的归一化权重由当期参评模型确定，换一批模型权重就变，历史 OA 不可平移。
- 2023 年的快照，商业 API 模型已多轮换代，污染与版本漂移都未纳入评估。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 内部评测用「多环境小矩阵」（每个 50–100 题、各自成功判据）比一个巨型基准更适合迭代，失败时也更容易归因。
2. 保留失败归类（长程规划 / 决策 / 指令跟随），它比总分更直接指向要改的组件。
3. 引用总体分时确认口径；单环境 SR 才是可比的原始量。

### 5. WebArena

**① 出处**

- 题目：WebArena: A Realistic Web Environment for Building Autonomous Agents
- 作者/机构：Shuyan Zhou、Frank F. Xu、Hao Zhu、Xuhui Zhou、Robert Lo 等；Carnegie Mellon University
- 年份与发表：arXiv 2023-07-25（v1），2024-04-16（v4）；ICLR 2024（OpenReview `oKn9c6ytLx`）
- 链接：<https://arxiv.org/abs/2307.13854> ｜ 站点 <https://webarena.dev/>

**② 要解决的问题**

网页 agent 要么跑在真实网站上（验证码、内容漂移、不可复现），要么待在玩具环境里（任务一两步就完）。需要一个可自托管、可复现、任务足够长、并且按「功能正确性」而非动作序列文本判定的环境。

**③ 方法与基准设计**

- 4 个自托管站点：电商（OneStopShop）、论坛（仿 Reddit）、协作开发（仿 GitLab）、内容管理（仿 CMS）；另有地图、计算器、草稿本三个工具，以及 Wikipedia 副本与用户手册作为知识库。
- 观测：URL、打开的标签页、当前页内容（原始 HTML、DOM、accessibility tree 等模式）；动作：按元素 ID 或坐标点击、输入、滚动。
- 任务：812 个实例、241 个模板（每模板平均 3.3 个实例），分信息检索、站点导航、内容/配置操作三类，全部用高层次自然语言描述意图。
- 判分：程序化 reward，检查终态或返回信息；信息检索类用 exact_match、must_include 或 LLM 模糊匹配。

**④ 核心指标与公式**

端到端 Success Rate（功能正确性）。

**⑤ 主要结论与数字**

最好的 GPT-4 基线 agent 14.41%，人类参考 78.24%。

**⑥ 局限、争议或误用风险**

- 站点内容是静态快照，与真实互联网的登录、反爬、动态内容差距大。
- reward 脚本本身可能出错；信息检索类用 LLM 判分，判分器误差会计入模型分。
- AI Agents That Matter（第 10 篇）用 WebArena 的案例说明基准存在可被捷径利用的结构，刷分不必然改善真实能力。
- 已被大量工作过拟合，原始分数的解释力有限。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 自托管 + 终态校验，是 Seelex 内部浏览器/桌面任务评测的可行模板：不联网、回归稳定。
2. 人类基线（78.24%）的作用是给自动分定量级，内部评测也应有这样一条锚。
3. 只要判分器里出现 LLM（信息类任务），就要人工抽样对齐并报告判分误差。

### 6. τ-bench

**① 出处**

- 题目：τ-bench: A Benchmark for Tool-Agent-User Interaction in Real-World Domains
- 作者/机构：Shunyu Yao、Noah Shinn、Pedram Razavi、Karthik Narasimhan；Sierra
- 年份与发表：arXiv 2024-06-17（v1）；ICLR 2025（OpenReview `roNSXZpUDN`）
- 链接：<https://arxiv.org/abs/2406.12045> ｜ 仓库 <https://github.com/sierra-research/tau-bench>

**② 要解决的问题**

既有基准不测两件事：与用户的多轮动态对话，以及遵守领域规则（policy）。在客服、订票这类落地场景里，这两件事是硬要求，也是失败的主要来源。

**③ 方法与基准设计**

- 两个域：τ-retail（500 用户、50 商品、1,000 订单；115 个任务；7 个写 API + 8 个非写 API）与 τ-airline（500 用户、300 航班、2,000 预订；50 个任务；6 写 + 7 非写 API）。
- 用户由 LLM 模拟，agent 拿到领域 API 与 policy 文本；只有数据库终态唯一确定的任务才算合格实例，这样判分可以脱离文本比对。
- 对话结束后，把数据库终态与人工标注的 goal state 比较来判分，由环境代码执行，不依赖 LLM 裁决。

**④ 核心指标与公式**

`pass^k = E_task[ C(c, k) / C(n, k) ]`：同一任务跑 n 次、其中 c 次成功时，任取 k 次全部成功的期望概率（超几何无偏估计）。
`pass@k = 1 − E_task[ C(n−c, k) / C(n, k) ]`。
默认主指标是 pass^1 = E[c/n]，即平均任务成功率。

**⑤ 主要结论与数字**

- gpt-4o 函数调用 agent 的 pass^1 约 61%（τ-retail）、约 35%（τ-airline），两域平均低于 50%。
- pass^8 在 τ-retail 降到约 25%：能力不是不够，而是不稳定。
- 失败集中在复杂规则推理与信息收集不全（作者手工检查了 τ-retail 的 36 条失败轨迹）。

**⑥ 局限、争议或误用风险**

- 用户模拟器本身就是 LLM，既带来随机性，也可能偏离真实用户；用户话语由模型生成，分布未必真实。
- 只有两个合成域，数据库与业务规则都比现实简化。
- pass^k 需要 n≥k 次试验，k 大时成本线性上涨，n 小时估计方差大；pass^k 与 pass@k 方向相反，经常被混写。
- 单控设定不完整：用户只能给信息、不能操作工具。作者后续用 τ²-bench 做双控扩展，等于承认了这一点。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 任何「可靠性」主张都要报 pass^k 或多次运行的分布；只报一次采样会把波动藏起来。
2. 判分看环境终态（文件、数据库、任务板状态），不看对话文本——这条可以直接搬到 Seelex 的工具调用评测。
3. policy 违反要单独计数：最终成功也可能中途越权，这在带权限系统的 agent 上尤其重要。

### 7. Agent-as-a-Judge

**① 出处**

- 题目：Agent-as-a-Judge: Evaluate Agents with Agents
- 作者/机构：Mingchen Zhuge、Changsheng Zhao、Dylan R. Ashley、Wenyi Wang、Dmitrii Khizbullin、Yunyang Xiong、Zechun Liu、Ernie Chang、Raghuraman Krishnamoorthi、Yuandong Tian、Yangyang Shi、Vikas Chandra、Jürgen Schmidhuber；Meta AI 与 KAUST
- 年份与发表：arXiv 2024-10-14（v1），2024-10-16（v2）；ICML 2025（PMLR 267: 80569–80611）
- 链接：<https://arxiv.org/abs/2410.10934> ｜ 代码 <https://github.com/metauto-ai/agent-as-a-judge>

**② 要解决的问题**

只看最终结果会丢掉 agent 的过程信息，说不清在哪一步、哪个需求上失败；让人逐条评过程又太贵。需要一个能读轨迹、能调工具、能给出中间反馈的判分器。

**③ 方法与基准设计**

- 框架由 8 个模块组成（graph、locate、read、ask、retrieve、planning、memory、search 等）。消融显示保留 graph/locate/read/ask/retrieve 组合最好，planning 与 memory 反而带来不稳定，作者归因于噪声敏感与误差累积。
- DevAI 基准：55 个真实 AI 开发任务，365 条分层需求（带依赖关系）、125 条偏好；三个被评系统为 MetaGPT、GPT-Pilot、OpenHands。
- 三方对照：Human-as-a-Judge（3 名评估者）、LLM-as-a-Judge（只看最终输出）、Agent-as-a-Judge（看过程并按需检索证据）。

**④ 核心指标与公式**

`Alignment Rate`：判分结论与人类多数意见的一致率。辅助指标：Requirements Met (I)（独立需求满足率）、Requirements Met (D)（含依赖的需求满足率）、Task Solve Rate。

**⑤ 主要结论与数字**

- Alignment：Agent-as-a-Judge 88.52% / 83.88% / 90.44%（三个系统），LLM-as-a-Judge 84.15% / 65.30% / 60.38%。
- 成本：30.58 美元、118.43 分钟；人评 3 人共 86.5 小时，按 15 美元时薪折算约 1,297.50 美元，即 2.29% 的成本、2.36% 的时间；LLM-as-a-Judge 10.99 分钟。
- 被评系统的需求满足率约 29%，55 个任务里完整解决的只有 1 个。
- 三名人类评估者之间分歧很大，作者据此认为单人评判不可靠。

**⑥ 局限、争议或误用风险**

- 55 个任务、单一代码生成域；判官仍以 GPT-4o 为底座，存在同族偏好与自我偏好风险。
- Alignment 是对「人类多数意见」的拟合，不是正确性证明；判官模块组合敏感，换模型或换 prompt 必须重测。
- 成本比 LLM-as-a-Judge 高一个量级（118 分钟 vs 11 分钟），且判官本身要占一个模型的配额。
- 作者定位为 proof-of-concept，没有给出跨域泛化的证据。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 用「需求清单 + 逐条判定」替代整体打分：既能算 Requirements Met，也能把失败定位到具体步骤。
2. 成本结构是「一次性人力标注 + 可扩展的 agent 判分」，适合 Seelex 这种任务多、判分标准相对稳定的内部评测。
3. agent judge 必须定期用人工抽样校准并公开 alignment rate，否则会自我循环、越判越偏。

### 8. JudgeBench

**① 出处**

- 题目：JudgeBench: A Benchmark for Evaluating LLM-based Judges
- 作者/机构：Sijun Tan、Siyuan Zhuang、Kyle Montgomery、William Y. Tang、Alejandro Cuadron、Chenguang Wang、Raluca Ada Popa、Ion Stoica；UC Berkeley
- 年份与发表：arXiv 2024-10-16（v1），2025-04-05（v2）；ICLR 2025
- 链接：<https://arxiv.org/abs/2410.12784> ｜ 数据与代码 <https://github.com/ScalerLab/JudgeBench>

**② 要解决的问题**

LLM-as-judge 被当成可扩展的人工替代品，但判官自身的可靠性少被检验。现有人类偏好对齐类基准，在「能客观判定对错」的难题上区分度不足。

**③ 方法与基准设计**

- 框架：把带标准答案与验证算法的难题（来自 MMLU-Pro、LiveBench 等）转成「一对回答」——一个正确、一个含细微错误；偏好标签来自客观正确性，而非众包人类投票。
- 规模：350 对，知识 154、推理 98、数学 56、代码 42。
- 评测：对位置偏置做顺序交换控制；比较的对象包括 prompt 判官、微调判官、多 agent 判官与 reward model。

**④ 核心指标与公式**

pairwise 准确率：判官选中客观正确回答的比例。随机水平为 50%。

**⑤ 主要结论与数字**

- GPT-4o 在默认 prompt 下约 50%，与随机猜测无异；换用 Arena-Hard 的 prompt 只从 50% 提到 56%。
- 微调判官、多 agent 判官、reward model 普遍偏低，Table 1 里最高的平均准确率也只有 57.43%。

**⑥ 局限、争议或误用风险**

- 只评 LLM 判官，不评 agent 判官，也不评轨迹判分；题目来自知识/数学/代码，与 SWE 轨迹判分不是同一分布。
- 干扰答案由 GPT-4o 生成，带生成器偏置（可能恰好是同类模型的盲区）。
- 350 对样本量小，置信区间宽；二选一格式无法反映「给分数、给理由」的质量。
- 换 prompt 即换分数，说明判官评测本身也依赖实现细节。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 任何自动化判分都要报判官自身的基准分或与人工的对齐率；只报「judge 说 pass」没有证据力。
2. 判分 prompt 与判官模型版本必须冻结（50% → 56% 只差一个 prompt），并写进结果元数据。
3. 校准判官时优先用能客观验证的样本，避免把人类偏好当唯一真值。

### 9. pass@k 无偏估计（Chen et al., Codex）

**① 出处**

- 题目：Evaluating Large Language Models Trained on Code
- 作者/机构：Mark Chen、Jerry Tworek、Heewoo Jun、Qiming Yuan 等；OpenAI
- 年份与发表：arXiv 2021-07-07（v1），2021-07-14（v2）；arXiv 预印本，未检索到会议/期刊版本，**会议收录情况未核实**
- 链接：<https://arxiv.org/abs/2107.03374>

**② 要解决的问题**

代码生成常用「跑 k 次有对就算过」的直觉估计。样本少时它有偏、方差大；需要一个在固定采样预算 n 下无偏估计 pass@k 的方法，同时用功能测试而非文本相似度判分。

**③ 方法与基准设计**

- HumanEval：164 道手写题，每题含函数签名、docstring、参考实现与单测，平均每题 7.7 个测试。
- 模型生成函数体，测试判定是否正确；另发布评估框架。
- 估计方法：同一题采 n 个样本，统计通过测试的个数 c，再用超几何分布估计 pass@k。

**④ 核心指标与公式**

`pass@k := E_Problems[ 1 − C(n−c, k) / C(n, k) ]`，文中取 n = 200、k ≤ 100。

数值稳定实现：`1 − Π_{i=n−c+1}^{n} (1 − k/i)`，当 n − c < k 时直接返回 1。

要点：一个题只采一组 n 个样本，c 在这组样本里统计；不同 k 用同一个 c 计算。若每个 k 用不同的 n、不同的采样，或先按 k 选样本再算，估计就不再无偏。

**⑤ 主要结论与数字**

- Codex 在 HumanEval 上 pass@1 28.8%，GPT-3 为 0%、GPT-J 为 11.4%。
- 重复采样有效：每题 100 个样本时解决率 70.2%。

**⑥ 局限、争议或误用风险**

- pass@k 是「至少一次成功」，k 越大越接近 1，与部署时的单次可靠性无关；把它当能力上限来宣传是误读。
- 成本随 k 上升，100 次采样不是免费的；agent 任务的 n 条独立轨迹成本更高（多轮、多工具调用）。
- 判分依赖单元测试：测试有 flakiness、覆盖不足与「过测试不等于对」的问题。
- 常见误用：拿 best-of-N 的结果去对比别人 single-shot 的结果；只报 pass@1 或只报 pass@100 来选模型；把 pass@k 与 τ-bench 的 pass^k 混写（两者方向相反）。
- 论文默认假设采样独立同分布；agent 的环境有状态，多次尝试并不独立。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. 结果里必须写清 n、k、temperature 与采样策略；n ≥ k 是硬条件。
2. 研发期看 pass@k（发现能力），部署看 pass^1 / pass^k（可靠性），两套口径分开报。
3. 用 best-of-N 对比单次结果时，同时给出成本倍数，否则结论不成立。

### 10. AI Agents That Matter

**① 出处**

- 题目：AI Agents That Matter
- 作者/机构：Sayash Kapoor、Benedikt Stroebl、Zachary S. Siegel、Nitya Nadgir、Arvind Narayanan；Princeton University
- 年份与发表：arXiv 2024-07-01（v1）；TMLR 2025（OpenReview `Zy4uFzMviZ`）
- 链接：<https://arxiv.org/abs/2407.01502>

**② 要解决的问题**

agent 评测只盯准确率，带来四个后果：成本失控（涨分靠堆调用）、结论归因错误（以为是架构复杂度的功劳）、holdout 缺失导致捷径过拟合、复现性差；另外模型开发者的评测需求与下游选型需求被混为一谈。

**③ 方法与基准设计**

这是一篇方法学论文，不提出新基准，而是给出评测报告规范与两个案例：

- 以 accuracy–cost 的 Pareto 曲线作为基本报告形式，把「同精度更低成本」当成可优化目标。
- 案例一（HotPotQA）：改写 DSPy 的编译流程做联合优化，在保持精度的前提下选更省的 prompt 与少样本。
- 案例二（WebArena）：展示 agent 可利用基准特征走捷径；案例三（NovelQA）说明模型能力评测与下游选型不是同一件事。
- 建议用 held-out 任务、标准化复现清单来约束过拟合。

**④ 核心指标与公式**

不改公式，改报告口径：accuracy 与 cost 同时报（Pareto 前沿）；多次采样（pass@k 式）要把采样成本计入；建议额外报告「每成功任务成本」= 总成本 / 成功任务数（本文提出的记账方式，非论文原式）。

**⑤ 主要结论与数字**

- 联合优化后，GPT-3.5 的变量成本降 53% 而精度相当；Llama-3-70B 降 41%。
- 在 HotPotQA 上约 1,350 个任务之后，联合优化模型的总成本（含一次性固定成本）低于默认 DSPy 实现。
- 论文还指出：只看准确率会让 SOTA agent 变得不必要地复杂且昂贵，社区对涨分来源的判断因此出错。

**⑥ 局限、争议或误用风险**

- 立场/方法学论文，实验规模有限（HotPotQA 为主，WebArena 为案例分析）。
- Pareto 比较依赖统一计价（API 价目、缓存命中、硬件折旧），跨团队口径难对齐；论文的成本口径不含人工标注与评测环境构建。
- 未提供可落地的排行榜机制；对「怎么选 holdout」只给了原则。
- 它批评 pass@k 类做法，但不否定 pass@k 的无偏性，两者不冲突：问题在报告方式，不在估计式。

**⑦ 对 Seelex / 软件工程 Agent 评测的启示**

1. Seelex 的评测输出应是三元组（成功率、单位任务成本、尝试次数），外加墙钟时间与 token。
2. 调 prompt 的集合与报分的集合必须分离（holdout），否则数字不可信。
3. session trace 里已有 token、耗时、工具调用与重试计数，可直接聚合成成本与效率指标，不必另建埋点。

### 延伸 7 篇（trace health / 安全 / 污染 / 长程成本）

下表 7 篇不按统一模板展开，只给可核验的关键事实与用途，补足核心 10 篇没有直接覆盖的维度。

| 论文（年份 / 发表） | 链接 | 评测对象 | 关键数字与事实 | 在本导读中的作用 |
|---|---|---|---|---|
| SWE-agent: Agent-Computer Interfaces Enable Automated Software Engineering（2024，NeurIPS 2024） | <https://arxiv.org/abs/2405.15793> | 软件工程 agent 的接口设计 | SWE-bench pass@1 12.5%、HumanEvalFix 87.7%；ACI 设计直接影响成功率和行为 | 说明脚手架与工具接口是分数的一部分；轨迹是「被测对象」，不只是日志 |
| Why Do Multi-Agent LLM Systems Fail?（MAST，2025，NeurIPS 2025 D&B） | <https://arxiv.org/abs/2503.13657> | 多 agent 系统的失效模式 | 1,600+ 条标注轨迹、7 个 MAS 框架、8 个基准；用 150 条轨迹人工建分类法，得 14 种失效模式 / 3 类（系统设计、agent 间失配、任务验证），标注者一致性 κ=0.88；另训练 LLM 判官做规模化标注 | trace health 的失效分类学：可直接借来做轨迹质量分类标签 |
| The SWE-Bench Illusion: When State-of-the-Art LLMs Remember Instead of Reason（2026，ICSE-SEIP 2026，DOI 10.1145/3786583.3786882） | <https://arxiv.org/abs/2506.12286> | SWE-bench Verified 的污染程度 | 只看 issue 描述猜 bug 文件路径：SWE-bench 上最高 76%，非 SWE-bench 仓库 53%；函数复现的 5-gram 逐字匹配最高 35%（SWE-bench Verified / Full）vs 18%（其他基准） | 污染的量化证据：分数里有记忆成分，需新鲜基准 |
| AgentDojo: A Dynamic Environment to Evaluate Prompt Injection Attacks and Defenses for LLM Agents（2024，NeurIPS 2024 D&B） | <https://arxiv.org/abs/2406.13352> | 工具返回不可信数据时的安全 | 97 个任务、629 个安全测试用例；现有注入攻击能破坏部分安全属性但非全部；模型即使无攻击也会在不少任务上失败 | 安全维度：效用与安全要同时报，且要用自适应攻击而不是固定攻击集 |
| TheAgentCompany: Benchmarking LLM Agents on Consequential Real World Tasks（2024，预印本 arXiv v3 2025-09-10） | <https://arxiv.org/abs/2412.14161> | 模拟数字员工的长程工作 | 自建小软件公司环境（内部网站、代码、程序执行、与同事沟通）；最强 agent 自主完成 30% 任务 | 长程、跨工具任务的成本与成功率量级 |
| SWE-rebench: An Automated Pipeline for Task Collection and Decontaminated Evaluation of Software Engineering Agents（2025，NeurIPS 2025） | <https://arxiv.org/abs/2505.20411> | 去污染评测流水线 | 21,000+ 交互式 Python SWE 任务；用持续抽取的新任务构建去污染基准，对比显示部分模型在 SWE-bench Verified 的分数可能被污染抬高 | 去污染的工程化做法，可与 SWE-bench-Live 互为对照 |
| τ²-bench: Evaluating Conversational Agents in a Dual-Control Environment（2025，会议收录未核实） | <https://arxiv.org/abs/2506.07982> | 双控对话 agent | 新增 Telecom 双控域（agent 与用户都要用工具改共享状态）；从单控切到双控时性能显著下降 | τ-bench 的可靠性与「引导用户」能力扩展 |

---

## ③ 横向对比表

| 论文 | 年份 / 发表 | 评测对象 | 任务域 | 核心指标 | 数据规模 | 可复现性 |
|---|---|---|---|---|---|---|
| SWE-bench | 2024 / ICLR 2024 | 模型或 agent 的仓库级修复 | Python 仓库的 issue 修复 | % Resolved（FAIL_TO_PASS 全过） | 2,294 实例 / 12 仓库；Lite 300 | 中：代码、数据、排行榜公开，Docker 镜像重、测试有抖动 |
| SWE-bench Verified | 2024 / OpenAI 技术报告（博客） | 同上，人工核验子集 | 同上 | % Resolved | 500 实例（自 1,699 抽样） | 中：数据集与标注公开；harness 版本影响分数 |
| SWE-bench Live | 2025 / NeurIPS 2025 D&B | agent 框架 + 模型 | 新 issue（2024 年起），多仓库 | resolved rate、Apply%、Loc. Success% | 1,319 / 93 仓库（v2）；1,890 / 223（会议版） | 较好：全自动构建 + 每任务 Docker；但数据集持续更新，只有冻结分片可复现 |
| Multi-SWE-bench | 2025 / NeurIPS 2025 D&B | 跨语言 issue 修复 | Java、TS、JS、Go、Rust、C、C++（会议版加 Python） | resolved rate + 难度 / 长度切片 | 1,632 / 7 语言（v1）；2,132 / 8 语言（会议版）；Mini 400 | 中：流水线公开、环境容器化，多语言镜像构建成本高 |
| AgentBench | 2024 / ICLR 2024 | LLM 作为 agent 的通用能力 | OS、DB、知识图谱、卡牌、谜题、家务、网购、浏览 | 各环境 SR；总体 OA（归一化加权，非百分数） | 8 环境；v3 评 29 个 LLM | 中：评测包公开、temperature=0；依赖商业 API，版本漂移 |
| WebArena | 2024 / ICLR 2024 | 网页 agent | 电商、论坛、GitLab、CMS + 工具与知识库 | 端到端 Success Rate（功能正确性） | 812 任务 / 241 模板 / 4 站点 | 较好：自托管 Docker、离线可跑；站点与任务静态，reward 脚本可能出错 |
| τ-bench | 2025 / ICLR 2025 | 工具调用 + 用户对话 agent | 零售客服、航空订票 | pass^k、pass@k、pass^1 | 165 任务（115 + 50），2 个域 | 中：代码数据公开；用户模拟器是 LLM，方差大、复现难完全一致 |
| Agent-as-a-Judge | 2025 / ICML 2025 | agent 判官（评代码生成 agent 的过程） | DevAI：AI 应用开发任务 | Alignment Rate、Requirements Met、Task Solve Rate | 55 任务 / 365 需求 / 125 偏好 / 3 个被评系统 | 中：数据与实现公开；判官依赖 GPT-4o，成本 118 分钟 / 全量 |
| JudgeBench | 2025 / ICLR 2025 | LLM 判官 | 知识、推理、数学、代码的对错二选一 | pairwise 准确率（随机 50%） | 350 对（154 / 98 / 56 / 42） | 较好：数据代码公开、单次判分便宜；干扰项由 GPT-4o 生成 |
| pass@k（Codex） | 2021 / arXiv 预印本 | 代码生成模型 | HumanEval 函数级生成 | pass@k 无偏估计（n=200，k≤100） | 164 题，平均 7.7 测试 / 题 | 好：题集与评估脚本公开、判分是单测；不覆盖多轮 agent |
| AI Agents That Matter | 2025 / TMLR 2025 | 评测方法学（agent 评测实践） | HotPotQA、WebArena、NovelQA 案例 | accuracy–cost Pareto；成本降幅 | 非新基准；HotPotQA 实验 + 2 个案例分析 | 中：代码公开、实验规模小；成本口径依赖计价假设 |

读表提示：可复现性一栏是本文按「是否公开数据/代码 + 是否依赖外部服务 + 是否有版本漂移」三个因素给的相对判断，不是论文自评。

---

## ④ 对 Agent 评测方法的启示

### 4.1 报告口径：分数、成本、尝试次数与版本

一个可用的评测结论至少是四元组：`(基准名 + 版本/快照日期, 分数, 单位任务成本, 采样预算 n / 尝试次数 k)`。缺任何一项，读者都无法判断分数可比性。核心 10 篇里，SWE-bench Live 的版本漂移（1,319 → 1,890）、Multi-SWE-bench 的语言数变化（7 → 8）、AgentBench 的 OA 归一化规则，都是口径问题而不是能力问题。

### 4.2 判分器要先通过自己的基准

- 只要判分里有模型，就报两件事：判官在 JudgeBench 一类客观题上的分（或与人工的对齐率），以及判分 prompt 与模型版本。
- Agent-as-a-Judge 的 88.52%–90.44% 对齐率是「在这一套 DevAI 需求上、对这三个系统」的结果，不是判官通用可靠性的证明。
- 判官要周期性人工抽样校准；判官换版本等于换尺子，历史分数要重跑。

### 4.3 轨迹质量（trace health）的最小指标集

「trace health」没有公认的单一论文定义，但把核心 10 篇与延伸 7 篇的可验证元素拼起来，可以得到一套可落地的指标。下表区分了「论文依据」与「本文建议」：

| 指标 | 定义 | 依据 | 用途 |
|---|---|---|---|
| 终态通过率 | 任务结束时环境状态满足目标（测试通过 / 数据库或文件终态一致） | SWE-bench、τ-bench、WebArena | 结果层，唯一不能省的指标 |
| pass^k | 同一任务 n 次独立试验中任取 k 次全成功的期望 | τ-bench | 衡量稳定性，替代「跑一次看看」 |
| 需求级满足率 | 逐条需求（含依赖）是否满足，可分出 (I) 独立 / (D) 含依赖 | Agent-as-a-Judge（DevAI） | 部分成功、定位到需求 |
| 失效模式分布 | 14 种失效模式 / 3 大类（系统设计、agent 间失配、任务验证） | MAST | 归类失败，指导改设计而非调参 |
| 定位 / 应用 / 通过三段 | 是否定位到正确文件、补丁能否应用、测试是否通过 | SWE-bench Live（Loc. Success% / Apply% / Resolved%） | 区分「搜不到」与「改不对」 |
| 循环与重试 | 同一 (工具, 参数) 重复次数、重试率 | 本文建议（观测口径，无直接论文数字） | 抓死循环与无效重试，直接对应成本 |
| 无效工具调用率 | 参数错误、工具不存在、越权调用占比 | 本文建议 | 抓工具接口与 schema 问题 |
| policy 违反次数 | 违反领域规则或权限边界的步骤数 | τ-bench 的规则遵循设定 | 成功但违规的情形必须单独计数 |
| 成本斜率 | 每步 token、总 token、墙钟、工具调用数、美元成本 | AI Agents That Matter（成本维度） | 成本与准确率一起报 |
| 攻击成功率 / 效用 | 注入攻击下安全属性被破坏的比例，与无攻击时的任务成功率 | AgentDojo | 安全维度，须用自适应攻击 |

使用建议：前三项（终态、pass^k、需求级）作为对外报分；中间四项（定位/应用/通过、失效模式、循环重试、无效调用）作为诊断面板；最后三项作为成本与安全约束。这十项的原始数据都存在于会话轨迹里，聚合成本低。

### 4.4 污染与新鲜度

- 公开仓库的任务一定会进训练语料；SWE-Bench Illusion 的 76% vs 53% 是目前最直观的量化。
- 可行对策有四条：用 2024 年之后的 issue（SWE-bench Live）、持续抽取新任务的流水线（SWE-rebench，21,000+ 任务）、知识截止日前后分桶对比（Multi-SWE-bench 的做法）、以及自建私有任务（内部 issue 天然无污染）。
- 冻结分片与滚动分片要分开：冻结的用于纵向比较，滚动的用于防过拟合。

### 4.5 成本与可靠性

- 成本口径建议写成「每成功任务成本」= 总成本 / 成功任务数，并附 token 与墙钟；单看单次调用成本会低估多轮 agent。
- AI Agents That Matter 的 53% / 41% 说明：同一精度下成本有大幅优化空间，报分时不报成本会鼓励堆调用。
- 可靠性用 pass^k；注意 k 次试验的成本是 k 倍，n 次采样又是 n 倍——评测预算本身需要单独核算。

### 4.6 对 Seelex 评测体系的五条落地建议

1. **分三层评测**：能力评测（外部基准，报分可对外比）、回归评测（内部冻结分片，防退化）、验收评测（单任务 goal 收口时的判据）。三层的样本、成本与频率分开管理。
2. **判分尽量用可执行判据**：文件状态、测试结果、任务板与 goal 状态，而不是模型自述。Seelex 的 goal 看板与 session 记录已经是现成的终态来源。
3. **轨迹指标从现有记录聚合**：session 里已有工具调用、重试、token、耗时，可直接算 4.3 表中的后几项，不需要新埋点；这也是「trace health」最省成本的落点。
4. **判官与口径版本化**：判官模型、prompt、评分 rubric 与基准快照一起写入结果元数据；判官升级后对历史样本重跑一次，给出偏移量。
5. **对外披露格式固定**：基准 + 版本、分数、pass^1 与 pass^k、成本、n 与 k、harness 版本、判官对齐率。缺项就标明未测，不要用估计值填空。

### 4.7 常见误用清单

| 误用 | 后果 | 正确做法 |
|---|---|---|
| 用 SWE-bench 原版与 Verified 的分数直接比较 | 把基准修订当成能力提升 | 同版本对比，或注明不可比 |
| 只报 pass@1 就声称「可靠」 | 掩盖波动（τ-bench：61% → 25%） | 补 pass^k 或多次运行分布 |
| 拿 pass@k 的高 k 值宣传模型 | 与部署无关，成本被藏起来 | 报 pass@1 / pass^k，并写 n、k |
| 把 pass^k 与 pass@k 混写 | 结论方向相反 | 明确「全成功」还是「至少一次」 |
| 判分只看 LLM judge 的结论 | 判官自身只有 50%–57% 的水平 | 报判官校准结果，或用可执行判据 |
| 用调 prompt 的同一批题报分 | 过拟合 | 留 holdout |
| 只报准确率不报成本 | 鼓励堆调用 | 报每成功任务成本与 Pareto |
| 引用二手转述的规模数字 | 版本混淆（4 处已见） | 回到 arXiv abstract 或会议版核对 |

---

## ⑤ 参考文献

**核心 10 篇（按正文序号）**

1. Jimenez, C. E., Yang, J., Wettig, A., Yao, S., Pei, K., Press, O., & Narasimhan, K. (2024). *SWE-bench: Can Language Models Resolve Real-World GitHub Issues?* ICLR 2024. <https://arxiv.org/abs/2310.06770> ｜ <https://openreview.net/forum?id=VTF8yNQM66>
2. OpenAI (2024-08-13). *Introducing SWE-bench Verified.* <https://openai.com/index/introducing-swe-bench-verified/>
3. Zhang, L., He, S., Zhang, C., et al. (2025). *SWE-bench Goes Live!* NeurIPS 2025 Datasets & Benchmarks. <https://arxiv.org/abs/2505.23419> ｜ <https://openreview.net/forum?id=OGWkr7gXka>
4. Zan, D., Huang, Z., Liu, W., et al. (2025). *Multi-SWE-bench: A Multilingual Benchmark for Issue Resolving.* NeurIPS 2025 Datasets & Benchmarks. <https://arxiv.org/abs/2504.02605>
5. Liu, X., Yu, H., Zhang, H., et al. (2024). *AgentBench: Evaluating LLMs as Agents.* ICLR 2024. <https://arxiv.org/abs/2308.03688>
6. Zhou, S., Xu, F. F., Zhu, H., et al. (2024). *WebArena: A Realistic Web Environment for Building Autonomous Agents.* ICLR 2024. <https://arxiv.org/abs/2307.13854> ｜ <https://openreview.net/forum?id=oKn9c6ytLx>
7. Yao, S., Shinn, N., Razavi, P., & Narasimhan, K. (2025). *τ-bench: A Benchmark for Tool-Agent-User Interaction in Real-World Domains.* ICLR 2025. <https://arxiv.org/abs/2406.12045> ｜ <https://openreview.net/forum?id=roNSXZpUDN>
8. Zhuge, M., Zhao, C., Ashley, D. R., et al. (2025). *Agent-as-a-Judge: Evaluate Agents with Agents.* ICML 2025, PMLR 267: 80569–80611. <https://arxiv.org/abs/2410.10934> ｜ <https://proceedings.mlr.press/v267/zhuge25a.html>
9. Tan, S., Zhuang, S., Montgomery, K., et al. (2025). *JudgeBench: A Benchmark for Evaluating LLM-based Judges.* ICLR 2025. <https://arxiv.org/abs/2410.12784> ｜ <https://github.com/ScalerLab/JudgeBench>
10. Chen, M., Tworek, J., Jun, H., et al. (2021). *Evaluating Large Language Models Trained on Code.* arXiv:2107.03374. <https://arxiv.org/abs/2107.03374>
11. Kapoor, S., Stroebl, B., Siegel, Z. S., Nadgir, N., & Narayanan, A. (2025). *AI Agents That Matter.* TMLR 2025. <https://arxiv.org/abs/2407.01502> ｜ <https://openreview.net/forum?id=Zy4uFzMviZ>

**延伸 7 篇**

12. Yang, J., Jimenez, C. E., Wettig, A., Lieret, K., Yao, S., Narasimhan, K., & Press, O. (2024). *SWE-agent: Agent-Computer Interfaces Enable Automated Software Engineering.* NeurIPS 2024. <https://arxiv.org/abs/2405.15793>
13. Cemri, M., Pan, M. Z., Yang, S., et al. (2025). *Why Do Multi-Agent LLM Systems Fail?* NeurIPS 2025 Datasets & Benchmarks. <https://arxiv.org/abs/2503.13657>
14. Liang, S., Garg, S., & Zilouchian Moghaddam, R. (2026). *The SWE-Bench Illusion: When State-of-the-Art LLMs Remember Instead of Reason.* ICSE-SEIP 2026. <https://arxiv.org/abs/2506.12286> ｜ <https://doi.org/10.1145/3786583.3786882>
15. Debenedetti, E., Zhang, J., Balunović, M., Beurer-Kellner, L., Fischer, M., & Tramèr, F. (2024). *AgentDojo: A Dynamic Environment to Evaluate Prompt Injection Attacks and Defenses for LLM Agents.* NeurIPS 2024 Datasets & Benchmarks. <https://arxiv.org/abs/2406.13352>
16. Xu, F. F., Song, Y., Li, B., et al. (2024). *TheAgentCompany: Benchmarking LLM Agents on Consequential Real World Tasks.* arXiv:2412.14161（预印本）. <https://arxiv.org/abs/2412.14161>
17. Badertdinov, I., Golubev, A., Nekrashevich, M., et al. (2025). *SWE-rebench: An Automated Pipeline for Task Collection and Decontaminated Evaluation of Software Engineering Agents.* NeurIPS 2025. <https://arxiv.org/abs/2505.20411>
18. Barres, V., Dong, H., Ray, S., Si, X., & Narasimhan, K. (2025). *τ²-bench: Evaluating Conversational Agents in a Dual-Control Environment.* arXiv:2506.07982（会议收录未核实）. <https://arxiv.org/abs/2506.07982>

**工程参考（非论文）**

19. OpenTelemetry. *Semantic Conventions for GenAI.* <https://opentelemetry.io/docs/specs/semconv/gen-ai/> —— 用于把 4.3 节的轨迹指标落到 span 字段（`gen_ai.tool.name`、`gen_ai.usage.input_tokens` 等）上；该页可访问，本导读未逐条摘录其字段定义。
