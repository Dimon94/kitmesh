"""只验证合成数据、结果判据和并排产物，不启动桌面进程。"""

import base64
import json
from pathlib import Path
import tempfile
import unittest

from script import verify_remove as runner


class RemoveTest(unittest.TestCase):
    def test_isolation_and_evidence(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp).resolve()
            runner.update.build_seed(work)
            for mode in ("managed", "lost", "partial"):
                sample = runner.Sample(work, mode, "dark")
                self.assertEqual(sample.env["HOME"], str(sample.home))
                self.assertEqual(sample.env["CFFIXED_USER_HOME"], str(sample.home))
                self.assertEqual(sample.env["MYGO_DEV_BACKGROUND"], "1")
                self.assertEqual(sample.env["S1_THEME"], "dark")
                before = sample.state()
                self.assertEqual(len(before["registry"]["visibilityClaims"]), 2)
                self.assertEqual(before["original"] is None, mode == "lost")
                self.assertTrue(all((value is None) == (mode == "lost")
                                    for value in before["entries"].values()))
                with self.assertRaises(AssertionError):
                    runner.check_result(mode, before, before)
                after = json.loads(json.dumps(before))
                if mode != "lost":
                    for key in after["entries"]:
                        self.assertIn("probe", after["indexes"][key])
                        after["entries"][key] = None
                        after["indexes"][key] = before["indexes"][key].splitlines(True)[0]
                if mode != "partial":
                    after["registry"]["managedSkills"] = []
                    after["registry"]["visibilityClaims"] = []
                    after["registry"]["projectScanRoots"] = [] if mode == "lost" else before["registry"]["projectScanRoots"]
                    after["registrySHA256"] = "changed"
                runner.check_result(mode, before, after)
                after["original"] = {"SKILL.md": "changed"}
                with self.assertRaises(AssertionError):
                    runner.check_result(mode, before, after)

    def test_monitor_log_on_failure(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp)
            sample = dict(samples=5, frontmost=1)
            with self.assertRaises(AssertionError):
                with runner.monitor_log(output) as reports:
                    reports.append(sample)
                    runner.update.summary(runner.SCENES, runner.SCENES, reports)
            self.assertEqual(json.loads((output / "monitors.json").read_bytes()), [sample])

    def test_compare_needs_both_first_version_scenes(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp)
            v1 = output / "swift"
            v1.mkdir()
            png = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
            for name in runner.SCENES:
                (output / name).mkdir()
                (output / name / "window.png").write_bytes(png)
            (v1 / "menu.png").write_bytes(png)
            with self.assertRaises(FileNotFoundError):
                runner.compare(output, v1)
            (v1 / "result.png").write_bytes(png)
            runner.compare(output, v1)
            html = (output / "compare-v1.html").read_text()
            self.assertIn("第一版", html)
            self.assertEqual(html.count("data:image/png;base64,"), 4)
