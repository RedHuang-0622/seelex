# T7 internal/host 消费者适配器拆分

## 1. 完成结果

| 新 package | 唯一职责 | 原位置 | 删除里程碑 |
|---|---|---|---|
| `internal/host/workspaceadapter` | workspace DTO、连接摘要与环境表形状转换 | `session_workspace_ports.go`、`workspace_environment_port.go` | 调用方全部直接 import 新包后删除 `host.WorkspacePort` 别名 |
| `internal/host/sessionadapter` | Router/项目作用域、会话记录、队列、分叉、SSH 状态与角色权限适配 | `session_workspace_ports.go`、`session_manager.go`、`session_ssh_state_port.go`、`role_permission_port.go` | 删除 `host.SessionManager` / `host.SessionPort` 别名及 `NewSessionManager` 转发 |
| `internal/host/conversationadapter` | 流输出、记录分页与压缩 commit 适配 | `conversation_stream.go`、`session_records.go`、`compressed_turn_store.go` | 删除三个 `New*` 兼容构造器 |
| `internal/host/policyadapter` | 账户窗口、驻留、角色会话与技能激活端口 | 四个同名小适配文件 | 删除四个 `New*` 兼容构造器 |
| `internal/host/executionadapter` | 账户热注册与 Goal store /provider 适配 | `account_admin.go`、`goal_coordinator.go` | 删除 `host.AccountAdmin` 别名与 `NewGoalCoordinator` 转发 |
| `internal/host/messageadapter` | Seele message → `contract.EngineMessage` 唯一转换 | `messages.go` 的 `adaptMessages` | 根 host 不再保留同义转换 |

## 2. 边界证据

- `host_boundary_test.go` 用 `go list -deps` 断言六个适配包都不反向 import 根
  `internal/host`。
- 根 `internal/host` 只保留类型别名和单行构造转发；具体实现只在子包。
- `session_workspace_ports.go` 从约 60KB 缩减为插件、技能和 turn-row 三个剩余适配面。
- 行为没有迁移：路径 containment、凭据、队列/分叉原子性、权限 gate、Goal 状态机仍在
  原 owner。

## 3. 验证

```text
go test ./internal/host/... -count=1
go test ./boot/sessiondapp/... -count=1 -timeout=300s
go build ./...
go build -tags "gui desktop production" ./...
go vet ./internal/host/... ./boot/... ./application/hub/server ./contract/hub ./driver/hubclient ./driver/port ./gui ./test
```
