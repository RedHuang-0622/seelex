# 文档上传 / 解析契约冻结（S0）

创建：2026-12-03
状态：**契约已冻结，实现未开始**（本文是 S1/S5 并行实现的唯一契约事实源）
范围：用户把 xlsx / docx / pptx / pdf（可选 csv / txt）上传进会话、异步解析状态投影、按 ref 读回字节。
上位设计：[plan.md](plan.md) §1.6 / §2.4 / M3。

> 本文只冻结**跨层形状**。会话媒体分区落盘、分片拼接、解析任务与 GUI 文档卡均由
> S1/S5 按本文实现；实现与本文不一致时先改本文再看代码（[AGENTS.md](../../AGENTS.md) §9）。

## 0. 边界与复用原则

- **不改既有图片契约**：`contract/dto/composer_image.go` 的 `ComposerImageRequest` /
  `ComposerImage` / `ComposerImageData`，`contract/hub/workspace_write.go` 的 `MediaAttachParams` /
  `MediaAttachResult` / `MediaResolveParams` / `MediaReadParams` 的形状、上限与方法名
  `media.attach` / `media.resolve` / `media.read` **一格未动**。
- 文档上传**复用分片机制**：`upload_id` + `offset` + `finish`，单帧 512 KiB（与图片同值）；
  文档走独立参数、独立结果、独立方法名，避免图片 / 文档在同一个 transfer 名下混写。
- 契约层零依赖：新增 DTO 只依赖 Go 标准库与 `contract/dto`；不 import 实现层。
- 不新增取消方法：解析任务取消走急停唯一入口 `CancelSessionTasks`
  （[2026-12-03-emergency-stop/plan.md](../2026-12-03-emergency-stop/plan.md)）。

## 1. 冻结的 DTO（`contract/dto`）

文件：[`contract/dto/composer_document.go`](../../contract/dto/composer_document.go)

```go
const ComposerDocumentKind = "document"

const (
    ComposerDocumentMaxBytes            = 100 << 20 // docx / pptx / pdf
    ComposerDocumentSpreadsheetMaxBytes = 32 << 20  // xlsx / csv / txt
    ComposerDocumentChunkBytes          = 512 << 10 // 单帧 hub.invoke 载荷
)

var ErrDocumentFormatUnsupported = errors.New("dto: unsupported document format")

type DocumentFormat string // xlsx / docx / pptx / pdf / csv / txt

type DocumentFormatSpec struct {
    Format   DocumentFormat
    MaxBytes int
}

func DocumentFormatOf(name, mimeType string) (DocumentFormatSpec, error)

type ComposerDocumentRequest struct {
    SessionID string `json:"session_id"`
    Name      string `json:"name"`
    MimeType  string `json:"mime_type"`
    Kind      string `json:"kind"` // 固定 "document"
    Data      []byte `json:"-"`    // 裸字节不过 wire
}

type ComposerDocument struct {
    Ref      string `json:"ref"`
    Name     string `json:"name"`
    MimeType string `json:"mime_type"`
    Bytes    int    `json:"bytes"`
    Kind     string `json:"kind"`
}

type ComposerDocumentData struct {
    Ref      string `json:"ref"`
    MimeType string `json:"mime_type"`
    Data     []byte `json:"data"` // JSON 上是 base64
}
```

### 1.1 格式判据与错误语义（唯一判据）

`DocumentFormatOf` 是"能收哪些格式、各自多大"的**唯一**判据：

1. 扩展名优先；扩展名缺席时用 MIME；
2. 扩展名与 MIME 都存在但指向不同格式 → 显式错误（改名伪装不接收）；
3. MIME 参数（`; charset=...`）与大小写先归一；
4. 只认 `xlsx / docx / pptx / pdf / csv / txt`；`xls / doc / ppt / exe` 等一律拒绝；
5. 失败必须 `errors.Is(err, dto.ErrDocumentFormatUnsupported)`，不得静默降级。

上限换算只在 `documentFormatSpec` 一处：docx/pptx/pdf=100 MiB；xlsx/csv/txt=32 MiB。

**迁移义务**：`backend/tool/io/document.FormatOf` 目前也按扩展名判格式。S1 必须让它
委托 `dto.DocumentFormatOf`（或删掉扩展名白名单、只保留路径判定的薄封装），
否则仓库里会出现第二份"什么格式能读"的判据（AGENTS §8）。

## 2. 冻结的解析状态 DTO（M3）

文件：[`contract/dto/document_ingest.go`](../../contract/dto/document_ingest.go)

```go
type DocumentIngestPhase string
const (
    DocumentIngestPending DocumentIngestPhase = "pending"
    DocumentIngestParsing DocumentIngestPhase = "parsing"
    DocumentIngestReady   DocumentIngestPhase = "ready"
    DocumentIngestFailed  DocumentIngestPhase = "failed"
)

const DocumentIngestEventKind = "document.ingest"

type DocumentIngestView struct {
    Ref       string              `json:"ref"`
    SessionID string              `json:"session_id"`
    Phase     string              `json:"phase"` // 取 DocumentIngestPhase 四字面量
    Format    string              `json:"format"`
    Bytes     int64               `json:"bytes"`
    Error     string              `json:"error,omitempty"`     // 仅 failed
    Truncated bool                `json:"truncated,omitempty"` // 预算裁剪提示
    TextBytes int                 `json:"text_bytes"`
    UpdatedAt time.Time           `json:"updated_at"`
}
```

事件 kind 是 `document.ingest`；载荷就是 `DocumentIngestView`。状态机只允许
`pending → parsing → ready|failed`；`UpdatedAt` 零值不是合法业务值。

## 3. 冻结的 hub 方法（`contract/hub`）

文件：[`contract/hub/document.go`](../../contract/hub/document.go)
方法名注册：[`contract/hub/methods.go`](../../contract/hub/methods.go)（驱动 → 板）。

### 3.1 `media.attach_document`

```go
type MediaAttachDocumentParams struct {
    SessionID string `json:"session_id"`
    UploadID  string `json:"upload_id"`
    Offset    int    `json:"offset"`
    Finish    bool   `json:"finish,omitempty"`
    Name      string `json:"name"`
    MimeType  string `json:"mime_type"`
    Kind      string `json:"kind"` // 必须 "document"
    Data      []byte `json:"data"`
}

type MediaAttachDocumentResult struct {
    UploadID string                `json:"upload_id"`
    Document *dto.ComposerDocument `json:"document,omitempty"`
}
```

`Validate` 语义（顺序即判定）：

| # | 判据 | 失败 |
|---|---|---|
| 1 | `session_id / upload_id / name / mime_type / data` 必填 | 点名缺失字段 |
| 2 | `offset >= 0` | 点名 `offset` |
| 3 | `kind == "document"` | 点名 `kind` |
| 4 | `dto.DocumentFormatOf(name, mime_type)` 成功 | 包装 `ErrDocumentFormatUnsupported` |
| 5 | `len(data) <= 512 KiB` | 点名 `chunk` |
| 6 | `offset + len(data) <= 该格式上限` | 点名 `limit` |

回执语义：非 Finish 帧 `Document == nil`（JSON 不落键）；Finish 帧必须带已落盘的
`ComposerDocument`。宿主侧同一 `upload_id` 的后续帧必须校验 `name/mime_type/kind`
未变化（与图片分片既有纪律一致）。

### 3.2 `media.resolve_document`

```go
type MediaResolveDocumentParams struct {
    SessionID string   `json:"session_id"`
    Refs      []string `json:"refs"`
}
// result: []dto.ComposerDocument
```

`Validate`：`session_id` 必填且 `refs` 非空。

### 3.3 `media.read_document`

```go
type MediaReadDocumentParams struct {
    SessionID string `json:"session_id"`
    Ref       string `json:"ref"`
}
// result: dto.ComposerDocumentData（Data 为 base64）
```

`Validate`：`session_id` 与 `ref` 必填。这是**读**通道，不新增存储通道。

## 4. 消费方与上游接入口（S1/S5）

| 方向 | 消费点 | 必须证明 |
|---|---|---|
| 驱动 → 板 | `driver/hubclient` 新增分片上传/读取方法 | 用 `MediaAttachDocumentParams` 分片、Finish 帧取回 `ComposerDocument` |
| 板 → 宿主 | `application/hub/server` 注册三个 handler，经 `host.invoke` 落 owner | 方法名进 `hello.implemented`；未实现前保持 `METHOD_NOT_IMPLEMENTED` |
| 宿主 | 会话媒体分区落盘 + IngestJob | 落盘后发 `document.ingest(view)`；解析结果进下一轮上下文 |
| GUI | 前端文档卡 | 按 `Ref` 叠加 `DocumentIngestView`；`Error`/`Truncated` 必须显示 |
| 附件链 | `attachment.PlanFor` | 文档分支交给 Document 域，不再自写格式判据 |

反孤立门禁：三个方法名必须出现在 `DriverToBoardMethods()`；`DocumentIngestView`
必须至少有一个事件发布点；`ComposerDocumentData` 必须被预览/读面消费。

## 5. 验证

```text
gofmt -l contract
go test ./contract/... -count=1
go build ./...
```

契约侧判据：[`contract/hub/document_test.go`](../../contract/hub/document_test.go) 覆盖

1. 分片超限拒绝；
2. xlsx 32 MiB / 文档 100 MiB 上限（边界恰好等于上限放行）；
3. 未知格式与扩展名/MIME 不一致拒绝；
4. `ComposerDocument` / `ComposerDocumentRequest` / `MediaAttachDocumentResult` /
   `DocumentIngestView` / `ComposerDocumentData` 的 JSON 往返与 omitempty；
5. 状态词表与事件 kind；
6. 三个方法名的方向与白名单。

## 6. 已知偏差与待裁决（交付时必须回看）

1. **既有方法表测试已同步**：`contract/hub/hub_test.go` 的 `TestMethodTablesMatchSpec`
   冻结了方向表与总数；追加三个方法名后必须把该表的期望从 105 改为 108。这是
   "接口变更必须同步测试"（AGENTS §4）的机械更新，不是放宽断言。
2. **ProtoVersion 已升到 31**：`version.go` 追加 v31 版本史并把常量改为 31，
   `contract/hub/read_test.go` 的"上一档被拒"断言同步为 v30，并加入三个新方法的
   当前版本解码用例。三个方法在 handler 落地前仍不得进入 `hello.implemented`
   （未实现按既有口径回 `METHOD_NOT_IMPLEMENTED`）。
3. **格式判据必须收敛（S1 硬前置）**：`backend/tool/io/document.FormatOf` 目前仍是
   第二份扩展名白名单。S1 必须让它委托 `dto.DocumentFormatOf`；
   **`document.FormatOf` 不得保留第二份白名单**（最多保留"路径 → 文件名"的薄封装）。
   判据唯一事实源是 `dto.DocumentFormatOf`（§1.1），不得出现第二份"什么格式能读"的
   表或同义分支。
4. **模块 README 索引未刷新**：`contract/dto/README.md` 与 `contract/hub/README.md`
   的「文件与函数索引」由脚本生成；按本轮独占文件边界未改，验收前需运行
   `python scripts/gen_core_readme_index.py` 并提交生成结果。
5. **handler / 客户端未实现**：本轮不碰 `application/`、`boot/`、`gui/`、`driver/`；
   三个方法目前只在契约白名单里，`hello.implemented` 不应包含它们。
