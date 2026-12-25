## 生态位

`infra/memoryd` 是独立常驻记忆守护进程（`seelex-memoryd`）的**薄壳产物入口**，遵循 [`docs/arch/infra-binaries-and-entries.md`](../../docs/arch/infra-binaries-and-entries.md) §0/§2 与 [`docs/arch/memory-system-v2.md`](../../docs/arch/memory-system-v2.md) §0.5。调用方为 `seelex-hub`（托管生命周期）以及本地运维/测试脚本。

## 职责与非职责

### 职责

- 解析命令行参数：`-addr`、`-data-root`、`-version`、`-health`、`-help`。
- 在装配前启动 `-tags pprof` 采样钩子（`internal/pprofhook.Start()`）。
- 委托 [`boot/memorydapp`](../../boot/memorydapp/) 执行自检或 `Run` → `Serve` → `Shutdown` 生命周期，并规范退出码（`0` 正常 / `1` 运行失败 / `2` 参数或装配错误）。

### 非职责

- 不包含任何队列调度、记忆收敛、RPC 编解码或存储落盘逻辑（全部在 `boot/memorydapp`、`kernel/memory/consolidate` 与 `store/memory`）。
- 严禁 import `contract/hub` 或任何业务实现包（`application` / `kernel` / `backend` / `store` / `gui` / `tui` / `headless` / `console`），由 `test/infra_imports_test.go` 守卫。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| `main.go` | 全部入口代码（≤200 行）：flag 解析、`-version`/`-health` 自检出口、`memorydapp.Run` → `Serve` → `Shutdown` |

## 核心实现

`main()` 顺序执行五步：`flag.NewFlagSet` 解析参数 → `pprofhook.Start()` → `-version`/`-health` 快速返回 → `memorydapp.Run(opts)` → `defer app.Shutdown(ctx)` + `app.Serve()`。

## 数据流与生命周期

```text
argv ─> flag.Parse ─> memorydapp.Options
                        ├─> -version / -health：离线自检并退出 0
                        └─> memorydapp.Run ─> app.Serve() ─> app.Shutdown(ctx)
```

## 依赖方向

- 允许依赖：Go 标准库、`boot/memorydapp`、`internal/buildinfo`、`internal/pprofhook`。
- 禁止依赖：`contract/hub` 及一切业务实现包。

## 并发与错误语义

- 信号处理（`SIGINT`/`SIGTERM`）与队列排空关闭统一由 `boot/memorydapp.App` 承担；入口 `defer` 使用 10 秒超时兜底调用 `Shutdown`。
- 参数非法或装配失败退出码为 `2`，服务循环异常退出码为 `1`。

## 扩展方式

新增 CLI 参数时仅在本文件增加 flag 并透传进 `memorydapp.Options`，校验与业务装配一律放在 `boot/memorydapp`。保持单文件不超过 200 行。

## Review 指南

- 核对 `main.go` 行数 ≤ 200 行且不 import `contract/hub` 或业务层。
- 核对 `-version` 输出经由 `memorydapp.WriteVersion`（与 `seelex-hub`/`seelex-sessiond` 同源）。

## 测试与验证

```text
gofmt -l infra/memoryd/
go vet ./infra/memoryd/...
go build ./infra/memoryd/...
go test ./test/ -run 'TestInfraFilesStayThin|TestInfraImportsStayOutOfBusinessLayers|TestInfraDoesNotImportContractHub|TestProtoVersionSingleDeclarationSite' -count=1
```

## 文件与函数索引

### `main.go`
- `main()`：解析 CLI 参数、执行自检或驱动 `boot/memorydapp.Run` → `Serve` → `Shutdown`。
