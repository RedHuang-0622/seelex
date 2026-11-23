#!/usr/bin/env python3
"""Verify every vendored skill under plugins/ has valid PROVENANCE.md and allowed license."""

from __future__ import annotations

import argparse
import hashlib
from pathlib import Path
import sys

ALLOWED_LICENSES = {
    "MIT",
    "Apache-2.0",
    "BSD-2-Clause",
    "BSD-3-Clause",
    "ISC",
    "CC-BY-4.0",
}


def parse_provenance(path: Path) -> dict[str, dict[str, str]]:
    rows: dict[str, dict[str, str]] = {}
    if not path.exists():
        return rows
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line.startswith("|") or line.startswith("|---") or line.startswith("| skill "):
            continue
        parts = [c.strip() for c in line.strip("|").split("|")]
        if len(parts) < 6:
            continue
        skill, upstream, commit, license_id, sha, redist = parts[:6]
        rows[skill] = {
            "upstream": upstream,
            "commit": commit,
            "license": license_id,
            "sha256": sha,
            "redistributable": redist.lower(),
        }
    return rows


def check_plugins_root(plugins_root: Path, release_mode: bool = False) -> list[str]:
    errors: list[str] = []
    for plugin_dir in sorted(p for p in plugins_root.iterdir() if p.is_dir()):
        prov_path = plugin_dir / "PROVENANCE.md"
        if not prov_path.exists():
            continue
        prov = parse_provenance(prov_path)
        for skill_dir in sorted(d for d in plugin_dir.iterdir() if d.is_dir()):
            skill_md = skill_dir / "SKILL.md"
            if not skill_md.exists():
                continue
            entry = prov.get(skill_dir.name)
            if not entry:
                errors.append(f"{skill_md}: missing entry in {prov_path}")
                continue
            digest = hashlib.sha256(skill_md.read_bytes()).hexdigest()
            if entry["sha256"] and entry["sha256"] != digest:
                errors.append(f"{skill_md}: sha256 mismatch (recorded={entry['sha256']} actual={digest})")
            if entry["redistributable"] == "true":
                if entry["license"] not in ALLOWED_LICENSES:
                    errors.append(
                        f"{skill_md}: license {entry['license']!r} not in allowlist for redistributable skill"
                    )
            elif release_mode:
                errors.append(
                    f"{skill_md}: redistributable=false must be excluded from release package"
                )
    return errors


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--plugins-dir", default="plugins", type=Path)
    parser.add_argument("--release", action="store_true")
    args = parser.parse_args()

    errs = check_plugins_root(args.plugins_dir, release_mode=args.release)
    if errs:
        for e in errs:
            print(f"[provenance] ERROR: {e}", file=sys.stderr)
        return 1
    print(f"[provenance] OK: {args.plugins_dir}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
