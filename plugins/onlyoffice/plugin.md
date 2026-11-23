---
schema_version: 1
name: onlyoffice
description: OnlyOffice 文档引擎：x2t 无 GUI 格式转换 + Document Builder 程序化生成与 PDF 导出（外部依赖 OnlyOffice 本机安装）
include: [switch_plugin, switch_mode, get_time, read_file, grep_search, glob, "write*", "edit*", bash]
exclude: []
---

# OnlyOffice

文档处理垂直面 plugin：office 文档无 GUI 转换与程序化生成。核心知识全部收敛在唯一 Skill
`onlyoffice`（`$onlyoffice`）里——三档降级链、x2t 调用配方、实测转换矩阵、docbuilder 脚本模板、
DocSpace MCP 接法；本文件只钉契约与策略，不复制 Skill 正文（单一事实源）。

## 降级链

```
档1 x2t（桌面版捆绑，零安装；PDF 输出除外）
  ↓ 需要 PDF 输出 / 从数据生成文档
档2 Document Builder（免费，需安装）
  ↓ 操作的是 DocSpace 门户而非本地文件
档3 DocSpace MCP（官方 onlyoffice/docspace-mcp，需 portal + API key）
```

判据、调用配方与本机实测矩阵的事实源是 `onlyoffice/SKILL.md`。

## 工具面口径

include 与 `hardware` 同款白名单：`switch_plugin`、`switch_mode`、`get_time`、`read_file`、
`grep_search`、`glob`、`write*`、`edit*`、`bash`。转换靠 bash 起外部进程，read/write 落产物，
无 browser/computer use 需求。若后续把 DocSpace MCP 正式声明进 `mcp_servers`（stdio），
MCP 工具随声明自动进入工具面，无需改这份白名单。

## 当前风险

- `onlyoffice/SKILL.md` 内嵌开发机默认路径（`C:\Program Files\ONLYOFFICE\...`），不可移植；
  跨平台先按技能内「找到 x2t」一节探测，探测失败转 Document Builder。
- 捆绑 x2t 的 **PDF 输出实测必失败**（DoctRenderer `error code=open`，exit=80）；任何自动化流程
  都不许把 PDF 输出交给 x2t，一律走 Document Builder。验收判据是产物文件存在且类型正确，
  exit code 不可信。

## Review

- plugin.md 的 include 是否覆盖 skill 所需工具面（bash / read_file / write* / edit*）。
- 转换产物是否落在项目 scope；`SetTmpFolder` / 临时目录是否在工作目录内清理。
- DocSpace 凭据只走环境变量或凭据存储，不进 plugin.md、不进 SKILL.md 正文、不进日志。
- 往本插件加新 Skill（如 Document Server HTTP API、宏模板库）时，先确认与 `$onlyoffice`
  的降级链判据不冲突，避免出现第二份"怎么转换"的判据。
