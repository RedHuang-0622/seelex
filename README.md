# Seelex

Seelex 是本机运行的个人 agent，也是一层软件工程智能体运行时。它接你自己的模型账号（OpenAI 兼容端点，含 DeepSeek），在一个看板里管理目标、进度与证据；需要操作桌面时通过 computer use 执行，输入注入类动作默认逐次审批。

一条会话绑定一个项目根、一个权限档与一个审批队列，可以并行运行。长任务按里程碑与工作项拆开，每个工作项有独立会话与独立 git worktree。进程崩溃后新宿主可以接管，接管前把被打断的回合补写为中断事实。

设计与实测见论文《基于大语言模型的软件工程智能体运行时框架的设计与实现》（[docs/thesis](docs/thesis/README.md)）。机制细节、状态机、性能历史基线在[工程档案](docs/arch/engineering-deep-dive.md)。

[![CI](https://img.shields.io/github/actions/workflow/status/RedHuang-0622/seelex/ci.yml?style=flat-square&label=CI&logo=github)](https://github.com/RedHuang-0622/seelex/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.26.1%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-2ea44f?style=flat-square)](LICENSE)
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS-6f42c1?style=flat-square)](https://github.com/RedHuang-0622/seelex/releases)
[![Status](https://img.shields.io/badge/Status-Developer%20Alpha-f59e0b?style=flat-square)](#已知边界)

[English README](README_EN.md)

## 解决的问题

模型能读写代码之后，有四件事仍然要由运行时承担：

- 工具参数不可信。模型可能生成越界路径或危险命令，需要在执行前拒绝，而不是靠提示词约束。
- 长任务会断。窗口关闭、进程被杀、机器重启之后，未完成的回合与后台作业需要能续上，且时间线不能伪造。
- 上下文会涨。每轮重新拼装提示词会让前缀缓存频繁失效，粗暴截断还会拆散工具调用与结果配对。
- 完成没有判据。模型自己宣布完成时，缺少验收条件、证据与第二方评审。

## 机制

### 执行边界

每次工具调用依次经过工具可见性、参数校验、项目路径校验、主体与路由组判定、会话档位裁剪。路径校验把目标解析为绝对路径并逐段消解符号链接，越界请求在进入权限判定之前就被拒绝；`full` 档只跳过 `ask` 规则，不覆盖显式 `deny`。

执行隔离交给操作系统原语：Windows 用 AppContainer 或受限令牌加 Job Object，Linux 用 bubblewrap，macOS 用 Seatbelt。规格里声明档位（`off` / `cwd_gate` / `strict`）、网络策略、可读写根与资源上限；`strict` 所要求的能力缺失时拒绝启动，不降级为裸进程。出厂默认档位是 `cwd_gate`。

### 会话写权与恢复

前端、控制板（hub）与会话宿主（sessiond）分进程运行。控制板独占索引、路由、租约与事件扇出；会话宿主是会话正文与持久化的唯一写者。单会话至多一个写者，由 30 秒租约与单调纪元仲裁：租约到期作为崩溃判据，主动断连即时释放；新宿主接管时纪元加一，旧宿主复活后的写入被存储层拒绝。发放注册回执之前，控制板先幂等补写上一任未收口回合的中断事实，因此会话序号在崩溃前后连续。

事件是主通道，快照只用于首载、切换会话、重连与回合终局对账。序号缺口优先走窗口重放，超窗时显式重同步；慢消费者收到缺口帧，不会被静默丢帧。驻留状态与会话列表是两套状态：淘汰只改变执行驻留，不删除会话行；空闲时长本身不触发淘汰。

### 上下文预算

单轮装配先扣输出预留与 12.5% 安全余量，再拼稳定前缀、近期原文窗口与尾部帧。窗口外历史压成可按行号读回的压缩帧，超大工具结果归档为 `result_ref` 引用，工具调用与结果保持成对完整。

已发出的前缀字节只允许移动指针或整体换帧，不在原址重渲染；记忆与工具目录在纪元滚动时选择一次，之后的变化只在尾部追加。被动压缩改为后台只读制备、下一回合边界按行号原子兑换，版本漂移时丢弃；压缩失败只留痕，不改写上下文，也不中断会话。

### 任务编排

长任务以 Goal 为聚合根，计划由里程碑屏障与工作项 DAG 构成：里程碑按依赖串行，工作项在阶段内按无环依赖并行。每个工作项绑定一条独立会话与一个独立 git worktree，派发时冻结 Agent Profile（系统提示词、领域插件、沙箱预算），派发深度上限一层，禁止嵌套。

后台作业面统一走一套非阻塞契约：派发只返回句柄、绝不阻塞等待，结果按句柄消费式取回。`bash_bg` / `read_batch` 产出 `bt-*` 句柄，`session_spawn` 派生独立常驻子会话；两者共用同一套管理动词 `job_list` / `job_output` / `job_send` / `job_close`（另有 `job_kill` 用于终止），终态经 `job.finished` 事件自动回填并唤醒空闲父会话；串行 `bash` 拒绝超过 2 分钟的 `timeout`，把长命令分流到后台。子代理执行完进入审查期，上下文与工作树保留，验收通过后才合并、解锁下游并回收资源；验收失败保留现场供重派。

### 完成裁决

会话级目标栈承载目标、验收条件与进展。执行侧的完成声明由独立上下文中的裁决角色评审，裁决以指令回投执行侧；低风险审批它可以代答，高风险转人工；执行侧不等待裁决侧，超时或限流按判负或转人工处理，每次状态变更写入追加式账本。整队作业由 `goal_close` 收口，目标由 `goal_done` 收口；存在未终态派发时，`goal_done` 默认拒绝，强制收口需要显式 `force`。

### 桌面操作

computer use 提供 11 个工具：截屏、窗口枚举、可滚动面板识别、聚焦、点击、移动、拖拽、滚动、输入、按键、等待。截屏按内容寻址写入会话媒体分区，以引用随下一次请求送入，同一张图只送一次。

门控分四层：平台支持情况、`SEELEX_COMPUTER_USE` 总开关、`config/seele.yaml` 的逐条 allow/ask/deny、子代理可见性裁剪（子代理只有只读观察类工具，键鼠注入与窗口聚焦不可见）。

### 扩展与模型

Plugin 切换按构候选、校验、原子提交、发布执行，任一步失败整体回滚；Skill 以 `<skill>/SKILL.md` 目录分发；MCP 服务冷启动登记、按需加载，工具可见性按请求级快照传入运行时。`agents/` 提供 23 个跨领域 Agent Profile，派发时装配一到三个领域插件。

模型账号按 agent / subagent / goalplan 角色入池，流式请求把租约保持到 EOF；Plan 分支用角色与分支 ID 的确定性哈希选路，也可以用显式账号绑定固定。

### 前端与存储

TUI（Bubble Tea）、桌面 GUI（Wails/WebView）、headless 回环 RPC 与诊断控制台共享同一 Application 装配与驱动协议，前端只保存视图与输入。

持久化用 JSON v8：按项目与会话分区，消息行分片只追加，模块 head 在新数据完整写入后原子发布；媒体按内容哈希寻址。SQLite、PostgreSQL、Redis 的枚举值保留用于显式退役错误，新后端待按接口重写。

## 实测数据

三组数据均来自本仓库台架，原始结论与复跑条件见论文第 6 章。

### Multi-SWE-bench Go（`cli/cli`）四轮并发盲测

口径：本地台架自测，不是官方榜单提交。15 题按 L1–L4 分层，15 路并发，单题 20 分钟硬截止，严格单次自主回合（无人工提示、无重采样），每题独占控制板、会话宿主、命名管道、存储与工作区，联网搜索强制拦截。

| 指标 | 第一轮（6 题） | 优化后（15 题） |
|---|---:|---:|
| 正常收口且轨迹完整落盘 | 0.0%（0/6） | **100.0%（15/15）** |
| 隐藏测试编译通过 | 66.7%（4/6） | **86.7%（13/15）** |
| P2P 回归 | — | **0 / 964** |
| 平均健康分 | 0.0 | **82.7** |
| 临时脚本残留 | 5 个 `.py` | 0 |

四轮迭代没有更换模型，改的是运行时行为：移除后台作业的阻塞轮询、给文件读取加前置字节上限、编辑时归一化行尾并在写回时还原、中断退场时把草稿原子落盘。官方严格二值 Pass@1 为 33.3%（10 题子集 40.0%），L4 跨层重构 66.7%（2/3）。

### 上下文与延迟

| 指标 | 早期单进程 | 当前分进程 |
|---|---:|---:|
| 跨轮前缀复用率 | 80.5% | **98.3%–99.4%** |
| 对话延迟 P50 / P95 | 3.71 s / 13.07 s | **1.84 s / 2.62 s** |
| 工具调用 P50 / P95 | 4.30 s / 16.31 s | 3.53 s / 4.52 s |
| 串行 warm 吞吐 | 0.288 req/s | 0.542 req/s |
| 并发 2×2 吞吐 | 0.269 req/s | 1.068 req/s |

端到端首词元 TTFT 的 P50 / P95 为 2.61 s / 3.57 s，控制板受理延迟中位数 0.7 ms。另外三条本地热链路（多会话持久化读路径、流式回合快照投影、插件与 Skill 目录加载）经剖析调优，耗时与堆分配下降 70%–99%，`-race` 下无竞态。

### 规模与测试

226 个 Go 包，1 338 个非测试源文件，1 481 个测试文件。干净检出（提交 `5715c069`）下 189 个含测试的包全部通过，全仓语句覆盖率 56.9%；底层的项目与工作区 82.8%、决策面与账本 79.9%、插件与协议 74.2%、持久化 73.6%，终端界面 46.4%。开发历时 17 周、8 个里程碑、2 208 次提交。

## 已知边界

- Developer Alpha：CLI、配置字段与持久化 schema 仍可能调整。
- TUI 是默认入口；GUI 依赖平台 WebView，属 Alpha，真实 WebView E2E 未作为发布门禁。
- 覆盖率偏低：全仓 56.9%，终端界面 46.4%。
- 沙箱默认档位是 `cwd_gate`；三平台 `strict` 能力基线不齐，远端 microVM provider 未实装。
- 运行限定本机多进程，跨节点调度与跨机接管未实现。
- 编排由提示词驱动而不是框架级席位调度：派活的是主代理的 `session_spawn`（子会话经 `job_*` 四动词管理、默认独占隔离 `git worktree`），父子关系落盘在 `metadata/session_topology.json` 与 `guide.json` 两侧，深度限两层。
- 未与外部系统在同一模型 API 下做过同口径 A/B 对照。
- 本地部署依赖宿主机在线；公网 IM 网关适配器未实装。
- 单条工具输出超过 8000 字符时，GUI 快照只保留预览，完整内容经 `result_ref` 读回。
- 后台作业面出厂常驻开，作业面与派生活动的工具 schema 每轮都在工具面上；`async_exec.enabled: false` 可整块收回。

需要稳定 API 或无人值守生产服务时，请先审阅对应模块 README、测试与变更记录。

## 安装与运行

### 前置

Go 1.26.1+、一个支持流式与工具调用的 OpenAI 兼容 Chat Completions 端点、Git。

`plugins/` 是随发布包分发的内容，不入库（`.gitignore` 中的 `/plugins/`），仓库只保留加载器与契约。克隆后从发布包或安装目录把 `plugins/` 放到仓库根，插件能力才完整。缺这个目录时程序以零插件启动，加载器会报告没有插件根，读真实插件根的用例被守卫跳过。收编外来插件包走 `docs/arch` 的插件契约评审。

### 配置账号

~~~bash
git clone https://github.com/RedHuang-0622/seelex.git
cd seelex
cp config/accounts.example.yaml config/accounts.yaml
~~~

~~~yaml
defaults:
  provider: openai
  max_tokens: 8192
  temperature: 0

roles:
  agent:
    - model: your-model
      base_url: https://your-openai-compatible-endpoint/v1
      api_key: replace-with-your-api-key
  subagent:
    - model: your-subagent-model
      base_url: https://your-openai-compatible-endpoint/v1
      api_key: replace-with-your-api-key
~~~

`config/accounts.yaml` 已被 Git 忽略。DeepSeek 同样使用 `provider: openai` 加 `base_url: https://api.deepseek.com`。账号档只放凭据与逐账号模型参数；上下文窗口是运行配置，位于 `config/seelex.yaml` 的 `limits.context_window`（出厂 400000，`0` 表示不覆盖）。

### 产物与运行

仓库根没有 `main` 包，每个产物从自己的组合根构建。

| 产物 | 组合根 | 构建标签 |
|---|---|---|
| `seelex.exe`（TUI 前端 + split 栈） | `infra/tui` | `-tags tui` |
| `seelex_gui.exe`（桌面 GUI） | `infra/gui` | `-tags gui,desktop,production` |
| `seelex-hub.exe` / `seelex-sessiond.exe` | `infra/hub` / `infra/sessiond` | 无 |

~~~bash
go run -tags tui ./infra/tui
go build -o seelex_tui ./infra/tui && ./seelex_tui
go run -tags "gui,desktop,production" ./infra/gui -frontend gui
~~~

Linux GUI 是 cgo + GTK3 + WebKit2GTK 产物，走 `scripts/build-linux-gui.sh`（Docker、`--native`、`--pack-only`，ABI 用 `--webkit 41` 切换）。

不接真实模型也能验证：

~~~bash
go test ./... -count=1 -timeout=120s
go build ./...
gofmt -l . && go vet ./...
go build -tags "gui,desktop,production" ./...
~~~

### 常用参数

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-frontend` | `tui` | `tui` / `gui` / `headless` / `backend` |
| `-store` | `.seelex/sessions` | 会话持久化路径 |
| `-plugins` | — | Plugin 根，逗号分隔可多根。留空时依次尝试 `$SEELEX_PLUGINS`、`<exe>/plugins`、`<exe>/../plugins`、`plugins`(CWD)，多根 first-wins；一个插件都没加载到时拒绝启动 |
| `-permission` | `manual` | 进程默认档位 `manual` / `edit` / `auto` / `full`；会话内可单独切换，`full_access` 等价于 `full` |
| `-version` | — | 输出版本并退出 |

危险命令（`rm -rf` 根目录、`dd if=* of=*`、`mkfs*`）在任何档位下都被硬拦；`full` 与 `auto` 仅用于明确受控的工作区，且不放宽子代理与员工的权限边界。

### 图标

| 类别 | 对象 | 运行期可换 | 换法 |
|---|---|---|---|
| A 类（链接期） | exe 自身图标 | 否（Windows 只能在链接期经 `.rc` / `.syso` 注入） | 改品牌源图 `gui/icons/seelex-logo.png`，跑 `scripts/make-icon.sh`，重新构建 |
| B 类（运行期） | 托盘图标、前端品牌图与主题 | 是 | 在 `<exe>/icons/` 下放 `tray.ico`；或用 `$SEELEX_ICON_DIR`、`gui.Options.IconRoot` 指定目录 |

两处托盘共用 `internal/brandicons` 的同一份解析，按 `IconRoot`、`$SEELEX_ICON_DIR`、`<exe>/icons`、`<exe>/../icons`、内置兜底依次取第一个可用文件。文件缺失或损坏时降级到内置图标并打印一行 `icon: …`，托盘仍可用。前端 `assets/` 与 `themes/` 按外置逐文件覆盖、内嵌补齐。完整说明见[工程档案](docs/arch/engineering-deep-dive.md)与 [gui/README.md](gui/README.md)。

## 参与方式

### 报告问题

带复现步骤、`-version` 输出、所用前端（TUI / GUI）与相关会话轨迹或日志片段。安全漏洞不要开公开 Issue，走 [SECURITY.md](SECURITY.md)。

### 提交扩展

Plugin 用 `plugin.md` 声明工具 include/exclude、系统提示词、Skill 与可选 MCP 服务；Skill 是 `<skill>/SKILL.md` 目录；Agent Profile 决定角色派发时装配的能力。`plugins/` 下已有 `default` 与 `hardware` 两个样板。外来插件包经 `docs/arch` 的插件契约评审入库，不用 `git add -f`。

### 提交 PR

先读 [CONTRIBUTING.md](CONTRIBUTING.md)、[AGENTS.md](AGENTS.md) 与目标模块 README。合并前的约束：

- 前端只消费 Application DTO/Event，不复制业务状态机；
- 新增工具必须经过 ProjectScope、权限与可见性边界；
- 上游能力经 `backend/engine/assemble/` 适配，宿主端口经 `internal/host` 连接；
- 行为变化同时更新测试与模块文档（模块 README 以生态位开头，Mermaid 图有结构门禁）；
- 不提交账号文件、API key、DSN、token 或本机绝对路径。

两平台 CI（Windows / Linux；全仓 `-race` 只在 Linux 跑，Go 1.26）与发布安全检查覆盖其余部分。

### 复现与对照

基准结论欢迎按同口径复核：同一模型 API、同一题集、同一严格 One-Shot 规则、同一 20 分钟硬截止。论文第 6 章给出四轮配置与原始结果。指出口径问题比给出结论更有用。

### 不在范围内

- 多人实时协作工作台。Goal 下的计划与子代理是一个人把一件事拆开并行做的手段。
- 云托管服务。除模型调用外，执行都在本机。
- IDE 插件与自研模型。
- v1 之前的代码库语义索引。

### 我们对结论的处理

- 数字标口径并留原始数据；跑不出来的结论写明跑不出来。
- 已知问题与残余缺陷跟在结论后面，不单独宣传。
- 自动化提交不计入外部贡献。
- 能力变化必须同步模块 README 与门禁。

## 文档

| 内容 | 位置 |
|---|---|
| 论文（设计依据、机制、实测） | [docs/thesis](docs/thesis/README.md) |
| 工程档案（原 README 工程版：拓扑、状态机、决策清单、性能历史基线） | [docs/arch/engineering-deep-dive.md](docs/arch/engineering-deep-dive.md) |
| 架构与文档索引 | [docs/arch](docs/arch/README.md) · [docs](docs/README.md) |
| 产品规划与决策叙事 | [docs/product](docs/product/roadmap-2026.md) · [pmstory](docs/product/pmstory.md) |
| GUI 设计与协议 | [docs/gui](docs/gui/README.md) |
| 插件与 Skill | [plugins/README.md](plugins/README.md) · [backend/engine/plugin](backend/engine/plugin/README.md) |
| 模块 README | [application/](application/README.md) · [backend/](backend/engine/assemble/README.md) · [store/](store/README.md) · [tui/](tui/README.md) · [gui/](gui/README.md) |
| 变更记录 | [CHANGELOG.md](CHANGELOG.md) |

模块 README 描述当前实现；`docs/YYYY-MM-DD-topic/` 下是阶段性方案与研发记录，不代表功能已完成。

## License

[MIT](LICENSE)
