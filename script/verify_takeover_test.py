"""只运行样本和证据检查，不启动主窗。"""

import json
import subprocess
import tempfile
import unittest
from pathlib import Path

from script import verify_takeover as runner


class TakeoverTest(unittest.TestCase):
    def test_isolated_distribution_and_interruption(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory).resolve()
            runner.build_double(work)
            sample = runner.Sample(work, "mixed")
            self.assertEqual(sample.env["HOME"], str(sample.home))
            self.assertEqual(sample.env["MYGO_DEV_BACKGROUND"], "1")
            self.assertEqual(sample.original["beta"], ["claude", "codex", "cursor"])
            self.assertEqual(sample.original["ghost-skill"], ["codex"])
            self.assertFalse(sample.support.exists())
            sample.block.touch()
            with self.assertRaises(subprocess.CalledProcessError):
                sample.agents("beta", ["cursor", "claude"])
            self.assertEqual(sample.state()["agents"], sample.original)
            sample.block.unlink()
            sample.agents("beta", ["cursor", "claude"])
            self.assertFalse((sample.home / ".codex/skills/beta").exists())
            self.assertEqual(sample.state()["agents"]["beta"], ["claude", "cursor"])
            self.assertEqual(sample.state()["cursor"], sample.cursor)

    def test_reject_false_success_and_mixed_batches(self):
        def stage(status, records):
            return dict(batch=dict(batchID="one", status=status, backupDirectory="backup",
                                   skills=[dict(skillName="beta", phase="completed",
                                                failureReason="受阻")]),
                        records=records, agents={}, cursor="ok", registry={})
        partial = dict(action="one-click-takeover", outcome="partial", takeoverSummary=dict(
            succeededCount=4, failedCount=1, backupPath="backup", toolName="Magpie", isUndo=False))
        undo = dict(action="one-click-takeover", outcome="success", takeoverSummary=dict(
            succeededCount=4, failedCount=0, backupPath="backup", toolName="Magpie", isUndo=True))
        first = stage("completed", [partial])
        blocked = stage("undoing", [partial])
        last = stage("undone", [partial, undo])
        self.assertEqual(runner.joint_evidence(first, blocked, last)["batchID"], "one")
        blocked["records"] = [partial, undo]
        with self.assertRaises(AssertionError):
            runner.joint_evidence(first, blocked, last)
        blocked["records"] = [partial]
        last["batch"]["batchID"] = "other"
        with self.assertRaises(AssertionError):
            runner.joint_evidence(first, blocked, last)

    def test_monitor_failure_and_theme(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            args = runner.parse(["--theme", "dark", "--out", directory, "--background"])
            self.assertEqual(args.theme, "dark")
            with self.assertRaises(RuntimeError):
                with runner.monitor_log(root) as reports:
                    reports.append(dict(samples=5, frontmost=1))
                    raise RuntimeError("场景失败")
            self.assertEqual(json.loads((root / "monitors.json").read_text()), reports)
            with self.assertRaises(AssertionError):
                runner.summary(runner.SCENES, runner.SCENES, reports)
