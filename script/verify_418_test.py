"""只检查合成数据和判据，不开窗口。"""

import json
from pathlib import Path
import tempfile
import unittest

from script import verify_418 as runner


class EntryTest(unittest.TestCase):
    def test_isolated_scenes(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp).resolve()
            runner.update.build_seed(work)
            for scene in runner.SCENES:
                with self.subTest(scene=scene):
                    sample = runner.Sample(work, scene, "dark")
                    self.assertEqual(sample.env["HOME"], str(sample.home))
                    self.assertEqual(sample.env["CFFIXED_USER_HOME"], str(sample.home))
                    self.assertEqual(sample.env["MYGO_DEV_BACKGROUND"], "1")
                    self.assertEqual(sample.env["S1_THEME"], "dark")
                    state = sample.state()
                    self.assertTrue(state["registrySHA256"])
                    path = sample.path
                    if scene in ("old", "shared"):
                        self.assertEqual(path.resolve(), sample.original)
                    elif scene == "broken":
                        self.assertTrue(path.is_symlink())
                        self.assertFalse(path.exists())
                    elif scene == "missing":
                        self.assertFalse(path.exists() or path.is_symlink())
                    elif scene == "unreadable":
                        self.assertEqual(path.stat().st_mode & 0o777, 0)
                    elif scene == "mismatch":
                        self.assertIn("changed", (path / "SKILL.md").read_text())
                    elif scene == "index":
                        self.assertEqual(len(path.read_text().splitlines()), 1)
                    elif scene == "enabled":
                        self.assertTrue((path / "SKILL.md").exists())
                    elif scene == "disabled":
                        self.assertFalse(path.exists())
                    self.assertEqual(sample.state(), state)

    def test_reject_wrong_evidence(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp)
            report = dict(samples=2, frontmost=1)
            with self.assertRaises(AssertionError):
                with runner.monitor_log(output) as reports:
                    reports.append(report)
                    runner.update.summary(runner.SCENES, runner.SCENES, reports)
            self.assertEqual(json.loads((output / "monitors.json").read_bytes()), [report])
            with self.assertRaises(AssertionError):
                runner.check_labels("missing", ["入口缺失", "使用位置", "Codex"], "wrong-path")
            with self.assertRaises(AssertionError):
                runner.check_labels("enabled", ["入口缺失", "probe 档位 按需搜索"], "probe")
