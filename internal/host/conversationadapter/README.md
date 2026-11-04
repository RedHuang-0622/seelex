# internal/host/conversationadapter

## 生态位

把结构化流、会话记录分页与压缩回合提交适配到 `application/conversation` 和
`application/reference` 的消费端口。

## 职责

- 复用 `kernel/react` 的可见输出、批处理与思考块裁剪。
- 复用 `middle/view/sessionaccess` 的唯一分页实现。
- 把显式项目作用域的 commit writer 适配为压缩回合写口。

## 非职责

- 不拥有对话、队列、压缩或引用数据。
- 不执行回合，不决定恢复状态。

## 验证

```text
go test ./internal/host/... ./application/conversation/... ./application/reference/...
```
