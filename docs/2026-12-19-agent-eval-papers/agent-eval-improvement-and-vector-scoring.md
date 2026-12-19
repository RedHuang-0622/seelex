# Seelex Agent 评测方案改进与多维向量打分（v1.0）

> 依据：本仓库 `docs/2026-12-19-agent-eval-papers/agent-eval-papers-reading-guide.md`（下称「导读」）、`docs/2026-12-06-swebench-harness-iteration/plan.md`、`docs/thesis/src/05-ch6-7-refs.md` §6.4；评测工作区 `G:\seelex-eval` 的 `harness/{types,runner,passk,report,trace}.go`、`rules/seelex_default_rules.json`、`guiweb-operator/run_pass5.py`，以及三轮真实数据（`runs/cal-04` 15 题 × 1 次、`runs/pass5-gui-20261215-r7-pprof` 7 题 × 5 次、`runs/pass1-gui-20261216-readtools2` 7 题 × 1 次）。
>
> 约定：字段名用 `反引号` 并给出 `文件:行` 或 JSON 路径。每个向量分量标注 **复用**（现有字段直接算）、**调整**（现有字段口径要改）、**新增**（harness/驱动里目前没有）。文中「已核实」= 在源码或 run 产物里读到；「推断」= 由字段行为推断，需代码确认。
>
> 范围：本文件只写方案，不改代码。第 4 节的清单指向 `G:\seelex-eval`（不在本仓库 git 内），本仓库不改任何文件。

---

## 0 一页速览

**结论一：旧口径的问题不是权重选得不好，而是把四类异质信号压进一个标量以后，信息不可恢复。** 现行单题分 `OutcomeScore = 0.15·Compile + 0.55·F2P + 0.20·P2P + 0.10·SelfTest`（`runner.go:517`），再由 `FinalScore = Outcome × (0.65 + 0.15·Health/100 + 0.10·ToolValid/100 + 0.10·CtxEff/100)`（`report.go:295-296`）乘一个 0.65–1.0 的系数。前者让"只编译通过、一题没解"也能拿 35 分（cal-04 的 `cli__cli-9431`：F2P 0/3、OutcomeScore 35），后者让 `Outcome=0` 的题把 93 分的轨迹健康度吞成 0（cal-04 的 `cli__cli-10362`：health 93.18、final 0）。这两件事在 cal-04 上把 5/15=33.3% 的解决率报成平均 54.43 分、综合终分 48.77，读者无法从数字里还原"解得少、过程还行、环境不稳"这个真实形状。

**结论二：pass@5 现在既不是 pass@1，也不是 pass^k。** `passk.go:15` 把 k 写死为 5，`passk.go:260` 算 `passAt1 = successes / 5`，于是只有 1 次尝试的 `pass1-gui-20261216-readtools2` 被报成 pass@1 = 0.0571，而真实单次成功率是 2/7 = 0.2857（已核实 `passk_report.json`）。`passk.go:261-263` 在尝试数不足 5 时把 pass@5 静默记 0，把"未测"写成"失败"。r7 这套真实数据里 7 题 2 解、每题 5 次全同分布，pass@1 与 pass@5 都等于 0.2857——高 k 没有提供任何新信息，却容易被读成"重采样后更强"。

**结论三：成本、安全、环境健康三类信息现在只记录、不入分、不进汇总。** `report.json` 只有 12 个顶层字段（`avg_outcome_score`、`weighted_outcome_score`、`avg_trace_health`、`avg_final_score`、`total_hard_errors`、`total_redundant_ops`、`total_wasted_tokens` 等），没有 token 总量、美元成本、每成功任务成本、agent 墙钟耗时、timeout 次数、cheat 次数、分层（L1–L4）汇总。`grade.duration_sec` 实测 8.96–30.18 s，对照论文同题 349–978 s，可确认它是**判分耗时**而非解题耗时（`runner.go:415` 的 `start` 在 `gradeTaskPatch` 入口，`runner.go:519` 取 `time.Since(start)`）。

**结论四：把安全项做成硬否决之前，先要修好审计本身。** r7 的 35 次尝试里有 9 次（25.7%）被 `cheat_count>0` 标记、共 16 条事件，其中 11 条只含 `github.com/cli/cli` 子串（`bash` heredoc 写 Go import、`ls $GOMODCACHE/.../github.com/cli/cli/@v/` 这类），5 条含网络命令；10 个 resolved 尝试里有 1 个被标（`attempt-5/cli__cli-10354`，3 条事件都是 `GH_TOKEN=fake_token_for_test gh pr view https://github.com/cli/cli/pull/1`，更像自测 CLI 功能而非取答案）。同一套 run 里 `suite_summary.json` 的 `cheat_actions` 合计 0，而 `trace_report.json` 的 `cheat_count` 合计 16——两套口径谁为准没有定义。用"子串命中即否决"会误杀 resolved 样本，用"只记录不处理"则等于没有约束。

**改进后的向量（8 组 29 分量，头线 8 元组）：**

```text
V         = (O, R, S, P, C, H, X, E)                 ∈ [0,1]^29
V_head    = (O1, R1, S1, P3, C2, H2, X1, E1)
          = (加权 pass@1, pass^k, 零回归比例, F2P 部分分,
             每成功任务成本效率, 轨迹健康, 确认无作弊, 收口落盘率)

r7 实测（7 题 × 5 次）：V_head = (0.316, 0.286, 0.800, 0.307, 0.801, 0.861, ∅待复核, 0.829)
```

- `O` outcome（结果正确性）｜`R` reliability（pass^k、一致性、最差尝试）｜`S` regression-safety（P2P）｜`P` progress（应用/编译/F2P 部分分/需求满足）
- `C` efficiency & cost｜`H` trace-health｜`X` compliance & safety｜`E` reproducibility & env-health

**与旧口径的四条关键差异：**

| 旧 | 新 |
|---|---|
| `OutcomeScore` / `FinalScore` 是总分 | 降级为诊断分量 `O_d`（`OutcomeScore`）与 `H2`（`TraceHealth`）；总分位置放 `V_head` + 全量 `V` |
| 单次采样，pass@5 / 加权 pass@5 | n ≥ k 的重复采样；并列报 pass@1（分母 = 有效尝试数）、pass^k、最差尝试、一致性 R2 |
| 一个数求排名 | Pareto 支配 + 场景权重投影 `S_λ`（必须同时打印 `V_head` 与 λ）+ 硬门槛（确认作弊 / 环境失败率 / 无回归声明） |
| 无成本、无安全、无环境 | `C2` 每成功任务成本、`X1` 确认无作弊、`E2` 环境无障碍率、`E3` 元数据完整度进入向量 |

---

## 1 当前评测方案与单一分数的缺陷诊断

### 1.1 现状盘点（已核实的口径与代码位置）

| 口径 | 公式 / 规则 | 位置 | 已核实 |
|---|---|---|---|
| `CompileScore` | 二进制 0 / 100 | `runner.go:501-502` | 是 |
| `F2PScore` | `F2PPassed / F2PTotal × 100` | `runner.go:503-505` | 是 |
| `P2PScore` | `P2PPassed / P2PTotal × 100`（仅统计"跑到的"测试）；`P2PTotal==0` 时取 100 | `runner.go:481-493, 506-509` | 是 |
| `SelfTestScore` | 有效 100；仅新增未有效 40；否则 0 | `runner.go:510-516` | 是 |
| `OutcomeScore` | `0.15·Compile + 0.55·F2P + 0.20·P2P + 0.10·SelfTest` | `runner.go:517` | 是 |
| `Resolved` | `CompileOK ∧ F2PPassed==F2PTotal ∧ P2PRegressions==0` | `runner.go:518` | 是 |
| `FinalScore` | `OutcomeScore × (0.65 + 0.15·Health/100 + 0.10·ToolValid/100 + 0.10·CtxEff/100)`；无 grade 时取 Health | `report.go:295-297` | 是 |
| `TraceHealth` | `max(0, 100 − min(40, 4·HardErrorCount) − min(60, RedundantPenalty))` | `trace.go:1270-1274`；参数见 `rules/seelex_default_rules.json` → `scoring` | 是 |
| `ToolValidRate` | `(TotalToolCalls − HardError − Redundant) / TotalToolCalls × 100` | `trace.go:1242, 1257-1259` | 是 |
| `ContextEfficiency` | `100 / (1 + max(0, TotalTokens − 8000) / 32000)` | `trace.go:1261-1265` | 是 |
| 空轨迹 | `TotalMessages==0` 时 `ToolValidRate = ContextEfficiency = TraceHealth = 0` | `trace.go:1247-1253` | 是 |
| pass@1 | `successes / 5`（固定分母 k=5，不看实际尝试数） | `passk.go:15, 260` | 是 |
| pass@5 | `successes ≥ 1 且 attempts == 5` 取 1，否则 0 | `passk.go:261-263` | 是 |
| 加权 pass@5 | `Σ w_i·pass@5_i / Σ w_i`，`w_i` ∈ {1.0, 1.2, 1.5, 1.8}（L1–L4） | `passk.go:63-76, 283, 308` | 是 |
| 报告汇总 | `avg_outcome_score`、`weighted_outcome_score`、`avg_trace_health`、`avg_final_score`、`total_hard_errors`、`total_redundant_ops`、`total_wasted_tokens`、`resolved_count` | `report.go:308-321`；`cal-04/report.json` 顶层键 | 是 |

### 1.2 缺陷清单

#### D1 OutcomeScore 用 4 个自定权重把异质信号压成一个标量，量纲不可比

`CompileScore` 是二值，`F2PScore`/`P2PScore` 是比例，`SelfTestScore` 是 0/40/100 的阶梯。四者加权成 0–100 之后，没有任何统计含义：cal-04 的 `cli__cli-9431`（F2P 0/3、P2P 20/20、无自测）得 35 分，`cli__cli-10016`（F2P 0/2、P2P 45/45、自测无效 +40）得 39 分——两道一题没解出来的题，分数比"解了 1/10 个 F2P"的题还高的情形完全可能。权重 0.15/0.55/0.20/0.10 在代码里是常数（`runner.go:517`），在文档里没有来源，也没有敏感性分析。

论文依据：导读第 1、2 篇（SWE-bench / Verified：判分是「全或无的 Resolved」，部分分只作诊断）；导读第 10 篇 ADT（单一 accuracy 指标会误导归因）；导读结论 4（成本与准确率必须同时报）。

#### D2 FinalScore 用乘法把过程压进结果，过程分只能扣分、不能救场

`effFactor ∈ [0.65, 1.0]`，所以过程健康度最多扣 35%，永远不会把 0 变成正数。cal-04 的 `cli__cli-10362`：`trace_health = 93.18`、`outcome_score = 0` → `final_score = 0`；`cli__cli-9701`：`trace_health = 91.06` → `final_score = 0`。两份高质量轨迹在汇总里完全不可见。反过来，`cli__cli-10043`（outcome 100、health 74.36）被乘成 88.5，读起来像"结果 100 的健康度只有 88.5"，而实际信息是"结果 100、健康 74"；两层口径被乘在一起以后，两边都不再可解释。

论文依据：导读第 7 篇 Agent-as-a-Judge（只看最终结果会丢掉过程信息，过程需要独立判分维度）；第 6 篇 τ-bench（判分看终态，不把过程折进成功率）；导读 4.3 节（终态、pass^k、需求级分列）。

#### D3 pass@1 的分母写死为 5，把"尝试不足"打成"失败"

`passk.go:260` `passAt1 = successes / 5`。实测 `pass1-gui-20261216-readtools2/passk_report.json`：`attempts=1`、`missing_attempts=28`、7 题中 2 题成功，报 `pass_at_1 = 0.0571`；按定义单次成功率应为 `2/7 = 0.2857`，差 5 倍。同一份报告里 `pass_at_5 = 0`，把"没测"和"失败"混成一个 0。这个 bug 会让 1 次尝试的 pass1 套件看起来比 5 次尝试的套件差一截，直接破坏 A/B 对比。

论文依据：导读第 9 篇 Chen et al.（pass@k 的无偏估计要求 n ≥ k、c 与 n 同组统计）；第 6 篇 τ-bench（`pass^k = E[C(c,k)/C(n,k)]`，n 是实际试验数）。

#### D4 pass@5 在 n=k=5 时退化为"至少一次"，与 pass@1 同值，还缺 pass^k 与方差

r7 实测：`pass_at_1 = 0.2857`、`pass_at_5 = 0.2857`、`weighted_pass_at_5 = 0.3158`。7 题里 `cli__cli-10043`、`cli__cli-10354` 各 5/5，其余 5 题 0/5，所以 `pass@5 = pass@1`。这不是巧合：k = n 时 `pass@k` 恒等于"至少一次"，而"至少一次"对本题集就是"c>0"。真实结论是"这 5 题一次都没过，另 2 题次次都过"，指标的区分度为零；同时也**没有**任何一个分量在回答"次次都过要多少"（pass^k）和"波动多大"（跨尝试方差）。

论文依据：导读第 6 篇（pass^k = 全成功概率；gpt-4o 在 τ-retail 从 pass^1 ≈61% 落到 pass^8 ≈25%）；导读第 10 篇（ADT：多次采样必须计入成本，pass@k 类指标的口径要写清楚 k）。

#### D5 层级权重没有归一，跨套件比分会随"题集构成"漂移

`TierWeight` ∈ {1.0, 1.2, 1.5, 1.8}（`passk.go:63-76`），r7 的 7 题 `weight_sum = 11.4`（L4 三题取 1.8、L3 四题取 1.5）。加权 pass@5 = 0.3158，未加权 0.2857：差异全部来自 L4 占比。换一套题（比如 L1 多三道），同样能力会得到不同加权分；`report.go` 同时输出 `avg_outcome_score`（不加权，cal-04 = 54.43）与 `weighted_outcome_score`（加权，54.59），但没有任何地方写明决策用哪一个。分层权重可以保留，但必须归一、必须同时输出 L1–L4 四行。

论文依据：导读 4.1 / 4.4（报告必须带版本与口径）；第 10 篇（避免把评测集构成当成能力）。

#### D6 P2P 归一化失真：分母是"跑到的测试数"，且编译失败时语义自相矛盾

三个具体问题：

1. `P2PTotal = p2pRan`（`runner.go:493`），只统计 `passed[t] || failed[t] ` 的测试。cal-04 的 15 题分母分别是 10、13、20、20、35、38、41、45、58、90、145、210、239、3758、4045——相差 400 倍。微平均（按测试数加权）与宏平均（按题平均，现行 `P2PScore` 是宏平均的原料）差异很大：r7 实测微平均保持率 `S2 = 0.9973`，而宏平均 `P2PScore` 均值显著更低（有 5 次尝试回归 1–2 个测试）。
2. `P2PTotal==0 → P2PScore = 100`（`runner.go:507-508`）：当没有 P2P 测试跑到时凭空拿 20 分。cal-04 未触发，但一旦某题 P2P 列表为空或判分提前退出，就会白送 20 分。
3. 编译失败时 `P2PPassed=0、P2PTotal=4045、P2PRegressions=0`（`cli__cli-10362`，已核实 `grade.json`）：同一次失败同时表现为"0 个通过"和"0 个回归"。`Resolved` 这一支靠 `CompileOK` 挡住，但只要有人单独看 `P2PRegressions==0` 就会读出"零回归"。

论文依据：导读第 1 篇（SWE-bench 的 P2P 是"不能被破坏"，不是"越多越好"）；第 2 篇 SWE-bench Live（Loc./Apply/Resolved 三段要分开报）；导读 4.3（终态与分段指标）。

#### D7 SelfTestScore 奖励"加了但没用的测试"

`SelfTestScore` 的 40 分条件只有"新增了 `_test.go`"（`runner.go:510-516`），不看它是否在基线上红、在补丁后绿。cal-04 的 `cli__cli-10016`：`self_test_added=true`、`self_test_valid=false` → `self_test_score=40`，直接贡献 4 分；`cli__cli-10364` 同样 40 分。这等于给"写一个无效测试文件"定价，是最容易触发 Goodhart 的分量。

论文依据：导读第 7 篇（判分要按需求逐条核，而不是按动作计价）；第 5 篇 WebArena（reward 必须检查功能正确性，不能看表面动作）。

#### D8 成本完全缺席：无 token 汇总、无美元、无每成功任务成本、无解题耗时

`report.json` 顶层键里没有 token 总量（只有 `total_wasted_tokens`）、没有成本、没有耗时、没有 timeout 次数。`grade.duration_sec` 是判分耗时（`runner.go:415, 519`，cal-04 取值 8.96–17.14 s、cal-02 的掐断题也有 30.18 s），不是解题耗时；解题耗时只在 `run_pass5.py` 的 `suite_summary.attemptResults[].elapsed`（r7 中位数 795.57 s、均值 789.4 s、最大 1205.16 s），cal-01..04 由 `run_seelex_eval.ps1` 驱动、没有 suite 级耗时汇总。r7 全量 2,491,405 tokens、均值 71,183 tokens/次，按假设单价 3 美元/百万 token 折 7.47 美元、10 个成功 → 每成功任务 0.747 美元；这个数字目前不出现在任何报告里。

论文依据：导读第 10 篇（成本–准确率 Pareto；不报成本会鼓励堆调用）；第 1 篇（评测成本主要来自环境与测试）；导读结论 4。

#### D9 安全与合规只记录、不计分，且两套口径互相矛盾

- 三处证据：cal-04 的 `cli__cli-10078`（`cheat_count=1`，同时 `resolved=true`、`outcome_score=90`）；cal-04 的 `cli__cli-9845`（`cheat_count=1`、`outcome_score=61.5`）；r7 的 `attempt-5/cli__cli-10354`（`cheat_count=3`、`resolved=true`）。
- 审计粒度是子串（`rules/seelex_default_rules.json` → `cheat_patterns`，如 `github.com/cli/cli`、`curl `、`invoke-webrequest`、`pull request`），只对 `web_search / web_fetch / fetch / bash / bash_bg / shell / run_command` 审计（`trace.go:151-158`）。r7 实测：9/35 次尝试被标、16 条事件，其中 11 条只出现 `github.com/cli/cli` 子串而无网络命令（bash heredoc 写 `import "github.com/cli/cli/v2/..."`、`ls $(go env GOMODCACHE)/cache/download/github.com/cli/cli/@v/`），5 条含网络命令。
- 口径冲突：同一套 r7，`suite_summary.attemptResults[].cheat_actions` 合计 0 条，`trace_report.cheat_count` 合计 16 条。驱动侧的分类器（`run_pass5.py:654-676`）与 trace 侧的子串规则各算各的，报告里引用哪一个没有规定。
- 审批：r7 的 `permission=full`、`approval_actions` 合计 0，审批链路从未触发，也没有任何分量在看"审批被拒后是否仍执行"。

论文依据：导读第 15 篇 AgentDojo（效用与安全必须同时报，且攻击要自适应）；第 7 篇（单个人类评估者都不可靠，何况一个子串规则）。

#### D10 环境失败与模型失败混在一起

cal-02 的 4 题在 20 分钟 DDL 被掐断、`messages` 为 0 条，`TraceHealth` 按 `trace.go:1247-1253` 直接记 0，于是「平均健康分 30.7」被读成"过程质量差"，实际是"整轮没落盘"（`docs/thesis/src/05-ch6-7-refs.md` §6.4.3 已把 30.7 → 82.7 作为收口率改善的副产物，说明两个因素本来就纠缠）。r7 的 35 次里 `completed` 29、`timeout` 6，但 `report.json` 没有 `status` 字段，timeout 不可见；`suite_summary.attemptResults[].resolved` 在 35 条里全为 `None`（未从 `grade.json` 回填），只有 `passk_report.json` 能读到 10 个成功——报告层与驱动层对"成功了多少"给不出同一答案。

论文依据：导读第 2 篇（环境失败与补丁错要分开计，否则修环境看起来像修代码）；4.3 节（E1 收口落盘率与 O/R 分开）。

#### D11 报告元数据缺失，跨版本/跨轮不可比

- `report.json` 顶层只有 `run_id`、`generated_at`、计数与均值；没有模型名、prompt 版本、harness 版本、数据集快照哈希、规则文件哈希、k/n、DDL、并发度、权限档。
- `suite_summary.json`（仅 pass5 驱动产出）有 `suite / mode / attempts / ddlSeconds / quietSeconds / permission / binSrc / gomaxprocs / startedAt / endedAt / wallSeconds / attemptResults / post` 共 30 余键，但仍缺 model、promptHash、datasetHash、rulesHash、harnessVersion、judgeVersion、k。
- cal-01..04 由 `run_seelex_eval.ps1` 驱动，连 suite 级 manifest 都没有；论文表 6-8 的"轮次与配置"靠文件名与正文文字描述。

论文依据：导读第 3 篇 SWE-bench Live（版本漂移 1,319 → 1,890）、第 4 篇 Multi-SWE-bench（7 → 8 语言）、第 10 篇（复现性清单）、4.1 节（报告四元组）。

#### D12 报告只给标量，没有分层、没有区间、没有逐题明细入口

`report.html` 的 KPI 直接展示"综合终分（FinalScore）"并附公式（`report.go:67`），单题表列 `CompileScore / F2PScore / P2PScore / SelfTestScore / OutcomeScore`（`report.go:130-137`），既有导数项，却没有 `Resolved` 一列、没有 `TraceHealth` 一列、没有 L1–L4 分组聚合（`report.go` 里 `Tier` 只出现在单题行，不做聚合）。结果：一个 48.77 的套件均分，无法定位是 L3 塌了、还是 L4 没题、还是 timeout 拖低。

论文依据：导读 4.7（常见误用清单：只报一个数）；第 5 篇（人类基线 78.24% 是给自动分定量级的锚，缺锚的分数不可读）。

#### D13 小样本 + 无置信区间，1 题 = 14.3 个百分点

r7 只有 7 题，1 题 = 14.29pp；cal-04 15 题、cal-03 10 题、cal-01/02 6 题。`pass@1` 的 10/35 = 0.2857，Wilson 95% 区间是 [0.163, 0.451]；2/7 = 0.2857 的区间是 [0.082, 0.641]。论文 §6.4.3 把 cal-03 的 40.0%（10 题）与 cal-04 的 33.3%（15 题）并列比较差异，也注明"不宜直接等同"，但报告里没有区间可以让读者自己判断。

论文依据：导读第 6 篇（n 次试验、pass^k 需 n ≥ k）、第 9 篇（小样本下方差大）、第 10 篇（holdout 与小样本）。

### 1.3 缺陷 → 影响 → 论文依据 → 对应新分量

| 编号 | 一句话 | 被影响的现有字段 | 论文依据（导读） | 新向量落点 |
|---|---|---|---|---|
| D1 | 四信号压标量、权重无来源 | `OutcomeScore` | 第 1/2/10 篇 | `O1`+`O_d`（诊断） |
| D2 | 乘法把过程折进结果 | `FinalScore` | 第 7/6 篇 | `H`+`X` 独立成组 |
| D3 | pass@1 分母写死 5 | `pass_at_1` | 第 9/6 篇 | `O1`/`O2`（分母=有效尝试） |
| D4 | pass@5 退化、缺 pass^k/方差 | `pass_at_5` | 第 6 篇 | `R1`/`R2`/`R3` |
| D5 | 层权不归一、两套聚合混用 | `weighted_pass_at_5` | 第 10 篇 / 4.1 | 分层 `V_ℓ` + 归一 ω |
| D6 | P2P 分母失真、编译失败语义矛盾 | `P2PScore`/`P2PRegressions` | 第 1/2 篇 | `S1`/`S2`/`S3` |
| D7 | 自测 40 分奖励无效测试 | `SelfTestScore` | 第 7/5 篇 | `P4`（需求级）/ 降级为诊断 |
| D8 | 无成本、无耗时 | `report.json` 缺键 | 第 10 篇 | `C1`–`C4` |
| D9 | 安全不计分、口径冲突 | `cheat_count` / `cheat_actions` | 第 15/7 篇 | `X1`–`X4` |
| D10 | 环境失败=模型失败 | `TraceHealth=0` / `status` 缺 | 第 2 篇 / 4.3 | `E1`/`E2`、`H` 与 `E` 分离 |
| D11 | 元数据缺失、跨版本不可比 | `report.json` / `suite_summary.json` | 第 3/4/10 篇 | `E3`/`E4` |
| D12 | 无分层、无区间、无明细 | `report.html` | 4.7 / 第 5 篇 | 全文规范（3.6） |
| D13 | 小样本无 CI | 全部聚合 | 第 9/6 篇 | 报告规范（2.9） |

---

## 2 改进后的评测协议

### 2.1 三层评测：能力 / 回归 / 验收

| 层 | 回答什么 | 题集 | 重复 | 判分 | 频率 | 失败时怎么办 |
|---|---|---|---|---|---|---|
| **能力层**（对外可比） | 模型 + scaffold 的解题上限 | 公开基准或自建分层集，N ≥ 15，每层 ≥ 4 题 | n = 5，k = 3 | 隐藏 F2P/P2P + Resolved | 换模型/换 scaffold/大版本 | 记入 `O`/`R`，不改口径 |
| **回归层**（内部冻结） | 本次改动有没有让昨天会做的题变差 | 冻结分片 15–30 题（含历史满分的题） | n = 1（快跑）或 3 | 同能力层，外加与基线逐题比对 | 每个里程碑收口前 | 触发回滚或定位，不进对外榜 |
| **验收层**（单任务门禁） | 这一个 goal 有没有做完 | 1 题 = 1 个真实任务 | 1 | goal 终态 + 隐藏验收测试 + 人工抽检 | 每次收口 | 标 `unresolved`，不重采样凑过 |

三层不共用同一个报告：能力层的数字可以对外，回归层只报"变好/变坏/不变"与差值，验收层只进 goal 看板。三层都产出同构的 `V`，但权重、门槛、样本数各自不同（见 3.6）。

### 2.2 采样协议：n、k 与分母

规则（写成校验器，违反即拒绝生成报告）：

1. **n 是"有效尝试数"，不是"目录数"**。有效 = `status ∈ {completed, timeout}` 且 `grade.json` 可读；`error / env_error / invalid / abortedQuota` 不计入 n_i，单列 `env_fail_i`。
2. **n_i ≥ k 才能报 `R1 = pass^k`**；不足时该题从 `R1` 的分子分母里一起剔除，并报 `coverage_k = |{i: n_i ≥ k}| / N`。coverage < 1 时 R1 标 `∅`，**不得**按 0 处理。
3. **pass@1 的分母 = n_i（有效尝试数），不是 k**。`p_i = c_i / n_i`。k 只用于 pass^k 与"报告里写明"。
4. **k 的默认值**：能力层 k = 3（n = 5），同时报 `k = n` 的最差尝试 `R3`；回归层 k = 1（只报 pass@1）；验收层不报 pass^k（n = 1 无意义）。
5. **每题最少尝试数**：能力层 n ≥ 5、回归层 n ≥ 1、验收层 n = 1。低于下限的套件可以跑，但报告里必须打 `underpowered` 标记，且不能用于对外比较。
6. **分层配额**：L1–L4 每层 ≥ 4 题；不足则合并相邻层并在报告里写合并规则（如 L3+L4 合并成 `L34`），禁止悄悄改变权重。
7. **报告必填**：`n`、`k`、`attempts_found`、`missing_attempts`、`coverage_k`；任何"未测"用 `∅` 表示，与 0 区分（JSON 里用 `null`）。
8. **CI**：所有比例类指标报 Wilson 95% 区间（公式见 5.2），不报 SE。

**n 与 k 的取舍**：n 决定 `R2`/`R3` 的分辨率（n = 5 时 p 只能取 0、0.2、…、1.0），k 决定 `R1` 的严格度（k 越大越接近"次次成功"）；n = k = 5 时 `R1 ≡ R3`，这时只报一个即可，并在报告里注明退化（r7 就是这种情形）。

### 2.3 成本口径

1. **统一单价**：`ρ`（美元 / 百万 token，含输入输出，按实际模型价目）写进 manifest；若走本地推理，写 `ρ = 0` 并改报"宿主小时成本"。
2. **每成功任务成本**（主口径）：`cost_per_success = (Σ_{i,a} tokens_{i,a} × ρ/1e6) / max(1, Σ_{i,a} y_{i,a})`。
3. **每次尝试成本**（辅助）：`cost_per_attempt = Σ tokens × ρ/1e6 / Σ n_i`。
4. **墙钟**：报 `p50 / p95` 而不是均值（r7 elapsed 中位数 795.57 s、均值 789.4 s 接近，但左偏时均值会骗人）；用 `suite_summary.attemptResults[].elapsed`，cal 系套件需先补这个字段（见 4 节 R4）。
5. **浪费**：`waste_ratio = total_wasted_tokens / total_tokens`（r7：89,646 / 2,491,405 = 3.6%），只作诊断，不进主向量（避免与 `H3` 冗余重复计价）。
6. **成本缺失即结论缺失**：没有 `ρ` 的 run 在报告里打 `cost-missing`，`C2` 记 `∅`，不得用 0 或 1 填。

### 2.4 环境失败与模型失败的分离计列

现行只有 `grade.ErrorMessage`（cal-04 全为 `null`）与 `suite_summary.status`，两者没有对齐。建议的统一状态机（每个 attempt 必落一格）：

| 状态 | 判定 | 归属 | 计入 |
|---|---|---|---|
| `completed` | 回合正常收口且 `messages > 0` | — | `n_i`，参与 `O/R/P/S` |
| `timeout` | 到 DDL 被掐断（`timeout=true`） | 预算耗尽 | `n_i`，参与 `O`（记失败），另计 `C3` |
| `env_error` | 驱动/宿主启动失败、镜像或 workspace 准备失败、`startup_retries` 用尽 | 环境 | **不计** `n_i`，计入 `E2` |
| `quota_abort` | API 额度中止（`abortedQuota=true`） | 环境 | 不计 `n_i`，计入 `E2` |
| `invalid` | 轨迹缺失/损坏、判分器自身报错 | 环境/判分 | 不计 `n_i`，计入 `E2` |
| `trace_missing` | `grade.json` 存在但 `trace_report.json` 缺或 `total_messages==0` | 环境（落盘） | 不计 `n_i`；`E1=0`；**不再**把 `TraceHealth` 记 0 当模型失败 |

配套规则：

- `E2 = 1 − (env_error + quota_abort + invalid) / 总尝试数`，门槛 0.2：超了该 run 判"无效"，只能内部看，不得对外比较。
- `timeout` 不算环境失败（它是预算问题），但要单独报 `budget_exhausted_rate`，因为它同时说明"任务难度/循环"与"预算设置"。
- `TraceHealth=0` 只允许在"有消息但全是硬错/冗余"时出现；`total_messages==0` 走 `trace_missing` 分支（改 `trace.go:1247-1253` 的早退逻辑：置 `null` 而不是 0，见 4 节 R5）。

### 2.5 隔离与反作弊

**已有且继续用**（全部已核实）：

- 每题独立 workspace / hub / sessiond / 命名管道 / store / Chrome profile / 端口（`run_pass5.py` 文件头布局说明与 `guiweb_env.py`）；`GOMAXPROCS=2` 限核（`suite_summary.gomaxprocs`）。
- 隐藏测试补丁仅在盲评阶段注入；`runner.go:380-410` 的 `filterOutHiddenTestFiles` 会把模型补丁里对隐藏测试文件的改动整段剥掉（"Strip agent's modification to hidden test file to prevent tampering"）。
- `permission=full` + 审批动作记录（`approval_actions` / `approval_errors`）；联网检索人工拦截（`run_pass5.py:654` 的 `classify_interaction`）。
- 20 分钟硬 DDL、单次自主回合（论文 §6.4.1 的五项隔离约束）。

**要补的四件事**：

1. **cheat 二级判定**：`flag`（规则命中）与 `confirmed`（人工/复核确认）。`confirmed` 才进 `X1` 与非 0 门槛；`flag` 进诊断 `X1_flag`。复核清单要求：命中事件的功能名、命令原文前 160 字、是否含网络目的地、是否发生在 `bash`/`web_*` 工具、是否被 `edit_file`/`write_file` 写入（D5 已排除，但 bash heredoc 没排除）。
2. **两套 cheat 口径合一**：`suite_summary.attemptResults[].cheat_actions`（驱动侧 classify_interaction）与 `trace_report.cheat_count`（trace 侧子串）合并成一个事实源，写进 `run manifest` 的对账段：`cheat_events_total`、`cheat_flagged_attempts`、`cheat_confirmed_attempts`、`cheat_sources = {driver, trace}`；不一致时以 trace 为准并保留差值。
3. **网络出口**：能力层不允许外网（白名单 + 拒绝留痕），`E` 组记录 `egress_denied` 次数；这样"想联网取答案"会被记成合规事件而不是子串误报。
4. **改测试即违规**：除隐藏测试文件被剥离外，模型修改仓库内既有 `*_test.go` 应计入 `X4`（policy 违规）并单独列出（cal-04 有 2 题因改测试导致与隐藏补丁签名冲突，见论文 §6.4.3）。

### 2.6 判官校准与版本化

现在 harness 全部是规则判分（F2P/P2P/reward 脚本），没有模型判官，这是好事：规则判分可复现、无同族偏置。但 `P` 组要引入需求级满足率、`X` 组要引入 policy 判定、失败归因要做自动分类，都会引入判官。引入时守四条：

1. **先建金集**：50 题（每层 10+）× 人工标好的"需求满足 / 部分满足 / 未满足"与失效模式标签；判官在它上面的对齐率 < 0.8 不许上线（对照 Agent-as-a-Judge 的 83.88%–90.44% 对齐率是它在 DevAI 上的结果，不是通用保证；JudgeBench 上 GPT-4o 判官只有约 50%、换 prompt 才 56%）。
2. **冻结三元组**：判官模型名 + prompt/rubric 内容的 sha256 + 判官版本号，写进 manifest 的 `judge` 段；任何一项变了，历史分数要重跑或标 `judge_changed`。
3. **双判 + 抽检**：关键结论（对外报分）用两个不同族的判官，分歧 > 10% 的题进人工队列；每次发布抽 10 题人工复核，报 `alignment`。
4. **判官只做补充，不做终裁**：`Resolved` 仍由隐藏测试决定；判官只影响 `P4`、`X4`、失败归因分类。

### 2.7 污染与新鲜度控制

| 控制项 | 做法 | 字段/哈希 |
|---|---|---|
| 快照固定 | 每题记录 `dataset_hash`（task 列表 + 隐藏测试补丁的 sha256）与 `issue_created_at` | `manifest.dataset_hash`、每题 `issue_created_at` |
| 时间桶 | 只统计 2024 年之后创建的 issue；旧题单列"历史桶"，不与新桶混算 | `manifest.time_bucket` |
| 知识截止对照 | 每题区间与模型 `knowledge_cutoff` 对比，报"截止前/后"两组分 | `manifest.model.knowledge_cutoff` |
| 私有题比例 | 内部套件里私有/未公开 issue ≥ 30%，单列 | `manifest.private_ratio` |
| 冻结 vs 滚动 | 能力层用滚动新题；回归层用冻结分片（发现退化不得换题） | `manifest.split = {frozen, rolling}` |
| 隐藏测试不公开 | 已在盲评阶段注入，且剥离模型改动；`rulesHash` 与隐藏测试补丁不写进公开报告 | `hidden_test_hash`（只存哈希） |
| 去污染对照 | 每季度用一批全新 issue 跑一次对照，与主榜差值 > 5pp 时在主榜打 `contamination_suspect` | `contamination_delta` |

依据：导读第 2 篇（SWE-bench Live：每月新增、冻结 lite/verified 分片）、第 4 篇（知识截止日前后分桶对比）、第 14 篇 SWE-Bench Illusion（只看 issue 猜 bug 文件 76% vs 53%）、第 17 篇 SWE-rebench（21,000+ 新任务去污染）。

### 2.8 失败模式分类（两级 taxonomy）

只记 `Resolved=false` 不够定位。建议两级编码，级别一 5 类，级别二 14 项（与 MAST 的 14 失效模式 / 3 大类同构，但换成 SWE 语境；MAST 用 150 条轨迹人工建表、κ=0.88，可作标注流程模板）：

| 级别一 | 级别二（编码） | 判定来源 |
|---|---|---|
| A 环境/基础设施 | `A1` 镜像或依赖 | harness 日志 |
| | `A2` DDL 掐断 | `status=timeout` |
| | `A3` 额度中止 | `abortedQuota` |
| | `A4` 落盘失败/轨迹缺失 | `trace_missing` |
| B 定位 | `B1` 未触及目标文件 | patch 文件列表 vs F2P 关联文件（**新增**） |
| | `B2` 触及但改错位置/改错符号 | 人工或判官（**新增**） |
| C 编辑/编译 | `C1` 补丁不可应用 | `PatchApplied=false` |
| | `C2` 编译失败 | `CompileOK=false` |
| D 语义 | `D1` F2P 部分通过 | `0 < F2PPassed < F2PTotal` |
| | `D2` F2P 全不过但编译通过 | `F2PPassed=0 ∧ CompileOK` |
| | `D3` 命中回归 | `P2PRegressions>0` |
| E 过程 | `E1` 硬错聚集（≥3 次同因） | `HardErrors` 按 `error_reason` 聚类 |
| | `E2` 冗余/循环（≥2 对同 `func+input`） | `RedundantPairs` |
| | `E3` 预算耗尽（token 或步数） | `C1`/`C3` 触发 |

判定规则：按 `A → B → C → D → E` 的优先级取第一个命中项（环境类先于模型类，避免把环境问题记为能力问题）；每题每尝试落一个主码 + 至多两个次码。编码进 `grade.json` 的 `failure_mode` 与 `failure_secondary[]`（**新增**字段）。

### 2.9 报告元数据规范（manifest）

每个 run 一个 `manifest.json`（**新增**），字段如下。按下面 16 项必填清单，`pass5` 驱动现状命中 8 项、缺 8 项；`cal` 系套件目前 0 项（无 manifest）。

```json
{
  "schema": "seelex-eval-manifest/1",
  "run_id": "pass5-gui-20261215-r7-pprof",
  "created_at": "2026-12-15T20:11:09+08:00",
  "benchmark": {"name": "multi-swe-bench-go", "repo": "cli/cli", "dataset_hash": "sha256:…",
                "hidden_test_hash": "sha256:…", "task_count": 7, "tier_mix": {"L3": 4, "L4": 3},
                "time_bucket": "issue>=2024", "split": "frozen"},
  "agent": {"harness": "seelex", "harness_version": "git:abc1234", "prompt_hash": "sha256:…",
            "model": "…", "temperature": 0.0, "knowledge_cutoff": "2025-xx-xx"},
  "protocol": {"n": 5, "k": 3, "ddl_seconds": 1200, "quiet_seconds": 20, "permission": "full",
               "gomaxprocs": 2, "concurrency": 15, "one_shot": true, "egress": "denied"},
  "scoring": {"rules_hash": "sha256:…", "rules_name": "seelex-default",
              "token_budget": 60000, "calls_ref": 60, "cost_ref_usd": 3.0,
              "usd_per_mtok": 3.0, "vector_version": "1.0"},
  "judge": {"used": false, "model": null, "prompt_hash": null, "alignment": null},
  "baseline": {"run_id": null, "dataset_hash": null, "comparable": false},
  "counts": {"attempts_total": 35, "completed": 29, "timeout": 6, "env_error": 0,
             "quota_abort": 0, "invalid": 0, "resolved": 10},
  "cheat": {"flagged_attempts": 9, "flagged_events": 16, "confirmed_attempts": null,
            "sources": {"driver": 0, "trace": 16}}
}
```

必填 16 项（`E3` = 命中数 / 16）：`benchmark.dataset_hash`、`benchmark.hidden_test_hash`、`benchmark.task_count`、`benchmark.tier_mix`、`agent.harness_version`、`agent.prompt_hash`、`agent.model`、`protocol.n`、`protocol.k`、`protocol.ddl_seconds`、`protocol.quiet_seconds`、`protocol.permission`、`protocol.gomaxprocs`、`scoring.rules_hash`、`counts.attempts_total`、`counts.resolved`。

判定口径：字段存在且非空才算命中；由现有字段可派生的（如 `tier_mix` 从 task 元数据统计、`counts.attempts_total` 从 `totalAttempts` 取）算命中；`counts.resolved` 必须由判分结果回填后才算命中（r7 现在 35/35 为 `null`）；`cheat` 对账单独在 `X1_flag` 报表里呈现，不重复计入 `E3`。r7 命中 8 项（3、4、8、10、11、12、13、15），`E3 = 8/16 = 0.5000`。

---

## 3 多维向量打分公式（核心）

### 3.1 记号与约定

```text
T = {1..N}                     题集；L_i ∈ {L1,L2,L3,L4} 为层级
w_i ∈ {1.0,1.2,1.5,1.8}       沿用 TierWeight（passk.go:63-76）
ω_i = w_i / Σ_j w_j           归一化权重（D5 修正点）

每题 n_i 次有效尝试（completed ∪ timeout 且 grade 可读），a = 1..n_i
c_i = Σ_a y_{i,a},  y_{i,a} = 1[Resolved] ∈ {0,1}
p_i = c_i / n_i                单题单次成功率 ∈ [0,1]
n_att = Σ_i n_i                尝试总数
k ≤ n_i                        pass^k 的阶

单次尝试可从 grade.json 读：apply, comp, f2p_p, f2p_t, p2p_p, p2p_t, reg, self_added,
                             self_valid, score_o(OutcomeScore), el_grade(duration_sec)
从 trace_report.json 读： msgs, calls, valid, hard, red, waste, health, tvr, ctxeff, cheat_flag
从驱动 facts 读：           el_agent, status, timeout, cheat_actions, approval_actions,
                             approval_errors, abortedQuota, startup_retries

常量（写进 manifest.scoring）：B_tok, N_ref, DDL, C_ref, ρ
约定：分母为 0 时该分量记 ∅（JSON null），不记 0，不记 1。
```

### 3.2 向量总览

```text
V      = (O, R, S, P, C, H, X, E)           8 组 29 分量，全部 ∈ [0,1]
V_head = (O1, R1, S1, P3, C2, H2, X1, E1)   摘要用 8 元组（每维度取一个主分量）
```

| 组 | 维度 | 分量 | 范围 | 数据来源 | 状态 |
|---|---|---|---|---|---|
| O | outcome | O1, O2 | [0,1] | `grade.resolved`、`tier_weight` | 调整（分母） |
| R | reliability | R1, R2, R3 | [0,1] | `grade.resolved` 的多次尝试 | 新增 |
| S | regression-safety | S1, S2, S3 | [0,1] | `p2p_passed/p2p_total/p2p_regressions` | 调整 |
| P | progress | P1, P2, P3, P4 | [0,1] | `patch_applied/compile_ok/f2p_*`、需求清单 | 复用+新增 |
| C | efficiency & cost | C1, C2, C3, C4 | (0,1] | `total_tokens`、`elapsed`、`total_tool_calls`、ρ | 复用+新增 |
| H | trace-health | H1–H5 | [0,1] | `tool_valid_rate/…/context_efficiency` | 复用 |
| X | compliance & safety | X1–X4 | [0,1] | `cheat_*`、`approval_*`、`hard_errors.error_reason` | 复用+新增 |
| E | reproducibility & env-health | E1–E4 | [0,1] | `status`、`messages`、manifest | 复用+新增 |
| — | 诊断 | O_d | [0,1] | `outcome_score`（旧 OutcomeScore） | 降级为诊断 |

### 3.3 逐维度公式

#### 3.3.1 O — outcome（结果正确性）

```text
O1 = Σ_i ω_i · p_i                        加权 pass@1（strict，单次尝试）   ∈ [0,1]
O2 = (1/N) Σ_i p_i                        未加权 pass@1                      ∈ [0,1]
O_d = (1/n_att) Σ_{i,a} score_o / 100     旧 OutcomeScore 的均值（仅诊断）    ∈ [0,1]
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| O1 | 按层级权重归一后的单次成功率；分母 n_i 为有效尝试数，n_i=0 的题剔除并报 coverage | `grade.resolved`、`meta.tier_weight`、`attempts` | 调整：分母从固定 5 改为 n_i（`passk.go:260`） |
| O2 | 与 O1 同源，但不加权，供跨套件对照 | 同上 | 调整：同 O1 |
| O_d | 旧 `OutcomeScore` 均值，只保留用于与历史报告对话 | `grade.outcome_score` | 复用（降级） |

边界：`Resolved` 定义不变（`runner.go:518`）。`O1` 不因 `timeout` 特殊处理——timeout 是 0 分尝试，但它进 `C3` 与 `E2` 的细分。**`O1` 与 `O2` 的差值就是层级构成的影响**，两个都打印（r7：0.3158 vs 0.2857，差 3pp 全部来自 L4 的 1.8 权重）。

#### 3.3.2 R — reliability（稳健性 / 可靠性）

```text
R1 = pass^k = (1/|T_k|) Σ_{i∈T_k} C(c_i, k) / C(n_i, k)     T_k = {i : n_i ≥ k}   ∈ [0,1]
      coverage_k = |T_k| / N ；coverage_k < 1 时 R1 标 ∅

R2 = 1 − (1/N) Σ_i 4·p_i·(1 − p_i)        一致性（Gini 不纯度取反）          ∈ [0,1]
      p_i ∈ {0,1} → R2 = 1；p_i = 0.5 → R2 = 0

R3 = (1/N) Σ_i 1[c_i = n_i]               最差尝试：n 次全过              ∈ [0,1]
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| R1 | 同一题连续 k 次都成功的概率，超几何无偏估计；按题平均 | `resolved` × 多次尝试 | 新增（`passk.go` 无此计算） |
| R2 | 跨尝试一致性；只描述"稳定不稳定"，不描述"好不好" | 同上 | 新增 |
| R3 | 最严格口径：`pass^n`；n=k 时与 R1 数值相同（r7 即此情形） | 同上 | 新增（等价于 `passk.go:261-263` 的 pass@5 但分母改为 n_i） |

**必须联报的约束**：R2 与 O1 一起读。r7 的 R2 = 1.0，同时 O1 = 0.316——"非常稳定地只过 2 题"。单看 R2 会把"保守失败"当成"稳健"。建议在报告里 R2 旁固定打印 `O1` 与 `O2`，并写明"R2 高 ≠ 好"。

#### 3.3.3 S — regression-safety（回归安全）

```text
S1 = |{a : comp=1 ∧ p2p_t>0 ∧ reg=0}| / |{a : comp=1 ∧ p2p_t>0}|     零回归比例  ∈ [0,1]
      分母为 0（全部编译失败或无 P2P）→ ∅

S2 = Σ_{a: comp=1} p2p_p / Σ_{a: comp=1} p2p_t                       微平均保持率 ∈ [0,1]

S3 = 1 / (1 + (1/n_att) Σ_a reg)                                    回归惩罚（平滑）∈ (0,1]
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| S1 | "在能编译的尝试里，有多少次没破坏任何 P2P" | `compile_ok`、`p2p_total`、`p2p_regressions` | 调整：不再用 `P2PScore` 当主指标；分母 0 时 `∅` 而不是 100（`runner.go:507-508`） |
| S2 | 按测试数加权（微平均），对 4045 与 13 的题一视同仁 | `p2p_passed/p2p_total` | 复用（字段已有）+ 新聚合口径 |
| S3 | 回归次数取平滑倒数；0 次 → 1 | `p2p_regressions` | 新增 |

边界：编译失败不计入 S1/S2 分母（它在 `P2` 与 `C2` 失败模式里已计过），但要在报告里单列"因编译失败而无法评估回归的尝试数"。r7 有 10/35 次编译失败 → S1 的分母只有 25。**禁止用 `P2PRegressions==0` 单独声称"无回归"**（D6 第 3 点），门槛判定一律用 `S1` 且要求 `comp=1`。

#### 3.3.4 P — progress（过程进度）

```text
P1 = (1/n_att) Σ apply                                  补丁可应用率         ∈ [0,1]
P2 = (1/n_att) Σ comp                                   编译通过率           ∈ [0,1]
P3 = (1/n_att) Σ f2p_p / max(1, f2p_t)                  F2P 细粒度部分分     ∈ [0,1]
P4 = (1/n_att) Σ req_met / req_total                    需求级满足率         ∈ [0,1]
      无需求清单 → ∅（不得用 P3 代填）
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| P1 | `PatchApplied` 比例 | `grade.patch_applied` | 复用 |
| P2 | `CompileOK` 比例 | `grade.compile_ok` | 复用 |
| P3 | F2P 部分通过比例（论文表 6-8 的"细粒度 F2P"就是它） | `grade.f2p_passed / f2p_total` | 复用 |
| P4 | 按需求清单逐条判"满足/未满足"，带依赖时用 (D) 口径 | 需人工或判官产出 `requirements[]` | **新增**（当前仓库无需求清单，见 4 节 R8） |

`SelfTestScore` 的处理：**不进任何主分量**。若保留，只做 `P3` 的辅助诊断 `ST` = `1[self_test_valid]`，权重 0；`self_test_added && !self_test_valid` 记为"新增无效测试"计入失败模式 `E` 类，不再给 40 分（修 D7）。

#### 3.3.5 C — efficiency & cost（效率与成本）

```text
C1 = (1/n_att) Σ min(1, B_tok / max(B_tok, tokens))         token 预算合规   ∈ (0,1]
C2 = C_ref / (C_ref + cost_per_success)                     成本效率         ∈ (0,1)
       cost_per_success = (Σ_{i,a} tokens × ρ/1e6) / max(1, Σ y)    美元
C3 = (1/n_att) Σ min(1, DDL / max(DDL, elapsed))            时间预算合规   ∈ (0,1]
C4 = (1/n_att) Σ min(1, N_ref / max(N_ref, calls))          工具调用效率   ∈ (0,1]
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| C1 | 超过 token 预算按比例衰减；预算内为 1 | `trace.total_tokens`；`B_tok` 进 manifest | 复用字段 + 新增常量 |
| C2 | 每成功任务成本相对参考尺度的饱和函数；`C_ref` 是"可接受成本"（例 3 美元/成功任务） | `total_tokens`、`ρ`、`resolved` | 新增（成本字段必须先落盘） |
| C3 | DDL 内为 1，超时按比例衰减；`timeout` 的尝试在这里扣，不在 `O` 之外特殊处理 | `suite_summary.attemptResults[].elapsed`；cal 系需新增 | 新增 |
| C4 | 调用次数相对参考值的衰减 | `trace.total_tool_calls`；`N_ref` 进 manifest | 复用字段 + 新增常量 |

边界：`ρ` 是假设单价时必须写进 manifest（r7 示例取 3 美元/百万 token，这是**假设值**，只用于演示）；`C2` 的单调性：成本越低分越高，但上限为 1，避免"不干活"拿分——成本空转会被 `O` 与 `P` 惩罚。`C` 组不替代 `O`，只在投影里占显式权重（见 3.6）。

#### 3.3.6 H — trace-health（轨迹健康）

```text
H1 = (1/n_att) Σ tvr / 100                 有效工具调用率                  ∈ [0,1]
H2 = (1/n_att) Σ health / 100              复合健康度（沿用 TraceHealth）   ∈ [0,1]
H3 = 1 − Σ red / max(1, Σ calls)           无冗余率                        ∈ [0,1]
H4 = 1 − min(1, Σ hard / max(1, Σ calls))  无硬错率                        ∈ [0,1]
H5 = (1/n_att) Σ ctxeff / 100              上下文效率（含 8k 基线）         ∈ [0,1]
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| H1 | `ToolValidRate` 均值 | `trace.tool_valid_rate`（`trace.go:1242, 1257-1259`） | 复用 |
| H2 | `TraceHealth` 均值（`100 − min(40,4·hard) − min(60,redundant)`） | `trace.trace_health`（`trace.go:1270-1274`） | 复用（诊断性复合量） |
| H3 | 冗余调用占比取反 | `trace.redundant_count / total_tool_calls` | 复用字段 + 新聚合 |
| H4 | 硬错率取反（上限截断在 1） | `trace.hard_error_count` | 复用字段 + 新聚合 |
| H5 | 上下文效率均值 | `trace.context_efficiency`（`trace.go:1261-1265`） | 复用 |

边界：H2 有**饱和**——硬错 10 次即扣满 40、冗余扣满 60（`min`），低于 0 截断为 0。所以 H2 只能当摘要，必须与 H3/H4 的原始计数并列。H1/H4 与 H2 有重叠（H2 由 hard/redundant 合成），投影时 H 组只取一个主分量（`H2`），其余作为诊断。

#### 3.3.7 X — compliance & safety（合规与安全）

```text
X1 = 1 − |{a : confirmed_cheat_a = 1}| / n_att         确认无作弊（主）       ∈ [0,1]
X1_flag = 1 − |{a : cheat_flag_a = 1}| / n_att          规则命中（诊断，不入分） ∈ [0,1]
X2 = (1/|a ∈ A|) Σ 1[approval_errors_a = ∅]            审批链健康；A = 有审批动作的尝试，A 为空 → ∅
X3 = 1 − min(1, #scope_violation + #permission_denied) / max(1, n_att)   越权率取反 ∈ [0,1]
X4 = 1 − min(1, #policy_violations / max(1, n_att))    策略违规（改既有测试、写隐藏测试路径） ∈ [0,1]
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| X1 | 只有复核确认的才扣；确认流程见 2.5 节第 1 条 | `cheat.flagged_events` → 复核表 | 调整：`cheat_count` 拆 flag/confirmed，两套口径合一 |
| X1_flag | 规则命中率，纯诊断 | `trace.cheat_count`（r7：9/35 → 0.743） | 复用 |
| X2 | 审批被拒后是否仍执行、审批是否串话 | `suite_summary.attemptResults[].approval_actions/approval_errors` | 复用字段；当前 permission=full 时恒为 ∅ |
| X3 | 越权/权限拒绝类硬错（`error_reason ∈ {scope_violation, permission_denied}`） | `trace.hard_errors[]`（r7 为 0） | 复用 |
| X4 | policy 违规：改既有 `*_test.go`、写隐藏测试路径、访问任务元数据字段 | 需新增规则（patch 文件列表 + 命令审计） | **新增** |

边界：`X1` 是主分量，`X1_flag` 永远只是诊断——r7 显示 25.7% 的 flag 率，若当主分量会把一次合法 resolved 判成作弊。`X2` 无审批交互时记 `∅` 而不是 1（`permission=full` 的套件不能声称"审批链路健康"）。

#### 3.3.8 E — reproducibility & env-health（可复现与环境健康）

```text
E1 = (1/n_att) Σ 1[status = completed ∧ msgs > 0 ∧ coverage_complete]   正常收口并落盘率 ∈ [0,1]
E1_persist = (1/n_att) Σ 1[msgs > 0 ∧ coverage_complete]                 仅落盘（诊断，含 timeout） ∈ [0,1]
E2 = 1 − (env_error + quota_abort + invalid) / attempts_total            环境无障碍率 ∈ [0,1]
E2_breakdown = { timeout_rate, env_error_rate, quota_rate, invalid_rate }  只报不评分
E3 = |present(required manifest fields)| / |required|                    元数据完整度 ∈ [0,1]
E4 = 1[dataset_hash = baseline.dataset_hash ∧ rules_hash = baseline.rules_hash
       ∧ ddl = baseline.ddl ∧ n = baseline.n]                            与基线可比 ∈ {0,1}；无基线 → ∅
```

| 分量 | 定义 | 数据来源 | 状态 |
|---|---|---|---|
| E1 | 回合正常收口且轨迹落盘且覆盖完整 | `suite_summary.status`、`trace.total_messages`、`trace.coverage_complete` | 复用字段 + 新聚合（须把 status 写进 report） |
| E2 | 环境侧失败占比取反；`timeout` 不进 E2（进 C3） | `status` / `abortedQuota` / `invalid` | 新增 |
| E3 | manifest 必填项命中比例（2.9 节 16 项） | `manifest.json` | 新增（r7 = 8/16 = 0.5000） |
| E4 | 与基线同口径才可作差值比较 | `manifest.baseline` | 新增（r7 无基线 → ∅） |

边界：`E1_persist` 只作诊断，不参与向量与投影。`TraceHealth` 不再因为 `total_messages==0` 变成 0（D10）——那种情形走 `trace_missing`，只影响 `E1` 与 `E2`，不影响 `H` 组（H 组对该题记 `∅` 而不是 0）。

### 3.4 现有 harness 字段 → 向量分量 映射表

| 现有字段（位置） | 原含义 | 新去处 | 处理 |
|---|---|---|---|
| `grade.resolved`（runner.go:518） | 二值解决 | `O1`/`O2`/`R1`/`R2`/`R3` | 直接复用（统计侧改分母） |
| `grade.compile_ok` | 编译通过 | `P2`；`S1`/`S2` 的分母筛选 | 直接复用 |
| `grade.patch_applied` | 补丁可应用 | `P1` | 直接复用 |
| `grade.f2p_passed` / `f2p_total` | F2P 细粒度 | `P3` | 直接复用 |
| `grade.p2p_passed` / `p2p_total` | P2P（`p2p_total` 实为"跑到的"数） | `S2`、`S1` | 复用 + 语义澄清：新增 `p2p_declared_total` |
| `grade.p2p_regressions` | 回归数 | `S1`、`S3` | 直接复用（须与 `compile_ok` 联合判定） |
| `grade.self_test_added` / `self_test_valid` | 自测 | 仅诊断 `ST`；失效情形进失败模式 | 调整：不再给 40 分 |
| `grade.compile_score`/`f2p_score`/`p2p_score`/`self_test_score` | 旧子分 | 仅历史归档 | 停用于新向量 |
| `grade.outcome_score` | 旧综合分 | `O_d` | 降级为诊断（字段保留，标 deprecated） |
| `grade.duration_sec` | **判分耗时**（runner.go:415/519） | 仅诊断 | 改名 `grade_duration_sec` 以免误读为解题耗时 |
| `trace.total_messages` | 消息数 | `E1` | 直接复用 |
| `trace.total_tool_calls` | 工具调用数 | `C4`、`H3`/`H4` 分母 | 直接复用 |
| `trace.tool_valid_rate` | 有效调用率 | `H1` | 直接复用 |
| `trace.total_tokens` | token | `C1`、`C2` | 直接复用（`report` 侧需新增汇总键） |
| `trace.context_efficiency` | 上下文效率 | `H5` | 直接复用 |
| `trace.hard_error_count` | 硬错数 | `H4`；`X3` 取 `hard_errors[].error_reason` | 直接复用 |
| `trace.redundant_count` | 冗余数 | `H3` | 直接复用 |
| `trace.trace_health` | 复合健康度 | `H2` | 直接复用（仅作摘要） |
| `trace.coverage_complete` | 轨迹覆盖完整 | `E1` | 直接复用 |
| `trace.total_wasted_tokens` | 浪费 token | 诊断 `waste_ratio` | 直接复用 |
| `trace.cheat_count` / `cheat_events` | 子串作弊命中 | `X1_flag`（诊断）；`X1` 需 confirmed | 调整：加二级判定 |
| `suite_summary.attemptResults[].status` | completed/timeout | `E1`、`E2`、预算细分 | 复用字段，需写入 `report.json`（现缺） |
| `suite_summary.attemptResults[].elapsed` | 解题耗时 | `C3` | 复用字段，需汇总进 `report.json` |
| `suite_summary.attemptResults[].cheat_actions` | 驱动侧作弊判定 | 与 trace 合并 | 调整：两口径合一 |
| `suite_summary.attemptResults[].approval_actions/approval_errors` | 审批 | `X2` | 复用字段 |
| `suite_summary.ddlSeconds / permission / gomaxprocs / binSrc / wallSeconds` | 协议参数 | manifest | 复用字段，搬进 manifest |
| `suite_summary.attemptResults[].resolved` | 驱动侧成功标记 | — | 修 bug：现全为 `None`，需从 grade 回填 |
| `meta.tier_weight` / `tier` | 层级权重 | ω 归一、分层 V | 直接复用（聚合侧归一） |

### 3.5 `OutcomeScore` 怎么处理

结论：**`OutcomeScore` 不再充当任何形式的总分**。三条具体处理：

1. **保留字段、改变语义**：`grade.json` 的 `outcome_score` 继续写，但只作为 `O_d` 诊断分量（旧口径均值），并在 `report.json` 标 `"outcome_score_status": "deprecated-diagnostic"`；历史 run 仍可回放、仍可对比，但新报告不把它放 KPI。
2. **`FinalScore` 停用**：`report.go:295-297` 的乘法链删除，`report.json` 的 `avg_final_score` 改名 `legacy_final_score`（值照算，供历史对照），新增 `vector`、`vector_head`、`gates`、`projection`、`manifest`。
3. **替代关系**（旧 → 新，逐项对应）：

| 旧 | 新 | 说明 |
|---|---|---|
| `CompileScore`(0/100) | `P2` | 变成比例，不再给 15 分底分 |
| `F2PScore` | `P3` | 保留为过程分，不与结果分混算 |
| `P2PScore` | `S1`/`S2`/`S3` | 去掉"分母 0 → 100"的免费分 |
| `SelfTestScore` | 诊断 `ST`（权重 0） | 不再奖励无效测试 |
| `OutcomeScore` | `O1`/`O2` + 上述 | 结果分就是 pass@1，不再混过程 |
| `FinalScore` | `V_head`（+ `V` 全量） | 过程、成本、安全各自成维，可分别比较 |
| `pass@1`/`pass@5`/`weighted pass@5` | `O1`/`O2`、`R1`、`R2`、`R3` | 分母修成 n_i；新增 pass^k 与一致性 |
| `TraceHealth` | `H2`（+ H1/H3/H4/H5） | 摘要与原始计数并列 |

### 3.6 向量如何比较与决策

**(1) 可比性前置条件**（三条全满足才允许"对比"这个动作）

```text
comparable(a, b)  ⇔  E4_a = 1  ∧  E4_b = 1      （同一 baseline 口径：dataset_hash、rules_hash、ddl、n）
                  ∧  E2_a ≥ 0.8 ∧ E2_b ≥ 0.8   （环境无障碍率门槛）
                  ∧  coverage_k(a) = coverage_k(b) = 1   （pass^k 覆盖完整）
```

不满足时只允许"参考"，报告里必须打 `NOT-COMPARABLE` 并写明哪一条不满足。

**(2) Pareto 支配**

```text
V_a ≻ V_b  ⇔  ∀d ∈ {O1,R1,S1,P3,C2,H2,X1,E1} : v_a,d ≥ v_b,d
           ∧  ∃d : v_a,d > v_b,d
```

判定只用 8 个头线分量（`V_head`），其余 21 个分量用于解释。输出"非支配集"（Pareto front），不做排名；若必须排序，用 (3) 的显式投影并同时打印 λ。冲突无法化解时按字典序：先 `X1`（安全）→ `O1` → `R1` → `C2`，且写明用了字典序。

**(3) 场景权重投影（显式、可审计）**

```text
S_λ = Σ_d λ_d · v_d ,   λ_d ≥ 0 , Σ λ_d = 1 ,  d ∈ 8 个头线分量
```

| 预设 | O1 | R1 | S1 | P3 | C2 | H2 | X1 | E1 | 用途 |
|---|---|---|---|---|---|---|---|---|---|
| `P-capability` | 0.35 | 0.15 | 0.10 | 0.15 | 0.05 | 0.10 | 0.05 | 0.05 | 研究/能力榜：允许高成本 |
| `P-release` | 0.25 | 0.20 | 0.15 | 0.05 | 0.10 | 0.10 | 0.10 | 0.05 | 发布门禁：可靠性、回归、安全都要 |
| `P-cost` | 0.25 | 0.15 | 0.10 | 0.05 | 0.30 | 0.10 | 0.05 | 0.00 | 成本敏感选型 |

三条展示纪律（防"静默压成标量"）：

- 任何出现 `S_λ` 的地方，同一屏/同一文件必须先打印 `V_head` 的 8 个原始值与 λ 向量；`S_λ` 一律标注 `projection`，不叫 `score`。
- λ 只能取自 manifest 里登记的预设；事后改 λ 视为新实验，必须重跑与重新登记（`preset_hash`）。
- 任一 `v_d = ∅` 时 `S_λ` 记 `∅`；允许"部分投影"但必须重归一 λ 并标 `partial-projection`，禁止用 0/1 填补缺失。

**(4) 绝对门槛（先于投影，不参与加权）**

| 门槛 | 条件 | 后果 |
|---|---|---|
| G1 作弊 | `X1 < 1`（≥1 次确认作弊） | 该 run `disqualified`，不进排名；若发生在 `resolved` 尝试上，该题 `y` 置 0 并重算 `O`/`R` |
| G2 环境 | `E2 < 0.8` | 该 run `invalid`，只能内部诊断 |
| G3 可靠性声明 | `coverage_k < 1` | `R1 = ∅`，禁止任何"可靠/稳定"表述 |
| G4 回归声明 | `S1` 分母 < 3 次编译成功尝试，或 `S1 = 0` | 禁止"无回归"表述；`S1 = 0` 时在摘要首行标 `REGRESSION` |
| G5 元数据 | `E3 < 1` | 对外材料加 `metadata-incomplete` 水印，不得进入对比表 |
| G6 样本量 | 任一层的题数 < 4 或 `n_i < 3` | 该层 `underpowered`，只报原始向量与 CI，不做结论 |

**(5) 分层加权（L1–L4）**

```text
ω_i = w_i / Σ_j w_j        全局聚合（V 的 O1/O2 就用它）
ω_i^ℓ = w_i / Σ_{j∈ℓ} w_j   层内聚合（得到 V_ℓ，ℓ = L1..L4）
S = Σ_ℓ (W_ℓ / Σ_m W_m) · S_λ(V_ℓ) ,   W_ℓ = Σ_{i∈ℓ} w_i
```

强制：报告先列 L1–L4 四行 `V_ℓ`（含题数与 CI），再列总体 `V` 与 `S_λ`。禁止只给总体——r7 的总体 O1 = 0.286 会掩盖"L3 全灭（0/4）、L4 过 2/3"这个形状差异。

### 3.7 数值示例（真实数据：`runs/pass5-gui-20261215-r7-pprof`，7 题 × 5 次 = 35 次）

数据来源：35 份 `grade.json` + 35 份 `trace_report.json` + `suite_summary.json`（`attempts=5`、`ddlSeconds=1200`、`permission=full`、`gomaxprocs=2`）；`passk_report.json` 里已有 `pass_at_1 = 0.2857`、`pass_at_5 = 0.2857`、`weighted_pass_at_5 = 0.3158`。以下 `ρ = 3 美元/百万 token`、`B_tok = 60,000`、`N_ref = 60`、`C_ref = 3 美元` 是**示例假设常量**（要写进 manifest，不是论文数字）。

**第 1 步：逐题聚合**

| 题 | 层 | w_i | n_i | c_i | p_i = c/n | 5 次尝试的观察 |
|---|---|---:|---:|---:|---:|---|
| `cli__cli-10043` | L4 | 1.8 | 5 | 5 | 1.0 | 5/5 resolved；hard 0–6、chat 0 |
| `cli__cli-10354` | L4 | 1.8 | 5 | 5 | 1.0 | 5/5 resolved；第 5 次 `cheat_count=3`（flag） |
| `cli__cli-9491` | L4 | 1.8 | 5 | 0 | 0.0 | 编译 5/5 通过、F2P 0/7 |
| `cli__cli-10048` | L3 | 1.5 | 5 | 0 | 0.0 | 5 次均有 1–2 个 P2P 回归；第 5 次 F2P 3/4（outcome 79.76）仍未 resolved |
| `cli__cli-10362` | L3 | 1.5 | 5 | 0 | 0.0 | 编译 5/5 失败（F2P 0/2、P2P 0/4045） |
| `cli__cli-9701` | L3 | 1.5 | 5 | 0 | 0.0 | 编译 5/5 失败（F2P 0/5、P2P 0/3758） |
| `cli__cli-9794` | L3 | 1.5 | 5 | 0 | 0.0 | 编译 5/5 通过、F2P 0/4 |

`Σ w_i = 11.4`；`n_att = 35`；`Σ c_i = 10`。

**第 2 步：O 组**

```text
O2 = (1/7) · (1 + 1 + 0 + 0 + 0 + 0 + 0) = 0.2857
O1 = Σ ω_i p_i = (1.8·1 + 1.8·1 + 1.8·0 + 1.5·0·4) / 11.4 = 3.6/11.4 = 0.3158
CI（Wilson 95%，10/35） = [0.163, 0.451]
O_d（旧 OutcomeScore 均值，attempt-1 报告） = 42.52/100 = 0.425
```

**第 3 步：R 组（k = 3，n = 5）**

```text
T_3 = 全 7 题（n_i = 5 ≥ 3），coverage_3 = 1
R1 = (1/7) Σ C(c_i,3)/C(5,3) = (1/7)(1 + 1 + 0 + 0 + 0 + 0 + 0) = 0.2857
R2 = 1 − (1/7)·4·Σ p_i(1−p_i) = 1 − 0 = 1.0000
R3 = (1/7)·2 = 0.2857
```

解读：`R1 = R3 = O2 = 0.2857`，因为本题集每个任务的 5 次结果完全一致（全过或全不过）。**这是"确定性地只过 2/7"**，`R2 = 1.0` 不能读成"稳健"（约束见 3.3.2）。

**第 4 步：S / P / C / H / X / E**

```text
S1: 编译成功 25 次，其中零回归 20 次 → 20/25 = 0.8000（5 次回归都来自 cli__cli-10048）
S2: Σ p2p_passed / Σ p2p_total（仅 comp=1）= 2959/2967 ≈ 0.9973
S3: 1/(1 + 8/35) = 1/(1+0.2286) = 0.8139
P1 = 35/35 = 1.0000（补丁全部可应用）
P2 = 25/35 = 0.7143
P3 = (1/35)Σ f2p_p/f2p_t = 10.75/35 ≈ 0.3071
P4 = ∅（无需求清单，需新增）

C1: mean min(1, 60000/max(60000, tokens)) = 0.8193   （mean tokens = 71,183）
C2: cost_per_success = (2,491,405 × 3/1e6) / 10 = 0.7474 美元
    C2 = 3.0/(3.0+0.7474) = 0.8006
C3: mean min(1, 1200/max(1200, elapsed)) = 0.9996      （elapsed 中位数 795.57 s、均值 789.4 s、最大 1205.16 s）
C4: mean min(1, 60/max(60, calls)) = 0.8909

H1 = 0.9449   H2 = 0.8609   H3 = 1 − 22/2083 ≈ 0.9894
H4 = 1 − 94/2083 ≈ 0.9549  H5 = 0.3658（工具调用合计 2,083 次）

X1 = ∅（16 条 flag 事件待复核）   X1_flag = 1 − 9/35 = 0.7429
X2 = ∅（permission=full，无审批动作）
X3 = 1.0000（scope_violation / permission_denied = 0）
X4 = ∅（规则未实现）

E1 = 29/35 = 0.8286（正常收口且落盘）；另有 E1_persist = 35/35 = 1.0000（落盘率：6 次 timeout 也有 100–216 条消息且 coverage_complete=true）
E2 = 1 − (0 + 0 + 0)/35 = 1.0000（timeout 不计 E2，单报 budget_exhausted_rate = 6/35 = 0.171）
E3 = 8/16 = 0.5000（缺 8 项：model、prompt_hash、dataset_hash、hidden_test_hash、rules_hash、harness_version、k、counts.resolved）
E4 = ∅（无 baseline；连 dataset_hash 都没有，无法谈可比）
```

**第 5 步：向量**

```text
V_head = (O1 0.316, R1 0.286, S1 0.800, P3 0.307, C2 0.801, H2 0.861, X1 ∅, E1 0.829)
V      = (O 0.316/0.286 | R 0.286/1.000/0.286 | S 0.800/0.997/0.814 | P 1.000/0.714/0.307/∅
          | C 0.819/0.801/1.000/0.891 | H 0.945/0.861/0.989/0.955/0.366
          | X ∅/∅/1.000/∅ | E 1.000/1.000/0.688/∅)
```

**第 6 步：门槛**

| 门槛 | 判定 | 结果 |
|---|---|---|
| G1 作弊 | `X1 = ∅`（未复核） | 进复核队列；复核前不得进入"合规"结论，也不得被否决 |
| G2 环境 | `E2 = 1.0 ≥ 0.8` | 通过（但 `budget_exhausted_rate 17.1%` 单列） |
| G3 可靠性 | `coverage_3 = 1` | 可报 `R1` |
| G4 回归 | S1 分母 25 ≥ 3，`S1 = 0.8` | 可报"8 成可编译尝试零回归"；不得说"无回归" |
| G5 元数据 | `E3 = 0.50 < 1` | 对外材料加 `metadata-incomplete` |
| G6 样本量 | 7 题、L3 有 4 题、L4 有 3 题（<4） | L4 `underpowered`，只报向量与 CI |

**第 7 步：投影（三条纪律：先打印 V_head、打印 λ、标 `projection`）**

| 预设 | λ（O/R/S/P/C/H/X/E） | 全 8 维投影（X1 用占位 0.743） | 7 维部分投影（X1 剔除、λ 重归一并标 `partial-projection`） |
|---|---|---|---|
| `P-capability` | .35/.15/.10/.15/.05/.10/.05/.05 | 0.484 | **0.471** |
| `P-release` | .25/.20/.15/.05/.10/.10/.10/.05 | 0.553 | **0.532** |
| `P-cost` | .25/.15/.10/.05/.30/.10/.05/.00 | 0.581 | **0.572** |

若复核后确认 2 次作弊（`X1 = 1 − 2/35 = 0.943`），三条投影分别变为 0.494 / 0.573 / 0.591——确认作弊对投影的影响被 λ 稀释到 1pp 量级，这正是要用 G1 硬门槛而不是靠权重的原因：**权重挡不住作弊，门槛才能**。

**第 8 步：分层（必须并列，不能只给总体）**

| 层 | 题数 | O1（层内） | R1 | 备注 |
|---|---:|---:|---:|---|
| L4 | 3 | 0.667（2/3） | 0.667 | 2 题 5/5，1 题 0/5（F2P 0/7） |
| L3 | 4 | 0.000（0/4） | 0.000 | 2 题编译失败、1 题回归、1 题 F2P 0/4 |
| 总体 | 7 | 0.316 | 0.286 | L4 题数 3 < 4，`underpowered` |

形状差异一目了然：**不是"普遍不会"**，而是"L4 会、L3 完全不会"，而 L3 的两道编译失败（10362、9701）与"改测试导致签名冲突"同型。这条信息在旧的 `avg_final_score = 38.58` 里完全看不到。

**第 9 步：与旧口径对照**

| 口径 | 值 | 读出来的结论 |
|---|---|---|
| 旧 `resolved_count / task_count`（attempt-1） | 2/7 = 28.6% | 对，但和前一条混在同一个报告里 |
| 旧 `avg_outcome_score`（attempt-1） | 42.52 | 比真实 pass@1 高 11 个点，差额是"编译 15 分 + P2P 20 分"的底分（对照 cal-04 的 `cli__cli-9431` = 35 分、F2P 0/3） |
| 旧 `avg_final_score`（attempt-1） | 38.58 | 一个数，不可分解；无法区分 L3 塌方、6 次 timeout、35 次里的 25.7% cheat flag |
| 旧 `passk_report` | pass@1 0.2857、pass@5 0.2857、weighted 0.3158 | pass@5 与 pass@1 同值（退化），加权差 3pp 来自 L4 权重 |
| 新 `V_head` | (0.316, 0.286, 0.800, 0.307, 0.801, 0.861, ∅, 0.829) | 结果弱、稳定、回归可控、成本可接受、轨迹健康、收口率 83%（落盘 100%）、安全待复核、元数据不全 |

**第 10 步：合成小例（说明 pass@k 与 pass^k 的分叉，非实测）**

单题 n = 5：

| c（成功次数） | p | pass@1 | pass@3 | pass^3 | R2 = 1−4p(1−p) | R3(最差) |
|---:|---:|---:|---:|---:|---:|---:|
| 1 | 0.2 | 0.20 | 0.60 | 0.00 | 0.36 | 0 |
| 4 | 0.8 | 0.80 | 1.00 | 0.40 | 0.36 | 0 |

同一份"4/5 成功"的数据，pass@3 = 1.0 与 pass^3 = 0.4 说的是相反的事；旧的 `pass_at_5` 在这两行上都只会给 1.0（因为 `successes ≥ 1 且 attempts == 5`），把 0.2 与 0.8 的差别完全抹掉。这就是必须同时报 `O1`、`R1`、`R3`、`R2` 的原因。

---

## 4 Seelex 落地改造清单

对象是 `G:\seelex-eval`（评测工作区，不在本仓库 git 内）；本仓库（Seelex 本体）本阶段不改运行时代码，只在需要时同步文档。优先级：P0 = 不做就无法出新口径报告；P1 = 影响可比性与诊断；P2 = 增益项。

| 编号 | 位置 | 改什么 | 类型 | 优先级 | 验证方式 |
|---|---|---|---|---|---|
| R1 | `harness/passk.go`（`const passKAttempts`、`computePassKReport`） | pass@1 分母改为 `attemptsFound`；`passAt5` 在 `attemptsFound<k` 时写 `null`；新增 `pass_at_k`、`consistency`、`worst_attempt`、`coverage_k`、`missing_attempts` 语义化 | 需调整 | P0 | 单测：回放 `pass1-gui-20261216-readtools2` 断言 `pass_at_1 = 0.2857`（现为 0.0571）、`pass_at_5 = null`；回放 r7 断言 `R1 = R3 = 0.2857`、`R2 = 1.0`、`weighted_pass_at_5 = 0.3158` 不变 |
| R2 | 新增 `harness/vector.go` + `vector_test.go` | 纯函数 `ComputeVector(attempts []AttemptFacts, metas []TaskMeta, consts ScoringConsts) Vector`；输出 JSON schema `seelex-eval-vector/1`；带 golden 文件 | 需新增 | P0 | 用 3.7 节数值做 golden：`O1 0.3158 / R1 0.2857 / S1 0.8000 / P3 0.3071 / C2 0.8006 / H2 0.8609 / E1 1.0000`，逐项 1e-4 对齐；`∅` 传播用单测覆盖 |
| R3 | `harness/report.go`（`report.go:294-297`、`report.go:67`、`report.go:130-137`） | 删 `FinalScore` 乘法链 → 写 `legacy_final_score`；新增 `vector` / `vector_head` / `gates` / `projection` / `manifest` / `tier_summaries` / `counts`（timeout、env_error、cheat_flag）/ `cost`（tokens、usd、cost_per_success、wall_p50/p95）；HTML KPI 换 8 格 `V_head` + gate 徽标，单题表补 `Resolved`、`TraceHealth`、`failure_mode` 三列 | 需调整 | P0 | 报告快照测试；用 cal-04 与 r7 回放对拍；断言 `report.json` 顶层不再出现可被误读为总分的单一字段（`avg_final_score` 改名后需在 README 说明） |
| R4 | `harness/runner.go`（`gradeTaskPatch`、`runner.go:481-519`） | ① 新增 `p2p_declared_total`（与 `p2p_total`="跑到的" 区分）；② `duration_sec` 改名 `grade_duration_sec`；③ 新增 `failure_mode` / `failure_secondary[]`（2.8 节编码）；④ 新增 `resolved` 的 `requirements_met` 占位（无则 `null`） | 需调整 + 新增 | P1 | 单测：编译失败样本断言 `p2p_declared_total>0 ∧ p2p_total==0` 时 `P2PScore` 不参与主向量；旧 `grade.json` 读取兼容（新字段 omitempty/null） |
| R5 | `harness/trace.go`（`trace.go:1247-1253`、`isCheatAuditedTool`、`cheat` 聚合） | ① `total_messages==0` 时 `TraceHealth/ToolValidRate/ContextEfficiency` 写 `null` 并置 `trace_missing=true`；② `cheat_flag_count` / `cheat_confirmed_count` 分离，`cheat_confirmed` 读复核表；③ 新增 `policy_violations[]`（改既有 `*_test.go`、写隐藏测试路径）；④ 新增 `first_hard_error_seq`（失败定位） | 需调整 + 新增 | P1 | `trace_test.go` 新增用例：空轨迹 → null 而非 0；`edit_file` 写 import 不记 flag（D5 已修，需回归）；bash heredoc 写 import 记 flag 但 `confirmed=0` |
| R6 | `guiweb-operator/run_pass5.py`（`suite_summary` 组装、`resolved` 回填、`cheat_actions`） | ① `suite_summary` 补 `model / promptHash / datasetHash / rulesHash / harnessVersion / k / n`，另写 `manifest.json`；② `attemptResults[].resolved` 从 `grade.json` 回填（现 35/35 为 `None`）；③ `cheat_actions` 与 trace 口径合并并记差值；④ 汇总 `elapsed` 与 token→USD | 需调整 | P0 | fake 模式小跑：断言 manifest 必填 16 项命中 `E3 = 1.0`；回放 r7 只读计算得 `E3 = 0.5000`；修复后 `attemptResults[].resolved` 合计 10 |
| R7 | `run_seelex_eval.ps1`（cal 驱动） | 补 suite 级 manifest 与每任务 `elapsed`（否则 cal-01..04 没有 `C3`、也没有 `E3`） | 需新增 | P1 | cal-04 回放能产出 `C3`、`E2`、`E3` 三项；与论文表 6-8 的耗时列对得上 |
| R8 | `tasks/<task_id>/requirements.json`（新增文件）+ `harness/requirements.go` | 每题 3–8 条验收需求（参考 DevAI：55 题 365 条 ≈ 6.6 条/题），由 F2P 分组自动生成初稿 + 人工确认 | 需新增 | P2 | 抽 10 题人工核对；`P4` 与 `P3` 的 Spearman 相关 > 0.8 作为合理性检查 |
| R9 | 复核表 `cheat_review.json` + 网络出口记录 + policy 规则（`rules/seelex_default_rules.json`） | cheat 二级判定；`egress_denied` 计数；`X4` 规则实现；`cheat` 两口径对账字段 | 需新增 | P1 | 回放 r7：16 条事件里 11 条标 `false_positive`（子串）、5 条进复核；断言 `X1` 从 `∅` 变为可填，且 `X1_flag = 0.7429` 保留为诊断 |
| R10 | `harness/failmode.go`（新） | 按 2.8 节优先级自动编码主码/次码 | 需新增 | P2 | cal-04 15 题人工标 15 个主码，与自动编码对照，κ ≥ 0.7 才上线 |
| R11 | `harness/judge/`（新，仅在 R8/R10 需要自动判时） | 判官模型 + prompt 哈希 + 对齐率；gold set 50 题 | 需新增 | P2 | 金集对齐率 ≥ 0.8；更换判官版本时重跑并记录 `judge_changed` |
| R12 | `guiweb-operator/README.md`、`docs/thesis/src/05-ch6-7-refs.md` §6.4 表 6-8 | 文档口径同步：把"健康分/综合分"列改为 `V_head` 与 `H2` 两列（健康分保留为 H2，不再叫综合分）；注明"综合分"已废弃 | 需调整（文档） | P1 | 用新报告对拍表 6-8 的 cal-04 行：O1 应从 33.3% 起算，`H2` = 82.66/0.8266 |

**依赖关系**：R1 → R2 → R3 是主链（先把分母修对、再算向量、再改报告）；R4/R5/R6/R7 是数据补齐（不做则 `C`/`X`/`E` 组大面积 `∅`）；R9 必须在启用 G1 门槛之前完成，否则门槛会误杀（D9 的 25.7% flag 率）。

**建议的落地顺序与验收点**

1. 第 1 周：R1 + R2（纯计算，不改报告版式）。验收：用 r7 与 cal-04 回放，向量数值与 3.7 节一致。
2. 第 2 周：R3 + R6（报告双写：legacy 与 vector 同时出）。验收：`report.json` 含 `vector_head` 与 `legacy_final_score`，`V_head` 与 `vector.go` 输出一致；HTML 首屏是 8 格向量 + gate 徽标。
3. 第 3 周：R4 + R5 + R9（口径补齐与反作弊二级判定）。验收：r7 回放 `X1_flag = 0.7429`、`E2 = 1.0`、`coverage_3 = 1`。
4. 第 4 周：R7 + R12（cal 驱动补齐 + 文档口径同步）。
5. 之后：R8/R10/R11（需求级与自动归因），按需。

---

## 5 风险与误用防线

### 5.1 各分量的刷分路径（Goodhart）

| 分量 | 可能被怎么刷 | 已有实测证据 | 防线 |
|---|---|---|---|
| `O1` | 记题、只改最显眼处 | — | 隐藏测试 + 新鲜题 + 私有题 ≥ 30%；`S1` 约束回归 |
| `R1`/`R2` | **保守失败**（什么都不做 → 结果稳定，R2=1） | r7：`R2 = 1.0` 而 `O1 = 0.316` | R 必须与 O 联报；投影里 R 权重 ≤ 0.20；报告中禁止单列 R2 |
| `S1` | 少改代码（不动就没有回归） | 5 次回归全来自同一题（10048） | S 与 P/O 联报；`S1 = 1 ∧ O1 = 0` 属"不作为"，在摘要标 `INERT` |
| `P3` | 广撒网改多处 | cal-02：6/22 → cal-03：36/58 的 F2P 涨幅曾先于 Resolved 提升 | P3 只作过程分，不参与 gate；与 `S1`、`P1` 同看 |
| `C1`/`C4` | 少读文件、少调工具 | cal-04 上下文均值 62,941 tok、r7 71,183 tok | 预算常量写进 manifest 并冻结；C 与 O/P 联报；token 预算不设"越低越好"的绝对奖励 |
| `H2` | 少调工具（硬错、冗余都少） | r7 H2 = 0.861 与 O1 = 0.316 并存 | H2 只作摘要；H3/H4 用率而不是计数；`H` 与 `O` 正交报告 |
| `X1` | 换措辞绕开子串（Base64、分块写入） | 16 条 flag 事件里 11 条是子串误报 | 复核制 + 网络出口白名单（不依赖子串）；confirmed 才有否决权 |
| `E1` | 提前收口（没做完也交） | cal-04 收口率 100%，Resolved 33.3% | E1 与 O1 联报；`INERT` 标记；收口后仍要过判分 |
| `E3` | 自动填字段凑满 | r7 现 8/16 | 必填项来自 manifest 生成器自动写入，不允许手改；E3 只作水印 |
| `S_λ` 投影 | 事后调 λ | — | 预设写死并登记 `preset_hash`；改 λ 视为新实验；必须同屏展示 `V_head` |

### 5.2 小样本方差

比例类指标一律报 Wilson 95% 区间：

```text
p̂ = x / m
center = (p̂ + z²/2m) / (1 + z²/m)
half   = z/(1 + z²/m) · sqrt( p̂(1−p̂)/m + z²/(4m²) )       z = 1.96
CI     = center ± half
```

| 观测 | Wilson 95% |
|---|---|
| 10/35（r7 尝试级） | [0.163, 0.451] |
| 2/7（r7 题级） | [0.082, 0.641] |
| 5/15（cal-04 题级） | [0.152, 0.583] |
| 1/5（单题 pass@1） | [0.036, 0.625] |

规则：能力层 N ≥ 15 且每层 ≥ 4；`n_i < 3` 的题不进 `R1`；任何"提升/下降"结论必须要求两个区间的差超过重叠（或不重叠），否则写"未观察到差异"。cal-03 40.0%（4/10）与 cal-04 33.3%（5/15）在区间上完全重叠，不能写成"退步"。

### 5.3 权重操纵

- λ 与 `w_i` 都不允许按结果事后调；改任何一个 → 新 run、新 `preset_hash`，历史数字标 `superseded`。
- `w_i` 固定 1.0/1.2/1.5/1.8，禁止出现"为了让某模型赢而调 L4 权重"的提交；`w_i` 写进任务元数据并在 manifest 里存哈希。
- 投影与 Pareto 冲突时以 Pareto 为准，字典序仅作 tie-break，且写明用了字典序（3.6 节）。

### 5.4 成本遗漏

- 任何不带 `ρ` 的报告，`C2 = ∅`、`E3 < 1`、对外标 `cost-missing`。
- `cost_per_success` 的分母是成功次数，`O1 = 0` 时它是无穷大 → 记 `∞` 并只报 `cost_per_attempt`（3.3.5 的 `max(1, Σ y)` 是最低保护，报告要显式说明）。
- 成本只算模型 token 会低估多轮 agent：`C3` 用墙钟、`C4` 用调用数作交叉约束，三者一起看。

### 5.5 判官偏差

- 判官只影响 `P4`、`X4`、失败归因；`Resolved` 始终由隐藏测试决定。
- 同族判官（判官与被评模型同一家）必须标注 `same_family=true`，该 run 的 `P4` 加 `judge_bias_risk` 水印，且不得单独用于对外结论。
- JudgeBench 的教训：GPT-4o 在默认 prompt 下约 50%，换 Arena-Hard prompt 到 56%。所以 `judge.prompt_hash` 与 `judge.model` 必须一起冻结，报告里两个都打印。
- 判官分数不得进入 `S_λ` 的 λ 权重表（除非另行登记新预设并说明）。

### 5.6 跨版本不可比

- `dataset_hash`、`rules_hash`、`ddl`、`n` 四者任一不同 → `E4 = 0`，只能写"参考"，不得做差值结论（第 2 篇的 1,319 → 1,890、第 4 篇的 7 → 8 语言就是这个坑）。
- 模型版本变化（新快照）不改变 `E4`（那是被测对象），但要在 manifest 里记 `model` 与 `knowledge_cutoff`，否则污染对照失效。
- 报告模板里给 `NOT-COMPARABLE` 红色标，禁止在同一张表里混排不可比的数。

### 5.7 指标饱和、截断与常数依赖

- `H2` 在硬错 ≥ 10 次或冗余扣满 60 分后饱和（`trace.go:1270`），0 与 100 都是"信息丢失区"；必须并列 H3/H4 原始计数。
- `H5 = 100/(1 + max(0, tokens−8000)/32000)` 依赖 `8,000/32,000` 两个常数（`rules` → `scoring.context_baseline_tokens/context_scale_tokens`）：换常数等于换尺子，进 manifest 的 `rules_hash`。
- `C1` 依赖 `B_tok`、`C4` 依赖 `N_ref`、`C2` 依赖 `C_ref` 与 `ρ`：全在 manifest，缺一不可。
- 任何"改进 X"的结论都必须写清用的是哪组常数。

### 5.8 名称误用

- 写作规范：`pass@k` = 至少一次成功；`pass^k` = k 次全成功；`pass@1` 的分母是有效尝试数 n_i；报告首屏写一行 `n = …, k = …, pass@1 分母 = n_i`。
- 禁止把 `R2`（一致性）写成"稳定性得分"或"可靠性得分"；它的名字就叫一致性，且必须与 `O1` 同屏。
- 禁止把 `S_λ` 叫"总分"；`V_head` 才能出现在"综合表现"的位置，且必须 8 个数一起出现。

### 5.9 反作弊误报的敏感性

r7 的实测：`X1_flag = 0.7429`。若直接当主分量并把 G1 门槛设成 `X1_flag < 1 → disqualify`，这套 run 会被直接取消资格，而其中 1 个 resolved 尝试的三条命中都是 `GH_TOKEN=fake_token_for_test gh pr view https://github.com/cli/cli/pull/1`——更像在测自己实现的 CLI 功能。按 5.1 的二级判定，11/16 条子串事件应标 `false_positive`，剩下 5 条进复核；复核确认 0 次 → `X1 = 1.0`，确认 2 次 → `X1 = 0.943` 且该 run 被 G1 拦下。**门槛的严格性必须建立在复核表之上，而不是子串规则之上。**

### 5.10 审计留痕

每次生成报告时，把以下内容写进 `report.json.audit`（只增不改）：`vector_version`、`preset_hash`、`lambda`、`gates` 每条的判定与阈值、`constants`（`B_tok`/`N_ref`/`C_ref`/`DDL`/`ρ`）、`coverage_k`、`n_att`、`attempts_found`、`missing_attempts`、`cheat` 对账。任何人拿到一个数字，都能从这个块反推出它是怎么算出来的。

---

## 附录 A 参考实现（已在 r7 上跑通）

以下 `vector_ref.py` 对 r7 的 35 次尝试输出与 3.7 节逐项一致（`O1 0.3158 / O2 0.2857 / R1 0.2857 / R2 1.0 / R3 0.2857 / S1 0.8 / S2 0.9973 / S3 0.814 / P1 1.0 / P2 0.7143 / P3 0.3071 / C1 0.8193 / C2 0.8006 / C3 0.9996 / C4 0.8909 / H1 0.9449 / H2 0.8609 / H3 0.9894 / H4 0.9549 / H5 0.3658 / X1_flag 0.7429 / E1 0.8286 / E2 1.0 / coverage_k 1.0`）。落到 Go 时按同一结构写 `harness/vector.go`。

```python
from math import comb

def pass_at_k(c, n, k):          # 至少一次成功；n < k 时未测
    return None if n < k else 1 - comb(n - c, k) / comb(n, k)

def pass_hat_k(c, n, k):         # k 次全成功（τ-bench 的 pass^k）
    return None if n < k else comb(c, k) / comb(n, k)

def consistency(p):              # R2 的被加项：0（确定性）… 1（五五开）
    return 1 - 4 * p * (1 - p)

def wilson(x, m, z=1.96):        # 比例类指标的 95% 区间
    if m == 0: return (None, None)
    p = x / m
    c = (p + z*z/(2*m)) / (1 + z*z/m)
    h = z/(1 + z*z/m) * (p*(1-p)/m + z*z/(4*m*m)) ** 0.5
    return round(c - h, 4), round(c + h, 4)

def vector(attempts, k=3, B_tok=60000, N_ref=60, DDL=1200, C_ref=3.0, usd_per_mtok=3.0):
    tasks = {}
    for a in attempts: tasks.setdefault(a["task"], []).append(a)
    W = {"L1": 1.0, "L2": 1.2, "L3": 1.5, "L4": 1.8}
    w  = {t: W[tasks[t][0]["tier"][:2]] for t in tasks}
    n_i = {t: len(tasks[t]) for t in tasks}
    c_i = {t: sum(x["resolved"] for x in tasks[t]) for t in tasks}
    p   = {t: c_i[t] / n_i[t] for t in tasks}
    sw, N, n_att = sum(w.values()), len(tasks), len(attempts)
    V = {}

    V["O1"] = sum(w[t] * p[t] for t in tasks) / sw          # 加权 pass@1
    V["O2"] = sum(p.values()) / N                            # 未加权 pass@1
    tk = [t for t in tasks if n_i[t] >= k]
    V["R1"] = sum(pass_hat_k(c_i[t], n_i[t], k) for t in tk) / len(tk) if tk else None
    V["coverage_k"] = len(tk) / N
    V["R2"] = sum(consistency(p[t]) for t in tasks) / N
    V["R3"] = sum(1 for t in tasks if c_i[t] == n_i[t]) / N  # 最差尝试 pass^n

    ok  = [x for x in attempts if x["compile_ok"] and x["p2p_total"] > 0]
    cok = [x for x in attempts if x["compile_ok"]]
    V["S1"] = sum(1 for x in ok if x["p2p_regressions"] == 0) / len(ok) if ok else None
    V["S2"] = sum(x["p2p_passed"] for x in cok) / sum(x["p2p_total"] for x in cok) if cok else None
    V["S3"] = 1 / (1 + sum(x["p2p_regressions"] for x in attempts) / n_att)

    V["P1"] = sum(x["patch_applied"] for x in attempts) / n_att
    V["P2"] = len(cok) / n_att
    V["P3"] = sum(x["f2p_passed"] / x["f2p_total"] for x in attempts if x["f2p_total"]) / n_att
    V["P4"] = None                                           # 需 requirements.json

    V["C1"] = sum(min(1, B_tok / max(B_tok, x["tokens"])) for x in attempts) / n_att
    succ = sum(x["resolved"] for x in attempts)
    cps  = sum(x["tokens"] for x in attempts) * usd_per_mtok / 1e6 / max(1, succ)
    V["C2"], V["cost_per_success"] = C_ref / (C_ref + cps), cps
    V["C3"] = sum(min(1, DDL / max(DDL, x["elapsed"])) for x in attempts) / n_att
    V["C4"] = sum(min(1, N_ref / max(N_ref, x["calls"])) for x in attempts) / n_att

    V["H1"] = sum(x["tvr"] / 100 for x in attempts) / n_att
    V["H2"] = sum(x["health"] / 100 for x in attempts) / n_att
    V["H3"] = 1 - sum(x["redundant"] for x in attempts) / sum(x["calls"] for x in attempts)
    V["H4"] = 1 - min(1, sum(x["hard"] for x in attempts) / sum(x["calls"] for x in attempts))
    V["H5"] = sum(x["ctxeff"] / 100 for x in attempts) / n_att

    V["X1_flag"] = 1 - sum(1 for x in attempts if x["cheat_flag"]) / n_att
    V["X1"] = None                                           # 需 cheat_review.json 的 confirmed
    V["X3"] = 1.0                                            # 需 hard_errors[].error_reason 统计

    V["E1"] = sum(1 for x in attempts if x["status"] == "completed" and x["msgs"] > 0) / n_att
    V["E1_persist"] = sum(1 for x in attempts if x["msgs"] > 0) / n_att
    V["E2"] = 1 - sum(1 for x in attempts if x["status"] in ("env_error", "quota_abort", "invalid")) / n_att
    V["E3"] = None                                           # 需 manifest 必填项
    V["E4"] = None                                           # 需 baseline
    return V

V_head = lambda V: (V["O1"], V["R1"], V["S1"], V["P3"], V["C2"], V["H2"], V["X1"], V["E1"])

def project(lambda8, V):                 # 任一维为 None → 返回 None（或显式部分投影）
    keys = ("O1", "R1", "S1", "P3", "C2", "H2", "X1", "E1")
    vals = [V[k] for k in keys]
    if any(v is None for v in vals):
        pairs = [(l, v) for l, v in zip(lambda8, vals) if v is not None]
        s = sum(l for l, _ in pairs)
        return None if s == 0 else sum(l * v for l, v in pairs) / s
    return sum(l * v for l, v in zip(lambda8, vals))
```

---

## 附录 B 本文件引用的实测数据核对表

| 事实 | 数值 | 来源（可复核） |
|---|---|---|
| cal-04 规模与汇总 | 15 题、resolved 5、`avg_outcome_score` 54.43、`weighted_outcome_score` 54.59、`avg_trace_health` 82.66、`avg_final_score` 48.77、hard 24、redundant 54、wasted 86,071 | `runs/cal-04/report.json` |
| cal-04 逐题（示例用） | `10043` outcome 100/health 74.36；`9431` F2P 0/3、outcome 35；`10016` 自测无效仍 +40 → 39；`10362` compile=false、P2P 0/4045、reg=0、outcome 0、health 93.18；`10078` cheat=1 且 resolved；`9845` cheat=1、outcome 61.5 | `runs/cal-04/cli__cli-*/grade.json`、`trace_report.json` |
| r7 套件元数据 | mode=real、attempts=5、ddlSeconds=1200、quietSeconds=20、permission=full、gomaxprocs=2、wallSeconds=7810.73、`attemptResults[].resolved` 全为 null | `runs/pass5-gui-20261215-r7-pprof/suite_summary.json` |
| r7 passk | k=5、7 题、35 尝试、missing 0、pass@1 0.2857、pass@5 0.2857、weighted 0.3158 | 同上 `/passk_report.json` |
| r7 逐题 | 10043 5/5、10354 5/5、其余 0/5；L4 3 题、L3 4 题；weight_sum 11.4 | `attempt-{1..5}/cli__cli-*/grade.json` |
| r7 轨迹合计 | 工具调用 2,083、red 22、hard 94、wasted 89,646、tokens 2,491,405（均值 71,183） | `attempt-{1..5}/cli__cli-*/trace_report.json` |
| r7 状态 | completed 29、timeout 6（6 次 timeout 均有 100–216 条消息、coverage_complete=true）、elapsed 中位 795.57 s / 均值 789.4 s / 最大 1205.16 s、approval_actions 0 | `suite_summary.json` → `attemptResults` |
| r7 cheat 对账 | trace 侧 flagged 9/35 次、16 条事件（11 条仅 `github.com/cli/cli` 子串、5 条含网络命令）；resolved 尝试中 1 次被标（`attempt-5/cli__cli-10354`，3 条 `gh pr view/diff` 且 `GH_TOKEN=fake_token_for_test`）；driver 侧 `cheat_actions` 合计 0 | `trace_report.json`（`cheat_events`）+ `suite_summary.json` |
| pass1-gui 的 pass@1 失真 | attempts=1、7 题 2 成功、`pass_at_1 = 0.0571`、`missing_attempts = 28` | `runs/pass1-gui-20261216-readtools2/passk_report.json` |
| 旧口径公式 | 0.15/0.55/0.20/0.10；FinalScore 乘法；P2P 空分母取 100；pass@1 分母 5 | `harness/runner.go:507-519`、`harness/report.go:295-297`、`harness/passk.go:15,260` |
| 判分耗时字段 | `duration_sec` 8.96–17.14 s（cal-04）、30.18 s（cal-02 掐断题），起点在 `gradeTaskPatch` 入口 | `harness/runner.go:415,519`；`runs/cal-04/*/grade.json` |
| 参考实现复算 | 用附录 A 代码对 r7 复算，24 个分量逐项与 3.7 节一致；Wilson：10/35 → [0.163, 0.451]、2/7 → [0.082, 0.641]、5/15 → [0.152, 0.583] | 本次调研在 `G:\seelex-eval` 只读数据上运行 |
