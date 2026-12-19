#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Seelex prompt_lint.py —— 提示词静态检查 CLI（仅标准库）。

把提示词评审从「读一遍觉得还行」变成可执行的检查，覆盖五类可量化缺陷：
  1. token 估算：字符数 / 4 + CJK 单字校正，超过预算给警告；
  2. 空泛词与套话：尽量/适当/等等/as needed/various 这类无法验收的措辞；
  3. 冲突指令对：同一对象上同时出现 always 与 never（必须/禁止）的要求；
  4. 未闭合或残留占位符：{{name}} 残留、{{ 未配对、<name> 尖括号残留；
  5. 结构性错误：```json 围栏里的 JSON 非法、system 与 user 段落混在同一块、
     代码围栏未闭合。

用法：
  python scripts/prompt_lint.py lint <prompt.md> [--json] [--max-tokens N]
  python scripts/prompt_lint.py --help
退出码：
  0 = 无 error（warning 不影响退出码）
  1 = 存在 error（违规）
  2 = 参数错误或文件读取失败
"""
from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

CJK_RE = re.compile(r"[\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff\u3040-\u30ff\uac00-\ud7af]")
FENCE_RE = re.compile(r"^(?P<indent>[ \t]*)(?P<fence>`{3,}|~{3,})[ \t]*(?P<info>.*)$")
JSON_INFO = {"json", "json5", "jsonc"}
MAX_TOKENS_DEFAULT = 4000

# 空泛词：读者无法据此验收的措辞。
VAGUE_PATTERNS = [
    ("中文空泛词", re.compile(
        r"(尽量|尽可能|适当地|适当|合理地|合理|若干|等等|等各种|多种|有效地|高效地|高质量|"
        r"更好地|更清晰|更简洁|良好|恰当|相应的|相关的|必要的|足够|完善|优化一下|改进一下|有帮助)"
    )),
    ("英文空泛词", re.compile(
        r"(?i)\b(as needed|if necessary|if appropriate|where appropriate|etc\.|etc\b|and so on|"
        r"various|several|reasonable|appropriately|properly|high[- ]quality|helpful|nice|good|"
        r"relevant|adequate|sufficient|try to)\b"
    )),
]

# always / never 语义簇，用于冲突指令对检测。
ALWAYS_MODAL = re.compile(r"(?i)\b(always|must always)\b|(总是|始终|一律|务必|一定|永远要|必须始终)")
NEVER_MODAL = re.compile(r"(?i)\b(never|must not|must never|do not ever|don't ever)\b|"
                         r"(绝不|永远不要|不得|禁止|千万不要|切勿|一律不许)")
STOPWORDS = {
    "the", "and", "for", "with", "that", "this", "your", "you", "any", "all", "not",
    "use", "using", "include", "includes", "add", "remove", "must", "should", "will",
    "from", "into", "when", "then", "than", "them", "they", "their", "its", "it", "is",
    "are", "be", "to", "of", "in", "on", "at", "as", "by", "or", "if", "no", "only",
    "also", "same", "each", "every", "more", "less", "output", "respond", "return",
}

PLACEHOLDER_DOUBLE = re.compile(r"\{\{\s*[^{}\n]{1,60}?\s*\}\}")
PLACEHOLDER_ANGLE = re.compile(r"<([A-Za-z][A-Za-z0-9_ .:/-]{0,40})>")
# 这些尖括号是提示词结构与常见标记语言的一部分，不是待填槽位。
ANGLE_ALLOWLIST = {
    "system", "user", "assistant", "human", "instructions", "instruction", "example",
    "examples", "context", "document", "documents", "document_text", "question", "answer",
    "thinking", "tool", "tools", "tool_call", "function", "functions", "output", "input",
    "json", "xml", "yaml", "prose", "data", "text", "task", "role", "schema", "prompt",
    "br", "b", "i", "em", "strong", "code", "pre", "p", "div", "span", "a", "li", "ul",
    "ol", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "table", "tr", "td", "th",
    "img", "hr",
}

ROLE_HEADING = re.compile(r"^(#{1,6})\s*(system|user|assistant|human|系统|用户)\b", re.I)
ROLE_INLINE = re.compile(
    r"^\s*(?:#{1,6}\s*)?(system|user|assistant|human|系统|用户)\s*(?:message|prompt|instructions?|input|指令|提示|输入)?\s*[:：]\s*\S",
    re.I,
)
ROLE_TAG = re.compile(r"^<\s*(system|user|assistant|human|系统|用户)\s*>$", re.I)
ROLE_FIELD = re.compile(r'^["\']?role["\']?\s*[:=]\s*["\']?(system|user|assistant|human)["\']?', re.I)


def issue(rule: str, message: str, line: int | None = None, severity: str = "error") -> dict:
    item = {"rule": rule, "message": message, "severity": severity}
    if line is not None:
        item["line"] = line
    return item


def normalize_role(value: str) -> str:
    low = value.strip().lower()
    if low in ("system", "系统"):
        return "system"
    if low in ("user", "human", "用户"):
        return "user"
    if low in ("assistant",):
        return "assistant"
    return ""


def estimate_tokens(text: str) -> dict:
    chars = len(text)
    cjk = len(CJK_RE.findall(text))
    approx = int(round(cjk + (chars - cjk) / 4.0))
    return {"chars": chars, "cjk_chars": cjk, "approx_tokens": approx}


def classify_role_line(line: str) -> str:
    stripped = line.strip()
    if not stripped:
        return ""
    match = ROLE_HEADING.match(stripped)
    if match:
        return normalize_role(match.group(2))
    match = ROLE_TAG.match(stripped)
    if match:
        return normalize_role(match.group(1))
    match = ROLE_FIELD.match(stripped)
    if match:
        return normalize_role(match.group(1))
    match = ROLE_INLINE.match(stripped)
    if match:
        return normalize_role(match.group(1))
    return ""


def object_tokens(text: str) -> set[str]:
    low = text.lower()
    words = {word for word in re.findall(r"[a-z][a-z0-9_'-]{2,}", low) if word not in STOPWORDS}
    cjk_text = "".join(CJK_RE.findall(text))
    bigrams = {cjk_text[i:i + 2] for i in range(len(cjk_text) - 1)}
    return words | bigrams


def split_clauses(text: str) -> list[tuple[int, str]]:
    out: list[tuple[int, str]] = []
    for lineno, line in enumerate(text.splitlines(), start=1):
        cleaned = re.sub(r"^\s*(?:[-*+]\s+|#{1,6}\s+|\d+[.)]\s+)", "", line)
        for clause in re.split(r"[。；;！!？?]", cleaned):
            clause = clause.strip()
            if clause:
                out.append((lineno, clause))
    return out


def detect_conflicts(text: str) -> list[dict]:
    always_clauses: list[tuple[int, str, set[str]]] = []
    never_clauses: list[tuple[int, str, set[str]]] = []
    for lineno, clause in split_clauses(text):
        for modal, bucket in ((ALWAYS_MODAL, always_clauses), (NEVER_MODAL, never_clauses)):
            match = modal.search(clause)
            if not match:
                continue
            obj = clause[match.end():].strip(" \t,，。.;；:：-—()（）")
            tokens = object_tokens(obj)
            if len(tokens) >= 1 and len(obj) >= 2:
                bucket.append((lineno, obj, tokens))

    found: list[dict] = []
    seen: set[tuple[int, int]] = set()
    for a_line, a_obj, a_tokens in always_clauses:
        for n_line, n_obj, n_tokens in never_clauses:
            key = (min(a_line, n_line), max(a_line, n_line), a_obj, n_obj)
            if key in seen:
                continue
            union = a_tokens | n_tokens
            if not union:
                continue
            similarity = len(a_tokens & n_tokens) / len(union)
            if similarity < 0.5:
                continue
            seen.add(key)
            found.append(issue(
                "conflicting-instructions",
                f"L{a_line} 的 always 要求 {a_obj!r} 与 L{n_line} 的 never 要求 {n_obj!r} 同类冲突"
                f"（相似度 {similarity:.2f}）：保留一条，或说明各自适用的条件",
                a_line,
            ))
    return found


def scan_placeholders(text: str) -> list[dict]:
    issues: list[dict] = []
    for match in PLACEHOLDER_DOUBLE.finditer(text):
        lineno = text.count("\n", 0, match.start()) + 1
        issues.append(issue(
            "residual-placeholder",
            f"残留占位符 {match.group(0)}：交付前要么填入真实内容，要么标注它是模板变量",
            lineno,
        ))
    opens = [m.start() for m in re.finditer(r"\{\{", text)]
    closes = [m.start() for m in re.finditer(r"\}\}", text)]
    if len(opens) != len(closes):
        issues.append(issue(
            "unclosed-placeholder",
            f"花括号占位符未配对：{len(opens)} 个 '{{{{' vs {len(closes)} 个 '}}}}'",
            text.count("\n", 0, opens[len(closes)]) + 1 if len(opens) > len(closes) else None,
        ))
    for match in PLACEHOLDER_ANGLE.finditer(text):
        name = match.group(1)
        if name.strip().lower() in ANGLE_ALLOWLIST:
            continue
        lineno = text.count("\n", 0, match.start()) + 1
        issues.append(issue(
            "residual-placeholder",
            f"尖括号占位符 {match.group(0)} 残留：换成真实值，或改写成明确的示例值",
            lineno,
        ))
    return issues


def parse_fences(text: str) -> tuple[list[dict], list[dict]]:
    """返回 (围栏块列表, 结构错误列表)。块含 info/start_line/content。"""
    fences: list[dict] = []
    errors: list[dict] = []
    current: dict | None = None
    for lineno, line in enumerate(text.splitlines(), start=1):
        match = FENCE_RE.match(line)
        if match and not (current and match.group("fence")[0] == current["char"] and match.group("info").strip()):
            char = match.group("fence")[0]
            if current is None:
                current = {"char": char, "info": match.group("info").strip(), "start_line": lineno, "lines": []}
                continue
            if char == current["char"]:
                fences.append(current)
                current = None
                continue
        if current is not None:
            current["lines"].append(line)
    if current is not None:
        errors.append(issue(
            "unclosed-code-fence",
            f"第 {current['start_line']} 行开始的代码围栏没有闭合",
            current["start_line"],
        ))
    return fences, errors


def check_fences(fences: list[dict]) -> list[dict]:
    issues: list[dict] = []
    for fence in fences:
        info = fence["info"].split()[0].lower() if fence["info"] else ""
        body = "\n".join(fence["lines"])

        if info in JSON_INFO:
            try:
                json.loads(body)
            except json.JSONDecodeError as exc:
                issues.append(issue(
                    "invalid-json",
                    f"```{info} 围栏里的 JSON 非法：{exc.msg}（第 {exc.lineno} 行 / 列 {exc.colno}）",
                    fence["start_line"],
                ))

        markers: list[tuple[int, str]] = []
        for offset, line in enumerate(fence["lines"]):
            role = classify_role_line(line)
            if role in ("system", "user"):
                markers.append((fence["start_line"] + offset + 1, role))
            if role in ("system", "user"):
                other = "user" if role == "system" else "system"
                if re.search(r"(?i)\b" + other + r"\s*[:：]", line):
                    issues.append(issue(
                        "mixed-system-user",
                        f"同一行同时出现 {role} 与 {other} 角色标记：拆分到各自的段落",
                        fence["start_line"] + offset + 1,
                    ))
        seen_user = False
        for lineno, role in markers:
            if role == "user":
                seen_user = True
            elif role == "system" and seen_user:
                issues.append(issue(
                    "mixed-system-user",
                    f"同一代码块内 system 指令出现在 user 内容之后（第 {lineno} 行）："
                    "system 段必须先于 user 段，或拆成两个围栏",
                    lineno,
                ))
                seen_user = False
    return issues


def check_heading_roles(text: str) -> list[dict]:
    issues: list[dict] = []
    current_heading: tuple[str, int] = ("", 0)
    in_fence = False
    fence_char = ""
    for lineno, line in enumerate(text.splitlines(), start=1):
        fence = FENCE_RE.match(line)
        if fence:
            char = fence.group("fence")[0]
            if not in_fence:
                in_fence, fence_char = True, char
                continue
            if char == fence_char and not fence.group("info").strip():
                in_fence = False
                continue
        if in_fence:
            continue
        heading = re.match(r"^(#{1,6})\s+(.*)$", line.strip())
        if heading:
            role = normalize_role(heading.group(2).split()[0]) if heading.group(2).split() else ""
            current_heading = (role, lineno)
            continue
        role = classify_role_line(line)
        if role in ("system", "user") and current_heading[0] in ("system", "user") and role != current_heading[0]:
            issues.append(issue(
                "mixed-system-user",
                f"第 {current_heading[1]} 行的 {current_heading[0]} 标题下出现 {role} 段落："
                "角色段落必须各自成节",
                lineno,
            ))
    return issues


def analyze(text: str, max_tokens: int, allow_placeholders: bool) -> dict:
    errors: list[dict] = []
    warnings: list[dict] = []
    tokens = estimate_tokens(text)

    if not text.strip():
        errors.append(issue("empty-file", "文件为空：没有可评审的提示词"))

    for category, pattern in VAGUE_PATTERNS:
        for match in pattern.finditer(text):
            lineno = text.count("\n", 0, match.start()) + 1
            errors.append(issue(
                "vague-language",
                f"{category} {match.group(0)!r}：改成可验收的阈值、字段或行为",
                lineno,
            ))

    errors.extend(detect_conflicts(text))

    if not allow_placeholders:
        errors.extend(scan_placeholders(text))

    fences, fence_errors = parse_fences(text)
    errors.extend(fence_errors)
    errors.extend(check_fences(fences))
    errors.extend(check_heading_roles(text))

    if tokens["approx_tokens"] > max_tokens:
        warnings.append(issue(
            "token-budget",
            f"估算 {tokens['approx_tokens']} tokens，超过预算 {max_tokens}："
            "删掉可推导的说明或移到按需加载的文档",
        ))

    return {
        "token_estimate": tokens,
        "token_budget": max_tokens,
        "error_count": len(errors),
        "warning_count": len(warnings),
        "errors": errors,
        "warnings": warnings,
        "ok": not errors,
    }


def render_human(path: Path, report: dict, total_lines: int) -> str:
    tokens = report["token_estimate"]
    lines = [
        f"[prompt_lint] {path}",
        f"  lines={total_lines} chars={tokens['chars']} cjk={tokens['cjk_chars']} "
        f"~{tokens['approx_tokens']} tokens (budget {report['token_budget']})",
    ]
    for item in report["errors"]:
        location = f" L{item['line']}" if "line" in item else ""
        lines.append(f"  ERROR{location} [{item['rule']}] {item['message']}")
    for item in report["warnings"]:
        location = f" L{item['line']}" if "line" in item else ""
        lines.append(f"  WARN {location} [{item['rule']}] {item['message']}")
    verdict = "PASS" if report["ok"] else "FAIL"
    lines.append(f"  {verdict}: {report['error_count']} error(s), {report['warning_count']} warning(s)")
    return "\n".join(lines)


def compile_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="prompt_lint.py",
        description="Seelex 提示词静态检查：token 估算、空泛词、冲突指令、占位符、JSON 围栏与 system/user 段落。",
        epilog=(
            "示例：\n"
            "  python scripts/prompt_lint.py lint prompt.md\n"
            "  python scripts/prompt_lint.py lint prompt.md --json --max-tokens 3000"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    subparsers = parser.add_subparsers(dest="command", metavar="<command>")
    lint = subparsers.add_parser("lint", help="检查一个提示词文件", description="检查一个提示词文件。")
    lint.add_argument("file", help="待检查的提示词 / 技能正文 Markdown 文件")
    lint.add_argument("--json", action="store_true", help="以 JSON 输出报告")
    lint.add_argument("--max-tokens", type=int, default=MAX_TOKENS_DEFAULT,
                      help=f"token 预算，超过只给 warning（默认 {MAX_TOKENS_DEFAULT}）")
    lint.add_argument("--allow-placeholders", action="store_true",
                      help="跳过占位符规则（模板文件用）")
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = compile_parser()
    args = parser.parse_args(argv)
    if args.command != "lint":
        parser.print_help(sys.stderr)
        return 2

    path = Path(args.file)
    if not path.is_file():
        sys.stderr.write(f"prompt_lint: 文件不存在：{path}\n")
        return 2
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError as exc:
        sys.stderr.write(f"prompt_lint: 读取失败：{exc}\n")
        return 2

    report = analyze(text, args.max_tokens, args.allow_placeholders)
    report["file"] = str(path)
    if args.json:
        sys.stdout.write(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    else:
        print(render_human(path, report, len(text.splitlines())))
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
