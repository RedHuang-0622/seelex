#!/usr/bin/env python3
# -*- coding: utf-8 -*-

"""
选品分析脚本（唯一入口）：维度交叉矩阵与机会空白点。

输入:
- 解析后的产品 JSON（如 top100_parsed.json）
- 维度对配置 JSON（analyze 子命令）或 --dim1/--dim2（cross / gaps 子命令）

输出:
- cross_analysis.json 或指定输出路径；省略 --output 时打印到 stdout

子命令:
- analyze  按配置批量跑多对维度（--input/--config/--output）
- cross    单对维度的交叉矩阵（--input/--dim1/--dim2/--metrics）
- gaps     单对维度的空白/薄供给列表（--input/--dim1/--dim2/--scarcity-threshold）

三个子命令共用 cross_table / find_gaps / build_pair_analysis，不存在第二份聚合实现。
"""

from __future__ import annotations

import argparse
import json
import sys
from collections import defaultdict
from pathlib import Path


def load_json(path: Path):
    return json.loads(path.read_text(encoding="utf-8"))


def cross_table(products: list[dict], dim1: str, dim2: str, metrics: tuple[str, ...] = ()) -> dict:
    """按两个维度聚合产品数、月销量、月销额，以及可选 metrics 的合计与有效样本数。

    metrics 为空时行为与历史版本一致。`analyze.py` 传入 price/reviews/rating
    复用这一份聚合实现，避免为"已映射列"再写第二个交叉表循环。
    每个指标额外给出 `<metric>_n` 有效样本数，供调用方计算平均值而不是把缺失值当 0。
    """

    def blank_cell() -> dict:
        cell = {"count": 0, "sales": 0, "revenue": 0.0}
        for metric in metrics:
            cell[metric] = 0.0
            cell[f"{metric}_n"] = 0
        return cell

    matrix = defaultdict(lambda: defaultdict(blank_cell))
    for product in products:
        v1 = product.get(dim1, "未知")
        v2 = product.get(dim2, "未知")
        cell = matrix[v1][v2]
        cell["count"] += 1
        cell["sales"] += int(product.get("月销量", 0) or 0)
        cell["revenue"] += float(product.get("月销额", 0) or 0)
        for metric in metrics:
            value = product.get(metric)
            if value is None:
                continue
            cell[metric] += float(value)
            cell[f"{metric}_n"] += 1
    return {k: dict(v) for k, v in matrix.items()}


def find_gaps(matrix: dict, scarcity_threshold: int = 2) -> list[dict]:
    gaps = []
    for dim1_value, dim2_map in matrix.items():
        for dim2_value, metrics in dim2_map.items():
            count = metrics["count"]
            if count <= scarcity_threshold:
                gaps.append(
                    {
                        "维度A值": dim1_value,
                        "维度B值": dim2_value,
                        "组合": f"{dim1_value} × {dim2_value}",
                        "产品数": count,
                        "月销量": metrics["sales"],
                        "状态": "空白" if count == 0 else "薄供给",
                    }
                )
    return sorted(gaps, key=lambda item: (item["产品数"], -item["月销量"]))


def build_pair_analysis(
    products: list[dict],
    dim1: str,
    dim2: str,
    metrics: tuple[str, ...] = (),
    scarcity_threshold: int = 2,
) -> dict:
    """一对维度的完整分析结果：矩阵 + 缺口。所有子命令都只调这一个函数。"""
    matrix = cross_table(products, dim1, dim2, metrics)
    return {
        "dim1": dim1,
        "dim2": dim2,
        "metrics": list(metrics),
        "matrix": matrix,
        "gaps": find_gaps(matrix, scarcity_threshold),
    }


def write_output(data, output: str | None) -> None:
    text = json.dumps(data, ensure_ascii=False, indent=2)
    if output:
        Path(output).write_text(text, encoding="utf-8")
    else:
        sys.stdout.write(text + "\n")


def compile_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="analyze.py",
        description="选品交叉分析：按两个维度聚合产品数/月销量/月销额，并识别空白与薄供给组合。",
        epilog=(
            "示例：\n"
            "  python analyze.py analyze --input top100_parsed.json --config cross_pairs.json --output cross_analysis.json\n"
            "  python analyze.py cross --input top100_parsed.json --dim1 功率 --dim2 容量\n"
            "  python analyze.py gaps --input top100_parsed.json --dim1 功率 --dim2 容量 --scarcity-threshold 2\n"
            "\n"
            "输入 JSON 的顶层必须是产品列表；维度值是产品对象的 key（缺失记为「未知」），"
            "销量/销额固定读「月销量」「月销额」。"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    subparsers = parser.add_subparsers(dest="command", metavar="<command>", required=True)

    analyze = subparsers.add_parser(
        "analyze",
        help="按配置批量分析多对维度",
        description="按 pairs 配置逐对生成矩阵与缺口，输出一个以「维度A×维度B」为 key 的 JSON 对象。",
    )
    analyze.add_argument("--input", "-i", required=True, help="解析后的产品 JSON")
    analyze.add_argument(
        "--config",
        "-c",
        required=True,
        help='维度对配置 JSON：{"pairs": [{"dim1": "...", "dim2": "...", "metrics": [], "scarcity_threshold": 2}]}',
    )
    analyze.add_argument("--output", "-o", required=True, help="输出 JSON")

    cross = subparsers.add_parser(
        "cross",
        help="单对维度的交叉矩阵",
        description="只生成一对维度的交叉矩阵；省略 --output 时打印到 stdout。",
    )
    cross.add_argument("--input", "-i", required=True, help="解析后的产品 JSON")
    cross.add_argument("--dim1", required=True, help="行维度（产品字段名）")
    cross.add_argument("--dim2", required=True, help="列维度（产品字段名）")
    cross.add_argument("--metrics", nargs="*", default=[], help="需要额外求和的数值字段（如 价格 评论数 星级）")
    cross.add_argument("--output", "-o", help="输出 JSON（省略则打印到 stdout）")

    gaps = subparsers.add_parser(
        "gaps",
        help="单对维度的空白/薄供给列表",
        description="只生成一对维度的缺口列表，按产品数升序、月销量降序排序。",
    )
    gaps.add_argument("--input", "-i", required=True, help="解析后的产品 JSON")
    gaps.add_argument("--dim1", required=True, help="行维度（产品字段名）")
    gaps.add_argument("--dim2", required=True, help="列维度（产品字段名）")
    gaps.add_argument(
        "--scarcity-threshold",
        type=int,
        default=2,
        help="产品数不超过该值即记为薄供给（0 只输出空白），默认 2",
    )
    gaps.add_argument("--output", "-o", help="输出 JSON（省略则打印到 stdout）")

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = compile_parser()
    args = parser.parse_args(argv)

    products = load_json(Path(args.input))
    if not isinstance(products, list):
        sys.stderr.write("analyze: --input 顶层必须是产品列表\n")
        return 2

    if args.command == "analyze":
        config = load_json(Path(args.config))
        analyses = {}
        for item in config.get("pairs", []):
            dim1 = item["dim1"]
            dim2 = item["dim2"]
            analyses[f"{dim1}×{dim2}"] = build_pair_analysis(
                products,
                dim1,
                dim2,
                tuple(item.get("metrics", ())),
                item.get("scarcity_threshold", 2),
            )
        write_output(analyses, args.output)
        print(f"analyses={len(analyses)}")
        return 0

    if args.command == "cross":
        result = build_pair_analysis(products, args.dim1, args.dim2, tuple(args.metrics))
        write_output(
            {
                "dim1": result["dim1"],
                "dim2": result["dim2"],
                "metrics": result["metrics"],
                "matrix": result["matrix"],
            },
            args.output,
        )
        print(f"rows={len(result['matrix'])}")
        return 0

    result = build_pair_analysis(
        products, args.dim1, args.dim2, scarcity_threshold=args.scarcity_threshold
    )
    write_output(result["gaps"], args.output)
    print(f"gaps={len(result['gaps'])}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
