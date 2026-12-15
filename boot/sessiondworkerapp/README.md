# boot/sessiondworkerapp：工程会话宿主工具面组合根

## 生态位

`boot/sessiondworkerapp` 是 `seelex-sessiond`（WorkerAgent / 普通工程会话宿主）的
**单二进制专用工具装配包**：它只提供该产物独有的 `ExtraToolRegistrars`（computer use、
web_search、定时任务、Agent Profile），由薄壳入口 [`infra/sessiond`](../../infra/sessiond/)
注入 `boot/sessiondapp.SessiondOptions`。

这些能力只服务工程会话；Dot 纯管家进程（`boot/dotsessiondapp` → `infra/dot-sessiond`）
的链接闭包不得包含它们。调用方只有 `infra/sessiond`。

## 职责与非职责

职责：

- 导出 `Registrars()`：返回按固定顺序排列的工具注册函数表
  （computer use → web_search → 定时任务 → Agent Profile）。
- 提供各注册函数的实现（含 `SEELEX_COMPUTER_USE` 开关解析、内置 agents 目录发现）。

非职责：

- 不装配宿主内核、不解析 flag、不定义角色表——分别属于 `boot/sessiondapp` 与
  `infra/sessiond`。
- 不服务 Dot 会话；不给 Dot 注册任何工程工具。

## 文件结构

| 文件 | 职责 |
|---|---|
| `registrars.go` | `Registrars()`：工程会话宿主的额外工具注册表（顺序即装配顺序）。 |
| `computer_tools.go` | computer use 工具族：`SEELEX_COMPUTER_USE` 缺省开、`0/off/false/no` 关闭。 |
| `browser_tools.go` | browser use 工具族与 `browser.action` 宿主处理器（投影查询、标签页、接管决议、直接输入）；工具投影的会话 ID 由执行 ctx 解析（每会话一进程，注册期不持静态会话号）。 |
| `worker_tools.go` | `web_search`（含 search engine 配置与 key fallback）、定时任务工具、Agent Profile 工具面与内置 agents 目录发现。 |
| `computer_tools_test.go` | 开关解析与「支持平台才注册」的判据。 |

## 核心实现

- `Registrars()` 返回的切片与归位前 `infra/sessiond/main.go` 的字面顺序逐字一致；
  顺序变化会改变工具注册先后，必须保持。
- 注册函数统一签名 `func(*assemble.Runtime, storePath string, shared.RoleAssembly)`，
  按 `RoleAssembly` 字段守卫（`RegisterBuiltinTools` / `RegisterProductTools` /
  `RegisterScheduledTaskTools` / `RegisterAgentProfileTools`），不按角色名分支。
- `var _ scheduletool.Port = (*assemble.Runtime)(nil)` 是编译期断言：Runtime 结构上满足
  调度端口，注册面不需要适配层。

## 数据流与生命周期

```text
infra/sessiond flag 解析
  -> sessiondworkerapp.Registrars()
  -> sessiondapp.SessiondOptions.ExtraToolRegistrars
  -> RunSessiond（装配时按顺序调用；每个注册函数自守 RoleAssembly 字段）
```

## 依赖方向

允许：`backend/engine/{assemble,agentprofile}`、`backend/tool/{computer,schedule,search,websearch}`、
`boot/shared`、`internal/{bootseed,startup}`、`kernel/limit`。

禁止：`infra/`（反向依赖）、`boot/sessiondapp`（注册面不反向依赖宿主内核）、
`application/hub/server`、GUI/TUI/headless。

## 并发、存储与安全语义

- 注册发生在宿主装配期（单 goroutine），运行期只被工具调用；不持有额外锁。
- `web_search` 的 API key fallback 只读取既有 `internal/startup` 入口，不落盘、不打印。
- Agent Profile 目录按可执行文件与 CWD 双向发现，只读；找不到时静默跳过（不注册工具），
  与归位前一致。

## 扩展方式

新增工程专属工具：在对应文件实现注册函数，并加入 `Registrars()` 的固定顺序；
若该工具同时属于产品工具面，先确认 `boot/shared.RoleAssembly` 已有字段守卫，
不要新增按角色名的分支。

## Review 指南

- `Registrars()` 顺序是否被改变（会改变工具注册先后）。
- 是否把 Dot 工具或 `store/dot` 依赖带进本包（闭包门禁会红）。
- 是否在 infra 里重新出现工具注册代码（应只保留 `Registrars()` 一行调用）。

## 测试与验证

```text
go test ./boot/sessiondworkerapp -count=1
go test ./infra/sessiond ./boot/sessiondapp -count=1
go test ./e2e -run 'TestSessiondBinaryClosureRatchet|TestDotClosureExcludesEngineeringToolPackages' -count=1 -v
```

## 文件与函数索引

入口：`Registrars`。注册面：`registerComputerTools`、`registerWebSearchTool`、
`registerScheduledTaskTools`、`registerAgentProfileTools`。
辅助：`computerUseEnabled`、`resolveBuiltinAgentsDir`。
