# 其他 Coding Harness 的同类问题调研与 Seelex 特有成因分析

> 调研日期：2026-12-19。背景：Seelex 30 题 × pass@5 评测中，attempt-1 在 4 路并发下 28/30 正常收口；切到 10 路并发后 attempt-2～5 几乎全部超时（120 次尝试仅 6 次 completed），并伴随冷启动失败与额度耗尽。本文回答两个问题：①这类问题是否 Seelex 独有；②如果不是独有的，Seelex 的哪些实现/评测方式造成了本次“10 路塌方”。

## 一、结论先行

1. **不是 Seelex 独有的问题类别。** 并发资源争用导致墙钟超时要分失真、后台/异步子任务缺少端到端硬超时导致挂死、无头浏览器 GPU 进程被 CSS/rAF 动画打满 CPU、LLM/runtime 超时与限流——这四类失败在 SWE-bench 官方 harness、OpenHands、SWE-agent/SWE-ReX、Claude Code、Codex CLI 以及浏览器自动化工具中都有公开记录。
2. **本次 10 路塌方是“评测方式 + Seelex 运行时形态 + 资源过载”叠加的结果，不是 Seelex 单一内核 bug：**
   - **GUI-Web E2E 评测放大了成本**：每次尝试都要起一套 `seelex_gui_web + hub + sessiond + Chrome`，10 路就是 10 套；无头 Chrome 的 GPU 进程在实时流式渲染时单进程实测 ~90–100% 单核，10 个活动页先吃掉约 10 个核。隐藏 `#conversation` 渲染后该进程降到约 15%。
   - **后台作业等待模型与评估驱动的“busy”判定结合**：Seelex Agent 习惯用 `bash_bg` 跑 `go test`，在 10 路 CPU 争用下编译/测试变慢（出现 `命令超过硬上限 10m0s，进程树已终止（exit=124）`），而 `run_pass5.py` 的 `derive_busy_reasons()` 把 `asyncJobs/directJobs/activeWork` 中仍在 running 的后台作业也当成 busy，直到 20 分钟 DDL 才退出。很多尝试最终是“会话 idle、后台 job 仍 running”的超时。
   - **拆分拓扑的冷启动固定超时**：`gui-web` 等 hub 就绪 10s、GUI RPC（account/session/workspace）15s、workspace 绑定等待 60s 等硬阈值；CPU 被压满时偶发 `gui-web exited early (1): 板子在超时内没有就绪（等了 10s）` 与 `selector never visible`，触发 1–5 次 retry，形成“重试再占 CPU”的正反馈。本轮 resume2 日志里记录到 **83 次 startup infrastructure error**。
   - **8 线程机器跑 10 路重 Go 工程**：每路原始 `GOMAXPROCS=2`（10 路 = 20 个 Go 线程），即使降到 1 路 1 线程仍超过可用核；`go test` 编译 + 测试 + Chrome + hub/sessiond 一起争抢。SWE-bench 官方建议并发 `< min(0.75×CPU核数, 24)`（8 核约 ≤6），本轮 10 路超过了该上限。
   - **评测驱动/配置层因素**（不全是 Seelex 内核）：`run_pass5.py` 固定 20 分钟 DDL、不按资源使用情况自适应；把“后台作业仍在跑”当永久 busy；没有给每路设置硬 CPU 配额/绑核；10 路并发是本次实验配置的选择（用户后续确认 attempt-2～5 不计分）。

## 二、其他 Coding Harness / 评测体系中的公开同类问题

### 1. 并发/资源争用导致分数失真与超时

- **SWE-bench 官方**明确警告评测资源密集，建议 `--max_workers < min(0.75 * os.cpu_count(), 24)`；8 核约 6 路，超配只会变慢；评估卡住时首先建议降低并行 worker 数。  
  链接：[SWE-bench README](https://github.com/SWE-bench/SWE-bench/blob/main/README.md) · [SWE-bench Docs](https://swebench.com/SWE-bench/)
- **AI21 Labs 20 万次运行报告**：官方 SWE-bench 代码面向本地运行，直接上 K8s 扩容会因重复下载（429）和“资源争用与外部限流”出现显著失败率，需要把生成与判分解耦、共享实例级缓存。  
  链接：[Scaling Agentic Evaluation on SWE-bench](https://www.ai21.com/blog/scaling-agentic-evaluation-swe-bench)
- **OpenHands + Harbor 的 Docker 调度报告**：500 题 SWE-bench Verified，256 workers 反而比 128 慢；Docker daemon 在 300+ 容器过载、setup 时间放大 10–40 倍，形成无稳定平衡的正反馈。  
  链接：[Harbor local docker scheduling v2](https://github.com/thunderagent-org/thunderagent/blob/7ddc8610270e56d3b109eed8796b3a4360fc67c9/examples/datagen/harbor/docs/local-docker-scheduling-v2.md)
- **OpenHands 自身的超时问题**：大并发下 RemoteRuntime API 响应超过默认 10s，PR 调至 120s；另有一轮 SWE-bench 评测因不可配置的 3600s Conversation timeout 失败。  
  链接：[OpenHands PR #6518](https://github.com/OpenHands/OpenHands/pull/6518) · [OpenHands/benchmarks #418](https://github.com/OpenHands/benchmarks/issues/418)
- **harness 工程指南**：`--cpu-shares` 下“Agent A 的分数取决于 Agent B 是否恰好在编译”；墙钟超时是模型能力与基础设施速度的联合函数，需要资源地板/上限与隔离，不能把并发评测共享在同一台机器上。  
  链接：[harness-engineering-guide / eval-infrastructure](https://github.com/nexu-io/harness-engineering-guide/blob/main/guide/eval-infrastructure.md)
- **资源动力学论文**：SWE-bench 在并发下 CPU-bound，延迟随并发显著上升，且不同仓库测试套件的 CPU 需求方差很大。  
  链接：[Not All AI Agents Are Equal (arXiv:2609.19947v2)](https://arxiv.org/html/2609.19947v2)

### 2. 后台/异步任务、子代理、交互式命令挂死（缺端到端超时）

- **Claude Code**：父会话等待子代理工具执行时可能永久死锁（工具结果永不返回、无超时/熔断、7+ 小时无响应）；后续评论显示 Glob 结果丢失也会触发同一类父子通道死锁。  
  链接：[anthropics/claude-code #44783](https://github.com/anthropics/claude-code/issues/44783)
- **Codex CLI**：`multi_agent wait_agent/spawn_agent` 在控制面停顿时可阻塞约 7.5 小时（27,017s），`timeout_ms` 只包住内层状态等待、没有整工具端到端硬 deadline；另有 `close_agent` 等同类问题。  
  链接：[openai/codex #24951](https://github.com/openai/codex/issues/24951)
- **SWE-ReX / SWE-agent**：`subprocess.run()` 继承父进程 stdin，`cat > file.py` 之类命令在服务器/沙箱中永久挂起直到超时，修复为 `stdin=subprocess.DEVNULL`（PR #281）；`git log/show` 触发 pager（less）等待用户输入，300s 超时（#1204），基准配置需 `GIT_PAGER=cat`。  
  链接：[SWE-ReX PR #281](https://github.com/SWE-agent/SWE-ReX/pull/281) · [SWE-agent #1204](https://github.com/SWE-agent/SWE-agent/issues/1204)
- **DeepMind gbench SWE-bench-Live 评测说明**：SWE-ReX 的 bash 命令切分破坏非行尾 heredoc，使 shell 永远等待 heredoc 结束符直到 90 分钟命令上限；该问题“在 harness，不在模型”。另有 litellm 600s 静默上限导致长回合被放弃重采样。  
  链接：[gbench swe_bench_live.md](https://github.com/google-deepmind/gbench/blob/main/docs/evals/swe_bench_live.md)
- **OpenHands / NVIDIA**：OpenHands 存在隐藏 300s 默认 LLM timeout，配置 3600s 未透传；长生成被 `LLMTimeoutError` 打断。  
  链接：[NVIDIA Model-Optimizer PR #2094](https://github.com/NVIDIA/Model-Optimizer/pull/2094)

### 3. 无头浏览器 GPU 进程 / 动画占用 CPU

- **Playwright MCP**：无头 Chrome 的 `--type=gpu-process` 在 SwiftShader 上无渲染任务也空转，实测累计 975% CPU；根因之一是无头标签页被认为“可见”，`requestAnimationFrame`/CSS 动画不受后台节流。  
  链接：[microsoft/playwright-mcp #1568](https://github.com/microsoft/playwright-mcp/issues/1568) · [can1357/oh-my-pi #8246](https://github.com/can1357/oh-my-pi/issues/8246)
- 这对任何“浏览器 E2E 驱动 Agent GUI”的评测都成立；本轮 Seelex 每个活动尝试的 Chrome GPU 进程实测 ~90–100% 单核，正是同一机制在 Seelex Web UI 流式渲染 + 前端动画下的体现。

## 三、Seelex 侧的特定成因（与上面共性对照）

1. **GUI-Web E2E 是评测面，不是轻量 headless 协议面**：每个 attempt 独立一套 `seelex_gui_web/hub/sessiond/Chrome`，10 路并发时仅浏览器 GPU 进程就可能吃掉 8–10 核；即使把 `GOMAXPROCS` 降 1、启动并发降 2，也只能部分缓解。产品若要做大规模能力评测，应优先走无渲染面的 TUI/headless 或一个极简协议驱动，GUI Web 只保留小规模功能冒烟/端到端验收。
2. **`bash_bg` 作业与被动回填模型在过载下的放大**：agent 启动后台 `go test` 后结束回合等待 `job.finished` 回填；高并发编译变慢会让命令撞上 10 分钟硬上限（或长时间保持 running），评估驱动的“busy 原因”仍把它列为活跃；最终表现为“UI 已就绪、模型也给了阶段总结，但驱动一直等到 20 分钟 DDL 判 timeout”。这不是模型不会做（很多 timeout 尝试已留下非空 `model.patch`），而是等待/收口链路在过载下失效。
3. **拆分拓扑的固定小超时在资源饱和时变成故障源**：`gui-web` 等 hub 就绪 10s、split RPC 15s、workspace chip 60s 等对单机低并发是合理值，但 10 路并发 CPU 竞争下频繁触发，重试进一步叠高负载；本轮 resume2 日志 83 次 startup infrastructure error 与此一致。需要让这些阈值可配置、带退避重试并限制全局启动并发。
4. **评估驱动没有“资源配额 + 自适应超时”**：没有 cgroup/CPU pinning、没有按容器/进程组的硬 CPU 上限，没有区分“模型额度超时”与“本地编译排队超时”；DDL 固定 20 分钟且对全部并发一视同仁。对 8 逻辑核机器，10 路 Go 编译 + Chrome 渲染本身违反 SWE-bench 官方并发经验公式。
5. **额度边界**：attempt-1/990 重跑时触发 `HTTP 402 Insufficient Balance`，说明长跑评测也需要额度监控与提前止损（该题计为 invalid，不计入 pass@1）。

## 四、可落地的改进建议（按收益排序）

1. **能力评测默认并发 ≤ 4–6（8 逻辑核）并强制给每路 CPU 配额**；启动并发 ≤ 2；每路绑定独立 GOMAXPROCS/GOFLAGS/缓存目录，必要时 CPU pinning。
2. **GUI-Web 评测减渲染**：在自动化评测页注入样式隐藏 `#conversation` 渲染并停动画（实测 GPU 90%→15%），或改用 headless/无渲染协议面跑能力评测；给 Chrome 设置 GPU 进程 CPU 限额/看门狗。
3. **后台作业硬截止 + 回填超时**：所有 `bash_bg`/长期作业设置端到端 deadline；任务超时/被杀必须保证 `job.finished` 回填；评估驱动不要因 `background_job` 无限等待至 DDL，设置显式“后台作业宽限”（例如超过主命令预算 + 宽限即记 timeout 并诊断）。
4. **启动与 RPC 超时必须可配置并带退避**：hub 就绪/RPC/workspace 绑定超时在负载下自适应；启动失败重试设全局预算，避免重试风暴。
5. **评测协议分层**：能力（headless/TUI、4 路稳定）、功能冒烟（GUI Web、小规模）、回归用不同并发；超时/启动失败/额度失败与模型失败分列（对应 `agent-eval-improvement-and-vector-scoring.md` 的 E 组维度）。
6. **先做小规模资源基线**：固定 1/4/6/10 并发跑同一小题集，测墙钟、编译排队、GPU CPU、超时率，再决定正式并发；本次数据已证明 4 路 ≈ 28/30 正常、10 路 ≈ 6/120 正常（attempt-2～5 不计分）。

## 五、引用来源

- <https://github.com/SWE-bench/SWE-bench/blob/main/README.md>
- <https://swebench.com/SWE-bench/>
- <https://www.ai21.com/blog/scaling-agentic-evaluation-swe-bench>
- <https://github.com/thunderagent-org/thunderagent/blob/7ddc8610270e56d3b109eed8796b3a4360fc67c9/examples/datagen/harbor/docs/local-docker-scheduling-v2.md>
- <https://github.com/OpenHands/OpenHands/pull/6518>
- <https://github.com/OpenHands/benchmarks/issues/418>
- <https://github.com/NVIDIA/Model-Optimizer/pull/2094>
- <https://github.com/nexu-io/harness-engineering-guide/blob/main/guide/eval-infrastructure.md>
- <https://arxiv.org/html/2609.19947v2>
- <https://github.com/anthropics/claude-code/issues/44783>
- <https://github.com/openai/codex/issues/24951>
- <https://github.com/SWE-agent/SWE-ReX/pull/281>
- <https://github.com/SWE-agent/SWE-agent/issues/1204>
- <https://github.com/google-deepmind/gbench/blob/main/docs/evals/swe_bench_live.md>
- <https://github.com/microsoft/playwright-mcp/issues/1568>
- <https://github.com/can1357/oh-my-pi/issues/8246>
