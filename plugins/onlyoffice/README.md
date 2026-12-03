# Plugin onlyoffice

> **状态：已由 [`plugins/office`](../office/README.md) 承接（2026-12-03），本目录仅过渡保留一版。**
>
> - 技能正文（x2t 配方、实测矩阵、docbuilder、DocSpace）已迁到
>   `plugins/office/onlyoffice/SKILL.md`，`$onlyoffice` 调用入口在 office 插件里同名可用；
> - 新能力一律加到 `plugins/office`，**不要**再往本目录加技能或修改转换判断；
> - 删除里程碑：`plugins/office` 通过一轮真实回合验收（`$open` 打开 + `$onlyoffice`
>   转换各一次）且无回退需求后，整目录删除并同步 `plugins/curated.yaml`
>   （删除 entry 与 `onlyoffice` preset）、`plugins/README.md` 与本文件所在的索引。

## 生态位

文档处理垂直面插件：把 ONLYOFFICE 的本地转换/生成 CLI（x2t、Document Builder）与官方
DocSpace MCP 的接法收敛成一个 Skill。主要调用方是需要 office 文档格式转换或程序化生成
文档的回合——agent 按技能描述触发，回合内通过 `$onlyoffice` 显式加载。

与 `hardware`（FreeCAD）同构：外部依赖本机安装，插件只交付知识（Skill 正文）与契约
（工具白名单），不交付二进制。

## 能力结构

- `onlyoffice/SKILL.md`：唯一技能——三档降级链（x2t → Document Builder → DocSpace MCP）、
  x2t 调用配方与实测转换矩阵（2026-11-14）、docbuilder 脚本模板（转换/生成 docx/xlsx）、
  DocSpace MCP 远程与 Docker 接法。
- `plugin.md`：机器契约（schema/name/include 白名单）与策略（降级链、风险、Review）。

## 降级链

```mermaid
flowchart LR
    TASK["office 文档任务"] --> X2T["档1 x2t<br/>桌面版捆绑，零安装<br/>OOXML/ODF/txt/pdf输入"]
    X2T -->|"要 PDF 输出<br/>或程序化生成"| DB["档2 Document Builder<br/>docbuilder.exe 脚本<br/>SaveFile(pdf)"]
    DB -->|"操作 DocSpace 门户"| MCP["档3 DocSpace MCP<br/>mcp.onlyoffice.com/mcp<br/>房间/文件/成员"]
    X2T --> VERIFY["产物验证：文件存在且类型正确"]
    DB --> VERIFY
    MCP --> VERIFY
```

## 数据流

输入是用户给的本地文档路径（或生成需求）→ 按 SKILL.md 判据选档 → bash 起 x2t/docbuilder
外部进程 → 产物落工作目录 → 用 `file`/文件头验收。DocSpace 档不落本地产物，走门户 API。

## 依赖方向

- 允许：bash 调用本机 OnlyOffice 可执行文件；读写项目 scope 内文件。
- 禁止：反向依赖宿主（不 import 任何 Go 包）；skill 正文引用仓库外绝对路径仅限
  OnlyOffice 安装目录（见当前风险）；不声明 `mcp_servers` 直到用户真的有 DocSpace 门户。

## 工具面口径

激活本插件时工具面按 `plugin.md` 的 include 收窄为：`switch_plugin`、`switch_mode`、
`get_time`、`read_file`、`grep_search`、`glob`、`write*`、`edit*`、`bash`（与 `hardware` 同款）。
后续加需要 browser / computer use / 后台作业面的 Skill 时，同步扩这条白名单，否则那些工具
在插件激活态下不可见。

## 当前风险

- SKILL.md 内嵌开发机默认路径，不可移植（跨平台先探测，见「找到 x2t」）。
- 捆绑 x2t 的 PDF 输出实测必失败——自动化流程禁止把 PDF 输出交给 x2t，一律走 Document
  Builder；唯一验收判据是产物文件存在且类型正确，exit code 不可信。
- 实测矩阵只覆盖 2026-11-14 的 DesktopEditors 捆绑版本；OnlyOffice 升级后矩阵可能漂移，
  新转换方向先单文件验证再批量。

## Review

- plugin.md 的 schema/name/include 是否合法；include 是否覆盖 skill 所需工具面。
- 转换产物与临时目录是否都落在项目 scope；`SetTmpFolder` 是否指向工作目录。
- DocSpace 凭据是否只走环境变量/凭据存储，不进 plugin.md / SKILL.md / 日志。
- 是否出现第二份"怎么转换"的判据（词表/矩阵/降级链必须只在这一份 SKILL.md 里）。

## 测试与验证

```text
go test ./backend/engine/plugin/... -count=1      # 插件装载 + curated 目录门禁
go test ./e2e/... -run 'TestPluginsReadme|TestShippedCurated' -count=1   # README 索引与 pending 证据
```

手工验证档 1（Git Bash，路径按本机探测）：

```bash
cd "/c/Program Files/ONLYOFFICE/DesktopEditors/converter"
./x2t.exe 'C:\absolute\in.html' 'C:\absolute\out.docx' && file /c/absolute/out.docx
```
