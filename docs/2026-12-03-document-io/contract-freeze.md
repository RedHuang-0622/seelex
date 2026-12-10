# 文档上传 / 解析契约冻结（S0）

创建：2026-12-03
修订：**2026-12-11（§1.1 / §1.2 口径反转：不按格式拒绝，改成软件线 32 MiB + 硬线 100 MiB）**
状态：**契约已冻结**；S1 实现已落地（`contract/dto` → `contract/hub` → `media` → `driver/hubclient` → `gui`）
范围：用户把**任意文件**上传进会话（md / 代码 / office / pdf / 文本…）、异步解析状态投影、按 ref 读回字节。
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
    ComposerDocumentSoftLimitBytes      = 32 << 20  // 软线：只提示
    ComposerDocumentMaxBytes            = 100 << 20 // 硬线：唯一按大小的拒绝
    ComposerDocumentTextContentMaxBytes = 8 << 20   // 官网"单请求文档文字合计"（文案依据）
    ComposerDocumentChunkBytes          = 512 << 10 // 单帧 hub.invoke 载荷
)

// DocumentFormat 只是**展示 / MIME 归一**身份，不参与"收不收"。
type DocumentFormat string // xlsx / docx / pptx / pdf / csv / txt / md / code / other

type DocumentFormatSpec struct {
    Format    DocumentFormat
    SoftBytes int
    MaxBytes  int
}

func (s DocumentFormatSpec) SizeNotice(size int) string // 软线文案（未超线返回 ""）
func (s DocumentFormatSpec) TooLarge(size int) bool    // 硬线判定

func DocumentFormatOf(name, mimeType string) DocumentFormatSpec // 永不失败
func DocumentMIMETypeOf(format DocumentFormat) string           // 身份 → 规范 MIME
func DocumentExtensionOf(format DocumentFormat) string          // 身份 → 规范扩展名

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
    SizeNotice string `json:"size_notice,omitempty"` // 超过软线时的提示（不阻断）
}

type ComposerDocumentData struct {
    Ref      string `json:"ref"`
    MimeType string `json:"mime_type"`
    Data     []byte `json:"data"` // JSON 上是 base64
}
```

### 1.1 格式判据与错误语义（唯一判据，2026-12-11 修订）

**旧口径（已废弃）**：只认 `xlsx / docx / pptx / pdf / csv / txt`，其余一律
`ErrDocumentFormatUnsupported`，上限按格式分成 32 MiB / 100 MiB 两档。

**现口径：`DocumentFormatOf` 永不因格式失败，收不收只看大小。**

1. 任何文件都返回一个 `DocumentFormatSpec`：扩展名优先、MIME 兜底、认不出落 `other`；
2. 扩展名与 MIME 矛盾时**不再报错**，按扩展名（用户看得见的那一层）定身份；
3. 身份只用于：chip 徽标、落盘扩展名归一、规范 MIME、解析器选择；
4. 两条线唯一：`SoftBytes = 32 MiB`（`SizeNotice` 提示、照常收下）、
   `MaxBytes = 100 MiB`（`TooLarge` 是**唯一**的按大小拒绝）；
5. `ErrDocumentFormatUnsupported` 已删除——仓库里不再有"格式不受支持"这个错误值；
6. 消费方（`contract/hub`、媒体域、桥面、前端）不得再写第二张"能收哪些格式"的表（AGENTS §8）。

为什么反转：用户拖入一份 `子代理-生命周期与派发.md`，旧实现回"只支持
xlsx/docx/pptx/pdf/csv/txt"。而 DeepSeek 官网把 **txt / md / csv / json / 代码文件**
明确归在"纯文本"档（32 MiB、文本内容 8 MiB）——拒绝它们不是能力边界，是本地把
"我没列出来的名字"当成了"不能读"。

### 1.2 官网口径核对（api-docs.deepseek.com，2026-12-11 复核）

| 类别 | 官网口径 | 本仓落点 |
|---|---|---|
| 纯文本（txt/**md**/csv/json/**代码文件**等）、表格（XLSX/XLS）、电子书（EPUB/MOBI） | 原文件 **32 MiB**、文本内容 8 MiB、不计费 | `SoftLimitBytes = 32 MiB`（软线，只提示） |
| PDF / Word / PowerPoint | 单文件 **100 MiB**、1000 页、上传 120 秒 | `MaxBytes = 100 MiB`（硬线） |
| 图片 JPEG/PNG/GIF/WebP | Files API 单图 64 MiB；内联 base64/URL 32 MiB | 输入框图片仍走自建的 5 MiB 档（`ComposerImageMaxBytes`，成本与往返考虑，非官网限制） |
| 单请求 | 最多引用 20 个文档；文档文字合计 8 MiB；文件名 ≤512 字节 | `ComposerDocumentTextContentMaxBytes`（文案依据，不据此拒收） |

两条线的取舍：软线取官网最窄一档（32 MiB）——越过它大概率在模型侧被截断，
值得提示；硬线取官网最宽一档（100 MiB）——越过它连上传都不该开始。
"值得提示"与"本地该拦"是两件事，别混成一条判据。

### 1.3 地址与内容的记账口径（验收第 3 条）

附件在上下文里的记法只有两条，**有确切地址就只记地址**：

1. 有 `url` / `file_id` 等确切地址 → 上下文只记**该地址**（`<attachment url="…"/>`），
   内容等异步读取完成后再记；中间信息（嗅探 MIME、分片、重试、临时路径）只进 Notes；
2. 只有本地字节、没有任何地址 → 内联内容（受 `ComposerDocumentTextContentMaxBytes`
   一档约束）。

实现落点：`backend/tool/io/attachment/inline.go`（`InlineParts` / `InlinePart`）。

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
| 1 | `session_id / upload_id / name / data` 必填（`mime_type` **可空**，2026-12-11 起由宿主按名兜底） | 点名缺失字段 |
| 2 | `offset >= 0` | 点名 `offset` |
| 3 | `kind == "document"` | 点名 `kind` |
| 4 | **不判格式**；`dto.DocumentFormatOf(name, mime_type)` 只用来取两条线 | —（永不因格式失败） |
| 5 | `len(data) <= 512 KiB` | 点名 `chunk` |
| 6 | `offset + len(data) <= dto.ComposerDocumentMaxBytes`（硬线 100 MiB） | 点名 `limit` |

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
2. 硬线 100 MiB 边界（恰好等于上限放行、+1 拒绝），且**不再有"格式上限"这一档**；
3. 任意扩展名 / md / 代码文件 / 空 MIME 一律收下；扩展名与 MIME 矛盾按扩展名定身份、不报错；
4. `ComposerDocument` / `ComposerDocumentRequest` / `MediaAttachDocumentResult` /
   `DocumentIngestView` / `ComposerDocumentData` 的 JSON 往返与 omitempty；
5. 状态词表与事件 kind；
6. 三个方法名的方向与白名单。

2026-12-11 追加的验证面：

```text
go test ./contract/... ./backend/tool/io/media/ ./backend/tool/io/attachment/ \
        ./driver/hubclient/ ./gui/ ./boot/sessiondapp/ -count=1
node --test gui/frontend/dist        # 1487 个前端用例
```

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

### 6.1 2026-12-11 修订后新增的已知偏差

6. **"不按格式拒绝"已落到 five 层，全部有回归判据**：`contract/dto`（判据本体）、
   `contract/hub`（`Validate` 不再判格式、`mime_type` 可空）、`backend/tool/io/media`
   （MIME 兜底、`Code/Other` 保留原扩展名）、`driver/hubclient`（本地硬线 + 软线透出）、
   `gui`（拖放 + 选择器接受所有文件）、前端（`accept="*"`、`documentReject` 只判空与硬线）。
   任一层重新长出"格式白名单"，对应包的测试会先红。
7. **媒体存储的隐藏 8 MiB 单件上限已拆档**：`store/root` 的 `MediaMaxItemBytes`（8 MiB）
   原本对**所有**媒体生效，任何 >8 MiB 的文档都会在落盘时失败（与 dto 的 100 MiB 硬线
   直接冲突）。现增 `MediaDocumentMaxItemBytes = 100 MiB`，图片仍是 8 MiB 档；
   换算点唯一在 `store/artifact.mediaItemMaxBytesFor`。
8. **`gui` 两条既有失败与本轮无关**（stash 掉本轮改动后同样失败，已实测）：
   `TestGUIDraftFirstTurnEventsArriveLive`（`driver_draft_first_turn_live_test.go:448`，
   宿主装配计数为 0）、`TestEmbeddedFrontendExists`（`bridge_test.go:2254`，
   `class="status-table"` 在 `app.js` 里已不存在）。两者都在本轮改动面之外，
   未在本轮修复——交付时按"既有失败"登记，不要算成本轮回归。
