# internal/host/sessionadapter

## 生态位

把会话存储 Router、会话粒度仓库和会话状态适配给 Application/Runtime 的窄端口。
调用方是 sessiond 组合根与 `internal/host` 兼容层。

## 职责

- 持有 Router 绑定、workspace 写作用域和保存/恢复回调。
- 将项目作用域下的会话、队列、分叉、记录与 SSH 状态读写适配为应用端口。

## 非职责

- 不拥有会话状态机；状态与恢复分支仍在 `application/session/*`。
- 不拥有持久化格式、原子写或项目绑定；这些在 `store/*` 与 `store/workspace`。
- 不直接连接 hub；进程边界由 `internal/hubwire` 与 sessiondapp 负责。

## 兼容与删除

`internal/host.SessionManager` 与 `internal/host.SessionPort` 是本地类型别名，
`NewSessionManager` 是单行构造转发。调用方全部改到本包后删除这三个兼容面。

## 验证

```text
go test ./internal/host/... ./application/session/... ./store/session/...
go test ./boot/sessiondapp/... -count=1
go build ./...
```
