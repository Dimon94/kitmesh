"""只验证 M08 驱动合同，不启动窗口。"""

import contextlib
import io
from pathlib import Path
import unittest

from script import verify_update as update


class UpdateVerification(unittest.TestCase):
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
