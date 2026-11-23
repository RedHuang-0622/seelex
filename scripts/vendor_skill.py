#!/usr/bin/env python3
"""Vendor an open-source SKILL.md into plugins/<plugin>/<skill>/ and record PROVENANCE.md."""

from __future__ import annotations

import argparse
import hashlib
from pathlib import Path

ALLOWED_LICENSES = {
    "MIT",
    "Apache-2.0",
    "BSD-2-Clause",
    "BSD-3-Clause",
    "ISC",
    "CC-BY-4.0",
}


def sha256_hex(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def vendor_skill(
    source_file: Path,
    plugin_dir: Path,
    skill_name: str,
    upstream: str,
    commit: str,
    license_id: str,
    redistributable: bool,
) -> Path:
    if redistributable and license_id not in ALLOWED_LICENSES:
        raise ValueError(
            f"license {license_id!r} is not in allowlist {sorted(ALLOWED_LICENSES)} for redistributable skills"
        )
    raw = source_file.read_bytes()
    digest = sha256_hex(raw)
    target_dir = plugin_dir / skill_name
    target_dir.mkdir(parents=True, exist_ok=True)
    target_skill = target_dir / "SKILL.md"
    target_skill.write_bytes(raw)

    prov_path = plugin_dir / "PROVENANCE.md"
    if not prov_path.exists():
        prov_path.write_text(
            "# Skill Provenance\n\n"
            "| skill | upstream | commit | license | sha256 | redistributable |\n"
            "|---|---|---|---|---|---|\n",
            encoding="utf-8",
        )
    row = f"| {skill_name} | {upstream} | {commit} | {license_id} | {digest} | {'true' if redistributable else 'false'} |\n"
    with prov_path.open("a", encoding="utf-8") as fh:
        fh.write(row)
    return target_skill


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", required=True, type=Path)
    parser.add_argument("--plugin-dir", required=True, type=Path)
    parser.add_argument("--skill", required=True)
    parser.add_argument("--upstream", required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--license", required=True)
    parser.add_argument("--non-redistributable", action="store_true")
    args = parser.parse_args()

    out = vendor_skill(
        source_file=args.source,
        plugin_dir=args.plugin_dir,
        skill_name=args.skill,
        upstream=args.upstream,
        commit=args.commit,
        license_id=args.license,
        redistributable=not args.non_redistributable,
    )
    print(f"vendored {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
