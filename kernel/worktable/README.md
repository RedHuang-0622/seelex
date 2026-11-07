# kernel/worktable

## 生态位

工作台行投影的中立纯函数与格式规则 owner。主要调用方是
`application/execution/table`、四个领域 Board 和请求尾部 TraceBlock。

## 职责与非职责

职责：

- 把 task、Plan、async、subagent 与 teammate 事实映射为 `WorkItem`；
- 构建批次头、依赖、状态、trace 与有界证据文本；
- 提供 Plan/子代理树的同步克隆和跨会话 task 合并。

非职责：

- 不发事件、不持有 publisher、不定义模板变量；
- 不读取配置、不访问 store、不识别会话生命周期；
- 不把统一 WorkTable 当成后端业务 owner。

## 文件结构

- `projection.go`：WorkItem、批次、依赖和 task 映射；
- `async.go`：后台作业与 teammate 打点；
- `evidence.go`：证据文本唯一截断实现；
- `*_test.go`：纯投影、模糊和状态词表判据。

## 核心实现

`BuildWorkTable` 保留为纯组合 helper，但生产 Board 已按领域拆分：
Todo/Task/Subagent 各自调用 `TaskRecordToWorkItem` 等函数，不再经过后端统一
publisher。`WorkTable` 的跨领域组合由前端 `WorkTableView` 完成。

## 数据流

```text
domain task/plan/async/subagent facts
  -> kernel/worktable pure projection helpers
  -> domain Board rows
  -> frontend WorkTableView
```

## 依赖方向

只依赖 `contract/protocol`、`contract/dto` 与标准库。禁止依赖 store、backend、
application、GUI/TUI。

## 并发与错误语义

本包无状态，纯函数可并发调用。调用方负责提供已克隆的输入并限制行数、trace 和证据长度。

## 扩展方式

新增状态、排序、批次、截断或行映射判据只能加在本包；事件投递与持久水位属于
`application/execution/table` 和 Board owner。

## Review 指南

检查是否出现第二份状态词表、证据截断或 task 身份判据，以及调用方是否重新把纯投影
聚合成后端统一 WorkTable。

## 测试与验证

```text
go test ./kernel/worktable -count=1
go test ./application/execution/board/... -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。
