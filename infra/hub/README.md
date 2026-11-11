## 生态位

`infra/hub` 是 Seelex 控制板（`seelex-hub`）的**产物入口**：单实例常驻，承载会话索引、路由、写权租约与观察者扇出。它只做「解析参数 → 交给装配根 → 跑起来」（`-tags pprof` 构建时经 `internal/pprofhook.Start()` 开 Go 采样端口，`SEELEX_PPROF_ADDR` 可覆盖、`:0` 随机端口实际地址打日志），真正装配在 `boot/hubapp/hub.go`（`hubapp.HubOptions` / `hubapp.RunHub`）。调用方是运维脚本、GUI/TUI 的驱动拨号（连它的管道）以及验收用例。

## 职责

- 解析命令行：`--version`、`--health`、`--state-dir`、`--pipe-path`、`--store-path`、
  `--debug-endpoint`、`--tray`、`--gui-binary`、`--plugins-dir`。
- 把退出码做成脚本可依赖的契约：`0` 正常 / `2` 参数或装配错误 / `3` 运行时未接线 / `4` 本机已有另一个 hub（**不改动** endpoint）。
- `--version` 与 `--health` 走 `hubapp.WriteVersion` / `hubapp.HubSelfCheck`，因此版本与 `seelex_tui` / `seelex_gui` 同源。

## 非职责

- **不写任何「如果 X 则 Y」的业务判定**（见 [`docs/arch/infra-binaries-and-entries.md`](../../docs/arch/infra-binaries-and-entries.md) §2 铁律 2）。超时、租约、窗口口径都在 `boot/hubapp/hub.go` 与 `application/hub/server`。
- 不 import 业务实现包：`application` / `kernel` / `backend` / `store` / `gui` / `tui` / `headless` / `console` 一律禁止，也不 import `contract/hub`（协议版本唯一声明点在 `contract/hub/version.go`，由 `hubapp` 间接透出）。
- 不自己抢锁、不自己写 endpoint：单实例语义归 `boot/hubapp`。

## 文件

| 文件 | 职责 |
|---|---|
| `main.go` | flag 解析、`Version`/`Health` 分支、`RunHub` → hub-owned tray / `Serve` → `Shutdown`、退出码映射、`usage` 文案 |

## 数据流

```text
argv ─> flag.Parse ─> hubapp.HubOptions ─> hubapp.RunHub（装配：单实例锁 / endpoint / server）
                                      └─> app.Serve() 常驻 ─> app.Shutdown()
--version ─> hubapp.WriteVersion      --health ─> hubapp.HubSelfCheck（不抢锁、不写 endpoint）
```

## 依赖方向

允许：标准库、`boot/hubapp`、`internal/buildinfo`。
禁止：`application` / `kernel` / `backend` / `store` / `gui` / `tui` / `headless` / `console`、`contract/hub`。infra → boot 是单向的，`boot` 里才允许出现 application/backend。

## 并发与错误语义

- 单实例：拿不到锁时返回 `hubapp.ErrHubAlreadyRunning`，入口映射成退出码 `4`，**不覆盖**既有 endpoint（否则正在跑的 hub 会被新进程指走）。
- `Serve` 返回 `hubapp.ErrRuntimeNotWired` → 退出码 `3`，让「骨架期」与「真崩」在脚本层可区分。
- `Shutdown` 的错误只打到 stderr，不改变已确定的退出码。

## 扩展方式

新增开关：先加 flag 并写进 `hubapp.HubOptions`，再由 `boot/hubapp` 决定语义——入口不许就地实现。新增退出码必须先确认调用方（构建脚本、验收用例）能区分，且不改既有码的含义。新增文件前先想清楚：`infra` 单文件上限 200 行，越过就说明逻辑该回 `boot/hubapp` 或 `application/`。

## Review 指南

- 入口里出现 `time.Sleep`、重试、状态判定、路径拼装，基本可以判定业务在往上长。
- 退出码被改动是破坏性变更：脚本靠它分支。
- `--version` 必须走 `hubapp.WriteVersion`：自己拼字符串就是第二份版本真源。

## 测试与验证

```text
go build ./...
go test ./test/ -run 'TestInfraFilesStayThin|TestInfraImportsStayOutOfBusinessLayers|TestInfraDoesNotImportContractHub|TestProtoVersionSingleDeclarationSite' -count=1
go test ./test/ -run 'TestFourArtifactBuildScript|TestBuildScriptBuildsFourProducts|TestPostCommitBuildGroups' -count=1
```

行数与 import 面判据在 [`test/infra_imports_test.go`](../../test/infra_imports_test.go)，四产物构建判据在 `test/four_artifact_build_test.go`，版本面在 `boot/version_surface_test.go`。
