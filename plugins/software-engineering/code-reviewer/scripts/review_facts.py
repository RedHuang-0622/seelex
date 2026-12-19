#!/usr/bin/env python3
# -*- coding: utf-8 -*-

"""review_facts.py — 代码审查事实收集器（仅标准库）。

这个脚本只负责“把事实摆出来”，不负责“下结论”：

1. 变更清单与行数统计（`git diff --name-status` / `--numstat`）；
2. 改动是否伴随测试文件（按语言目录/命名启发式配对，失败项显式列出）；
3. 新增行的静态扫描：TODO/FIXME、调试输出、吞错模式、疑似秘密（值一律隐去）；
4. Go 包内部依赖方向扫描：列出 import 指向的内部包，并标出疑似“低层反向依赖”。

判定口径与后果解释见同目录上一级的 `references/review-playbook.md`。

用法：
  python scripts/review_facts.py collect
  python scripts/review_facts.py collect --base origin/main
  python scripts/review_facts.py collect --staged --json
  python scripts/review_facts.py collect --status --max-findings 50

退出码：0 = 成功收集（有发现也算 0）；2 = 参数/仓库错误；3 = 缺少 git。
"""

from __future__ import annotations

import argparse
import datetime as _dt
import json
import os
import posixpath
import re
import shutil
import subprocess
import sys
from typing import Any

SCHEMA_VERSION = 1

for _stream in (sys.stdout, sys.stderr):
    if hasattr(_stream, "reconfigure"):
        _stream.reconfigure(errors="replace")

# ---------------------------------------------------------------------------
# 语言与文件分类
# ---------------------------------------------------------------------------

SOURCE_EXTS = {
    ".go", ".py", ".pyi", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx",
    ".java", ".kt", ".kts", ".rs", ".rb", ".php", ".cs", ".c", ".h", ".cc",
    ".cpp", ".hpp", ".swift", ".scala", ".sh", ".ps1", ".sql", ".lua",
}

# 复合测试后缀先剥掉，再取“基名”（用于 src 与 test 的配对）。
COMPOUND_TEST_SUFFIXES = (
    ".test.js", ".test.jsx", ".test.mjs", ".test.cjs", ".test.ts", ".test.tsx",
    ".spec.js", ".spec.jsx", ".spec.mjs", ".spec.cjs", ".spec.ts", ".spec.tsx",
)

TEST_DIR_SEGMENTS = {"test", "tests", "__tests__", "spec", "specs", "e2e"}


def posix(path: str) -> str:
    return path.replace("\\", "/")


def extension(path: str) -> str:
    return posixpath.splitext(posix(path))[1].lower()


def base_stem(path: str) -> str:
    name = posixpath.basename(posix(path))
    lowered = name.lower()
    for suffix in COMPOUND_TEST_SUFFIXES:
        if lowered.endswith(suffix):
            return name[: -len(suffix)]
    return posixpath.splitext(name)[0]


def is_test_file(path: str) -> bool:
    p = posix(path)
    name = posixpath.basename(p).lower()
    segments = {s.lower() for s in posixpath.dirname(p).split("/") if s}
    if name.endswith("_test.go"):
        return True
    if name.startswith("test_") and p.rsplit(".", 1)[-1].lower() in {"py", "pyi"}:
        return True
    if name.endswith("_test.py"):
        return True
    if any(lowered in name for lowered in (".test.", ".spec.")):
        return True
    return bool(segments & TEST_DIR_SEGMENTS)


def is_source_file(path: str) -> bool:
    return extension(path) in SOURCE_EXTS


# ---------------------------------------------------------------------------
# git 访问
# ---------------------------------------------------------------------------


class GitError(RuntimeError):
    """目录不是仓库、或 git 命令失败。"""


class GitMissing(GitError):
    """PATH 中找不到 git。"""


def find_git() -> str:
    git = shutil.which("git")
    if not git:
        raise GitMissing(
            "未找到 git 可执行文件：本脚本需要 git 才能读取 diff 事实。"
            "请安装 git 并确保它在 PATH 中。"
        )
    return git


def run_git(repo: str, args: list[str], allow_failure: bool = False) -> str:
    git = find_git()
    cmd = [git, "-c", "core.quotepath=false", "-C", repo, *args]
    try:
        proc = subprocess.run(
            cmd,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
    except OSError as exc:  # pragma: no cover - 极端环境
        raise GitError("无法执行 git：%s" % exc) from exc
    out = proc.stdout.decode("utf-8", "replace")
    err = proc.stderr.decode("utf-8", "replace")
    if proc.returncode != 0 and not allow_failure:
        raise GitError(
            "git %s 失败（exit=%d）：%s" % (" ".join(args), proc.returncode, err.strip())
        )
    return out


def ensure_repository(repo: str) -> None:
    if not os.path.isdir(repo):
        raise GitError("目标目录不存在：%s" % repo)
    probe = run_git(repo, ["rev-parse", "--is-inside-work-tree"], allow_failure=True)
    if probe.strip() != "true":
        raise GitError("目标目录不是 git 工作树：%s" % repo)
    try:
        run_git(repo, ["rev-parse", "--verify", "HEAD"], allow_failure=False)
    except GitError:
        # 空仓库（尚无 HEAD）仍然允许收集 --staged / --status 事实。
        pass


# ---------------------------------------------------------------------------
# 变更清单
# ---------------------------------------------------------------------------


def parse_name_status(text: str) -> list[dict[str, str]]:
    entries: list[dict[str, str]] = []
    for raw in text.splitlines():
        if not raw.strip():
            continue
        parts = raw.split("\t")
        status = parts[0].strip()
        if len(parts) < 2:
            continue
        path = posix(parts[-1])
        entries.append({"status": status[:1], "raw_status": status, "path": path})
    return entries


def parse_numstat(text: str) -> dict[str, tuple[Any, Any, bool]]:
    stats: dict[str, tuple[Any, Any, bool]] = {}
    for raw in text.splitlines():
        if not raw.strip():
            continue
        parts = raw.split("\t")
        if len(parts) < 3:
            continue
        added, deleted, path = parts[0], parts[1], posix(parts[-1])
        if added == "-" or deleted == "-":
            stats[path] = (0, 0, True)
            continue
        try:
            stats[path] = (int(added), int(deleted), False)
        except ValueError:
            stats[path] = (0, 0, True)
    return stats


HUNK_RE = re.compile(r"^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@")


def parse_added_lines(diff_text: str) -> list[dict[str, Any]]:
    """从 unified diff 中抽取新增行（含新文件行号）。"""
    added: list[dict[str, Any]] = []
    current: str | None = None
    new_line = 0
    for line in diff_text.splitlines():
        if line.startswith("+++ "):
            target = line[4:].strip()
            if target == "/dev/null":
                current = None
            else:
                current = posix(target[2:] if target.startswith("b/") else target)
            continue
        if line.startswith("--- "):
            continue
        hunk = HUNK_RE.match(line)
        if hunk:
            new_line = int(hunk.group(1))
            continue
        if current is None:
            continue
        if line.startswith("+"):
            added.append({"file": current, "line": new_line, "text": line[1:]})
            new_line += 1
        elif line.startswith("-"):
            continue
        elif line.startswith(" "):
            new_line += 1
        elif line.startswith("\\"):
            continue
    return added


def untracked_added_lines(repo: str, paths: list[str], limit_bytes: int = 2_000_000) -> list[dict[str, Any]]:
    added: list[dict[str, Any]] = []
    for rel in paths:
        absolute = os.path.join(repo, *rel.split("/"))
        try:
            size = os.path.getsize(absolute)
        except OSError:
            continue
        if size > limit_bytes:
            continue
        try:
            with open(absolute, "rb") as handle:
                blob = handle.read()
        except OSError:
            continue
        if b"\x00" in blob:
            continue
        for index, text in enumerate(blob.decode("utf-8", "replace").splitlines(), start=1):
            added.append({"file": rel, "line": index, "text": text})
    return added


def untracked_files(repo: str) -> list[str]:
    out = run_git(repo, ["status", "--porcelain=v1", "--untracked-files=all"], allow_failure=True)
    paths: list[str] = []
    for raw in out.splitlines():
        if raw.startswith("?? "):
            paths.append(posix(raw[3:].strip()))
    return paths


# ---------------------------------------------------------------------------
# 新增行扫描
# ---------------------------------------------------------------------------

MARKER_RE = re.compile(r"\b(TODO|FIXME|XXX|HACK)\b")

DEBUG_PATTERNS = [
    re.compile(r"\bconsole\.(log|debug)\s*\("),
    re.compile(r"\bdebugger\b"),
    re.compile(r"\bdprint\s*\("),
    re.compile(r"\bpprint\s*\("),
    re.compile(r"\bpdb\.set_trace\s*\("),
    re.compile(r"\bbreakpoint\s*\("),
    re.compile(r"\bfmt\.Print(ln|f)?\s*\("),
    re.compile(r"\blog\.Print(ln|f)?\s*\("),
    re.compile(r"\bsys\.stdout\.write\s*\("),
    re.compile(r"(?<![\w.])print\s*\("),
]

SWALLOW_PATTERNS = [
    (re.compile(r"\bexcept\b[^:]*:\s*(pass|\.\.\.)\s*$"), "except 后直接 pass/..."),
    (re.compile(r"^\s*except\s*:\s*$"), "bare except（连 KeyboardInterrupt 一起吞掉）"),
    (re.compile(r"\bexcept\s+Exception\s*:\s*$"), "捕获范围过宽的 except"),
    (re.compile(r"\bcatch\s*\([^)]*\)\s*\{\s*\}\s*$"), "空 catch 块"),
    (re.compile(r"\.catch\(\s*\(\s*\)\s*=>\s*\{\s*\}\s*\)"), "空 Promise catch"),
    (re.compile(r"\bif\s+err\s*!=\s*nil\s*\{\s*\}\s*$"), "err 判空后不做任何事"),
    (re.compile(r"^\s*_\s*=\s*err\b"), "把 error 赋给 _ 丢弃"),
    (re.compile(r"^\s*_,\s*_\s*=\s*\w"), "同时丢弃返回值与 error"),
    (re.compile(r"\bon\s+error\s+continue\b"), "shell/php 忽略错误继续"),
    (re.compile(r"//\s*nolint[^\n]*\berrcheck\b"), "用 //nolint 压掉 errcheck"),
    (re.compile(r"#\s*noqa:\s*E722"), "用 noqa 压掉裸 except"),
]

# 多行吞错：单独一行开块 + 下一行立即闭合，逐行正则看不到，需要成对判定。
PAIR_OPENERS = [
    (re.compile(r"^\s*if\b.*\berr\s*!=\s*nil\s*\{\s*$"), re.compile(r"^\s*\}\s*$"), "err 判空后不做任何事"),
    (re.compile(r"^\s*except\b[^:]*:\s*$"), re.compile(r"^\s*(pass|\.\.\.)\s*$"), "except 后直接 pass/..."),
    (re.compile(r"^\s*catch\s*\([^)]*\)\s*\{\s*$"), re.compile(r"^\s*\}\s*$"), "空 catch 块"),
]

SECRET_PATTERNS = [
    ("private-key-header", re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----")),
    ("aws-access-key", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("github-token", re.compile(r"\bgh[pousr]_[A-Za-z0-9]{16,}")),
    ("slack-token", re.compile(r"\bxox[baprs]-[A-Za-z0-9-]{10,}")),
    ("openai-key", re.compile(r"\bsk-[A-Za-z0-9]{20,}")),
    ("google-api-key", re.compile(r"\bAIza[0-9A-Za-z_\-]{30,}")),
    (
        "jwt",
        re.compile(r"\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}"),
    ),
    (
        "credential-assignment",
        re.compile(
            r"(?i)\b(api[_-]?key|apikey|secret|token|password|passwd|pwd|"
            r"access[_-]?key|private[_-]?key|client[_-]?secret)\b"
            r"\s*[:=]\s*[\"'][^\"'\s]{8,}[\"']"
        ),
    ),
    (
        "connection-string",
        re.compile(r"(?i)\b[a-z][a-z0-9+.-]*://[^\s:@/]+:[^\s@/]{6,}@"),
    ),
]

PLACEHOLDER_RE = re.compile(
    r"(?i)(\$\{|\{\{|<[^>]*>|example|sample|placeholder|changeme|your[_-]|"
    r"dummy|redacted|xxxx|\*\*\*|\.\.\.|test[_-]?only|foobar)"
)

SEVERITY_ORDER = {"critical": 0, "major": 1, "minor": 2, "info": 3}


def redact(text: str) -> str:
    """只给出长度，绝不回显秘密值本身。"""
    return "<redacted len=%d>" % len(text)


def scan_line(path: str, line_no: int, text: str) -> list[dict[str, Any]]:
    findings: list[dict[str, Any]] = []
    stripped = text.strip()
    if not stripped:
        return findings

    marker = MARKER_RE.search(text)
    if marker:
        findings.append(
            {
                "kind": "todo-marker",
                "severity": "minor",
                "file": path,
                "line": line_no,
                "detail": "遗留标记 %s" % marker.group(1),
                "snippet": stripped[:160],
            }
        )

    for pattern in DEBUG_PATTERNS:
        if pattern.search(text):
            findings.append(
                {
                    "kind": "debug-output",
                    "severity": "info",
                    "file": path,
                    "line": line_no,
                    "detail": "疑似调试输出，确认是否应随代码合入",
                    "snippet": stripped[:160],
                }
            )
            break

    for pattern, reason in SWALLOW_PATTERNS:
        if pattern.search(text):
            findings.append(
                {
                    "kind": "swallowed-error",
                    "severity": "major",
                    "file": path,
                    "line": line_no,
                    "detail": reason,
                    "snippet": stripped[:160],
                }
            )
            break

    for name, pattern in SECRET_PATTERNS:
        match = pattern.search(text)
        if not match:
            continue
        value = match.group(0)
        if PLACEHOLDER_RE.search(value):
            continue
        findings.append(
            {
                "kind": "possible-secret",
                "severity": "critical",
                "file": path,
                "line": line_no,
                "detail": "疑似秘密（%s）：%s" % (name, redact(value)),
                "snippet": stripped[:80].replace(value, redact(value)),
            }
        )
        break

    return findings


def scan_line_pairs(added_lines: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """识别跨两行的吞错写法（新增块 + 紧邻闭合行）。"""
    findings: list[dict[str, Any]] = []
    for current, following in zip(added_lines, added_lines[1:]):
        if current["file"] != following["file"]:
            continue
        if following["line"] != current["line"] + 1:
            continue
        for opener, closer, reason in PAIR_OPENERS:
            if opener.search(current["text"]) and closer.search(following["text"]):
                findings.append(
                    {
                        "kind": "swallowed-error",
                        "severity": "major",
                        "file": current["file"],
                        "line": current["line"],
                        "detail": reason,
                        "snippet": current["text"].strip()[:160],
                    }
                )
                break
    return findings


# ---------------------------------------------------------------------------
# 测试伴随判定
# ---------------------------------------------------------------------------


def def_token_set(stem: str) -> set[str]:
    return {token for token in re.split(r"[_.\-]", stem.lower()) if token}


def test_file_pairs_with(source: str, test: str) -> bool:
    source_dir = posixpath.dirname(source)
    test_dir = posixpath.dirname(test)
    source_stem = base_stem(source).lower()
    test_stem = base_stem(test).lower()
    if not source_stem:
        return False
    if source_stem == test_stem:
        return True
    if source_stem not in def_token_set(test_stem):
        return False
    if source_dir == test_dir:
        return True
    return bool({s.lower() for s in test_dir.split("/")} & TEST_DIR_SEGMENTS)


def evaluate_test_coverage(files: list[dict[str, Any]]) -> dict[str, Any]:
    source_files = [
        item["path"]
        for item in files
        if item["status"] != "D" and is_source_file(item["path"]) and not is_test_file(item["path"])
    ]
    test_files = [item["path"] for item in files if is_test_file(item["path"])]
    without: list[dict[str, str]] = []
    for source in source_files:
        if not any(test_file_pairs_with(source, test) for test in test_files):
            without.append({"source": source, "hint": "本次变更未包含对应测试文件"})
    return {
        "tests_touched": bool(test_files),
        "changed_test_files": sorted(test_files),
        "changed_source_files": sorted(source_files),
        "source_files_without_tests": without,
    }


# ---------------------------------------------------------------------------
# Go 依赖方向
# ---------------------------------------------------------------------------

IMPORT_BLOCK_RE = re.compile(r"\bimport\s*\(([^)]*)\)")
IMPORT_SINGLE_RE = re.compile(r'^\s*import\s+(?:[\w.]+\s+)?"([^"]+)"', re.MULTILINE)
IMPORT_QUOTED_RE = re.compile(r'(?:[\w.]+\s+)?"([^"]+)"')

# 默认层级：数字越大越“靠上”。允许的依赖方向是 高层 → 低层；
# 反向（低层 import 高层）才被标为疑似问题。
DEFAULT_LAYERS: dict[str, int] = {
    "contract": 0,
    "protocol": 0,
    "dto": 0,
    "internal": 0,
    "pkg": 0,
    "store": 1,
    "session": 2,
    "application": 3,
    "middle": 3,
    "backend": 4,
    "engine": 4,
    "tool": 4,
    "multiagent": 4,
    "limit": 4,
    "wiring": 5,
    "cmd": 5,
    "tui": 5,
    "gui": 5,
    "e2e": 5,
    "test": 5,
}
DEFAULT_LAYER_RANK = 3


def parse_layer_order(spec: str | None) -> dict[str, int]:
    layers = dict(DEFAULT_LAYERS)
    if not spec:
        return layers
    for chunk in spec.split(","):
        chunk = chunk.strip()
        if not chunk:
            continue
        if "=" not in chunk:
            raise ValueError("--layer-order 需要 name=rank 形式：%r" % chunk)
        name, rank = chunk.split("=", 1)
        layers[name.strip()] = int(rank.strip())
    return layers


def layer_of(package_path: str, layers: dict[str, int]) -> tuple[int, str]:
    if package_path in ("", "."):
        return DEFAULT_LAYER_RANK, "(root)"
    head = package_path.split("/")[0]
    return layers.get(head, DEFAULT_LAYER_RANK), head


def find_go_module(repo: str, go_files: list[str]) -> tuple[str | None, str | None]:
    candidates = [repo]
    for rel in go_files:
        cursor = os.path.dirname(os.path.join(repo, *rel.split("/")))
        while cursor and os.path.commonpath([repo, cursor]) == repo and cursor != repo:
            if cursor not in candidates:
                candidates.append(cursor)
            parent = os.path.dirname(cursor)
            if parent == cursor:
                break
            cursor = parent
    for directory in candidates:
        gomod = os.path.join(directory, "go.mod")
        if not os.path.isfile(gomod):
            continue
        try:
            with open(gomod, "r", encoding="utf-8", errors="replace") as handle:
                for line in handle:
                    fields = line.split()
                    if len(fields) >= 2 and fields[0] == "module":
                        return fields[1].strip('"'), directory
        except OSError:
            continue
    return None, None


def extract_imports(content: str) -> list[str]:
    imports: list[str] = []
    for block in IMPORT_BLOCK_RE.findall(content):
        for line in block.splitlines():
            line = line.split("//", 1)[0]
            match = IMPORT_QUOTED_RE.search(line)
            if match:
                imports.append(match.group(1))
    for match in IMPORT_SINGLE_RE.finditer(content):
        imports.append(match.group(1))
    return imports


def scan_go_dependencies(
    repo: str, files: list[dict[str, Any]], layers: dict[str, int]
) -> dict[str, Any]:
    go_files = [
        item["path"]
        for item in files
        if item["status"] != "D" and extension(item["path"]) == ".go"
    ]
    module, module_root = find_go_module(repo, go_files)
    result: dict[str, Any] = {
        "module": module,
        "module_root": (
            posix(os.path.relpath(module_root, repo)) if module_root else None
        ),
        "scanned_files": len(go_files),
        "test_files_skipped": 0,
        "edges": [],
        "suspected_reverse": [],
    }
    if not go_files:
        result["note"] = "本次变更不含 Go 源文件，跳过依赖方向扫描"
        return result
    if not module:
        result["note"] = "未找到 go.mod，退化为“首段无点即内部包”的判据"
        result["module"] = None

    root_prefix = posix(os.path.relpath(module_root, repo)) if module_root else ""
    if root_prefix == ".":
        root_prefix = ""

    edges: dict[tuple[str, str], set[str]] = {}
    for rel in go_files:
        if rel.endswith("_test.go"):
            result["test_files_skipped"] += 1
            continue
        absolute = os.path.join(repo, *rel.split("/"))
        try:
            with open(absolute, "r", encoding="utf-8", errors="replace") as handle:
                content = handle.read()
        except OSError:
            continue
        package_path = posixpath.dirname(posix(rel))
        if root_prefix:
            if package_path == root_prefix:
                package_path = ""
            elif package_path.startswith(root_prefix + "/"):
                package_path = package_path[len(root_prefix) + 1 :]
        for imp in extract_imports(content):
            internal = None
            if module:
                if imp == module:
                    internal = ""
                elif imp.startswith(module + "/"):
                    internal = imp[len(module) + 1 :]
            else:
                head = imp.split("/")[0]
                if "." not in head and not imp.startswith("/"):
                    internal = imp
            if internal is None or internal.startswith("vendor/"):
                continue
            edges.setdefault((package_path, internal), set()).add(rel)

    reverse: list[dict[str, Any]] = []
    payload_edges: list[dict[str, Any]] = []
    for (importer, imported), paths in sorted(edges.items()):
        importer_rank, importer_head = layer_of(importer, layers)
        imported_rank, imported_head = layer_of(imported, layers)
        suspected = importer_rank < imported_rank
        edge = {
            "importer": importer or "(root)",
            "imported": imported or "(root)",
            "importer_layer": importer_rank,
            "imported_layer": imported_rank,
            "importer_layer_head": importer_head,
            "imported_layer_head": imported_head,
            "files": sorted(paths),
            "suspected_reverse": suspected,
        }
        payload_edges.append(edge)
        if suspected:
            reverse.append(edge)
    result["edges"] = payload_edges
    result["suspected_reverse"] = reverse
    result["layer_order"] = layers
    return result


# ---------------------------------------------------------------------------
# 组装事实
# ---------------------------------------------------------------------------


def build_scope(repo: str, base: str | None, staged: bool) -> dict[str, Any]:
    if base and staged:
        raise GitError("--base 与 --staged 不能同时使用")
    if base:
        diff_args = ["diff", "--no-renames", base + "...HEAD"]
        label = "committed diff: %s...HEAD" % base
    elif staged:
        diff_args = ["diff", "--no-renames", "--cached"]
        label = "index vs HEAD（--staged）"
    else:
        diff_args = ["diff", "--no-renames", "HEAD"]
        label = "working tree vs HEAD"
    return {"label": label, "diff_args": diff_args, "base": base, "staged": staged}


def collect_facts(
    repo: str,
    base: str | None,
    staged: bool,
    include_status: bool,
    max_findings: int,
    layers: dict[str, int],
) -> dict[str, Any]:
    ensure_repository(repo)
    scope = build_scope(repo, base, staged)

    name_status = parse_name_status(run_git(repo, scope["diff_args"] + ["--name-status"]))
    numstat = parse_numstat(run_git(repo, scope["diff_args"] + ["--numstat"]))

    files: list[dict[str, Any]] = []
    known: dict[str, dict[str, Any]] = {}
    for entry in name_status:
        added, deleted, binary = numstat.get(entry["path"], (0, 0, False))
        record = {
            "path": entry["path"],
            "status": entry["status"],
            "raw_status": entry["raw_status"],
            "additions": added,
            "deletions": deleted,
            "binary": binary,
            "untracked": False,
        }
        files.append(record)
        known[entry["path"]] = record

    if include_status:
        for path in untracked_files(repo):
            if path in known:
                continue
            try:
                with open(os.path.join(repo, *path.split("/")), "rb") as handle:
                    blob = handle.read()
            except OSError:
                blob = b""
            binary = b"\x00" in blob
            additions = 0 if binary else len(blob.decode("utf-8", "replace").splitlines())
            record = {
                "path": path,
                "status": "A",
                "raw_status": "??",
                "additions": additions,
                "deletions": 0,
                "binary": binary,
                "untracked": True,
            }
            files.append(record)
            known[path] = record

    files.sort(key=lambda item: item["path"])

    diff_text = run_git(
        repo,
        scope["diff_args"] + ["--unified=0", "--no-color", "--no-ext-diff"],
        allow_failure=True,
    )
    added_lines = parse_added_lines(diff_text)
    if include_status:
        untracked_sources = [
            item["path"] for item in files if item["untracked"] and is_source_file(item["path"])
        ]
        added_lines.extend(untracked_added_lines(repo, untracked_sources))

    findings: list[dict[str, Any]] = []
    for item in added_lines:
        findings.extend(scan_line(item["file"], item["line"], item["text"]))
    findings.extend(scan_line_pairs(added_lines))
    deduped: dict[tuple[str, int, str], dict[str, Any]] = {}
    for finding in findings:
        deduped.setdefault((finding["file"], finding["line"], finding["kind"]), finding)
    findings = list(deduped.values())
    findings.sort(key=lambda f: (SEVERITY_ORDER.get(f["severity"], 9), f["file"], f["line"]))
    truncated = len(findings) > max_findings
    findings = findings[:max_findings]

    tests = evaluate_test_coverage(files)
    dependencies = scan_go_dependencies(repo, files, layers)

    by_severity: dict[str, int] = {}
    for finding in findings:
        by_severity[finding["severity"]] = by_severity.get(finding["severity"], 0) + 1

    return {
        "schema_version": SCHEMA_VERSION,
        "tool": "review_facts.py",
        "generated_at": _dt.datetime.now(_dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "repo": os.path.abspath(repo),
        "scope": scope,
        "summary": {
            "files": len(files),
            "additions": sum(item["additions"] for item in files if not item["binary"]),
            "deletions": sum(item["deletions"] for item in files if not item["binary"]),
            "binary_files": sum(1 for item in files if item["binary"]),
            "untracked_files": sum(1 for item in files if item["untracked"]),
            "added_lines_scanned": len(added_lines),
            "tests_touched": tests["tests_touched"],
            "source_files_without_tests": len(tests["source_files_without_tests"]),
            "suspected_reverse_dependencies": len(dependencies["suspected_reverse"]),
            "findings": len(findings),
            "findings_by_severity": by_severity,
            "findings_truncated": truncated,
            "max_findings": max_findings,
        },
        "files": files,
        "tests": tests,
        "findings": findings,
        "go_dependencies": dependencies,
    }


# ---------------------------------------------------------------------------
# 渲染
# ---------------------------------------------------------------------------

SEVERITY_LABELS = {
    "critical": "critical（必须修）",
    "major": "major（应该修）",
    "minor": "minor（可协商）",
    "info": "info（确认即可）",
}


def md_escape(value: Any) -> str:
    return str(value).replace("|", "\\|")


def render_markdown(facts: dict[str, Any]) -> str:
    summary = facts["summary"]
    scope = facts["scope"]
    lines: list[str] = []
    lines.append("# Code Review Facts")
    lines.append("")
    lines.append("- 仓库：`%s`" % facts["repo"])
    lines.append("- 范围：%s" % scope["label"])
    lines.append("- 生成时间：%s" % facts["generated_at"])
    lines.append(
        "- 概览：%d 个文件，+%d/-%d 行，扫描新增行 %d 条"
        % (
            summary["files"],
            summary["additions"],
            summary["deletions"],
            summary["added_lines_scanned"],
        )
    )
    lines.append("")

    lines.append("## 1. 变更清单")
    lines.append("")
    if not facts["files"]:
        lines.append("_当前范围内没有变更文件。_")
    else:
        lines.append("| 文件 | 状态 | + | - | 备注 |")
        lines.append("|---|---|---|---|---|")
        for item in facts["files"]:
            note = []
            if item["binary"]:
                note.append("binary")
            if item["untracked"]:
                note.append("untracked")
            if is_test_file(item["path"]):
                note.append("test")
            lines.append(
                "| `%s` | %s | %d | %d | %s |"
                % (
                    md_escape(item["path"]),
                    md_escape(item["raw_status"]),
                    item["additions"],
                    item["deletions"],
                    ", ".join(note) or "-",
                )
            )
    lines.append("")

    tests = facts["tests"]
    lines.append("## 2. 测试伴随")
    lines.append("")
    if not tests["changed_source_files"]:
        lines.append("_本次变更没有非测试源码文件，无需判定测试伴随。_")
    elif not tests["tests_touched"]:
        lines.append("- 本次变更**未包含任何测试文件**。")
    else:
        lines.append(
            "- 变更包含 %d 个测试文件：%s"
            % (
                len(tests["changed_test_files"]),
                "、".join("`%s`" % p for p in tests["changed_test_files"]),
            )
        )
    for item in tests["source_files_without_tests"]:
        lines.append("- 未配对测试：`%s`（%s）" % (item["source"], item["hint"]))
    lines.append("")
    lines.append(
        "> 配对是启发式（`_test.go`、`test_*.py`、`*.test.*`、`tests/` 目录）；"
        "未配对不等于没有测试，需人工确认。"
    )
    lines.append("")

    lines.append("## 3. 新增行风险扫描")
    lines.append("")
    if not facts["findings"]:
        lines.append("_没有命中扫描规则。规则只覆盖常见模式，不替代人工判断。_")
    else:
        lines.append("| 级别 | 类型 | 位置 | 说明 |")
        lines.append("|---|---|---|---|")
        for finding in facts["findings"]:
            lines.append(
                "| %s | %s | `%s:%d` | %s |"
                % (
                    SEVERITY_LABELS.get(finding["severity"], finding["severity"]),
                    md_escape(finding["kind"]),
                    md_escape(finding["file"]),
                    finding["line"],
                    md_escape(finding["detail"]),
                )
            )
        if summary["findings_truncated"]:
            lines.append("")
            lines.append(
                "> 发现数超过 `--max-findings=%d`，已截断；需要全量请调大上限后重跑。"
                % summary["max_findings"]
            )
        lines.append("")
        lines.append("> 疑似秘密只输出长度，不回显原值；请用 `git diff` 自行核对是否误报。")
    lines.append("")

    deps = facts["go_dependencies"]
    lines.append("## 4. Go 内部依赖方向")
    lines.append("")
    if not deps["edges"] and deps.get("note"):
        lines.append("_%s。_" % deps["note"])
    else:
        if deps.get("module"):
            lines.append("- module：`%s`" % deps["module"])
        lines.append(
            "- 扫描 %d 个 Go 文件（跳过 %d 个测试文件）"
            % (deps["scanned_files"], deps["test_files_skipped"])
        )
        lines.append("")
        lines.append("| 引用方包 | 被引用内部包 | 层级 | 文件数 | 判定 |")
        lines.append("|---|---|---|---|---|")
        for edge in deps["edges"]:
            verdict = "**疑似低层反向依赖**" if edge["suspected_reverse"] else "ok"
            lines.append(
                "| `%s` | `%s` | %s → %s | %d | %s |"
                % (
                    md_escape(edge["importer"]),
                    md_escape(edge["imported"]),
                    edge["importer_layer"],
                    edge["imported_layer"],
                    len(edge["files"]),
                    verdict,
                )
            )
        lines.append("")
        if deps["suspected_reverse"]:
            lines.append("疑似反向依赖（低层包 import 高层包，需人工确认是否设计允许）：")
            for edge in deps["suspected_reverse"]:
                lines.append(
                    "- `%s`（层级 %d）→ `%s`（层级 %d）"
                    % (
                        edge["importer"],
                        edge["importer_layer"],
                        edge["imported"],
                        edge["imported_layer"],
                    )
                )
        else:
            lines.append("未发现“低层 import 高层”的疑似反向依赖。")
        lines.append("")
        lines.append(
            "> 层级来自默认表（contract/protocol/dto/internal=0，store=1，session=2，"
            "application=3，backend/engine/tool=4，wiring/gui/tui/e2e=5，其余=3），"
            "可用 `--layer-order name=rank,...` 覆盖。"
        )
    lines.append("")

    lines.append("## 5. 建议下一步")
    lines.append("")
    lines.append("1. 按 `references/review-playbook.md` 的清单把上面的**事实**转成**结论**（严重级别 + 是否阻塞合入）。")
    lines.append("2. 对每个 `source_files_without_tests` 条目确认是“不需要测试”还是“漏测”。")
    lines.append("3. 对 `possible-secret` 逐条确认；命中即视为阻塞，并要求从历史中轮换密钥。")
    lines.append("4. 反向依赖若来自架构决策，要求作者给出设计依据，而不是只改 import。")
    lines.append("")
    return "\n".join(lines)


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="review_facts.py",
        description="收集代码审查所需的确定性事实（diff 统计、测试伴随、风险扫描、Go 依赖方向）。",
        epilog=(
            "示例：\n"
            "  python scripts/review_facts.py collect\n"
            "  python scripts/review_facts.py collect --base origin/main --json\n"
            "  python scripts/review_facts.py collect --staged --max-findings 50\n"
            "\n判定口径与反馈写法见 references/review-playbook.md。"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    sub = parser.add_subparsers(dest="command", metavar="command")

    collect = sub.add_parser(
        "collect",
        help="收集当前变更的审查事实",
        description="在目标仓库中读取 git diff，并输出 markdown（默认）或 JSON 事实报告。",
    )
    collect.add_argument(
        "--repo",
        default=".",
        help="目标仓库目录（默认当前目录）",
    )
    collect.add_argument(
        "--base",
        default=None,
        help="以 REF...HEAD 的已提交变更作为审查范围（例如 origin/main）",
    )
    collect.add_argument(
        "--staged",
        action="store_true",
        help="只审查暂存区（git diff --cached）",
    )
    collect.add_argument(
        "--status",
        action="store_true",
        help="额外纳入未跟踪文件（git status 的 ?? 项），其内容按全新增行扫描",
    )
    collect.add_argument(
        "--json",
        action="store_true",
        help="输出 JSON（默认输出 markdown）",
    )
    collect.add_argument(
        "--max-findings",
        type=int,
        default=200,
        metavar="N",
        help="新增行扫描最多输出的发现数（默认 200）",
    )
    collect.add_argument(
        "--layer-order",
        default=None,
        metavar="name=rank,...",
        help="覆盖 Go 依赖层级表，例如 contract=0,store=1,backend=4",
    )
    return parser


def main(argv: list[str]) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    if args.command != "collect":
        parser.print_help()
        return 2
    try:
        layers = parse_layer_order(args.layer_order)
    except ValueError as exc:
        print("参数错误：%s" % exc, file=sys.stderr)
        return 2
    try:
        facts = collect_facts(
            repo=args.repo,
            base=args.base,
            staged=args.staged,
            include_status=args.status,
            max_findings=max(1, args.max_findings),
            layers=layers,
        )
    except GitMissing as exc:
        print("错误：%s" % exc, file=sys.stderr)
        return 3
    except GitError as exc:
        print("错误：%s" % exc, file=sys.stderr)
        return 2
    except ValueError as exc:
        print("错误：%s" % exc, file=sys.stderr)
        return 2

    if args.json:
        # JSON 是机器可读契约：固定 UTF-8，避免 Windows 管道回落到 GBK。
        payload = json.dumps(facts, ensure_ascii=False, indent=2).encode("utf-8")
        sys.stdout.buffer.write(payload + b"\n")
        sys.stdout.buffer.flush()
    else:
        print(render_markdown(facts))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
