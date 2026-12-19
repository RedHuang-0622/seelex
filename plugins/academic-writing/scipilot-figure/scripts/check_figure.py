"""
scipilot-figure-skill :: check_figure.py
========================================
Pre-submission figure compliance audit.

逐文件检查：格式（矢量 vs 位图 vs 不允许的 JPEG）、像素尺寸/DPI、
矢量 PDF 的字体嵌入类型（必须 TrueType/Type 42），输出问题清单。
非破坏性——只读、不修改原图。

Usage
-----
    from check_figure import check_figure, print_report
    issues, info = check_figure("figs/fig1.pdf", min_dpi=300, target_inches=(3.5, 2.625))
    print_report("figs/fig1.pdf", issues, info)

CLI:
    python check_figure.py figs/fig1.pdf figs/fig2.png --min-dpi 300
    python check_figure.py figs/*.pdf --strict   # 任意 FAIL 即 exit 2
"""
from __future__ import annotations

import argparse
import glob
import os
import sys
from typing import Any

JPEG_FORMATS = {"jpg", "jpeg"}
VECTOR_FORMATS = {"pdf", "svg", "eps"}
RASTER_OK_FORMATS = {"png", "tiff", "tif"}

# Severity 序号越高越严重
SEVERITY = {"INFO": 0, "WARN": 1, "FAIL": 2}


def _ext(path: str) -> str:
    return os.path.splitext(path)[1].lower().lstrip(".")


def _check_raster(path: str, ext: str, min_dpi: int,
                  target_inches: tuple[float | None, float | None] | None
                  ) -> tuple[list, dict]:
    """位图（PNG/TIFF/JPEG）合规性检查。"""
    issues: list[tuple[str, str]] = []
    info: dict[str, Any] = {"category": "raster", "ext": ext}

    if ext in JPEG_FORMATS:
        issues.append(("FAIL",
                       "JPEG 不适合线条/文字类数据图（有损压缩）。"
                       "改用 PDF/SVG（矢量）或 PNG/TIFF（位图）。"))

    try:
        from PIL import Image
    except ImportError:
        issues.append(("INFO",
                       "Pillow 未安装，跳过像素/DPI 检查："
                       "pip install Pillow 后可启用。"))
        return issues, info

    try:
        img = Image.open(path)
        info["size_px"] = img.size  # (w, h)
        dpi = img.info.get("dpi")
        info["dpi"] = dpi
    except Exception as e:
        issues.append(("FAIL", f"无法读取图像：{e}"))
        return issues, info

    if dpi is None:
        issues.append(("WARN",
                       "文件未嵌入 DPI 元数据。期刊往往按 DPI 折算最终尺寸，"
                       "请用 fig.savefig(dpi=300) 显式指定。"))
    else:
        dx = dpi[0] if isinstance(dpi, tuple) else dpi
        # PIL roundtrips DPI as float and may give 299.9994 for a value saved
        # at 300; round before compare to absorb that.
        dx_rounded = round(float(dx))
        if dx_rounded < min_dpi:
            issues.append(("FAIL",
                           f"DPI = {dx_rounded} 低于要求的 {min_dpi}。"
                           "重新 savefig(dpi=...) 一次。"))
        if target_inches is not None:
            tw, th = target_inches
            actual_w_in = info["size_px"][0] / float(dx or 1)
            actual_h_in = info["size_px"][1] / float(dx or 1)
            tol = 0.1  # 英寸容差
            bad_w = tw is not None and abs(actual_w_in - tw) > tol
            bad_h = th is not None and abs(actual_h_in - th) > tol
            if bad_w or bad_h:
                issues.append((
                    "WARN",
                    f"实际尺寸 ≈ {actual_w_in:.2f}×{actual_h_in:.2f} in，"
                    f"目标 {tw}×{th} in。请在画图时直接设 figsize=({tw}, {th})，"
                    "不要在 Word/LaTeX 里二次缩放。"
                ))
    return issues, info


def _check_pdf_fonts(path: str) -> list[tuple[str, str]]:
    """检查 PDF 的字体嵌入类型——多家期刊拒收 Type 3 (CFF outlines)。

    解析后端按 pikepdf → pypdf → PyPDF2 顺延；全部缺失时只给降级说明，
    不做任何伪造结论（宁可说"没查到"也不说"通过"）。
    """
    issues: list[tuple[str, str]] = []
    backend = None
    try:
        import pikepdf  # noqa: F401

        backend = "pikepdf"
    except ImportError:
        try:
            from pypdf import PdfReader  # noqa: F401

            backend = "pypdf"
        except ImportError:
            try:
                from PyPDF2 import PdfReader  # noqa: F401

                backend = "PyPDF2"
            except ImportError:
                issues.append(("INFO",
                               "pikepdf / pypdf 均未安装，跳过字体嵌入类型检查"
                               "（降级：仅校验文件存在与扩展名）。"
                               "pip install pikepdf 后可启用。"))
                return issues

    bad_fonts: list[str] = []
    not_embedded: list[str] = []
    try:
        if backend == "pikepdf":
            import pikepdf

            pdf = pikepdf.open(path)
            for page in pdf.pages:
                fonts = page.Resources.get("/Font") if page.Resources is not None else None
                if fonts is None:
                    continue
                for _fname, font in fonts.items():
                    subtype = str(font.get("/Subtype", ""))
                    base = str(font.get("/BaseFont", "?"))
                    descriptor = font.get("/FontDescriptor")
                    embedded = bool(descriptor is not None and any(
                        key in descriptor for key in ("/FontFile", "/FontFile2", "/FontFile3")))
                    if "Type3" in subtype:
                        bad_fonts.append(f"{base} ({subtype})")
                    elif not embedded and "Type1" not in subtype:
                        not_embedded.append(base)
            pdf.close()
        else:
            if backend == "pypdf":
                from pypdf import PdfReader
            else:
                from PyPDF2 import PdfReader
            reader = PdfReader(path)
            for page in reader.pages:
                try:
                    resources = page.get("/Resources")
                    if not resources:
                        continue
                    fonts = resources.get("/Font")
                    if not fonts:
                        continue
                    for _fname, fobj in fonts.items():
                        font = fobj.get_object()
                        subtype = str(font.get("/Subtype", ""))
                        base = str(font.get("/BaseFont", "?"))
                        descriptor = font.get("/FontDescriptor")
                        if descriptor:
                            descriptor = descriptor.get_object()
                            embedded = any(k in descriptor for k in
                                           ("/FontFile", "/FontFile2", "/FontFile3"))
                        else:
                            embedded = False
                        if "Type3" in subtype:
                            bad_fonts.append(f"{base} ({subtype})")
                        elif not embedded and "Type1" not in subtype:
                            not_embedded.append(base)
                except Exception:
                    continue
    except Exception as e:
        issues.append(("WARN", f"PDF 无法解析以检查字体（{backend}）：{e}"))
        return issues

    if bad_fonts:
        issues.append((
            "FAIL",
            f"PDF 中含 Type 3 字体: {', '.join(set(bad_fonts))[:200]}. "
            "Type 3 字体放大后会糊，多家期刊拒收。"
            "在 matplotlib 中设 rcParams['pdf.fonttype'] = 42 重出图。"
        ))
    if not_embedded:
        issues.append((
            "WARN",
            f"PDF 中以下字体可能未嵌入: {', '.join(set(not_embedded))[:200]}. "
            "导致他人电脑打开变成替代字体。"
        ))
    return issues


def _pdf_page_size_inches(path: str) -> tuple[float, float] | None:
    """读取 PDF 首页物理尺寸（英寸）；无解析后端时返回 None。

    PDF 用户单位是 1/72 英寸；期刊按 MediaBox 折算版面，所以矢量图也要
    校验"成品物理尺寸"，不能只信 figsize。
    """
    try:
        import pikepdf

        with pikepdf.open(path) as pdf:
            if len(pdf.pages) == 0:
                return None
            box = pdf.pages[0].MediaBox
            if box is None:
                return None
            width_pt = float(box[2]) - float(box[0])
            height_pt = float(box[3]) - float(box[1])
            if width_pt <= 0 or height_pt <= 0:
                return None
            return (width_pt / 72.0, height_pt / 72.0)
    except ImportError:
        pass
    except Exception:
        return None

    try:
        try:
            from pypdf import PdfReader
        except ImportError:
            from PyPDF2 import PdfReader
        reader = PdfReader(path)
        if len(reader.pages) == 0:
            return None
        box = reader.pages[0].mediabox
        width_pt = float(box.width)
        height_pt = float(box.height)
        if width_pt <= 0 or height_pt <= 0:
            return None
        return (width_pt / 72.0, height_pt / 72.0)
    except Exception:
        return None


def _check_svg(path: str) -> list[tuple[str, str]]:
    """SVG 简检：警告 base64 嵌入的位图（破坏矢量优势）。"""
    issues: list[tuple[str, str]] = []
    try:
        with open(path, encoding="utf-8", errors="ignore") as f:
            head = f.read(50000)
    except Exception as e:
        issues.append(("WARN", f"SVG 读失败: {e}"))
        return issues
    if "data:image/png;base64" in head or "data:image/jpeg;base64" in head:
        issues.append(("WARN",
                       "SVG 中包含 base64 嵌入的位图——会丢失矢量优势。"
                       "检查是否在 plot 中误用了 imshow 或图像贴图。"))
    return issues


def check_figure(path: str, min_dpi: int = 300,
                 target_inches: tuple[float | None, float | None] | None = None
                 ) -> tuple[list[tuple[str, str]], dict]:
    """
    审计一张图。返回 (issues, info)。
    issues: [(severity, message), ...]; severity ∈ {INFO, WARN, FAIL}
    info: 元数据字典（格式、像素、DPI 等）
    """
    issues: list[tuple[str, str]] = []
    info: dict[str, Any] = {"path": path}

    if not os.path.exists(path):
        return [("FAIL", f"文件不存在: {path}")], info

    ext = _ext(path)
    info["ext"] = ext
    info["size_bytes"] = os.path.getsize(path)

    if ext in VECTOR_FORMATS:
        info["category"] = "vector"
        if ext == "pdf":
            issues.extend(_check_pdf_fonts(path))
            size_in = _pdf_page_size_inches(path)
            if size_in is not None:
                info["size_inches"] = size_in
                if target_inches is not None:
                    tw, th = target_inches
                    tol = 0.1
                    bad_w = tw is not None and abs(size_in[0] - tw) > tol
                    bad_h = th is not None and abs(size_in[1] - th) > tol
                    if bad_w or bad_h:
                        target_desc = f"{tw if tw is not None else '?'}×{th if th is not None else '?'}"
                        issues.append((
                            "WARN",
                            f"PDF 页面 ≈ {size_in[0]:.2f}×{size_in[1]:.2f} in，"
                            f"目标 {target_desc} in。请在画图时直接设 "
                            "figsize=(目标宽, 目标高)，不要在 Word/LaTeX 里二次缩放。"
                        ))
        elif ext == "svg":
            issues.extend(_check_svg(path))
    elif ext in RASTER_OK_FORMATS or ext in JPEG_FORMATS:
        sub_issues, sub_info = _check_raster(path, ext, min_dpi, target_inches)
        issues.extend(sub_issues)
        info.update(sub_info)
    else:
        issues.append(("WARN", f"未识别的扩展名: .{ext}"))

    return issues, info


def print_report(path: str, issues: list, info: dict) -> str:
    """以可读格式打印一张图的审计结果，返回 overall verdict 字符串。"""
    print(f"\n--- {path} ---")
    if "category" in info:
        print(f"  category: {info['category']}  ext: {info['ext']}  "
              f"size: {info.get('size_bytes', '?')} B")
    if info.get("size_px"):
        print(f"  pixels: {info['size_px'][0]}x{info['size_px'][1]}  "
              f"dpi: {info.get('dpi')}")
    if info.get("size_inches"):
        w_in, h_in = info["size_inches"]
        print(f"  page size: {w_in:.2f}x{h_in:.2f} in ({w_in * 25.4:.1f}x{h_in * 25.4:.1f} mm)  "
              f"dpi: 不适用（矢量）")

    if not issues:
        print("  [PASS] 无问题。")
        return "PASS"

    max_sev = max(SEVERITY[s] for s, _ in issues)
    verdict = {2: "FAIL", 1: "WARN", 0: "INFO"}[max_sev]
    for severity, msg in sorted(issues, key=lambda x: -SEVERITY[x[0]]):
        print(f"  [{severity}] {msg}")
    print(f"  >>> verdict: {verdict}")
    return verdict


def _cli() -> int:
    p = argparse.ArgumentParser(description="scipilot-figure-skill compliance checker")
    p.add_argument("paths", nargs="+", help="图文件路径，可用 glob")
    p.add_argument("--min-dpi", type=int, default=300)
    p.add_argument("--width-in", type=float, help="目标宽度(英寸)")
    p.add_argument("--height-in", type=float, help="目标高度(英寸)")
    p.add_argument("--strict", action="store_true",
                   help="任意 FAIL 即 exit code 2")
    args = p.parse_args()

    target = None
    if args.width_in and args.height_in:
        target = (args.width_in, args.height_in)

    expanded: list[str] = []
    for pat in args.paths:
        m = glob.glob(pat)
        expanded.extend(m if m else [pat])

    any_fail = False
    for path in expanded:
        issues, info = check_figure(path, min_dpi=args.min_dpi, target_inches=target)
        verdict = print_report(path, issues, info)
        if verdict == "FAIL":
            any_fail = True

    print()
    if args.strict and any_fail:
        print("[scipilot-figure-skill] strict mode: at least one FAIL — exit 2")
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(_cli())
