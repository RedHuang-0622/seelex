# Build and Maintenance Scripts

## 生态位

`scripts/` 提供开发者入口脚本，封装常用构建、跨平台打包和本机账号同步。脚本不承载 Application 业务逻辑。
**所有构建产物路径的规范真源是 `scripts/build-layout.ps1`（PowerShell 侧单一真源），
目录分区总表见 [`.claude/build-convention.md`](../.claude/build-convention.md)。**
任何脚本不得自行发明输出目录；历史遗留目录（`staging-gui`、`tmp/smoke`、
`tmp/stash`、dist 根下的扁平 zip/exe 等）已废除，回归测试
`go test . -run 'BuildLayout'` 会拦截它们再次出现。

## 数据流图

```mermaid
flowchart LR
    DEV["开发者 / CI"] --> FLOW["seelex-flow.ps1"]
    FLOW --> LAYOUT["build-layout.ps1<br/>构建产物路径的单一真源"]
    LAYOUT --> BUILD["build.ps1 / build.sh / build-dev.sh"]
    LAYOUT --> GUI["build-gui.ps1"]
    BUILD --> DIST["dist/<os>-<arch>/ 平台发布树"]
    GUI --> DEVGUI["dist/seelex-gui-dev/ 本地开发 GUI<br/>经 LOCAL_CONFIG 不透明复制真实配置"]
    CHECK["check_readme_refs.py<br/>check_mermaid.py<br/>gen_core_readme_index.py"] --> DOCS["文档门禁与索引刷新"]
    NOTE["公开 release 只含 accounts.example.yaml<br/>dev 产物才允许真实配置"] -.-> DEVGUI
```

## 分区速览

```text
dist/                               对外产物（根下只允许这六个分区）
  dist/<os>-<arch>/                 P1 平台发布树（CLI + 运行时文件 + seelex-logo.png）
  dist/seelex-gui-dev/              P2 dev GUI 基线（用户数据，默认永不 clean）
  dist/archive/                     P3 发布归档（zip / tar.gz / sha256）
  dist/dev/                         P4 本地快速构建（post-commit → seelex.exe）
  dist/stage-gui/                   P5 GUI 暂存区（flow Stage → 待部署 exe 放置区）
  dist/linux-amd64-gui/             P6 Linux GUI 交付树（cgo 产物，只能由 Linux 侧构建）
tmp/build/                          流程中间态（可整体删除）
  tmp/build/smoke/                  T1 冒烟报告
  tmp/build/stash/seelex-gui-dev/   T2 回滚 stash
  tmp/build/deploy.log              T3 部署日志
```

品牌图：`gui/icons/seelex-logo.png` 是**入库的唯一事实源**（不依赖任何本机下载
目录）；打包步骤把它复制为每个交付树内的 `seelex-logo.png`，使任一交付文件夹
出发都能就地取到品牌图。

图标分两类，换法不同：

- **A 类（exe 自身图标，链接期，运行期换不了）**：改 `gui/icons/seelex-logo.png` 后跑
  `scripts/make-icon.sh`（重新生成 `gui/icons/seelex.ico`、前端品牌图、三处 `.syso`，
  以及 `internal/brandicons/seelex.ico` 这份运行期内置兜底副本），再重新构建。
- **B 类（运行期图标与前端品牌资源，可直接换文件）**：托盘图标在 `<exe>/icons/` 放
  `tray.ico`（或 `tray.png`），也可用 `$SEELEX_ICON_DIR` 指到别处；前端品牌图/主题在外置
  前端根的 `assets/`、`themes/` 里逐文件覆盖。缺失或损坏会降级到内置并出声，不会崩。
  口径与责任链见 `docs/2026-12-05-icon-resource-externalization/plan.md`。


## 文件

| 脚本 | 用途 |
|---|---|
| `build-layout.ps1` | **目录分区单一真源**：所有 PS 脚本从这里取路径，含 dist 根守卫。 |
| `build.ps1` | Windows/PowerShell 跨平台构建+归档（P1 + P3，保留 P2）。 |
| `build.sh` | POSIX 构建入口（P1 + P3，保留 P2）。 |
| `build-dev.sh` | **四产物 + split 启动项构建**（D6/D18）：`dist/bin/{seelex_tui,seelex_gui,seelex-hub,seelex-sessiond}.exe`；`startup` 组用同一份 `infra/startup-launcher` 编译 `seelex_{gui,tui}_split.exe`，并落成 guidev 根的 `Seelex GUI (Split).exe` / `Seelex TUI (Split).exe`。旧路径 `dist/dev/seelex.exe`、`dist/seelex-gui-dev/seelex-gui.exe` 仍是 **D18 薄启动器**。支持 `scripts/build-dev.sh [all\|tui\|services\|gui\|startup]` 或 `SEELEX_BUILD_PARTS=...`。先暂存、全部成功才一起发布；失败保留上次成功产物。linked worktree 默认跳过，强制构建用 `SEELEX_BUILD_IN_WORKTREE=1`。 |
| `build-jobs.sh` | **模块级增量构建**：按 Go 依赖图算出受影响的 `tui`/`hub`/`sessiond`/`gui`/`startup` job，再按需把产物、VERSION、插件载荷与两份 split 启动项 exe 同步进 `dist/seelex-gui-dev/`。启动项不再在同步阶段生成 `.bat`。 |
| `build-dev-selftest.sh` | `build-dev.sh` 的 hermetic 自测（临时"仓库" + 假 Go）：四产物、两个 split exe 启动项、旧路径转发壳、`services`/`gui`/`startup` 分组隔离、失败注入后旧产物字节不变且不留 `*.new.*`、未知组/无 Go 工具链必须非 0，以及 linked worktree 三态。改构建脚本后必须跑。 |
| `version-surface-check.sh` | **四产物 `--version` 一致守卫（P0 判据）**：对 `dist/bin` 下的四个真 exe 各跑一次 `--version`，要求每个都是两行（`Version` / `proto vN`）且四条**逐字相同**；`--build` 先跑 `scripts/build-dev.sh all` 再比对（CI/手工验收用），`--expect <ver>` 额外钉 Version 行。两个坑写在脚本头：`seelex_gui` 是 `-H windowsgui`，stdout 必须重定向到文件才读得到；输出要 CRLF→LF 归一。改任何入口的版本输出或 `boot.WriteVersion` 格式后必须跑。 |
| `hooks-selftest.sh` | `.githooks` 的自测（hermetic：临时仓库 + 假构建命令；覆盖 BOM/CRLF/未格式化/禁入路径/真实配置，以及 post-commit 的**跳过 + 分组**决策：只动 `infra/hub\|sessiond` → `parts=services`、只动 `gui/` → `parts=gui`、共享代码 → `parts=all`）。改钩子后必须跑。 |
| `build-gui.ps1` | Wails GUI 发布包（Publish/Dev），产物只进 `dist/archive/`。 |
| `build-linux-gui.sh` | **Linux GUI 构建入口（P6）**：Docker（默认 `ubuntu:22.04` + `webkit2_40`）/ `--native` / `--pack-only`，产物落 `dist/linux-amd64-gui/` 并归档到 `dist/archive/`。 |
| `seelex-flow.ps1` | 分阶段构建/部署/回滚/发布流程（Stage → Smoke → Deploy → Release，另可单独 `-Stage SyncPlugins`）。 |
| `sync-dev-plugins.ps1` | 把仓库 `plugins/` 的随包载荷**全局覆写**进 P2 运行树（`dist/seelex-gui-dev/plugins/`）：包内多余条目先移到 `_plugins-removed/<时间戳>/`（可恢复），再整体覆盖；Deploy 会自动调用它。 |
| `make-icon.sh` | 图标资源链：品牌图 → 多尺寸 `.ico` + 前端品牌图，再 `windres` 成根目录、旧路径转发壳与 split 启动项三处 `.syso`（缺 Pillow/windres 时降级跳过，不挡构建）。 |
| `sync-claudecode-account.ps1` | 从本机 Claude Code 设置生成 local account 配置。 |
| `gen_core_readme_index.py` | 全仓 README「文件与函数索引」生成器（**只写已定案树**；分卷包 = `application/assembly`、`test/`、`store/`，其余单 README 包按目录自动发现）。`--check` 只报漂移不写文件（有漂移 exit 1，可作门禁）；`--only <import-path>…` 只刷指定包——搬迁中/收口中的树（`application/assembly/**`、`backend/engine/**`、`backend/tool/**`、`middle/**` 里非登记包）默认跳过并登记，树静默后用 `--only` 一次补齐。store 分卷原先另有一个独立生成脚本，已并入本脚本（分卷登记与提取逻辑只留一份）。 |
| `check_readme_refs.py` | README 漂移检查：链接目标与正文路径字面量是否还存在（`--strict` 可用于门禁）。 |
| `check_mermaid.py` | Mermaid 代码块结构校验（fence / 图类型 / 括号引号 / subgraph）；`go test ./e2e/` 内有同源门禁。 |
| `check_gui_ports.py` | GUI 前后端端口核对：前端字面 `invoke` / `composerSubmitPlan` 的 RPC 必须在 `*Bridge` 导出方法里，`PROCESS_KINDS` 与 `EventsOn` 通道必须与后端事件名对齐。 |
| `port_census.py` | **端口普查 + 验收页**：只读四层事实源（契约方向表 → 板实现白名单 → Wails `Bridge` → 前端字面 `invoke`），按域/动作后缀/方向出汇总，把漂移（契约有实现无、前端调 Bridge 无、Bridge 无人调）点名，并生成 `gui/frontend/dist/port-census.html`。`--check` 核对验收页是否过期（可作门禁），`--json` 输出快照。前端/Bridge 采集直接 import `check_gui_ports.py`，不复制第二份正则。逐端口**实调**冒烟在 `go test ./test/ -run TestPortSmoke -v`。 |

仓库级 clean/build 编排由根目录 `Makefile` 提供：
- `make build` / `make package`：平台树进 `dist/<os>-<arch>/`，归档进 `dist/archive/`；
- `make build-linux-gui VERSION=<tag>`：在 Docker（`ubuntu:22.04`，`webkit2_40`）内构建
  Linux GUI，落进 P6 `dist/linux-amd64-gui/` 并归档；`--pack-only` 路径由
  `STAGED_LINUX_GUI=<binary>` 指定外部（如 VM 内）构建的产物；
- `make rebuild-gui VERSION=<tag>`：构建 Dev GUI（要求 `LOCAL_CONFIG`，
  默认 `config/accounts.yaml`，作为不透明文件复制为包内 `config/accounts.yaml`；
  同目录的本地 `mcp.yaml` / `search_engine.yaml` 按同一条「显式路径、不透明复制」
  纪律一并带入，缺失即跳过）；
- `make publish-rebuild-gui VERSION=<tag>`：构建 Publish GUI，只含 example；
- `make clean`：只清 P1/P3/P4/P5/P6（含 `dist/stage-gui/`、`dist/linux-amd64-gui/`），**默认保留 P2**（`CLEAN_DEV=1` 才删 P2）；
- `make guard-dist-layout`：校验 `dist/` 根只有规范分区，多余条目即失败。

## 分阶段部署流程（推荐）

日常更新 dev GUI 使用 `scripts/seelex-flow.ps1`（或 Makefile 封装），
把「更新当前可用基线」与「产出发布包」分开，全程不清理 P2 基线：

1. `make stage-gui`：把新 GUI 二进制构建到 `dist/stage-gui/`（P5 GUI 暂存区，不触碰基线）。
2. `make smoke-gui`：对暂存区二进制做无头冒烟（`-version` + backend 启动链路），
   报告保留在 `tmp/build/smoke/`（时间戳独立文件，可作恢复参照）。
3. `make deploy-gui`：检查运行中的 seelex 进程；无进程或进程退出且确认后，
   先把**仓库 `plugins/` 的随包载荷**全局覆写进 `dist/seelex-gui-dev/plugins/`
   （包内多余条目移到 `_plugins-removed/` 备份），再把当前基线二进制存入
   `tmp/build/stash/seelex-gui-dev/`，
   最后覆盖 `dist/seelex-gui-dev/seelex-gui.exe`。`config/` 下的本地配置
   （`accounts.yaml` / `mcp.yaml` / `search_engine.yaml`）与 `.seelex/` 不变；
   只想刷插件载荷、不换二进制时用 `make sync-dev-plugins`。
4. `make rollback-gui`：从 stash 恢复上一个可用版本（同样有进程检查与确认门禁）。
5. `make release-dev VERSION=vX.Y.Z`：构建各平台 CLI 发布包 + Windows GUI
   发布包（仅 example 配置，绝不含 `accounts.yaml` / `mcp.yaml` /
   `search_engine.yaml` / `*.local.yaml`），
   平台树进 `dist/<os>-<arch>/`，归档进 `dist/archive/`；不清空 dist，基线不受影响。

一键流程：`make dev-flow VERSION=vX.Y.Z`（交互式确认每一阶段；
Agent/CI 场景在操作者已确认后加 `CONFIRMED=1`）。

`make release` 仍是按 AGENTS.md 要求的公开发布 clean → build → package 路径，
clean 只删除派生产物分区；P2（`dist/seelex-gui-dev/`）含用户数据，默认保留。

## 安全与可移植性

- 账号同步输出只能是 ignored `*.local.yaml`，不得打印 token。
- `build-gui.ps1` 默认且公开发布固定使用 `-BuildKind Publish`，该模式拒绝 `-LocalConfigPath`；只有 `-BuildKind Dev` 才要求并复制真实配置。本地生成的 Dev GUI ZIP 含账号配置，不得公开上传。
- 路径一律取自 `build-layout.ps1`（repo root 解析），不依赖调用者当前目录。
- Windows 与 POSIX 脚本保持同一张分区表（版本、文件白名单、输出命名一致）。
- 清理命令只作用于规范分区（P1 平台树、P3 `dist/archive/`、P4 `dist/dev/`、P5 `dist/stage-gui/`），P2 需显式 `-CleanDev` / `CLEAN_DEV=1`。

## Review 与验证

修改脚本或目录后至少执行对应平台 dry run/build，并运行：

```text
go test . -run 'BuildLayout' -count=1   # 分区单源/遗留目录回归
make guard-dist-layout                  # dist 根只允许规范分区
go build ./...
go build -tags "gui,desktop,production" ./...
```

分区规范与输出约定详见 [`.claude/build-convention.md`](../.claude/build-convention.md)。
