# GUI CI 与测试设计

> 事实来源是 `.github/workflows/ci.yml`。本文与 workflow 不一致时，先改本文再改 workflow，
> 或者反过来——不要留"文档说三平台、yml 跑两平台"这种分叉。

## 1. 门禁目标

GUI 变更必须同时证明：

1. Application/Bridge 契约没有破坏；
2. 前端 ES Modules 语法与静态规范有效；
3. 协议 reducer、客户端竞争、Markdown、组件和 Effort Controller 测试通过；
4. Wails production tags 能在 Windows 编译；
5. 全仓 test/vet/lint/race/release-safety 仍由主 CI 覆盖。

## 2. 触发策略

实现位置：`.github/workflows/ci.yml:5-10`。

| 事件 | 分支 | 原因 |
|------|------|------|
| push | `main`、`gui` | 两条长期分支都必须直接获得反馈 |
| pull_request | base 为 `main`、`gui` | feature→gui 与 gui→main 都受保护 |
| workflow_dispatch | 任意选择 ref | 允许维护者手工重跑 |

`release.yml` 是另一条线：按 tag 触发的发布构建，不承担平日门禁。

历史上 workflow 只监听 `main`，direct push `gui` 不触发；现已修正。首次远端验证是提交
`df0434b` 的 push run [30004410641](https://github.com/RedHuang-0622/seelex/actions/runs/30004410641)，
当时矩阵仍是三平台（macOS 已随构建链收敛移除，见 §3）。

## 3. Job 划分

```text
build（ubuntu-latest / windows-latest 矩阵，Go 1.26）
  ├─ gofmt 干净 / 夹具 grep / go build ./...
  ├─ Windows：GUI production tags build + 四产物 --version 一致（version-surface-check.sh --build）
  ├─ go vet ./...
  ├─ golangci-lint v2（只跑 sessiond 三包：boot/sessiondapp、infra/sessiond、infra/dot-sessiond）
  ├─ go test ./... + TUI 标签测试（-tags tui ./test/ -run TestSplitFrontend）
  └─ 源码 grep：硬编码密钥 / return nil, nil / config 发布白名单

build-parts（五份产物各一个 job，fail-fast: false，job 名与本地 scripts/build-jobs.sh 对齐）
  ├─ launcher、tui（./infra/tui, tags tui）、hub（./infra/hub）、sessiond（./infra/sessiond）在 ubuntu
  └─ gui（./infra/gui, tags gui,desktop,production）在 windows
     每份都 go build -trimpath + 运行 --version 自证

GUI tests（ubuntu，Go 1.26 + Node 22，10 分钟 timeout）
  ├─ node scripts/check_frontend_lint.mjs（10 条前端静态规范）
  ├─ node --test scripts/check_frontend_lint.test.mjs（门禁脚本自己的自测）
  ├─ node --test gui/frontend/dist/*.test.mjs
  └─ go test ./application ./gui -v -count=1

race-and-coverage（ubuntu）
  └─ go test ./... -race -covermode=atomic -coverpkg=./... -coverprofile=coverage.out
     + 覆盖率摘要与 artifact（**没有阈值门禁**，产物只留证）

release-safety（ubuntu）
  ├─ bash scripts/build.sh ci（候选发布包）
  ├─ dist/**/config/* 白名单（只许 6 个公开文件）
  └─ govulncheck ./...
```

Jobs 相互独立，任一失败都会阻止受保护分支合并。`build` 的矩阵是 `fail-fast` 默认值，
所以 ubuntu 一侧红了会把 windows 一侧 cancel 掉——看到 "cancelled" 先去看同矩阵里谁是真红。

`golangci-lint` 为什么只跑三个包：`.golangci.yml` 的 `run.tests: false` 与「测试文件不参与
构建」同口径，且启用面刻意与既有结构门禁互补（unused/errcheck/govet/ineffassign/copyloopvar/
bodyclose），依赖与结构边界由 `e2e/` 的门禁钉住。全仓铺开是后续里程碑，不是漏配。

## 4. GUI tests job

实现位置：`.github/workflows/ci.yml:148-177`。

环境：Ubuntu latest、Go 1.26、Node 22、10 分钟 timeout。

| 步骤 | 命令 | 失败含义 |
|------|------|---------|
| 前端静态规范 | `node scripts/check_frontend_lint.mjs` | 违反 10 条规范之一（BOM/LF、`node --check` 语法、相对 import 缺文件、debugger/eval/var/console.log、reducer 所有权、dot-view 隔离） |
| 门禁脚本自测 | `node --test scripts/check_frontend_lint.test.mjs` | 门禁自己坏了（误报/漏报） |
| frontend tests | `node --test gui/frontend/dist/*.test.mjs` | reducer/Markdown/组件/Effort 契约回归 |
| Core/Bridge tests | `go test ./application ./gui -v -count=1` | DTO、会话或 Wails adapter 契约回归 |

不使用 npm install，因为当前前端没有第三方 runtime/test dependency；Node 只作为 test runner。

**缺件即跳过**：`gui/frontend/dist/headless-replay.test.mjs` 回放的是本机抓取的真实 Bridge
序列（`.tmp/headless-m2/dump2.json`，`.tmp/` 不入库）。文件不在时该用例显式 `t.skip` 并打印
缺失路径——CI 上它必然不在，这是正常状态，不是缺陷。本地抓了 dump 再跑才会真的逐步回放。

## 5. Production build

实现位置：`ci.yml:47-54`（`build` 的 Windows 分支）与 `ci.yml:105-146`（`build-gui`）。

Windows runner 执行：

```text
go build -tags "gui,desktop,production" ./...
```

`gui` 选择 Wails 实现；`desktop,production` 满足 Wails 手工构建约束，避免"will not build
without the correct build tags"。Ubuntu 不重复执行桌面链接，避免缺少系统 WebView development
packages 导致与逻辑无关的失败。

`build-parts` 的 `build-gui` 只编 `./infra/gui` 这一份产物，编完立刻跑 `--version`：
哪一份产物坏了看 job 名就知道，不用翻"全量构建"的日志。

## 6. 本地等价验证

PowerShell：

```powershell
node scripts/check_frontend_lint.mjs
node --test scripts/check_frontend_lint.test.mjs
node --test gui/frontend/dist/*.test.mjs
go test ./application ./gui -v -count=1
go build -tags "gui,desktop,production" ./...
go test ./... -count=1 -timeout=300s
go test -tags tui ./test/ -run TestSplitFrontend -count=1
go vet ./...
golangci-lint run ./boot/sessiondapp/... ./infra/sessiond/... ./infra/dot-sessiond/...
bash scripts/build.sh ci        # 候选发布包（Git Bash）
```

插件树 `plugins/` 不入库（`.gitignore` 的 `/plugins/`，见根 README「先准备插件目录」）：
**克隆下来没有 `plugins/` 是合法的缺件状态**。`scripts/build.sh ci` 在没有它时跳过复制并打印
一行 `[plugins] 仓库没有 plugins/…`；读真实插件根目录的 Go 用例走 `internal/pluginstest`
的守卫显式 skip。要连插件一起验，把发布包里的 `plugins/` 放到仓库根即可。

Windows 本机若 `CGO_ENABLED=0`，`go test -race` 会报告需要 CGO。不能把这视为 race 通过；
全仓 race 结果以 Ubuntu `race-and-coverage` job 为准。

## 7. 测试分层

| 层 | 覆盖 | 当前证据 |
|----|------|---------|
| Pure unit | reducer、Markdown、presentation model、Effort controller | `gui/frontend/dist/*.test.mjs` 全量（1726 条，Node 22/24 数一致） |
| Contract | Application DTO/Event、Bridge bindings | Go `application`/`gui` tests |
| Integration | 全仓依赖与 session/runtime fakes | `go test ./...` |
| 结构门禁（棘轮） | 命名、二进制边界、单一实现、store 根 import | `e2e/semantic_file_naming_gate_test.go`、`e2e/sessiond_binary_boundary_test.go`、`test/single_implementation_ratchet_test.go`、`e2e/store_root_import_ratchet_test.go` 等，随 `go test ./...` 跑 |
| Concurrency | EventHub、Chat、tool、Snapshot | Ubuntu `-race` + `application/race_test.go` |
| Build | Wails build tags、embedded assets、五份产物独立可编 | `build`（Windows）+ `build-parts` |
| 安全/发布 | 密钥 grep、config 白名单、govulncheck、release 包白名单 | `build` + `release-safety` |
| WebView E2E | 键盘、滚动、modal、系统 WebView | 当前手工，待自动化 |

结构门禁是"只许收缩"的台账：上限写在测试里（例如 `milestoneNamedPathCap = 0`），新增违规
即红，迁移一条才能降一条。

## 8. 失败定位

| 检查失败 | 优先检查 |
|----------|----------|
| 格式检查 | `gofmt -w` 忘了跑（本地 pre-commit 本应拦下） |
| CLI lint（unused） | 死声明：生产代码里没人调、只有测试在调的函数也算——删实现并同步改测试与 README |
| GUI 前端静态规范 | 最近编辑的 ES module：import/export、BOM、CRLF、console.log |
| Node protocol test | protocol version、seq/revision、payload schema |
| frontend tests 报 ENOENT（`.tmp/...`） | 本地抓取的 dump 不入库；用例应 `t.skip` 而不是假设文件存在 |
| Markdown test | escape/token/URL allowlist、think block |
| components test | stable key、tool pairing、queue model |
| Effort test | 四档顺序、预览/提交边界、失败回滚、Max selector |
| Bridge test | `gui.Application`、bound method、embedded file |
| Windows GUI build | tags、Wails version、embedded resource、平台 toolchain |
| `build-parts` 某个 job | 该产物自己的组合根/依赖闭包（看 job 名就知道是哪一份） |
| race | Event payload 深拷贝、Service/EventHub/Bridge lock 顺序 |
| release-safety 报 `cp: cannot stat '.../plugins'` | 仓库不带 `plugins/`：`scripts/build.sh` 必须按缺件跳过，不得假设它存在 |

## 9. 后续增强

- 引入 workflow/action 静态 linter（例如 actionlint）作为 CI 自检。
- 用 Playwright 加载静态 shell + fake Bridge，覆盖键盘、modal、DOM reconciliation、DSL 对话卡片、Workspace 联动和多会话并行/后台审批；完整方案见 [Agent E2E 交互详设](modules/agent-e2e-interaction.md)。
- 在 Windows runner 增加启动 smoke test；真实系统 WebView E2E 需要可交互 runner。
- 给 GUI job 增加测试结果 artifact/JUnit 输出，便于趋势统计。
- `golangci-lint` 从 sessiond 三包扩到全仓：静态检查欠账清零一包，扩一包。

## 10. 文档契约门禁

`e2e/docs_contract_test.go` 是设计包的可执行门禁（随 `go test ./...` 跑）：

```bash
go test ./e2e -run '^TestGUI' -count=1
```

它必须完成：

- 编译 `schemas/*.schema.json` 并解析全部 `$ref`；
- 用对应 Schema 校验 `examples/*.json` 和 `module_dotting.json`；
- 拒绝未加入契约测试的新增 JSON 示例；
- 拒绝重复模块 ID、未知依赖、依赖环和缺失模块文档。

Schema 结构通过不替代语义/安全测试。Generation 仍需 hash、路径、原子 rename、崩溃点和恢复测试；HTTP 仍需 auth、cursor 签名、幂等和 revision 测试。

本地 `-race` 要求 CGO 和 C 编译器。Windows 开发机不具备工具链时不得把 race 标为通过；CI runner 必须显式提供可用编译器并执行 `go test -race ./...`。
