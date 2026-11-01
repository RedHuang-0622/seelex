# Application Assembly · ComponentGraph

## 生态位

本包承载**装配结果长什么样**的声明面：`Components` 及其七个分域子结构
（`AdminComponents` / `ConversationComponents` / `SessionComponents` /
`ExecutionComponents` / `WorkspaceComponents` / `PolicyComponents` /
`RuntimeComponents`），外加 `ProjectBoardSinkPort` 这个可读写槽位。

它只描述形状，不参与装配。

## 边界

- 每个字段的类型都来自别的 application 子域对象或 contract/kernel 端口。本包
  **不持有 `Service`**、不调用装配流程、不产生副作用。
- 导入方向单一：`application/assembly` → `application/assembly/componentgraph`。
  本包**不反向依赖** `application/assembly`，因此无环。
- 唯一的胶水是母包 `application/assembly/components.go` 里的
  `ComponentsFor(*Service) Components`——装配根负责把 Service 的字段映射成这张图，
  本包只声明目标形状。映射逻辑不属于本包。

## 落点沿革（2026-11，P6 预算收口）

这批类型原本与映射函数一起住在 `application/assembly/components.go`。它们只声明
形状、不参与装配，却让母包的生产代码一直顶在行数预算上。把声明面挪到这里之后，
母包 `components.go` 从 220 行降到 95 行，只剩 `ComponentsFor` 一个映射函数，
`TestApplicationArchitectureBudget` 转绿。

**搬的是落点，不是语义**：字段与类型名逐一未改，`git show` 那笔提交里没有一处
字段重命名。

## 外人从哪里进来

- **要读装配结果**：从 `application/assembly` 的 `ComponentsFor` 取，不要自己
  new 本包的类型去拼一张图——那样拿到的是没有接线的空壳。
- **要新增一个组件槽位**：先在本包加字段，再回母包 `ComponentsFor` 接线，最后在
  `boot/` 的装配层提供实现。三步缺一步就会得到一个永远为 nil 的槽位。
- **要判定 `ProjectBoardSinkPort` 的行为**：`graph_test.go` 覆盖它的存取往返与零值
  可比较性，新加槽位时照这个形状补用例。

## 消费方

- `application/assembly`：唯一构造者。`service_assembler.go` 实例化
  `ProjectBoardSinkPort`，`service_components.go` 持有它。
- `boot/` 前端装配层与 `test/` 端到端用例：读这张图，不写它。
