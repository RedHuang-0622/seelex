#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""docs/ 文档卫生门禁与历史工作包归档预演脚本（只读，不移动或删除任何文件）。

用法：
  python scripts/check_docs_hygiene.py --check
  python scripts/check_docs_hygiene.py --plan-archive
  python scripts/check_docs_hygiene.py --check --today 2026-11-25
"""

from __future__ import annotations

import argparse
import datetime as dt
import pathlib
import re
import sys
import urllib.parse
from dataclasses import dataclass, field
from typing import Optional

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent

ALLOWED_ROOT_FILES = {"README.md"}
ALLOWED_ROOT_DIRS = {
    "arch",
    "gui",
    "product",
    "research",
    "test",
    "devlog",
    "thesis",
    "archive",
}
DATED_DIR_RE = re.compile(r"^(\d{4}-\d{2}-\d{2})-(.+)$")
DATED_REF_RE = re.compile(r"(?:docs/)?(\d{4}-\d{2}-\d{2}-[A-Za-z0-9_.-]+)(?:/([A-Za-z0-9_./-]+))?")
MD_LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)]+)\)")
INLINE_CODE_RE = re.compile(r"`[^`]*`")
STATUS_LINE_RE = re.compile(r"(?i)^(?:>\s*)?(?:\*\*)?(?:status|状态)(?:\*\*)?\s*[:：]")

LINK_CHECK_SUBDIRS = ("arch", "gui", "product", "research", "test")
EXTERNAL_SCHEMES = (
    "http://",
    "https://",
    "mailto:",
    "tel:",
    "data:",
    "javascript:",
    "file://",
    "conversation://",
)
LARGE_LOG_BYTES = 100 * 1024


@dataclass
class CheckResult:
    """门禁检查结果聚合。"""

    root_errors: list[str] = field(default_factory=list)
    broken_links: list[str] = field(default_factory=list)
    arch_status_errors: list[str] = field(default_factory=list)
    binary_junk: list[str] = field(default_factory=list)
    quota_warnings: list[str] = field(default_factory=list)
    quota_errors: list[str] = field(default_factory=list)
    stale_packages: list[str] = field(default_factory=list)
    total_dated_packages: int = 0
    active_packages: list[str] = field(default_factory=list)
    scanned_md_files: int = 0

    @property
    def has_errors(self) -> bool:
        return bool(
            self.root_errors
            or self.broken_links
            or self.arch_status_errors
            or self.binary_junk
            or self.quota_errors
        )


def parse_pkg_date(name: str) -> Optional[dt.date]:
    """从 YYYY-MM-DD-topic 目录名提取日期。"""
    m = DATED_DIR_RE.match(name)
    if not m:
        return None
    try:
        return dt.date.fromisoformat(m.group(1))
    except ValueError:
        return None


def iter_dated_packages(docs_dir: pathlib.Path) -> list[pathlib.Path]:
    """返回 docs/ 顶层所有 YYYY-MM-DD-* 目录（按名称排序）。"""
    if not docs_dir.is_dir():
        return []
    pkgs = []
    for entry in sorted(docs_dir.iterdir(), key=lambda p: p.name):
        if entry.is_dir() and parse_pkg_date(entry.name) is not None:
            pkgs.append(entry)
    return pkgs


def check_root_allowlist(docs_dir: pathlib.Path) -> list[str]:
    """检查 docs/ 根目录是否存在违规散落文件或未登记目录。"""
    errors: list[str] = []
    if not docs_dir.is_dir():
        return [f"docs directory missing: {docs_dir}"]
    for entry in sorted(docs_dir.iterdir(), key=lambda p: p.name):
        if entry.is_file():
            if entry.name not in ALLOWED_ROOT_FILES:
                errors.append(f"docs/{entry.name} (disallowed file in docs/ root)")
        elif entry.is_dir():
            if entry.name not in ALLOWED_ROOT_DIRS and parse_pkg_date(entry.name) is None:
                errors.append(f"docs/{entry.name}/ (disallowed directory in docs/ root)")
    return errors


def _clean_link_target(raw: str) -> str:
    """剥离 Markdown 链接目标的尖括号、可选 title、query 与 fragment。"""
    s = raw.strip()
    if s.startswith("<"):
        end = s.find(">")
        if end != -1:
            s = s[1:end].strip()
    else:
        # 去掉可选 title: path "title" 或 path 'title'
        parts = s.split()
        if parts:
            s = parts[0]
    return s


def _is_relative_file_target(target: str) -> bool:
    """判断链接目标是否为需要校验可达性的本地相对路径。"""
    if not target or target.startswith("#"):
        return False
    lower = target.lower()
    if any(lower.startswith(scheme) for scheme in EXTERNAL_SCHEMES):
        return False
    # 排除模板占位符或通配符
    if any(ch in target for ch in ("*", "{", "}", "<", ">", "$")):
        return False
    return True


def find_broken_links_in_file(md_file: pathlib.Path, repo_root: pathlib.Path) -> list[str]:
    """扫描单个 Markdown 文件内的失效相对链接，返回 `relpath:line -> target` 列表。"""
    broken: list[str] = []
    try:
        text = md_file.read_text(encoding="utf-8", errors="replace")
    except OSError as exc:
        rel = md_file.relative_to(repo_root).as_posix()
        return [f"{rel}:1 -> <read error: {exc}>"]

    rel_md = md_file.relative_to(repo_root).as_posix()
    in_fence = False
    fence_marker = ""

    for lineno, line in enumerate(text.splitlines(), start=1):
        stripped = line.lstrip()
        if stripped.startswith("```") or stripped.startswith("~~~"):
            marker = stripped[:3]
            if not in_fence:
                in_fence = True
                fence_marker = marker
            elif stripped.startswith(fence_marker):
                in_fence = False
                fence_marker = ""
            continue
        if in_fence:
            continue

        # 去掉行内代码再匹配链接，避免示例代码字面量误报
        scrubbed = INLINE_CODE_RE.sub("", line)
        for match in MD_LINK_RE.finditer(scrubbed):
            raw_target = _clean_link_target(match.group(1))
            if not _is_relative_file_target(raw_target):
                continue

            path_part = raw_target.split("#", 1)[0].split("?", 1)[0]
            if not path_part:
                continue
            path_part = urllib.parse.unquote(path_part)

            # 仓库内部分绝对风格路径（如 /docs/...）视为错误或相对解析
            if path_part.startswith("/"):
                candidate = (repo_root / path_part.lstrip("/")).resolve()
            else:
                candidate = (md_file.parent / path_part).resolve()

            if not candidate.exists():
                broken.append(f"{rel_md}:{lineno} -> {raw_target}")

    return broken


def parse_yaml_front_matter(lines: list[str]) -> Optional[dict[str, str]]:
    """解析文件开头的简单 YAML front matter（仅提取顶层 key: value）。"""
    if not lines or lines[0].strip() != "---":
        return None
    end_idx = None
    for i in range(1, min(len(lines), 40)):
        if lines[i].strip() == "---":
            end_idx = i
            break
    if end_idx is None:
        return None
    data: dict[str, str] = {}
    for line in lines[1:end_idx]:
        if ":" in line and not line.startswith((" ", "\t", "-")):
            k, v = line.split(":", 1)
            data[k.strip().lower()] = v.strip().strip('"').strip("'")
    return data


def check_arch_status_headers(arch_dir: pathlib.Path, repo_root: pathlib.Path) -> list[str]:
    """检查 docs/arch/*.md（除 README.md）是否具备状态声明。"""
    errors: list[str] = []
    if not arch_dir.is_dir():
        return errors

    for md_file in sorted(arch_dir.glob("*.md")):
        if md_file.name == "README.md":
            continue
        rel = md_file.relative_to(repo_root).as_posix()
        lines = md_file.read_text(encoding="utf-8", errors="replace").splitlines()
        fm = parse_yaml_front_matter(lines)

        has_status = False
        if fm is not None and fm.get("status"):
            has_status = True
            status_val = fm["status"].lower()
            if status_val in ("superseded", "retired"):
                sup_by = fm.get("superseded_by", "")
                if not sup_by:
                    errors.append(f"{rel}: status={status_val} missing superseded_by")
                else:
                    target = (repo_root / sup_by) if sup_by.startswith("docs/") else (md_file.parent / sup_by)
                    if not target.exists():
                        errors.append(f"{rel}: superseded_by target not found -> {sup_by}")
        else:
            for line in lines[:25]:
                if STATUS_LINE_RE.match(line.strip()):
                    has_status = True
                    break

        if not has_status:
            errors.append(f"{rel}: missing status declaration (YAML `status:` or `> 状态：...`)")

    return errors


def check_binary_junk(docs_dir: pathlib.Path, repo_root: pathlib.Path) -> list[str]:
    """检查 docs/ 下是否存在 *.pyc 或超过 100KB 的 *.log 文件。"""
    junk: list[str] = []
    if not docs_dir.is_dir():
        return junk
    for path in sorted(docs_dir.rglob("*")):
        if not path.is_file():
            continue
        rel = path.relative_to(repo_root).as_posix()
        if path.suffix == ".pyc":
            junk.append(f"{rel} (compiled python bytecode)")
        elif path.suffix == ".log" and path.stat().st_size > LARGE_LOG_BYTES:
            kb = path.stat().st_size // 1024
            junk.append(f"{rel} (oversized log: {kb}KB > 100KB)")
    return junk


def run_checks(
    repo_root: pathlib.Path,
    today: dt.date,
    active_days: int = 30,
    quota_warn: int = 15,
    quota_error: int = 25,
) -> CheckResult:
    """执行全套 docs/ 只读门禁检查。"""
    result = CheckResult()
    docs_dir = repo_root / "docs"

    result.root_errors = check_root_allowlist(docs_dir)

    all_pkgs = iter_dated_packages(docs_dir)
    result.total_dated_packages = len(all_pkgs)

    active_pkg_paths: list[pathlib.Path] = []
    for pkg in all_pkgs:
        pkg_date = parse_pkg_date(pkg.name)
        assert pkg_date is not None
        age_days = (today - pkg_date).days
        if age_days <= active_days:
            active_pkg_paths.append(pkg)
            result.active_packages.append(pkg.name)
        else:
            result.stale_packages.append(pkg.name)

    if len(all_pkgs) > quota_error:
        result.quota_errors.append(
            f"docs/YYYY-MM-DD-* count is {len(all_pkgs)} (> error threshold {quota_error}); "
            f"{len(result.stale_packages)} packages are older than {active_days} days"
        )
    elif len(all_pkgs) > quota_warn:
        result.quota_warnings.append(
            f"docs/YYYY-MM-DD-* count is {len(all_pkgs)} (> warn threshold {quota_warn}); "
            f"{len(result.stale_packages)} packages are older than {active_days} days"
        )

    # 收集需要做断链检查的 Markdown 文件
    md_targets: list[pathlib.Path] = []
    docs_readme = docs_dir / "README.md"
    if docs_readme.is_file():
        md_targets.append(docs_readme)
    for sub in LINK_CHECK_SUBDIRS:
        sub_dir = docs_dir / sub
        if sub_dir.is_dir():
            md_targets.extend(sorted(sub_dir.rglob("*.md")))
    for pkg in active_pkg_paths:
        md_targets.extend(sorted(pkg.rglob("*.md")))

    # 去重并保持顺序
    seen: set[pathlib.Path] = set()
    unique_targets: list[pathlib.Path] = []
    for p in md_targets:
        if p not in seen:
            seen.add(p)
            unique_targets.append(p)

    result.scanned_md_files = len(unique_targets)
    for md_file in unique_targets:
        result.broken_links.extend(find_broken_links_in_file(md_file, repo_root))

    result.arch_status_errors = check_arch_status_headers(docs_dir / "arch", repo_root)
    result.binary_junk = check_binary_junk(docs_dir, repo_root)
    return result


def collect_live_references(repo_root: pathlib.Path) -> dict[str, dict[str, list[str]]]:
    """扫描 MEMORY.md、AGENTS.md、docs/README.md 中引用的日期工作包。

    返回 {pkg_name: {source_file: [cited_subpaths...]}}。
    """
    sources = ["AGENTS.md", "MEMORY.md", "docs/README.md"]
    refs: dict[str, dict[str, list[str]]] = {}
    for src in sources:
        path = repo_root / src
        if not path.is_file():
            continue
        text = path.read_text(encoding="utf-8", errors="replace")
        for m in DATED_REF_RE.finditer(text):
            pkg = m.group(1)
            sub = m.group(2) or ""
            pkg_refs = refs.setdefault(pkg, {})
            sub_list = pkg_refs.setdefault(src, [])
            full_ref = f"{pkg}/{sub}" if sub else pkg
            if full_ref not in sub_list:
                sub_list.append(full_ref)
    return refs


def _summarize_package(pkg_dir: pathlib.Path) -> tuple[str, str]:
    """从工作包中提取主标题与状态/摘要（只读）。"""
    candidates = [
        pkg_dir / "README.md",
        pkg_dir / "plan.md",
        pkg_dir / "design.md",
    ]
    md_files = sorted(pkg_dir.glob("*.md"))
    target = next((c for c in candidates if c.is_file()), md_files[0] if md_files else None)
    if target is None:
        return (pkg_dir.name, "no-markdown")

    lines = target.read_text(encoding="utf-8", errors="replace").splitlines()
    title = target.name
    status = "unmarked"
    for line in lines[:30]:
        s = line.strip()
        if s.startswith("# ") and title == target.name:
            title = s[2:].strip()
        elif STATUS_LINE_RE.match(s):
            status = s.lstrip("> ").strip()
            break
        elif s.startswith("status:"):
            status = s
            break
    return (title[:60], status[:50])


def build_archive_plan(
    repo_root: pathlib.Path,
    today: dt.date,
    active_days: int = 30,
) -> dict:
    """构建 156 个日期工作包的归档与权威升格 dry-run 方案（只读）。"""
    docs_dir = repo_root / "docs"
    all_pkgs = iter_dated_packages(docs_dir)
    live_refs = collect_live_references(repo_root)

    protected_authority: list[dict] = []
    readme_indexed_stale: list[dict] = []
    active_pkgs: list[dict] = []
    archive_candidates: list[dict] = []

    for pkg in all_pkgs:
        pkg_date = parse_pkg_date(pkg.name)
        assert pkg_date is not None
        age_days = (today - pkg_date).days
        month_bucket = pkg.name[:7]  # YYYY-MM
        citing = live_refs.get(pkg.name, {})
        cited_by_core = [k for k in ("AGENTS.md", "MEMORY.md") if k in citing]
        cited_by_readme = "docs/README.md" in citing
        title, status = _summarize_package(pkg)

        item = {
            "name": pkg.name,
            "date": pkg_date.isoformat(),
            "age_days": age_days,
            "month": month_bucket,
            "citing": citing,
            "title": title,
            "status": status,
            "target": f"docs/archive/{month_bucket}/{pkg.name}",
        }

        if cited_by_core:
            protected_authority.append(item)
        elif age_days <= active_days:
            active_pkgs.append(item)
        else:
            if cited_by_readme:
                readme_indexed_stale.append(item)
            archive_candidates.append(item)

    # 同时检查是否在 MEMORY.md / AGENTS.md 中存在指向已不存在包的悬空引用
    existing_names = {p.name for p in all_pkgs}
    dangling_core_refs: list[dict] = []
    for pkg_name, citing in sorted(live_refs.items()):
        for core_src in ("AGENTS.md", "MEMORY.md"):
            if core_src in citing and pkg_name not in existing_names:
                dangling_core_refs.append({
                    "pkg": pkg_name,
                    "source": core_src,
                    "refs": citing[core_src],
                })

    root_files = check_root_allowlist(docs_dir)
    junk = check_binary_junk(docs_dir, repo_root)

    return {
        "today": today.isoformat(),
        "active_days": active_days,
        "total_packages": len(all_pkgs),
        "protected_authority": protected_authority,
        "dangling_core_refs": dangling_core_refs,
        "readme_indexed_stale": readme_indexed_stale,
        "active_packages": active_pkgs,
        "archive_candidates": archive_candidates,
        "root_violations": root_files,
        "binary_junk": junk,
    }


def render_archive_index_preview(plan: dict) -> str:
    """生成 docs/archive/INDEX.md 预览草稿。"""
    lines = [
        "# 历史工作包归档索引（预览草稿）",
        "",
        f"> 生成日期：{plan['today']} | 归档候选：{len(plan['archive_candidates'])} 个 | "
        f"受保护活权威：{len(plan['protected_authority'])} 个 | 活跃保留：{len(plan['active_packages'])} 个",
        "",
        "## 按月份归档清单",
        "",
        "| 原工作包 | 日期 | 归档目标 | 标题 / 摘要 | 状态 |",
        "|---|---|---|---|---|",
    ]
    for item in plan["archive_candidates"]:
        title = item["title"].replace("|", "\\|")
        status = item["status"].replace("|", "\\|")
        lines.append(
            f"| `{item['name']}` | {item['date']} | `{item['target']}` | {title} | {status} |"
        )
    return "\n".join(lines) + "\n"


def print_check_report(result: CheckResult) -> None:
    """打印 --check 模式检查报告。"""
    print("=== docs/ Hygiene Check ===")
    print(
        f"Dated packages: {result.total_dated_packages} "
        f"(active <=30d: {len(result.active_packages)}, stale >30d: {len(result.stale_packages)})"
    )
    print(f"Markdown files scanned for links: {result.scanned_md_files}")

    if result.root_errors:
        print(f"\n[ERROR] Root allowlist violations ({len(result.root_errors)}):")
        for e in result.root_errors:
            print(f"  - {e}")

    if result.quota_errors:
        print(f"\n[ERROR] Active package quota exceeded ({len(result.quota_errors)}):")
        for e in result.quota_errors:
            print(f"  - {e}")
    elif result.quota_warnings:
        print(f"\n[WARN] Active package quota warning ({len(result.quota_warnings)}):")
        for w in result.quota_warnings:
            print(f"  - {w}")

    if result.broken_links:
        print(f"\n[ERROR] Broken relative links ({len(result.broken_links)}):")
        for b in result.broken_links:
            print(f"  - {b}")

    if result.arch_status_errors:
        print(f"\n[ERROR] docs/arch/*.md missing/invalid status ({len(result.arch_status_errors)}):")
        for a in result.arch_status_errors:
            print(f"  - {a}")

    if result.binary_junk:
        print(f"\n[ERROR] Binary/large log junk in docs/ ({len(result.binary_junk)}):")
        for j in result.binary_junk:
            print(f"  - {j}")

    if not result.has_errors and not result.quota_warnings:
        print("\n[OK] All docs hygiene checks passed.")


def print_archive_plan(plan: dict) -> None:
    """打印 --plan-archive 预演方案。"""
    print("=== docs/ Archive Dry-Run Plan (READ-ONLY) ===")
    print(
        f"Date: {plan['today']} | Total dated packages: {plan['total_packages']} | "
        f"Protected live authorities: {len(plan['protected_authority'])} | "
        f"Active (<={plan['active_days']}d): {len(plan['active_packages'])} | "
        f"Archive candidates: {len(plan['archive_candidates'])}"
    )

    print("\n[1] Protected Live Authorities (DO NOT MOVE directly; promote to docs/arch/ first):")
    for item in plan["protected_authority"]:
        cites = ", ".join(f"{k}: {v}" for k, v in item["citing"].items())
        print(f"  - docs/{item['name']} -> cited by {cites}")

    if plan["dangling_core_refs"]:
        print("\n[1b] Dangling references in AGENTS.md / MEMORY.md (target missing):")
        for d in plan["dangling_core_refs"]:
            print(f"  - {d['source']} cites missing docs/{d['pkg']} ({', '.join(d['refs'])})")

    print(f"\n[2] Active Packages Retained in docs/ ({len(plan['active_packages'])}):")
    for item in plan["active_packages"]:
        print(f"  - docs/{item['name']} ({item['date']}, {item['age_days']}d ago)")

    if plan["readme_indexed_stale"]:
        print(
            f"\n[3] Stale packages still indexed in docs/README.md ({len(plan['readme_indexed_stale'])}) "
            "(update docs/README.md links when archiving):"
        )
        for item in plan["readme_indexed_stale"]:
            print(f"  - docs/{item['name']} -> {item['target']}")

    print(f"\n[4] Dry-Run `git mv` Commands ({len(plan['archive_candidates'])} packages):")
    for item in plan["archive_candidates"]:
        print(f"  git mv docs/{item['name']} {item['target']}")

    if plan["root_violations"]:
        print(f"\n[5] Root Allowlist Violations ({len(plan['root_violations'])}):")
        for v in plan["root_violations"]:
            print(f"  - {v}")

    if plan["binary_junk"]:
        print(f"\n[6] Binary / Large Log Junk ({len(plan['binary_junk'])}):")
        for j in plan["binary_junk"]:
            print(f"  - {j}")

    print("\n[7] Preview of docs/archive/INDEX.md (first 25 lines):")
    preview_lines = render_archive_index_preview(plan).splitlines()
    for line in preview_lines[:25]:
        print(f"  {line}")
    if len(preview_lines) > 25:
        print(f"  ... ({len(preview_lines) - 25} more lines)")


def main(argv: Optional[list[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="Seelex docs/ hygiene checker and archive planner")
    parser.add_argument("--check", action="store_true", help="Run read-only hygiene checks")
    parser.add_argument("--plan-archive", action="store_true", help="Print read-only archive dry-run plan")
    parser.add_argument("--repo", type=pathlib.Path, default=REPO_ROOT, help="Repository root path")
    parser.add_argument("--today", type=str, default=None, help="Reference date YYYY-MM-DD (default: today)")
    parser.add_argument("--active-days", type=int, default=30, help="Active package window in days")
    parser.add_argument("--quota-warn", type=int, default=15, help="Warning threshold for dated packages")
    parser.add_argument("--quota-error", type=int, default=25, help="Error threshold for dated packages")
    args = parser.parse_args(argv)

    today = dt.date.fromisoformat(args.today) if args.today else dt.date.today()
    run_check = args.check or not args.plan_archive

    exit_code = 0
    if run_check:
        res = run_checks(
            args.repo.resolve(),
            today=today,
            active_days=args.active_days,
            quota_warn=args.quota_warn,
            quota_error=args.quota_error,
        )
        print_check_report(res)
        if res.has_errors:
            exit_code = 1

    if args.plan_archive:
        plan = build_archive_plan(args.repo.resolve(), today=today, active_days=args.active_days)
        print_archive_plan(plan)

    return exit_code


if __name__ == "__main__":
    sys.exit(main())
