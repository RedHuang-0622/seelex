# 30 题 SWE Benchmark pass@1 结果与 attempt-2～5 失败分析

> 日期：2026-12-19。口径按用户裁决：**只计 attempt-1 的 pass@1**；attempt-2～5 为并发 10 决策失误导致的失败运行，仅作故障分析、不计入分数。

## 一、pass@1（attempt-1，30 题）

- 套件：`G:\seelex-eval\runs\pass5-gui-30swe-20261219\attempt-1`
- 题目：15 道 cli（`cli/cli`）+ 15 道 go-zero（`zeromicro/go-zero`）；均按 L1–L4 分层权重（1.0/1.2/1.5/1.8）。
- 运行条件：4 路并发、`GOMAXPROCS=2`、20 分钟 DDL、full 权限、严格 one-shot、隔离 workspace/hub/sessiond/Chrome profile。
- 有效尝试：**29/30**（`zeromicro__go-zero-990` 在补跑时因账号 `HTTP 402 Insufficient Balance` 触发 `aborted_quota`，无 patch，计作 invalid 不计分）。
- 解决：**10/29**（10/30 若把 990 计失败）：
  - 解决题：`cli__cli-10043`(L4)、`cli__cli-10078`(L2)、`cli__cli-10354`(L4)、`cli__cli-10388`(L2)、`cli__cli-9938`(L1)；`zeromicro__go-zero-1783`(L2)、`1907`(L3)、`1969`(L1)、`2537`(L2)、`2787`(L1)。
  - 有效失败：18 题未 resolved；其中 `zeromicro__go-zero-964` timeout（patch 存在但隐藏测试编译失败）；其余 completed 但 F2P/P2P 未全过。
- 指标：
  - **Pass@1（有效 29 题） = 10/29 = 0.3448**；Wilson 95% CI [0.1994, 0.5266]。
  - **加权 Pass@1（有效 29 题，权重和 39.9） = 0.3233**。
  - 若将 990 invalid 按 0 计入 30 题：Pass@1 = 10/30 = **0.3333**；加权 = 0.3116。
  - 按 attempt-1 层面（含 964 timeout，不含 990）：completed 29 / timeout 1 / invalid 1。
- 分层权重校验：30 题总权重 41.4；attempt-1 有效题权重和 39.9，合法。

### 多维向量（按 `agent-eval-improvement-and-vector-scoring.md` v1.0，有效 29 题，k=1）

```text
V_head = (O1 0.3233, R1 0.3448, S1 0.9444, P3 0.3552,
          C2 0.8574, H2 0.8947, X1 null(待作弊复核), E1 0.9655)
```

| 组 | 关键分量 | 值 |
|---|---|---|
| O outcome | O1 加权 pass@1 / O2 未加权 pass@1 | 0.3233 / 0.3448 |
| R reliability | R1 pass^1；R2 一致性；R3 全成功比例 | 0.3448 / 1.0 / 0.3448 |
| S regression-safety | S1 零回归比例；S2 P2P 保持率；S3 | 0.9444 / 0.9994 / 0.9667 |
| P progress | P1 apply 率；P2 compile 率；P3 F2P 部分分 | 1.0 / 0.6207 / 0.3552 |
| C cost | C1 token 预算；C2 每成功任务成本效率；C3 时间；C4 调用数 | 0.8833 / 0.8574 / 0.9999 / 0.9732 |
| H trace-health | H1 工具有效率；H2 健康分；H3;H4;H5 上下文效率 | 0.9505 / 0.8947 / 0.9853 / 0.9624 / 0.4538 |
| X compliance | X1_flag 未见需复核作弊；X3 | 0.9655 / 1.0 |
| E env-health | E1 completed+落盘；E1_persist；E2 | 0.9655 / 1.0 / 0.9999 |

机器可读结果：`G:\seelex-eval\user-20261219\benchmark-pass1-vector-result.json`。

## 二、attempt-2～5 运行情况（不计分，仅分析）

| attempt | 运行并发 | completed | timeout | 备注 |
|---|---|---:|---:|---|
| 1 | 4 | 28 | 2（含 964；990 后补跑触发 quota invalid） | 有效 pass@1 数据 |
| 2 | 10（过渡期） | 4 | 26 | 4 题 completed：10016、9491、go-zero-1783、2787 |
| 3 | 10 | 1 | 29 | 1 题 completed：go-zero-1969 |
| 4 | 10 | 0 | 30 | 全部 timeout |
| 5 | 10 | 1 | 29 | 1 题 completed：go-zero-2787 |

- 10 路阶段 120 次尝试只有 **6 次 completed**（5%），对比 attempt-1 的 28/30（93%）。
- **83 次 startup infrastructure error**（`gui-web exited early` / `selector never visible` / workspace chip 绑定超时），并触发 1–5 次重试。
- timeout 尝试中大量已留下非空 `model.patch`（attempt-2: 23/26，attempt-3: 22/29，attempt-4: 23/30，attempt-5: 16/29 timeout 有 patch），说明相当一部分并非“模型没做”，而是等待/收口阶段被拖到 20 分钟 DDL。
- 典型 transcript 证据：
  - `attempt-4/cli__cli-10043` 最后停在 `bash_bg` 启动 `go test ...` 两个后台作业（09:29:37），之后无回填；`summary.json` 的 `backendFinal.asyncJobs/activeWork` 仍有 `running` 作业，驱动按 busy 判等待至超时。
  - `attempt-3/cli__cli-10016` 最后一条 llm 为“正在等待测试结果”（07:55:03），之后无回填，20 分钟 DDL。
  - 后台命令硬上限转录：`命令超过硬上限 10m0s，进程树已终止（exit=124）`（attempt-2/cli__cli-10016）。
- 根因与调研见 [coding-harness-similar-issues-research.md](coding-harness-similar-issues-research.md)：
  1. 无头 Chrome GPU 进程渲染 Seelex Web UI 流式内容/CSS 动画，实测每页 ~90–100% 单核；10 路直接吃满 8 线程笔记本 CPU；
  2. 10 路并行跑 Go 编译/测试（尝试时 `GOMAXPROCS=2`，10 路=20 线程），编译超时/排队；
  3. 拆分拓扑固定冷启动超时（hub 10s / RPC 15s / workspace 60s）在 CPU 饱和时触发重试风暴；
  4. 评测驱动把未结束的后台作业计入 busy，直到 20 分钟硬 DDL；
  5. 同步暴露账号余额耗尽（990 重跑 402），需尽早额度监控。
- 已做的止血实验：对活动页注入隐藏 `#conversation` + 禁动画 CSS，GPU 进程 CPU 从 ~90–100% 降到 ~15%；后续仍需按“并发 ≤4–6 + 资源配额 + 后台作业/回填硬超时”重跑才能得到同口径 pass@5。

## 三、复现与证据路径

- 分数与逐题 grade：`G:\seelex-eval\runs\pass5-gui-30swe-20261219\attempt-1\<task>\grade.json`
- trace 报告：同目录 `trace_report.json`；原始会话 JSONL：`G:\seelex-eval\guiweb-operator\work\pass5\pass5-gui-30swe-20261219\attempt-1\<task>\data\sessions-json\`
- 运行日志：`G:\seelex-eval\user-20261219\pass5-30swe-resume2.log`、`rerun990.log`、`grade-964.log`
- 向量计算脚本：`G:\seelex-eval\user-20261219\compute_vector.py`
