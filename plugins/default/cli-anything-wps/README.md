# cli-anything-wps（下载件，非本地编写）

本目录的 `SKILL.md` 是**上游原文逐字副本**，本文件只是本地出处记录与前置条件说明。
`SKILL.md` 请保持逐字不改，便于用 sha256 与上游对齐；本地要补充的东西写在这里。

## 出处

| 项 | 值 |
|---|---|
| 上游仓库 | https://github.com/yb2460/cli-anything-wps （分支 `master`） |
| 上游路径 | `cli_anything/wps/skills/SKILL.md` |
| 取件时间 | 本轮会话（见 git 提交时间下同） |
| sha256（本目录 SKILL.md） | `A63054F7A66DEE88E78F465575536765328EA3ED76A6E2037562C7B1827646C8` |
| 字节数 | 4396（LF 行尾，未转换） |
| 许可证 | MIT，Copyright (c) 2026 cli-anything-wps contributors（上游 `LICENSE`） |
| 交叉核验 | `yb2460/harness-anything@e1924f84` 的 `cli_anything/wps/skills/SKILL.md` 与之**逐字一致**（仅 CRLF/LF 差异），两者互为佐证 |

发布登记（上游 `registry_entry.json`）：`pip_package: cli-anything-wps`，
`install_cmd: pip install cli-anything-wps`，`category: office`，
`requires: Python >= 3.10, Windows, WPS Office, pywin32 >= 305`。

## 它解决什么

把 WPS 办公套件的 COM 自动化封装成 47 个 CLI 命令，让 agent 不打开界面就能建文档、
写内容、设格式、导出。日常主力用法是 **JSON 数据驱动 PPT 自动生成**：
提模板背景 → 搜数据 → matplotlib 出图 → 写 `data.json`（12–15 页 elements 编排）→
WPS COM 逐页构建 → 出 PPTX + PDF。正文里有元素类型路由、页序、版式硬约束
（标题≤4 字、标题与内容间距 ≥24pt、960×540 不出画布）、5 维质量审查阈值。

## 运行前置（未满足时正文里的命令会失败）

1. Windows（COM 自动化，其他平台无此接口）
2. WPS Office 12.0+ 已安装（COM 接口：`KWPS.Application` / `KET.Application` / `KWPP.Application`）
3. Python ≥ 3.10，`pip install pywin32`（≥305）
4. 装 CLI 本体：`pip install cli-anything-wps`

## 未随本 skill 分发的内容（有意）

上游仓库还有 `WPS/`（16 个实战案例 + `template_bg.png` 模板图，约 14.2 MB）与
`cli_anything/` 源码。它们不进插件目录：模板图是二进制资产，源码走 pip 分发。
需要案例或模板时从上游取，不要在插件里另存一份。

## 更新方式

重新下载上游 `master` 的该文件，比对 sha256；变了就整份替换，并在上表更新哈希与时间。
