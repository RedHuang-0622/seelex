#!/usr/bin/env python3
# -*- coding: utf-8 -*-

"""test_matrix.py — 探测项目类型并执行测试矩阵（仅标准库）。

流程：
1. 在目标根目录下探测 `go.mod` / `package.json` / `pyproject.toml`；
2. 为每个项目生成一条矩阵项（Go: `go test ./...`；Node: `npm test`；Python: `pytest -q`）；
3. 依次执行，逐项记录 pass / fail / skip 与耗时；工具缺失时跳过并写明原因。

判定口径、如何补齐缺口与矩阵之外还要测什么，见同目录上一级的
`references/test-playbook.md`。

用法：
  python scripts/test_matrix.py
  python scripts/test_matrix.py --dry-run
  python scripts/test_matrix.py --root ../my-service --json --timeout 900
  python scripts/test_matrix.py --only go,python

退出码：0 = 全部通过或跳过；1 = 至少一项 fail；2 = 参数错误。
"""

from __future__ import annotations

import argparse
import datetime as _dt
import json
import locale
import os
import shutil
import subprocess
import sys
import time
from typing import Any

SCHEMA_VERSION = 1

for _stream in (sys.stdout, sys.stderr):
    if hasattr(_stream, "reconfigure"):
        _stream.reconfigure(errors="replace")

SKIP_DIRS = {
    ".git",
    ".hg",
    ".svn",
    ".seelex",
    ".ua",
    ".venv",
    "venv",
    "env",
    "node_modules",
    "vendor",
    "dist",
    "build",
    "target",
    "out",
    "tmp",
    "_tmp",
    "worktrees",
    ".worktrees",
    "__pycache__",
    ".pytest_cache",
    ".mypy_cache",
    ".tox",
    ".idea",
    ".vscode",
}

NPM_PLACEHOLDER_TEST = "echo \"Error: no test specified\" && exit 1"
TAIL_LINES = 25


# ---------------------------------------------------------------------------
# 探测
# ---------------------------------------------------------------------------


def walk_projects(root: str, max_depth: int) -> list[str]:
    """返回包含任一项目描述符的目录（相对 root 的 posix 路径），不含根目录自身。"""
    found: list[str] = []
    root = os.path.abspath(root)
    for current, dirs, files in os.walk(root):
        dirs[:] = sorted(d for d in dirs if d not in SKIP_DIRS and not d.startswith("."))
        depth = 0 if current == root else len(os.path.relpath(current, root).split(os.sep))
        if depth > max_depth:
            dirs[:] = []
            continue
        if any(name in files for name in ("go.mod", "package.json", "pyproject.toml")):
            rel = "." if current == root else os.path.relpath(current, root).replace("\\", "/")
            found.append(rel)
    return sorted(found, key=lambda item: (item != ".", item))


def read_json_file(path: str) -> dict[str, Any] | None:
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as handle:
            data = json.load(handle)
        return data if isinstance(data, dict) else None
    except (OSError, ValueError):
        return None


def npm_test_script(directory: str) -> tuple[str | None, str]:
    package = read_json_file(os.path.join(directory, "package.json"))
    if package is None:
        return None, "package.json 无法解析"
    scripts = package.get("scripts")
    if not isinstance(scripts, dict) or "test" not in scripts:
        return None, "package.json 没有 test 脚本"
    script = str(scripts.get("test") or "").strip()
    if not script:
        return None, "package.json 的 test 脚本为空"
    if script.replace("'", '"') == NPM_PLACEHOLDER_TEST:
        return None, "package.json 的 test 仍是 npm init 占位脚本"
    return script, ""


def python_command() -> tuple[list[str] | None, str]:
    pytest_bin = shutil.which("pytest")
    if pytest_bin:
        return ["pytest", "-q"], ""
    probe = subprocess.run(
        [sys.executable, "-c", "import pytest"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    if probe.returncode == 0:
        return [sys.executable, "-m", "pytest", "-q"], "通过 python -m pytest 调用"
    return None, "未找到 pytest（pip install pytest 或使用项目自带虚拟环境）"


def detect_matrix(root: str, max_depth: int, only: set[str]) -> list[dict[str, Any]]:
    items: list[dict[str, Any]] = []
    for rel in walk_projects(root, max_depth):
        directory = root if rel == "." else os.path.join(root, *rel.split("/"))

        if "go" in only and os.path.isfile(os.path.join(directory, "go.mod")):
            items.append(
                {
                    "id": "go:%s" % rel,
                    "language": "go",
                    "path": rel,
                    "config": "go.mod",
                    "command": ["go", "test", "./..."],
                    "workdir": directory,
                    "skip_reason": "" if shutil.which("go") else "未找到 go 可执行文件",
                }
            )

        if "node" in only and os.path.isfile(os.path.join(directory, "package.json")):
            _, reason = npm_test_script(directory)
            skip_reason = reason
            if not skip_reason and not shutil.which("npm"):
                skip_reason = "未找到 npm 可执行文件"
            items.append(
                {
                    "id": "node:%s" % rel,
                    "language": "node",
                    "path": rel,
                    "config": "package.json",
                    "command": ["npm", "test"],
                    "workdir": directory,
                    "skip_reason": skip_reason,
                }
            )

        if "python" in only and os.path.isfile(os.path.join(directory, "pyproject.toml")):
            command, reason = python_command()
            items.append(
                {
                    "id": "python:%s" % rel,
                    "language": "python",
                    "path": rel,
                    "config": "pyproject.toml",
                    "command": command or ["pytest", "-q"],
                    "workdir": directory,
                    "skip_reason": "" if command else reason,
                }
            )
    return items


# ---------------------------------------------------------------------------
# 执行
# ---------------------------------------------------------------------------


def resolve_command(command: list[str]) -> list[str] | None:
    if not command:
        return None
    head = command[0]
    if os.path.isabs(head) and os.path.isfile(head):
        return command
    resolved = shutil.which(head)
    if not resolved:
        return None
    if os.name == "nt" and resolved.lower().endswith((".cmd", ".bat")):
        return ["cmd", "/c", resolved, *command[1:]]
    return [resolved, *command[1:]]


def decode_output(blob: bytes) -> str:
    if not blob:
        return ""
    text = blob.decode("utf-8", "replace")
    if text.count("\ufffd") <= max(1, len(text) // 20):
        return text
    fallback = locale.getpreferredencoding(False) or "utf-8"
    try:
        return blob.decode(fallback, "replace")
    except (LookupError, UnicodeDecodeError):
        return text


def tail(text: str, lines: int = TAIL_LINES) -> str:
    rows = [row for row in text.strip().splitlines() if row.strip()]
    if not rows:
        return ""
    return "\n".join(rows[-lines:])


def run_item(item: dict[str, Any], timeout: float, dry_run: bool) -> dict[str, Any]:
    result = {
        "id": item["id"],
        "language": item["language"],
        "path": item["path"],
        "config": item["config"],
        "command": item["command"],
        "status": "skip",
        "duration_ms": 0,
        "exit_code": None,
        "reason": item.get("skip_reason", ""),
        "stdout_tail": "",
        "stderr_tail": "",
    }
    if result["reason"]:
        # 工具/配置缺失是“真实的跳过”，dry-run 不得掩盖它。
        return result
    if dry_run:
        result["reason"] = "dry-run：只生成矩阵，不执行"
        return result

    executable = resolve_command(item["command"])
    if executable is None:
        result["reason"] = "命令不可执行：%s" % item["command"][0]
        return result

    started = time.monotonic()
    try:
        proc = subprocess.run(
            executable,
            cwd=item["workdir"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=timeout,
            check=False,
        )
    except FileNotFoundError:
        result["duration_ms"] = int((time.monotonic() - started) * 1000)
        result["reason"] = "命令不存在：%s" % item["command"][0]
        return result
    except subprocess.TimeoutExpired as exc:
        result["duration_ms"] = int((time.monotonic() - started) * 1000)
        result["status"] = "fail"
        result["reason"] = "超时 %ss 被终止" % _format_seconds(timeout)
        result["stdout_tail"] = tail(decode_output(exc.stdout or b""))
        result["stderr_tail"] = tail(decode_output(exc.stderr or b""))
        return result

    result["duration_ms"] = int((time.monotonic() - started) * 1000)
    result["exit_code"] = proc.returncode
    result["status"] = "pass" if proc.returncode == 0 else "fail"
    result["stdout_tail"] = tail(decode_output(proc.stdout))
    result["stderr_tail"] = tail(decode_output(proc.stderr))
    if proc.returncode != 0:
        result["reason"] = "退出码 %d" % proc.returncode
    return result


def _format_seconds(value: float) -> str:
    return str(int(value)) if float(value).is_integer() else ("%.1f" % value)


def build_report(root: str, items: list[dict[str, Any]], timeout: float, dry_run: bool) -> dict[str, Any]:
    results = [run_item(item, timeout, dry_run) for item in items]
    counts = {"pass": 0, "fail": 0, "skip": 0}
    for result in results:
        counts[result["status"]] = counts.get(result["status"], 0) + 1
    return {
        "schema_version": SCHEMA_VERSION,
        "tool": "test_matrix.py",
        "generated_at": _dt.datetime.now(_dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "root": os.path.abspath(root),
        "dry_run": dry_run,
        "timeout_seconds": timeout,
        "matrix": results,
        "summary": {
            "detected": len(results),
            "pass": counts.get("pass", 0),
            "fail": counts.get("fail", 0),
            "skip": counts.get("skip", 0),
            "duration_ms": sum(result["duration_ms"] for result in results),
        },
    }


# ---------------------------------------------------------------------------
# 渲染
# ---------------------------------------------------------------------------

STATUS_LABELS = {"pass": "pass", "fail": "fail", "skip": "skip"}


def render_markdown(report: dict[str, Any]) -> str:
    summary = report["summary"]
    lines = ["# Test Matrix", ""]
    lines.append("- 根目录：`%s`" % report["root"])
    lines.append("- 模式：%s" % ("dry-run（只生成矩阵）" if report["dry_run"] else "执行"))
    lines.append("- 单项超时：%ss" % _format_seconds(report["timeout_seconds"]))
    lines.append(
        "- 汇总：detected=%d pass=%d fail=%d skip=%d，总耗时 %.1fs"
        % (
            summary["detected"],
            summary["pass"],
            summary["fail"],
            summary["skip"],
            summary["duration_ms"] / 1000.0,
        )
    )
    lines.append("")

    if not report["matrix"]:
        lines.append("_未探测到 `go.mod` / `package.json` / `pyproject.toml`；无法生成测试矩阵。_")
        lines.append("")
        return "\n".join(lines)

    lines.append("| 项目 | 路径 | 命令 | 结果 | 耗时 | 说明 |")
    lines.append("|---|---|---|---|---|---|")
    for result in report["matrix"]:
        command = " ".join(_quote(part) for part in result["command"])
        duration = (
            "%.2fs" % (result["duration_ms"] / 1000.0) if result["duration_ms"] else "-"
        )
        note = result["reason"] or "-"
        lines.append(
            "| %s | `%s` | `%s` | %s | %s | %s |"
            % (
                result["language"],
                result["path"].replace("|", "\\|"),
                command.replace("|", "\\|"),
                STATUS_LABELS.get(result["status"], result["status"]),
                duration,
                note.replace("|", "\\|"),
            )
        )
    lines.append("")

    failures = [result for result in report["matrix"] if result["status"] == "fail"]
    if failures:
        lines.append("## 失败输出（截断）")
        lines.append("")
        for result in failures:
            lines.append("### %s（`%s`）" % (result["id"], " ".join(result["command"])))
            lines.append("")
            body = "\n".join(
                part for part in (result["stdout_tail"], result["stderr_tail"]) if part
            )
            lines.append("```text")
            lines.append(body or "（命令没有输出）")
            lines.append("```")
            lines.append("")

    skipped = [
        result
        for result in report["matrix"]
        if result["status"] == "skip" and not result["reason"].startswith("dry-run")
    ]
    if skipped:
        lines.append("## 跳过项")
        lines.append("")
        for result in skipped:
            lines.append("- `%s`：%s" % (result["id"], result["reason"] or "未说明原因"))
        lines.append("")

    lines.append(
        "> 矩阵只证明“仓库里声明的测试命令能跑”；单元/集成/E2E/性能/安全的取舍见 "
        "`references/test-playbook.md`。"
    )
    lines.append("")
    return "\n".join(lines)


def _quote(part: str) -> str:
    return part if all(ch.isalnum() or ch in "-_./:=@%+" for ch in part) else "'%s'" % part


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="test_matrix.py",
        description="探测 Go/Node/Python 项目，生成并执行测试矩阵，输出 pass/fail/skip 与耗时。",
        epilog=(
            "示例：\n"
            "  python scripts/test_matrix.py\n"
            "  python scripts/test_matrix.py --dry-run\n"
            "  python scripts/test_matrix.py --root ../service --json --timeout 900\n"
            "  python scripts/test_matrix.py --only go\n"
            "\n矩阵之外的测试取舍与缺口分析见 references/test-playbook.md。"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument(
        "--root",
        default=".",
        help="要探测的根目录（默认当前目录）",
    )
    parser.add_argument(
        "--only",
        default="go,node,python",
        help="只跑指定语言的矩阵项，逗号分隔，可选 go,node,python（默认全部）",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="只探测并打印矩阵，不执行任何测试命令",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=600.0,
        metavar="SEC",
        help="单项测试命令的超时秒数（默认 600）",
    )
    parser.add_argument(
        "--json",
        action="store_true",
        help="输出 JSON（默认输出 markdown）",
    )
    parser.add_argument(
        "--max-depth",
        type=int,
        default=3,
        metavar="N",
        help="从根目录向下探测的最大深度（默认 3）",
    )
    return parser


def main(argv: list[str]) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)

    valid = {"go", "node", "python"}
    requested = {item.strip().lower() for item in args.only.split(",") if item.strip()}
    unknown = requested - valid
    if unknown:
        print("参数错误：--only 不支持 %s（可选 go,node,python）" % ", ".join(sorted(unknown)), file=sys.stderr)
        return 2
    if args.timeout <= 0:
        print("参数错误：--timeout 必须大于 0", file=sys.stderr)
        return 2
    if args.max_depth < 0:
        print("参数错误：--max-depth 不能为负", file=sys.stderr)
        return 2

    root = args.root
    if not os.path.isdir(root):
        print("参数错误：根目录不存在或不是目录：%s" % root, file=sys.stderr)
        return 2

    items = detect_matrix(os.path.abspath(root), args.max_depth, requested)
    report = build_report(os.path.abspath(root), items, args.timeout, args.dry_run)

    if args.json:
        payload = json.dumps(report, ensure_ascii=False, indent=2).encode("utf-8")
        sys.stdout.buffer.write(payload + b"\n")
        sys.stdout.buffer.flush()
    else:
        print(render_markdown(report))

    return 1 if report["summary"]["fail"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
