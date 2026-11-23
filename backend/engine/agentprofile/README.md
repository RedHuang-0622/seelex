# backend/engine/agentprofile

## 生态位

`backend/engine/agentprofile` 是 Agent Profile 目录的唯一加载、缓存、覆盖与 CRUD 引擎，服务于主代理提示词装配、Subagent 派发时装配以及 `agent_*` 工具面。

## 职责与非职责

- **职责**：解析 `agents/<id>/agent.md`（YAML front matter + Markdown 正文）、计算不可变快照 `PromptHash`、维护三层覆盖优先级（`project > user > builtin`）、拦截 `main` 角色派发与 `builtin` 删除、提供 `agent_list/get/create/update/delete` 工具注册。
- **非职责**：不执行子代理进程、不授予权限（权限由派工单/宿主决定）、不修改全局激活插件。

## 目录结构

- `loader.go`：`ParseProfile`、`FormatProfile`、`ComputeHash`、`LoadDir`。
- `registry.go`：`Registry`（读写锁保护的不可变快照表 + 落盘）。
- `tools.go`：`agent_list/get/create/update/delete` 工具注册。
- `agentprofile_test.go`：内置目录、覆盖优先级、不可派发与不可删除单测。

## 依赖方向

仅依赖标准库、`gopkg.in/yaml.v3` 与 `contract/dto`。禁止 import `application/...`、`boot/...` 或 `store/...`。

## 测试与验证

```text
go test ./backend/engine/agentprofile/... -count=1
```

## 文件与函数索引

- `loader.go`: `ParseProfile`, `FormatProfile`, `ComputeHash`, `LoadDir`
- `registry.go`: `NewRegistry`, `(*Registry).Reload`, `List`, `Get`, `ResolveForDispatch`, `Create`, `Update`, `Delete`
- `tools.go`: `RegisterTools`
