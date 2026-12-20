# 单 Dot 复合工作区 × Worker Swarm 30 题 SWE pass@1 报告

> 日期：2026-12-20。运行拓扑：**1 个 hub + 1 个 Dot（atlas-dot）+ 30 个受管工作区 + Worker Agent swarm**。
> 前 4 题先以并发 4 验证链路，之后按用户指令上调为并发 8（含一次旧控制器遗留批次回收）。
> 证据根目录：评测工作区 `runs/dot-worker-one-dot-30swe-20261220/attempt-1/`。

## 1. 结果摘要

- 套件：`dot-worker-one-dot-30swe-20261220`（30 题：15 cli + 15 go-zero，attempt-1）
- 有效尝试：**30/30**（无额度中止、无 invalid）
- 解决：**10/30**
  - 解决题：`cli__cli-10043`、`cli__cli-10078`、`cli__cli-10354`、`cli__cli-9701`、`cli__cli-9938`、`zeromicro__go-zero-1783`、`1907`、`1969`、`2787`、`990`
  - 失败：20 题（多为 completed 但 F2P 未全过；`go-zero-990` 20 分钟 DDL timeout，但补丁已落盘且隐藏测试 4/4 通过，按 grade resolved=true 计入）
- 指标：
  - **Pass@1 = 10/30 = 0.3333**；Wilson 95% CI [0.1923, 0.5122]
  - **加权 Pass@1 = 0.3261**
  - 状态分布：completed 29 / timeout 1
- 与上一轮独立会话 pass@1（2026-12-19：10/29 = 0.3448，加权 0.3233）基本持平：换用单 Dot 复合工作区 + Worker swarm 调度后，任务成功率没有退化，验证了 Dot 统筹多工作区/派发 Worker 的路径可用。

### 逐题 grade

| 任务 | 状态 | resolved | F2P | P2P | patch bytes |
|---|---|---|---:|---:|---:|
| cli__cli-10016 | completed | false | 0/2 | 45/45 | 6890 |
| cli__cli-10043 | completed | **true** | 28/28 | 210/210 | 22165 |
| cli__cli-10048 | completed | false | 0/4 | 28/30 | 7921 |
| cli__cli-10078 | completed | **true** | 2/2 | 58/58 | 12501 |
| cli__cli-10158 | completed | false | 0/8 | 35/35 | 48192 |
| cli__cli-10354 | completed | **true** | 2/2 | 239/239 | 6763 |
| cli__cli-10362 | completed | false | 0/2 | 0/4045 | 16129 |
| cli__cli-10364 | completed | false | 0/2 | 13/13 | 4661 |
| cli__cli-10388 | completed | false | 0/1 | 145/145 | 1948 |
| cli__cli-9431 | completed | false | 0/3 | 20/20 | 3914 |
| cli__cli-9491 | completed | false | 0/7 | 20/20 | 3409 |
| cli__cli-9701 | completed | **true** | 5/5 | 79/79 | 7908 |
| cli__cli-9794 | completed | false | 0/4 | 90/90 | 3629 |
| cli__cli-9845 | completed | false | 3/10 | 10/10 | 9688 |
| cli__cli-9938 | completed | **true** | 1/1 | 38/38 | 4801 |
| zeromicro__go-zero-1456 | completed | false | 0/61 | 0/0 | 10862 |
| zeromicro__go-zero-1783 | completed | **true** | 83/83 | 196/196 | 7537 |
| zeromicro__go-zero-1821 | completed | false | 0/47 | 0/3 | 13540 |
| zeromicro__go-zero-1907 | completed | **true** | 29/29 | 82/82 | 3197 |
| zeromicro__go-zero-1964 | completed | false | 16/17 | 1/1 | 5245 |
| zeromicro__go-zero-1969 | completed | **true** | 1/1 | 289/289 | 3489 |
| zeromicro__go-zero-2032 | completed | false | 0/23 | 0/1 | 4930 |
| zeromicro__go-zero-2116 | completed | false | 0/31 | 0/15 | 0 |
| zeromicro__go-zero-2283 | completed | false | 0/22 | 0/1 | 5196 |
| zeromicro__go-zero-2363 | completed | false | 0/51 | 0/3 | 13486 |
| zeromicro__go-zero-2463 | completed | false | 0/96 | 0/4 | 8963 |
| zeromicro__go-zero-2537 | completed | false | 80/81 | 226/226 | 12477 |
| zeromicro__go-zero-2787 | completed | **true** | 53/53 | 3/3 | 9724 |
| zeromicro__go-zero-964 | completed | false | 0/52 | 0/1 | 10050 |
| zeromicro__go-zero-990 | timeout | **true** | 4/4 | 0/0 | 28601 |

机器可读汇总：`runs/dot-worker-one-dot-30swe-20261220/attempt-1/suite_summary.json`；逐题 `grade.json` 与 `guiweb_evidence/summary.json` 在各自任务目录。

## 2. 单 Dot 复合工作区与 Swarm 调度

- hub 只有一个；Dot 只有一个（`dot-3ddac8258d8ad6a5` 为后期 UI 验证实例；正式评测 Dot 为 `dot-803e3ecc53b457bb`，同一套数据根）。30 个工作区注册进同一个 hub，Dot 的 `project_map` 包含 30 个 workspace 路由。
- 批次记录（`finish_summary.json`）：
  - 并发 4 首批 4 题（10016/10043/10048/10078）全部 completed，patch 6890–22165B；
  - 旧控制器遗留的 4 题（10158/10354/10362/10364）被接管回收，全部 completed；
  - 并发 8 三批：8 题 892.5s、8 题 843.0s、6 题 1228.1s；
  - Dot 审批卡 `dot_dispatch_workers` 共 6 次；Worker 侧审批 0 次（UI 口径）。
- 链路验证：Dot 通过系统提示词里的工作区清单把任务映射到 `workspace_id`，一次 `dot_dispatch_workers` 派发多 Worker；Worker 以 `--role=worker` + Agent Profile 顶层进程运行，无父子拓扑，直接写回派工账本。

## 3. 内存门禁与 LRU 观察（重要发现）

### 3.1 GUI-Web 内存：未发现随 Worker 内容同步增长

门禁阈值：gui_web 增长 ≥30MB、Chrome 显示面增长 ≥40MB、每个新增 worker sessiond 的 GUI 斜率 ≥8MB、最短 60s；采样输出在 `attempt-1/one-dot-evidence/memory_gate_finish.jsonl`（以及切换前的 `memory_before_switch.jsonl` / `memory_gate.jsonl`）。

- 全程未触发门禁：`finish_summary.json` 的 `gate = null`。
- 首批并发 4：gui_web ≈61MB、Chrome ≈580–581MB、（8 个 worker 后）gui_web 39–65MB、Chrome 603–648MB；并发 8 后段（worker_n 10–19）gui_web 32–43MB、Chrome 449–600MB。
- 结论：**GUI-Web 内存不随 worker sessiond 数量/Worker 返回正文线性增长**，支持“Worker 内容不同步进 GUI”的设计；代码面也确认 GUI 观察者只订阅当前会话 + `@board` 元数据流，Worker 正文仅在 `jumpToWorkerSession` / 子页按需加载。

### 3.2 观测到的“sessiond 超过 12 个”根因：不是 LRU 失效，而是旧二进制的 Worker 审批泄漏

- 观测到 worker sessiond 峰值 16–19 个（外加 1 个 Dot master）。解析 hub 日志：
  - 当时 2 个在跑、**7 个挂着 `awaiting_approval`**、其余 4 个空闲（正好等于 `MaxLiveHosts=4`）。
  - 审批来源是 Worker 的 `chat-*` 续跑回合（后台作业终态触发）绕过了 `TeammateTurnRunner`，丢失 `WithDelegatedExecution`，于是 `job_close` / `edit_file` / `bash` 退化为普通会话判定并开出人工审批卡；审批挂起期间会话按设计属于 busy、不可淘汰。
- 修复已入库（提交 `9c84da42`）：Application 的 `chatStream` 唯一入口补回角色装配上下文（委派权限轴 + 插件装配 + Dot 语境），并新增续跑上下文回归测试。修复后 Worker 续跑回合不再开审批卡；真正空闲的 Worker 会按 `MaxLiveHosts=4` 被 LRU 淘汰（Dot master 自身按 C-3 设计 pinned，不在空闲容量内，故稳态上限 = 并发运行数 + 4 idle + 1 Dot master）。
- 这说明 LRU 容量判据本身工作正常：观测到的 12+ 是“忙碌审批卡占名额”而非“LRU 未淘汰空闲会话”。

## 4. 侧边栏 Web 展示面测试

证据目录：`runs/dot-worker-one-dot-30swe-20261220/attempt-1/sidebar-web-evidence/`（summary.json、realtime_summary.json、1600×1000 与 1280×800 截图）。

- 静态交互 30/30 PASS（`sidebar_web_test.py`）：
  1. 聊天页左侧会话侧栏：Worker 作为顶层会话出现并按工作区分组（4/4），无裸 session id，Dot master 不混入普通会话列表，无横向溢出；刷新后 Worker 行保留。
  2. 联系人页：Dot 立即显示，Worker 不进入联系人列表，无裸 id；Dot 状态徽标（已绑定/运行中/已钉住）与后端一致。
  3. Agent 工作台 Dots 页：1:1 私聊窗口可点击；Dot Dock 四页（群聊 Todo / Dot Todo / Worker 指针 / 专属记忆与 Dream）均渲染；Worker chip 与 Worker 指针显示「角色 + 工作区名 + 状态」，不再显示裸 `ws-*`（修复提交 `91806a82`）；点击 Worker 跳转到其会话并显示返回面包屑，点击面包屑回到 Dot 会话与 Dots 页。
  4. 1280×800 窄宽度无横向溢出，关键控件（设置/新增/输入框/发送/侧栏折叠）均在视口内；交互期间 console error 0、exception 0。
- 实时性：初测发现 `dot.board.worker_settled` 板级广播把业务 kind 当帧 kind 发送，被 Fanout 判为 `unknown push kind` 丢弃，导致右栏看板不实时刷新（侧栏会话行正常出现）；修复提交 `6587da44`（帧 kind 改 `board.event` + 载荷 kind，并补 dispatched/cancelled 事件与前端处理）。
- 修复后复测（`realtime_test.py`，同一页面不刷新，sentinel 校验无 reload）**5/5 PASS**：
  - 新 `dot_dispatch_workers` 派发 2 个 PAUSE_SLOW Worker，Dot Todo 看板立即出现新派发单与 2 个「在跑」Worker chip；
  - ~14s 后同一页面内自动变为「完成 / 待查阅 / 未读 2」，未发生 reload；
  - 聊天页左侧会话侧栏同时新增 2 个 Worker 顶层会话行；
  - 结论：Worker 完工/派发/刹停的实时看板刷新链路已打通，且不需要将 Worker 正文同步进 GUI。

## 5. 失败模式与待优化项

- 20 道未解决题中：
  - 多题为“有 patch 但 F2P 未命中”（0/N 或部分 N-1）：说明 Worker 能改代码/跑通本地自测，但在无隐藏测试反馈下难以命中精确行为；`go-zero-2537` 80/81、`go-zero-1964` 16/17、`cli-9845` 3/10 属接近通过。
  - `go-zero-2116` patch 为 0（Worker 未产出可评分改动）；`go-zero-990` 超时但 4/4 F2P 通过，提示后续可把单任务 DDL 与“超时后仍可收 patch 评分”解耦。
- 旧二进制下 Worker 审批泄漏导致 LRU 名额被占满（已修）；修复后应复跑一轮短任务验证稳态 sessiond 数量 ≈ 并发 + 4 + 1。
- 侧边栏展示修复（工作区名替代裸 ws-id、板级事件实时刷新）已随本次提交落地。

## 6. 复现与证据

- 评测脚本（仓库外评测工作区）：`<eval-root>/user-20261220-dot-worker/{finish_one_dot.py,continue_one_dot.py,batch_one_dot.py}`；侧边栏与 UI 证据脚本 `<eval-root>/guiweb-operator/{sidebar_web_test.py,realtime_test.py,ui_lab.py,ui_shots.py}`。
- 正式运行证据：`<eval-root>/runs/dot-worker-one-dot-30swe-20261220/attempt-1/`，含 `suite_summary.json`、`finish_summary.json`、`one-dot-evidence/`、逐题 `grade.json` / `model.patch` / `guiweb_evidence/`。
- UI 截图：仓库 `docs/pictures/`（Dot 页、联系人/资料卡、设置、子代理详情、插件页、Role 页、聊天页）。

## 7. 修复后 pass@3（software-engineering 插件）

> 日期：2026-12-20。前置修复：Skill 发现/激活 `dfe5d4c2`、Worker 插件选择与运行时激活 `3f1bb8eb`。
> 套件：`dot-worker-pass3-30swe-20261220`；单 hub + 单 Dot + 30 工作区；Worker `role_id=backend-coding`、`plugin=software-engineering`；并发 8（每组 ≤4 顺序派发）。

- **3 次独立 attempt × 30 题 = 90/90 有效评分**；每次 30/30 均为 completed（无 timeout / worker_failed / 无欠费）。
- **Attempt 结果**：
  - attempt-1：9/30 resolved，pass@1 = 0.3000，加权 = 0.2899
  - attempt-2：11/30 resolved，pass@1 = 0.3667，加权 = 0.3696
  - attempt-3：10/30 resolved，pass@1 = 0.3333，加权 = 0.3527
    （首次 attempt-3 在 18:19 遇到模型欠费 `quota_exhausted`，结果无效并归档到 `attempt-3-quota-invalid/`；充值后在 `attempt-3/` 重新跑完整套件）
- **汇总（`pass3_summary.json`）**：
  - **Pass@1 = 0.3333**，Weighted Pass@1 = **0.3374**
  - **Pass@3 = 0.4000（12/30 题至少 1 次解决）**，Weighted Pass@3 = **0.4058**
  - 分层 pass@3：L1 0.5000、L2 0.3333、L3 0.2500、L4 0.5714
- **逐题稳定性**：
  - 3/3 全过（6 题）：`cli-10043`、`cli-10354`、`cli-9938`、`go-zero-1783`、`go-zero-1907`、`go-zero-1969`
  - 2/3 通过（6 题）：`cli-10078`、`cli-10388`、`cli-9701`、`go-zero-1456`、`go-zero-2116`、`go-zero-2787`
  - 0/3（18 题）：其余任务
- 证据：`<eval-root>/runs/dot-worker-pass3-30swe-20261220/{attempt-1,attempt-2,attempt-3,pass3_summary.json}`；日志 `<eval-root>/user-20261220-dot-worker/pass3-attempt{1,2,3}.log`；无效 attempt 日志 `pass3-attempt3-quota-invalid.log`。
