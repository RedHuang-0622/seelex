#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""open_office.py —— 把项目内的 office 文件交给本机套件，以**可见窗口**打开。

这是 "打开指定文件给用户预览" 的唯一实现：
  - agent 的 `$open` 技能经 bash 调用它；
  - GUI 右侧文件详情的「用 Office 打开」经 Bridge.OpenWorkspaceFile 调用同一份脚本
    （见 gui/bridge_office.go）。两边不各写一套套件探测/启动逻辑。

边界（刻意不做的事）：
  - 不做任何 office 解析/渲染/写回（Seelex 不内嵌 office 预览 / CRUD）；
  - 不做 headless 转换（转换配方在 ../onlyoffice/SKILL.md，走 x2t/docbuilder）；
  - 不需要 pywin32：Windows 上经 PowerShell 的 COM 打开，路径/ProgID 走环境变量，
    不做字符串拼接；Linux/macOS 走 argv 与 `open -a`，同样不经 shell；
  - 不复制文件、不联网、不执行文件内宏：Word/Excel 打开前显式
    `AutomationSecurity=3`（强制禁用宏）；Excel 以 UpdateLinks=0 打开（不刷新外部链接）。

用法：
    open_office.py --root <项目根> --path <项目内相对/绝对路径>
    open_office.py --list [--json]        # 只探测本机可用套件，不打开文件

退出码：0 成功；2 配置错误；3 没有可用套件；4 路径被拒绝；5 启动失败。
"""

from __future__ import annotations

import argparse
import json
import os
import platform
import shutil
import subprocess
import sys
import time

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
DEFAULT_CONFIG = os.path.normpath(os.path.join(SCRIPT_DIR, "..", "office.yaml"))

EXIT_CONFIG = 2
EXIT_NO_SUITE = 3
EXIT_BAD_PATH = 4
EXIT_LAUNCH = 5


class OfficeError(Exception):
    """带退出码的可预期失败（文案直接给用户看）。"""

    def __init__(self, message: str, code: int):
        super().__init__(message)
        self.code = code


# ── 极小 YAML 子集解析器 ─────────────────────────────────────
#
# office.yaml 是本仓库自有文件，刻意限制在：缩进映射、`- ` 列表、`[a, b]` 内联
# 列表、标量/引号字符串、`#` 注释。不引入 PyYAML（发行包不该多一个第三方依赖）。
# 若将来 office.yaml 用到子集外的语法，解析器必须一起扩展；Go 侧的
# backend/engine/plugin/office_plugin_test.go 用完整 YAML 解析器兜底核同一份文件。


def _strip_comment(line: str) -> str:
    quote = ""
    out = []
    for index, ch in enumerate(line):
        if quote:
            out.append(ch)
            if ch == quote:
                quote = ""
            continue
        if ch in ('"', "'"):
            quote = ch
            out.append(ch)
            continue
        if ch == "#" and (index == 0 or line[index - 1].isspace()):
            break
        out.append(ch)
    return "".join(out).rstrip()


def _split_inline(inner: str) -> list[str]:
    parts, current, quote = [], [], ""
    for ch in inner:
        if quote:
            current.append(ch)
            if ch == quote:
                quote = ""
            continue
        if ch in ('"', "'"):
            quote = ch
            current.append(ch)
            continue
        if ch == ",":
            parts.append("".join(current).strip())
            current = []
            continue
        current.append(ch)
    if "".join(current).strip():
        parts.append("".join(current).strip())
    return parts


def _parse_scalar(raw: str):
    value = raw.strip()
    if not value:
        return ""
    if value.startswith("[") and value.endswith("]"):
        inner = value[1:-1].strip()
        return [] if not inner else [_parse_scalar(part) for part in _split_inline(inner)]
    if len(value) >= 2 and value[0] == value[-1] and value[0] in ('"', "'"):
        # 刻意不做反斜杠反转义：Windows 路径请用单引号字面量写。
        return value[1:-1]
    return value


def _parse_block(lines: list[tuple[int, str]], index: int, indent: int):
    if index < len(lines) and lines[index][1].startswith("- "):
        items = []
        while index < len(lines) and lines[index][0] == indent and lines[index][1].startswith("- "):
            item = lines[index][1][2:].strip()
            if not item:
                raise OfficeError("office.yaml: 空列表项不受支持", EXIT_CONFIG)
            items.append(_parse_scalar(item))
            index += 1
        return items, index

    result = {}
    while index < len(lines) and lines[index][0] == indent:
        key, sep, rest = lines[index][1].partition(":")
        if not sep:
            raise OfficeError("office.yaml: 缺少 ':' 的行：" + lines[index][1], EXIT_CONFIG)
        key = key.strip()
        rest = rest.strip()
        index += 1
        if rest:
            result[key] = _parse_scalar(rest)
            continue
        if index < len(lines) and lines[index][0] > indent:
            result[key], index = _parse_block(lines, index, lines[index][0])
        else:
            result[key] = None
    return result, index


def parse_config(text: str) -> dict:
    lines = []
    for raw in text.splitlines():
        line = _strip_comment(raw.expandtabs(2))
        if not line.strip():
            continue
        indent = len(line) - len(line.lstrip(" "))
        lines.append((indent, line.strip()))
    if not lines:
        raise OfficeError("office.yaml 为空", EXIT_CONFIG)
    value, index = _parse_block(lines, 0, lines[0][0])
    if index != len(lines):
        raise OfficeError("office.yaml: 缩进不一致（解析在第 %d 行停止）" % (index + 1), EXIT_CONFIG)
    return value


def load_config(path: str) -> dict:
    try:
        with open(path, "r", encoding="utf-8") as handle:
            text = handle.read()
    except OSError as error:
        raise OfficeError("读不到 office.yaml：%s" % error, EXIT_CONFIG)
    config = parse_config(text)
    if not isinstance(config, dict):
        raise OfficeError("office.yaml 顶层必须是映射", EXIT_CONFIG)
    return config


def validate_config(config: dict) -> None:
    priority = config.get("priority")
    suites = config.get("suites")
    kinds = config.get("kinds")
    extensions = config.get("extensions")
    if not isinstance(priority, list) or not priority:
        raise OfficeError("office.yaml: priority 必须是非空列表", EXIT_CONFIG)
    if not isinstance(suites, dict) or not suites:
        raise OfficeError("office.yaml: suites 必须是非空映射", EXIT_CONFIG)
    if not isinstance(kinds, dict) or not kinds:
        raise OfficeError("office.yaml: kinds 必须是非空映射", EXIT_CONFIG)
    if not isinstance(extensions, list) or not extensions:
        raise OfficeError("office.yaml: extensions 必须是非空列表", EXIT_CONFIG)
    for name in priority:
        if name not in suites:
            raise OfficeError("office.yaml: priority 引用了未定义的套件 %r" % name, EXIT_CONFIG)
    for name, suite in suites.items():
        if not isinstance(suite, dict):
            raise OfficeError("office.yaml: 套件 %r 必须是映射" % name, EXIT_CONFIG)
        if not suite.get("skill"):
            raise OfficeError("office.yaml: 套件 %r 缺 skill 字段" % name, EXIT_CONFIG)


# ── 路径与套件探测 ───────────────────────────────────────────


def resolve_target(root: str, path: str) -> str:
    """把项目内路径解析成真实绝对路径；逃逸/目录/不存在一律拒绝。

    与 Go 侧 ProjectScope 同语义：真实路径必须落在项目根内，符号链接/junction
    指向根外也算逃逸（realpath 解引用后再比 commonpath）。
    """
    if not root:
        raise OfficeError("缺少 --root（项目根）", EXIT_BAD_PATH)
    root_real = os.path.realpath(os.path.abspath(root))
    if not os.path.isdir(root_real):
        raise OfficeError("项目根不是目录：%s" % root, EXIT_BAD_PATH)
    target = path if os.path.isabs(path) else os.path.join(root_real, path)
    target_real = os.path.realpath(target)
    try:
        inside = os.path.commonpath([os.path.normcase(root_real), os.path.normcase(target_real)])
    except ValueError:
        inside = ""
    if inside != os.path.normcase(root_real):
        raise OfficeError("拒绝打开项目外路径：%s" % path, EXIT_BAD_PATH)
    if target_real == root_real:
        raise OfficeError("拒绝打开目录：%s" % path, EXIT_BAD_PATH)
    if not os.path.isfile(target_real):
        raise OfficeError("不是常规文件（目录/不存在）：%s" % path, EXIT_BAD_PATH)
    return target_real


def kind_for(target: str, config: dict) -> str:
    ext = os.path.splitext(target)[1].lower()
    allowed = {str(item).lower() for item in config.get("extensions") or []}
    if ext not in allowed:
        raise OfficeError("不是 office 文件（扩展名 %s 不在 office.yaml 的 extensions 内）" % (ext or "无"), EXIT_BAD_PATH)
    for kind, extensions in (config.get("kinds") or {}).items():
        if ext in {str(item).lower() for item in (extensions or [])}:
            return kind
    raise OfficeError("office.yaml 的 kinds 没有登记扩展名 %s" % ext, EXIT_CONFIG)


def _expand(path: str) -> str:
    return os.path.expanduser(os.path.expandvars(str(path)))


def _server_exe(command: str) -> str:
    """从 LocalServer32 命令串里取出可执行文件路径（可能带引号/参数）。"""
    text = str(command).strip()
    if text.startswith('"'):
        end = text.find('"', 1)
        return text[1:end] if end > 0 else ""
    lower = text.lower()
    index = lower.find(".exe")
    return text[: index + 4] if index >= 0 else text


def _windows_com_server(prog_id: str) -> str:
    """COM 套件**真的可用**时返回服务器 exe 路径（否则空串）。

    只看 `HKCR\\<ProgID>` 存在是不够的（实测踩过）：Office 卸载/修复后常留下
    ProgID 与 CLSID 壳，但 `LocalServer32` 已消失，`New-Object -ComObject` 会抛
    REGDB_E_CLASSNOTREG（80040154）。所以探测必须落到"服务器 exe 真实存在"。

    同时查 64/32 位视图与 HKLM\\Software\\Classes（Office 32 位装在 WOW6432Node）。
    """
    try:
        import winreg  # noqa: PLC0415 —— 只有 Windows 分支需要
    except ImportError:
        return ""
    try:
        with winreg.OpenKey(winreg.HKEY_CLASSES_ROOT, prog_id + r"\CLSID") as key:
            raw, _ = winreg.QueryValueEx(key, "")
    except OSError:
        return ""
    clsid = str(raw).strip().strip("{}")
    if not clsid:
        return ""
    try:
        key64 = winreg.KEY_READ | winreg.KEY_WOW64_64KEY
    except AttributeError:
        key64 = winreg.KEY_READ
    try:
        key32 = winreg.KEY_READ | winreg.KEY_WOW64_32KEY
    except AttributeError:
        key32 = winreg.KEY_READ
    candidates = [
        (winreg.HKEY_CLASSES_ROOT, r"CLSID\{%s}\LocalServer32" % clsid, key64),
        (winreg.HKEY_CLASSES_ROOT, r"CLSID\{%s}\LocalServer32" % clsid, key32),
        (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Classes\CLSID\{%s}\LocalServer32" % clsid, key64),
        (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Classes\WOW6432Node\CLSID\{%s}\LocalServer32" % clsid, key32),
    ]
    for root, subkey, access in candidates:
        try:
            with winreg.OpenKey(root, subkey, 0, access) as key:
                server, _ = winreg.QueryValueEx(key, "")
        except OSError:
            continue
        exe = _server_exe(server)
        if exe and os.path.isfile(_expand(exe)):
            return exe
    return ""


def _first_existing(paths: list) -> str:
    for item in paths or []:
        candidate = _expand(item)
        if os.path.isfile(candidate):
            return candidate
    return ""


def _mac_app_exists(app: str) -> bool:
    return os.path.isdir("/Applications/%s.app" % app) or os.path.isdir(
        os.path.expanduser("~/Applications/%s.app" % app)
    )


def detect_opener(suite: dict, kind: str) -> dict | None:
    """返回该套件打开这种文件的可执行方式；未安装/无可见接管程序 → None。"""
    system = platform.system()
    if system == "Windows":
        windows = suite.get("windows") or {}
        program_ids = windows.get("com") or {}
        prog_id = program_ids.get(kind)
        if prog_id:
            server = _windows_com_server(str(prog_id))
            if server:
                # COM 实例化本身就是"先启动套件、再投文件"；program 记录服务器 exe。
                return {"mode": "com", "prog_id": str(prog_id), "kind": kind, "program": server}
        exe = _first_existing(windows.get("exe") or [])
        if exe:
            exe_dir = os.path.dirname(exe)
            path_dirs = [
                os.path.normpath(os.path.join(exe_dir, _expand(str(item))))
                for item in (windows.get("path_dirs") or [])
            ]
            watch = [str(item) for item in (windows.get("watch") or [])] or [os.path.basename(exe)]
            return {
                "mode": "argv",
                "argv": [exe],
                "program": exe,
                # 套件自带的 DLL 不一定在 exe 根目录（实测 ONLYOFFICE 的 icuuc74.dll
                # 只在 converter/ 下）；把配置目录前置进子进程 PATH 才能加载。
                "path_dirs": path_dirs,
                # 有些套件不能在"应用没起来"时直接带文件启动；先 if not exist
                # 拉起应用本体、等它出窗口，再投文件。
                "ensure_running": bool(windows.get("ensure_running")),
                "watch": watch,
                "verify_window": bool(windows.get("verify_window")),
            }
        return None
    if system == "Darwin":
        apps = (suite.get("mac") or {}).get("apps") or {}
        app = apps.get(kind)
        if app and _mac_app_exists(str(app)):
            return {"mode": "mac_app", "app": str(app), "program": app}
        return None
    commands = (suite.get("linux") or {}).get("commands") or {}
    command = commands.get(kind)
    if command and shutil.which(str(command)):
        return {"mode": "argv", "argv": [str(command)], "program": shutil.which(str(command))}
    return None


def select_suite(config: dict, kind: str) -> tuple[str, dict, dict]:
    for name in config.get("priority") or []:
        suite = (config.get("suites") or {}).get(name) or {}
        opener = detect_opener(suite, kind)
        if opener:
            return str(name), suite, opener
    return "", {}, {}


# ── 打开动作 ─────────────────────────────────────────────────


def _com_script(kind: str) -> str:
    """固定的 PowerShell 正文：路径/ProgID 只经环境变量进入，不做字符串拼接。"""
    open_call = {
        "word": "$app.Documents.Open($p) | Out-Null",
        "excel": "$app.Workbooks.Open($p,0) | Out-Null",  # UpdateLinks=0：不刷新外部链接
        "slides": "$app.Presentations.Open($p,0,0,-1) | Out-Null",  # WithWindow=msoTrue
    }.get(kind, "$app.Documents.Open($p) | Out-Null")
    security = {
        "word": "$app.AutomationSecurity=3;$app.DisplayAlerts=0;",  # 强制禁用宏
        "excel": "$app.AutomationSecurity=3;$app.DisplayAlerts=$false;",
        "slides": "$app.DisplayAlerts=1;",
    }.get(kind, "")
    return (
        "$ErrorActionPreference='Stop';"
        "$p=$env:SEELEX_OFFICE_FILE;"
        '$app=New-Object -ComObject "$env:SEELEX_OFFICE_PROGID";'
        + security
        + "$app.Visible=$true;"
        + open_call
    )


def _com_hidden_script(kind: str) -> str:
    """自检专用：不可见实例打开 → 等一小会儿 → 关闭并退出。

    只用于验收「套件/COM/文件格式整条链能不能开」，不给用户看；PowerPoint 的
    COM 无法在不可见实例里打开文稿（会直接报错），因此不提供 slides 的隐藏版。
    """
    if kind == "word":
        return (
            "$ErrorActionPreference='Stop';"
            "$p=$env:SEELEX_OFFICE_FILE;"
            '$app=New-Object -ComObject "$env:SEELEX_OFFICE_PROGID";'
            "$app.AutomationSecurity=3;$app.DisplayAlerts=0;$app.Visible=$false;"
            "$doc=$app.Documents.Open($p);"
            "Start-Sleep -Milliseconds 300;"
            "$doc.Close(0);"
            "$app.Quit(0)"
        )
    if kind == "excel":
        return (
            "$ErrorActionPreference='Stop';"
            "$p=$env:SEELEX_OFFICE_FILE;"
            '$app=New-Object -ComObject "$env:SEELEX_OFFICE_PROGID";'
            "$app.AutomationSecurity=3;$app.DisplayAlerts=$false;$app.Visible=$false;"
            "$wb=$app.Workbooks.Open($p,0);"
            "Start-Sleep -Milliseconds 300;"
            "$wb.Close($false);"
            "$app.Quit()"
        )
    raise OfficeError("--hidden 只支持 word / excel（PowerPoint 无不可见实例）", EXIT_LAUNCH)


def _window_titles(image_names: list[str]) -> list[str]:
    """同名进程里所有非空的主窗口标题（一个套件可能同时开多个窗口/进程）。"""
    env = os.environ.copy()
    env["SEELEX_OFFICE_IMAGES"] = ",".join(os.path.splitext(name)[0] for name in image_names)
    script = (
        "$names=$env:SEELEX_OFFICE_IMAGES.Split(','); "
        "Get-Process -Name $names -ErrorAction SilentlyContinue "
        "| Where-Object { $_.MainWindowTitle } | ForEach-Object { $_.MainWindowTitle }"
    )
    try:
        completed = subprocess.run(
            ["powershell", "-NoProfile", "-NonInteractive", "-Command", script],
            env=env,
            capture_output=True,
            text=True,
            timeout=15,
        )
    except OSError:
        return []
    return [line.strip() for line in (completed.stdout or "").splitlines() if line.strip()]


def _process_running(image_names: list[str]) -> bool:
    """同名进程是否在运行（if not exist 判据；无法判定时按"在运行"处理，避免双开）。"""
    env = os.environ.copy()
    env["SEELEX_OFFICE_IMAGES"] = ",".join(os.path.splitext(name)[0] for name in image_names)
    script = (
        "$names=$env:SEELEX_OFFICE_IMAGES.Split(','); "
        "if (Get-Process -Name $names -ErrorAction SilentlyContinue) { 'yes' }"
    )
    try:
        completed = subprocess.run(
            ["powershell", "-NoProfile", "-NonInteractive", "-Command", script],
            env=env,
            capture_output=True,
            text=True,
            timeout=15,
        )
    except OSError:
        return True
    return "yes" in (completed.stdout or "").lower()


def _wait_app_window(image_names: list[str], timeout_seconds: float = 25.0) -> None:
    """等刚拉起的应用本体出现窗口（任意标题；此时还没投文件）。"""
    if platform.system() != "Windows":
        return
    deadline = time.time() + timeout_seconds
    while time.time() < deadline:
        time.sleep(0.5)
        if _window_titles(image_names):
            return
    raise OfficeError(
        "套件已尝试启动，但 %.0fs 内没有出现窗口（%s）。可能原因：安装损坏 / 用户配置异常 / "
        "缺少运行库 DLL。请先从开始菜单手动打开该套件确认；必要时重装或重置其用户配置后重试。"
        % (timeout_seconds, " / ".join(image_names)),
        EXIT_LAUNCH,
    )


def _verify_window(image_names: list[str], expected_name: str, timeout_seconds: float = 12.0) -> None:
    """启动后轮询窗口标题：exe 存在 / 进程有 PID ≠ 真的打开了目标文件。

    实测踩过两种静默失败：单实例状态卡死、用户配置损坏——Popen 返回 PID，但进程
    秒退或只起后台进程，用户什么都没看到。判据必须是**标题里出现目标文件名**
    （而不是"随便有一个窗口"）：否则机器上已有别的文档窗口时会把失败报成成功。
    转发给已在运行的实例同样成立——那个实例把目标设为当前文档，标题会变。
    """
    if platform.system() != "Windows":
        return
    needle = expected_name.lower()
    deadline = time.time() + timeout_seconds
    while time.time() < deadline:
        time.sleep(0.5)
        for title in _window_titles(image_names):
            if needle in title.lower():
                return
    raise OfficeError(
        "套件没有打开目标文件（%s 的窗口标题里没有出现 %s）。可能原因：已有实例处于异常状态 / "
        "安装损坏 / 用户配置异常。请先从开始菜单手动打开该套件确认；必要时重置其用户配置后重试。"
        % (" / ".join(image_names), expected_name),
        EXIT_LAUNCH,
    )


def launch(opener: dict, target: str, hidden: bool = False) -> int:
    try:
        if opener["mode"] == "com":
            if hidden:
                script = _com_hidden_script(opener["kind"])
            else:
                script = _com_script(opener["kind"])
            env = os.environ.copy()
            env["SEELEX_OFFICE_FILE"] = target
            env["SEELEX_OFFICE_PROGID"] = opener["prog_id"]
            completed = subprocess.run(
                ["powershell", "-NoProfile", "-NonInteractive", "-Command", script],
                env=env,
                capture_output=True,
                text=True,
                timeout=90,
            )
            if completed.returncode != 0:
                detail = (completed.stderr or completed.stdout or "").strip()
                raise OfficeError("套件 COM 打开失败：%s" % (detail or "exit=%d" % completed.returncode), EXIT_LAUNCH)
            return 0
        if hidden:
            raise OfficeError("--hidden 只支持 Windows COM 打开路径（当前是 %s）" % opener["mode"], EXIT_LAUNCH)
        if opener["mode"] == "mac_app":
            return subprocess.Popen(["open", "-a", opener["app"], target]).pid
        argv = list(opener["argv"])
        image = os.path.basename(argv[0])
        watch = opener.get("watch") or [image]
        env = os.environ.copy()
        # 套件自带 DLL 可能不在 exe 根目录（ONLYOFFICE 的 icuuc74.dll 在 converter/）：
        # 把配置目录前置进子进程 PATH，加载器才找得到。
        path_dirs = [item for item in (opener.get("path_dirs") or []) if item]
        if path_dirs:
            env["PATH"] = os.pathsep.join(path_dirs + [env.get("PATH", "")])
        if opener.get("ensure_running") and not _process_running(watch):
            # if not exist：先拉起应用本体（不带文件），等它真出窗口，再投文件。
            # 实测 ONLYOFFICE 在无实例时 `editors.exe <file>` 会秒退、什么都不显示。
            subprocess.Popen([argv[0]], env=env)
            _wait_app_window(watch)
        if image.lower() in ("soffice", "soffice.exe"):
            argv.append("--norestore")
        argv.append(target)
        pid = subprocess.Popen(argv, env=env).pid
        if opener.get("verify_window"):
            _verify_window(watch, os.path.basename(target))
        return pid
    except FileNotFoundError as error:
        raise OfficeError("找不到启动程序：%s" % error, EXIT_LAUNCH)
    except subprocess.TimeoutExpired:
        raise OfficeError("套件启动超时（COM 无响应）", EXIT_LAUNCH)


def describe_suites(config: dict, kind: str | None) -> list[dict]:
    rows = []
    for name in config.get("priority") or []:
        suite = (config.get("suites") or {}).get(name) or {}
        entry = {"name": name, "label": suite.get("label") or name, "skill": suite.get("skill") or ""}
        if kind:
            opener = detect_opener(suite, kind)
            entry["available"] = bool(opener)
            if opener:
                entry["via"] = opener["mode"]
                # 路径记录：探测到的程序（COM 为服务器 exe，argv 为 exe 绝对路径）。
                entry["program"] = opener.get("program") or opener.get("prog_id") or ""
                if opener.get("prog_id"):
                    entry["prog_id"] = opener["prog_id"]
        rows.append(entry)
    return rows


def main(argv: list[str]) -> int:
    # Windows 上子进程 stdout 默认走系统 ANSI（cp936）；bash 工具按 UTF-8 捕获取回执，
    # 中文会变成替换符。这里显式 UTF-8，让模型/用户看到可读文案。
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except Exception:  # noqa: BLE001 —— 老 Python/被重定向的流没有 reconfigure
            pass
    parser = argparse.ArgumentParser(description="用本机 office 套件以可见窗口打开项目内文件")
    parser.add_argument("--root", default="", help="项目根（路径围栏）")
    parser.add_argument("--path", default="", help="项目内相对路径或项目内绝对路径")
    parser.add_argument("--config", default=DEFAULT_CONFIG, help="office.yaml 路径")
    parser.add_argument("--kind", default="", help="覆盖文档种类（word/excel/slides，仅探测用）")
    parser.add_argument("--list", action="store_true", help="只探测套件，不打开文件")
    parser.add_argument("--dry-run", action="store_true", help="解析路径并选套件，但不启动套件")
    parser.add_argument("--hidden", action="store_true", help="自检用：不可见实例打开后立即关闭（仅 word/excel）")
    parser.add_argument("--json", action="store_true", help="机器可读输出")
    args = parser.parse_args(argv)

    try:
        config = load_config(args.config)
        validate_config(config)
        kind = args.kind or None
        if args.list:
            rows = describe_suites(config, kind)
            if args.json:
                print(json.dumps({"priority": config.get("priority"), "suites": rows}, ensure_ascii=False))
            else:
                for row in rows:
                    state = "" if not kind else ("可用" if row.get("available") else "未安装")
                    print("%-12s %-28s %s" % (row["name"], row["label"], state))
            return 0
        if not args.path:
            raise OfficeError("缺少 --path（要打开的文件）", EXIT_BAD_PATH)
        target = resolve_target(args.root, args.path)
        file_kind = kind_for(target, config)
        name, suite, opener = select_suite(config, file_kind)
        if not opener:
            raise OfficeError(
                "没有可用的 office 套件（按 office.yaml 优先级：%s）。"
                "请安装其中之一后重试；也可先用 $onlyoffice 技能做格式转换。"
                % " > ".join(str(item) for item in config.get("priority") or []),
                EXIT_NO_SUITE,
            )
        label = suite.get("label") or name
        skill = suite.get("skill") or ""
        program = opener.get("program") or opener.get("prog_id") or ""
        pid = 0
        if not args.dry_run:
            pid = launch(opener, target, hidden=args.hidden)
        hint = "；套件口径见 $%s" % skill if skill else ""
        record = "；程序：%s" % program if program else ""
        if args.hidden:
            message = "[hidden] 已用 %s 打开并关闭（自检通过）：%s%s" % (label, os.path.basename(target), hint)
        else:
            message = "已用 %s 打开：%s（外部窗口%s%s）" % (label, os.path.basename(target), record, hint)
        if args.dry_run:
            message = "[dry-run] 将用 %s 打开：%s%s%s" % (label, target, record, hint)
        if args.json:
            payload = {"suite": name, "label": label, "path": target, "skill": skill}
            if program:
                payload["program"] = program
            if opener.get("prog_id"):
                payload["prog_id"] = opener["prog_id"]
            if pid:
                payload["pid"] = pid
            print(json.dumps(payload, ensure_ascii=False))
        else:
            print(message)
        return 0
    except OfficeError as error:
        print("office open: %s" % error, file=sys.stderr)
        return error.code


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
