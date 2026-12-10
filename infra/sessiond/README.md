## 生态位

`infra/sessiond` 是 Seelex 会话宿主（`seelex-sessiond`）的**产物入口**：一会话一进程；`--role=subsession` 时复用同一二进制承载唯一执行单元 `subagent`（`--persistence=ephemeral|bound`，兼容一版旧 `--kind=teammate` 并由 `boot/sessiondapp` 归一为 `--kind=subagent --persistence=bound` + 告警）。它只解析参数、交给装配根 `boot/sessiondapp/sessiond.go`（`-tags pprof` 构建时经 `internal/pprofhook.Start()` 在装配前开 Go 采样端口，启动段全程可采样）（`sessiondapp.SessiondOptions` / `sessiondapp.RunSessiond`）、跑起来。工程会话专属工具面（computer use / web_search / 定时任务 / Agent Profile）由**单二进制组合根** [`boot/sessiondworkerapp`](../../boot/sessiondworkerapp/) 的 `Registrars()` 注入，本入口不 import `backend/engine/assemble`。调用方是控制板（板为该会话拉起宿主）与验收用例（`test/sessiond_process_test.go` 起真进程）。

## 职责

- 解析两类参数：角色语义（`--role`、`--parent-upid`、`--kind`、`--persistence`、`--role-name`）与装配语义（`--plugin`、`--system-prompt-file`、`--system-prompt`、`--tools-policy`、`--permission-group`、`--model-policy`、`--spec`），以及宿主运行参数（`--store`、`--session-id`、`--pipe-path`、`--state-dir`）。
- 提供可重复参数（`--plugin a --plugin b`）与「空值即错」的 `listFlag.Set`。
- 提供 `--version` / `--health` 两条自检出口，退出码 `0` / `2` 参数或装配错误 / `3` 运行时未接线。

## 非职责

- 不校验角色与装配的合法性：`subsession` 必须有父、`--plugin` 只收窄不放宽、`--spec` 与单参数同时出现时以 spec 为准——这些判定都在 `boot/`，不在 `infra/`。
- 不读提示词文件内容、不建进程内引擎、不写会话事实。
- 不 import 业务实现包（`application` / `kernel` / `backend` / `store` / `gui` / `tui` / `headless` / `console`）。

## 文件

| 文件 | 职责 |
|---|---|
| `main.go` | 全部内容：flag 定义、`listFlag`、`sessiondapp.RunSessiond` → `Serve` / `Shutdown`、`--version` / `--health` 分支、退出码、`usage` 文案；工程专属工具注册表经 `sessiondworkerapp.Registrars()` 一行注入 |

工程会话专属工具实现（computer use / `web_search` / 定时任务 / Agent Profile）住在
单二进制组合根 [`boot/sessiondworkerapp`](../../boot/sessiondworkerapp/)：2026-12-11
从本入口归位，infra 因此不再 import `backend/engine/assemble`（单文件上限 200 行的
`test/infra_imports_test.go` 同时要求本文件保持薄）。

## 数据流

```text
argv ─> flag.Parse ─> sessiondapp.SessiondOptions ─> sessiondapp.RunSessiond（角色校验 + 装配）
                                             ├─> --version / --health：只自检，不 Serve
                                             └─> app.Serve()（一会话一进程）─> app.Shutdown()
--plugin / --permission-group / --spec ─> boot（权限面 ∩ 插件面）
```

## 依赖方向

允许：标准库、`boot/sessiondapp`、`boot/sessiondworkerapp`（`Registrars()`）、`boot/shared`、`internal/buildinfo`、`internal/pprofhook`。
禁止：业务实现包（同上）与 `contract/hub`。协议版本的唯一声明点是 `contract/hub/version.go`，由 `sessiondapp` 间接透出。

单二进制产品组合根的落位约定：**工程会话专属的工具/装配实现住
`boot/sessiondworkerapp`，infra 只留薄 main**（同型先例 `boot/supervisorapp` +
`infra/gui`；见 [`docs/arch/infra-binaries-and-entries.md`](../../docs/arch/infra-binaries-and-entries.md) §0/§2）。

## 并发与错误语义

- `--system-prompt` 内联形式仅供调试：会暴露在进程列表，启动必打警告（警告在 `boot/`）。
- `--system-prompt-file` 要求 0600 且**读完即删**：生产路径，入口只透传路径。
- `--tools-policy` / `--model-policy` 留空表示「没给」，入口不替它填默认值——填空值就分不清「没给」与「给了默认值」。
- `Serve` 返回 `sessiondapp.ErrRuntimeNotWired` → 退出码 `3`；`Shutdown` 的错误只打 stderr。

## 扩展方式

新增装配参数：加到 flag、写进 `sessiondapp.SessiondOptions`、判定写在 `boot/sessiondapp`；若它同时要进 `--spec` 打包形式，改该包的 spec 结构，入口不动。新增工程会话专属工具：实现放 `boot/sessiondworkerapp` 并加入其 `Registrars()` 固定顺序，不回到 infra。单文件上限 200 行（[`test/infra_imports_test.go`](../../test/infra_imports_test.go)），接近上限就说明该拆装配或改由 `boot/sessiondapp` / `boot/sessiondworkerapp` 承担。

## Review 指南

- 入口里出现权限判定、默认值填充、文件读取，一律打回 `boot/sessiondapp`。
- 「只收窄不放宽」一旦在入口实现，就会有两个真相；审查时搜 `infra/` 里的 `if` 分支是否只是 flag 分支。
- `--parent-upid` 与 `--kind` 的缺省值不能悄悄放宽 subsession 语义（无父不许起）。

## 测试与验证

```text
go build ./...
go test ./test/ -run 'TestSessiondHostProcessColdStartMemoryAndTurn' -count=1
go test ./test/ -run 'TestInfraFilesStayThin|TestInfraImportsStayOutOfBusinessLayers|TestProtoVersionSingleDeclarationSite' -count=1
```

真进程判据：`test/sessiond_process_test.go`（起 `seelex-hub` + `seelex-sessiond` 两个真二进制，量冷启动内存并跑一回合）；`test/sessiond_driver_test.go` 提供同一场景用的驱动夹具（dial / readLoop / registerObserver / collectEvents）。
