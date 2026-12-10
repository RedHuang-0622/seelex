# infra/dot-sessiond

## 生态位

`infra/dot-sessiond` 是 Seelex **Dot 纯聊天管家宿主**（`seelex-dot-sessiond`）的产物入口（v30，docs/arch/dots-v2-session-centric-im.md D8/S15）：一会话一常驻进程，与承载 WorkerAgent / 普通工程会话的 [`infra/sessiond`](../sessiond/)（`seelex-sessiond`）在操作系统进程名上直观区分。Dot 专属装配实现住在**单二进制组合根** [`boot/dotsessiondapp`](../../boot/dotsessiondapp/)，宿主内核仍是 `boot/sessiondapp.RunSessiond`；本包只解析参数。调用方是控制板（为聊天会话拉起宿主；M1 起按 `chat:<id>` 会话分流）与验收用例。

## 职责与非职责

职责：

- 解析 `--role`（唯一取值 `dot-session`，其它值显式拒绝）、`--spec`（Dot master 装配 spec，`dot` 段必填）与宿主运行参数（`--store` / `--session-id` / `--workspace` / `--pipe-path` / `--state-dir` / `--idle-suspend`）。
- 提供 `--version` / `--health` 自检出口；退出码 `0` 正常 / `2` 参数或装配错误。
- 把解析结果交给 `boot/dotsessiondapp.Run`，只在 main 里做 `Serve` / `Shutdown`。

非职责：

- 不实现 Dot 工具面、人设切换、静默归并或摘要刷新——owner 是 [`boot/dotsessiondapp`](../../boot/dotsessiondapp/)。
- 不做纯管家工具白名单（物理拔手）、不做角色/装配校验——白名单唯一事实源与 `--role=dot-session` 装配分支在 `boot/sessiondapp`。
- 不派发 Worker、不传唤其它 Dot：跨会话操作一律经 `tool calling → seelex-hub` 路由，本进程不直接写其它会话磁盘。
- 不 import 业务实现包（与 `infra/sessiond` 同一张禁运表）。

## 文件与数据流

| 文件 | 职责 |
|---|---|
| `main.go` | 薄壳（≤80 行）：flag 定义、`--role` 单值闸、`--version` / `--health` 分支、`dotsessiondapp.Run` → `Serve` / `Shutdown` |

Dot 专属实现（历史上 M6-2 曾搬进 `infra/dot-sessiond`，2026-12-11 归位）在
`boot/dotsessiondapp`：`run.go`（`Options` / `Run` / `Usage`）、`dot_hook.go`、
`dot_dream.go`、`dot_transcript.go`、`sessiond_dot_{tools,pending,persona,roster,summon,dispatch}.go`。

```text
argv ─> flag.Parse ─> --role 闸 / --idle-suspend 解析
     ─> dotsessiondapp.Run(Options)（接 DotMasterHook + DotDigestRefresher）
     ─> sessiondapp.RunSessiond（master 形态校验）
                              ├─> --version / --health：只自检，不 Serve
                              └─> app.Serve()（一会话一常驻进程，--idle-suspend 休眠保活）
工具面 = 纯管家白名单（im_send / media_parse / memory_* / get_time / 会话读面 / ask_approve），
零代码读写/终端工具（注册表级物理拔手）。
```

## 依赖方向

允许：标准库、`boot/dotsessiondapp`、`boot/sessiondapp`（`DefaultIdleSuspend` / `ParseIdleSuspend` / `WriteVersion`）、`boot/shared`、`internal/buildinfo`、`internal/pprofhook`。
禁止：业务实现包与 `contract/hub`（与 `infra/sessiond` 同口径）。

单二进制产品组合根的落位约定：**Dot/工程产品专属的装配实现住 `boot/<product>app`，
infra 只留薄 main**（同型先例 `boot/supervisorapp` + `infra/gui`；见
[`docs/arch/infra-binaries-and-entries.md`](../../docs/arch/infra-binaries-and-entries.md) §0/§2）。

## Review 指南

- 白名单只在 `boot/sessiondapp` 维护一份（`dotStewardToolWhitelist`）；本入口与
  `boot/dotsessiondapp` 都不得出现第二份词表。
- Dot 专属工具/人设/归并/摘要刷新不得回到 `infra/`；发现就在 `boot/dotsessiondapp` 修。
- 本入口不得新增 `--plugin` / `--permission-group` 等员工装配旗标（master 形态只认 `--spec`）。

## 验证

```bash
go build ./infra/dot-sessiond/
go test ./boot/dotsessiondapp/ -count=1
go test ./boot/sessiondapp/ -run TestDotSessiondProcessIsolationAndCodeToolStripping -v -count=1
bash scripts/build-dev.sh dot-sessiond   # 产物落 dist/bin/seelex-dot-sessiond.exe
./dist/bin/seelex-dot-sessiond.exe --version   # 两行：Version + proto v30
```
