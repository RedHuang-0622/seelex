---

name: "open"
description: "用本机 Office 套件以**可见窗口**打开项目内的 docx / xlsx / pptx（及 odt/ods/odp/rtf/doc/xls/ppt）给用户看。用户说「打开这个文件」「让我看看这份表格/文档/幻灯片」时用；不做解析、不做转换、不在 Seelex 内渲染。套件按 plugins/office/office.yaml 的优先级选择（Office365 > WPS > OnlyOffice > LibreOffice）。"
runtime: cli
entry: open_office.py
requires: [python3]
---

# $open —— 用本机套件打开文件给用户看

## 判据

| 用户想做 | 用什么 |
|---|---|
| 看一眼 / 打开 / 预览某个 office 文件 | **本技能**（可见窗口） |
| 读文件内容做分析（不进 Office 界面） | `read_file`；必要时对应的处理技能 |
| 格式转换（docx→pdf 等） | `$onlyoffice`（x2t / docbuilder，无 GUI） |
| 在 Seelex 界面里看内容 | **没有这个能力**：Seelex 不内嵌 office 预览/编辑 |

## 唯一入口

脚本与 office.yaml 同在插件内：`office/open/open_office.py` + `office/office.yaml`。
GUI 的「用 Office 打开」按钮调的是**同一份脚本**（`Bridge.OpenWorkspaceFile`），
不要在回合里另写一套探测/启动逻辑。

```bash
# 解析插件根（与 Seelex 责任链同序；SEELEX_PLUGINS 已导出时直接用）
PLUGINS="${SEELEX_PLUGINS:-}"
if [ -z "$PLUGINS" ]; then
  for candidate in "$(dirname "$(command -v seelex-gui 2>/dev/null || command -v seelex 2>/dev/null || printf .)")/plugins" ./plugins; do
    if [ -f "$candidate/office/open/open_office.py" ]; then PLUGINS="$candidate"; break; fi
  done
fi

# 先看本机有哪些套件（不打开文件）
python -I "$PLUGINS/office/open/open_office.py" --list --json --kind word

# 打开（--root 是项目根；--path 是项目内相对路径）
python -I "$PLUGINS/office/open/open_office.py" --root "$PWD" --path "docs/报告.docx"
```

成功时 stdout 一行：`已用 <套件名> 打开：<文件名>（外部窗口；程序：<exe 路径>；套件口径见 $<skill>）`。
`程序：…` 是本次探测到并实际启动的套件路径（COM 型为服务器 exe）；`$<skill>` 是
office.yaml 为胜出套件登记的技能——需要程序化生成/转换细节时再读它。

## 参数与退出码

| 参数 | 含义 |
|---|---|
| `--root` | 项目根（路径围栏；必填） |
| `--path` | 项目内相对路径或项目内绝对路径（必填） |
| `--config` | office.yaml 路径（默认脚本上级目录的 office.yaml） |
| `--list [--json] [--kind word\|excel\|slides]` | 只探测套件可用性 |
| `--dry-run` | 校验路径并选套件，但不启动套件 |
| `--hidden` | **自检用**：不可见实例打开后立即关闭（仅 Windows COM 的 word/excel；PowerPoint 无不可见实例） |

| 退出码 | 含义 | 处理 |
|---|---|---|
| 0 | 成功 | 告诉用户在哪看 |
| 2 | office.yaml 配置错误 | 报告，不改配置 |
| 3 | 没有可用套件 | 按 office.yaml 优先级给安装/替代指引 |
| 4 | 路径被拒绝（项目外 / 目录 / 非 office 扩展名 / 不存在） | 报告，**不要**换路径绕过 |
| 5 | 套件启动失败 | 报告 stderr；可建议 `--list` 复查 |

## 安全边界（脚本已实现，不要绕开）

- 只接受项目根内的**常规文件**；`..` 逃逸、项目外路径、目录、符号链接越界一律拒绝。
- 只接受 `office.yaml` 的 `extensions`（不是任意程序启动器）。
- 不拼 shell 字符串：Windows 用 PowerShell + 环境变量传路径/ProgID；Linux/macOS 用 argv。
- 不执行文件内宏：Word/Excel 打开前 `AutomationSecurity=3`；Excel `UpdateLinks=0` 不刷新外部链接。
- 不复制文件、不联网、不写回。要改内容请用 `write_file` / `$onlyoffice`，不要指望打开的窗口替 agent 落盘。

## 失败文案

- `没有可用的 office 套件（按 office.yaml 优先级：...）` → 告诉用户装其中之一
  （Microsoft Office / WPS / ONLYOFFICE Desktop Editors / LibreOffice），或先用
  `$onlyoffice` 做转换再处理。
- `套件已尝试启动，但 25s 内没有出现窗口（...）` → 应用本体都起不来。已实测的一种
  根因是**缺少运行库 DLL**（如 ONLYOFFICE 的 `icuuc74.dll`：它只在 `converter\` 下，
  脚本已通过 `path_dirs` 把该目录前置进 PATH）。若仍失败：让用户从开始菜单手动打开；
  还不行就重装/修复该套件（或重置其用户配置）。
- `套件没有打开目标文件（... 窗口标题里没有出现 <文件名>）` → **不要报成功**。这是
  实测过的静默失败：exe 在、Popen 有 PID，但单实例卡死 / 安装损坏 / 用户配置异常，
  目标文档根本没出现。让用户先从开始菜单手动打开该套件确认；必要时重置其用户配置后
  重试。脚本已内置"窗口标题轮询（≤12s）且必须包含目标文件名"，就是为了把这情形判死
  （只看到别的文档窗口不算成功）。
- `未找到 Python 3`（宿主侧）→ 装 Python 3 并加进 PATH，或设 `SEELEX_PYTHON` 指向解释器。
- `不是 office 文件` → 确认扩展名；CSV/TXT 不是本技能的范围。
