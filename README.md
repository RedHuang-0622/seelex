# Seelex

**在本机运行的软件工程智能体**：接你自己的模型账号（OpenAI 兼容端点，含 DeepSeek），在终端或桌面里把「提需求 → 拆计划 → 派子代理 → 跑命令改代码 → 交证据」一次跑完。前端、控制板与会话宿主分进程运行，进程被杀后能接管续跑。

Developer Alpha，当前版本 **v0.2.0**（见 [CHANGELOG.md](CHANGELOG.md)）· [English](README_EN.md)

## 亮点

- **接自己的模型**。`config/accounts.yaml` 按角色配账号（`agent` / `subagent` / `goalplan` / `teammate` / `dot`），任何 OpenAI 兼容端点都行，DeepSeek 换个 `base_url` 即可。
- **工具面宽，且每次调用先过边界**。**102 个**已声明工具（文件、命令、搜索、记忆、任务、日程、子代理、插件、MCP、桌面 computer use、浏览器），每次调用先过可见性裁剪、绝对路径校验与权限判定；破坏性命令（`rm -rf` 根目录、`mkfs*`、`dd of=/dev/*` 等）由封闭清单直接拒绝，不靠提示词约束。
- **长任务不会断**。后台命令非阻塞派发拿句柄（`bash_bg` / `read_batch` → `bt-*`），结果按句柄取回；`session_spawn` 派子会话只返回句柄、不阻塞父会话；会话宿主崩溃后新宿主接管，接管前把被打断的回合补写成中断事实。
- **上下文成本可控**。已发出的前缀字节只允许移动指针或整体换帧，实测跨轮前缀复用率 **80.5% → 98.3%–99.4%**（[实测记录](docs/arch/context-prefix-stability-l1.md)）。
- **规模与测试**：**226** 个 Go 包 / **2887** 个 Go 文件 / 约 **49.8 万行** Go 代码（含 1523 个测试文件），**5244** 个 Go 测试函数；前端 **200** 个测试文件、**1778** 条 node 用例全绿。

## 快速开始

前置：Go **1.26.1+**、Git、一个支持流式与工具调用的 OpenAI 兼容 Chat Completions 端点。

```bash
git clone https://github.com/RedHuang-0622/seelex.git
cd seelex
cp config/accounts.example.yaml config/accounts.yaml   # 填 model / base_url / api_key；该文件已被 git 忽略
go run -tags tui ./infra/tui                            # 终端界面（TUI 是默认前端）
```

构建入口（[Makefile](Makefile)）：

| 想要 | 命令 |
|---|---|
| 终端 `seelex`（TUI + 分进程栈），四平台交叉编译 | `make build` → `dist/<os>-<arch>/seelex` |
| Windows 桌面 GUI（开发用，含本机账号） | `make dev-build-gui`（需先有 `config/accounts.yaml`） |
| Windows 桌面 GUI（可发布，只含 example 配置） | `make publish-build-gui` |
| Linux 桌面 GUI（cgo + GTK3 + WebKit2GTK） | `make build-linux-gui`（默认走 Docker） |
| 全平台发布包 + sha256 | `make release` |

不用 make 时，各产物从自己的组合根直编：

```bash
go build -tags tui ./infra/tui                        # 终端
go build -tags "gui,desktop,production" ./infra/gui   # 桌面 GUI
go build ./infra/hub && go build ./infra/sessiond     # 控制板 + 会话宿主
```

常用启动参数（权威定义在 [internal/startup/flags.go](internal/startup/flags.go)）：

| 参数 | 默认 | 说明 |
|---|---|---|
| `-frontend` | `tui` | `tui` / `gui` / `headless` / `backend` / `im` |
| `-permission` | `confirm` | `confirm` / `auto_high` / `plan` / `full`；旧档位 `manual`/`edit`/`auto`/`full` 仍可读并折算 |
| `-store` | `.seelex/sessions` | 会话持久化根 |
| `-plugins` | 自动 | 插件根，逗号分隔可多根；留空依次试 `$SEELEX_PLUGINS` → `<exe>/plugins` → `<exe>/../plugins` → `plugins` |
| `-topology` | 按前端（TUI = `split`） | `split`：引擎在 hub + sessiond，前端只是驱动；`mono`：引擎在前端进程内 |
| `-version` · `-diagnose` | — | 打印 Version + ProtoVersion；打印驱动端口清单 |

不接真实模型也能验证改动：

```bash
go build ./...
go test ./... -count=1 -timeout=120s
node --test gui/frontend/dist/*.test.mjs
```

## 能做什么

| 能力 | 你能拿它做什么 |
|---|---|
| 会话与并行 | 一条会话绑一个项目根、一个权限档、一个审批队列；五类前端（TUI / 桌面 GUI / headless / 诊断控制台 / IM）共用同一套驱动协议 |
| 目标与编排 | 会话级 Goal 栈（`goal_*`）+ 领域蜂群（`domain_swarm`）+ 子会话（`session_spawn` 立刻返回句柄，`job_send` 追问，`job_close` 回收） |
| 后台作业 | `bash_bg` / `read_batch` 非阻塞派发，结果按句柄消费式取回（`job_output`），终态自动回填并唤醒父会话；串行 `bash` 只接受 ≤ 2 分钟的 `timeout` |
| 上下文 | 稳定前缀 + 压缩帧 + 大结果引用（`read_tool_result` / `read_compressed_turn` / `search_history`）；`compact_context` 在回合边界兑换 |
| 工具面 | 读/写/改文件、命令、`grep_search`/`glob`、记忆、任务与待办、日程、子代理、插件与 Skill、MCP（冷启动登记、按需加载）、桌面 computer use（11 个工具）、浏览器（11 个工具） |
| 扩展 | **11** 个内置插件包（[plugins/](plugins)，随源码与发布包分发）、**23** 个 Agent Profile（[agents/](agents)）、`<skill>/SKILL.md` 目录分发 |
| 权限与沙箱 | 权限声明单一落点（102 个工具名 / 31 行表，见 `backend/limit/policy/decls.go`）；沙箱档 `off` / `cwd_gate`（出厂）/ `strict`，`strict` 档能力不足即 fail closed（返回结构化能力错误、拒绝该次执行，不降级成裸进程） |
| 存储 | JSON 分区追加：消息行分片只追加、模块 head 原子发布、媒体按内容哈希寻址 |

## 适合谁

- 愿意把一整个仓库级任务交出去，但要求**过程可查、结果有证据**的人。
- 手上有多个互不相干的任务、想让它们**并行跑**（一件活一条子会话，父会话不等）的人。
- 要自己换模型、换插件、换权限档位，或要读源码改运行时的人。

不适合：多人实时协作工作台、云托管服务、IDE 插件、v1 之前的代码库语义索引。

## 实测数字

| 指标 | 数值 | 口径与复跑方式 |
|---|---|---|
| Go 包 | 226 | `go list ./... \| Measure-Object -Line` |
| Go 文件 / 行数 | 2887 / 498,355 行 | `go list -f '{{.Dir}}' ./...` 这些目录下的 `*.go` 计行（含 1523 个测试文件 / 258,070 行） |
| Go 测试函数 | 5244（另 33 个 benchmark） | 测试文件里 `^func Test` 源码计数 |
| 前端用例 | 1778 条全绿 / 200 个文件 | `node --test gui/frontend/dist/*.test.mjs` |
| 工具面 | 102 个工具名 / 31 行声明 | `backend/limit/policy/decls.go` |
| 插件 / Profile | 11 / 23 | `plugins/` 与 `agents/` 目录数 |
| 跨轮前缀复用率 | 80.5% → 98.3%–99.4% | [context-prefix-stability-l1.md](docs/arch/context-prefix-stability-l1.md) |

另有一组本地台架盲测（Multi-SWE-bench Go `cli/cli`，15 路并发、每题 20 分钟硬截止、严格单次自主回合）：15/15 正常收口并落盘、隐藏测试编译通过 13/15、P2P 回归 0/964。**口径**：本地自测，不是官方榜单提交；记录随设计论文第 6 章（论文不入库，本机 `docs/thesis/`）。

## 文档

| 内容 | 位置 |
|---|---|
| 工程档案（机制、状态机、决策清单、性能历史基线、完整快速开始） | [docs/arch/engineering-deep-dive.md](docs/arch/engineering-deep-dive.md) |
| 架构与文档索引 | [docs/arch/](docs/arch/README.md) · [docs/](docs/README.md) |
| GUI 设计与协议 | [docs/gui/](docs/gui/README.md) · [gui/README.md](gui/README.md) |
| 产品规划与决策叙事 | [roadmap-2026.md](docs/product/roadmap-2026.md) · [pmstory.md](docs/product/pmstory.md) |
| 插件与 Skill 契约 | [backend/engine/plugin](backend/engine/plugin/README.md) |
| 模块 README | [application/](application/README.md) · [store/](store/README.md) · [tui/](tui/README.md) · [gui/](gui/README.md) |
| 变更记录 | [CHANGELOG.md](CHANGELOG.md) |

模块 README 描述当前实现；`docs/YYYY-MM-DD-*/` 是阶段性方案与研发记录，不代表功能已完成。

## 项目状态与许可

- **Developer Alpha**（v0.2.0）：命令行参数、配置字段与持久化 schema 仍可能调整；Windows 桌面版 `seelex_gui.exe` 为 `windowsgui` 子系统（无控制台 stdout），排查版本请用 `seelex_gui_web.exe -version` 或 `seelex.exe -version`。
- **平台**：构建目标 `windows/amd64`、`linux/amd64`、`darwin/amd64`、`darwin/arm64`（见 [Makefile](Makefile)）；CI 实跑 Linux + Windows（Go 1.26，含 `-race` 与覆盖率），见 [ci.yml](.github/workflows/ci.yml)。
- **图标替换**：A 类（exe 自身图标）改 `gui/icons/seelex-logo.png` 后跑 `scripts/make-icon.sh`；B 类（运行期托盘图标）把 `tray.ico` 放进 `SEELEX_ICON_DIR` 指向的外置图标目录（详见 [gui/README.md](gui/README.md) 与 [scripts/README.md](scripts/README.md)）。
- **已知边界**：桌面 GUI 依赖平台 WebView，属 Alpha；沙箱出厂档位是 `cwd_gate`，三平台 `strict` 能力基线不齐，远端 microVM provider 未实装；跨节点调度与跨机接管未实现；本地部署依赖宿主机在线；IM 前端目前只有 Telegram 一个平台适配器（`im/telegram.go`），凭据需把 `config/im.example.yaml` 复制成 `config/im.yaml` 填好（该文件不入库），经 `-frontend im` + `-im-config` 或 `$SEELEX_IM_CONFIG` 指定路径，其余平台适配、公网可达性与带鉴权/加密的公网入站端口仍待补齐。
- **许可**：[MIT](LICENSE)。安全漏洞走 [SECURITY.md](SECURITY.md)；参与开发先读 [CONTRIBUTING.md](CONTRIBUTING.md)。
