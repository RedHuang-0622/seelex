# 快速开始（Quickstart）——从 clone 到看见界面

> 这份文档的**唯一目标**：拿到仓库的人能在一条命令内把 Seelex 跑起来，并且"跑不起来"
> 的时候能自己读出缺什么。
>
> **判据口径**（照实写，不含"应该能"）：本文件里每一条命令都在 2026-11-04 的
> `windows-amd64` 工作区上由本轮执行过一次，输出片段见 §6；**没有**亲手验证的两件事
> （GUI 窗口、真模型任务）在 §7 逐条标了"未验证"及其原因。

---

## 1. 前置

| 需要 | 说明 |
|---|---|
| Go **1.26+** | `go version` 应打印 `go1.26.x`。构建与测试都要 `GOWORK=off`（仓库里有 `go.work`，工作区模式会改变依赖解析） |
| Git Bash（Windows） | 仓库的脚本是 bash。**路径因人而异**：把 Git 的 bash 放进 PATH（`bash scripts/start.sh` 就能跑），或者直接用你自己的绝对路径——本机是 `G:\Tools\Git\Git\bin\bash.exe`，别照抄别人机器上的 `C:\Program Files\Git\...`，那种路径在本机不存在。Linux/macOS 直接用 `bash` |
| WebView2（仅 GUI） | Windows 上 GUI 依赖 WebView2 Runtime；只用 TUI 不需要 |
| 一个模型密钥 | 填进 `config/accounts.yaml`（这一步之前界面也能起，但发不出真实回合） |

---

## 2. 三步跑起来

```bash
# ① 拿代码
git clone <repo> seelex && cd seelex

# ② 编产物（缺哪个说哪个；编译一律走既有构建脚本，不另造一套）
export GOWORK=off
bash scripts/release.sh --version v0.1.0     # 产出 dist/release/seelex-v0.1.0-windows-amd64/

# ③ 一条命令起前台：板 → 宿主（按需）→ 前端
bash scripts/start.sh
```

`scripts/start.sh` 打印的读数长这样（原文见 §6）：

> ⚠️ **`dist/bin/` 与 `dist/release/` 是两个位置，别混**：`scripts/start.sh` 只认 `dist/bin/`
> （开发形态，由 `scripts/build-jobs.sh` / `scripts/build-dev.sh` 产出）；`scripts/release.sh`
> 打的是可分发的 `dist/release/seelex-<ver>-<os>-<arch>/`，而**发布包里没有 `scripts/`**。
> 要用发布包起，就进那个目录按 §5 的手工步骤来（两个 exe 必须同目录）。

```
[start] 产物：dist/bin/ 就位（dev proto v8 ）
[start] 板：拉起 seelex-hub（日志 /tmp/seelex-hub-xxxx.log）
[start] 板：就绪（pid=…）
[start] 诊断清单（关键/边缘两档）：
   …（见 §4）
[start] 宿主：按需 —— turn.on 打到没有宿主的会话时，板会拉起 seelex-sessiond --role=session
[start] 前端：TUI 驱动形态（SEELEX_TUI_HUB=1）——读写走板子，前台运行；Ctrl+C 退出
```

**顺序为什么是"板 → 前端"**：前端的收工口要连上板子（连不上就退化成"只断连接"）；
宿主不在启动序列里，它归**板**调度——`turn.on` 打到没有宿主的会话上，板会按需拉起
`seelex-sessiond --role=session`。这就是"少起了一个进程"这个疑问的答案。

---

## 3. 产物与布局（为什么全部平铺在一个目录）

`scripts/release.sh` 产出的是**平铺**的一个目录：

```
seelex-v0.1.0-windows-amd64/
  seelex.exe          seelex_tui.exe     seelex_gui.exe
  seelex-hub.exe      seelex-sessiond.exe
  config/             plugins/
  START.md  README.md  LICENSE  CHANGELOG.md  VERSION  SHA256SUMS
```

不能改成 `bin/` 子目录，因为三条发现规则都写死在代码里（脚本改不动）：

1. `seelex-hub` / `seelex-sessiond`：按 **exe 同目录**找（`boot/residency.go`）；
2. 配置：`config/<name>`（CWD）→ `<name>`（CWD）→ **`<exeDir>/config/<name>`**
   （`internal/startup/paths.go` 的 `RuntimeConfigChain`）；
3. 插件：**`<exeDir>/plugins`** 在责任链上（`$SEELEX_PLUGINS` 之后、CWD 之前）。

`config/accounts.yaml` **不会被打包**（凭据永不出主机）；包里只有 `*.example.yaml`。

---

## 4. 看不清就先诊断：`--diagnose`

```bash
bash scripts/start.sh --check        # 只体检：产物齐不齐、板通不通，不起任何进程
bash scripts/start.sh --board-only   # 只起板 + 打印诊断清单；脚本退出时会把板停掉（trap EXIT → kill hub）
./seelex.exe --diagnose              # 单独看清单（在 release 目录里，或 dist/bin 里）
```

> **`--board-only` 不是"把板留在后台"**：它起板、跑一次诊断、把读数打给你，然后脚本退出时
> 按 EXIT trap 把板停掉（`scripts/start.sh` 的 `trap ... kill "$hub_pid"`）。要一个长期在跑的板，
> 用前台形态 `bash scripts/start.sh`（前端挂着，Ctrl+C 一起退）——今天没有"只留板、脚本退掉"
> 这个模式，别按它去设计后续步骤（2026-11-04 复核实测：脚本退出后紧接着 `--diagnose` 会判
> `UNVERIFIED` / exit 1，就是这个原因）。

清单把驱动端口按 **关键/边缘** 两档打印成人话，四种状态：

| 标记 | 含义 | 你要做什么 |
|---|---|---|
| `[ok]` | 这一格能用 | 无 |
| `[MISSING]` | **关键**端口缺 → 这个前端不能运行 | 看诊断结论那行点名缺的是哪一格（括号里给了它所属的 unit），按单元升对应产物：handler 类在 `seelex-hub`、读面执行体在 `seelex-sessiond`、前端是 `seelex_gui`/`seelex_tui` |
| `[DEGRADED]` | **边缘**端口缺 → 该面板退场、其余照常 | 界面会说明原因；不影响主链路 |
| `[UNVERIFIED]` | 板子没连上，这一格**判不了** | 按输出最后一行的"下一步"做 |

清单与判据同源（`boot/driver_ports.go` 的 `driverPortGrades`），不是另抄一份说明文字；
`ok` / `MISSING` 用 ASCII 而不是 ✅/❌，因为 Windows 控制台的代码页会把符号打成问号。

三种"板不在"的情况给**三条不同**的下一步（这是现场最常见的岔路）：

| 输出 | 意思 | 下一步 |
|---|---|---|
| `板状态：没起过` | `hub.endpoint.json` 不存在 | `bash scripts/start.sh --board-only` |
| `板状态：旧板子留下的残档` | 文件在，但协议版本对不上（旧产物） | 停掉旧板，用**同一份** release 里的 `seelex-hub` 重起 |
| `板状态：发现文件在，但连不上` | 文件在、进程已死 | 删掉 endpoint 后重起板 |

---

## 5. 手工起（没有脚本时的等价步骤）

发布包里没有 `scripts/`，等价的手工步骤是（**两个 exe 必须在同一目录**）：

```bash
cd seelex-v0.1.0-windows-amd64
cp config/accounts.example.yaml config/accounts.yaml   # 填一个模型密钥
./seelex-hub --exit-when-drained &                     # ① 板
./seelex_tui                                           # ② 前端（或 ./seelex_gui）
```

停：`taskkill /PID <hub pid> /F`（pid 见 `<state_dir>/hub.endpoint.json`；板子自己会在
收到 `board.shutdown` 且宿主清零后按 `--exit-when-drained` 退出）。

---

## 6. 本轮实际执行的命令与输出（可核对）

用到两个脚本：`scripts/release.sh`（打包）、`scripts/start.sh`（一键启动）。

| # | 命令 | 结果 |
|---|---|---|
| 1 | `bash scripts/release.sh --version dev` | exit 0；五个产物 + `config/`(6 files) + `plugins/`(50 files) + `SHA256SUMS` |
| 2 | 同上 `--skip-build` 连跑两遍，比对 `SHA256SUMS` | 两遍逐字节相同（`idempotent=SAME`） |
| 3 | `./seelex.exe --version`（release 目录内） | `dev` / `proto v8` 两行——平铺布局下产物找得到配置 |
| 4 | `./seelex.exe --diagnose`（无板，且 state_dir 里有 proto v6 残档） | 关键 5 / 边缘 4 全部 `[UNVERIFIED]`；末行点名"旧板子留下的残档"；**exit 1** |
| 5 | `bash scripts/start.sh --check`（无板） | `板：不通（--check 不启进程）`；exit 0 |
| 6 | `bash scripts/start.sh --board-only` | 板拉起并就绪；清单 9 格全 `[ok]`；`结论：可用（关键端口齐全）` |
| 7 | `./seelex.exe --diagnose`（板在跑） | `兼容：板 v8 = 本进程 v8`、`板状态：已连上（hello 完成）`、9 格全 `[ok]`；**exit 0** |
| 8 | `bash scripts/start.sh --check`（板在跑） | `板：复用已在跑的实例` |
| 9 | `bash scripts/start.sh --frontend tui` | TUI 以驱动形态起来：日志里有 `observer.register observer=seelex-tui kind=tui` 与 `session.list` 回执，随后 bubbletea 渲染出界面帧 |

第 9 条的一个真实读数（也是第一次跑就该看到的东西）：板子上还没有任何会话时，TUI 会
打印 `session.snapshot 失败…没有会话 → session.list 返回 0 行` 并停在空会话界面——这是
**空板**，不是故障。新建一个会话（界面里按提示）才有东西可聊。

---

## 7. 未验证清单（照实标，别当成已验收）

| 项 | 状态 | 原因 |
|---|---|---|
| GUI 窗口（`--frontend gui` / `seelex_gui.exe`） | **未验证** | 会在用户桌面上开窗口（本轮纪律：不抢前台、不动用户窗口），只验证到产物存在与 `--version` 同源 |
| 真模型回合（配 accounts → 发一句话） | **已验证（2026-11-04，W7 代跑）** | 两次真实调用各 <1s，回执 + 事件 + 板日志三方对齐：见 `w7-run-report.md` §1/§2.4。**但会话行没落盘**（`session.snapshot` 回 `rows:[]`），界面刷新后对话区是空的——同一个文件 §3 缺陷 3 |
| TUI 的**交互**（敲键盘、审批卡、Alt+S） | **未验证** | 本轮是在非交互管道里跑的，只验证到"起来 + 注册 + 渲染 + 读面回执" |
| `git clone` 本身 | **未验证** | 本轮在已存在的仓库工作区里执行 §2 的 ②③ |
| 会话行落盘（回合结束后 `session.snapshot` 能不能读到对话） | **已验证（2026-11-04 修复）** | 曾只有 mono 路写行，宿主直路零正文行 → `total_rows:0`；`f8041ebe` 接上 message 行投影后真回合复验 `last_seq=2 total_rows=2`。边界：宿主直路只投影用户/助手两行，工具步与推理不进会话行 |
| `split` 拓扑（关掉前端不影响会话） | **TUI 已验证；GUI/headless/backend 仍不可用** | TUI：`-topology=split -frontend tui` 真进程判据绿（前端被杀后板与会话仍在、新前端接得回，`TestSplitFrontendExitKeepsTheSession`）。GUI/headless/backend：仍由 `splitFrontendNotWired` 点名拒绝，原因是它们的驱动迁移（把 `gui/bridge.go` 方法体换成 `DriverPorts`）还没做——`-topology=mono` 因此保留，专供这三种前端 |

> **§2 里"宿主按需"那句话的来源**：它到 2026-11-04 才第一次被证伪又修好——
> 发布出来的 `seelex-hub` 当时**没有**装配宿主启动器（`boot.HubHostLauncher` 全仓无调用点），
> 冷会话 `turn.on` 一律回 `HOST_UNREACHABLE`。修法与现场见 `w7-run-report.md` §3 缺陷 2。


---

## 8. 排错三连

1. `bash scripts/start.sh --check` —— 缺产物还是缺板？一行回答。
2. `./seelex.exe --diagnose` —— 板在不在、能不能握手、端口缺哪一格。
3. 板子的日志：`scripts/start.sh` 会把 hub 的输出落到一个临时文件并在退出前打印路径；
   板起不来时脚本会**贴日志尾巴**再退出（退出码 3）。
