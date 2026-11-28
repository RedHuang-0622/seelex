# infra/dot-sessiond

## 生态位

`infra/dot-sessiond` 是 Seelex **Dot 纯聊天管家宿主**（`seelex-dot-sessiond`）的产物入口（v30，docs/arch/dots-v2-session-centric-im.md D8/S15）：一会话一常驻进程，与承载 WorkerAgent / 普通工程会话的 [`infra/sessiond`](../sessiond/)（`seelex-sessiond`）在操作系统进程名上直观区分。两者 **100% 复用同一个 `boot/sessiondapp.RunSessiond` 内核**；本包只解析参数。调用方是控制板（为聊天会话拉起宿主；M1 起按 `chat:<id>` 会话分流）与验收用例。

## 职责与非职责

职责：

- 解析 `--role`（唯一取值 `dot-session`，其它值显式拒绝）、`--spec`（Dot master 装配 spec，`dot` 段必填）与宿主运行参数（`--store` / `--session-id` / `--workspace` / `--pipe-path` / `--state-dir` / `--idle-suspend`）。
- 提供 `--version` / `--health` 自检出口；退出码 `0` 正常 / `2` 参数或装配错误。

非职责：

- 不做纯管家工具白名单（物理拔手）、不做角色/装配校验——全部在 `boot/sessiondapp`（`--role=dot-session` 装配分支 + `applyDotStewardToolWhitelist`）。
- 不派发 Worker、不传唤其它 Dot：跨会话操作一律经 `tool calling → seelex-hub` 路由，本进程不直接写其它会话磁盘。
- 不 import 业务实现包（与 `infra/sessiond` 同一张禁运表）。

## 文件与数据流

| 文件 | 职责 |
|---|---|
| `main.go` | 全部内容：flag 定义、`--role` 单值闸、`sessiondapp.RunSessiond` → `Serve` / `Shutdown`、`--version` / `--health` 分支、`usage` 文案 |

```text
argv ─> flag.Parse ─> sessiondapp.SessiondOptions{Role: dot-session} ─> RunSessiond（master 形态校验）
                                              ├─> --version / --health：只自检，不 Serve
                                              └─> app.Serve()（一会话一常驻进程，--idle-suspend 休眠保活）
工具面 = 纯管家白名单（im_send / media_parse / memory_* / get_time / 会话读面 / ask_approve），
零代码读写/终端工具（注册表级物理拔手）。
```

## 依赖方向

允许：标准库、`boot/sessiondapp`、`internal/buildinfo`、`internal/pprofhook`。
禁止：业务实现包与 `contract/hub`（与 `infra/sessiond` 同口径）。

## Review 指南

- 白名单只在 `boot/sessiondapp` 维护一份（`dotStewardToolWhitelist`）；本入口不得出现第二份词表。
- 本入口不得新增 `--plugin` / `--permission-group` 等员工装配旗标（master 形态只认 `--spec`）。

## 验证

```bash
go build ./infra/dot-sessiond/
go test ./boot/sessiondapp/ -run TestDotSessiondProcessIsolationAndCodeToolStripping -v -count=1
bash scripts/build-dev.sh dot-sessiond   # 产物落 dist/bin/seelex-dot-sessiond.exe
./dist/bin/seelex-dot-sessiond.exe --version   # 两行：Version + proto v30
```
