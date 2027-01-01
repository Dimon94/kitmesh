"""只验证 M08 驱动合同，不启动窗口。"""

import contextlib
import io
from pathlib import Path
import tempfile
import json
import unittest
from unittest.mock import patch

from script import verify_update as update


class UpdateVerification(unittest.TestCase):
    def test_indexed_entry(self):
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "source"
            entry = Path(directory) / "entry"
            update.desktop.write_skill(source, "probe", "读取资源")
            (source / "scripts").mkdir()
            (source / "scripts/run").write_text("echo new\n")
            (source / "resource.txt").write_text("目标资源\n")
            entry.mkdir()
            for name in ("scripts", "resource.txt"):
                (entry / name).symlink_to(source / name)
            doc = entry / "SKILL.md"
            indexed = "---\nname: probe\ndescription: 读取资源\ndisable-model-invocation: true\n---\n# 读取资源\n"
            doc.write_text(indexed)
            self.assertEqual(update.files(entry)["scripts/run"], update.files(source)["scripts/run"])
            update.verify_entry(source, entry)
            for change in [indexed.replace("true", "false"), indexed.replace("# 读取资源", "# 旧正文")]:
                doc.write_text(change)
                with self.assertRaises(AssertionError):
                    update.verify_entry(source, entry)
            doc.write_text(indexed)
            (entry / "scripts").unlink()
            (entry / "scripts").mkdir()
            (entry / "scripts/run").write_text("echo old\n")
            with self.assertRaises(AssertionError):
                update.verify_entry(source, entry)

    def test_failure_keeps_monitor(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(update.subprocess, "Popen") as launch:
            observer = launch.return_value.__enter__.return_value
            observer.stdout.readline.return_value = "ready\n"
            observer.communicate.return_value = ('{"samples":18,"frontmost":1}', None)
            observer.returncode = 0
            path = Path(directory)
            with self.assertRaisesRegex(RuntimeError, "场景失败"):
                with update.foreground_monitor(path, [], path):
                    raise RuntimeError("场景失败")
            self.assertEqual(json.loads((path / "monitors.json").read_bytes()),
                             [dict(samples=18, frontmost=1)])

    def test_arguments(self):
        args = update.parse(["--out", "proof", "--theme", "dark", "--background"])
        self.assertEqual((args.out, args.theme, args.background), (Path("proof"), "dark", True))
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            update.parse(["--out", "proof", "--theme", "auto"])

    def test_required_scenes(self):
        self.assertEqual(update.SCENES, (
            "counts", "select-all", "clear-all", "row", "selected", "cancel",
            "reselect", "direct", "all", "s8-plan", "s8-result", "s8-reopen",
            "s13-first", "s13-history", "s13-locate", "s13-retry", "s13-second",
            "s13-both"))
        self.assertEqual(len(set(update.SCENES)), len(update.SCENES))

    def test_no_empty_or_partial_pass(self):
        for expected, actual in [((), []), (("a",), []), (("a", "b"), ["a"]),
                                 (("a", "b"), ["a", "a"]), (("a",), ["a", "b"])]:
            with self.subTest(actual=actual), self.assertRaises(AssertionError):
                update.summary(expected, actual, [])

    def test_summary(self):
        samples = [{"samples": 41, "frontmost": 0}]
        self.assertEqual(update.summary(("a", "b"), ["a", "b"], samples),
                         dict(count=2, scenes=["a", "b"], monitors=samples))

    def test_background_requires_samples_without_activation(self):
        for samples, active in [(0, 0), (21, 1)]:
            with self.assertRaises(AssertionError):
                update.summary(("a",), ["a"], [dict(samples=samples, frontmost=active)])

    def test_only_terminal_receipts_for_this_path(self):
        item = dict(updateRunPlan=dict(checkoutCanonicalPath="/B"), updateRunPhase="terminal",
                    outcome="failed", updateFailureReason="lock-busy")
        rows = [dict(item, updateRunPhase="started"), dict(item, updateRunPlan=dict(
            checkoutCanonicalPath="/A")), item, dict(action="check-run")]
        self.assertEqual(update.receipts(rows, Path("/B")), [item])


if __name__ == "__main__":
    unittest.main()
