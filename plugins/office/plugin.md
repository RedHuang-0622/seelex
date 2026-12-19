---
schema_version: 1
name: office
description: Office 文档垂直面：按 office.yaml 探测本机套件（Office365/WPS/OnlyOffice/LibreOffice），用 $open 以可见窗口打开文件；转换配方在 $onlyoffice。Seelex 不内嵌 office 预览/CRUD。
include: [switch_plugin, switch_mode, skill_activate, get_time, read_file, grep_search, glob, "write*", "edit*", bash]
exclude: []
---

# Office

Seelex 对 office 文件只有**两种**动作，都在本插件里：

| 动作 | 技能 | 形态 |
|---|---|---|
| 打开给人看 | `$open` | 本机套件可见窗口（Office365/WPS/OnlyOffice/LibreOffice） |
| 无 GUI 转换 / 程序化生成 | `$onlyoffice`（另有 `$office365` / `$wps` / `$libreoffice` 的套件口径） | x2t / docbuilder / soffice / COM |

**刻意没有的**：Seelex 内的 office 预览、解析、CRUD 工具（2026-12-03 裁决：
`document_read/write/update/convert` 已从 core 删除，GUI 不再内嵌 docx/xlsx/pptx 渲染）。

## 套件选择（唯一判据）

`office.yaml` 的 `priority` 自上而下：`office365 > wps > onlyoffice > libreoffice`，
第一个"已安装 **且有可见窗口接管程序**"的套件胜出。探测只看安装事实
（COM ProgID / 可执行文件 / 命令 / macOS App），不试启动；没有可用套件时
显式失败并给安装/替代指引，**不回退文件关联**。

`open/open_office.py` 读这一份配置，`$open` 技能与 GUI 的「用 Office 打开」按钮
调用同一份脚本——不要在回合里再写一套探测/启动逻辑。

## 工具面

include 白名单原来与 `onlyoffice` 插件同款（2026-12-03 该插件已并入本插件，这行是历史
口径的留存）：`switch_plugin`、`switch_mode`、`get_time`、
`read_file`、`grep_search`、`glob`、`write*`、`edit*`、`bash`。打开与转换都靠 bash
起外部进程；读/写用于准备输入与验收产物；无 browser/computer use 需求。

## 安全口径

- 路径经项目根围栏（脚本 `--root` + Go 侧 `Bridge.OpenWorkspaceFile` 的受控读面）；
  项目外 / 目录 / 非 office 扩展名一律拒绝。
- 不拼 shell 字符串（环境变量/argv 传参）；不联网；不执行文件内宏；不复制文件。
- 不做 office 解析/渲染/写回——那是本插件之外的能力，不应再加回来。
