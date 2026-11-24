#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""check_docs_hygiene.py 单元测试（临时目录夹具，不触碰真实仓库文件）。"""

from __future__ import annotations

import datetime as dt
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import check_docs_hygiene as hygiene


class CheckDocsHygieneTest(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory()
        self.repo = pathlib.Path(self._tmp.name)
        self.docs = self.repo / "docs"
        for sub in ("arch", "gui", "product", "research", "test", "devlog"):
            (self.docs / sub).mkdir(parents=True, exist_ok=True)
        (self.docs / "README.md").write_text("# Docs Index\n", encoding="utf-8")
        (self.docs / "arch" / "README.md").write_text("# Arch\n", encoding="utf-8")
        self.today = dt.date(2026, 11, 25)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def test_broken_links_detected_and_code_blocks_ignored(self) -> None:
        (self.docs / "arch" / "target.md").write_text("---\nstatus: active\n---\n# Target\n", encoding="utf-8")
        (self.docs / "arch" / "sample.md").write_text(
            "---\n"
            "status: active\n"
            "---\n"
            "# Sample\n"
            "Valid: [ok](target.md#section)\n"
            "External: [web](https://example.com/nope.md)\n"
            "Anchor: [self](#local)\n"
            "Inline code: `[skip](missing-inline.md)`\n"
            "```markdown\n"
            "[skip-fence](missing-fence.md)\n"
            "```\n"
            "Broken: [bad](../gui/does-not-exist.md)\n",
            encoding="utf-8",
        )

        res = hygiene.run_checks(self.repo, today=self.today)
        self.assertEqual(res.broken_links, ["docs/arch/sample.md:12 -> ../gui/does-not-exist.md"])
        self.assertTrue(res.has_errors)

    def test_root_allowlist_catches_scattered_files_and_dirs(self) -> None:
        (self.docs / "2026-11-04-scattered.md").write_text("# stray\n", encoding="utf-8")
        (self.docs / "random-dir").mkdir()

        res = hygiene.run_checks(self.repo, today=self.today)
        self.assertEqual(
            res.root_errors,
            [
                "docs/2026-11-04-scattered.md (disallowed file in docs/ root)",
                "docs/random-dir/ (disallowed directory in docs/ root)",
            ],
        )
        self.assertTrue(res.has_errors)

    def test_active_quota_warning_and_error_thresholds(self) -> None:
        # 造 16 个包（超过默认 warn=15，未超过 error=25）
        for i in range(1, 17):
            (self.docs / f"2026-09-{i:02d}-topic").mkdir()

        res_warn = hygiene.run_checks(self.repo, today=self.today, quota_warn=15, quota_error=25)
        self.assertEqual(len(res_warn.quota_warnings), 1)
        self.assertEqual(len(res_warn.quota_errors), 0)
        self.assertEqual(len(res_warn.stale_packages), 16)
        self.assertFalse(res_warn.has_errors)

        # 再加 10 个包达到 26 个（超过 error=25）
        for i in range(17, 27):
            (self.docs / f"2026-09-{i:02d}-topic").mkdir()

        res_err = hygiene.run_checks(self.repo, today=self.today, quota_warn=15, quota_error=25)
        self.assertEqual(len(res_err.quota_errors), 1)
        self.assertTrue(res_err.has_errors)

    def test_arch_status_header_and_superseded_by_check(self) -> None:
        (self.docs / "arch" / "no-status.md").write_text("# No Status\nJust text.\n", encoding="utf-8")
        (self.docs / "arch" / "cn-status.md").write_text("# CN\n> 状态：**已实现**\n", encoding="utf-8")
        (self.docs / "arch" / "old.md").write_text(
            "---\nstatus: superseded\nsuperseded_by: missing.md\n---\n# Old\n",
            encoding="utf-8",
        )

        res = hygiene.run_checks(self.repo, today=self.today)
        self.assertEqual(len(res.arch_status_errors), 2)
        self.assertIn("docs/arch/no-status.md", res.arch_status_errors[0])
        self.assertIn("docs/arch/old.md", res.arch_status_errors[1])

    def test_binary_junk_detection(self) -> None:
        pkg = self.docs / "2026-11-20-active"
        pkg.mkdir()
        (pkg / "cache.pyc").write_bytes(b"pyc")
        (pkg / "big.log").write_bytes(b"x" * (101 * 1024))
        (pkg / "small.log").write_bytes(b"ok")

        res = hygiene.run_checks(self.repo, today=self.today)
        self.assertEqual(len(res.binary_junk), 2)
        self.assertTrue(res.has_errors)

    def test_plan_archive_protects_memory_and_agents_authorities(self) -> None:
        (self.docs / "2026-09-08-session-storage").mkdir()
        (self.docs / "2026-09-08-session-storage" / "my_design.md").write_text("# Design\n", encoding="utf-8")
        (self.docs / "2026-08-01-old-pack").mkdir()
        (self.docs / "2026-08-01-old-pack" / "README.md").write_text("# Old Pack\n", encoding="utf-8")
        (self.docs / "2026-11-20-recent-pack").mkdir()

        (self.repo / "MEMORY.md").write_text(
            "权威口径：`docs/2026-09-08-session-storage/my_design.md`\n",
            encoding="utf-8",
        )

        plan = hygiene.build_archive_plan(self.repo, today=self.today, active_days=30)
        protected_names = [x["name"] for x in plan["protected_authority"]]
        archive_names = [x["name"] for x in plan["archive_candidates"]]
        active_names = [x["name"] for x in plan["active_packages"]]

        self.assertEqual(protected_names, ["2026-09-08-session-storage"])
        self.assertEqual(archive_names, ["2026-08-01-old-pack"])
        self.assertEqual(active_names, ["2026-11-20-recent-pack"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
