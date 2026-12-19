#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Seelex writing_lint.py — 算法级文书去 AI 味检查 CLI（零外部依赖）。

用于把「去 AI 味」从纯提示词变成可执行的硬门禁，检测四类可量化病灶：
  1. AI 营销/套话词表命中（赋能/重磅/颠覆/丝滑/闭环/范式/不仅…而且/不是…而是 等）
  2. 分号连打长复句（单句 >=2 个分号，或无句号超过 85 个汉字的窒息长句）
  3. 节拍器式均匀分段（连续 >=4 个同级小节段落数完全一致）
  4. README 信息倒置（文件名为 README* 时，安装/快速开始出现在第 80 行之后）

用法：
  python plugins/default/writing/writing_lint.py <path.md> [--json] [--strict]
退出码：
  0 = 无超标项（或非 --strict 模式下仅警告）
  1 = --strict 模式下存在违规项
  2 = 参数或文件读取错误
"""
from __future__ import annotations

import argparse
import json
import os
import re
import sys
from pathlib import Path

CLICHE_PATTERNS: list[tuple[str, re.Pattern[str]]] = [
    ("空洞营销词", re.compile(r"(赋能|重磅|颠覆|丝滑|全面升级|一站式|无缝衔接|降维打击|全链路闭环|全新范式)")),
    ("AI套句对照", re.compile(r"(不仅[^。！？\n]{1,24}而且|不是[^。！？\n]{1,24}而是|并非[^。！？\n]{1,24}而是)")),
    ("AI过渡废话", re.compile(r"(综上所述|总而言之|值得注意的是|需要指出的是|与此同时，|由此可见|简而言之)")),
    ("叙事黑话", re.compile(r"(叙事模型|价值主张|心智模型|底层逻辑|抓手|对齐颗粒度)")),
]

INSTALL_HEADING = re.compile(r"^#{1,3}\s+.*(安装|快速开始|上手|Quick\s*Start|Install|Getting\s*Started|Usage)", re.I)


def strip_code_fences(lines: list[str]) -> list[tuple[int, str]]:
    """Return (1-based lineno, text) excluding fenced code blocks."""
    out: list[tuple[int, str]] = []
    in_fence = False
    for idx, line in enumerate(lines, start=1):
        stripped = line.strip()
        if stripped.startswith("```") or stripped.startswith("~~~"):
            in_fence = not in_fence
            continue
        if not in_fence:
            out.append((idx, line))
    return out


def analyze_markdown(path: Path) -> dict:
    raw = path.read_text(encoding="utf-8", errors="replace")
    lines = raw.splitlines()
    prose = strip_code_fences(lines)

    issues: list[dict] = []

    # 1. 套话与 AI 腔词表扫描
    for lineno, line in prose:
        s = line.strip()
        if not s or s.startswith("|") or s.startswith("#"):
            continue
        for category, pat in CLICHE_PATTERNS:
            for m in pat.finditer(s):
                issues.append({
                    "rule": "ai-cliche",
                    "category": category,
                    "line": lineno,
                    "match": m.group(0),
                    "suggestion": "删掉套句/抽象词，直接写具体事实或行为。",
                })

    # 2. 分号连打长复句与超长无停顿句
    for lineno, line in prose:
        s = line.strip()
        if not s or s.startswith("|") or s.startswith("#") or s.startswith(">"):
            continue
        semis = s.count("；") + s.count(";")
        if semis >= 2:
            issues.append({
                "rule": "semicolon-chain",
                "line": lineno,
                "count": semis,
                "excerpt": s[:60] + ("…" if len(s) > 60 else ""),
                "suggestion": "把分号串拆成独立短句，每句只说一件事。",
            })
        for seg in re.split(r"[。！？!?]", s):
            cjk = len(re.findall(r"[\u4e00-\u9fff]", seg))
            if cjk > 85:
                issues.append({
                    "rule": "overlong-sentence",
                    "line": lineno,
                    "cjk_chars": cjk,
                    "excerpt": seg.strip()[:56] + "…",
                    "suggestion": "单句超过 85 个汉字，请拆分为 2-3 个短句。",
                })

    # 3. 节拍器式均匀分段检测（连续 >=4 个同级小节段落数完全一致）
    sections: list[tuple[int, int, str, int]] = []  # (level, start_line, title, para_count)
    cur_level = 0
    cur_line = 0
    cur_title = ""
    cur_paras = 0
    in_para = False
    for lineno, line in prose:
        m = re.match(r"^(#{2,3})\s+(.+)$", line.strip())
        if m:
            if cur_level:
                sections.append((cur_level, cur_line, cur_title, cur_paras))
            cur_level = len(m.group(1))
            cur_line = lineno
            cur_title = m.group(2).strip()
            cur_paras = 0
            in_para = False
            continue
        if not cur_level:
            continue
        s = line.strip()
        if not s or s.startswith("|") or s.startswith("- ") or s.startswith("* ") or re.match(r"^\d+\.\s", s):
            in_para = False
        else:
            if not in_para:
                cur_paras += 1
                in_para = True
    if cur_level:
        sections.append((cur_level, cur_line, cur_title, cur_paras))

    run_start = 0
    while run_start < len(sections):
        lvl, _, _, pcnt = sections[run_start]
        run_end = run_start + 1
        while run_end < len(sections) and sections[run_end][0] == lvl and sections[run_end][3] == pcnt and pcnt > 0:
            run_end += 1
        run_len = run_end - run_start
        if run_len >= 4:
            issues.append({
                "rule": "metronome-sections",
                "line": sections[run_start][1],
                "count": run_len,
                "paragraphs_each": pcnt,
                "suggestion": f"连续 {run_len} 个 H{lvl} 小节恰好都是 {pcnt} 段，呈机械节拍器结构；请按重要程度拉开详略。",
            })
        run_start = run_end

    # 4. README 信息倒置检测
    is_readme = path.name.lower().startswith("readme")
    if is_readme:
        install_line = None
        for lineno, line in prose:
            if INSTALL_HEADING.match(line.strip()):
                install_line = lineno
                break
        if install_line is not None and install_line > 80:
            issues.append({
                "rule": "readme-inverted-order",
                "line": install_line,
                "suggestion": f"安装/快速开始被压到第 {install_line} 行之后（>80 行）；请把「是什么 + 30 秒上手」前移到前两屏。",
            })

    return {
        "file": str(path),
        "lines": len(lines),
        "issue_count": len(issues),
        "issues": issues,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Seelex algorithmic anti-AI-slop writing linter")
    parser.add_argument("file", help="Markdown file to lint")
    parser.add_argument("--json", action="store_true", help="Output JSON")
    parser.add_argument("--strict", action="store_true", help="Exit 1 if any issue is found")
    args = parser.parse_args()

    target = Path(args.file)
    if not target.is_file():
        sys.stderr.write(f"writing_lint: file not found: {target}\n")
        return 2

    report = analyze_markdown(target)
    if args.json:
        sys.stdout.write(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    else:
        print(f"[writing_lint] {report['file']} ({report['lines']} lines) -> {report['issue_count']} issues")
        for item in report["issues"]:
            extra = item.get("match") or item.get("excerpt") or ""
            print(f"  L{item['line']:<4} [{item['rule']}] {extra} -> {item['suggestion']}")

    if args.strict and report["issue_count"] > 0:
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
