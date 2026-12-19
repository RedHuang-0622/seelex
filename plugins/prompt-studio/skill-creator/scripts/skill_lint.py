#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Seelex skill_lint.py —— Skill 目录静态校验 CLI（仅标准库）。

把「技能写得对不对」从口头约定变成可执行门禁，检查四类事实：
  1. front matter 契约：name 命名、description 非空且长度合理、runtime 合法；
  2. 能力声明自洽：runtime=cli 的 entry 存在且被正文引用、requires 非空；
     runtime=external 的 requires 非空；runtime=prompt 不引用可执行资源；
  3. 正文引用的技能资源（scripts/helpers/references/agents/lib/templates/assets/...）
     是否真的落盘（解析顺序：本技能目录 → 上级插件目录 → 再向上若干层）；
  4. 目录体积与文件数统计（默认排除 .git/__pycache__/.DS_Store 等噪声）。

用法：
  python scripts/skill_lint.py lint <skill-dir> [--json]
  python scripts/skill_lint.py --help
退出码：
  0 = 无 error（warning 不影响退出码）
  1 = 存在 error（违规）
  2 = 参数错误、目录或文件读取失败
"""
from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

NAME_RE = re.compile(r"^[a-z0-9][a-z0-9_-]*$")
RUNTIMES = ("native", "cli", "external", "prompt")

DESCRIPTION_MIN_CHARS = 20
DESCRIPTION_MAX_CHARS = 1024
SKILL_MD_IDEAL_LINES = 500
MAX_FILE_COUNT = 400
MAX_TOTAL_BYTES = 8 * 1024 * 1024
MAX_SINGLE_FILE_BYTES = 2 * 1024 * 1024

EXCLUDED_DIRS = {".git", "__pycache__", ".pytest_cache", ".mypy_cache", ".idea", ".vscode"}
EXCLUDED_FILES = {".DS_Store", "Thumbs.db"}

# 与 e2e/skill_capability_gate_test.go 保持同一份资源目录词表：
# 只有这些前缀下的文件才算「技能自己的资源」，从而不会被目标项目示例误伤。
RESOURCE_DIRS = ("scripts", "helpers", "references", "agents", "lib", "eval-viewer", "templates", "assets")
RESOURCE_REF = re.compile(
    r"(?:^|/)(?:" + "|".join(RESOURCE_DIRS) + r")/[^\s`<>${}*|~]+\.(?:py|sh|ps1|js|mjs|cjs|ts|md)$"
)
EXECUTABLE_REF = re.compile(r"\.(?:py|sh|ps1|js|mjs|cjs|ts)$")
CODE_SPAN = re.compile(r"`([^`\n]+)`")


def issue(rule: str, message: str, line: int | None = None) -> dict:
    item = {"rule": rule, "message": message}
    if line is not None:
        item["line"] = line
    return item


def split_front_matter(text: str) -> tuple[str | None, str, str | None]:
    """切出 YAML front matter；返回 (front matter 文本, 正文, 错误说明)。"""
    text = text.lstrip("\ufeff").replace("\r\n", "\n").replace("\r", "\n")
    if not text.startswith("---\n"):
        return None, text, "缺少 YAML front matter（文件必须以 `---` 行开头）"
    rest = text[len("---\n"):]
    lines = rest.split("\n")
    for index, line in enumerate(lines):
        if line.strip() == "---":
            return "\n".join(lines[:index]), "\n".join(lines[index + 1:]), None
    return None, text, "front matter 未闭合（缺少结束的 `---` 行）"


def _unquote(value: str) -> str:
    value = value.strip()
    if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
        return value[1:-1]
    return value


def _split_inline_list(value: str) -> list[str]:
    inner = value[1:-1].strip()
    if not inner:
        return []
    return [part for part in (_unquote(item.strip()) for item in inner.split(",")) if part]


def parse_yaml_subset(raw: str) -> dict:
    """解析技能 front matter 用到的 YAML 子集（标量、行内列表、块列表、块标量）。

    只取顶层键；嵌套映射（如 metadata:）整体跳过——门禁与加载器都不消费它们。
    """
    data: dict = {}
    lines = raw.split("\n")
    index = 0
    while index < len(lines):
        line = lines[index]
        if not line.strip() or line.lstrip().startswith("#"):
            index += 1
            continue
        if line[0] in " \t":
            index += 1  # 上一键的嵌套内容
            continue
        if ":" not in line:
            index += 1
            continue

        key, _, value = line.partition(":")
        key = key.strip()
        value = value.strip()

        if value in ("|", ">", "|-", ">-", "|+", ">+"):
            block: list[str] = []
            index += 1
            while index < len(lines) and (not lines[index].strip() or lines[index][:1] in " \t"):
                block.append(lines[index])
                index += 1
            if value.startswith(">"):
                data[key] = " ".join(part.strip() for part in block).strip()
            else:
                data[key] = "\n".join(part[2:] if part[:2] == "  " else part for part in block).strip("\n")
            continue

        if value.startswith("[") and value.endswith("]"):
            data[key] = _split_inline_list(value)
            index += 1
            continue

        if not value:
            items: list[str] = []
            lookahead = index + 1
            while lookahead < len(lines):
                nxt = lines[lookahead]
                if not nxt.strip():
                    lookahead += 1
                    continue
                stripped = nxt.lstrip()
                if nxt[:1] in " \t" and stripped.startswith("- "):
                    items.append(_unquote(stripped[2:]))
                    lookahead += 1
                    continue
                break
            if items:
                data[key] = items
                index = lookahead
                continue
            data[key] = ""
            index += 1
            continue

        data[key] = _unquote(value)
        index += 1
    return data


def as_list(value) -> list[str]:
    if value is None:
        return []
    if isinstance(value, list):
        return [str(item).strip() for item in value if str(item).strip()]
    text = str(value).strip()
    return [text] if text else []


def clean_ref(ref: str) -> str:
    ref = ref.strip().replace("\\", "/")
    while ref.startswith("./"):
        ref = ref[2:]
    return ref


def code_span_tokens(body: str) -> list[str]:
    """抽取反引号代码段里的路径候选（跨平台、去重、保序）。"""
    seen: set[str] = set()
    tokens: list[str] = []
    for match in CODE_SPAN.finditer(body):
        for token in match.group(1).split():
            token = clean_ref(token.strip("\"'(),;:"))
            if token and token not in seen:
                seen.add(token)
                tokens.append(token)
    return tokens


def resolve_resource(skill_dir: Path, ref: str) -> tuple[Path | None, bool]:
    """按 skill → 插件 → 上层目录解析资源；返回 (路径, 是否位于技能目录内)。"""
    base = skill_dir.resolve()
    for _ in range(4):
        candidate = base / Path(ref)
        if candidate.is_file():
            return candidate, candidate.resolve().is_relative_to(skill_dir.resolve())
        if base.parent == base:
            break
        base = base.parent
    return None, False


def collect_stats(skill_dir: Path) -> dict:
    file_count = 0
    total_bytes = 0
    by_dir: dict[str, dict] = {}
    largest: list[dict] = []
    skill_md_lines = 0

    for path in sorted(skill_dir.rglob("*")):
        if path.is_dir():
            continue
        rel = path.relative_to(skill_dir)
        parts = rel.parts
        if any(part in EXCLUDED_DIRS for part in parts) or rel.name in EXCLUDED_FILES:
            continue
        try:
            size = path.stat().st_size
        except OSError:
            continue
        file_count += 1
        total_bytes += size
        bucket = rel.parts[0] if len(rel.parts) > 1 else "(root)"
        entry = by_dir.setdefault(bucket, {"files": 0, "bytes": 0})
        entry["files"] += 1
        entry["bytes"] += size
        largest.append({"path": rel.as_posix(), "bytes": size})
        if rel.as_posix().lower() == "skill.md":
            try:
                skill_md_lines = len(path.read_text(encoding="utf-8", errors="replace").splitlines())
            except OSError:
                skill_md_lines = 0

    largest.sort(key=lambda item: item["bytes"], reverse=True)
    return {
        "file_count": file_count,
        "total_bytes": total_bytes,
        "skill_md_lines": skill_md_lines,
        "by_dir": {key: by_dir[key] for key in sorted(by_dir)},
        "largest": largest[:5],
    }


def human_bytes(value: int) -> str:
    if value < 1024:
        return f"{value} B"
    if value < 1024 * 1024:
        return f"{value / 1024:.1f} KiB"
    return f"{value / (1024 * 1024):.1f} MiB"


def lint_skill(skill_dir: Path) -> dict:
    errors: list[dict] = []
    warnings: list[dict] = []
    stats = collect_stats(skill_dir)

    report = {
        "skill": skill_dir.name,
        "path": str(skill_dir.resolve()),
        "name": "",
        "runtime": "",
        "ok": False,
        "error_count": 0,
        "warning_count": 0,
        "errors": errors,
        "warnings": warnings,
        "stats": stats,
    }

    if not skill_dir.is_dir():
        errors.append(issue("not-a-directory", f"技能目录不存在或不是目录：{skill_dir}"))
        report["error_count"] = len(errors)
        report["warning_count"] = len(warnings)
        return report

    skill_md = skill_dir / "SKILL.md"
    if not skill_md.is_file():
        errors.append(issue("missing-skill-md", "技能目录下没有 SKILL.md"))
        report["warning_count"] = len(warnings)
        report["error_count"] = len(errors)
        return report
    try:
        text = skill_md.read_text(encoding="utf-8", errors="replace")
    except OSError as exc:
        errors.append(issue("unreadable-skill-md", f"读取 SKILL.md 失败：{exc}"))
        report["error_count"] = len(errors)
        report["warning_count"] = len(warnings)
        return report

    fm_raw, body, fm_error = split_front_matter(text)
    if fm_error:
        errors.append(issue("front-matter", fm_error, 1))
        fm: dict = {}
    else:
        fm = parse_yaml_subset(fm_raw or "")

    name = str(fm.get("name", "")).strip()
    report["name"] = name
    if not name:
        errors.append(issue("missing-name", "front matter 缺少 name"))
    elif not NAME_RE.match(name):
        errors.append(issue(
            "invalid-name",
            f"name={name!r} 不符合 ^[a-z0-9][a-z0-9_-]*$（小写字母/数字开头，只含小写字母、数字、_、-）",
        ))
    elif name != skill_dir.resolve().name:
        errors.append(issue(
            "name-dir-mismatch",
            f"name={name!r} 与目录名 {skill_dir.resolve().name!r} 不一致（安装后按目录名寻址）",
        ))

    description = str(fm.get("description", "")).strip()
    if not description:
        errors.append(issue("missing-description", "front matter 缺少 description（它决定技能何时被触发）"))
    else:
        if len(description) < DESCRIPTION_MIN_CHARS:
            errors.append(issue(
                "description-too-short",
                f"description 只有 {len(description)} 字符（下限 {DESCRIPTION_MIN_CHARS}）：写清做什么 + 何时用",
            ))
        if len(description) > DESCRIPTION_MAX_CHARS:
            errors.append(issue(
                "description-too-long",
                f"description 有 {len(description)} 字符（上限 {DESCRIPTION_MAX_CHARS}）：移到正文，保留触发线索",
            ))

    runtime = str(fm.get("runtime", "")).strip()
    report["runtime"] = runtime
    requires = as_list(fm.get("requires"))
    entry = clean_ref(str(fm.get("entry", "")))

    if not runtime:
        errors.append(issue("missing-runtime", "缺少 runtime 声明：必须是 native|cli|external|prompt"))
    elif runtime not in RUNTIMES:
        errors.append(issue("unknown-runtime", f"未知 runtime={runtime!r}：必须是 native|cli|external|prompt"))
    elif runtime == "cli":
        if not entry:
            errors.append(issue("missing-entry", "runtime=cli 必须声明 entry（相对技能目录的脚本路径）"))
        else:
            entry_path = skill_dir / Path(entry)
            if not entry_path.is_file():
                errors.append(issue("entry-not-found", f"runtime=cli 的 entry 不存在：{entry}"))
            if entry not in body and Path(entry).name not in body:
                errors.append(issue(
                    "entry-not-referenced",
                    f"entry {entry!r} 没有被正文引用（孤儿入口：模型不知道何时调用它）",
                ))
        if not requires:
            errors.append(issue("missing-requires", "runtime=cli 必须声明 requires（解释器/外部依赖）"))
    elif runtime == "external":
        if not requires:
            errors.append(issue("missing-requires", "runtime=external 必须声明 requires（外部 CLI/MCP 名）"))

    tokens = code_span_tokens(body)
    for token in tokens:
        if not RESOURCE_REF.match(token):
            continue
        if runtime == "prompt" and EXECUTABLE_REF.search(token):
            errors.append(issue(
                "prompt-executable-ref",
                f"runtime=prompt 的技能不得引用可执行资源 {token!r}：要么补 cli 声明，要么删掉执行承诺",
            ))
        resolved, inside = resolve_resource(skill_dir, token)
        if resolved is None:
            errors.append(issue(
                "resource-missing",
                f"正文引用的资源不存在：{token}（按技能目录 → 上级目录解析）",
            ))
        elif not inside:
            warnings.append(issue(
                "resource-outside-skill",
                f"正文引用的资源 {token} 落在技能目录之外（{resolved}）：技能应自包含，否则分发后断链",
            ))

    if not body.strip():
        errors.append(issue("empty-body", "SKILL.md 正文为空：技能没有可执行的方法说明"))

    if stats["skill_md_lines"] > SKILL_MD_IDEAL_LINES:
        warnings.append(issue(
            "skill-md-too-long",
            f"SKILL.md 有 {stats['skill_md_lines']} 行（建议 <={SKILL_MD_IDEAL_LINES}）：把细节下沉到 references/",
        ))
    if stats["file_count"] > MAX_FILE_COUNT:
        warnings.append(issue(
            "too-many-files",
            f"技能目录有 {stats['file_count']} 个文件（建议 <={MAX_FILE_COUNT}）：确认没有把缓存/产物打进来",
        ))
    if stats["total_bytes"] > MAX_TOTAL_BYTES:
        warnings.append(issue(
            "too-large",
            f"技能目录 {human_bytes(stats['total_bytes'])}（建议 <={human_bytes(MAX_TOTAL_BYTES)}）：大资产应按需加载或外置",
        ))
    for item in stats["largest"]:
        if item["bytes"] > MAX_SINGLE_FILE_BYTES:
            warnings.append(issue(
                "oversized-file",
                f"{item['path']} 有 {human_bytes(item['bytes'])}（建议 <= {human_bytes(MAX_SINGLE_FILE_BYTES)}）",
            ))
            break

    report["error_count"] = len(errors)
    report["warning_count"] = len(warnings)
    report["ok"] = not errors
    return report


def render_human(report: dict) -> str:
    stats = report["stats"]
    lines = [
        f"[skill_lint] {report['path']}",
        f"  name={report['name'] or '(missing)'} runtime={report['runtime'] or '(missing)'} "
        f"files={stats['file_count']} size={human_bytes(stats['total_bytes'])} "
        f"SKILL.md={stats['skill_md_lines']} lines",
    ]
    if stats["largest"]:
        top = ", ".join(f"{item['path']} {human_bytes(item['bytes'])}" for item in stats["largest"][:5])
        lines.append(f"  largest: {top}")
    for item in report["errors"]:
        location = f" L{item['line']}" if "line" in item else ""
        lines.append(f"  ERROR{location} [{item['rule']}] {item['message']}")
    for item in report["warnings"]:
        location = f" L{item['line']}" if "line" in item else ""
        lines.append(f"  WARN {location} [{item['rule']}] {item['message']}")
    verdict = "PASS" if report["ok"] else "FAIL"
    lines.append(
        f"  {verdict}: {report['error_count']} error(s), {report['warning_count']} warning(s)"
    )
    return "\n".join(lines)


def compile_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="skill_lint.py",
        description="Seelex Skill 目录静态校验：front matter 契约、能力声明、悬空资源引用、体积统计。",
        epilog=(
            "示例：\n"
            "  python scripts/skill_lint.py lint ./my-skill\n"
            "  python scripts/skill_lint.py lint ./my-skill --json"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    subparsers = parser.add_subparsers(dest="command", metavar="<command>")
    lint = subparsers.add_parser(
        "lint",
        help="校验一个技能目录",
        description="校验 <skill-dir>/SKILL.md 的 front matter、能力声明与正文资源引用。",
    )
    lint.add_argument("skill_dir", help="技能目录（必须包含 SKILL.md）")
    lint.add_argument("--json", action="store_true", help="以 JSON 输出报告")
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = compile_parser()
    args = parser.parse_args(argv)
    if args.command != "lint":
        parser.print_help(sys.stderr)
        return 2

    skill_dir = Path(args.skill_dir)
    if not skill_dir.is_dir():
        sys.stderr.write(f"skill_lint: 技能目录不存在：{skill_dir}\n")
        return 2

    report = lint_skill(skill_dir)
    if args.json:
        sys.stdout.write(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    else:
        print(render_human(report))
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
