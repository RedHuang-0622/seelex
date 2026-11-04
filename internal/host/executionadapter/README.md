# internal/host/executionadapter

## 生态位

把账户热注册与 Goal 持久化依赖适配到 Application 层的执行相关端口。

## 职责

- 账号档写入后原子热注册运行时，保持启动加载器与界面写入同一口径。
- 把 Runtime 的 session-context/board 能力适配为 Goal coordinator 依赖。

## 非职责

- 不执行 Goal 状态机；状态机在 `application/goal` / `kernel/goal`。
- 不拥有账号文件格式或 Runtime 实现。

## 验证

```text
go test ./internal/host/... ./application/admin/... ./application/goal/...
```
