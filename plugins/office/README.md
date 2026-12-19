# Plugin office

## 生态位

office 文档垂直面插件（2026-12-03 起承接原 `onlyoffice` 插件）。它只回答两件事：

1. **给人看**：用本机 office 套件以可见窗口打开文件（`$open`，`open/open_office.py`）；
2. **无 GUI 处理**：格式转换与程序化生成（`$onlyoffice` 的 x2t/docbuilder 配方）。

主要调用方：需要打开/转换 office 文件的回合（agent 按技能描述加载），以及 GUI 右侧
文件详情的「用 Office 打开」动作（经 `Bridge.OpenWorkspaceFile` 调**同一份**脚本）。

**刻意不做**：Seelex 界面内的 office 预览、解析、CRUD。原 core 的
`document_read/write/update/convert` 工具族与 GUI 的 docx/xlsx/pptx 内嵌渲染
已于 2026-12-03 删除；本插件不把它们以任何形式加回来。

## 过渡插件已删除（2026-12-03）

原 `plugins/onlyoffice/` 是"已由本插件承接、仅过渡保留一版"的目录。它的删除里程碑（真实回合验收 + 清理 `curated.yaml` / `plugins/README.md` / 本索引）这次一起走完：

- 目录已删除（历史仍可 `git log -- plugins/onlyoffice` 回溯）；
- `plugins/curated.yaml` 的 `onlyoffice` entry 与 `onlyoffice` preset 已删除；
- `plugins/README.md` 索引行已删除；
- 知识面一行没丢：x2t 配方、实测转换矩阵、docbuilder 模板、DocSpace MCP 接法都在
  `onlyoffice/SKILL.md`，`$onlyoffice` 这个名字也仍然可用——它现在是 office 的一个
  策略，不再是一个插件。

驱动这条裁决的是使用者的口径（2026-12-03）：**OnlyOffice 是 office 套件里的一档策略，
不该与 office 平级占一个插件位**。

## 职责与非职责

- 做：套件探测（COM ProgID / 可执行文件 / 命令 / macOS App）、可见窗口打开、
  项目路径围栏、office.yaml 的唯一判据。
- 不做：office 解析/渲染/写回；headless 转换 API（归 `onlyoffice` 技能的 x2t 配方）；
  文件关联兜底（没套件就显式失败）。

## 目录结构

| 文件 | 作用 |
|---|---|
| `plugin.md` | 机器契约：schema/name/description/include 白名单与策略 |
| `office.yaml` | **唯一**套件判据：`priority`、`extensions`、`kinds`、`suites`（探测 + 打开方式） |
| `open/SKILL.md` | `$open`：打开口径、参数、退出码、安全边界 |
| `open/open_office.py` | 打开脚本（agent 与 GUI 共用）：路径围栏 → 选套件 → 可见窗口 |
| `onlyoffice/SKILL.md` | 迁移自原 onlyoffice 插件的同名 Skill（该插件已于 2026-12-03 删除）：x2t 配方、实测矩阵、docbuilder、DocSpace |
| `office365/`、`wps/`、`libreoffice/` | 各套件的 COM / CLI 口径与分工 |

## 核心实现

- `office.yaml` 的 `priority` 是套件选择的**唯一**判据；`open_office.py` 内置一个极小
  YAML 子集解析器（不引入 PyYAML），因此该文件只允许缩进映射、`- ` 列表、内联列表、
  标量/引号字符串与注释。Go 侧 `backend/engine/plugin/office_plugin_test.go` 用完整
  YAML 解析器核同一份文件，两边漂移会红。
- 打开方式按平台/套件：Windows COM（`Visible=true`，Word/Excel
  `AutomationSecurity=3` 禁宏，Excel `UpdateLinks=0`）、Windows 可执行文件
  （OnlyOffice 用 `editors.exe`，不是启动器 `DesktopEditors.exe`；LibreOffice 用
  `soffice.exe`）、Linux `soffice --norestore` 等 argv、macOS `open -a`。
- COM 可用性判据落在**服务器 exe 真实存在**（ProgID → CLSID → `LocalServer32`，
  查 64/32 位视图）：只看 `HKCR\<ProgID>` 会把卸载残留误判成可用（实测踩过
  `REGDB_E_CLASSNOTREG`）。
- 打开前先做 `if not exist`（`ensure_running: true`，所有 exe 型套件）：没有实例时
  **先拉起应用本体、等它出窗口，再投文件**——实测无实例时 `editors.exe <file>`
  会秒退、什么都不显示；应用本体 25s 内都起不来就报"安装/用户配置异常/缺 DLL"。
  COM 套件（Office365/WPS）的"启动"由 COM 实例化本身完成。
- **套件 DLL 目录**（`path_dirs`）：实测 ONLYOFFICE 的 `editors.exe` 报
  `找不到 icuuc74.dll`，而该 DLL 随安装包在 `converter\` 下；脚本把配置目录前置进
  子进程 PATH 后应用才能加载（不改 Program Files、可回退）。长期仍建议重装/修复
  ONLYOFFICE，让根目录恢复自带的 ICU DLL。
- **程序路径记录**：探测结果里的 `program`（argv 型为 exe 绝对路径，COM 型为
  `LocalServer32` 的服务器 exe）会出现在 `--list --json`、打开回执 JSON 与文案的
  `程序：…`；套件升级/卸载后重探，不缓存旧路径。
- argv 打开后按配置轮询**主窗口标题**（`verify_window: true`，≤12s），判据是
  **标题里出现目标文件名**（不是"随便有个窗口"）：exe 存在 / 进程有 PID ≠ 真的
  打开了目标；机器上已有别的文档窗口时，"任意窗口"会把失败报成成功。单实例卡死或
  用户配置损坏时会静默退出，脚本必须显式失败。
- 路径围栏与 Go 侧 `ProjectScope` 同语义：真实路径必须在项目根内（含
  symlink/junction 判据），拒绝目录、项目外、非 office 扩展名。

## 数据流

```mermaid
flowchart LR
    U["用户：打开这个 docx"] --> S["$open 技能"]
    S --> P["open_office.py<br/>--root 项目根 --path 相对路径"]
    G["GUI「用 Office 打开」"] --> B["Bridge.OpenWorkspaceFile"]
    B --> P
    P --> Y["office.yaml<br/>priority / extensions / suites"]
    P --> D["本机套件探测"]
    D --> W["可见窗口（外部进程）"]
```

GUI 侧先经既有受控读面（`WorkspaceActions.FileContent`，limit=1）确认路径可读且
不是敏感/忽略/目录，再把**项目根 + 相对路径**交给脚本；脚本自己再做一次围栏
（agent 直接调用时没有 Go 侧那道门）。

## 依赖方向

- 允许：bash 调本机套件与 Python 3；读写项目 scope 内文件；`office.yaml` 读配置。
- 禁止：反向依赖宿主（不 import 任何 Go 包）；skill 正文不得写开发机绝对路径；
  不声明 `mcp_servers`。

## 并发、存储、安全

- 打开动作是"起一个外部进程"：幂等性由用户/套件决定，脚本不等待窗口关闭。
- 不写文件、不联网、不缓存；无锁、无共享状态。
- COM 打开前禁用宏；Excel 不刷新外部链接；路径不进 shell 字符串。
- 无套件时 exit 3、路径被拒 exit 4、启动失败 exit 5；文案直接给用户看。

## 扩展方式

- **加套件**：在 `office.yaml` 的 `suites` 加一条（探测 + 打开方式），并把名字放进
  `priority`；需要时补一个同名技能目录。不要在脚本里加 `if suite == ...` 分支。
  exe 型套件按需加 `path_dirs`（自带 DLL 的子目录）、`ensure_running`、`watch`
  （多进程套件的进程名列表）、`verify_window`。
- **加可打开扩展名**：改 `extensions` 与 `kinds`（两处必须同时改，脚本会校验种类）。
- **改优先级**：只改 `priority` 顺序。

## Review 指南

- 是否出现第二份"套件优先级 / 能打开哪些格式"的判据（词表/矩阵只许在 office.yaml）。
- GUI 动作与 `$open` 是否仍走同一份脚本（不要新增第二条打开实现）。
- 路径是否只在项目根内；是否把绝对路径拼进 shell 字符串；是否执行了宏。
- 是否悄悄把 office 预览/解析/写回加回 core 或 GUI。

## 测试与验证

```text
go test ./backend/engine/plugin/... -run 'Office' -count=1     # 插件装载 + office.yaml 解析
python -I plugins/office/open/open_office.py --list --json --kind word
python -I plugins/office/open/open_office.py --root <项目根> --path <文件> --dry-run
python -I plugins/office/open/open_office.py --root <项目根> --path <文件> --hidden   # Windows COM 自检
node --test gui/frontend/dist/file-preview.test.mjs
```

手工验收：切到 `office` 插件 → 用 `$open` 打开真实 xlsx/docx，套件可见窗口出现；
GUI 文件详情对 docx/xlsx/pptx 只显示「用 Office 打开」，Seelex 内不出现 office 内容。
