# backend/tool/io/attachment

## 生态位

`backend/tool/io/attachment` 把「手上已有的附件」变成「provider 端点真的能收的载体」：
图片原样走附件通道，文档按端点实际能力降级为内联文本或诊断说明。

主要调用方：`seelebridge` 根包的输入装配路径与真机冒烟测试。

## 职责与非职责

- 做：按 `FileKind` 分流（`PlanFor`）；文档能否当文本读的判定与内联；逐条处置说明（`Notes`）与模型面向文本（`ModelText`，文本内联正文 + 非文本/超限文档的可行动诊断）。
- 不做：不落盘、不做配额管理（归 `store` 媒体分区）、不决定 UI 展示。

## 为什么文档必须降级

真机实测（`api.deepseek.com` / `deepseek-v4-flash`）的结论：

| 通道 | 结果 |
|---|---|
| 图片 `image_url` | 通（模型能答出图里的颜色） |
| OpenAI 官方嵌套形状 `{"type":"file","file":{...}}` | 400：端点读的是**扁平**字段 |
| 扁平 `{"type":"file","file_data":…,"filename":…}` | 只认 webp/png/jpeg/gif，PDF/text 一律 400 |
| `/files` 上传（`purpose=user_data`） | 同样只收图片，PDF 400 |
| Anthropic 兼容端点的 document block | 200 但内容不进模型（回答为空） |

所以**文档通道在这个端点上不存在**。硬塞的正确做法是降级：能当文本读的内联成文本
（同问法真机验证过，模型能原样答出附件里的编号），不能读的给诊断——绝不静默丢弃。

## 数据流图

```mermaid
flowchart LR
    IN["调用方手上的附件<br/>types.FilePart[]"] --> PLAN["PlanFor 按 FileKind 分流"]
    PLAN -->|是图片| FILES["Files：原样交给 provider 附件通道"]
    PLAN -->|是文档| TEXT{"能当文本读？"}
    TEXT -->|能| INLINE["Text：内联进提问"]
    TEXT -->|不能| NOTE["Notes：诊断说明（写给人看）"]
    FILES --> OUT["Plan 结果"]
    INLINE --> MODEL["ModelText：内联正文或 <attachment status=not-inlined> 诊断"]
    NOTE --> MODEL
    MODEL --> OUT
    LIMIT["单文档内联上限 256 KiB<br/>超限只给诊断"] -.-> INLINE
```

`Text` 由调用方拼进提问；`Notes` 只用于日志与界面；`ModelText` 是给模型看的
文档处置结果（文本内联正文 + 非文本/超限等文档的诊断，绝不静默丢弃）。

## 并发、存储与错误语义

- 无共享状态、无锁；纯函数式分流。
- 单个文档内联上限 `Limit = 256 KiB`：内联既吃上下文也吃 token，超限降级为诊断。
- 读取失败不静默丢弃：读取错误由提交面整条拒绝；成功读到的非文本/超限文档在
  `Notes` 与 `ModelText` 都留下诊断条目。

## 扩展方式

端点新增文档通道时，改 `inlineDocument` 的分流判据即可；新增附件类型时在
`PlanFor` 增加分支，并同步本 README 的判定表。

## Review 指南

- 是否出现「静默丢弃附件」的路径（必须至少产出 `Notes` / `ModelText` 诊断）。
- 模型输入是否只消费 `PlanFor.ModelText`，没有在调用方复制第二份 MIME 判据。
- 内联文本是否可能无界增长（必须受 `Limit` 约束）。
- 是否把原生不支持的形状直接塞给端点（会 400 整次请求）。

## 测试与验证

```text
go test ./backend/tool/io/attachment -count=1
go test ./seelebridge/... -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### inline.go

- `func PlanFor(files []types.FilePart) Plan` — PlanFor 按 FileKind 分流：图片原样保留，文档走文本内联或诊断。
- `func uninlinedAttachment(file types.FilePart, note string) string` — uninlinedAttachment 把未内联文档的诊断包进与内联文档同形的标注。
- `func (p Plan) TextSuffix() string` — TextSuffix 返回可直接拼到提问后面的内联文本（没有内联内容时为空串）。
- `func inlineDocument(file types.FilePart) (string, string)` — inlineDocument 把一个文档附件降级成内联文本；返回空文本时 note 说明为什么没发。
- `func mimeOf(file types.FilePart) string` — mimeOf 取附件的 MIME：没写就按内容嗅探，避免「没填 MIME」被当成不可内联。
- `func inlineType(mime string) bool` — inlineType 判断该 MIME 能不能安全地当文本读：text/* 一律可以，
- `func displayName(name string) string` — displayName 保证诊断与内联标注里的文件名不会把标注本身弄坏。

### inline_test.go

- `func doc(name, mime string, data []byte) types.FilePart`
- `func TestPlanForSeparatesImageAndDocument(t *testing.T)`
- `func TestPlanForInlineDecision(t *testing.T)`
- `func TestInlineKeepsAttachmentBodyReadable(t *testing.T)`
- `func TestPlanForEmptyInput(t *testing.T)`
