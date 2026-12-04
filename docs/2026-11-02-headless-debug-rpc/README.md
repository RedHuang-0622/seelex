# wi-p6-headless —— debug rpc 子命令 + 只绑环回的监听

日期：2026-11-02 · 里程碑：P6（`p6-accept`） · 工作项：`wi-p6-headless`

本文件是这一件的**证据包**：验收判据逐条贴真命令与原文。上一轮的缺口普查见
[`docs/2026-11-02-acceptance-evidence/README.md`](../2026-11-02-acceptance-evidence/README.md) 第 2 节与 §5.1 第 9 行
（当时结论「⛔ 无法验证：子命令与 loopback 端点都不存在」），本件把那一行关掉。

---

## 1. 缺口是什么（不是"新需求"，是 P6 本来就欠的）

- `infra/hub/main.go` 没有子命令分发：`debug` / `rpc` 被 `flag` 之后的**位置参数**吃掉，
  进程直接进 `boot.RunHub` 常驻循环（实测挂 30 分钟零输出被超时杀掉）。
- `boot/hub.go` 的 `DebugEndpoint` 只是**透传字段**：值写进 `hub.endpoint.json`，`boot/*` 里
  没有任何监听器（`net.Listen` / `127.0.0.1` 命中 0 处）。**对外公布了一个没人接的地址。**

## 2. 做了什么（复用既有传输，不新造协议）

| 位置 | 改动 |
|---|---|
| `application/hub/server/listener_loopback.go`（新） | `ListenLoopback` / `NormalizeLoopbackAddr`：环回 TCP 监听，`Addr()` 返回**系统分配后**的真实地址；非环回地址显式拒绝（`ErrNotLoopback`） |
| `application/hub/server/listener_multi.go`（新） | `MultiListener`：主面（命名管道/域套接字）+ debug 面合成一个 `Listener`，**同一个 `Server`、同一套帧协议与方法表**；单监听端时原样返回 |
| `boot/hub_debug.go`（新） | `listenDebugFace`：不开 / 监听中（记实际地址）/ 监听失败（**不写地址**，只记一行原因）；地址非法是装配错误 |
| `boot/hub.go` | endpoint 的 `debug_endpoint` 改成**监听成功之后**才填；`Listener` 换成 `MultiListener`；启动日志加一行 debug 面状态 |
| `boot/hub_debug_rpc.go`（新） | `HubDebugRPC`：从 endpoint 文件读 `debug_endpoint` → TCP 拨号 → `SplitDuplex` → `hubclient.Dial`（**真 hello 握手**）→ 发一帧；没开则 `ErrDebugEndpointOff` |
| `driver/hubclient/raw.go`（新） | `Client.Call` / `Reply`：通用命令口（原始回执 + 协议错误分开表达），方法名合法性仍由 `contract/hub` 判 |
| `infra/hub/debug_rpc.go`（新） | `debug rpc` 子命令：只做参数解析 + 回执打印 + 退出码 |
| `infra/hub/main.go` | 在**主 flag 解析之前**分流 `debug`；`--debug-endpoint` 帮助文案改成"监听地址（只环回）" |

线协议一个字节都没改：debug 面走的就是 `contract/hub` 的 JSONL 帧 + `hello` 握手，
与驱动走管道时同形。

## 3. 验收判据（逐条：真命令 + 原文）

环境：`go build -o %TEMP%\seelex-p6-headless-verify\seelex-hub.exe ./infra/hub`（在 worktree
`seelex/infra-wi-p6-headless` 的 HEAD 上，即本件提交的同一个二进制）；hub 用独立 `-state-dir`
与独立管道 `\\.\pipe\seelex-hub-p6-final` 起，**不碰本机真 hub**。

### 判据 1：从端点文件读出**实际**地址

```powershell
$p = Start-Process -FilePath $bin -ArgumentList @(
  "-state-dir",$state,"-pipe-path","\\.\pipe\seelex-hub-p6-final",
  "-debug-endpoint","127.0.0.1:0") -PassThru   # 0 = 端口由系统分配
Get-Content "$state\hub.endpoint.json"
```

原文：

```json
{
  "pipe": "\\\\.\\pipe\\seelex-hub-p6-final",
  "pid": 16848,
  "started_at": "2026-11-01T22:12:24.1034592Z",
  "boot_id": "boot-2026-10-31T11:19:00Z",
  "proto_version": 4,
  "debug_endpoint": "127.0.0.1:53328"
}
```

配置值是 `127.0.0.1:0`，文件里是 `127.0.0.1:53328` —— 是**实际**地址，不是写死的 `:0`。
启动日志同一事实：

```
debug 端点：监听中 tcp 127.0.0.1:53328（仅环回、无鉴权；实际端口以 endpoint 文件为准）
```

### 判据 2：成功 RPC —— 合法 JSON、退出码 0、总耗时 < 10s

```powershell
$t0=Get-Date; & $bin debug rpc --method board.state --state-dir $state; $c=$LASTEXITCODE; $t1=Get-Date
```

stdout（缩进 JSON）：

```json
{
  "hub": {
    "install_id": "seelex-b6fd33448819958d",
    "pid": 16848,
    "started_at": "2026-11-01T22:12:24.1034592Z",
    "boot_id": "boot-2026-10-31T11:19:00Z",
    "proto_version": 4
  },
  "proto_version": 4,
  "sessions": [],
  "busy_count": 0,
  "live_hosts": 0,
  "max_live_hosts": 4,
  "evictable": 0,
  "generated_at": "2026-11-01T22:12:24.4689833Z",
  "busy_restore": { "ran": true, "journal": false, "sessions": 0, "approvals": 0, "jobs": 0,
                    "at": "2026-11-01T22:12:24.1061021Z" }
}
```

`exit=0 开始=06:12:24.228 → 结束=06:12:24.494 墙钟=260ms`（另两轮 104ms / 770ms）。
`reply.Hub.PID=16848` 与 endpoint 的 `pid` 一致 —— 连的是同一块板子，不是"看起来像"的别人。

### 判据 3：名字打错 —— 明确报错、退出码非 0、不挂住

```powershell
& $bin debug rpc --method board.stat --state-dir $state    # 原文：板子方法名是 board.state
```

stderr 原文：

```
seelex-hub debug rpc: hub: unknown method board.stat
seelex-hub debug rpc: 未知方法 "board.stat"（契约方法表见 contract/hub 的方法表）
```

`exit=2 墙钟=193ms`。方法名合法性由 `contract/hub`（`NewRequestFrame`）判，**拨号前**就拒绝。

板子**明确拒绝**是另一条路（错误帧），命令照样要有非 0 退出码：

```powershell
& $bin debug rpc --method session.pin --params '{\"session_id\":\"nope\"}' --state-dir $state
```

stdout：

```json
{ "code": "SESSION_NOT_FOUND", "message": "会话 \"nope\" 不在索引里", "remedy": "先用 session.list 确认会话 ID" }
```

stderr：`板子拒绝了 session.pin：SESSION_NOT_FOUND: ...（板子 pid=16848，耗时 32ms）`，`exit=7`。

### 判据 4：不开启时端点文件不写字段，子命令报「未开启」

```powershell
$p = Start-Process -FilePath $bin -ArgumentList @("-state-dir",$s,
       "-pipe-path","\\.\pipe\seelex-hub-p6-final2") -PassThru   # 无 -debug-endpoint
Get-Content "$s\hub.endpoint.json"
```

原文（**没有** `debug_endpoint` 字段）：

```json
{
  "pipe": "\\\\.\\pipe\\seelex-hub-p6-final2",
  "pid": 21988,
  "started_at": "2026-11-01T22:12:44.8912388Z",
  "boot_id": "boot-2026-10-31T11:19:00Z",
  "proto_version": 4
}
```

```powershell
& $bin debug rpc --method board.state --state-dir $s
```

stderr 原文：

```
seelex-hub debug rpc: boot: 板子未开启 debug 端点（...\state-final2\hub.endpoint.json 里没有 debug_endpoint）：启动 seelex-hub 时加 --debug-endpoint 127.0.0.1:0
```

`exit=5 墙钟=139ms` —— 是**判定**，不是超时。启动日志同时写：
`debug 端点：未开启（启动时没给 --debug-endpoint；debug rpc 会报「未开启」）`。

### 判据 5：自动测试（`go test` 稳定跑）

```powershell
go test ./boot -run 'TestListenDebugFace|TestHubDebugFace' -count=1 -v
```

原文（节选）：

```
--- PASS: TestListenDebugFaceAddressAndNotes (0.01s)
    hub_debug_test.go:99: debug 端点实际地址: 127.0.0.1:63603
    hub_debug_test.go:124: board.state 回执 {"hub":{"install_id":"seelex-530194f0c7f7a114","pid":15380,...
    hub_debug_test.go:148: session.pin 不存在的会话被拒: SESSION_NOT_FOUND: 会话 "no-such-session" 不在索引里（先用 session.list 确认会话 ID）
--- PASS: TestHubDebugFaceServesRealRPC (0.04s)
--- PASS: TestHubDebugFaceOffByDefault (0.04s)
PASS
ok  	github.com/RedHuang-0622/seelex/boot	0.605s
```

覆盖：监听 → 地址回写（`port != 0`）→ 一次成功 RPC（回执是合法 JSON 且身份一致）→
一次错方法名（`IsUnknownMethod`）→ 一次板子拒绝（`SESSION_NOT_FOUND`）→ 未开启（端点文件无字段 +
`ErrDebugEndpointOff` 且 **1s 内**返回）。整包 `go test ./boot -race -count=1` 亦绿（7.873s）。

## 4. 退出码契约（脚本可依赖）

| 码 | 含义 |
|---|---|
| 0 | 拿到**成功**回执 |
| 2 | 参数错误 / 方法名不在契约方法表内 |
| 5 | 板子未开启 debug 端点（启动时没给 `--debug-endpoint`） |
| 6 | 连不上 / 握手失败 / 等回执超时 |
| 7 | 板子明确拒绝（错误帧；`code` 见 stdout 的 JSON） |

## 5. 安全边界（照做，不是"顺便"）

- **只绑环回**：`NormalizeLoopbackAddr` 只接受 `127.0.0.1` / `::1`（`localhost` 也拒——
  它可能解析到多个地址，落哪个不确定）；`0.0.0.0` / 局域网地址是**装配错误**，启动失败，
  不静默降级成"没开"。`Accept` 再加一道：非环回来源的连接直接关掉。
- **默认不开**：不传 `--debug-endpoint` 就没有监听、endpoint 文件也没有该字段。
- **监听失败不写地址**：端口被占等运行期失败只记一行原因，`debug_endpoint` 留空——
  一个没人听的地址比空着更坏。
- **已知边界（未做，P6 之外）**：debug 面除 `install_id` 外**没有鉴权**，与命名管道同级的
  本机信任模型；同机其它用户若读得到 `hub.endpoint.json` 就能连。真要更严，得先给协议加
  token（P5/P7 的账，不在本件）。

## 6. 回归面（本件跑过什么、哪条红是既有的）

```powershell
go build ./...                                  # 干净
go vet ./infra/... ./boot ./driver/... ./application/hub/...   # 干净
go test ./boot -race -count=1                   # ok 7.873s
go test ./contract/... ./application/hub/... ./driver/... -count=1   # 全 ok
go test ./test/... -count=1                     # 见下
```

`./test` 两条红：

1. `TestInfraDoesNotImportContractHub` —— **本件第一版真踩了**：`infra/hub/debug_rpc.go`
   为了判「未知方法」import 了 `contract/hub`。改法是把判定折进
   `boot.IsUnknownDebugMethod`（入口仍只认 boot），该用例已回绿。
   这条记在这里不是自我表彰：它说明边界判据是活的，写完就得跑。
2. `TestTwoRunningViewThirdThenSwitchedFinishesCold` —— **既有红**，与本件无关：
   [`docs/2026-11-02-acceptance-evidence/README.md`](../2026-11-02-acceptance-evidence/README.md) §4 第 13 行
   已记录「cold C status = "idle", want restoring」，卡点是会话状态判定，不是传输/监听。

## 7. 复跑方法

```powershell
go test ./boot -run 'TestListenDebugFace|TestHubDebugFace' -count=1 -v
go build -o .\seelex-hub.exe .\infra\hub
# 判据 1/2/3：带 debug 面起板子，再 debug rpc；判据 4：去掉 -debug-endpoint 重跑
```

`--version` 不列 debug 地址：那是**进程级易失事实**，唯一权威落点是 `hub.endpoint.json`
（`--version` 在任何实例都没起来时也要能回答，往里塞地址会变成第二个真相）。
