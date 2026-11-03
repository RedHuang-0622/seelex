# W7 首次运行闭环代跑记录（D24）—— 2026-11-04

> 判据原文：**安装 → 配 accounts → 跑通一个真实任务，30 分钟内**。
> 这份文件只写**执行过**的东西：每条命令都跑过，每段输出都是从日志里贴的。
> 没打通的三处写在 §5，不当成绩。

本机：`windows-amd64`，Go `go1.26.1`，bash `G:\Tools\Git\Git\bin\bash.exe`。
安装目录：`tmp/w7-install/`（`tmp/` 在 `.gitignore` 里，不进版本库）。
`config/accounts.yaml` **只从仓库拷进安装目录，内容未打印、未提交**（拷入后 3703 字节）。

---

## 1. 计时（判据的唯一硬指标）

| 时刻 | 事件 |
|---|---|
| 00:32:19 | 开始：`scripts/release.sh --version w7` 打包 |
| 00:32:47 | release 完成（5 个产物 + `config/` 6 档 + `plugins/` 50 档 + `SHA256SUMS`），**28s** |
| 00:33:16 | 解到 `tmp/w7-install/`、拷入 `config/accounts.yaml`，**29s** |
| 00:33:56 | `seelex-hub` 起来（带 `--debug-endpoint 127.0.0.1:0`） |
| 00:34:25–00:34:53 | **第一次诊断失败**：`HUB_MISMATCH`（见 §3 缺陷 1） |
| 00:35:02 | 手工起宿主 `seelex-sessiond --role=session`（绕缺陷 2） |
| 00:35:10 → 00:35:11 | **真实回合 #1** 完成：模型返回 `W7-OK`，**0.82s** |
| 00:35:46 | TUI 驱动形态连板：`observer.register` / `synced` / 进会话 / `session.snapshot` |
| 00:37:12 | 修好启动器的 hub 重起 |
| 00:37:18 | **真实回合 #2**（板自己拉起宿主）完成：`W7-HOST-OK`，**0.72s** |

- **端到端：约 5 分钟**（`00:32:19` → `00:37:19`），其中包含两次缺陷定位与一次改码重编。
- **不含修复的正路：约 1 分钟**（打包 28s + 解包拷配置 29s + 起板 ~3s + 两个真实回合各 <1s）。
- 时间没有花在"装"上，全部花在**两个产品缺陷**上（§3 的 1 与 2）。
- 真实模型调用共 **2 次**（各 ~1s、各 6–8 条事件），没有为了"多跑几条"重试。

---

## 2. 可复跑的步骤清单（每步都是本轮跑过的命令）

> 前提：`GOWORK=off`；`SEELEX_HUB_STATE_DIR` 用来把状态目录钉在安装目录里（缺省是
> `%AppData%\seelex\hub`，那是用户自己的板子，不该拿来试）。

### 2.1 打 release 并"安装"到临时目录

```bash
export GOWORK=off
bash scripts/release.sh --version w7          # → dist/release/seelex-w7-windows-amd64/
mkdir -p tmp/w7-install
cp -r dist/release/seelex-w7-windows-amd64/. tmp/w7-install/
cp config/accounts.yaml tmp/w7-install/config/accounts.yaml   # 只拷；凭据永不出主机、不入库
```

### 2.2 起板（安装目录内，产物靠"同目录"互相找到）

```powershell
cd tmp\w7-install
$env:SEELEX_HUB_STATE_DIR = 'G:\Program\go\seelex\tmp\w7-install\state'   # 必须用**绝对路径**（见缺陷 1）
.\seelex-hub.exe --state-dir 'G:\Program\go\seelex\tmp\w7-install\state' `
                 --store-path 'G:\Program\go\seelex\tmp\w7-install\data\sessions' `
                 --debug-endpoint 127.0.0.1:0
```

板日志（节选，含本轮修复后的那一行）：

```
宿主启动器：G:\Program\go\seelex\tmp\w7-install\seelex-sessiond.exe（唤醒走真进程，drain 后等待 host.register）
索引重建：扫描 1 个会话目录 → 索引 1 行，seq 起点 1 个，失败 0 条，耗时 1.151ms
seelex-hub 就绪：pipe=\\.\pipe\seelex-hub pid=22068 proto=v8 install=seelex-5acba739f25d354a
debug 端点：监听中 tcp 127.0.0.1:58806（仅环回、无鉴权；实际端口以 endpoint 文件为准）
```

### 2.3 装完能用吗：诊断清单

```powershell
.\seelex.exe --version           # → w7 / proto v8 两行
.\seelex.exe --diagnose          # → 关键 5 格 + 边缘 4 格全 [ok]，结论：可用（关键端口齐全），exit=0
```

`--diagnose` 原文（节选）：

```
  兼容：板 v8 = 本进程 v8
  板状态：已连上（hello 完成）
  关键端口    [ok] catalog / reads / turns / answers / observations
  边缘端口    [ok] lifecycle / orphans / residency / subagents
  结论：可用（关键端口齐全）        exit=0
```

### 2.4 真实回合：驱动 → 板 → 宿主

```bash
# ① 建会话（线协议，与前端走同一条 turn/session 面）
./seelex-hub.exe debug rpc --method session.create \
  --params '{"session_id":"w7-run2","title":"W7 run 2"}' \
  --state-dir 'G:\Program\go\seelex\tmp\w7-install\state' --timeout 15s
# → {"session":{...,"state":"dormant"},"created":true}

# ② 发一句（此刻该会话**没有宿主**）
./seelex-hub.exe debug rpc --method turn.on \
  --params '{"session_id":"w7-run2","client_msg_id":"w7-msg-2","input":{"text":"Reply with exactly one line: W7-HOST-OK. Do not use any tools."}}' \
  --state-dir 'G:\Program\go\seelex\tmp\w7-install\state' --timeout 20s
# → {"accepted":true,"turn_id":"turn-w7-run2-1","seq":1}   耗时 75ms（含拉起宿主）
```

板日志（这一行就是"板按需拉起宿主"成立的证据）：

```
[hub] 首次注册 session=w7-run2：epoch 0 → 1；时间线上没有未完成回合，无需补写
[hub] host.register ok: session=w7-run2 epoch=1 pid=7776 takeover=false interrupted=[]
[hub] 唤醒：session=w7-run2 reason=turn.on epoch=1 pid=7776
[hub] host.append ok: session=w7-run2 epoch=1 events=1 last_stored=1 … last_stored=8
```

进程表（三条腿同时在场）：

```
22068 seelex-hub       start 00:37:12
 7776 seelex-sessiond  start 00:37:18     ← 板在 turn.on 那一刻拉起的，没有人手工起
```

真实回合的事件（`data/sessions-json/project-*/session-d8c11e545207eac3/framework-events.json`）：

```
{"seq":1,...,"kind":"turn.started",..."turn-w7-run2-1"...}
{"seq":2,...,"kind":"item.delta","payload":{"delta":"W"...}}
{"seq":3,...,"delta":"7"} {"seq":4,...,"delta":"-H"} {"seq":5,...,"delta":"OST"}
{"seq":6,...,"delta":"-"} {"seq":7,...,"delta":"OK"}
{"seq":8,...,"kind":"turn.completed","at":"2026-11-03T16:37:18.9256021Z",...}
```

### 2.5 前端在不在线（驱动形态）

```powershell
$env:SEELEX_TUI_HUB = '1'
$env:SEELEX_HUB_STATE_DIR = 'G:\Program\go\seelex\tmp\w7-install\state'
.\seelex_tui.exe
```

```
observer.register observer=seelex-tui kind=tui
observer.register 已订阅（synced 帧随后到达）
synced session= seq=0
session.list（列会话）→ session.list 1 行 → 进会话 session=w7-run title="W7 run" state=active
session.snapshot session=w7-run rows=[-] window=200 has_more=false interaction=false
```

`rows=[-]` 不是渲染问题，是缺陷 3（见下）。

---

## 3. 本轮实测到的三个缺陷

### 缺陷 1（已修）：`DeriveInstallID` 归一化顺序错 → 相对 `--state-dir` 起板必判"认错板子"

- 现场：板用 `--state-dir .\state` 起（文档里的写法），`--diagnose` 报
  `HUB_MISMATCH: install_id="seelex-5acba739f25d354a" 与本板 "seelex-890e518270457c90" 不一致`，
  9 格全 `[UNVERIFIED]`、exit 1 —— 现象是"板明明在跑，清单说连不上"。
- 根因：`boot/hub_endpoint.go` 的 `DeriveInstallID` 先 `strings.ToLower` 再 `filepath.Abs`，
  相对路径只把末段 `state` 小写，CWD 那一段保留原大小写 → 同一目录两种写法两个 id。
  实测两个哈希：`g:\...\state`→`5acba739f25d354a`，`G:\...\state`→`890e518270457c90`。
- 修法：**先 Abs 再小写**（`boot/hub_endpoint.go`），回归用例
  `boot/hub_endpoint_test.go::TestDeriveInstallIDTreatsRelativeAndAbsoluteAsOneInstall`（先红后绿）。

### 缺陷 2（已修）：发布出来的 `seelex-hub` 没有装配宿主启动器 → 冷会话 `turn.on` 一律 `HOST_UNREACHABLE`

- 现场：`turn.on` 回
  `HOST_UNREACHABLE: 会话 "w7-run" 没有活宿主，且本板不能拉起宿主: hub/server: 未装配宿主启动器（HostLauncher 为空）`。
- 根因：`boot/hub_launch.go` 的 `HubHostLauncher` **有实现、有注释，全仓没有调用点**；
  `infra/hub/main.go` 构造 `boot.HubOptions` 时也没给 `Launcher`。于是 §2.4 那条"板按需拉起宿主"
  在发布产物里是空话（`docs/.../quickstart.md` §2 的措辞因此一直没被证伪过）。
- 修法：`infra/hub/main.go` 在 `--version`/`--health` 之后、`RunHub` 之前
  `opts.Launcher = boot.HubHostLauncher(opts)`（放在打印之后，因为该函数会打一行说明，
  会破坏"`--version` 正好两行"）。实测：`[hub] 唤醒：session=w7-run2 reason=turn.on epoch=1 pid=7776`。
- 注意：这一格**没有**单测覆盖（要真产物），本轮用真进程跑通当证据。

### 缺陷 3（未修，交 owner）：回合跑完、事件有、**会话行是空的**

- 现象：`framework-events.json` 有 `turn.started` + 5～7 条 `item.delta` + `turn.completed`，
  但同一会话的 `metadata/message.json` 是 `last_seq:0, total_rows:0`，
  `session.snapshot` 回 `rows:[]`，TUI 显示 `rows=[-]`。两次回合都一样。
- 影响：任何前端刷新后对话区是空的——"真实任务跑通了"这件事在界面上看不见；
  判据"跑通一个真实任务"目前只能靠事件文件与板日志认账。
- 位置线索：`store/session` 的 message 模块落盘（`metadata/message.json` 的 `updated_at`
  恰好等于 `turn.completed` 时刻，说明它**写了一次空表**，而不是没写）。

---

## 4. split 证据（照实：三进程成立，`-topology=split` 开关仍不可用）

**成立的部分**（本轮实测）：

- 三条腿同时在场：`seelex-hub`(pid 22068) + `seelex-sessiond`(pid 7776) + 驱动连接；
- 回合**在宿主进程里执行**：板日志 `唤醒 reason=turn.on pid=7776` → `host.append ... events=1`，
  驱动侧只拿到 `{"accepted":true,...}` 回执（`turn.on` 回执只表示受理，D16）；
- 读面走宿主转发：`session.snapshot` 由宿主经 `host.invoke` 读盘后回（板启动日志：
  "会话读面：宿主隧道 host.invoke"）；
- 前端可随时走：TUI 在驱动形态下 `observer.register kind=tui` → `synced` → `session.list` → `session.snapshot`。

**没有成立的部分**（必须写清）：

- `-topology=split` **仍被显式拒绝**：`boot/frontend.go:38` 与 `boot/app.go:128` 调
  `splitNotWired(frontend)`（缺各前端的驱动迁移，W8 收口）。所以"关掉前端不影响会话"这条
  **本轮没有验收**，只有"回合确实在另一个进程里执行"。
- 本次真实回合的**发送方是 debug 驱动**（`seelex-hub debug rpc`，`kind=debug`），不是 TUI 前端：
  TUI 在非交互管道里只完成了观察面；且板上 0 会话时 TUI 没有"新建会话"入口（本轮是先
  `session.create` 再进会话）。"用户在 TUI 里敲一句 → 板 → 宿主"这条最像用户的路径**没跑**。

---

## 5. 未打通 / 待办

| 项 | 状态 | 说明 |
|---|---|---|
| 安装 → 起板 → 诊断全绿 | **通** | 前提：`--state-dir` 给绝对路径（缺陷 1 修好后相对路径也行，但发布包还是旧二进制） |
| 真实模型回合 | **通** | 2 次真实调用，各 <1s；回执 + 事件 + 板日志三方对齐 |
| 板按需拉起宿主 | **通（源码修好后）** | 发布包里的 `seelex-hub.exe` 仍是旧行为，需重新 release |
| 前端发回合（TUI 敲一句） | **未跑** | 见 §4 末段：缺新建会话入口 + W8 驱动迁移 |
| `-topology=split` | **不可用** | 两处 `splitNotWired` 显式拒绝 |
| 会话行落盘（对话区有内容） | **坏** | 缺陷 3，未修 |
| 安装目录里的 `SHA256SUMS` | **已失配（本轮故意）** | 为验证缺陷 2 的修复，`tmp/w7-install/seelex-hub.exe` 被换成本轮源码编出的版本；正式包要重新 `release.sh` |

复跑提示：`tmp/w7-install/` 里的 `state/`、`data/` 是这次跑出来的现场，重新跑请先删掉，
否则会带着旧 endpoint（板会打"接管陈旧 endpoint"那行）与旧会话记录。
