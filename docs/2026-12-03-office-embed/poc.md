# ONLYOFFICE Docs 外挂嵌入 — POC 物料与验收

> **状态：方案已作废（2026-12-03 晚）。** 用户裁决「Seelex 不做任何 office 预览/CRUD」：
> 右侧文件详情对 docx/xlsx/pptx 只给「用 Office 打开」（`plugins/office` 的外部套件
> 可见窗口），不再内嵌 Document Server iframe。本文保留为当时的候选方案与实测协议，
> **不得**作为现行设计依据；重新启用前须先推翻上述裁决。

创建：2026-12-03
状态：**物料已交付，尚未实跑**（Docker daemon 未启动；未获授权拉取约 2 GB 镜像）
范围：右侧文件预览对 `docx / xlsx / pptx / pdf` 的预览 + 编辑的**候选方案**——
自托管 ONLYOFFICE Docs Community（AGPLv3）+ iframe（`DocsAPI.DocEditor`）嵌入。
不含：任何 Go / 前端代码改动、镜像拉取、Docker 启动、许可证法务结论。

> 上游设计背景见 [`docs/2026-12-03-document-io/plan.md`](../2026-12-03-document-io/plan.md)
> （M3：GUI 上传 + 异步解析）与 [`docs/gui/modules/right-sidebar.md`](../../docs/gui/modules/right-sidebar.md)
> （现状：`pdf`=PDF.js、`docx`=docx-preview，`xlsx`/`pptx` 无渲染件）。
> 本方案只解决"**渲染与交互**"这一面；抽取/生成/写回仍归 `backend/tool/io/document`。

## 1. 本批交付物

| 文件 | 作用 |
|---|---|
| [`infra/office/compose.yaml`](../../infra/office/compose.yaml) | 单服务编排：`127.0.0.1:8080:80`、JWT 强制（`${OFFICE_JWT_SECRET:?}`）、五个命名卷、`mem_limit: 2g`、`/healthcheck` |
| [`infra/office/run.ps1`](../../infra/office/run.ps1) | Windows 生命周期：`start\|stop\|status\|health\|stats\|logs`；daemon 不可用即退出；`up --pull never` |
| [`infra/office/run.sh`](../../infra/office/run.sh) | 同语义 POSIX 版本（依赖 `curl`） |
| [`infra/office/README.md`](../../infra/office/README.md) | 前置条件、生命周期、内存测量协议、JWT/回环安全、AGPL 义务、与 x2t 技能分工 |
| [`infra/office/NOTICE.md`](../../infra/office/NOTICE.md) | AGPLv3 来源与源码获取方式（不锁定版本） |
| [`infra/office/demo/index.html`](../../infra/office/demo/index.html) | 最小 `DocsAPI.DocEditor` 示例：`mode=view` vs `mode=edit`，无 CDN，无密钥 |
| 本文件 | 状态、验收步骤、风险、待拍板事项 |

**明确没有做的事**：没有 `docker pull`、没有 `docker compose up`、没有启动 Docker Desktop、
没有任何 Go / 前端 / 契约 / 构建文件改动。

## 2. 本批状态与未实跑原因

`docker version` 原文（2026-12-03，本机）：

```text
Client:
 Version:           29.9.3
 API version:       1.56
 Go version:        go1.26.10
 Git commit:        5457199
 Built:             Tue Nov  3 21:46:10 2026
 OS/Arch:           windows/amd64
 Context:           desktop-linux
failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: The system cannot find the file specified.
```

- Docker **CLI** 可用（Compose v5.7.0）；**daemon 未运行**。
- 未获得拉取 `onlyoffice/documentserver`（约 2 GB）的授权。
- 因此本批只交付可执行物料；**任何"能用/不能用""占多少内存"的结论都尚未产生**。

## 3. 已验证的部分（不依赖 daemon）

```text
# 1) 未设 secret：按设计 fail-closed（退出码 1，stdout 无内容）
$ docker compose -f infra/office/compose.yaml config
error while interpolating services.documentserver.environment.JWT_SECRET: required variable
OFFICE_JWT_SECRET is missing a value: 请先设置环境变量 OFFICE_JWT_SECRET（见 infra/office/README.md「JWT 与回环绑定」）
EXIT=1

# 2) 给了占位 secret：完整解析成功（不需要 daemon）
$ OFFICE_JWT_SECRET=not-a-real-secret docker compose -f infra/office/compose.yaml config
name: seelex-office
services:
  documentserver:
    ...
    image: onlyoffice/documentserver:latest
    mem_limit: "2147483648"
    ports:
      - mode: ingress
        host_ip: 127.0.0.1
        target: 80
        published: "8080"
        protocol: tcp
    healthcheck:
      test: [CMD-SHELL, curl -fsS http://127.0.0.1/healthcheck | grep -q true]
EXIT=0
```

`run.ps1` 语法与行为检查：

```text
$ powershell -NoProfile -Command "\$errs=\$null; [void][System.Management.Automation.Language.Parser]::ParseFile((Resolve-Path 'infra/office/run.ps1').Path,[ref]\$null,[ref]\$errs); ..."
NO PARSE ERRORS

$ powershell -NoProfile -File infra/office/run.ps1 status
[office] Docker daemon 不可用。
[office] 请先启动 Docker Desktop（Windows 需 WSL2 后端），待托盘图标显示 running 后重试。
[office] 本脚本不会自动启动 Docker Desktop，也不会自动拉取镜像。
EXIT=1
```

`run.sh`：`bash -n` 语法通过；`status` 在 daemon 缺席时同样打印提示并退出 1。
demo 页外链自查：`<script src>` 只有 `http://127.0.0.1:8080/web-apps/apps/api/documents/api.js`，
其余 URL 仅 `127.0.0.1:9000`（本地静态服务器）与 `host.docker.internal`（样例文件地址占位）。

`--pull never` 在本机 Compose 版本里存在（保证 `start` 不会隐式拉镜像）：

```text
$ docker compose up --help | grep -A1 -- '--pull'
      --pull string                  Pull image before running
                                     ("always"|"missing"|"never")
```

### 本批发现的两个工程坑（已修，写入 README/脚本注释）

1. **`docker compose config` 不需要 daemon**：解析/插值在本地完成，所以"能不能解析"可以先验，
   不必等 Docker 启动。CI 里可以把这一条当成无 daemon 的结构门禁。
2. **Windows PowerShell 5.1 两个叠加坑**：
   - UTF-8 **无 BOM** 的 `.ps1` 会被按 ANSI/GBK 解码，中文字符串直接破坏语法
     （实测同一文件报 7 条 parse error，含"字符串缺少终止符"）。因此 `run.ps1` 存为
     **UTF-8 with BOM**，这是本目录唯一带 BOM 的文件，属刻意的 Windows 兼容例外。
   - `$ErrorActionPreference = 'Stop'` 时，原生命令向 stderr 写一行会被包成
     `NativeCommandError` 并当作**终止性**异常，导致"daemon 不可用"的友好提示根本跑不到。
     脚本所有 `docker` 调用统一走 `Invoke-Natively`（作用域内 EAP 降为 `Continue`，只看
     `$LASTEXITCODE`）。

## 4. 验收步骤（需用户先拍板，见 §7）

```text
# 0. 前置：启动 Docker Desktop（用户手动，等待托盘 running）
# 1. 拉镜像（需授权，约 2 GB）
docker pull onlyoffice/documentserver:<tag>

# 2. 设 secret（仅当前会话）
$env:OFFICE_JWT_SECRET = -join ((1..32) | ForEach-Object { "{0:x2}" -f (Get-Random -Maximum 256) })

# 3. 启动并等健康检查（首次 60~120 s 属正常）
powershell -NoProfile -File infra/office/run.ps1 start

# 4. 记空闲内存（协议见 §5）
powershell -NoProfile -File infra/office/run.ps1 stats

# 5. 起本地静态服务器放样例文档
cd infra/office/demo && python -m http.server 9000
# 浏览器打开 http://127.0.0.1:9000/

# 6. 在 demo 页填入：
#    DOCUMENT_URL = http://host.docker.internal:9000/<file>
#    DOC_KEY      = 每个文档版本唯一（如 <name>-<mtime>）
#    JWT          = 服务端签发的 token（Document Server 自带 /example/ 可签发）
#    分别点"只读打开"与"编辑打开"

# 7. 复测内存（打开单文档 / 关闭后）
powershell -NoProfile -File infra/office/run.ps1 stats

# 8. 收尾
powershell -NoProfile -File infra/office/run.ps1 stop
```

### 验收判据（"通过"的定义）

| # | 判据 | 不通过的表现 |
|---|---|---|
| A1 | `start` 后 `/healthcheck` 在 300 s 内返回 `true` | 超时 / 容器反复重启 |
| A2 | `.xlsx` 在 `mode=edit` 下能改单元格、`mode=view` 下不能改 | 只读态仍出现编辑工具栏 = 权限没生效 |
| A3 | `.docx`、`.pptx` 能渲染中文且版式无明显错位 | 方块字 / 版式崩塌 |
| A4 | `.pdf` 能打开 | 提示不支持或空白 |
| A5 | 单文档内存增量落在 ~400–800 MB（总量 1 GB 上下） | 单文档直接吃满 2 GiB 或触发 OOM(137) |
| A6 | `stop` 后 `docker ps` 无本项目容器，命名卷仍在 | 卷被删 / 容器残留 |
| A7 | demo 页 Console 无外部域名请求 | 出现 CDN 请求 |

## 5. 内存测量协议（摘要）

三个采样点，每点 3 次、间隔 30 s，取最大与中位：

| 点 | 时机 | 预期（POC 假设，须实测修正） |
|---|---|---|
| A 空闲 | `start` 成功后等 3 min，无编辑器 | 300–800 MB（预热峰值可能近 1 GB，不算） |
| B 单文档 | 打开约 5 MB `.xlsx`（`mode=edit`）等 60 s | A + 400–800 MB，总量 **1 GB 上下** |
| C 关闭后 | 关闭编辑器等 30 s | 部分回落，不要求回到 A |

- **明确否证**："每个文档 2 GB" 不成立；`mem_limit: 2g` 是容器总上限。
- `docker stats` 的 `MEM USAGE` 含 page cache（cgroup 口径），报告须注明。
- 记录表模板与 cgroup 直读命令见 [`infra/office/README.md`](../../infra/office/README.md)「内存测量协议」。

## 6. 风险

| 风险 | 说明 | 缓解 |
|---|---|---|
| 内存 | 常驻几百 MB；多文档并发可能逼近 2 GiB 上限，Docker Desktop 的 WSL2 VM 还要额外余量 | 先按 §5 实测；`mem_limit` 依据实测调；必要时限制同时打开的文档数 |
| Windows 依赖 | 需要 WSL2 + Docker Desktop；daemon 未启动时只有 `config` 类检查可用，`up` 必失败 | `run.ps1` 先探测 daemon 并给中文指引；不自动拉起 Docker |
| 许可证 | AGPLv3 §13：对网络用户须提供对应源码；对外提供服务或修改镜像会扩大义务 | 未修改官方镜像 + `NOTICE.md` 登记源码获取方式；正式对外前须法务确认 |
| 安全 | Document Server 会**主动抓取**文档 URL；JWT 若关闭或 secret 泄漏等于开放签发权 | 只绑 `127.0.0.1`；强制 JWT；secret 只走环境变量、绝不进浏览器 |
| 版本漂移 | 默认 `latest`，行为与内存特性可能随版本变化 | 验收时锁定 tag/digest 并写入测量记录；`NOTICE.md` 以实际 tag 为准 |
| 前端集成未知 | GUI 现有预览是本地渲染，改成 iframe 会引入跨源、CSP、焦点与主题一致性等新问题（尚未评估） | 本轮只做 POC，不做集成；集成前另开设计门禁（`AGENTS.md` §9） |
| 中文/字体 | 镜像自带字体对中文排版的支持需实测（A3） | 若不满足，评估挂载字体卷的代价 |
| 端口冲突 | 8080 可能被占用 | 改 `ports` 与 `run.*` 的 `BaseUrl`、demo 的 `DOC_SERVER` 三处（README 已写明） |

## 7. 需要用户拍板的事项

1. **启动 Docker Desktop**：本批按要求未启动；验收前需你手动启动。
2. **拉取镜像授权**：`onlyoffice/documentserver` 约 2 GB（叠加层可能更多），需要磁盘与网络。
   是否授权、拉取哪个 tag（建议锁定具体 tag 而不是 `latest`）。
3. **端口**：`127.0.0.1:8080` 是否可用；若被占用用哪个替代端口。
4. **secret 管理方式**：确认只走环境变量（当前设计），还是有别的偏好。
   注意：本目录 `.env` **未被 `.gitignore` 忽略**，放进去就有进仓库的风险。
5. **编辑还是只读**：右侧预览的默认态是否只读（`mode=view`），编辑是否为显式动作？
   这决定未来是否需要一条"保存 → `document_update`"的链路。
6. **AGPL 立场**：是否接受 AGPLv3 组件的自托管依赖；对外分发/商业部署前是否需要法务确认。
7. **是否继续**：若内存（§5）超出可接受范围，替代路线是"只读预览用 LibreOffice
   转 PDF + PDF.js"，需要重新评估。

## 8. 明确未触碰的代码面

- `contract/`、`application/`、`boot/`、`gui/`（含 `gui/frontend/dist/*`）、`backend/`、`wiring/`；
- `go.mod` / `go.sum` / `vendor/`；
- `plugins/`（含 `plugins/onlyoffice`）与其它 `docs/` 目录；
- `config/`、`.seelex/`、`dist/`：未读取、未复制、未修改；
- 未执行 `docker pull` / `docker compose up` / `docker compose down(-v)`；
- 未执行任何 commit / push / clean / reset / rebuild。

新增文件只在本批两个独占位置：`infra/office/**` 与 `docs/2026-12-03-office-embed/poc.md`。
