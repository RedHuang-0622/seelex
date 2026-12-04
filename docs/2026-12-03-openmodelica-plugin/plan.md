# OpenModelica 建模插件（设计门禁）

日期：2026-12-03
状态：已批准，实施中
归属：`plugins/openmodelica`（能力面）+ `infra/omedit-bridge`（桥接程序）

## 0 工程纪律

- **领域归属先于代码**：建模不是 Seelex 的能力，是插件的能力。Seelex 只提供插件/MCP 机制，不新增任何建模语义。
- **契约先行**：插件契约（`plugin.md` + `mcp_servers`）已存在，本批**不修改** `backend/engine/plugin` 的字段、校验或路径解析。
- **单一实现**：桥接程序只有一份（Go）。已存在的 Python 版 `G:\App\omtools\omedit_shim.py` 是开发期验证物，交付后删除，不随包分发。
- **先红后绿**：第 3 章每条缺陷写出会失败的用例，转绿后才算完成。
- **删除顺序**：先删 Python 版与 `omedit_mcp.py` 的分发引用，再上 Go 版；不允许两份长期并存。
- **备份**：任何改动 `omedit.ini` 的行为必须幂等；安装目录内的文件一律不改，只改用户配置目录。
- **commit 边界**：插件、桥接程序、发布链、门禁名单可分 4 个 commit；不混入工作树里的其他在途改动。

## 1 灵感 + 模型

### 1.1 外部灵感

| 来源 | 抄哪一条 |
|---|---|
| OpenModelica 官方 issue #15385（OMEdit MCP） | 让 agent 操作"用户正在看的模型"，而不是磁盘文件 |
| MCP 规范 stdio / Streamable HTTP | 传输不可混用时的桥接模式（stdio 前端 + HTTP 后端） |
| 仓库现有 `plugins/hardware` | 插件声明 stdio MCP server 的既有写法（但它的绝对路径是反面教材） |
| `plugins/onlyoffice` | 外部软件依赖的降级与探测思路 |

### 1.2 愿景模型

建模插件是**自包含的能力包**：声明一个由它自己拉起的 MCP server，安装路径来自它自己的配置文件，首次使用自动探测并拉起宿主软件。用户装好 Seelex 与 OpenModelica 之后，切换插件即可建模，不需要 Python、不需要手写路径、不需要知道 MCP 是什么。

### 1.3 可验收效果

1. 发行包里存在 `plugins/openmodelica/`，且含按平台编译的 `bin/omedit-bridge`。
2. 首次激活插件时，若 `openmodelica.local.yaml` 不存在，桥接程序探测到安装路径并写回。
3. 桥接程序幂等确保 `omedit.ini` 的 `[modelContextProtocol]`，未运行时拉起 OMEdit，等待端口就绪。
4. `tools/list` 只返回白名单工具；调用 `classDiagram` 返回小于 4 KB 且含 `[image saved]`。
5. 全程不需要目标机安装 Python。

### 1.4 伪代码

```
main():
  cfg = loadConfig(pluginRoot/openmodelica.local.yaml)
  if cfg missing:
      cfg = probeInstall()          # $OPENMODELICAHOME → 平台默认目录 → LookPath(omc)
      if cfg == nil: fail("未找到 OpenModelica 安装，请在 ...local.yaml 填 install_path")
      saveConfig(cfg)
  ensureMCPSection(omeditIni(cfg))  # 幂等
  if !omeditRunning():
      launchOMEdit(cfg)             # 有 launch_model 则带上
  waitReady(cfg.port, 30s)          # 失败则返回明确错误
  proxyLoop(stdin, http(cfg.port))  # 见 1.5

proxyLoop:
  for req in stdin:
      resp = post(req)
      if req.method == "tools/list": resp = filterAllowlist(resp, cfg.tools)
      if req.method == "tools/call": resp = materializeImages(resp, cfg.outputDir)
      write(stdout, resp)
```

### 1.5 设计模式

| 模式 | 解决的 |
|---|---|
| 适配器（Adapter） | stdio 方言 ⇄ Streamable HTTP，节点内不改协议语义 |
| 惰性初始化（Lazy init） | 探测/写配置/拉起 GUI 只在需要时发生，失败有明确出口 |
| 白名单（Allowlist） | 35 个工具砍到 10 个，控制上下文与审批面 |
| 端口探活 + 超时 | 把"GUI 慢启动"变成确定性等待，而不是随机失败 |

### 1.6 改动文件

- 新增：`infra/omedit-bridge/{main,config,omedit,proxy}.go` + 测试
- 新增：`plugins/openmodelica/{plugin.md,README.md,openmodelica/SKILL.md}`
- 追加：`plugins/curated.yaml`、`plugins/README.md`、`.gitignore`
- 追加：`backend/engine/assemble/assembly_chain_real_partition_test.go`、`backend/engine/plugin/plugin_provenance_test.go`
- 修改：`Makefile`、`scripts/build-gui.ps1`、`scripts/build-dev.sh`、`scripts/sync-dev-plugins.ps1`
- 不改：`backend/engine/plugin/*`、`backend/engine/mcp/*`、`vendor/**`

## 2 调研依据与架构

### 2.1 外部条款

- OMEdit MCP 仅在 `localhost:3000/mcp` 提供 Streamable HTTP，实验性、默认关闭（issue #15385）。
- Seelex MCP 客户端只支持 stdio / sse（`vendor/github.com/RedHuang-0622/Seele/tools/mcp/provider.go:108-115`），因此必须桥接。
- Seelex 取结果用 `mcp.GetTextFromContent`（`vendor/github.com/mark3labs/mcp-go/mcp/utils.go:1064`），非 text 走 `Sprintf("%v")`，图片 base64 会整段进上下文。

### 2.2 包级架构

```mermaid
graph LR
  subgraph Seelex
    P[plugin/loader<br/>plugin.md] --> M[plugin/manager<br/>attachLocked]
    M --> MC[mcp 层<br/>stdio only]
  end
  subgraph 插件载荷
    B[omedit-bridge<br/>Go 二进制] -->|stdio JSON-RPC| MC
    B -->|HTTP /mcp| O[OMEdit MCP :3000]
  end
  C[openmodelica.local.yaml] --> B
  I[omedit.ini] --> O
```

依赖方向：`plugin → mcp → bridge → OMEdit`，单向。桥接二进制不 import 仓库任何包，保持可独立构建。

### 2.3 数据流

```mermaid
sequenceDiagram
  participant A as Agent
  participant S as Seelex mcp
  participant B as omedit-bridge
  participant O as OMEdit
  A->>S: tool_call setElementModifierValue
  S->>B: stdio JSON-RPC
  B->>O: POST /mcp tools/call
  O-->>B: result(+image)
  B->>B: image→文件，text 截断
  B-->>S: result(text only)
  S-->>A: 工具结果
```

判定发生点：白名单过滤在 `tools/list`；图片物化在 `tools/call`；探测与拉起在进程启动阶段。

## 3 现状与缺陷

现状：能力只在开发机 `G:\App\omtools\omedit_shim.py`（Python）里，靠人工 `mcp_create` 挂载；发行包不含任何 OpenModelica 相关内容。`plugins/hardware` 把绝对路径写死（`plugins/hardware/plugin.md:9`），被 `plugins/README.md:94` 明确禁止。

| # | 缺陷 | 根因 | 红测（当前必须失败） |
|---|---|---|---|
| D1 | 发行包里没有建模插件 | 从未创建 `plugins/openmodelica/` | `test/openmodelica_plugin_test.go::TestPluginManifestDeclaresBridge` — 读 manifest，断言存在 `mcp_servers` 且 command 以 `./` 开头、不含盘符 |
| D2 | 安装路径无处可配 | 插件无配置面，只有写死或 PATH | `infra/omedit-bridge/config_test.go::TestProbeWritesLocalConfig` — 给定假安装目录，断言写出 yaml 且再次读取不覆盖 |
| D3 | 图片 base64 会进上下文 | Seelex 对非 text 内容 `Sprintf("%v")` | `infra/omedit-bridge/proxy_test.go::TestImageIsMaterialized` — 喂 16 KB base64，断言输出 <4 KB 且含 `[image saved]` |
| D4 | 35 个工具全量常驻 | 无过滤 | `infra/omedit-bridge/proxy_test.go::TestToolsListFiltered` — 喂 35 个，断言只剩白名单 10 个 |
| D5 | 依赖目标机 Python | 桥接是脚本 | 由 D1 的测试间接钉住；构建期 `go build` 失败即红 |

## 4 里程碑与测试

| 阶段 | 内容 | 验收门 |
|---|---|---|
| M0 | 本文档 | 六章齐全，红测清单可执行 |
| M1 | `config.go` + `omedit.go` | D2 转绿；ini 幂等测试；`LookPath` 补后缀实测记录 |
| M2 | `proxy.go` | D3、D4 转绿；协议往返保真（tools/list schema 逐字段不变） |
| M3 | 拉起 GUI + 端口等待 | 手工：关 OMEdit → 首个调用自动拉起；运行中无 MCP → 明确报错 |
| M4 | 插件 + 门禁 + 发布链 | D1 转绿；curated/索引/名单一致；`make release` 产物含 `bin/` |

新增测试矩阵：

| 用例 | 断言 |
|---|---|
| `TestProbeWritesLocalConfig` | 探测命中 → 写 yaml → 二次读取不覆盖手改值 |
| `TestProbeFailsLoudly` | 全路径探测失败 → 返回含 "install_path" 的错误，不 panic |
| `TestEnsureMCPSectionIdempotent` | 空 ini 写入；已有节不重复、不改端口 |
| `TestToolsListFiltered` | 35→10，未知工具被拒（`tools/call` 未在白名单 → JSON-RPC error） |
| `TestImageIsMaterialized` | base64 不出现，文件落盘，路径存在 |
| `TestTextTruncated` | >40 KB 文本被截断并标注总长 |
| `TestProxyForwardsUnknownMethods` | `initialize`/`ping`/通知原样往返 |

旧测试翻新清单：

| 文件 | 处置 |
|---|---|
| `backend/engine/plugin/loader_test.go` | 保留，不改（契约未动） |
| `test/curated_catalog_test.go` | 保留，新增条目后自动覆盖 |
| `e2e/layout_test.go` | 保留，`>=11` 基线仍成立 |
| `backend/engine/assemble/assembly_chain_real_partition_test.go` | 改写名单，追加 `openmodelica` |
| `backend/engine/plugin/plugin_provenance_test.go` | 改写名单，追加 `openmodelica` |

## 5 验证与保障

- lint：`gofmt -l infra/omedit-bridge`、`go vet ./infra/omedit-bridge/...`
- 结构门禁：`go test ./backend/engine/plugin/... ./test/ ./e2e/ -count=1`
- 性能：桥接转发单次调用 < 5 ms（不含 OMEdit 处理）；启动探测 < 100 ms（无 IO 阻塞）
- 锁竞争：桥接单 goroutine 串行处理，无共享可变状态；`proxy_test.go` 并发用例 10 路并发调用顺序与结果一致
- 数据竞争：`go test -race ./infra/omedit-bridge/...`
- 上游接入口：`plugins/openmodelica/plugin.md` 的 `mcp_servers` 必须被 loader 解析出非空 `MCPServers`（D1 用例），证明能力被链路真正消费
- 反孤立门禁：`omedit-bridge` 被 manifest 引用；白名单里每个工具名必须能在 OMEdit `tools/list` 中找到（M3 手工记录一次全量对照）

## 6 红测复跑

| 缺陷 | 用例 | 期望 | 未转绿归属 |
|---|---|---|---|
| D1 | `TestPluginManifestDeclaresBridge` | 绿 | M4 |
| D2 | `TestProbeWritesLocalConfig` | 绿 | M1 |
| D3 | `TestImageIsMaterialized` | 绿 | M2 |
| D4 | `TestToolsListFiltered` | 绿 | M2 |
| D5 | `go build ./infra/omedit-bridge` + 产物在包内 | 绿 | M4 |

复跑命令：

```bash
go test ./infra/omedit-bridge/... -run 'Probe|Ensure|ToolsList|Image|Truncated|Proxy' -count=1 -v
go test ./test/ -run OpenModelica -count=1 -v
```

判定标准是行为变正确，不允许放宽断言。

## 附录：实施记录（2026-12-03）

实施中确认/修正的事实，均已落进代码注释与模块 README：

1. **`LookPath` 会补 `.exe`**：`exec.LookPath("...\bin\omedit-bridge")` 在 Windows 上解析到
   `omedit-bridge.exe`，因此 `plugin.md` 可以写平台无关的 `./bin/omedit-bridge`，无需平台分支。
2. **OMEdit 退出时会重写 `omedit.ini` 并丢掉 `[modelContextProtocol]`**（QSettings 只保留
   自己认识的键）。实测：写好该节、运行、关闭后，节消失。因此"每次启动前重写"是常态路径，
   不是异常兜底。
3. **Windows `tasklist` 会保留已退出进程的空壳**（实测 PID 无窗口、无法 kill，仍被
   `IMAGENAME` 命中）。原设计用进程名判断"是否已运行"会误判并拒绝拉起；改为**以端口是否
   响应**为唯一判据，不响应就拉起一个新实例（旧窗口由用户关闭）。
4. **`infra/` 有单文件 ≤200 行硬门禁**（`test/infra_imports_test.go:76-89`）。桥接按职责
   拆为 `config/probe/omedit/omedit_run/proxy/rewrite` 六个文件，最大 188 行。
5. **发布链有 5 处复制 `plugins/`**（Makefile、build.sh、build-gui.ps1、release.sh、
   seelex-flow.ps1、CI workflow）。构建参数统一收敛到 `scripts/build-omedit-bridge.sh`，
   各路径只调用它；同时在各发布路径剥离 `*.local.yaml`（本机配置不进包）。
6. **开发树同步脚本在"无变化"时会早退**（`sync-dev-plugins.ps1`），桥接编译必须放在早退之前，
   否则二进制永远停在旧版本。
7. 冷启动实测：无可用 OMEdit → 写 ini + 拉起 GUI + 就绪 → 首个 `activeModel` 回应，
   墙钟 **12 s**（30 s 上限内）。`tools/list` 由 35 裁到 10；`classDiagram` 结果 377 B，
   图片落盘 16 KB。

门禁结果：
- `go test ./infra/omedit-bridge/... -count=1 -race` 绿
- `go test ./backend/engine/plugin/... ./e2e/ -run 'Layout|EveryGoPackageDirectoryHasReadme'` 绿
- `go test ./test/ -run 'OpenModelica|Curated|PluginDoc|InfraFilesStayThin'` 绿
- `go build ./...`、`go build -tags "gui,desktop,production" ./...` 绿
- `./test/` 与 `./e2e/` 剩余红属工作树中其他在途批次（ComposerMedia 台账、hub nowake、
  GUI 闭包、store DDD 棘轮），文件均未被本批触碰。

## 附录二：同日合并为 mbd-studio（2026-12-03）

用户裁决：建模能力与 CAD 能力在 MBD 场景下业务重合度高，合并为一个插件。

**结果**

- `plugins/openmodelica` 与 `plugins/hardware` → `plugins/mbd-studio`
  - `mbd-studio/modelica`（原 openmodelica 技能，目录名即技能名）
  - `mbd-studio/cad-*`（原 hardware 的 7 份 CAD 技能，正文仅改路径口径）
- 桥接 `infra/omedit-bridge` → `infra/mbd-bridge`，一个二进制两个模式：
  `mbd-bridge omedit` / `mbd-bridge freecad`。构建脚本 `scripts/build-mbd-bridge.sh`（5 条发布路径共用）。
- `plugin.md` 声明两个 server：`model`（omedit 模式）与 `cad`（freecad 模式），
  工具名因此带前缀 `mbd-studio__model__*` / `mbd-studio__cad__*`。
- 门禁同步：curated（hardware+openmodelica 两条 → mbd-studio 一条；preset `cad`+`modeling` → `mbd`）、
  `plugins/README.md` 索引、`realPartitionNames`、`provenance_m5_test.go`、`e2e/layout_test.go`、
  `test/mbd_studio_plugin_test.go`（两个 server + 两个模式）。

**合并引入的新约束（必须遵守）**

插件激活是**全有或全无**（`manager.attachLocked`：任一 server 附加失败即回滚整个插件）。
合并前两条能力各自独立存活；合并后任一外部依赖缺失都可能把另一条拖死。因此：

1. 两个模式在依赖缺失时**不退出**，改用 `stub.go` 的空工具面应答，原因写进
   `initialize.instructions`（模型可见）。实测：无配置时两模式均返回 0 工具 + 说明。
2. `freecad-mcp` 在 `--mode xmlrpc` 下依赖运行中的 FreeCAD（XML-RPC 9875）。它缺依赖时
   **不回答握手**直接崩，会让 attach 超时并回滚插件。因此 `freecad` 模式先做端口预检
   （`preflight.go`），不可达即刻降级。实测：FreeCAD 未运行时 2.2 s 内降级并给出原因。

**实测**

- 配置齐全 + 干净端口：冷启动 12.2 s 拉起 OMEdit，`tools/list` 出 10 个工具，`activeModel` 正常。
- FreeCAD 未运行：`cad` 面降级，`model` 面不受影响。
- 桥接单测（含降级面、预检、env 默认值）全绿，`-race` 绿。

## 附录三：TUI 实机验证与三个连带缺陷（2026-12-04）

用 split 栈（`infra/tui` + `infra/hub` + `infra/sessiond`，独立 `SEELEX_HUB_STATE_DIR` 与 `-store`）
在真 pty 里驱动 TUI，验证"切到 mbd-studio 并调用建模工具"。过程中发现并修复三个**不属于插件、
但会让插件在任何真实会话里都用不起来**的缺陷：

1. **空 store 首次启动 TUI 无法建会话**
   - 现象：`enterSession` 在 `session.list` 回 0 行时直接返回「板上没有会话」；`/new` 回到同一入口，
     首条输入永远发不出去。
   - 根因：`tui/driver_client.go` 缺"第一条会话"的引导，而 headless 的 `driverDraft` 早就有
     create→resume→select。
   - 修复：`DriverPortSet` 增 `Lifecycle`（`session.create/resume`），空板时走
     `beginFirstSession`：create → resume → select。
   - 用例：`tui/driver_first_session_test.go`（建会话、幂等、缺端口/失败的可执行报错）。

2. **插件声明的 MCP 工具被 include 挡掉**
   - 现象：`switch_plugin` 回 `total_tools 79 / visible_tools 61`，但 agent 的工具表里
     一个 `mbd-studio__model__*` 都没有；文档却写着「MCP 工具随声明自动进入工具面」。
   - 根因：`visibility.Filter` 把 `include` 当严格准入表，而 MCP 运行名是
     `<插件>__<server>__<tool>`，不在 include 字面量里。`hardware` 的 freecad 工具同样一直在被吞。
   - 修复：`ownedByPlugin`（名字前缀 `<插件名>__`）放行插件自有 MCP 面；`exclude` 仍是硬否决。
   - 用例：`visibility_face_test.go` 的 `TestOwnMCPSurfaceBypassesInclude`、
     `TestVisibleNameAdmitsOwnMCPSurface`。

3. **切插件不失效冻结的工具视图（epoch 不同步）**
   - 现象：可见性修好后，工具表里已有 `mbd-studio__model__activeModel`，调用却回
     `tool "..." unavailable in toolset epoch 0`。
   - 根因：`frozenToolRuntime` 按会话冻结 `toolCatalogBySID`，插件切换/MCP 加载发生在回合外，
     没有任何入口清它。
   - 修复：`Runtime.InvalidateToolEpochs()` 清冻结视图并递增 epoch；挂在 `switch_plugin`
     （含 `switch_mode`）、`plugins_reload`、`mcp_load` 三处。
   - 用例：`runtime_tool_epoch_test.go` 的 `TestInvalidateToolEpochsDropsFrozenViews`。

**TUI 实测结果（修复后）**

```
switch_plugin {"plugin":"mbd-studio"} → total_tools 79, visible_tools 19
activeModel                            → Error: No active model        ← OMEdit 的真回答
getSourceCode Modelica.Blocks.Examples.PID_Controller → 返回完整源码（MSL 可用）
sessiond 日志                          → mcp server attached server=mbd-studio__model tools=10
                                        mcp server attached server=mbd-studio__cad tools=0  ← FreeCAD 未运行，按设计降级
```

沿用事实：MCP 工具每次调用仍要人点审批（Proc/Dangerous 动态声明），与 `-permission full` 无关。
