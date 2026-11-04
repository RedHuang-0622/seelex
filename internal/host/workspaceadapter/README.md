# internal/host/workspaceadapter

## 生态位

把 `store/workspace.Repo` 的存储事实投影为 Application/Runtime 使用的工作区 DTO。
调用方是 `internal/host` 的兼容层与 sessiond 组合根。

## 职责

- 工作区摘要、连接配置摘要和文件/git 只读结果的形状转换。
- 将口令写入的字符串语义还原为存储层指针三态。

## 非职责

- 不拥有项目根、连接配置或密文；这些仍在 `store/workspace`。
- 不校验路径 containment、不写文件、不决定 SSH/git 安全边界。

## 兼容与删除

`internal/host.WorkspacePort` 是 `workspaceadapter.Port` 的类型别名，仅保留旧调用点。
所有调用方直接迁到本包后删除该别名。

## 验证

```text
go test ./internal/host/... ./boot/sessiondapp/...
go build ./...
```
