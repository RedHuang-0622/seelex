# contract/port：零依赖领域窄端口层

## 生态位

`contract/port` 位于零依赖契约层 `contract/`，为 `application/hub`、`backend/tool/registry`、`gui` 等消费方提供跨层窄端口接口定义；具体实现由拥有依赖的领域包在组合根注入。

## 职责与非职责

职责：
- 定义泛化通信拓扑（`TopologyRouter`）、按行日志拉取（`TopologyLogReader`）与 UI 视图租约（`ViewLeaseManager`）的最小接口。

非职责：
- 不包含任何业务逻辑、存储实现、网络传输或锁；禁止反向 import `application/`、`backend/`、`store/`、`gui/`。

## 文件结构

- `topology_messaging.go`：`TopologyRouter`、`TopologyLogReader`、`ViewLeaseManager`。

## 依赖方向

仅允许依赖 Go 标准库与 `contract/dto`。

## 测试与验证

```text
go build ./contract/port/...
go vet ./contract/port/...
```
