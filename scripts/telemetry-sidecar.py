#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Seelex independent out-of-process telemetry sidecar (zero external dependencies).

Runs as an isolated OS process managed by Hub so monitoring never adds heap
allocations or lock contention to Hub / GUI / sessiond / dot-sessiond.
Emits one NDJSON frame per interval to stdout for Hub Fanout broadcast.

Usage:
  python scripts/telemetry-sidecar.py           # continuous sampling
  python scripts/telemetry-sidecar.py --once    # single sample and exit (for test)
"""
from __future__ import annotations

import argparse
import csv
import datetime as dt
import io
import json
import os
import platform
import re
import subprocess
import sys
import time


_MEM_NUM_RE = re.compile(r"[^\d.]")


def _parse_kb_to_mb(raw: str) -> float | None:
    cleaned = _MEM_NUM_RE.sub("", raw.replace(",", "").replace("\xa0", "").strip())
    if not cleaned:
        return None
    try:
        return round(float(cleaned) / 1024.0, 1)
    except ValueError:
        return None


def _classify_process(image_lower: str, pid: str, hub_pid: str) -> str | None:
    """Map an OS process image name (and optional Hub PID) to a telemetry bucket."""
    if hub_pid and pid == hub_pid:
        return "hub"
    if "seelex-hub" in image_lower or "seelex_hub" in image_lower:
        return "hub"
    if "seelex-gui" in image_lower or "seelex_gui" in image_lower:
        return "gui"
    if "dot-sessiond" in image_lower or "dot_sessiond" in image_lower:
        return "dot"
    if "sessiond" in image_lower:
        return "session"
    return None


def sample_windows_memory() -> dict:
    """Read Working Set memory (MB) of Seelex processes via Windows tasklist."""
    hub_mb = 0.0
    gui_mb = 0.0
    dot_mb = 0.0
    sessions_mb: dict[str, float] = {}
    hub_pid = os.environ.get("SEELEX_HUB_PID", "").strip()

    creationflags = getattr(subprocess, "CREATE_NO_WINDOW", 0)
    try:
        raw_bytes = subprocess.check_output(
            ["tasklist", "/FO", "CSV", "/NH"],
            timeout=3,
            creationflags=creationflags,
        )
    except Exception:
        return {}

    # tasklist may emit UTF-8 or local ANSI codepage (e.g. GBK on zh-CN Windows).
    try:
        out = raw_bytes.decode("utf-8")
    except UnicodeDecodeError:
        out = raw_bytes.decode("mbcs", errors="ignore")

    reader = csv.reader(io.StringIO(out))
    for row in reader:
        if len(row) < 5:
            continue
        image = row[0].strip().lower()
        pid = row[1].strip()
        mb = _parse_kb_to_mb(row[4])
        if mb is None:
            continue

        bucket = _classify_process(image, pid, hub_pid)
        if bucket == "hub":
            hub_mb += mb
        elif bucket == "gui":
            gui_mb += mb
        elif bucket == "dot":
            dot_mb += mb
        elif bucket == "session":
            sessions_mb[f"sessiond-{pid}"] = mb

    mem: dict = {}
    if hub_mb > 0:
        mem["hub_mb"] = round(hub_mb, 1)
    if gui_mb > 0:
        mem["gui_mb"] = round(gui_mb, 1)
    if dot_mb > 0:
        mem["dot_mb"] = round(dot_mb, 1)
    if sessions_mb:
        mem["sessions_mb"] = sessions_mb
    return mem


def sample_posix_memory() -> dict:
    """Read RSS memory (MB) of Seelex processes via ps on Linux/macOS."""
    hub_mb = 0.0
    gui_mb = 0.0
    dot_mb = 0.0
    sessions_mb: dict[str, float] = {}
    hub_pid = os.environ.get("SEELEX_HUB_PID", "").strip()
    try:
        out = subprocess.check_output(
            ["ps", "-eo", "pid=,rss=,comm="],
            text=True,
            encoding="utf-8",
            errors="ignore",
            timeout=3,
        )
    except Exception:
        return {}
    for line in out.splitlines():
        parts = line.strip().split(None, 2)
        if len(parts) < 3:
            continue
        pid, rss_kb, comm = parts
        mb = _parse_kb_to_mb(rss_kb)
        if mb is None:
            continue
        bucket = _classify_process(comm.lower(), pid.strip(), hub_pid)
        if bucket == "hub":
            hub_mb += mb
        elif bucket == "gui":
            gui_mb += mb
        elif bucket == "dot":
            dot_mb += mb
        elif bucket == "session":
            sessions_mb[f"sessiond-{pid.strip()}"] = mb
    mem: dict = {}
    if hub_mb > 0:
        mem["hub_mb"] = round(hub_mb, 1)
    if gui_mb > 0:
        mem["gui_mb"] = round(gui_mb, 1)
    if dot_mb > 0:
        mem["dot_mb"] = round(dot_mb, 1)
    if sessions_mb:
        mem["sessions_mb"] = sessions_mb
    return mem


def collect_sample() -> dict:
    mem = sample_windows_memory() if platform.system() == "Windows" else sample_posix_memory()
    return {
        "at": dt.datetime.now(dt.timezone.utc).isoformat().replace("+00:00", "Z"),
        "source": "builtin",
        "memory": mem,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Seelex out-of-process telemetry sidecar")
    parser.add_argument("--once", action="store_true", help="Emit a single NDJSON frame and exit")
    args = parser.parse_args()

    try:
        interval_ms = max(250, int(os.environ.get("SEELEX_TELEMETRY_INTERVAL_MS", "2000")))
    except ValueError:
        interval_ms = 2000
    while True:
        frame = collect_sample()
        sys.stdout.write(json.dumps(frame, ensure_ascii=False) + "\n")
        sys.stdout.flush()
        if args.once:
            return 0
        time.sleep(interval_ms / 1000.0)


if __name__ == "__main__":
    raise SystemExit(main())
