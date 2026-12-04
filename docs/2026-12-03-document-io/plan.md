# 文档摄入与产出（Document IO）设计

> **状态：模型工具面已撤回（2026-12-03 晚）。** 用户裁决「Seelex 不做任何 office
> 预览/CRUD」：`document_read / document_write / document_update / document_convert`
> 与 `backend/tool/io/document` 整包已删除，GUI 不再内嵌 docx/xlsx/pptx 渲染；
> office 交互归 `plugins/office`（`$open` 打开 / `$onlyoffice` 转换）。
> 输入框的**文档附件摄入**（上传落盘）属于另一条链路，本判决不覆盖它。
> 本文保留为设计决策历史，不再作为实现依据。

创建：2026-12-03
状态：设计门禁（模型工具面部分已撤回；见上方状态说明）
范围：xlsx / docx / pptx / pdf 的读取（摄入上下文）、生成、原地回写；GUI 上传入口与模型工具；
不包含：扫描件 OCR、云端 DocSpace 门户、电子书、图片视觉直读（图片通道已存在）。

> **实施状态（2026-12-03，第一批已落地）**
> - `backend/tool/io/document`：格式/错误/引擎接口/Registry 优先级/Service（备份+校验+恢复）/
>   `Extracted.RenderText` 已实现并有单测；
> - 内建引擎（纯 Go）：xlsx（多工作表）/docx/pptx/pdf/csv/txt/html 读取；xlsx/docx 生成；
>   xlsx 单元格、docx/pptx 文本外科回写——`testdata/` 真实 fixture 全部通过；
> - 工具面：`document_read/write/update/convert` 已注册、已分封、已有路径 scope 用例；
> - Office365/WPS COM 适配器已实现，但本机注册表指向已卸载的 Office16（`CreateInstance`
>   返回“没有注册类”），因此只有 opt-in live 用例，未在本机转绿；
> - 尚未实现：OnlyOffice/LibreOffice 适配器、GUI 上传与异步解析（M3）、内建 PPTX/PDF 生成。
>   下面章节保留目标设计；与“已实现”不一致处，以本段为准。


## 0. 工程纪律

本变更触碰契约（`contract/hub`、`contract/dto`）、持久化形状（会话媒体分区新增文档种类）、
多个领域包与前端，因此按 `AGENTS.md` §9 / §12 执行：

1. **契约先行**：先定 DTO、port、engine 接口与所有权，再写实现；禁止先堆 `backend/tool/io/attachment`。
2. **先红后绿**：第 3 章每条缺陷都有会失败的用例；实现顺序是红 → 绿 → 复跑红。
3. **单一实现**：文档抽取/生成/回写判据只允许一份。`attachment` 只消费文档域的结果，
   不许自己再写一套“什么格式能读”的判据；`onlyoffice` 插件保留为“知识型 Skill”，
   但在 Seelex 原生链路上被策略引擎取代时必须显式标注（见 §5 反孤立门禁）。
4. **引擎策略是唯一选择点**：`Office365 > WPS > OnlyOffice > LibreOffice` 的优先级只在
   `document.Registry.Select` 一处实现；适配器不得自己决定“我优先”。
5. **无引擎必须显式失败**：不允许静默降级成“把二进制当文本”或“假装解析成功”。
6. **异步必须可取消**：上传解析任务登记取消句柄，急停设计（`docs/2026-12-03-emergency-stop/plan.md`）
   的 `CancelSessionTasks` 是唯一取消入口；解析器必须检查 `ctx`。
7. **备份与 commit**：不删 `.seelex`/`dist`；不自动 commit/push；实现批次可独立回滚。
8. **迁移与告警**：新增的文档种类是会话媒体分区的**追加**，旧数据无影响；回写保存策略
   （原子替换 / 备份）必须写进 release notes。

## 1. 灵感 + 模型

### 1.1 外部灵感（谁这么做过、抄哪一条）

- **DeepSeek 文件上传（类比对象）**：聊天端接受 pdf/doc/docx/ppt/pptx/xls/xlsx/txt/md/csv；
  上传后**异步解析**，把抽取出的文本作为上下文交给模型；模型不做视觉直读（扫描件按 OCR 文本处理）。
  官方限额：PDF/Word/PPT 100 MiB，图片 64 MiB，表格/纯文本 32 MiB。
  抄的两条：① 格式面与“解析后进上下文”的产品语义；② 限额分层（文档 > 表格/文本）。
- **OpenAI Files API / Responses `input_file`**：把“上传”和“推理”解耦，引用而非内联。
  抄的一条：文档实体有**稳定 ref**（会话媒体分区的 `document:<hash>`），消息只带 ref。
- **Office 自动化四大家族的行业事实**（本机 2026-12-03 实测）：
  - Office365（Word/Excel/PowerPoint COM ProgID 全部注册）；
  - WPS（`KWPS.Application` / `KET.Application` / `KWPP.Application`，本机未注册）；
  - OnlyOffice（`x2t.exe` 已安装；Document Builder 未安装）；
  - LibreOffice（`soffice` 未安装）。
  抄的一条：**不要重造格式引擎**，按用户已装的套件走原生 CRUD（Strategy + Adapter）。
- **本仓库既有真机结论**（`backend/tool/io/attachment/README.md`）：DeepSeek 兼容端点
  **没有文档通道**，`/files` 只收图片、PDF 400。因此“把文档塞给端点”不是选项，
  本地解析 + 文本注入是唯一可行路径。

### 1.2 目标领域模型（愿景描述）

新增限界上下文 **Document**：

- **Document**：一份被 Seelex 认领的文件。身份 = `(归属项目, 执行会话, ref)`，
  ref = 内容哈希（与媒体分区同一套内容寻址）。属性：原始格式（xlsx/docx/pptx/pdf）、
  展示名、字节数、来源（用户上传 / 工作区路径）、解析状态（pending/parsing/ready/failed）。
- **Extracted**：一份 Document 的结构化投影：
  - 工作表：sheet 名 + 行列单元格（值、类型、公式文本）；
  - 段落：标题层级 + 正文 + 表格（docx）；
  - 幻灯片：页码 + 标题 + 文本块（pptx）；
  - PDF：页号 + 文本行（不做版面还原）。
  它是**给模型读的上下文**，不是持久化原件；超过预算按“结构优先、单元截断”裁剪。
- **EmitRequest**：生成/回写请求：
  - `create`：从结构化内容生成新文件；
  - `update`：打开已有文件，执行编辑操作（单元格赋值、段落替换、幻灯片文本替换），
    由引擎负责保存并尽量保留原排版；
  - `convert`：格式转换（复用引擎能力，PDF 输出仅 Office365/WPS/LibreOffice 支持）。
- **Engine**：一台已安装套件的适配器，能力声明 + 四格动作
  （`Extract` / `Create` / `Update` / `Convert`）。选择由 `Registry` 按优先级与能力共同决定。
- **IngestJob**：一次异步解析。状态变化投影成会话事件（`document.ingest`），
  渲染层显示“解析中/已就绪/失败原因”；取消走急停的会话任务取消面。

边界（刻意不属于本域）：
- 不属于 `attachment`：attachment 只回答“这条消息附件怎么发”，文档抽取是 Document 域的事；
- 不属于 `media`：媒体域只管图片随图队列与分区 IO，不解释 office 格式；
- 不属于 `plugins/onlyoffice`：插件是知识型 Skill，原生链路不得依赖“用户读过技能”；
- 不属于 GUI：前端只上传字节、展示状态、触发工具，不解析文档。

### 1.3 需要达到的效果（可验收）

1. 用户把 xlsx/pdf/docx/pptx 拖进输入框，2 秒内看到“解析中”，成功后本轮上下文里
   能读到单元格/段落/页文本；失败必须显示原因（无引擎 / 加密 / 损坏 / 超限）。
2. 模型可调用 `document_read` 读取项目内文档，结果带来源（文件、页/表/段定位）。
3. 模型可调用 `document_write` 生成新文档；`document_update` 对已装引擎支持的格式做
   原地回写，引擎不支持时**显式**返回 `capability_unsupported`，不静默重写。
4. 单测不依赖本机 Office：策略选择、能力矩阵、裁剪、错误语义用 fake engine 全覆盖；
   真机适配器提供 opt-in live test（按环境变量启用），CI 只跑 fake。
5. 同一台机器只允许一个“文档引擎选择”判据（`Registry.Select`），不得出现第二份优先级表。

### 1.4 伪代码（关键分支）

```text
// 选择引擎（唯一判据）
func (r *Registry) Select(op Op, format Format) (Engine, error):
    for engine in r.installed():                 // 已按优先级排序
        if engine.Supports(op, format):
            return engine, nil
    if noneInstalled():
        return nil, ErrNoEngine                  // 显式：请安装 Office365/WPS/OnlyOffice/LibreOffice
    return nil, ErrCapabilityUnsupported         // 装了，但这一格做不到（例如回写 pdf）

// 异步摄入
func (d *Domain) Ingest(ctx, doc Document) (jobID string):
    job := d.jobs.Start(doc, func(jobCtx):
        defer publish(document.ingest, job)
        publish(parsing)
        engine := Select(OpExtract, doc.Format)
        extracted, err := engine.Extract(jobCtx, doc)
        if err: publish(failed, reason); return
        publish(ready, d.trim(extracted, budget))
    )
    d.cancel.Register(sessionID, job)            // 急停唯一取消入口
    return job.ID

// 读工具
func DocumentRead(ctx, args{path, budget}):
    doc := resolveInProject(path)                // 必须经 ProjectScope
    engine := Select(OpExtract, doc.Format)
    return render(engine.Extract(ctx, doc), budget)

// 回写工具（保真优先）
func DocumentUpdate(ctx, args{path, edits}):
    engine := Select(OpUpdate, formatOf(path))
    backup := snapshot(path)                     // 同目录 .bak，失败可恢复
    if err := engine.Update(ctx, path, edits); err:
        restore(backup)
        return explicit(err)                     // 不吞、不重写成“成功”
    verify(path)                                 // 重新 Extract 校验目标状态
```

### 1.5 采用的设计模式

| 模式 | 解决什么问题 | 落点 |
|---|---|---|
| Strategy | 同一 CRUD 在四种套件上有四种实现，调用方不感知 | `Engine` 接口 + 四个适配器 |
| Adapter | COM / CLI / UNO 三种异构调用面收敛成同一接口 | `office365` / `wps` / `onlyoffice` / `libreoffice` 适配器 |
| Registry (+Priority) | “装了什么就用什么”的唯一选择点 | `document.Registry.Select` |
| Ports & Adapters | 领域包不 import 装配器与具体 Router | 领域定义 port，`wiring/registry` 注入实现 |
| State machine | 异步解析的 pending→parsing→ready/failed 与取消 | `IngestJob` + 事件投影 |

### 1.6 需要改动的文件（分层清单）

新增：
- `backend/tool/io/document/`：`engine.go`（接口/能力/错误）、`registry.go`（优先级选择）、
  `extract.go` → **已落地为 `extracted.go`**（Extracted 模型与裁剪）、`job.go`（异步任务，未实现）、
  `tools.go` → **工具落在 `backend/tool/registry/document_tools.go`**（路径 scope 与审批在那层）、
  `detect_windows.go` / `detect_other.go` → 探测并进适配器的 `Available`、
  `engine_office365_windows.go` / `engine_wps_windows.go` → **合并为 `com_windows.go`**（同一对象模型）、
  `engine_onlyoffice.go`、`engine_libreoffice.go`（未实现，优先级常量已留位）、
  `native.go` / `native_ooxml.go` / `native_text.go` / `native_write.go` / `native_update.go`
  （内建兜底，已落地）、README.md。
- `contract/dto/document.go`：`ComposerDocument` / `ComposerDocumentRequest` / `DocumentIngestView`。
- `contract/hub/document.go`：`document.attach|resolve|read` 参数与结果（或扩既有 media RPC，
  见 §2 决策）。

修改：
- `backend/tool/io/attachment/inline.go`：文档分支改为“交给 Document 域抽取”，删除自己的
  `inlineType` 判据（保留 text/* 直通作为快速路径，但判据同源）。
- `backend/engine/assemble/runtime_tools.go`：注册 `document_read/write/update/convert`。
- `backend/limit/policy/decls.go` + 路由组表：四把工具分封（FSRead / FSWrite）。
- `application/hub/server/workspace_rpc.go` + `boot/sessiondapp`：上传/解析/读取 RPC。
- `gui/bridge.go` / `gui/driver_workspace_actions.go`：桥面方法。
- `gui/frontend/dist/composer-attachments.js` / `app.js` / `chat-view.js`：接受文档、
  显示解析状态、在对话区渲染文档卡。
- `test/tool_meta_declaration_test.go` 的扫描面（自动）；`test/` 新增端到端用例。

## 2. 调研依据与架构

### 2.1 外部条款摘要

- DeepSeek 聊天端格式面：pdf/doc/docx/ppt/pptx/xls/xlsx/txt/md/csv + 图片；异步解析；
  文本进上下文；扫描件按 OCR。
- DeepSeek Files API 限额：PDF/Word/PPT 100 MiB，图片 64 MiB，表格/文本 32 MiB；
  文档上传 120 s、其它 10 min；单用户 25 GiB / 10,000 文件。
- 本仓库真机：DeepSeek 兼容端点**没有文档通道**（`image_url` 通，file 400），
  因此只抄“产品语义与格式面”，不抄“端点直传”。
- Office 自动化面：Office365/WPS 走 COM（`go-ole` 已在 vendor）；OnlyOffice 走
  `x2t`（转换）与 `docbuilder`（生成/PDF）；LibreOffice 走 `soffice --headless`
  与 UNO（回写）。

### 2.2 包级架构图

```mermaid
flowchart LR
    FE["gui/frontend<br/>上传 / 状态 / 文档卡"] --> BR["gui.Bridge"]
    BR --> APP["application/hub/server<br/>document.* RPC"]
    APP --> SESS["boot/sessiondapp<br/>会话宿主"]
    SESS --> DOC["backend/tool/io/document<br/>Document 域"]
    SESS --> ATT["backend/tool/io/attachment<br/>消息附件分流"]
    ATT --> DOC
    DOC --> REG["Registry.Select<br/>唯一优先级判据"]
    REG --> E1["engine_office365<br/>COM"]
    REG --> E2["engine_wps<br/>COM"]
    REG --> E3["engine_onlyoffice<br/>x2t + docbuilder"]
    REG --> E4["engine_libreoffice<br/>soffice / UNO"]
    TOOLS["backend/engine/assemble<br/>document_* 工具"] --> DOC
    STORE["store/artifact<br/>会话媒体分区"] --> DOC
```

依赖方向：`application → backend/tool/io/document → 适配器`；领域包不 import
`application/*`、不 import 具体 Router；`attachment` 单向依赖 `document`，反向禁止。

### 2.3 数据流 / 时序图

**上传摄入：**

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户
    participant F as 前端
    participant B as Bridge/hub
    participant H as sessiond
    participant D as Document 域
    participant E as Engine

    U->>F: 拖入 xlsx
    F->>B: document.attach(session, name, mime, base64)
    B->>H: 归属校验 + 落会话媒体分区
    H->>D: Ingest(doc)（异步，返回 job）
    D-->>F: document.ingest(parsing)
    D->>E: Select(Extract, xlsx).Extract(ctx)
    E-->>D: Extracted
    D-->>F: document.ingest(ready, 摘要)
    Note over D,F: 解析结果在下一轮请求前注入上下文；<br/>取消走急停 CancelSessionTasks
```

**模型读写与原地回写：**

```mermaid
sequenceDiagram
    autonumber
    participant M as 模型
    participant T as document_* 工具
    participant R as Registry
    participant E as Engine
    participant FS as 项目文件

    M->>T: document_read(path)
    T->>R: Select(Extract, format)
    R-->>T: engine
    T->>E: Extract()
    E-->>T: Extracted → 文本（裁剪）
    T-->>M: 带定位的上下文

    M->>T: document_update(path, edits)
    T->>R: Select(Update, format)
    alt 引擎支持 Update
        T->>FS: 备份 .bak
        T->>E: Update(ctx, path, edits)
        E->>FS: 保存（原子替换）
        T->>E: Extract() 校验目标状态
        T-->>M: 成功 + 变更摘要
    else 引擎不支持
        T-->>M: capability_unsupported（显式，不改文件）
    end
```

### 2.4 引擎能力矩阵（实现必须按此声明，不允许适配器自称更强）

| 能力 | Office365 | WPS | OnlyOffice | LibreOffice | native（兜底） |
|---|---|---|---|---|---|
| Extract docx/xlsx/pptx | ✅ COM | ✅ COM | ✅ x2t→txt/csv（**仅首个工作表**） | ✅ soffice | ✅ 纯 Go（多工作表完整） |
| Extract pdf | ✅ Word 打开 | ✅ | ✅ pdf→docx→txt | ✅ pdftotext/soffice | ✅ `ledongthuc/pdf` |
| Create docx/xlsx/pptx | ✅ | ✅ | ✅ docbuilder | ✅ UNO/宏 | ✅ docx/xlsx（最小 OOXML）；❌ pptx |
| Create pdf | ✅ | ✅ | ✅ docbuilder（唯一可靠 PDF 输出） | ✅ | ❌ |
| Update 原地保真 docx/xlsx/pptx | ✅ | ✅ | ⚠️ 仅 docbuilder 脚本，保真有限 | ⚠️ UNO，保真有限 | ✅ 外科改 XML（保留其余结构；跨 run 文本显式失败） |
| Update pdf | ⚠️ 仅表单/注释 | ⚠️ | ❌ | ❌ | ❌ |

“⚠️/❌”必须由适配器 `Supports` 返回 false，Registry 回 `capability_unsupported`。

**为什么有 native 兜底**：2026-12-03 实测本机 OnlyOffice `x2t` 的 xlsx→csv **只导第一张表**、
html 输出静默失败；Office365/WPS 未真实安装。没有 native 就会退化成“有文件但读不出”。
native 的优先级最低（`NativePriority=90`），装了可用套件时永远先走套件；它不是第二份
“office 策略”，而是无套件机器上的确定性保底。OnlyOffice/LibreOffice 适配器仍按本矩阵实现，
但第一批未接入（见文首实施状态）。

已实现的适配器：`office365` / `wps`（COM，Windows）、`native`（全平台）。
未实现：`onlyoffice` / `libreoffice`（优先级常量已留位）。

## 3. 现状与缺陷

### 3.1 现状结构

- 用户消息只能带图片：`contract/dto/composer_image.go` 的 `ComposerImageRequest`
  注释写死“MimeType 必须是 image/*”；`gui/frontend/dist/composer-attachments.js:21`
  的白名单只有五种图片。
- 文档附件降级：`backend/tool/io/attachment/inline.go:68-85` 只把 `text/*`、
  JSON/XML/CSV 类内联，office/PDF 走 `inline.go:77` 的“不是可直接内联的文本类型，未发送”。
- 模型文件工具是行式文本：`backend/tool/registry/router.go:180-200` 的 `read_file`
  直接把字节转字符串按行切；`router.go:461-475` 的 `write_file` 只写字符串。
- 唯一的 office 能力是插件技能：`plugins/onlyoffice/plugin.md` + `SKILL.md`（bash 起 x2t/docbuilder），
  无原生接口、无单测、依赖用户读过技能。

### 3.2 编号缺陷表

| # | 现象 | 根因（文件:行） | 能证明它的红测（新增） |
|---|---|---|---|
| D1 | 用户把 xlsx 拖进输入框被拒 | 前端白名单只收图片：`gui/frontend/dist/composer-attachments.js:21` | `composer-attachments.test.mjs` 新增 `rejectsSpreadsheet`（当前绿=拒收，改造后必须红） |
| D2 | 契约没有文档种类 | 只有 `ComposerImageRequest`：`contract/dto/composer_image.go:19-45` | `TestComposerDocumentRoundTrip`（编译失败即红） |
| D3 | 文档消息不发上下文 | `inline.go:77` 对 office/pdf 只产诊断 | `TestPlanForExtractsSpreadsheetCells`（当前注记为“未发送”，断言必须能读到单元格） |
| D4 | 模型读不了二进制文档 | `router.go:180-200` 按行切字符串 | `TestReadFileRejectsOfficeBinary`（当前把 0x50 0x4B 当文本）→ 新工具 `TestDocumentReadSpreadsheet` |
| D5 | 模型写不了二进制文档 | `router.go:461-475` 只写字符串 | `TestDocumentWriteProducesOOXML`（文件头必须是 ZIP 的 PK\x03\x04） |
| D6 | 回写没有保真语义 | 无引擎抽象、无备份/校验 | `TestDocumentUpdateBacksUpAndVerifies`（失败必须恢复备份） |
| D7 | 无引擎时无提示 | 不存在选择点 | `TestRegistryNoEngineIsExplicit`（错误必须点名安装指引） |
| D8 | 优先级可能被适配器各自实现 | 不存在 | `TestRegistryPriorityOffice365OverWPSOverOnlyOfficeOverLibreOffice` |

### 3.3 缺陷与用例对应

D1↔`rejectsSpreadsheet`；D2↔`TestComposerDocumentRoundTrip`；D3↔`TestPlanForExtractsSpreadsheetCells`；
D4↔`TestDocumentReadSpreadsheet`；D5↔`TestDocumentWriteProducesOOXML`；
D6↔`TestDocumentUpdateBacksUpAndVerifies`；D7↔`TestRegistryNoEngineIsExplicit`；
D8↔`TestRegistryPriority...`。

## 4. 里程碑与测试

### M0 契约与结构门禁（先红）

- 新增 `contract/dto/document.go`、`contract/hub/document.*` 参数形状；
- 新增 `document.Engine` / `Registry` / `Extracted` 与 **fake engine**；
- 红测：D2、D7、D8；`go build ./...` 必须因缺实现而红（编译期钉子）。

验收门：`go test ./contract/... ./backend/tool/io/document/...` 红→绿；`go vet` 干净。

### M1 引擎策略 + 只读链路

- 实现 `Registry.Select`（唯一优先级）；实现 OnlyOffice 与 LibreOffice 适配器的 `Extract`
  （本机 OnlyOffice 可用；LibreOffice 适配器按探测缺席跳过）；
- `document_read` 工具 + 权限声明 + 工具分封；
- 红测：D3、D4、D8。

验收门：`go test ./backend/tool/io/document/... ./test/ -run Document` 全绿；
`go test ./test/ -run TestEveryRegisteredTool` 不点名新工具。

### M2 写与原地回写（Office365/WPS）

- `engine_office365_windows.go`（COM：Word/Excel/PowerPoint）、`engine_wps_windows.go`；
- `document_write` / `document_update` / `document_convert`；
- 备份 + 重新抽取校验 + 失败恢复；
- 红测：D5、D6；opt-in live：`TestLiveOffice365UpdateRoundTrip`（本机 Office365）。

验收门：单测全绿；live 用例在本机通过（CI 跳过）；失败路径有用例钉住“不改文件”。

### M3 GUI 上传 + 异步解析

- 前端白名单扩到文档；`document.attach` → 异步 `IngestJob` → `document.ingest` 事件；
- 对话区文档卡（名称/大小/状态/失败原因）；取消按钮接急停；
- 红测：D1、异步状态机 `TestIngestJobStateMachine`、取消 `TestIngestCancelOnEmergencyStop`。

验收门：`node --test gui/frontend/dist/*.test.mjs` 绿；手工冒烟：拖入真实 xlsx 能看到单元格。

### M4 保真与边界

- 加密文档、损坏文件、超大文件、无引擎、只读目录的显式失败；
- 解析预算（默认 256 KiB 文本 / 2000 行单元格）与裁剪标注；
- 旧测试翻新：`backend/tool/io/attachment/inline_test.go` 的文档分支改断言“交给 Document 域”，
  `attachment/README.md` 的判定表同步；`plugins/onlyoffice` 文档标注“原生链路已接管，
  插件保留为知识/降级路径”。

### 测试矩阵

| 层 | 用例 | 依赖 |
|---|---|---|
| 纯逻辑 | 优先级、能力矩阵、裁剪、状态机、错误码 | 无 |
| 适配器 | 参数拼装、探测、失败回执 | fake runner |
| 工具 | schema、路径门、权限声明、回写备份 | fake engine |
| 真机 opt-in | Office365/OnlyOffice/LibreOffice 各一条 | 环境变量门 |
| 前端 | 白名单、去重、状态渲染 | node |

## 5. 验证与保障

- lint/构建：`gofmt -l .`、`go build ./...`、`go build -tags "gui,desktop,production" ./...`、
  `go vet ./...`。
- 结构门禁：`go test ./test/ -run TestEveryRegisteredTool`（新工具必须分封）；
  `go test ./backend/tool/io/document/...`（无第二份优先级表：源码扫描只允许一处
  `office365.*wps.*onlyoffice.*libreoffice` 顺序常量）。
- 性能：单次 Extract 预算 2 s（≤10 MiB 文档）；超时转 `failed` 并保留原因，不阻塞轮次。
- 锁竞争：COM 适配器按进程单实例串行（Office 不允许并发自动化同一应用实例），
  用 `sync.Mutex` 落在适配器内，不引入全局锁表；单测断言并发调用串行。
- 数据竞争：`go test -race ./backend/tool/io/document/...`（Linux CI）；Windows 本地若
  `CGO_ENABLED=0` 不得声称 race 已跑。
- 上游接入口：谁消费新能力——`document_read/write/update` 工具（模型）、
  `attachment.PlanFor`（消息附件）、GUI 上传链路；三条各有一条用例证明消费发生。
- 反孤立门禁：新增工具名必须在 `backend/limit/policy` 声明表与路由组表出现；
  新增 DTO 必须有生产消费者；被替换的 `inlineType` 文档分支必须零引用或保留为唯一快速路径。

## 6. 红测复跑

| 缺陷 | 红测 | 期望结果 | 未转绿归属 |
|---|---|---|---|
| D1 | `rejectsSpreadsheet` | 改造后接受 xlsx 且失败信息不再是“只收图片” | 前端 |
| D2 | `TestComposerDocumentRoundTrip` | DTO 编解码通过 | 契约 |
| D3 | `TestPlanForExtractsSpreadsheetCells` | 能读到 `A1` 的值 | attachment/document |
| D4 | `TestDocumentReadSpreadsheet` | 返回带 sheet/坐标的文本 | document |
| D5 | `TestDocumentWriteProducesOOXML` | 产物 `PK\x03\x04` 且可被 Extract 读回 | document |
| D6 | `TestDocumentUpdateBacksUpAndVerifies` | 失败恢复备份、成功校验通过 | document |
| D7 | `TestRegistryNoEngineIsExplicit` | 错误含安装指引、不 panic | document |
| D8 | `TestRegistryPriority...` | 选择顺序与常量一致 | document |

复跑命令：

```text
go test ./backend/tool/io/document/... -count=1 -v
go test ./backend/tool/io/attachment/... -count=1 -v
go test ./test/ -run 'Document|ToolMeta' -count=1 -v
node --test gui/frontend/dist/composer-attachments.test.mjs
```

判定标准：行为变正确，而不是断言被放宽；失败路径必须仍有用例钉住“不改文件、不静默成功”。
