# infra/office

> **状态：方案已作废（2026-12-03）。** 用户裁决「Seelex 不做任何 office 预览/CRUD」：
> 右侧文件详情对 docx/xlsx/pptx 只给「用 Office 打开」（外部套件可见窗口，见
> [`plugins/office`](../../plugins/office/README.md)），不再内嵌 Document Server
> iframe。本目录仅作为当时的 POC 物料与实测协议留档，**不接入运行链**；
> 其引用的 `backend/tool/io/document` 已删除。重新启用前必须先推翻上面这条裁决。

## 生态位

Seelex 右侧「文件预览」的 office 渲染/编辑**候选后端**：自托管 **ONLYOFFICE Docs Community
Edition**（AGPLv3），由 GUI 以 iframe（`DocsAPI.DocEditor`）嵌入，用来补齐当时的预览缺口
（`pdf`=PDF.js、`docx`=docx-preview，`xlsx`/`pptx` 无渲染件；现状见
[`docs/gui/modules/right-sidebar.md`](../../docs/gui/modules/right-sidebar.md)）。
docx-preview 与 `backend/tool/io/document` 均已于 2026-12-03 删除。

主要调用方：本地 POC 验收入员，以及 `run.ps1` / `run.sh`（同一套子命令语义）。
本目录**不是 Go 包**，不参与 `go build` / `go test`，也不产出可执行文件；它只交付编排、
生命周期脚本、内存测量协议和一页最小 demo。

## 职责与非职责

- **做**：单机 / 只绑回环 / 按需启停的 Document Server 编排；健康检查与内存采样；
  iframe 嵌入的最小示例；AGPLv3 义务登记。
- **不做**：
  - office 解析/转换/写回 —— 2026-12-03 起 Seelex core 不再提供（原 `backend/tool/io/document` 已删除）；
  - 回合内的本地 CLI 转换 —— 归 `plugins/office` 的 `$onlyoffice` 技能；
  - 前端渲染分派 —— 归 `gui/frontend/dist/file-preview.js`（office 不内嵌渲染）；
  - 任何"哪些格式能读/能写"的判据 —— 本目录**不得**产生第二份能力矩阵。

## 前置条件

| 项 | 要求 |
|---|---|
| Docker | Docker Desktop（Windows 需启用 WSL2 后端）+ Compose v2 |
| daemon | **必须已在运行**；脚本不会替你启动 Docker Desktop |
| 镜像 | `onlyoffice/documentserver`，约 2 GB；**需用户授权后手动拉取**，脚本不代拉 |
| 内存 | 容器上限 `mem_limit: 2g`；Docker Desktop 的 WSL2 VM 总内存需大于该值 + 宿主占用 |
| 端口 | `127.0.0.1:8080` 空闲 |
| 样例 | 一份 `.docx`、一份 `.xlsx`（约 5 MB，用于内存测量）、一份 `.pptx`、一份 `.pdf` |

## 目录结构

| 文件 | 作用 |
|---|---|
| `compose.yaml` | 单服务编排：回环端口、JWT 强制、五个命名卷、`mem_limit`、健康检查 |
| `run.ps1` | Windows 生命周期脚本：`start\|stop\|status\|health\|stats\|logs` |
| `run.sh` | 与 `run.ps1` 同语义的 POSIX 版本（需要 `curl`） |
| `demo/index.html` | 最小 `DocsAPI.DocEditor` 示例：`mode=view` 与 `mode=edit` 对比，无 CDN |
| `NOTICE.md` | AGPLv3 来源、源码获取方式、镜像内第三方组件提示 |
| `poc.md`（在 `docs/2026-12-03-office-embed/`） | 本批状态、验收步骤、风险、待拍板事项 |

## 生命周期（按需启停）

`restart: "no"`：容器不随 Docker Desktop 自启动，机器重启后必须手动 `start`。
停止时保留命名卷；只有显式 `down -v` 才会删除 Document Server 自己的数据/日志/缓存
（**不涉及** Seelex 的 `.seelex` 会话与 `config/` 配置）。

```powershell
# 0. 一次性：拉镜像（需先获得授权，约 2 GB；脚本刻意不代拉）
docker pull onlyoffice/documentserver:<tag>

# 1. 设置 JWT secret（只在本会话内，不落盘）
$env:OFFICE_JWT_SECRET = -join ((1..32) | ForEach-Object { "{0:x2}" -f (Get-Random -Maximum 256) })

# 2. 启停与观测
powershell -NoProfile -File infra/office/run.ps1 start          # 启动 + 等 /healthcheck
powershell -NoProfile -File infra/office/run.ps1 health
powershell -NoProfile -File infra/office/run.ps1 status
powershell -NoProfile -File infra/office/run.ps1 stats
powershell -NoProfile -File infra/office/run.ps1 logs --tail 200
powershell -NoProfile -File infra/office/run.ps1 logs --follow
powershell -NoProfile -File infra/office/run.ps1 stop
```

Git Bash / Linux：

```bash
export OFFICE_JWT_SECRET=$(openssl rand -hex 32)
bash infra/office/run.sh start
bash infra/office/run.sh stats
bash infra/office/run.sh stop
```

自己看 demo 页（Document Server 与 demo 页是两个进程）：

```bash
cd infra/office/demo && python -m http.server 9000
# 浏览器打开 http://127.0.0.1:9000/
```

`DOCUMENT_URL` 是**由容器抓取**的地址，不是浏览器抓。POC 里把样例文件放在宿主静态服务器上，
用 `http://host.docker.internal:9000/sample.xlsx`（Linux 宿主改用容器网关 IP 或 `--add-host`）。

## 内存测量协议

目的：回答"这个外挂值不值"——常驻内存是否可接受、是否随文档线性膨胀。**结论必须来自实测，
不要用镜像大小或社区传言代替。**

### 三个采样点

| 点 | 时机 | 采样 | 记录 |
|---|---|---|---|
| **A 空闲** | `start` 成功后再等 3 min（跳过字体/sdkjs 预热峰值），无编辑器打开 | 3 次，间隔 30 s | 取最大与中位 |
| **B 打开单文档** | demo 页 `mode=edit` 打开一个约 5 MB `.xlsx`，等 60 s 渲染稳定 | 3 次，间隔 30 s | 记录文档大小、sheet 数 |
| **C 关闭后** | 关闭编辑器（`destroyEditor` 或关标签页）后等 30 s | 3 次，间隔 30 s | 允许高于 A |

采样命令（两行都记，便于交叉核对）：

```powershell
powershell -NoProfile -File infra/office/run.ps1 stats
# 可选的 cgroup 直读（cgroup v2；v1 用 memory/memory.usage_in_bytes）
docker compose -f infra/office/compose.yaml exec -T documentserver `
  sh -c 'cat /sys/fs/cgroup/memory.current 2>/dev/null || cat /sys/fs/cgroup/memory/memory.usage_in_bytes'
```

### 记录表模板

| 日期 | 镜像 tag/digest | 文档 | A 空闲 (MiB) | B 单文档 (MiB) | C 关闭后 (MiB) | 备注 |
|---|---|---|---|---|---|---|
| 2026-__-__ | `__` | `sample.xlsx` / 5.0 MB / __ sheet | __ | __ | __ | 宿主内存 __ GB |

### 预期区间（POC 假设，须实测修正）

- **A 空闲**：几百 MB（约 300–800 MB）；首次预热阶段可能瞬时接近 1 GB，不算空闲值。
- **B 单文档**：在 A 之上增加约 400–800 MB，量级 **1 GB 上下**。
- **C 关闭后**：通常部分回落但不回到 A；缓存与 GC 不保证立即归还，这属正常。
- **明确否证**：不存在"每个文档 2 GB"的行为。`mem_limit: 2g` 是**容器总上限**，不是单文档预算。

判读规则：

- 若 B 触发 OOM（容器退出码 `137`），先记录实测值再决定是否加 `mem_limit`；不要为了"过测"直接调大。
- `docker stats` 的 `MEM USAGE` 是 cgroup 口径，**含 page cache**；报告里写明这一点，别把它当纯匿名内存。
- 想比对"每文档增量"，用 B − A；想判断"长期常驻成本"，用 A。

## JWT 与回环绑定（安全要求）

- **secret 只走环境变量** `OFFICE_JWT_SECRET`。`compose.yaml` 用
  `${OFFICE_JWT_SECRET:?...}`，未设置时 `docker compose` 直接报错——**fail-closed**，
  不允许"忘了设 secret 就悄悄裸奔"。
- 脚本不打印、不落盘 secret；生成的 secret 只存在于当前 shell 会话。
- **不要在本目录创建 `.env`**：`.gitignore` 当前未忽略它，一个 `git add .` 就会把密钥带进仓库。
- **端口只绑 `127.0.0.1:8080:80`**。不要写成 `8080:80`（等于 `0.0.0.0`），也不要绑局域网 IP：
  Document Server 会主动抓取文档 URL，暴露到局域网等于开放一个任意 URL 抓取面。
- `ALLOW_PRIVATE_IP_ADDRESS: "true"` **仅为 POC** 让容器抓到 `host.docker.internal`；
  一旦对外或长期使用，改回 `"false"` 并使用可公开解析的文档 URL。
- **不要把 secret 交给前端**：demo 页里填的是**服务端签发的 token**，不是 secret。
  iframe 侧绝不能持有 secret（否则等于把签发权发给任何能打开页面的人）。
- token 的 payload 必须与本页发出的 `document` + `editorConfig` 一致；改 `url` / `key` /
  `mode` 都要重签。Document Server 自带 `/example/` 页面可用于签发（以实际页面为准）。

## 与 `plugins/office/onlyoffice`（x2t 技能）的分工

| 面 | `plugins/office/onlyoffice`（x2t 技能） | `infra/office`（本目录） |
|---|---|---|
| 形态 | 回合内 bash 调本地 CLI | 常驻容器 + HTTP API / iframe |
| 用途 | 格式转换、程序化生成文档 | 人在 GUI 里**看**和**改**文档 |
| 依赖 | 本机 DesktopEditors 安装 | Docker Desktop + 镜像 |
| 事实源 | 转换矩阵与降级链只在 `SKILL.md` | 不产生格式判据，只提供渲染面 |
| 触发 | agent 按技能描述加载 | 用户显式启停 + GUI 嵌入 |

两边**都不是**"文档引擎优先级"的第二份实现：引擎选择（Office365 > WPS > OnlyOffice >
LibreOffice > native）唯一在 `backend/tool/io/document` 的 `Registry.Select`。
本目录不得复制 `SKILL.md` 的转换矩阵，也不得新起一套"能预览哪些格式"的清单——
那属于 `file-preview.js` 的 `previewKindForPath`。

## AGPLv3 义务

见 [`NOTICE.md`](NOTICE.md)。要点：AGPLv3 §13 要求对通过网络使用本程序的用户提供对应源码；
本仓库运行**未修改**的官方镜像，履约方式是给上游仓库 + 所拉取 tag 的源码归档。若将来打补丁、
自定义 Dockerfile 或裁剪组件，必须同时提供修改后的源码。许可证结论须法务确认。

## 依赖方向

```text
人 / 验收脚本
  └── run.ps1 / run.sh ──► compose.yaml ──► onlyoffice/documentserver 容器
                                              └── 命名卷 ds-{data,logs,lib,db,rabbitmq}

demo/index.html ──► http://127.0.0.1:8080/web-apps/apps/api/documents/api.js
                └── iframe ──► Document Server（由容器抓取 DOCUMENT_URL）
```

- 允许：本目录依赖 Docker CLI 与本地 Document Server；文档样例来自宿主机静态服务器。
- 禁止：本目录被任何 Go 包 import（它不是包）；反向依赖 `backend/` / `gui/` / `application/`；
  在 `compose.yaml` 里挂载仓库目录或 Seelex 配置（`.seelex`、`config/*.yaml` 一律不进来）。

## 扩展方式

- **换端口**：只改 `compose.yaml` 的 `ports`（保持 `127.0.0.1:` 前缀）与 `run.*` 的 `BaseUrl`，
  再改 `demo/index.html` 的 `DOC_SERVER`。三处必须一起改，否则 demo 静默白屏。
- **换镜像版本**：设 `ONLYOFFICE_IMAGE_TAG`；升级后重跑内存测量并更新 `NOTICE.md` 引用的 tag。
- **加子命令**：在 `run.ps1` 与 `run.sh` **同时**加，保持同语义；新子命令不得删除卷或改数据。
- **加服务**（例如独立 PostgreSQL）：先在本文补一份数据流与卷清单，再改 compose；
  不要把数据库口令写进 `compose.yaml`，同样走环境变量。

## Review 指南

- `OFFICE_JWT_SECRET` 的实际值**不得**出现在任何提交文件、日志、demo 页或文档示例里；
  示例一律用 `not-a-real-secret` 之类的占位。
- `ports` 必须以 `127.0.0.1:` 开头；见 `0.0.0.0`、`::`、裸 `8080:80` 一律退回。
- `mem_limit` 的调整必须附实测记录（本文记录表），不允许"凭感觉调大"。
- 脚本不得新增 `pull` / `down -v` / `rm` / `prune` 类自动动作；删除只能由人显式执行。
- 本目录不得出现第二份"格式能力矩阵"或"引擎优先级表"。
- `demo/index.html` 不得引用外部 CDN，不得硬编码 token/secret。
- **`run.ps1` 必须保持 UTF-8 with BOM**（本目录唯一带 BOM 的文件）：Windows PowerShell 5.1
  对无 BOM 的 UTF-8 按 ANSI 解码，中文字符串会破坏语法（实测同一文件 7 条 parse error）。
  编辑器或生成脚本一旦去掉 BOM，上面的 parse 检查立刻变红。
- 新增 `docker` 调用必须经 `Invoke-Natively`（作用域内把 `$ErrorActionPreference` 降为
  `Continue`，只按 `$LASTEXITCODE` 判成败）。直接在 `EAP=Stop` 下调原生命令，stderr 会被包成
  `NativeCommandError` 并以终止性异常抛出，绕过所有友好提示。

## 测试与验证

```bash
# 1. compose 解析（不需要 daemon；未设 secret 时应按设计失败）
OFFICE_JWT_SECRET=not-a-real-secret docker compose -f infra/office/compose.yaml config

# 2. run.ps1 语法检查（不执行脚本；$errs 必须先初始化，否则 [ref] 直接报错）
powershell -NoProfile -Command "\$errs = \$null; [void][System.Management.Automation.Language.Parser]::ParseFile((Resolve-Path 'infra/office/run.ps1').Path, [ref]\$null, [ref]\$errs); if (\$errs.Count -gt 0) { 'PARSE ERRORS: ' + \$errs.Count; \$errs | ForEach-Object { 'ERR: ' + \$_.Message } } else { 'NO PARSE ERRORS' }"

# 3. run.sh 语法检查
bash -n infra/office/run.sh

# 4. demo 页无外链自查（应只出现 127.0.0.1 / host.docker.internal）
grep -nE 'src=|href=' infra/office/demo/index.html
```

实跑验收（需用户先拍板启动 Docker 并授权拉镜像）见
[`docs/2026-12-03-office-embed/poc.md`](../../docs/2026-12-03-office-embed/poc.md)。
