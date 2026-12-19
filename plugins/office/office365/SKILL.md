---

name: "office365"
description: "Microsoft Office（Office 365 / 2016+）桌面套件的 COM 自动化与打开口径：Word.Application / Excel.Application / PowerPoint.Application；打开给人看走 $open，程序化生成/转换走 COM 宏调用。"
runtime: external
requires: [powershell]
---

# Microsoft Office（COM）

## 探测

`office.yaml` 判据：注册表 `HKEY_CLASSES_ROOT` 下存在对应 ProgID 即视为已安装：

| 文件种类 | ProgID |
|---|---|
| word | `Word.Application` |
| excel | `Excel.Application` |
| slides | `PowerPoint.Application` |

只装 Excel 不装 Word 时，docx 不算"office365 可用"——按文件种类分别判定。

## 打开给人看

用 `$open`：脚本经 PowerShell COM 打开，`Visible=true`，Word/Excel 打开前
`AutomationSecurity=3`（强制禁用宏），Excel `UpdateLinks=0`（不刷新外部链接）。
不要自己在回合里 `New-Object -ComObject` 重写一份。

```bash
python -I "<plugin-root>/office/open/open_office.py" --root "$PWD" --path "报告.docx"
```

## 程序化生成 / 批量处理

COM 自动化脚本（PowerShell 或 pywin32）适用；关键纪律：

- 路径只走环境变量/参数，不拼进 `-Command` 字符串；
- 处理完显式 `$app.Quit()` 并释放 COM 对象，否则残留 WINWORD.EXE/EXCEL.EXE；
- 不打开不可信文件（宏/外部链接）；必须打开时先 `AutomationSecurity=3`；
- 产物落项目 scope，临时文件在项目内清理。

## 与其它技能的分工

- 转换/生成走本技能或 `$onlyoffice`（后者不依赖 Office 安装）；
- **不要**把 Office 内容渲染进 Seelex：core 没有 office 预览/CRUD。
