---

name: "wps"
description: "WPS Office（Windows）的 COM 自动化与打开口径：KWPS.Application / KET.Application / KWPP.Application；打开给人看走 $open，PPT 数据驱动生成可参考上游 pywin32 CLI。"
runtime: external
requires: [powershell]
---

# WPS Office（COM）

## 探测

| 文件种类 | ProgID |
|---|---|
| word | `KWPS.Application` |
| excel | `KET.Application` |
| slides | `KWPP.Application` |

`office.yaml` 按文件种类查 `HKEY_CLASSES_ROOT` 下是否存在对应 ProgID。

## 打开给人看

用 `$open`（与 Office365 同一条脚本/同一条安全口径）：

```bash
python -I "<plugin-root>/office/open/open_office.py" --root "$PWD" --path "预算.xlsx"
```

## 程序化生成 / 批量处理

WPS 的 COM 面与 Microsoft Office 大体同名（`Documents` / `Workbooks` / `Presentations`）。
需要 47 条现成 CLI 命令（尤其 JSON 数据驱动 PPT 生成）时，用上游 pywin32 项目
`pip install cli-anything-wps`；本插件**不复制**它的正文与命令表。前置：Windows +
WPS 12.0+ + Python 3.10+ + `pywin32`。

纪律同 Office365：路径不进 shell 字符串、处理完 Quit/释放、产物落项目 scope。

## 与其它技能的分工

- 打开看 → `$open`；
- 转换（不依赖 WPS）→ `$onlyoffice`；
- Seelex 内不渲染 office（没有预览/CRUD）。
