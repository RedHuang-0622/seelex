# Infra 二进制拆分与根目录入口（开发文档）

> 状态：**目标设计，未改代码。**
> 前置：`docs/arch/session-process-split.md`（会话宿主拆分）、`docs/arch/control-board-and-driver-api.md`（控制板与驱动 API）。
> 本文回答：**拆成哪几个二进制、放在哪、怎么构建、根目录怎么暴露 `seelex_gui` / `seelex_tui`、多进程怎么不死锁不僵尸。**

---

## 0. 三句话结论

1. **`infra/` 只放"薄 main + 装配"，不放业务**。领域代码仍在 `application/` `kernel/` `backend/`；`infra/*/main.go` 只做三件事——解析 flag、装配依赖、跑起来。任一 `infra` 二进制源码超过 ~200 行，就说明业务正在往里长，必须打回。
2. **根目录暴露 `seelex_gui` / `seelex_tui` 受 Go 的硬约束**：同一目录只能有一个 `package main` 与一个 `main()`。所以这两个是**同一根 package 的两次构建**（用构建标签 + `-ldflags` 区分，仓库现有做法正是如此：`boot/frontend_gui.go` 用 `//go:build gui`、构建脚本传 `-X …DefaultFrontend=gui`），产物名由 `go build -o` 决定。
3. **存储层已经为多进程留了臂，但必须显式打开并守纪律**：`limits.runtime.allow_multi_process`（`store/root/data_root_lock.go`）默认**独占数据根**（第二个进程 `ErrDataRootLocked`），打开后允许多开且要求**同一份记录只有一方写**。这条恰好对应本文的分工：**`sessiond` 只写自己那一个会话；跨会话的破坏性操作（淘汰、退役、索引重建、保留策略）收归 `hub` 一方。**

---

## 1. 二进制清单

| 产物 | 源码目录 | 职责 | 生命周期 | 谁拉起 | 源码上限 |
|---|---|---|---|---|---|
| `seelex-hub` | `infra/hub/` | 控制板：会话索引、路由、租约仲裁、LRU/唤醒、观察者扇出；**跨会话破坏性操作的唯一 owner** | 常驻（单实例） | 驱动按需拉起 / 开机自启 | ~200 行 |
| `seelex-sessiond` | `infra/sessiond/` | 一会话一进程的宿主：跑该会话的 agent 循环、工具、作业、审批发起、事件追加 | 按需（LRU 可淘汰） | hub | ~200 行 |
| `seelex-sessiond --role=subsession` | 同上（同一二进制） | 子会话宿主：subagent / teammate，**有独立 pid，不单独领租约**；teammate 由 `--plugin` / `--system-prompt-file`（或 `--spec`）装配，见 §1.2 | 随父会话 | sessiond | — |
| `seelex_gui` | 仓库根（`//go:build gui`） | 驱动：Wails 窗口 + 托盘 + 渲染 + 命令 | 用户决定 | 用户 / 自启（`--tray`） | — |
| `seelex_tui` | 仓库根（默认标签） | 驱动：Bubble Tea | 用户决定 | 用户 | — |
| `seelex`（可选） | 仓库根 / `infra/cli` | 驱动：脚本与诊断（`hub status`、`session ls`） | 一次性 | 用户 | — |

### 1.1 为什么 subsession 复用 `sessiond` 而不单开二进制

- 代码 99% 相同（同一个会话运行时，只是 `Role=subsession` 时禁掉子会话再嵌套、上限更紧、事件信封带 `parent_upid`）；
- 独立二进制会让**构建、打包、版本一致性**三处成本翻倍，且极易版本漂移（协议版本不一致导致的 `EPOCH_STALE` 类故障最难查）；
- "subsession 有 unique pid" 是**进程事实**，与"是否同一个可执行文件"无关。

> 若坚持"每个领域一个二进制"，落法是多一个 `infra/subd/main.go` 薄壳（10 行：`sessiond.Run(role=subsession)`），**不复制任何实现**。这条作为可选形态保留。

### 1.2 teammate 的装配参数（`--plugin` / `--system-prompt`）

`--role=subsession` 复用同一二进制，但 teammate 与普通 subagent 的差别就在**装配**上。参数必须能表达既有语义、不新造一套——它们逐一对应 `contract/dto/agentteam.go` 的 `TeamMember` 字段：

| flag | 对应既有字段 | 说明 |
|---|---|---|
| `--role=session\|subsession` | — | 决定能否再嵌套、上限更紧、事件信封带 `parent_upid` |
| `--parent-upid` | — | 父会话 UPID；缺失则拒绝启动（subsession 不许无父） |
| `--kind=subagent\|teammate` | `RoleKind` | teammate 才允许 `--plugin` / `--system-prompt*` |
| **`--plugin=<name>`（可重复）** | `TeamMember.Plugins` | 按会话插件装配；空 = 不覆盖（继承宿主装配、技能目录不注入） |
| **`--system-prompt-file=<path>`** | `TeamMember.SystemPrompt` | 员工提示词（角色配置既有字段） |
| `--tools-policy=<readonly\|readwrite>` | `ToolsPolicy` | 权责档 |
| `--permission-group=<group>:<bits>`（可重复） | `PermissionGroups` | 逐格装配 |
| `--model-policy=<...>` | `ModelPolicy` | 模型档位 |
| `--spec=<path>` | 以上全部的打包形态 | **生产推荐**：JSON（`TeamMember` 形状 + 场地/执行面/租约） |

**三条硬规矩**

1. **`--system-prompt` 不走内联。** 命令行在 Windows 上对其他进程可见（任务管理器/WMI 可直接读），提示词是产品资产、也可能是敏感上下文；命令行还有 ~32KB 上限与引号/编码问题。所以生产用 **`--system-prompt-file` 或 `--spec`**（0600 临时文件，sessiond 读完即删）；`--system-prompt=<inline>` 仅供调试，且启动时必须打一条"内联提示词会暴露在进程列表中"的显式警告。
2. **权限不随插件走**（仓库既有硬规则，`contract/dto/agentteam.go:113`）：插件只带能力（技能/提示词/工具收窄），`--plugin` **永不放宽**权限，工具面 = 权限面 ∩ 插件面。CLI 面同样成立——leader 不能靠给 teammate 传插件来提权。
3. **`--spec` 与单体 flag 同时出现时以 `--spec` 为准并显式告警**，不做静默合并（合并出的装配无法复现）。


---

## 2. 目录与纪律

```text
seelex/
├── main.go                     根 package：唯一 main()（按构建标签选默认前端）
├── infra/
│   ├── hub/main.go             → seelex-hub
│   ├── sessiond/main.go        → seelex-sessiond（--role=session|subsession）
│   ├── dot-sessiond/main.go    → seelex-dot-sessiond（--role=dot-session）
│   └── cli/main.go             → seelex（可选）
├── boot/
│   ├── sessiondapp/            会话宿主共享内核（SessiondOptions / RunSessiond）
│   ├── sessiondworkerapp/      seelex-sessiond 专属工具装配（Registrars）
│   ├── dotsessiondapp/         seelex-dot-sessiond 专属装配（Run + Dot hooks）
│   ├── hubapp/ supervisorapp/ frontendapp/  其它产物的组合根
│   └── shared/                 角色/拓扑等共享词表
├── application/ kernel/ backend/ contract/ store/   ← 业务仍在这里
├── gui/ tui/ console/ headless/ ← 驱动（逐步瘦身成"纯客户端"）
└── scripts/                    构建脚本（四产物 + Dot 第五产物）
```

**单二进制组合根落位（2026-12-11）**：产品专属实现住 `boot/<product>app`，`infra/*/main.go`
只留解析/装配/Run。该约定来自 GUI 瘦身先例（`boot/supervisorapp` + `infra/gui`），
2026-12-11 推广到两个 sessiond 变体：Dot 专属工具/人设/归并/摘要刷新 → `boot/dotsessiondapp`，
工程会话专属工具 → `boot/sessiondworkerapp`。历史教训：M6-2（`57c8fdb1`）曾把 Dot 代码
搬进 `infra/dot-sessiond` 以裁剪闭包，结果 infra 长出业务与超限文件；正确落位是"产品专属
boot 包"，不是"infra 包变大"。新增这类包时，`e2e/sessiond_binary_boundary_test.go` 的
三条闭包上限可以按**结构性 +1** 上调并在测试注释写明理由，但不得为了掩盖业务回流而上调。

**三条铁律**

1. **依赖方向**：`infra/* → boot|application`，**不得反向**；`application` 不得 import `infra`。
2. **`infra` 里禁止出现业务分支**：不允许出现"如果是 GUI 就……""如果是会话就……"这类逻辑——那属于 `application` 的策略。
3. **每个二进制必须自带三个自检**：`--version`（含 protocol 版本）、`--help`、`--health`（hub 与 sessiond 用；不依赖外部服务也能返回自身状态）。

---

## 3. 根目录入口：Go 的约束与三种做法

**约束**：同一目录只能有一个 `package main`，且同一个包内 `func main()` 只能出现一次（构建标签互斥的文件除外）。所以"根目录两个可执行文件"只能是**同一 package 的两次构建**。

| 方案 | 做法 | 优点 | 缺点 | 结论 |
|---|---|---|---|---|
| **A（推荐，改动最小）** | 根 `main.go` 保留；`boot` 按 build tag 选默认前端（现状即如此）；构建脚本 `-o` 决定产物名 | 零结构改动；与现有 `boot/frontend_gui.go`/`frontend_tui.go` 完全一致 | 两个产物的 `main()` 是同一个（入口逻辑不能分叉太多） | ✅ 采用 |
| B | 根目录放 `main_tui.go`（`//go:build !gui`）与 `main_gui.go`（`//go:build gui`），各自 `main()` | 两个入口可以显著分叉（GUI 要 Wails 选项、TUI 要 Bubble Tea 程序） | 两个文件必须保持同步的最小纪律；IDE 容易只看到一半 | 若 A 的 `boot` 分层开始变味，就升到 B |
| C | 根下建 `seelex_gui/`、`seelex_tui/` 两个目录 | 产物名=目录名，清晰 | **违反"暴露在根目录"的要求** | ❌ |

**产物名与源码名的区别要写清楚**：`seelex_gui`/`seelex_tui` 是**文件名**，由 `go build -o` 给出；源码位置在方案 A 下仍是根 package。用户双击的是产物，不是目录。

现有构建命令（`scripts/build-dev.sh`）就长这样，本轮只是**加两个 infra 产物**：

```bash
# TUI 驱动（默认标签）
go build -trimpath -ldflags "-s -w -X .../buildinfo.Version=$VERSION" -o seelex_tui .
# GUI 驱动（gui 标签 + 默认前端）
go build -tags "gui,desktop,production" -trimpath \
  -ldflags "-s -w -H windowsgui -X .../buildinfo.Version=$VERSION -X .../buildinfo.DefaultFrontend=gui" \
  -o seelex_gui .
# 控制板
go build -trimpath -ldflags "-s -w -X .../buildinfo.Version=$VERSION" -o seelex-hub ./infra/hub
# 会话宿主
go build -trimpath -ldflags "-s -w -X .../buildinfo.Version=$VERSION" -o seelex-sessiond ./infra/sessiond
```

---

## 4. 生命周期与进程治理

### 4.1 端到端启动链

```mermaid
sequenceDiagram
  participant U as 用户
  participant G as seelex_gui / seelex_tui
  participant H as seelex-hub
  participant S as seelex-sessiond
  U->>G: 双击 / --tray
  G->>G: 读 hub.endpoint.json（不存在则进入 4.2）
  G->>H: hello{expected_hub} + observer.register
  H-->>G: welcome + replay/synced
  G->>H: turn.on{session_id, client_msg_id, input}
  H->>S: 按需 spawn（UUID + lease epoch）
  S->>H: host.register{upid, surface, site}
  H->>S: host.deliver
  S-->>H: host.append / host.approval.open
  H-->>G: push event / board_event
```

### 4.2 谁拉起 hub

- 驱动连接失败 → 在 `<exe_dir>/seelex-hub[.exe]` 找二进制并拉起（`SEELEX_INFRA_DIR` 可覆盖）→ 轮询 endpoint 出现（有界，2s）→ 重新握手；
- `--no-autostart` 关闭该行为（CI/只读场景）；
- 拉起失败必须**显式报错并给下一步**（"请先运行 seelex-hub，或设置 SEELEX_INFRA_DIR"），不静默降级成"进程内直连"——那会让架构退回到今天的样子而没人发现。

### 4.3 孤儿与僵尸

| 机制 | 作用 |
|---|---|
| hub 单实例锁 | 不会出现第二个板子 |
| **Windows Job Object**（`KILL_ON_JOB_CLOSE`，hub 持有） | hub 崩溃/被杀 → 其下 sessiond 全被系统回收，不留孤儿 |
| sessiond 父句柄监听 | 非 Windows 平台用父 pipe EOF 触发自杀 |
| endpoint 文件原子写 + 退出即删 | 防"僵尸发现" |
| lease `epoch` 递增 | 兜底：即使有僵尸 sessiond 活着，它的 append 也被 `EPOCH_STALE` 拒绝 |

### 4.4 四级退出语义（必须区分，否则用户无法理解"关掉窗口为什么还在跑"）

| 动作 | 结果 |
|---|---|
| 关窗 / 驱动进程退出 | **只是观察者离线**；hub 与 sessiond 继续 |
| 托盘 → 退出 | 停 hub：先 `drain` 所有会话（有界），再退出；有运行中会话时二次确认 |
| `seelex-hub stop --graceful` | 同托盘退出（脚本用） |
| `kill -9` hub | sessiond 由 Job Object 回收；下次启动按 `lease_epoch` 上浮 → 会话可 `resume` |

### 4.5 headless → hub 内置调试驱动（已定）

**决定**：`headless/` 不再做"GUI 进程里的控制面"，而是**合并进 hub，作为 `driver_kind=debug` 的一个内置驱动**，走同一套驱动 API（`observer.register` / `turn.on` / `turn.off` / `interaction.answer`）。

理由：它是今天唯一"绕过 GUI 直接驱动 Bridge"的第二真相来源；拆分后若保留旧形态，就会出现"GUI 一条路、headless 一条路、hub 一条路"的三份事实。

| 项 | 今天 | 合并后 |
|---|---|---|
| 载体 | GUI 进程内的 127.0.0.1 HTTP 控制面（`SEELEX_HEADLESS_PORT`） | `hub` 内置调试驱动（同一进程，不开独立端口；端点写在 `hub.endpoint.json` 的 `debug_*` 段） |
| 能力面 | `headless/dependencies.go` 的窄端口（按 owner 切分） | 同一套 owner 端口，只是经驱动 API 远程化；**切分不变** |
| 冒烟驱动 | 外部脚本打 `/rpc` + `/events` | 外部脚本 `seelex-hub debug rpc --method ...`（同进程直调，仍是同一份端口） |

**测试定向（这条是 headless 存在的真正价值）**：调试驱动必须能把一次冒烟**钉到指定的 provider 与 worker** 上，否则复现不稳定：

| 参数 | 作用 |
|---|---|
| `--provider=<name>` | 指定账号池里的 provider/账号，避免"这次恰好用了另一个账号"导致的差异 |
| `--worker=<session_id>` 或 `--worker=auto` | 指定目标会话（`auto` = 现开一个临时会话，测完回收） |
| `--surface=<local\|ssh:host>` | 指定执行面，覆盖项目默认绑定 |
| `--record=<dir>` / `--replay=<dir>` | 记录/回放事件流，用于回归（对齐 `_probe` 与既有 probe 测试的做法） |

**判据**：
1. `seelex_gui` 与 `seelex-hub` 都不再监听 127.0.0.1 上的 headless 端口（`netstat` 验证），但冒烟脚本的等效能力全部可用；
2. 调试驱动指定 `--provider` 后，宿主实际使用的 provider 与之一致（可从事件里的 provider 标记验证）；
3. 关闭调试驱动后，正常驱动不受影响（同一 hub 内互不干扰）。

---

## 5. 存储：多进程臂与单一 owner 纪律

| 场景 | 今天 | 拆分后 |
|---|---|---|
| `allow_multi_process` 默认 | 第二个进程 `ErrDataRootLocked`（独占数据根） | **必须显式设为 true**，否则 sessiond 起不来 |
| 写入纪律 | 单进程，随便写 | **每个进程只写自己那一个会话的记录**（`session-<mainID>/…` 与 `subagents/<mainID>-<subID>.json`） |
| 跨会话破坏性操作（淘汰、退役、保留策略、索引重建） | 由单进程统一做 | **收归 hub 单方**；sessiond 请求 → hub 执行 |
| 并发写不同会话 | 不存在 | 允许（存储已按会话目录分片） |
| 并发写同一会话 | 不存在 | **由 lease 挡住**（`EPOCH_STALE`），不靠文件锁 |

**判据（红灯先行）**：
1. 两个 sessiond 并发写**不同**会话，各 1000 条 append，无错误、无交叉污染；
2. sessiond 试图删除/退役**别人**的会话 → 显式拒绝（不是静默失败）；
3. `allow_multi_process=false` 时启动第二个 sessiond → 明确报 `ErrDataRootLocked` 并指路配置项。

---

## 6. 构建、打包、版本一致性

### 6.1 `scripts/build-dev.sh` 的产出表

| 产物 | 标签 | 关键 ldflags | 输出 |
|---|---|---|---|
| `seelex_tui` | （默认） | `Version` | `dist/bin/seelex_tui(.exe)` |
| `seelex_gui` | `gui,desktop,production` | `Version`、`DefaultFrontend=gui`、`-H windowsgui` | `dist/bin/seelex_gui(.exe)` |
| `seelex-hub` | （默认） | `Version` | `dist/bin/seelex-hub(.exe)` |
| `seelex-sessiond` | （默认） | `Version` | `dist/bin/seelex-sessiond(.exe)` |

- **版本一致性**：四个产物共享 `internal/buildinfo.Version`；`contract/hub.ProtoVersion` 是协议版本，`hub` 与 `sessiond` 必须同源编译，不匹配时 hub 拒绝注册（`VERSION_UNSUPPORTED`）；
  P0 施工口径（leader 纠偏）：`contract/hub` 由并行工作项 `wi-p0-contract` 交付，本工作项**不在其包内新增文件**（曾误加 `contract/hub/proto_version.go` 导致该包重复声明 `ProtoVersion`、编译失败，已删除）。`--version` 的 proto 行与 `--health` 的 `proto_version` 只读 `boot/sessiond.go` 的那一个同包名 `protoVersion`：`wi-p0-contract` 未合并时是同值占位 `const protoVersion = 1`（带 `TODO(P1)`），合并后改为 `const protoVersion = contracthub.ProtoVersion`，两种形态都不自带第二处字面量。判据因此只要求「四个产物 `--version` 的 `Version` 一致」，协议版本允许来自该声明点；`infra/` 不得 import `contract/hub`（`test/infra_imports_test.go` 断言）；
- 兼容（已定：留过渡）：`dist/dev/seelex.exe`、`dist/seelex-gui-dev/seelex-gui.exe` 保留，改为**指向新产物的薄启动器**（打印一行"已改由 dist/bin/seelex_tui 提供"后 exec），避免用户脚本与快捷方式立刻断；过渡期定为两个版本周期，之后删除。
- 体积：4 × ~30MB；继续用 `-s -w -trimpath`，并在发布包里只带 4 个二进制 + `config/` + `plugins/`；
- **post-commit 钩子**：仍按"改了非测试 `.go` / `gui/frontend/dist/**` 就重建"判定，但产物从 2 个变 4 个——建议 hub/sessiond 永远重建（小），GUI 仍按需（大）。

---

## 7. 里程碑（I0–I5）

> 与 C 系列的关系：I0/I1 可立即开始（纯结构）；I2 依赖 C0 契约；I3 依赖 C4（驱动瘦身）；I4 依赖 C6（常驻恢复）。

### I0 — 目录与骨架（1 天）
建 `infra/hub`、`infra/sessiond` 两个薄 main + `boot/hub`、`boot/sessiond` 装配函数；cmd flag 只支持 `--version/--help/--health`。
**判据**：`go build ./...` 绿；四个二进制都能 `--version` 打印同一 `Version` 与 `ProtoVersion`；`infra/` 下无业务 import（用脚本或 lint 断言）。

### I1 — 构建与产物（1 天）
`scripts/build-dev.sh` 出 4 个产物到 `dist/bin/`；旧路径留薄启动器。
**判据**：干净检出执行脚本 → 4 个文件存在且 `--version` 一致；`dist/bin` 双击 GUI 能起（TUI 能跑）；post-commit 后产物 mtime 刷新。

### I2 — 存储多进程臂（1–2 天，依赖 C0）
打开 `allow_multi_process`，按 §5 的纪律接线：sessiond 只写自己；跨会话操作走 hub。
**判据**：§5 的三条判据全绿；另加一条：`allow_multi_process=true` 下 hub 重启，sessiond 的 append 仍被正确 fencing（不因配置变化而绕过租约）。

### I3 — 驱动瘦身（3–5 天，依赖 C4）
`seelex_gui` / `seelex_tui` 变成纯驱动：不再直接持有 `application.Service`，改走 hub 的远端端口实现（`boot/frontend_*.go` 的端口切分不变）。
**判据**：驱动二进制不再 import 引擎装配（可用 `go list -deps` 断言）；关掉驱动后会话继续跑。

### I4 — 进程治理（2 天，依赖 C6）
Job Object / 父句柄、四级退出、崩溃矩阵。
**判据**：`kill -9` hub 后无孤儿 sessiond（`ps` 验证）；托盘退出会先 drain；`seelex-hub stop` 幂等。

### I5 — headless 并入 hub（1–2 天，依赖 C1b）
按 §4.5：`driver_kind=debug` 内置驱动 + `--provider` / `--worker` / `--surface` / `--record|--replay` 定向；旧 `SEELEX_HEADLESS_PORT` 控制面在过渡期内保留但**默认关闭**，过渡结束删除。
**判据**：§4.5 三条判据全绿；现有冒烟脚本改一行即可跑通（能力面等价）。

---

## 8. 反模式

1. **在 `infra/` 里写业务**：会立刻长出第二份实现（`workunit-single-lifecycle-one-implementation.md` 的老问题）。
2. **为 subsession 复制一套二进制与实现**：版本漂移的源头。
3. **驱动拉不起 hub 就偷偷退回进程内直连**：架构退化且无人察觉。
4. **让 sessiond 做跨会话操作**（淘汰别人的会话/重建索引）：多进程下必然打架。
5. **靠文件锁防同会话双写**：那是 lease + epoch 的职责，文件锁只防数据根级别的互斥。
6. **四个产物各自一套版本号**：协议版本必须同源。

---

## 9. 开放问题

1. **`hub` 是否也承担"仓库根/项目"级能力**（worktree 池、插件装配缓存）？建议 hub 只管运行时，项目级仍由 application 层按需计算。
2. ~~`headless/` 的新定位~~ —— **已定**：并入 hub 作为 `driver_kind=debug` 内置驱动，见 §4.5 / I5。剩下一个子问题：`console/`（后端诊断台）是否也走同一条 debug 驱动通道，还是暂时保留独立入口？
3. **发布包是否带 `seelex-sessiond` 独立更新能力**：若允许独立升级，hub 需要"最小可兼容 sessiond 版本区间"的策略。
4. **macOS/Linux 的 Job Object 等价物**：进程组 + `prctl(PR_SET_PDEATHSIG)`（Linux）/ `kqueue` 父进程监视（macOS），需要各自写一条判据。
5. **`--spec` 文件的清理时机**：sessiond 读完即删（更安全）还是保留到会话结束（便于事后审计装配来源）？二者都有道理，倾向"读完即删 + 把 spec 的 hash 写进会话事件"。
