# test/memory（集成用例分卷）

## 生态位

长期记忆：项目/全局作用域的追加式账本、确定性渲染件、四把记忆工具与端到端落点。

覆盖：`memory_*.go`；未归属文件由覆盖自检拦下。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### memory_e2e_test.go

- `func memoryE2EWriteArgs(scope, id, title, body string) string`
- `func TestLongTermMemoryEndToEndThroughToolFace(t *testing.T)`
