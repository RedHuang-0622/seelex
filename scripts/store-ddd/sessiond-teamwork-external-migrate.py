#!/usr/bin/env python3
"""M3-2 (store/teamwork) external dependency migration script.

Follows docs/2026-10-27-store-ddd-split/external-change-protocol.md:
- Validates worktree root, branch prefix codex/store-ddd-, checkpoint SHA, and pre-change SHA-256.
- Computes all transformations in memory before writing via temp file + rename.
- Records a rollback journal in system temp dir and supports --rollback <journal>.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path


def fail(msg: str) -> None:
    print(f"M3-2 migration: {msg}", file=sys.stderr)
    raise SystemExit(2)


def run_git(worktree: Path, *args: str, check: bool = True) -> subprocess.CompletedProcess[str]:
    res = subprocess.run(
        ["git", *args],
        cwd=worktree,
        text=True,
        capture_output=True,
        check=False,
    )
    if check and res.returncode != 0:
        fail(f"git {' '.join(args)} failed:\n{res.stdout}{res.stderr}")
    return res


def sha256_lf(path: Path) -> str:
    return hashlib.sha256(path.read_bytes().replace(b"\r\n", b"\n")).hexdigest()


def replace_once(text: str, old: str, new: str, label: str) -> str:
    count = text.count(old)
    if count != 1:
        fail(f"{label}: expected 1 occurrence of target snippet, got {count}")
    return text.replace(old, new, 1)


def replace_all(text: str, old: str, new: str, label: str, min_count: int = 1) -> str:
    count = text.count(old)
    if count < min_count:
        fail(f"{label}: expected >= {min_count} occurrences of {old!r}, got {count}")
    return text.replace(old, new)


def transform_file(relative: str, text: str) -> str:
    if relative == "store/internal/layout/layout.go":
        return replace_once(
            text,
            "// ModuleID identifies one independently published metadata head.\ntype ModuleID string\n",
            "// ModuleID identifies one independently published metadata head.\ntype ModuleID string\n\n// ModuleTeamwork 是 teamwork 计划 head 的模块身份（metadata/teamwork.json）。\n// 定义在布局机制包，根 store 与 store/teamwork 共用同一事实源，根 store 不必反向 import 领域包。\nconst ModuleTeamwork ModuleID = \"teamwork\"\n",
            relative,
        )
    if relative == "store/teamwork/store.go":
        return replace_once(
            text,
            'const ModuleID storelayout.ModuleID = "teamwork"',
            "const ModuleID = storelayout.ModuleTeamwork",
            relative,
        )
    if relative == "store/module_heads.go":
        text = replace_once(
            text,
            '\tstoreteamwork "github.com/RedHuang-0622/seelex/store/teamwork"\n',
            "",
            relative + ":import",
        )
        text = replace_once(
            text,
            "\tmoduleTeamwork storageModule = storeteamwork.ModuleID\n",
            "\tmoduleTeamwork storageModule = storelayout.ModuleTeamwork\n",
            relative + ":moduleTeamwork",
        )
        text = replace_once(
            text,
            "\tteamwork *storeteamwork.Store\n",
            "",
            relative + ":field",
        )
        text = replace_once(
            text,
            "\tstore.teamwork = storeteamwork.New(store.layout)\n",
            "",
            relative + ":init",
        )
        return text
    if relative == "store/stores.go":
        text = replace_once(
            text,
            '\tstoreteamwork "github.com/RedHuang-0622/seelex/store/teamwork"\n',
            "",
            relative + ":import",
        )
        text = replace_once(
            text,
            "\tTeamwork        *storeteamwork.Store\n",
            "\tLayout          *storelayout.Layout\n",
            relative + ":field",
        )
        text = replace_once(
            text,
            "\t\tTeamwork:        layout.teamwork,\n",
            "\t\tLayout:          layout.layout,\n",
            relative + ":init",
        )
        return text
    if relative == "boot/sessiondapp/sessiond_assembly.go":
        text = replace_once(
            text,
            '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n',
            '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n\tstoreteamwork "github.com/RedHuang-0622/seelex/store/teamwork"\n',
            relative + ":import",
        )
        text = replace_once(
            text,
            "\tif table.AssembleTeamwork {\n\t\tif err := ConfigureTeamwork(runtime, st.Teamwork, st.Boards, workspaces, runtimeLimits, out.TeamworkResetter); err != nil {\n",
            "\tif table.AssembleTeamwork {\n\t\tif err := ConfigureTeamwork(runtime, storeteamwork.New(st.Layout), st.Boards, workspaces, runtimeLimits, out.TeamworkResetter); err != nil {\n",
            relative + ":call",
        )
        return text
    if relative == "boot/hubapp/hub.go":
        text = replace_once(
            text,
            '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n',
            '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n\tstoreteamwork "github.com/RedHuang-0622/seelex/store/teamwork"\n',
            relative + ":import",
        )
        text = replace_once(
            text,
            "\t\treclaimTeams = eventHistoryStores.Teamwork\n",
            "\t\treclaimTeams = storeteamwork.New(eventHistoryStores.Layout)\n",
            relative + ":reclaim",
        )
        return text
    if relative == "store/test_compat_forwarding_test.go":
        return replace_all(
            text,
            "repository.layout.teamwork.",
            "storeteamwork.New(repository.layout.layout).",
            relative,
            min_count=6,
        )
    if relative == "store/absent_state_reads_test.go":
        return replace_all(
            text,
            "repository.layout.teamwork.",
            "storeteamwork.New(repository.layout.layout).",
            relative,
            min_count=2,
        )
    if relative == "store/teamwork_test.go":
        return replace_all(
            text,
            "repository.layout.teamwork.",
            "storeteamwork.New(repository.layout.layout).",
            relative,
            min_count=4,
        )
    if relative == "boot/hubapp/hub_reclaim_test.go":
        text = replace_once(
            text,
            "\tkey := dto.SessionKey{ProjectID: workspace.ID, SessionID: mainID}\n\tif err := stores.Teamwork.WritePlan(",
            "\tkey := dto.SessionKey{ProjectID: workspace.ID, SessionID: mainID}\n\tteamworkStore := storeteamwork.New(stores.Layout)\n\tif err := teamworkStore.WritePlan(",
            relative + ":write",
        )
        text = replace_once(
            text,
            "stores.Teamwork.AppendBinding(",
            "teamworkStore.AppendBinding(",
            relative + ":append",
        )
        text = replace_once(
            text,
            "newHubSubsessionReclaimer(stores.Teamwork,",
            "newHubSubsessionReclaimer(teamworkStore,",
            relative + ":reclaimer",
        )
        return text
    if relative == "backend/engine/assemble/runtime_teamwork_board_archive_test.go":
        text = replace_once(
            text,
            '\t"github.com/RedHuang-0622/seelex/store"\n',
            '\t"github.com/RedHuang-0622/seelex/store"\n\tstoreteamwork "github.com/RedHuang-0622/seelex/store/teamwork"\n',
            relative + ":import",
        )
        text = replace_once(
            text,
            "\tplans := stores.Teamwork\n",
            "\tplans := storeteamwork.New(stores.Layout)\n",
            relative + ":plans",
        )
        return text
    if relative == "test/teamwork_headless_smoke_test.go":
        return replace_once(
            text,
            "\t\t\trepo := st.Teamwork\n",
            "\t\t\trepo := storeteamwork.New(st.Layout)\n",
            relative + ":repo",
        )
    fail(f"unsupported target file: {relative}")
    return text


def atomic_write(path: Path, data: bytes) -> None:
    tmp = path.with_suffix(path.suffix + ".m32.tmp")
    tmp.write_bytes(data)
    os.replace(tmp, path)


def validate_env(worktree: Path, branch: str, checkpoint: str, manifest: dict) -> None:
    if not worktree.is_dir():
        fail(f"worktree does not exist: {worktree}")
    root = Path(run_git(worktree, "rev-parse", "--show-toplevel").stdout.strip()).resolve()
    if root != worktree.resolve():
        fail(f"worktree mismatch: got {root}, want {worktree.resolve()}")
    cur_branch = run_git(worktree, "branch", "--show-current").stdout.strip()
    if cur_branch != branch or not cur_branch.startswith("codex/store-ddd-"):
        fail(f"branch mismatch: got {cur_branch!r}, want {branch!r}")
    head = run_git(worktree, "rev-parse", "HEAD").stdout.strip()
    if checkpoint and head != checkpoint:
        fail(f"HEAD {head} != --checkpoint {checkpoint}")
    if manifest.get("execution", {}).get("worktree_branch") != branch:
        fail("manifest worktree_branch mismatch")


def do_rollback(journal_path: Path) -> None:
    journal = json.loads(journal_path.read_text(encoding="utf-8"))
    worktree = Path(journal["worktree"])
    for rel, info in journal["files"].items():
        backup = Path(info["backup"])
        target = worktree / rel
        shutil.copy2(backup, target)
        got = sha256_lf(target)
        if got != info["pre_sha256"]:
            fail(f"rollback hash mismatch for {rel}: got {got}, want {info['pre_sha256']}")
    print(f"rollback succeeded: restored {len(journal['files'])} files from {journal_path}")


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--manifest", type=Path)
    parser.add_argument("--checkpoint", default="")
    parser.add_argument("--worktree", type=Path)
    parser.add_argument("--branch", default="")
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--rollback", type=Path)
    args = parser.parse_args()

    if args.rollback:
        do_rollback(args.rollback)
        return

    if not args.manifest or not args.worktree or not args.branch:
        fail("--manifest, --worktree, and --branch are required")
    if args.dry_run == args.apply:
        fail("specify exactly one of --dry-run or --apply")

    manifest = json.loads(args.manifest.read_text(encoding="utf-8"))
    validate_env(args.worktree, args.branch, args.checkpoint, manifest)

    files = manifest.get("files", [])
    if not files:
        fail("manifest files list is empty")

    planned: dict[str, tuple[str, str, bytes]] = {}
    for entry in files:
        rel = entry["path"]
        if Path(rel).is_absolute() or ".." in Path(rel).parts:
            fail(f"unsafe path: {rel}")
        if rel.startswith((".seelex/", "config/", "dist/")):
            fail(f"forbidden user-data path: {rel}")
        target = args.worktree / rel
        if not target.is_file():
            fail(f"missing target: {rel}")
        actual = sha256_lf(target)
        if actual != entry["sha256"]:
            fail(f"stale manifest for {rel}: actual {actual} != manifest {entry['sha256']}")
        orig_bytes = target.read_bytes()
        crlf = b"\r\n" in orig_bytes
        orig_text = orig_bytes.decode("utf-8").replace("\r\n", "\n")
        new_text = transform_file(rel, orig_text)
        if new_text == orig_text:
            fail(f"no-op transformation for {rel}")
        out_bytes = (new_text.replace("\n", "\r\n") if crlf else new_text).encode("utf-8")
        planned[rel] = (actual, hashlib.sha256(new_text.encode("utf-8")).hexdigest(), out_bytes)

    if args.dry_run:
        print(f"dry-run OK: {len(planned)} files validated and planned:")
        for rel, (pre, post, _) in planned.items():
            print(f"  {rel}: {pre[:12]} -> {post[:12]}")
        return

    journal_dir = Path(tempfile.mkdtemp(prefix="seelex-store-ddd-M3-2-"))
    journal_path = journal_dir / "journal.json"
    journal_files: dict[str, dict[str, str]] = {}
    written: list[str] = []
    try:
        for rel, (pre, post, out_bytes) in planned.items():
            src = args.worktree / rel
            bkp = journal_dir / "backup" / rel
            bkp.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(src, bkp)
            journal_files[rel] = {
                "backup": str(bkp),
                "pre_sha256": pre,
                "post_sha256": post,
            }
            atomic_write(src, out_bytes)
            written.append(rel)
    except Exception as exc:
        for rel in written:
            shutil.copy2(journal_files[rel]["backup"], args.worktree / rel)
        journal_path.write_text(
            json.dumps(
                {
                    "worktree": str(args.worktree.resolve()),
                    "branch": args.branch,
                    "checkpoint": args.checkpoint,
                    "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                    "error": str(exc),
                    "files": journal_files,
                },
                indent=2,
            ),
            encoding="utf-8",
        )
        fail(f"apply failed ({exc}); restored {len(written)} files; journal={journal_path}")

    go_files = [str(args.worktree / rel) for rel in planned if rel.endswith(".go")]
    if go_files:
        fmt = subprocess.run(["gofmt", "-w", *go_files], capture_output=True, text=True, check=False)
        if fmt.returncode != 0:
            fail(f"gofmt failed: {fmt.stderr}")

    journal_path.write_text(
        json.dumps(
            {
                "worktree": str(args.worktree.resolve()),
                "branch": args.branch,
                "checkpoint": args.checkpoint,
                "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                "files": journal_files,
            },
            indent=2,
        ),
        encoding="utf-8",
    )
    print(f"apply OK: updated {len(planned)} files; journal={journal_path}")


if __name__ == "__main__":
    main()
