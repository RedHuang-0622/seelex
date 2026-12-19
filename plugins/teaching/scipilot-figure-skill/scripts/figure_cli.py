#!/usr/bin/env python3
"""
scipilot-figure-skill :: figure_cli.py
======================================
科研数据可视化的**唯一命令行入口**。技能正文只描述"何时跑哪条子命令"，
确定性逻辑全部落在这里，避免提示词假装自己会执行。

子命令
------
    profile      剖析 CSV/JSON：行列数、缺失率、列类型、离群值（纯标准库）
    setup-style  输出期刊 / 演示两套 matplotlib rcParams，或 --apply 写 .mplstyle
    export       从绘图脚本导出 PDF/PNG（按 --width-cm 定最终尺寸）并校验
    check        校验成品图的 DPI / 物理尺寸 / 字体嵌入
    preview      渲染 PNG 预览并做程序化版面自检（缺字 / 裁切 / 刻度重叠）

依赖策略
--------
- profile / setup-style 的纯数据部分只用标准库，永远可用。
- matplotlib、Pillow、pikepdf/pypdf 都在**用到时才 import**；缺失时该子命令
  显式失败并给出安装提示，`--help` 永远可用。
- check 的 PDF 字体检查按 pikepdf → pypdf → PyPDF2 顺延，全缺失时打印降级说明，
  不会把"没查到"说成"通过"。

示例
----
    python scripts/figure_cli.py profile data.csv --group group
    python scripts/figure_cli.py setup-style --journal nature --apply figs/nature.mplstyle
    python scripts/figure_cli.py export figs/make_fig1.py --out figs/fig1.pdf --width-cm 8.9
    python scripts/figure_cli.py check figs/fig1.pdf --dpi 300 --width-cm 8.9
    python scripts/figure_cli.py preview figs/make_fig1.py --out figs/_preview.png
"""
from __future__ import annotations

import argparse
import csv
import json
import math
import os
import re
import statistics
import sys
from collections import Counter
from datetime import datetime
from itertools import zip_longest

HERE = os.path.dirname(os.path.abspath(__file__))
if HERE not in sys.path:
    # `python -I` 不会把脚本目录放进 sys.path；兄弟模块（setup_style 等）靠这行解析。
    sys.path.insert(0, HERE)

__version__ = "1.0.0"

EXIT_OK = 0
EXIT_INPUT = 1      # 输入非法 / 运行期失败
EXIT_CHECK = 2      # 成品校验不通过
EXIT_DEPENDENCY = 3  # 缺少必需的可选依赖

MISSING_TOKENS = {
    "", "na", "n/a", "nan", "null", "none", "missing", "<na>", "nil", "na.",
}
BOOL_TOKENS = {"true", "false", "yes", "no", "t", "f"}
INT_RE = re.compile(r"^[+-]?\d+$")
ID_NAME_RE = re.compile(r"(^id$)|(_id$)|(^id_)|(编号)|(序号)", re.IGNORECASE)
DATETIME_PATTERNS = (
    "%Y-%m-%d", "%Y/%m/%d", "%Y.%m.%d",
    "%Y-%m-%dT%H:%M:%S", "%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M",
    "%Y-%m", "%d/%m/%Y", "%m/%d/%Y", "%Y年%m月%d日",
)

SUPPORTED_EXPORT_FORMATS = {"pdf", "svg", "eps", "png", "tif", "tiff"}
FORBIDDEN_EXPORT_FORMATS = {"jpg", "jpeg", "gif", "bmp"}


# ---------------------------------------------------------------------------
# 通用小工具
# ---------------------------------------------------------------------------

def _die(message: str, code: int = EXIT_INPUT, stream=None) -> "NoReturn":  # type: ignore[name-defined]
    print(f"[figure_cli] {message}", file=stream or sys.stderr)
    raise SystemExit(code)


def _note(message: str) -> None:
    print(f"[figure_cli] {message}", file=sys.stderr)


def _is_missing(value) -> bool:
    if value is None:
        return True
    return str(value).strip().lower() in MISSING_TOKENS


def _cm_to_inch(cm: float) -> float:
    return float(cm) / 2.54


def _inch_to_cm(inch: float) -> float:
    return float(inch) * 2.54


def _jsonable(value):
    """tuple → list，其余递归保持，供 json.dumps 输出。"""
    if isinstance(value, dict):
        return {str(k): _jsonable(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [_jsonable(v) for v in value]
    return value


# ---------------------------------------------------------------------------
# 数据集读取（CSV / TSV / JSON / JSONL）
# ---------------------------------------------------------------------------

def _normalize_header(header, ncols: int) -> list[str]:
    out: list[str] = []
    seen: dict[str, int] = {}
    for i in range(ncols):
        raw = str(header[i]).strip() if i < len(header) else ""
        name = raw or f"col_{i + 1}"
        if name in seen:
            seen[name] += 1
            name = f"{name}_{seen[name]}"
        else:
            seen[name] = 0
        out.append(name)
    return out


def _read_delimited(path: str, forced_delimiter: str | None = None):
    with open(path, "r", encoding="utf-8-sig", errors="replace", newline="") as fh:
        sample = fh.read(8192)
        fh.seek(0)
        dialect = None
        if forced_delimiter:
            probe = csv.Sniffer().sniff(sample, delimiters=forced_delimiter)
            dialect = probe
        else:
            try:
                dialect = csv.Sniffer().sniff(sample, delimiters=",;\t|")
            except csv.Error:
                dialect = csv.excel
        rows = [row for row in csv.reader(fh, dialect)]
    if not rows:
        raise ValueError("文件为空，没有表头")
    ncols = max(len(r) for r in rows)
    header = _normalize_header(rows[0], ncols)
    body = [r for r in rows[1:] if any(str(c).strip() for c in r)]
    return header, body


def _read_json(path: str):
    with open(path, "r", encoding="utf-8-sig") as fh:
        data = json.load(fh)

    if isinstance(data, list):
        if not data:
            raise ValueError("JSON 数组为空")
        if all(isinstance(item, dict) for item in data):
            header: list[str] = []
            for item in data:
                for key in item:
                    if key not in header:
                        header.append(str(key))
            body = [[item.get(key) for key in header] for item in data]
            return header, body
        if all(isinstance(item, (list, tuple)) for item in data):
            ncols = max(len(item) for item in data)
            header = _normalize_header(list(data[0]), ncols)
            body = [list(item) + [""] * (ncols - len(item)) for item in data[1:]]
            return header, body
        raise ValueError("JSON 数组元素必须是对象或数组")

    if isinstance(data, dict):
        rows = data.get("rows")
        if isinstance(rows, list):
            columns = data.get("columns") or []
            if rows and isinstance(rows[0], dict):
                header = [str(c) for c in columns] or list(rows[0].keys())
                body = [[row.get(key) for key in header] for row in rows]
            else:
                ncols = max((len(r) for r in rows), default=len(columns))
                header = _normalize_header(list(columns), ncols)
                body = [list(r) + [""] * (ncols - len(r)) for r in rows]
            return header, body
        if data and all(isinstance(v, list) for v in data.values()):
            header = [str(k) for k in data.keys()]
            body = [list(row) for row in zip_longest(*data.values(), fillvalue="")]
            return header, body
        raise ValueError("JSON 对象需为 {'columns': [...], 'rows': [...]} 或 {列名: [值...]}")

    raise ValueError("顶层 JSON 必须是数组或对象")


def _read_jsonl(path: str):
    header: list[str] = []
    body: list[list] = []
    with open(path, "r", encoding="utf-8-sig") as fh:
        for line_no, line in enumerate(fh, 1):
            line = line.strip()
            if not line:
                continue
            try:
                item = json.loads(line)
            except json.JSONDecodeError as exc:
                raise ValueError(f"第 {line_no} 行不是合法 JSON：{exc}") from exc
            if not isinstance(item, dict):
                raise ValueError(f"第 {line_no} 行不是 JSON 对象")
            for key in item:
                if str(key) not in header:
                    header.append(str(key))
            body.append(item)
    if not body:
        raise ValueError("JSONL 为空")
    rows = [[item.get(key) for key in header] for item in body]
    return header, rows


def _load_dataset(path: str, delimiter: str | None = None):
    if not os.path.isfile(path):
        _die(f"找不到输入文件：{path}")
    ext = os.path.splitext(path)[1].lower()
    try:
        if ext in {".csv", ".tsv", ".tab", ".txt"}:
            forced = delimiter or ("\t" if ext in {".tsv", ".tab"} else None)
            header, body = _read_delimited(path, forced)
        elif ext in {".jsonl", ".ndjson"}:
            header, body = _read_jsonl(path)
        elif ext == ".json":
            header, body = _read_json(path)
        else:
            _die(f"不支持的输入格式 {ext or '(无扩展名)'}：只支持 .csv/.tsv/.json/.jsonl")
    except (ValueError, UnicodeError, csv.Error, json.JSONDecodeError) as exc:
        _die(f"解析 {path} 失败：{exc}")
    if not body:
        _die(f"{path} 只有表头没有数据行")
    return header, body


# ---------------------------------------------------------------------------
# 类型推断与统计
# ---------------------------------------------------------------------------

def _as_number(value):
    text = str(value).strip()
    if INT_RE.match(text):
        return int(text), "integer"
    try:
        number = float(text)
    except ValueError:
        return None
    if not math.isfinite(number):
        return None
    return number, "float"


def _as_datetime(value) -> bool:
    text = str(value).strip()
    try:
        datetime.fromisoformat(text.replace("Z", "+00:00"))
        return True
    except ValueError:
        pass
    for pattern in DATETIME_PATTERNS:
        try:
            datetime.strptime(text, pattern)
            return True
        except ValueError:
            continue
    return False


def _infer_column_type(present: list[str], name: str) -> str:
    if not present:
        return "empty"
    lowered = [v.lower() for v in present]
    if all(v in BOOL_TOKENS for v in lowered):
        return "boolean"

    numbers = [_as_number(v) for v in present]
    if all(n is not None for n in numbers):
        kinds = {kind for _, kind in numbers}  # type: ignore[misc]
        return "integer" if kinds == {"integer"} else "float"

    if all(_as_datetime(v) for v in present):
        return "datetime"

    unique = len(set(present))
    ratio = unique / len(present)
    if unique <= 12 or (unique <= 50 and ratio <= 0.5):
        return "categorical"
    return "text"


def _numeric_profile(values: list[float]) -> dict:
    n = len(values)
    stats: dict = {"n": n, "min": min(values), "max": max(values)}
    if n >= 1:
        stats["mean"] = statistics.fmean(values)
        stats["median"] = statistics.median(values)
    if n >= 2:
        stats["std"] = statistics.stdev(values)
        quart = statistics.quantiles(values, n=4, method="inclusive")
        stats["q1"], stats["q3"] = quart[0], quart[2]
        stats["iqr"] = quart[2] - quart[0]
        if quart[2] > quart[0]:
            low = quart[0] - 1.5 * stats["iqr"]
            high = quart[2] + 1.5 * stats["iqr"]
            outliers = sorted(v for v in values if v < low or v > high)
            stats["outlier_bounds"] = (low, high)
            stats["outliers"] = outliers
    if n >= 3:
        spread = statistics.pstdev(values)
        if spread > 0:
            mean = statistics.fmean(values)
            stats["skew"] = sum(((v - mean) / spread) ** 3 for v in values) / n
    return stats


def _skew_label(skew: float) -> str:
    direction = "右偏/长尾在高值侧" if skew > 0 else "左偏/长尾在低值侧"
    if abs(skew) < 0.5:
        return "接近对称"
    if abs(skew) < 1.0:
        return f"轻度{direction}（考虑对数轴或非参数检验）"
    return f"明显{direction}（建议对数轴 / 中位数+四分位）"


def _profile_column(name: str, raw_values: list, top_k: int = 5) -> dict:
    present = [str(v).strip() for v in raw_values if not _is_missing(v)]
    n = len(raw_values)
    n_present = len(present)
    n_missing = n - n_present
    col_type = _infer_column_type(present, name)
    record: dict = {
        "name": name,
        "type": col_type,
        "rows": n,
        "n_present": n_present,
        "n_missing": n_missing,
        "missing_rate": (n_missing / n) if n else 0.0,
        "n_unique": len(set(present)),
        "notes": [],
    }

    if col_type in {"integer", "float"}:
        numbers = [_as_number(v) for v in present]
        values = [value for value, _ in numbers]  # type: ignore[misc]
        stats = _numeric_profile([float(v) for v in values])
        record["stats"] = stats
        all_unique = record["n_unique"] == n_present and n_present >= 10
        if all_unique or (ID_NAME_RE.search(name) and all_unique):
            record["role"] = "identifier"
            record["notes"].append("疑似 ID（全部唯一），只作标识，不要当连续变量画")
        elif record["n_unique"] == 1:
            record["role"] = "constant"
            record["notes"].append("常数（只有 1 个取值），无法作图")
        else:
            record["role"] = "measure"
        if "skew" in stats and abs(stats["skew"]) >= 1.0:
            record["notes"].append(f"偏度 {stats['skew']:.2f}：{_skew_label(stats['skew'])}")
        if "outliers" in stats:
            rate = len(stats["outliers"]) / n_present if n_present else 0
            if stats["outliers"]:
                record["notes"].append(
                    f"{len(stats['outliers'])} 个 IQR 离群值（{rate:.1%}）"
                )
        record["top_values"] = None
    elif col_type in {"categorical", "boolean", "text", "datetime"}:
        counts = Counter(present).most_common(top_k)
        record["top_values"] = [[value, count] for value, count in counts]
        if col_type == "text" and n_present >= 10:
            record["notes"].append("高基数字段，画图前先分组/聚合，不要直接上坐标轴")
        if col_type == "boolean":
            record["role"] = "category"
        elif col_type == "datetime":
            record["role"] = "time"
            record["notes"].append("时间字段：折线/误差带用，避免当分类画柱状")
        else:
            record["role"] = "category"
    else:
        record["role"] = "empty"
        record["notes"].append("整列为空，无法使用")
        record["top_values"] = None

    if n_missing and record["missing_rate"] >= 0.2:
        record["notes"].append(f"缺失率 {record['missing_rate']:.1%}，需在图注交代处理方式")
    return record


def _group_summary(header: list[str], body: list[list], group_cols: list[str]):
    groups = []
    warnings: list[str] = []
    index_by_name = {name: i for i, name in enumerate(header)}
    index_lower = {name.lower(): i for i, name in enumerate(header)}
    resolved: list[tuple[str, int]] = []
    for requested in group_cols:
        idx = index_by_name.get(requested)
        if idx is None:
            idx = index_lower.get(requested.lower())
        if idx is None:
            warnings.append(f"分组列 {requested!r} 不存在，已跳过")
            continue
        resolved.append((header[idx], idx))

    for name, idx in resolved:
        counts = Counter(
            str(row[idx]).strip() for row in body if not _is_missing(row[idx])
        )
        total = sum(counts.values())
        item = {
            "column": name,
            "levels": len(counts),
            "total": total,
            "sizes": [[value, count] for value, count in counts.most_common(20)],
            "min_n": min(counts.values()) if counts else 0,
            "max_n": max(counts.values()) if counts else 0,
        }
        groups.append(item)
        if counts and item["min_n"] < 10:
            warnings.append(
                f"分组列 {name} 最小样本量 n={item['min_n']}（<10）：不要画均值柱，"
                "用 stripplot / 箱线+散点叠加"
            )

    if len(resolved) >= 2:
        combos = Counter(
            tuple(str(row[idx]).strip() for _, idx in resolved)
            for row in body
            if not any(_is_missing(row[idx]) for _, idx in resolved)
        )
        combo_info = {
            "columns": [name for name, _ in resolved],
            "levels": len(combos),
            "smallest": min(combos.values()) if combos else 0,
            "top": [[list(key), count] for key, count in combos.most_common(20)],
        }
        groups.append({"combination": combo_info})
        if len(combos) > 12:
            warnings.append(
                f"分组组合数 {len(combos)} > 12：建议拆图或先聚合，不要把所有组合塞进一张图"
            )
    return groups, warnings


def _build_profile(path: str, group_cols: list[str], delimiter: str | None) -> dict:
    header, body = _load_dataset(path, delimiter)
    n_rows = len(body)
    n_cols = len(header)
    ragged = [i for i, row in enumerate(body) if len(row) != n_cols]
    if ragged:
        body = [list(row) + [""] * (n_cols - len(row)) for row in body]

    columns = []
    for idx, name in enumerate(header):
        values = [row[idx] for row in body]
        columns.append(_profile_column(name, values))

    missing_cells = sum(col["n_missing"] for col in columns)
    total_cells = n_rows * n_cols
    warnings: list[str] = []
    if ragged:
        warnings.append(f"{len(ragged)} 行的列数与表头不一致，已按缺失补齐")
    if total_cells and missing_cells / total_cells > 0.2:
        warnings.append(
            f"整体缺失率 {missing_cells / total_cells:.1%} 偏高：先确认缺失机制再画图"
        )
    for col in columns:
        if col["type"] == "identifier" or col.get("role") == "identifier":
            warnings.append(f"{col['name']} 疑似 ID，不要作为变量画进图里")
        if col.get("role") == "constant":
            warnings.append(f"{col['name']} 是常数，作图无信息量")
    if n_rows < 30:
        warnings.append(f"样本量 n={n_rows} 偏小：优先展示个体点而不是汇总统计")

    groups, group_warnings = _group_summary(header, body, group_cols)
    warnings.extend(group_warnings)
    return {
        "source": os.path.abspath(path),
        "shape": {"rows": n_rows, "columns": n_cols, "cells": total_cells},
        "missing": {
            "cells": missing_cells,
            "rate": (missing_cells / total_cells) if total_cells else 0.0,
        },
        "columns": columns,
        "groups": groups,
        "warnings": warnings,
    }


def _fmt_rate(rate: float) -> str:
    return f"{rate * 100:.1f}%"


def _render_profile_text(profile: dict) -> str:
    shape = profile["shape"]
    missing = profile["missing"]
    lines = [
        f"=== 数据剖析: {profile['source']} ===",
        f"形状: {shape['rows']} 行 × {shape['columns']} 列"
        f"（{shape['cells']} 单元格；缺失 {missing['cells']}，{_fmt_rate(missing['rate'])}）",
        "",
        "列画像:",
    ]
    widths = {
        "name": max([len(c["name"]) for c in profile["columns"]] + [4]),
        "type": max([len(c["type"]) for c in profile["columns"]] + [4]),
    }
    header_line = (
        f"  {'列名'.ljust(widths['name'])}  {'类型'.ljust(widths['type'])}  "
        f"{'有效'.rjust(5)}  {'缺失'.rjust(7)}  {'唯一'.rjust(5)}  摘要"
    )
    lines.append(header_line)
    lines.append("  " + "-" * (len(header_line) + 8))
    for col in profile["columns"]:
        summary_bits = list(col["notes"])
        stats = col.get("stats") or {}
        if stats:
            summary_bits.insert(
                0,
                f"mean {stats['mean']:.3g}, sd {stats.get('std', float('nan')):.3g}, "
                f"median {stats['median']:.3g}, range {stats['min']:.3g}..{stats['max']:.3g}",
            )
        if col.get("top_values"):
            top = ", ".join(f"{value}({count})" for value, count in col["top_values"][:3])
            summary_bits.insert(0, f"top: {top}")
        if col.get("role") == "identifier":
            summary_bits.insert(0, "identifier-like")
        lines.append(
            f"  {col['name'].ljust(widths['name'])}  {col['type'].ljust(widths['type'])}  "
            f"{col['n_present']:>5}  {_fmt_rate(col['missing_rate']):>7}  "
            f"{col['n_unique']:>5}  {'; '.join(summary_bits) if summary_bits else '-'}"
        )

    outlier_lines = []
    for col in profile["columns"]:
        stats = col.get("stats") or {}
        if stats.get("outliers"):
            bounds = stats.get("outlier_bounds")
            sample = ", ".join(f"{v:.4g}" for v in stats["outliers"][:5])
            bound_text = (
                f"（IQR 边界 [{bounds[0]:.4g}, {bounds[1]:.4g}]）" if bounds else ""
            )
            outlier_lines.append(f"  {col['name']}: {len(stats['outliers'])} 个{bound_text}，如 {sample}")
    if outlier_lines:
        lines.extend(["", "离群值提示（IQR 1.5×）:", *outlier_lines])
    else:
        lines.extend(["", "离群值提示（IQR 1.5×）: 未发现"])

    if profile["groups"]:
        lines.extend(["", "分组结构:"])
        for group in profile["groups"]:
            if "combination" in group:
                combo = group["combination"]
                levels = ", ".join(
                    "×".join(str(x) for x in key) + f"({count})"
                    for key, count in combo["top"][:6]
                )
                lines.append(
                    f"  组合 [{' × '.join(combo['columns'])}]: {combo['levels']} 组，"
                    f"最小 n={combo['smallest']}；{levels}"
                )
            else:
                top = ", ".join(f"{value}({count})" for value, count in group["sizes"][:6])
                lines.append(
                    f"  {group['column']}: {group['levels']} 个水平，n 范围 "
                    f"{group['min_n']}..{group['max_n']}；{top}"
                )

    if profile["warnings"]:
        lines.extend(["", "警告:"])
        for warning in profile["warnings"]:
            lines.append(f"  ! {warning}")
    lines.append("")
    return "\n".join(lines)


def cmd_profile(args) -> int:
    profile = _build_profile(args.source, args.group or [], args.delimiter)
    if args.json:
        print(json.dumps(_jsonable(profile), ensure_ascii=False, indent=2))
    else:
        print(_render_profile_text(profile))
    return EXIT_OK


# ---------------------------------------------------------------------------
# setup-style
# ---------------------------------------------------------------------------

def _style_presets(journal: str, lang: str, preset: str) -> dict:
    try:
        import setup_style
    except Exception as exc:  # pragma: no cover - 仅在文件损坏时触发
        _die(f"无法加载同目录 setup_style.py：{exc}", EXIT_INPUT)

    if journal not in setup_style.JOURNAL_PRESETS:
        _die(
            f"未知期刊预设 {journal!r}；可选：{', '.join(sorted(setup_style.JOURNAL_PRESETS))}"
        )

    names: list[str] = []
    if preset in ("journal", "both"):
        names.append(journal)
    if preset in ("presentation", "both"):
        names.append("presentation")

    presets: dict[str, dict] = {}
    for name in names:
        rc = {key: value for key, value in setup_style.JOURNAL_PRESETS[name].items()}
        # 与 setup_style.setup_style() 的默认行为保持一致：开自适应排版、关负号方框。
        if name != "presentation":
            rc["figure.constrained_layout.use"] = True
        rc["axes.unicode_minus"] = False
        if lang == "zh":
            if name == "ieee" or rc.get("font.family") == "serif":
                rc["font.serif"] = list(setup_style.CJK_SERIF_PRIORITY) + [
                    "Times New Roman", "Times", "DejaVu Serif",
                ]
            else:
                rc["font.sans-serif"] = list(setup_style.CJK_FONT_PRIORITY) + [
                    "Arial", "Helvetica", "DejaVu Sans",
                ]
        presets[name] = rc
    return presets


def _fmt_style_value(value) -> str:
    if isinstance(value, bool):
        return "True" if value else "False"
    if isinstance(value, float):
        return f"{value:g}"
    if isinstance(value, int):
        return str(value)
    if isinstance(value, (list, tuple)):
        return ", ".join(_fmt_style_value(item) for item in value)
    return str(value)


def _write_mplstyle(path: str, rc: dict, *, source: str) -> str:
    parent = os.path.dirname(os.path.abspath(path))
    if parent and not os.path.isdir(parent):
        os.makedirs(parent, exist_ok=True)
    lines = [
        "# Generated by scipilot-figure-skill figure_cli.py",
        f"# source: {source}",
        "# 用法: plt.style.use('<this file>') 或 matplotlib.style.use(...)",
    ]
    for key in sorted(rc):
        lines.append(f"{key}: {_fmt_style_value(rc[key])}")
    with open(path, "w", encoding="utf-8", newline="\n") as fh:
        fh.write("\n".join(lines) + "\n")
    return path


def cmd_setup_style(args) -> int:
    presets = _style_presets(args.journal, args.lang, args.preset)

    notes = [
        "期刊预设用于投稿；presentation 预设只用于报告/答辩（16:9、18pt 起）。",
        "中文模式把 CJK 字体按优先级写进 font.sans-serif / font.serif，"
        "并设置 axes.unicode_minus=False 修复负号方框。",
    ]
    if args.lang == "zh":
        try:
            import setup_style

            import matplotlib.font_manager as fm  # noqa: F401

            available = setup_style._available_fonts()  # noqa: SLF001 - 同技能内部模块
            hits = [f for f in setup_style.CJK_FONT_PRIORITY if f in available]
            notes.append(
                "已实测中文字体：" + ("、".join(hits[:3]) if hits else "未检测到（会出方框）")
            )
        except ImportError:
            notes.append("未安装 matplotlib：中文字体未实测（降级，仅输出候选列表）。")
        except Exception as exc:  # pragma: no cover
            notes.append(f"中文字体实测失败（降级）：{exc}")

    written: list[str] = []
    if args.apply:
        apply_path = args.apply
        if args.preset == "both":
            if apply_path.lower().endswith(".mplstyle"):
                stem = apply_path[: -len(".mplstyle")]
                targets = {
                    name: f"{stem}.{name}.mplstyle" for name in presets
                }
            else:
                os.makedirs(apply_path, exist_ok=True)
                targets = {
                    name: os.path.join(apply_path, f"{name}.mplstyle")
                    for name in presets
                }
        else:
            single = next(iter(presets))
            target = apply_path
            if not target.lower().endswith(".mplstyle"):
                target = f"{target}.mplstyle"
            targets = {single: target}
        for name, target in targets.items():
            try:
                written.append(_write_mplstyle(target, presets[name], source=name))
            except OSError as exc:
                _die(f"写入 {target} 失败：{exc}")
        notes.append("应用方式：plt.style.use('<file>')（SciencePlots 可选，不影响本文件）。")

    payload = {
        "journal": args.journal,
        "lang": args.lang,
        "preset": args.preset,
        "presets": presets,
        "written": written,
        "notes": notes,
    }
    print(json.dumps(_jsonable(payload), ensure_ascii=False, indent=2))
    return EXIT_OK


# ---------------------------------------------------------------------------
# Figure 加载与导出
# ---------------------------------------------------------------------------

def _import_matplotlib(command: str):
    try:
        import matplotlib
    except ImportError:
        _die(
            f"{command} 需要 matplotlib，但当前解释器没有安装。"
            "请先 `pip install matplotlib`（profile / setup-style 仍可用）。",
            EXIT_DEPENDENCY,
        )
    matplotlib.use("Agg", force=True)
    return matplotlib


def _load_figure(source: str, figure_var: str):
    """执行绘图脚本并取回 Figure。

    约定：脚本要么在模块顶层创建 `fig`（或 --figure-var 指定的名字），
    要么提供 `build_figure()` / `make_figure()` 之类无参工厂。
    """
    if not os.path.isfile(source):
        _die(f"找不到绘图脚本：{source}")
    if not source.lower().endswith(".py"):
        _die(
            "export / preview 的输入必须是生成 matplotlib Figure 的 .py 脚本；"
            "已有成品图请用 `check` 子命令校验。"
        )

    _import_matplotlib("export/preview")
    import runpy

    import matplotlib.pyplot as plt
    from matplotlib.figure import Figure

    src_dir = os.path.dirname(os.path.abspath(source))
    inserted = src_dir not in sys.path
    if inserted:
        sys.path.insert(0, src_dir)
    old_argv = sys.argv
    sys.argv = [source]  # 防止脚本自己的 argparse 吃掉 figure_cli 的参数
    try:
        namespace = runpy.run_path(source, run_name="__main__")
    except SystemExit as exc:
        code = exc.code if isinstance(exc.code, int) else 1
        if code != 0:
            _die(f"绘图脚本 {source} 主动退出（code={code}）")
        namespace = {}
    finally:
        sys.argv = old_argv
        if inserted:
            try:
                sys.path.remove(src_dir)
            except ValueError:
                pass

    fig = namespace.get(figure_var)
    if not isinstance(fig, Figure):
        candidates = [value for value in namespace.values() if isinstance(value, Figure)]
        fig = candidates[-1] if candidates else None
    if fig is None:
        for factory in ("build_figure", "make_figure", "get_figure"):
            func = namespace.get(factory)
            if callable(func):
                candidate = func()
                if isinstance(candidate, Figure):
                    fig = candidate
                    break
    if fig is None and plt.get_fignums():
        fig = plt.gcf()
    if fig is None:
        _die(
            f"脚本 {source} 没有产出 matplotlib Figure。"
            "请在脚本里创建 `fig`，或提供 `build_figure()`。"
        )
    return fig


def _resolve_size(fig, width_cm, height_cm) -> tuple[float, float]:
    current_w, current_h = fig.get_size_inches()
    if width_cm is not None:
        width_in = _cm_to_inch(width_cm)
    else:
        width_in = float(current_w)
    if height_cm is not None:
        height_in = _cm_to_inch(height_cm)
    else:
        height_in = float(current_h) * (width_in / float(current_w)) if current_w else float(current_h)
    if width_in <= 0 or height_in <= 0:
        _die("目标尺寸必须为正数")
    return width_in, height_in


def cmd_export(args) -> int:
    out = args.out
    ext = os.path.splitext(out)[1].lower().lstrip(".")
    if not ext:
        _die("--out 必须带扩展名（.pdf/.png/.svg/.tif）")
    if ext in FORBIDDEN_EXPORT_FORMATS:
        _die(
            f"拒绝导出 .{ext}：数据图用有损格式会被期刊退回。"
            "矢量用 .pdf/.svg/.eps，位图用 .png/.tif（>=300 dpi）。"
        )
    if ext not in SUPPORTED_EXPORT_FORMATS:
        _die(f"不支持的导出格式 .{ext}；可选：{', '.join(sorted(SUPPORTED_EXPORT_FORMATS))}")
    if args.dpi < 72:
        _die("--dpi 至少 72；出版级位图建议 300（线条图 600）")

    fig = _load_figure(args.fig, args.figure_var)
    width_in, height_in = _resolve_size(fig, args.width_cm, args.height_cm)

    try:
        from export_figure import export_figure
    except Exception as exc:  # pragma: no cover
        _die(f"无法加载 export_figure.py：{exc}")

    basename = out[: -(len(ext) + 1)]
    try:
        paths = export_figure(
            fig,
            basename=basename,
            formats=[ext],
            dpi=args.dpi,
            size_inches=(width_in, height_in),
            grayscale_preview=args.grayscale_preview,
            tight=args.tight,
        )
    except Exception as exc:
        _die(f"导出失败：{exc}")
    if not paths:
        _die("导出未写出任何文件")

    if args.width_cm is None:
        _note(
            f"未指定 --width-cm，按脚本自带 figsize 导出（{_inch_to_cm(width_in):.1f} cm 宽）。"
            "投稿图请显式给定栏宽。"
        )
    if args.tight:
        _note("启用了 --tight：bbox 裁剪会改变成品物理尺寸，尺寸校验可能报 WARN。")

    verified = True
    if not args.no_verify:
        from check_figure import check_figure, print_report

        issues, info = check_figure(
            paths[0], min_dpi=args.dpi, target_inches=(width_in, height_in)
        )
        verdict = print_report(paths[0], issues, info)
        verified = verdict != "FAIL"
        if not verified:
            _note("成品校验未通过（见上方 FAIL 项）。")

    payload = {
        "outputs": paths,
        "requested": {
            "format": ext,
            "width_cm": args.width_cm,
            "height_cm": args.height_cm,
            "width_in": round(width_in, 4),
            "height_in": round(height_in, 4),
            "dpi": args.dpi,
        },
        "verified": verified if not args.no_verify else None,
    }
    if args.json:
        print(json.dumps(_jsonable(payload), ensure_ascii=False, indent=2))

    if not args.no_verify and not verified:
        return EXIT_CHECK
    return EXIT_OK


# ---------------------------------------------------------------------------
# check
# ---------------------------------------------------------------------------

def cmd_check(args) -> int:
    from check_figure import SEVERITY, check_figure, print_report

    width_in = _cm_to_inch(args.width_cm) if args.width_cm is not None else None
    height_in = _cm_to_inch(args.height_cm) if args.height_cm is not None else None
    target = (width_in, height_in) if (width_in or height_in) else None

    results = []
    failed = False
    warned = False
    for path in args.paths:
        issues, info = check_figure(path, min_dpi=args.dpi, target_inches=target)
        verdict = print_report(path, issues, info)
        if verdict == "FAIL":
            failed = True
        elif verdict == "WARN":
            warned = True
        results.append(
            {
                "path": path,
                "verdict": verdict,
                "issues": [[severity, message] for severity, message in issues],
                "info": info,
            }
        )

    if args.json:
        print(json.dumps(_jsonable({
            "min_dpi": args.dpi,
            "target_inches": target,
            "results": results,
        }), ensure_ascii=False, indent=2))

    if failed:
        return EXIT_CHECK
    if args.strict and warned:
        _note("strict 模式：存在 WARN 项，按失败处理。")
        return EXIT_CHECK
    return EXIT_OK


# ---------------------------------------------------------------------------
# preview
# ---------------------------------------------------------------------------

def cmd_preview(args) -> int:
    fig = _load_figure(args.fig, args.figure_var)
    if args.width_cm is not None:
        width_in, height_in = _resolve_size(fig, args.width_cm, args.height_cm)
        fig.set_size_inches(width_in, height_in)

    try:
        from visual_qa import audit_layout, print_report, render_preview
    except Exception as exc:  # pragma: no cover
        _die(f"无法加载 visual_qa.py：{exc}")

    try:
        preview_path = render_preview(fig, args.out, dpi=args.dpi)
    except Exception as exc:
        _die(f"渲染预览失败：{exc}")

    print(f"\n--- 程序自检: {args.fig} ---")
    issues = audit_layout(fig)
    verdict = print_report(issues)
    print(f"预览已写出：{preview_path}")
    print(
        "下一步：用 Read 工具读取该 PNG，按 references/figure-playbook.md 的"
        "『视觉复核 8 项』逐条核对；改完重新跑本命令。"
    )

    if args.json:
        print(json.dumps(_jsonable({
            "preview": preview_path,
            "verdict": verdict,
            "issues": [[severity, message] for severity, message in issues],
        }), ensure_ascii=False, indent=2))

    return EXIT_CHECK if verdict == "FAIL" else EXIT_OK


# ---------------------------------------------------------------------------
# argparse
# ---------------------------------------------------------------------------

def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="figure_cli.py",
        description="scipilot-figure-skill 唯一 CLI：数据剖析 / 期刊样式 / 导出 / 成品校验 / 预览自检",
        epilog=(
            "常用流程：profile → setup-style --apply → export → preview → check。\n"
            "profile 与 setup-style 只用标准库；export/preview 需要 matplotlib；"
            "check 的位图检查需要 Pillow，PDF 字体检查需要 pikepdf 或 pypdf。"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument("--version", action="version", version=f"%(prog)s {__version__}")
    sub = parser.add_subparsers(dest="command", metavar="{profile,setup-style,export,check,preview}")

    # profile -------------------------------------------------------------
    p_profile = sub.add_parser(
        "profile",
        help="剖析 CSV/JSON：行列数、缺失率、类型推断、离群值（纯标准库）",
        description="纯标准库 EDA：不依赖 pandas/numpy，拿到数据先看清事实再选图。",
    )
    p_profile.add_argument("source", help="数据文件：.csv / .tsv / .json / .jsonl")
    p_profile.add_argument(
        "--group", action="append", metavar="COLUMN",
        help="分组列（可重复）：报告每个水平的样本量与组合数，n<10 会告警",
    )
    p_profile.add_argument("--delimiter", help="强制 CSV 分隔符（默认自动嗅探）")
    p_profile.add_argument("--json", action="store_true", help="输出机器可读 JSON")
    p_profile.set_defaults(func=cmd_profile)

    # setup-style ---------------------------------------------------------
    p_style = sub.add_parser(
        "setup-style",
        help="输出期刊/演示两套 matplotlib rcParams，或 --apply 写 .mplstyle",
        description=(
            "输出两套 rcParams：期刊预设（nature/science/ieee/general）与 presentation。"
            "默认打印 JSON；--apply 落盘成可用 plt.style.use() 加载的 .mplstyle。"
        ),
    )
    p_style.add_argument(
        "--journal", default="nature",
        choices=["nature", "science", "ieee", "general"],
        help="期刊预设（默认 nature）",
    )
    p_style.add_argument("--lang", default="en", choices=["en", "zh"],
                         help="zh 会写入 CJK 字体候选并关闭负号方框")
    p_style.add_argument(
        "--preset", default="both", choices=["journal", "presentation", "both"],
        help="输出哪套（默认 both：期刊 + 演示）",
    )
    p_style.add_argument(
        "--apply", metavar="PATH",
        help=(
            "写 .mplstyle 文件；--preset both 时 PATH 为 .mplstyle 前缀（生成 "
            "<前缀>.journal.mplstyle / <前缀>.presentation.mplstyle）或目录"
        ),
    )
    p_style.set_defaults(func=cmd_setup_style)

    # export --------------------------------------------------------------
    p_export = sub.add_parser(
        "export",
        help="从绘图脚本导出 PDF/PNG 并按最终物理尺寸 + DPI 校验",
        description=(
            "执行绘图脚本取出 Figure，按 --width-cm 设定最终尺寸后导出单一格式，"
            "并立即复检 DPI 与物理尺寸。脚本需在顶层创建 `fig`（或 build_figure()）。"
        ),
    )
    p_export.add_argument("fig", help="绘图脚本（.py），执行后提供 matplotlib Figure")
    p_export.add_argument("--out", required=True, help="输出文件，如 figs/fig1.pdf 或 figs/fig1.png")
    p_export.add_argument("--dpi", type=int, default=300, help="位图 DPI（默认 300；线条图建议 600）")
    p_export.add_argument("--width-cm", type=float, help="最终宽度（厘米）；Nature 单栏 8.9")
    p_export.add_argument("--height-cm", type=float, help="最终高度（厘米）；缺省按原宽高比")
    p_export.add_argument("--figure-var", default="fig", help="脚本里的 Figure 变量名（默认 fig）")
    p_export.add_argument("--tight", action="store_true", help="bbox_inches='tight'（会改变物理尺寸）")
    p_export.add_argument("--grayscale-preview", action="store_true",
                          help="额外输出灰度预览，用于色盲安全检查")
    p_export.add_argument("--no-verify", action="store_true", help="跳过导出后的尺寸/DPI 复检")
    p_export.add_argument("--json", action="store_true", help="额外输出 JSON 摘要")
    p_export.set_defaults(func=cmd_export)

    # check ---------------------------------------------------------------
    p_check = sub.add_parser(
        "check",
        help="校验成品图 DPI / 物理尺寸 / 字体嵌入",
        description=(
            "逐文件校验：位图查像素/DPI/物理尺寸（Pillow）；PDF 查字体嵌入类型与页面尺寸"
            "（pikepdf 或 pypdf）；两者都缺时打印降级说明，不伪造通过结论。"
        ),
    )
    p_check.add_argument("paths", nargs="+", help="成品图路径（.pdf/.png/.tif/.svg）")
    p_check.add_argument("--dpi", type=int, default=300, help="位图最低 DPI（默认 300）")
    p_check.add_argument("--width-cm", type=float, help="目标宽度（厘米）")
    p_check.add_argument("--height-cm", type=float, help="目标高度（厘米）")
    p_check.add_argument("--strict", action="store_true", help="存在 WARN 也返回非零")
    p_check.add_argument("--json", action="store_true", help="输出机器可读 JSON")
    p_check.set_defaults(func=cmd_check)

    # preview -------------------------------------------------------------
    p_preview = sub.add_parser(
        "preview",
        help="渲染 PNG 预览并做程序化版面自检（缺字/裁切/刻度重叠）",
        description=(
            "导出前先自检：渲染 150 dpi PNG 供 AI 读图，同时程序检测缺字乱码、"
            "文字越界裁切、刻度标签重叠。视觉复核清单见 references/figure-playbook.md。"
        ),
    )
    p_preview.add_argument("fig", help="绘图脚本（.py），执行后提供 matplotlib Figure")
    p_preview.add_argument("--out", default="figs/_preview.png", help="预览 PNG 输出路径")
    p_preview.add_argument("--dpi", type=int, default=150, help="预览 DPI（默认 150）")
    p_preview.add_argument("--width-cm", type=float, help="渲染前设定宽度（厘米）")
    p_preview.add_argument("--height-cm", type=float, help="渲染前设定高度（厘米）")
    p_preview.add_argument("--figure-var", default="fig", help="脚本里的 Figure 变量名")
    p_preview.add_argument("--json", action="store_true", help="输出机器可读 JSON")
    p_preview.set_defaults(func=cmd_preview)

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    if not getattr(args, "command", None):
        parser.print_help()
        return EXIT_INPUT
    try:
        return int(args.func(args))
    except SystemExit as exc:
        return int(exc.code) if isinstance(exc.code, int) else 1
    except KeyboardInterrupt:
        _note("已中断")
        return 130
    except Exception as exc:  # 统一兜底：非零退出，给出可读原因
        _die(f"{args.command} 失败：{exc}")


if __name__ == "__main__":
    sys.exit(main())
