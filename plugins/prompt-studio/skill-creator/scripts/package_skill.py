#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Seelex package_skill.py —— 把技能目录打包为可分发 .skill（仅标准库 zipfile）。

产物是一个 zip 归档：根条目是技能目录名，内部保留相对路径（SKILL.md、scripts/、
references/...）。默认排除版本库、字节码缓存与操作系统噪声，并用固定时间戳
写出，因此同一份源码重复打包得到字节一致的归档（便于比对与签名）。

用法：
  python scripts/package_skill.py <skill-dir>
  python scripts/package_skill.py <skill-dir> --output build/
  python scripts/package_skill.py <skill-dir> --list
  python scripts/package_skill.py --help
退出码：
  0 = 打包成功（或 --list 成功）
  1 = 技能目录缺少 SKILL.md、name 非法、产物已存在且未加 --force
  2 = 参数错误或读写失败
"""
from __future__ import annotations

import argparse
import json
import re
import sys
import zipfile
from pathlib import Path

NAME_RE = re.compile(r"^[a-z0-9][a-z0-9_-]*$")
EXCLUDED_DIRS = {".git", "__pycache__", ".pytest_cache", ".mypy_cache", ".idea", ".vscode"}
EXCLUDED_FILES = {".DS_Store", "Thumbs.db"}
EXCLUDED_SUFFIXES = {".pyc", ".pyo"}
FIXED_TIMESTAMP = (1980, 1, 1, 0, 0, 0)


def read_skill_name(skill_dir: Path) -> str:
    """从 SKILL.md front matter 取 name；缺失则退回目录名。"""
    skill_md = skill_dir / "SKILL.md"
    if not skill_md.is_file():
        raise ValueError(f"技能目录缺少 SKILL.md：{skill_dir}")
    text = skill_md.read_text(encoding="utf-8", errors="replace").lstrip("\ufeff")
    if text.startswith("---\n"):
        rest = text[len("---\n"):].replace("\r\n", "\n")
        end = rest.find("\n---\n")
        if end >= 0:
            for line in rest[:end].split("\n"):
                if line.startswith("name:"):
                    value = line[len("name:"):].strip().strip("\"'")
                    if value:
                        return value
    return skill_dir.resolve().name


def iter_skill_files(skill_dir: Path):
    """按稳定顺序产出 (绝对路径, 归档内相对路径)，已排除噪声文件。"""
    root = skill_dir.resolve()
    for path in sorted(root.rglob("*")):
        if path.is_dir():
            continue
        rel = path.relative_to(root)
        if any(part in EXCLUDED_DIRS for part in rel.parts):
            continue
        if rel.name in EXCLUDED_FILES or rel.suffix in EXCLUDED_SUFFIXES:
            continue
        yield path, rel


def package(skill_dir: Path, output_dir: Path, force: bool, list_only: bool) -> int:
    root = skill_dir.resolve()
    if not root.is_dir():
        sys.stderr.write(f"package_skill: 技能目录不存在：{skill_dir}\n")
        return 2
    try:
        name = read_skill_name(root)
    except ValueError as exc:
        sys.stderr.write(f"package_skill: {exc}\n")
        return 1
    if not NAME_RE.match(name):
        sys.stderr.write(
            f"package_skill: name={name!r} 不合法，无法生成稳定的包名（需匹配 ^[a-z0-9][a-z0-9_-]*$）\n"
        )
        return 1

    files = list(iter_skill_files(root))
    if not files:
        sys.stderr.write("package_skill: 技能目录没有可打包文件\n")
        return 1

    if list_only:
        for _, rel in files:
            print(f"{name}/{rel.as_posix()}")
        return 0

    output_dir.mkdir(parents=True, exist_ok=True)
    target = output_dir / f"{name}.skill"
    if target.exists() and not force:
        sys.stderr.write(f"package_skill: 产物已存在：{target}（加 --force 覆盖）\n")
        return 1

    try:
        with zipfile.ZipFile(target, "w", compression=zipfile.ZIP_DEFLATED) as archive:
            for path, rel in files:
                info = zipfile.ZipInfo(filename=f"{name}/{rel.as_posix()}", date_time=FIXED_TIMESTAMP)
                info.compress_type = zipfile.ZIP_DEFLATED
                info.external_attr = 0o644 << 16
                archive.writestr(info, path.read_bytes())
    except OSError as exc:
        sys.stderr.write(f"package_skill: 写入 {target} 失败：{exc}\n")
        return 2

    print(json.dumps({
        "skill": name,
        "output": str(target.resolve()),
        "files": len(files),
        "bytes": target.stat().st_size,
    }, ensure_ascii=False))
    return 0


def compile_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="package_skill.py",
        description="把技能目录打包为 <name>.skill（zip，排除 .git/__pycache__/.DS_Store）",
        epilog=(
            "示例：\n"
            "  python scripts/package_skill.py ./my-skill\n"
            "  python scripts/package_skill.py ./my-skill --output build --force"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument("skill_dir", help="技能目录（必须包含 SKILL.md）")
    parser.add_argument("--output", "-o", default=".", help="产物输出目录（默认当前目录）")
    parser.add_argument("--force", action="store_true", help="覆盖已存在的 .skill")
    parser.add_argument("--list", action="store_true", help="只列出将被打包的文件，不写归档")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = compile_parser().parse_args(argv)
    return package(Path(args.skill_dir), Path(args.output), args.force, args.list)


if __name__ == "__main__":
    raise SystemExit(main())
