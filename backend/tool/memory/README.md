# backend/tool/memory — 长期记忆工具面

## 生态位

`backend/tool/memory` 是**长期记忆**在模型面上的形状：四把工具
`memory_write` / `memory_read` / `memory_search` / `memory_delete`。
它只管**形状**（名字、描述、JSON schema、参数校验、返回值形状），落点由宿主注入。

| 层 | 谁 | 管什么 |
|---|---|---|
| 形状 | 本包 | 工具名 / 描述 / schema / 参数校验 / 回执字段 / `ResolveMemoryScope` 双向隔离 |
| 落点 | `boot` 的 `memoryToolPort` | `scope` + 会话 → 目录（`project` 取项目根 `.seelex`、`global` 取数据根、`dot` 取 `dots/<dot_id>/dots_memory/`） |
| 存储 | `store/memory` | 追加式账本 + 确定性渲染件 + 有界读 + 词法检索 |

`Port` 只有两个动词：`Apply`（落一次改动）与 `Load`（读一个作用域并折叠）。
检索、索引、单条读取都在本包根据 `Load` 的结果算——形状只写一处，不下沉成第二份语义。

## 为什么需要这一族工具

记忆落在 `.seelex` 下，而工作区读面把 **`.seelex` 整个列为忽略目录**（它常常就是
数据根，整体放开会把 `lock.owner`、会话正文、媒体一起放给模型）。所以：

- 读法另给一把只读、有界、按作用域聚合的入口（`memory_read` / `memory_search`）；
- 写法同理（`memory_write` / `memory_delete`），让改动**只能**经过
  `store/memory` 的追加式账本——没有"直接改 MEMORY.md"的旁路。

## 四把工具的口径

| 工具 | 参数 | 语义 |
|---|---|---|
| `memory_write` | `scope` `id` `title` `body` + 可选 `tags` `source` `action` | `action` 缺省 `add`；**同 ID 重复 add 显式报错**并要求改 `update`（避免静默覆盖） |
| `memory_read` | `scope` + 可选 `id` `limit` | 给 `id` 读全文；不给回有界索引（id / 标题 / 标签 / 字节数），`truncated` 显式标注 |
| `memory_search` | `scope` `query` + 可选 `limit` | 词法 top-K（与相关记忆同一套分词），命中带短摘要；要看全文再 `memory_read` |
| `memory_delete` | `scope` `id` + 可选 `source` | 追加 `remove` 行让条目失效；账本历史留痕，不物理删除 |

上限全部来自 `store/memory` 的常量（正文 8 KiB、最多 200 条、检索 20 条…），
超限**显式报错**，不静默截断。

## Dot 记忆双向隔离（`scope_dot.go`）

- `WithDotConversation(ctx, dotID)` / `DotIDFromContext(ctx)`：在上下文中标注 Dot 对话身份。
- `ResolveMemoryScope(ctx, requestedScope)`：全仓唯一隔离判定——Dot 对话只允许 `dot`（访问 `project`/`global` 返回 `ErrMemoryScopeIsolated`）；普通任务会话只允许 `project`/`global`（访问 `dot` 返回 `ErrMemoryScopeIsolated`）。

## 数据流

```text
模型发起 memory_* → 框架分发 → 权限面（read/search 归 ro，write/delete 归 rw 项目簇）
  → 本包 handler（参数校验先于落点：空参/坏 JSON/未知 scope 都不会惊动磁盘）
  → Port.Apply / Port.Load
  → boot 适配器：scope → `<…>/.seelex`
  → store/memory：追加式账本 + 确定性渲染件
  → 回执 JSON 回到模型可见的工具结果
```

## 依赖方向

允许：标准库、`store/memory`（存储常量与 Change/Receipt/State 类型）、`contract/dto`。
不允许：依赖 `boot` / `application`（工具面不认识会话与工作区，那些解析在宿主）；
不允许直接 `os` 读写记忆文件（磁盘动作只有 `store/memory` 一处）。
