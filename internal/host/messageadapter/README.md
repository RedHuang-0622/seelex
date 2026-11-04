# internal/host/messageadapter

## 生态位

Seele provider message 与 Seelex `contract.EngineMessage` 的唯一转换点。

## 职责

- 搬运角色、正文、推理正文、工具调用和工具调用 ID。
- 保留 content 的“有值/未设置”区别。

## 非职责

- 不裁剪历史、不持久化、不执行工具、不判断会话状态。

## 验证

```text
go test ./internal/host/...
```
