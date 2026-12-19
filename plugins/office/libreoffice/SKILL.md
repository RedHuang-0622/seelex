---

name: "libreoffice"
description: "LibreOffice 的打开与无 GUI 转换口径：soffice 起可见窗口（$open）或 --headless --convert-to 批量转换；跨平台兜底套件。"
runtime: external
requires: [soffice]
---

# LibreOffice

## 探测

`soffice` 在 PATH，或 Windows 标准安装路径
`%ProgramFiles%\LibreOffice\program\soffice.exe`（`office.yaml` 已登记）。

## 打开给人看

`$open` 走 `soffice --norestore <file>`（不 headless，正常出可见窗口）：

```bash
python -I "<plugin-root>/office/open/open_office.py" --root "$PWD" --path "报告.odt"
```

## 无 GUI 转换

```bash
soffice --headless --norestore --convert-to pdf --outdir "<项目内目录>" "输入.docx"
```

- 转换前确认没有别的 soffice 实例占用用户配置目录（Windows 上常见冲突）；批量时
  用 `-env:UserInstallation=file:///<项目内临时目录>` 隔离配置；
- 验收判据是**产物存在且类型正确**，不是 exit code；
- 产物与临时目录都落项目 scope，结束后清理临时配置目录。

## 与其它技能的分工

- 装 OnlyOffice 时优先它的 x2t（见 `$onlyoffice`），LibreOffice 是跨平台兜底；
- Seelex 内不渲染 office（没有预览/CRUD）。
