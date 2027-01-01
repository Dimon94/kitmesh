"""验证冷启动脚本路径规范化与夹具断言，不启动桌面窗口。"""

import contextlib
import csv
import io
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

from script import verify_lib01_cold_start as runner


def foundation_paths(paths):
    code = (
        "import Foundation; "
        "for arg in CommandLine.arguments.dropFirst() { "
        "let ns = arg as NSString; "
        "print(ns.standardizingPath + \"\\t\" + ns.resolvingSymlinksInPath) "
        "}"
    )
    output = subprocess.check_output(
        ["swift", "-e", code, *(str(p) for p in paths)], text=True
    )
    return [tuple(line.split("\t", 1)) for line in output.splitlines()]


class ColdStartScriptTest(unittest.TestCase):
    @unittest.skipUnless(sys.platform == "darwin", "macOS /var and /tmp symlink behavior")
    def test_standardize_path_matches_foundation_on_macos(self):
        has_swift = shutil.which("swift") is not None
        for base in ("/var/tmp", "/tmp"):
            with self.subTest(base=base), tempfile.TemporaryDirectory(dir=base) as directory:
                temp_root = Path(directory)
                resolved_root = temp_root.resolve()
                self.assertTrue(str(resolved_root).startswith(f"/private{base}/"))

                standardized_from_link = runner.standardize_path(temp_root)
                standardized_from_private = runner.standardize_path(resolved_root)
                self.assertEqual(standardized_from_link, standardized_from_private)
                self.assertTrue(str(standardized_from_link).startswith(f"{base}/"))
                self.assertFalse(str(standardized_from_link).startswith("/private/"))

                target = temp_root / "real-dir"
                target.mkdir()
                alias = temp_root / "link-dir"
                alias.symlink_to(target)
                standardized_alias = runner.standardize_path(alias)
                self.assertEqual(standardized_alias, standardized_from_link / "real-dir")

                missing_via_link = temp_root / "missing"
                missing_via_private = resolved_root / "missing"
                self.assertEqual(runner.standardize_path(missing_via_link), missing_via_link)
                self.assertEqual(runner.standardize_path(missing_via_private), missing_via_private)

                if has_swift:
                    direct_samples = (
                        temp_root,
                        resolved_root,
                        missing_via_link,
                        missing_via_private,
                    )
                    direct_got = [str(runner.standardize_path(sample)) for sample in direct_samples]
                    foundation_direct = foundation_paths(direct_samples)
                    foundation_idempotent = foundation_paths([*direct_got, str(standardized_alias)])
                    for got, (std_expected, _) in zip(direct_got, foundation_direct):
                        self.assertEqual(got, std_expected)
                    for got, (std_again, _) in zip(
                        [*direct_got, str(standardized_alias)], foundation_idempotent
                    ):
                        self.assertEqual(std_again, got)
                    _, resolved_alias_expected = foundation_paths([alias])[0]
                    self.assertEqual(str(standardized_alias), resolved_alias_expected)

        self.assertEqual(
            runner.standardize_path(Path("/private/etc/hosts")),
            Path("/etc/hosts"),
        )
        missing_etc = Path("/private/etc/kitmesh-missing-fixture")
        self.assertEqual(runner.standardize_path(missing_etc), missing_etc)
        if has_swift:
            std_etc, _ = foundation_paths([missing_etc])[0]
            self.assertEqual(str(runner.standardize_path(missing_etc)), std_etc)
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
                            self.assertFalse(str(passed_home).startswith("/private/"))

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

            with mock.patch.object(runner.subprocess, "Popen", return_value=fake_proc), \
                    mock.patch.object(
                        runner.subprocess,
                        "check_output",
                        return_value=f"43210 {resolved_binary}\n",
                    ), \
                    mock.patch.object(runner.os, "kill") as kill_mock:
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

    def test_main_resolves_symlink_before_dotdot_for_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            front = root / "front"
            back_nested = root / "back" / "nested"
            front.mkdir(parents=True)
            back_nested.mkdir(parents=True)
            (front / "alias").symlink_to(back_nested)

            built_app = root / ".build/DerivedData/Build/Products/Debug/KitMesh.app"
            built_app.mkdir(parents=True)
            (built_app / "marker").write_text("dummy", encoding="utf-8")

            seen_homes = []

            def fake_run_case(bundle, home, mode, install_a):
                seen_homes.append((bundle, home, mode, install_a))
                return {"mode": mode, "A": install_a}

            argv = [
                "verify_lib01_cold_start.py",
                "--output",
                str(front / "alias" / ".." / "results"),
            ]
            old_cwd = os.getcwd()
            os.chdir(root)
            try:
                with mock.patch.object(sys, "argv", argv), \
                        mock.patch.object(runner, "run_case", side_effect=fake_run_case), \
                        contextlib.redirect_stdout(io.StringIO()):
                    runner.main()
            finally:
                os.chdir(old_cwd)

            expected_output = runner.standardize_path(root / "back" / "results")
            self.assertTrue((expected_output / "readback.json").is_file())
            self.assertFalse((front / "results").exists())
            self.assertEqual(len(seen_homes), 4)
            for bundle, home, _, _ in seen_homes:
                self.assertEqual(bundle, expected_output / "KitMesh.app")
                self.assertEqual(home.parent, expected_output)
                self.assertFalse(str(home).startswith("/private/"))


if __name__ == "__main__":
    unittest.main()
