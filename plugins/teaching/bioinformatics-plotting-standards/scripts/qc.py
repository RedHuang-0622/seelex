#!/usr/bin/env python3
"""生物信息学图表质量检查（QC）。

检查项（全部为确定性判据，不需要人工目视）：
  1. 文件存在、非空、体量不像空白图；
  2. DPI（位图）或物理尺寸（矢量图）是否达到导出档要求；
  3. 像素尺寸与物理尺寸是否落在期刊可接受区间；
  4. 字号下限：SVG 读取显式 font-size；位图按 DPI 反推最小字号可辨识像素；
  5. 色板与背景的 WCAG 2.1 对比度（纯标准库实现，不依赖第三方库）；
  6. 文件命名规范（小写 + 连字符）；
  7. publication/communication 档要求的伴生矢量格式是否齐全。

Pillow 只在读取 PNG/JPEG 位图时延迟导入；SVG/PDF 检查不需要 Pillow。
缺 Pillow 时脚本明确失败（退出码 2）并给出安装命令，不会静默跳过。

用法：
    python scripts/qc.py check figure.png
    python scripts/qc.py check figure.png --mode publication
    python scripts/qc.py check figures/ --json
    python scripts/qc.py check figure.svg --palette "#1E293B,#3B82F6" --background "#FFFFFF"
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

RASTER_SUFFIXES = {".png", ".jpg", ".jpeg"}
VECTOR_SUFFIXES = {".svg", ".pdf"}
SUPPORTED_SUFFIXES = RASTER_SUFFIXES | VECTOR_SUFFIXES

MODES = {
    "publication": {"min_dpi": 600, "require_formats": ("pdf", "svg")},
    "communication": {"min_dpi": 300, "require_formats": ("svg",)},
}

DEFAULT_NAME_PATTERN = r"^[a-z0-9]+(?:-[a-z0-9]+)*\.(?:png|jpe?g|svg|pdf)$"
DEFAULT_PALETTE_BACKGROUND = "#FFFFFF"

# SVG 文本单位换算到英寸；无单位按 CSS px（96 dpi）处理。
_UNIT_TO_INCH = {
    "in": 1.0,
    "cm": 1.0 / 2.54,
    "mm": 1.0 / 25.4,
    "pt": 1.0 / 72.0,
    "pc": 1.0 / 6.0,
    "px": 1.0 / 96.0,
    "": 1.0 / 96.0,
}
_SVG_LENGTH = re.compile(r"^\s*([0-9]*\.?[0-9]+)\s*([a-z%]*)\s*$", re.IGNORECASE)
_SVG_FONT_SIZE = re.compile(
    r"font-size\s*[:=]\s*[\"']?([0-9]*\.?[0-9]+)\s*(px|pt)?", re.IGNORECASE
)
_PDF_MEDIABOX = re.compile(
    rb"/MediaBox\s*\[\s*([-0-9.]+)\s+([-0-9.]+)\s+([-0-9.]+)\s+([-0-9.]+)\s*\]"
)


class PillowMissing(RuntimeError):
    """位图检查需要 Pillow，但当前解释器没有安装。"""


def _load_pillow():
    try:
        from PIL import Image  # noqa: PLC0415 - 延迟导入，保证 --help 与矢量检查可用
    except Exception as exc:  # noqa: BLE001 - 缺库/损坏安装都按"不可用"处理
        raise PillowMissing(str(exc)) from exc
    return Image


def parse_color(value: str) -> tuple[int, int, int]:
    """解析 #rgb、#rrggbb 或 'r,g,b' 为 8 位 RGB 三元组。"""
    text = value.strip().strip("\"'")
    if text.startswith("#"):
        hex_digits = text[1:]
        if len(hex_digits) == 3:
            hex_digits = "".join(ch * 2 for ch in hex_digits)
        if len(hex_digits) != 6 or not re.fullmatch(r"[0-9a-fA-F]{6}", hex_digits):
            raise ValueError(f"非法颜色：{value!r}（支持 #rgb / #rrggbb / r,g,b）")
        return tuple(int(hex_digits[i : i + 2], 16) for i in (0, 2, 4))  # type: ignore[return-value]
    parts = [part.strip() for part in text.split(",")]
    if len(parts) != 3:
        raise ValueError(f"非法颜色：{value!r}（支持 #rgb / #rrggbb / r,g,b）")
    rgb = []
    for part in parts:
        channel = int(part)
        if not 0 <= channel <= 255:
            raise ValueError(f"非法颜色通道：{part!r} 不在 0-255")
        rgb.append(channel)
    return tuple(rgb)  # type: ignore[return-value]


def _linearize(channel: int) -> float:
    srgb = channel / 255.0
    return srgb / 12.92 if srgb <= 0.04045 else ((srgb + 0.055) / 1.055) ** 2.4


def relative_luminance(color: tuple[int, int, int]) -> float:
    """WCAG 2.1 相对亮度。"""
    r, g, b = (_linearize(channel) for channel in color)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def contrast_ratio(first: tuple[int, int, int], second: tuple[int, int, int]) -> float:
    """WCAG 2.1 对比度：(L1 + 0.05) / (L2 + 0.05)。"""
    lum_a, lum_b = relative_luminance(first), relative_luminance(second)
    lighter, darker = max(lum_a, lum_b), min(lum_a, lum_b)
    return (lighter + 0.05) / (darker + 0.05)


def _svg_length_to_inch(raw: str):
    match = _SVG_LENGTH.match(raw or "")
    if not match:
        return None
    value = float(match.group(1))
    unit = match.group(2).lower()
    if unit == "%":
        return None
    return value * _UNIT_TO_INCH.get(unit, 1.0 / 96.0)


def _svg_declared_font_sizes(text: str) -> list[float]:
    """抽取 SVG 里显式的 font-size，统一折算为 pt。"""
    sizes: list[float] = []
    for number, unit in _SVG_FONT_SIZE.findall(text):
        value = float(number)
        sizes.append(value * 0.75 if (unit or "").lower() != "pt" else value)
    return sizes


def _pdf_physical_size(data: bytes):
    match = _PDF_MEDIABOX.search(data)
    if not match:
        return None
    try:
        width_pt = float(match.group(3)) - float(match.group(1))
        height_pt = float(match.group(4)) - float(match.group(2))
    except ValueError:
        return None
    if width_pt <= 0 or height_pt <= 0:
        return None
    return width_pt / 72.0, height_pt / 72.0


def _whitespace_ratio(image) -> float:
    """缩略到 256px 内统计近白像素占比，避免对大图逐像素遍历。"""
    thumb = image.convert("L")
    thumb.thumbnail((256, 256))
    pixels = list(thumb.getdata())
    if not pixels:
        return 0.0
    white = sum(1 for value in pixels if value > 250)
    return white / len(pixels)


def inspect_raster(path: Path, options) -> dict:
    """检查 PNG/JPEG：DPI、像素/物理尺寸、字号可辨识度、空白率。"""
    Image = _load_pillow()
    result = {"kind": path.suffix.lstrip("."), "metrics": {}, "issues": [], "warnings": []}
    with Image.open(path) as image:
        width_px, height_px = image.size
        dpi_info = image.info.get("dpi")
        if isinstance(dpi_info, tuple) and dpi_info and dpi_info[0]:
            dpi = float(dpi_info[0])
        elif isinstance(dpi_info, (int, float)) and dpi_info:
            dpi = float(dpi_info)
        else:
            dpi = None

        result["metrics"]["pixels"] = [width_px, height_px]
        result["metrics"]["dpi"] = dpi

        if dpi is None:
            result["issues"].append(
                "缺少 DPI 元数据（位图导出请显式写 dpi=600/300，不要依赖默认 72）"
            )
        else:
            if dpi < options.min_dpi:
                result["issues"].append(
                    f"DPI 过低：{dpi:g}（要求 >= {options.min_dpi:g}）"
                )
            physical_w = width_px / dpi
            physical_h = height_px / dpi
            result["metrics"]["size_in"] = [round(physical_w, 3), round(physical_h, 3)]
            if not options.min_width_in <= physical_w <= options.max_width_in:
                result["issues"].append(
                    f"物理宽度 {physical_w:.2f} in 超出 [{options.min_width_in:g}, "
                    f"{options.max_width_in:g}] in"
                )
            if not options.min_height_in <= physical_h <= options.max_height_in:
                result["issues"].append(
                    f"物理高度 {physical_h:.2f} in 超出 [{options.min_height_in:g}, "
                    f"{options.max_height_in:g}] in"
                )
            glyph_px = options.min_font_pt / 72.0 * dpi
            result["metrics"]["min_font_px_at_dpi"] = round(glyph_px, 2)
            if glyph_px < options.min_glyph_px:
                result["issues"].append(
                    f"字号下限不可辨识：{options.min_font_pt:g} pt @ {dpi:g} dpi 仅 "
                    f"{glyph_px:.1f} px（要求 >= {options.min_glyph_px:g} px），请提高 DPI "
                    "或放大画布"
                )

        whitespace = _whitespace_ratio(image)
        result["metrics"]["whitespace"] = round(whitespace, 4)
        if whitespace > options.max_whitespace:
            result["issues"].append(
                f"空白过多：{whitespace:.0%} 像素近白（上限 {options.max_whitespace:.0%}）"
            )
    return result


def inspect_svg(path: Path, options) -> dict:
    """检查 SVG：物理尺寸与显式 font-size。"""
    text = path.read_text(encoding="utf-8", errors="replace")
    result = {"kind": "svg", "metrics": {}, "issues": [], "warnings": []}
    svg_tag = re.search(r"<svg\b[^>]*>", text, re.IGNORECASE)
    width = height = None
    if svg_tag:
        tag = svg_tag.group(0)
        width_match = re.search(r'\bwidth\s*=\s*["\']([^"\']+)["\']', tag, re.IGNORECASE)
        height_match = re.search(r'\bheight\s*=\s*["\']([^"\']+)["\']', tag, re.IGNORECASE)
        if width_match:
            width = _svg_length_to_inch(width_match.group(1))
        if height_match:
            height = _svg_length_to_inch(height_match.group(1))
    if width is None or height is None:
        viewbox = re.search(
            r'\bviewBox\s*=\s*["\']([-0-9.\s]+)["\']', text, re.IGNORECASE
        )
        if viewbox:
            parts = [float(part) for part in viewbox.group(1).split()]
            if len(parts) == 4:
                width = width or parts[2] / 96.0
                height = height or parts[3] / 96.0
    if width is None or height is None:
        result["warnings"].append("SVG 未声明 width/height/viewBox，无法校验物理尺寸")
    else:
        result["metrics"]["size_in"] = [round(width, 3), round(height, 3)]
        if not options.min_width_in <= width <= options.max_width_in:
            result["issues"].append(
                f"物理宽度 {width:.2f} in 超出 [{options.min_width_in:g}, "
                f"{options.max_width_in:g}] in"
            )
        if not options.min_height_in <= height <= options.max_height_in:
            result["issues"].append(
                f"物理高度 {height:.2f} in 超出 [{options.min_height_in:g}, "
                f"{options.max_height_in:g}] in"
            )

    font_sizes = _svg_declared_font_sizes(text)
    if font_sizes:
        smallest = min(font_sizes)
        result["metrics"]["min_font_pt"] = round(smallest, 2)
        if smallest < options.min_font_pt:
            result["issues"].append(
                f"字号过小：{smallest:.2f} pt（要求 >= {options.min_font_pt:g} pt）"
            )
    else:
        result["warnings"].append("SVG 未显式声明 font-size，字号下限未校验")
    return result


def inspect_pdf(path: Path, options) -> dict:
    """检查 PDF：MediaBox 物理尺寸（DPI 对标量图不适用）。"""
    data = path.read_bytes()
    result = {"kind": "pdf", "metrics": {}, "issues": [], "warnings": []}
    size = _pdf_physical_size(data)
    if size is None:
        result["warnings"].append("PDF 未解析到 MediaBox，物理尺寸未校验")
        return result
    width, height = size
    result["metrics"]["size_in"] = [round(width, 3), round(height, 3)]
    if not options.min_width_in <= width <= options.max_width_in:
        result["issues"].append(
            f"物理宽度 {width:.2f} in 超出 [{options.min_width_in:g}, "
            f"{options.max_width_in:g}] in"
        )
    if not options.min_height_in <= height <= options.max_height_in:
        result["issues"].append(
            f"物理高度 {height:.2f} in 超出 [{options.min_height_in:g}, "
            f"{options.max_height_in:g}] in"
        )
    return result


def inspect_file(path: Path, options) -> dict:
    result = {
        "path": str(path),
        "passed": True,
        "kind": path.suffix.lstrip(".").lower(),
        "metrics": {},
        "issues": [],
        "warnings": [],
    }
    if not path.exists():
        result["issues"].append("文件不存在")
        result["passed"] = False
        return result
    if not path.is_file():
        result["issues"].append("不是普通文件")
        result["passed"] = False
        return result

    size_kb = path.stat().st_size / 1024.0
    result["metrics"]["size_kb"] = round(size_kb, 1)
    if size_kb < options.min_file_kb:
        result["issues"].append(
            f"文件过小（{size_kb:.1f} KB < {options.min_file_kb:g} KB），可能是空白图"
        )

    if not options.no_name_check and not re.match(options.name_pattern, path.name):
        result["issues"].append(
            f"命名不符合规范：{path.name}（期望 {options.name_pattern}）"
        )

    suffix = path.suffix.lower()
    try:
        if suffix in RASTER_SUFFIXES:
            detail = inspect_raster(path, options)
        elif suffix == ".svg":
            detail = inspect_svg(path, options)
        elif suffix == ".pdf":
            detail = inspect_pdf(path, options)
        else:
            result["issues"].append(
                f"不支持的格式：{suffix or '(无扩展名)'}（支持 png/jpg/svg/pdf）"
            )
            detail = {}
    except PillowMissing:
        raise
    except OSError as exc:
        result["issues"].append(f"读取失败：{exc}")
        detail = {}

    result["kind"] = detail.get("kind", result["kind"])
    result["metrics"].update(detail.get("metrics", {}))
    result["issues"].extend(detail.get("issues", []))
    result["warnings"].extend(detail.get("warnings", []))

    for fmt in options.require_formats:
        if fmt == result["kind"]:
            continue
        companion = path.with_suffix("." + fmt)
        if not companion.exists():
            result["issues"].append(f"缺少伴生格式：{companion.name}")

    if options.palette:
        background = parse_color(options.background)
        for color_text in options.palette:
            color = parse_color(color_text)
            ratio = contrast_ratio(color, background)
            result["metrics"].setdefault("contrast", {})[color_text] = round(ratio, 2)
            if ratio < options.min_contrast:
                result["issues"].append(
                    f"配色对比度不足：{color_text} vs {options.background} = "
                    f"{ratio:.2f}:1（要求 >= {options.min_contrast:g}:1）"
                )

    result["passed"] = not result["issues"]
    return result


def collect_targets(raw_args: list[str]) -> list[Path]:
    targets: list[Path] = []
    for raw in raw_args:
        path = Path(raw)
        if path.is_dir():
            targets.extend(
                sorted(
                    child
                    for child in path.iterdir()
                    if child.is_file() and child.suffix.lower() in SUPPORTED_SUFFIXES
                )
            )
        else:
            targets.append(path)
    return targets


def print_text(results: list[dict]) -> None:
    for result in results:
        status = "PASS" if result["passed"] else "FAIL"
        print(f"[{status}] {result['path']} ({result['kind']})")
        metrics = result["metrics"]
        parts = []
        if metrics.get("dpi"):
            parts.append(f"dpi={metrics['dpi']:g}")
        if metrics.get("pixels"):
            parts.append(f"pixels={metrics['pixels'][0]}x{metrics['pixels'][1]}")
        if metrics.get("size_in"):
            parts.append(f"size={metrics['size_in'][0]:.2f}x{metrics['size_in'][1]:.2f}in")
        if parts:
            print("  " + "  ".join(parts))
        for issue in result["issues"]:
            print(f"  - {issue}")
        for warning in result["warnings"]:
            print(f"  ! {warning}")


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="qc.py",
        description="生物信息学图表质量检查（DPI/尺寸/字号/对比度/命名/伴生格式）。",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=(
            "示例：\n"
            "  python scripts/qc.py check figure.png --mode publication\n"
            "  python scripts/qc.py check figures/ --json\n"
            "  python scripts/qc.py check figure.svg "
            '--palette "#1E293B,#3B82F6" --background "#FFFFFF"\n\n'
            "退出码：0 全部通过；1 存在未通过项；2 用法错误或缺少 Pillow。"
        ),
    )
    subparsers = parser.add_subparsers(dest="command")

    check = subparsers.add_parser(
        "check",
        help="检查一个或多个图片；目录会展开为其中受支持的图",
        description="检查图片的 DPI、物理尺寸、字号下限、色板对比度、命名与伴生格式。",
    )
    check.add_argument("images", nargs="+", metavar="IMG", help="图片文件或目录")
    check.add_argument(
        "--mode",
        choices=sorted(MODES),
        default="publication",
        help="导出档位（publication=600dpi+PDF+SVG；communication=300dpi+SVG）",
    )
    check.add_argument(
        "--json", action="store_true", help="输出机器可读 JSON（stdout）"
    )
    check.add_argument("--min-dpi", type=float, default=None, help="最低 DPI（默认随 --mode）")
    check.add_argument(
        "--min-font-pt", type=float, default=5.0, help="字号下限，单位 pt（默认 5）"
    )
    check.add_argument(
        "--min-glyph-px",
        type=float,
        default=6.0,
        help="位图下最小字号折算后的最低像素高度（默认 6）",
    )
    check.add_argument("--min-width-in", type=float, default=1.0, help="最小物理宽度（英寸）")
    check.add_argument("--max-width-in", type=float, default=12.0, help="最大物理宽度（英寸）")
    check.add_argument("--min-height-in", type=float, default=1.0, help="最小物理高度（英寸）")
    check.add_argument("--max-height-in", type=float, default=12.0, help="最大物理高度（英寸）")
    check.add_argument(
        "--max-whitespace",
        type=float,
        default=0.85,
        help="近白像素占比上限（默认 0.85）",
    )
    check.add_argument("--min-file-kb", type=float, default=10.0, help="文件体量下限（KB）")
    check.add_argument(
        "--palette",
        action="append",
        default=[],
        metavar="COLOR",
        help="参与对比度检查的色板颜色，可重复或逗号分隔（#rgb/#rrggbb/r,g,b）",
    )
    check.add_argument(
        "--background",
        default=DEFAULT_PALETTE_BACKGROUND,
        help=f"对比度计算背景色（默认 {DEFAULT_PALETTE_BACKGROUND}）",
    )
    check.add_argument(
        "--min-contrast",
        type=float,
        default=4.5,
        help="WCAG 最低对比度（AA 正文 4.5，默认 4.5）",
    )
    check.add_argument(
        "--name-pattern",
        default=DEFAULT_NAME_PATTERN,
        help="文件名正则（默认小写+连字符）",
    )
    check.add_argument(
        "--no-name-check", action="store_true", help="跳过命名规范检查"
    )
    check.add_argument(
        "--require-formats",
        default=None,
        help="要求伴生的格式，逗号分隔（默认随 --mode：publication=pdf,svg；communication=svg）",
    )
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    if args.command != "check":
        parser.print_help()
        return 2

    mode = MODES[args.mode]
    if args.min_dpi is None:
        args.min_dpi = mode["min_dpi"]
    if args.require_formats is None:
        args.require_formats = list(mode["require_formats"])
    else:
        args.require_formats = [
            item.strip().lower() for item in args.require_formats.split(",") if item.strip()
        ]

    palette: list[str] = []
    for item in args.palette:
        # 十六进制色板支持逗号分隔；"r,g,b" 是单色，不能按逗号拆。
        if "#" in item:
            palette.extend(part.strip() for part in item.split(",") if part.strip())
        elif item.strip():
            palette.append(item.strip())
    args.palette = palette

    targets = collect_targets(args.images)
    if not targets:
        print("错误：没有找到可检查的图片（支持 png/jpg/svg/pdf）", file=sys.stderr)
        return 2

    results = []
    try:
        for target in targets:
            results.append(inspect_file(target, args))
    except PillowMissing:
        print(
            "[ERROR] 需要 Pillow 读取 PNG/JPEG 位图元数据：pip install Pillow\n"
            "        SVG/PDF 检查不需要 Pillow；安装后可重试。",
            file=sys.stderr,
        )
        return 2
    except ValueError as exc:
        print(f"错误：{exc}", file=sys.stderr)
        return 2

    if args.json:
        print(json.dumps({"mode": args.mode, "results": results}, ensure_ascii=False, indent=2))
    else:
        print_text(results)

    return 0 if all(result["passed"] for result in results) else 1


if __name__ == "__main__":
    raise SystemExit(main())
