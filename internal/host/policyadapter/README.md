# internal/host/policyadapter

## 生态位

把账户窗口、角色会话、技能激活与会话驻留策略适配到 Application 层消费端口。

## 职责

- 构造窄策略端口，不复制策略判据。
- 保持 Application 层与具体 Store/Runtime 实现之间的形状边界。

## 非职责

- 不执行权限判定；最终 gate 在 backend。
- 不拥有角色登记、驻留状态或窗口值。

## 验证

```text
go test ./internal/host/... ./application/policy/... ./application/session/residency/...
```
