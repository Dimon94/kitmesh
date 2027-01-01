"""验证冷启动脚本路径规范化与夹具断言，不启动桌面窗口。"""

import csv
import json
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

from script import verify_lib01_cold_start as runner


def foundation_standardizing_path(path):
    code = (
        "import Foundation; "
        "print((CommandLine.arguments[1] as NSString).standardizingPath)"
    )
    return subprocess.check_output(
        ["swift", "-e", code, str(path)], text=True
    ).strip()


class ColdStartScriptTest(unittest.TestCase):
    @unittest.skipUnless(sys.platform == "darwin", "macOS /var -> /private/var behavior")
    def test_standardize_path_matches_foundation_on_macos(self):
        with tempfile.TemporaryDirectory() as directory:
            temp_root = Path(directory)
            resolved_root = temp_root.resolve()
            self.assertTrue(str(resolved_root).startswith("/private/var/"))

            standardized_from_var = runner.standardize_path(temp_root)
            standardized_from_private = runner.standardize_path(resolved_root)
            self.assertEqual(standardized_from_var, standardized_from_private)
            self.assertTrue(str(standardized_from_var).startswith("/var/"))
            self.assertFalse(str(standardized_from_var).startswith("/private/"))

            target = temp_root / "real-dir"
            target.mkdir()
            alias = temp_root / "link-dir"
            alias.symlink_to(target)
            standardized_alias = runner.standardize_path(alias)
            self.assertEqual(standardized_alias, standardized_from_var / "real-dir")

            if shutil.which("swift"):
                expected = foundation_standardizing_path(resolved_root)
                self.assertEqual(str(standardized_from_private), expected)
                self.assertEqual(
                    foundation_standardizing_path(standardized_from_private),
                    str(standardized_from_private),
                )
                self.assertEqual(
                    foundation_standardizing_path(standardized_alias),
                    str(standardized_alias),
                )

            self.assertEqual(
                runner.standardize_path(Path("/private/tmp/kitmesh-cold-start")),
                Path("/tmp/kitmesh-cold-start"),
            )
            self.assertEqual(
                runner.standardize_path(Path("/tmp/kitmesh-cold-start")),
                Path("/tmp/kitmesh-cold-start"),
            )
            self.assertEqual(
                runner.standardize_path(Path("/private/etc/hosts")),
                Path("/etc/hosts"),
            )
            self.assertEqual(
                runner.standardize_path(Path("/private/variable/not-stripped")),
                Path("/private/variable/not-stripped"),
            )

    def test_run_case_four_combinations_write_standardized_registry(self):
        with tempfile.TemporaryDirectory() as directory:
            raw_root = Path(directory).resolve()
            expected_root = runner.standardize_path(raw_root)
            app = expected_root / "KitMesh.app"

            for mode in ("catalog", "cliTop5"):
                for install_a in (False, True):
                    with self.subTest(mode=mode, install_a=install_a):
                        raw_home = raw_root / f"{mode}-A-{install_a}"
                        expected_home = expected_root / f"{mode}-A-{install_a}"
                        names = (["a"] if install_a else []) + ["b", "startup-witness"]
                        calls = []

                        def fake_start_and_read(
                            passed_app, passed_home, log, index, passed_mode, witness
                        ):
                            calls.append((passed_app, passed_home, log, index, passed_mode, witness))
                            self.assertEqual(passed_home, expected_home)
                            self.assertFalse(str(passed_home).startswith("/private/var/"))

                            registry_path = (
                                passed_home
                                / "Library/Application Support/com.dimon.kitmesh/registry.json"
                            )
                            doc = json.loads(registry_path.read_text(encoding="utf-8"))
                            originals = str(passed_home / "originals")
                            self.assertEqual(
                                doc["projectScanRoots"],
                                [
                                    {
                                        "canonicalPath": f"{originals}/{name}",
                                        "asFoundPath": f"{originals}/{name}",
                                    }
                                    for name in names
                                ],
                            )
                            for entry in doc["managedSkills"]:
                                self.assertEqual(entry["skillSourceKey"], originals)
                                self.assertEqual(entry["upstreamCheckoutCanonicalPath"], originals)
                            for entry in doc["visibilityClaims"]:
                                self.assertEqual(entry["skillSourceKey"], originals)

                            host = passed_home / ".codex/skills"
                            body = host / "b/SKILL.md"
                            marker = host / "b/.kitmesh-managed.json"
                            if not body.exists():
                                body.parent.mkdir(parents=True, exist_ok=True)
                                body.write_text(
                                    "---\nname: b\ndescription: before startup\n---\nOriginal b\n",
                                    encoding="utf-8",
                                )
                                marker.write_text('{"managed":true}\n', encoding="utf-8")

                            rows = [
                                {
                                    "name": name,
                                    "description": witness
                                    if name == "startup-witness"
                                    else "before startup",
                                    "path": str(host / name / "SKILL.md"),
                                }
                                for name in names
                            ]
                            index.parent.mkdir(parents=True, exist_ok=True)
                            if passed_mode == "cliTop5":
                                index.write_text(json.dumps(rows), encoding="utf-8")
                                search_bin = index.parent / "search"
                                search_bin.write_text(
                                    f"#!/bin/sh\necho '{body}'\n", encoding="utf-8"
                                )
                                search_bin.chmod(search_bin.stat().st_mode | stat.S_IXUSR)
                            else:
                                with index.open("w", encoding="utf-8", newline="") as handle:
                                    writer = csv.DictWriter(
                                        handle,
                                        fieldnames=["name", "description", "path"],
                                        delimiter="\t",
                                    )
                                    writer.writeheader()
                                    writer.writerows(rows)

                            pid = 1000 + len(calls)
                            return pid, runner.load_rows(index, passed_mode)

                        with mock.patch.object(
                            runner, "start_and_read", side_effect=fake_start_and_read
                        ):
                            result = runner.run_case(app, raw_home, mode, install_a)

                        self.assertEqual(len(calls), 2)
                        self.assertEqual(result["mode"], mode)
                        self.assertEqual(result["A"], install_a)
                        self.assertEqual(result["pids"], [1001, 1002])
                        self.assertEqual(result["startup_witness"]["description"], "after startup")
                        self.assertEqual(result["B_row"]["name"], "b")

    @unittest.skipUnless(sys.platform == "darwin", "macOS /var -> /private/var behavior")
    def test_start_and_read_matches_resolved_binary_path_in_ps(self):
        with tempfile.TemporaryDirectory() as directory:
            standardized_dir = runner.standardize_path(directory)
            app = standardized_dir / "KitMesh.app"
            app.mkdir()
            index = standardized_dir / "index.json"
            index.write_text(
                json.dumps([{"name": "startup-witness", "description": "before startup"}]),
                encoding="utf-8",
            )
            resolved_binary = f"{app.resolve()}/Contents/MacOS/KitMesh"

            fake_proc = mock.Mock()
            fake_proc.poll.return_value = None
            fake_proc.wait.return_value = 0

            with (
                mock.patch.object(runner.subprocess, "Popen", return_value=fake_proc),
                mock.patch.object(
                    runner.subprocess,
                    "check_output",
                    return_value=f"43210 {resolved_binary}\n",
                ),
                mock.patch.object(runner.os, "kill") as kill_mock,
            ):
                pid, rows = runner.start_and_read(
                    app,
                    standardized_dir,
                    standardized_dir / "initial.log",
                    index,
                    "cliTop5",
                    "before startup",
                )

            self.assertEqual(pid, 43210)
            self.assertEqual(rows["startup-witness"]["description"], "before startup")
            kill_mock.assert_called_once_with(43210, runner.signal.SIGTERM)


if __name__ == "__main__":
    unittest.main()
