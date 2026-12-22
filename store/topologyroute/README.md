# store/topologyroute：泛化通信拓扑与独立收件箱存储

## 生态位

`store/topologyroute` 是 `docs/arch/agent-topology-messaging.md` 中消息路由图、领域蜂群（`DomainSwarm`）与 Agent 独立收件箱（`Mailbox`）的持久化领域包。调用方为 `application/hub` / `boot/hubapp` 装配层。

## 职责与非职责

职责：
- 原子持久化 `<dataRoot>/topology_route/routes.json`（拓扑边、领域蜂群、单调版本号）；
- 持久化每节点独立收件箱 `<dataRoot>/topology_route/mailboxes/<node_id>.jsonl`（轻量 `NotificationEnvelope`）；
- 所有磁盘访问统一经 `store/internal/filelock.WithPathContext` 有界跨进程锁保护。

非职责：
- 不做消息路由判定、防风暴限流或权限裁决（归 `application/hub/topology_router.go`）；
- 不读写会话正文分片或用户排队队列；不 import 根 `store`、`application/`、`backend/`。

## 目录与文件结构

- `route.go`：`Store`、`RouteSnapshot`、`LoadRoutes`、`UpsertEdge`、`RemoveEdge`、`UpsertDomainSwarm`。
- `mailbox.go`：`AppendMailbox`、`ListMailbox`。
- `route_test.go`：持久化往返、并发写锁安全、收件箱隔离与路径遍历拒绝单测。

## 核心实现

- 路由表采用 `routes.json.<pid>.tmp` → `os.Rename` 原子提交，每次写入单调递增 `Version`；
- 收件箱采用 append-only JSONL，写入前经 `dto.TruncateNotificationSummary` 保证摘要头不超过 200B；
- 节点 ID 经 `sanitizeNodeFile` 严格防路径穿越（禁止 `/`、`\`、`..` 等字符）。

## 数据流与生命周期

`application/hub/TopologyRouter` → `Store.UpsertEdge` / `Store.UpsertDomainSwarm` / `Store.AppendMailbox` → `filelock.WithPathContext` → 磁盘 `<dataRoot>/topology_route/`。

## 依赖方向

仅依赖 Go 标准库、`contract/dto`、`store/internal/filelock`。禁止反向依赖根 `store`、其它存储领域包、`application/` 或 `backend/`。

## 并发、存储与安全语义

- 所有读写使用 `filelock.WithPathContext`（缺省超时 `filelock.DefaultAcquireBudget`），永不无限阻塞；
- 非法 `node_id` 显式报错，绝不逃逸 `mailboxes/` 目录。

## 扩展方式

如需新增收件箱消费游标或归档清理，在 `mailbox.go` 同锁路径下增量扩展，禁止把业务逻辑塞入存储包。

## Review 指南

- 是否存在未加 `WithPathContext` 的磁盘读写；
- 是否误引入根 `store` 或 `application` 依赖；
- `node_id` 路径校验是否被绕过。

## 测试与验证

```text
go test -v ./store/topologyroute/... -count=1
```

## 文件与函数索引

- `route.go`：`New`、`(*Store).LoadRoutes`、`(*Store).UpsertEdge`、`(*Store).RemoveEdge`、`(*Store).UpsertDomainSwarm`。
- `mailbox.go`：`(*Store).AppendMailbox`、`(*Store).ListMailbox`。
