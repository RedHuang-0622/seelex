---

name: "onlyoffice"
description: "OnlyOffice 文档引擎：桌面版捆绑 x2t 无 GUI 格式转换（docx/xlsx/pptx/odt/pdf/html/txt/epub 等，Windows 实测矩阵在文内）+ Document Builder 程序化生成与 PDF 导出 + DocSpace 官方 MCP 门户自动化。凡涉及 office 文档格式转换、程序化生成文档、DocSpace 门户操作，先读本技能。"
runtime: external
requires: [soffice, x2t]
---

# OnlyOffice 文档引擎

> 分工：**给人看**文件用 `$open`（可见窗口，套件按 `office.yaml` 优先级选）；本技能只管
> **无 GUI 转换与程序化生成**。两者不是互相替代——别用本技能的 x2t 去"打开"文件，
> 也别用 `$open` 做批量转换。

三档能力按可用性降级，先探测再动手：

| 档 | 工具 | 适用 | 依赖 |
|---|------|------|------|
| 1 | **x2t**（桌面版捆绑转换器） | 本地无 GUI 格式转换（**PDF 输出除外**） | 已装 ONLYOFFICE 桌面版即自带 |
| 2 | **Document Builder**（docbuilder.exe） | PDF 导出、程序化创建/编辑文档 | 免费，需单独安装 |
| 3 | **DocSpace MCP**（官方 onlyoffice/docspace-mcp） | DocSpace 门户（云端/自托管）的房间/文件/成员自动化 | portal + API key |

**判据**：本地文件转换 → 档 1（PDF 输出走档 2）；从数据生成文档 → 档 2；操作的是 DocSpace 门户里的文件 → 档 3。

## 档 1：x2t 零安装转换

### 找到 x2t

- Windows：`C:\Program Files\ONLYOFFICE\DesktopEditors\converter\x2t.exe`（随 ONLYOFFICE 桌面版安装）。
- Linux：`/opt/onlyoffice/desktopeditors/converter/x2t`。
- 探测不到再走档 2（先装 Document Builder，别浪费时间给 x2t 修环境）。

### 调用配方（三条铁律，都是实测踩出来的）

1. **CWD 必须切到 converter 目录**：在别处运行直接报 `Couldn't create temp folder`（exit=1）。
2. **输入/输出一律绝对路径**（Windows 原生反斜杠），引号包住。
3. **输出目录必须已存在**。

```bash
cd "/c/Program Files/ONLYOFFICE/DesktopEditors/converter"
./x2t.exe 'C:\work\in.docx' 'C:\work\out.odt'
```

### 实测矩阵（2026-11-14，Windows DesktopEditors 捆绑 x2t）

| 转换 | 结果 |
|------|------|
| html → docx | ✅ |
| docx → odt | ✅ |
| docx → txt | ✅ |
| pdf → docx | ✅（PDF 作输入没问题） |
| docx → pdf | ❌ `DoctRenderer error code=open`（exit=80） |
| html → pdf | ❌ 同上 |

**规律**：PDF 作**输出**必失败（sdkjs 渲染链在捆绑环境不完整）→ 一律走档 2；PDF 作**输入**可用。
官方声明的全格式面：docx/odt/xlsx/ods/pptx/odp/csv/rtf/txt/html/epub/fb2/djvu/xps/pdf（未逐一实测，新方向先用 1 个文件验证再批量）。

**markdown 不是 x2t 输入格式**：md→docx 先把 md 转 html，再 x2t html→docx。

### 产物验证（别信 exit code）

失败也可能被管道吃掉退出码；**唯一判据是产物文件存在且类型正确**：

```bash
file out.odt        # OOXML 应报 Microsoft Word/Excel 2007+，PDF 应报 PDF document
```

## 档 2：Document Builder（转换 + 生成 + PDF 导出）

未装时下载：https://github.com/ONLYOFFICE/DocumentBuilder/releases（免费）。
Windows 装完是 `C:\Program Files\ONLYOFFICE\DocumentBuilder\docbuilder.exe`；Linux/macOS 见官方文档 https://api.onlyoffice.com/docs/document-builder/get-started/overview

### 转换（含 PDF 导出）

```js
// convert.docbuilder —— JS 语法
builder.OpenFile("C:/work/in.docx");
builder.SaveFile("pdf", "C:/work/out.pdf");   // "docx"/"xlsx"/"pptx"/"odt"/"jpg"/"png" ...
builder.CloseFile();
```

```bash
docbuilder.exe convert.docbuilder
```

外部传参：`docbuilder.exe --argument '{"path":"C:/work/in.docx"}' convert.docbuilder`，脚本内读全局 `Argument` 对象。

### 程序化生成文档

```js
// hello.docbuilder —— 从零创建 docx（不需要 OpenFile）
builder.SetTmpFolder("DocBuilderTemp");       // 可选：指定临时目录
var oDocument = Api.GetDocument();
var oParagraph = oDocument.GetElement(0);
oParagraph.AddText("Hello from Document Builder");
builder.SaveFile("docx", "C:/work/hello.docx");
builder.CloseFile();
```

```js
// sheet.docbuilder —— 从零创建 xlsx
var oWorksheet = Api.GetActiveSheet();
oWorksheet.GetRange("A1").SetValue("Hello");
builder.SaveFile("xlsx", "C:/work/sheet.xlsx");
builder.CloseFile();
```

完整 API（Api.\* 全家桶）见 https://api.onlyoffice.com/docs/document-builder/ ——文字/表格/演示三套 API 与桌面版编辑器宏一致。

## 档 3：DocSpace MCP（官方）

连接 ONLYOFFICE DocSpace 门户（云端 `*.onlyoffice.com` 或自托管）——**管门户里的房间/文件/成员，不是本地转换**。
仓库 https://github.com/ONLYOFFICE/docspace-mcp （MIT），工具清单见其 `docs/reference/tools.md`。

- **远程端点（零部署，推荐）**：Streamable HTTP `https://mcp.onlyoffice.com/mcp`；旧客户端兼容 `https://mcp.onlyoffice.com/sse`。
- **本地**：Docker 镜像 `onlyoffice/docspace-mcp`，支持 stdio/SSE/HTTP 传输。
- **凭据**：`DOCSPACE_BASE_URL`（门户地址）+ `DOCSPACE_API_KEY`（门户 Developer Tools → API keys 生成）；也支持 Personal Access Token / Basic / OAuth 2.0。
- **工具面**：房间 CRUD/归档、文件上传/复制/移动/重命名/删除、成员与权限、以文本方式读取文件。

接入位置：
- zcode / codex：MCP 配置里加 server（远程直连 url + 认证 header；本地 stdio 用 `docker run` + env）。
- seelex：MCP 客户端配置（`config/mcp.yaml`）；若该插件要常驻提供，把 server 声明进 `plugin.md` 的 `mcp_servers`（stdio）。

## 纪律

- 产物写进工作目录，别散落 temp；批量前先用 1 个文件验证整链再循环。
- x2t/docbuilder 是黑盒：唯一验收判据是**产物文件存在且类型正确**（`file`/文件头），exit code 不可信。
- 路径给 Windows 原生格式（反斜杠）；Git Bash 下用 `cygpath -w` 转换后再传。
- 本技能只覆盖本地免费能力；在线协同编辑走 Document Server（Docker）HTTP API，不在本技能展开。
