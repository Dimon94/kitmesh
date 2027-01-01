#!/usr/bin/env python3
"""取得 #190 单窗锁后，在 Apple Silicon Mac 上按主题串行运行。
python3 script/verify_418.py --theme light --out .build/418 --background
"""

import argparse
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile

if __package__:
    from . import verify_update as update
    from .verify_remove import press_label
    from .verify_takeover import digest, executable, monitor_log, run_window
else:
    import verify_update as update
    from verify_remove import press_label
    from verify_takeover import digest, executable, monitor_log, run_window

BADGES = dict(old="仍有旧入口", missing="入口缺失", broken="链接失效",
              unreadable="读不到", mismatch="内容不符", shared="共享入口仍可读", index="索引缺行")
SCENES = ("enabled", "disabled", *BADGES)


class Sample:
    def __init__(self, work, scene, theme):
        self.scene = scene
        home = self.home = work / scene
        home.mkdir()
        self.env = dict(HOME=str(home), CFFIXED_USER_HOME=str(home),
                        PATH=str(home) + os.pathsep + "/usr/bin:/bin",
                        GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
                        LANG="zh_CN.UTF-8", MYGO_DEV_BACKGROUND="1", S1_THEME=theme)
        self.original = home / "source/probe"
        update.desktop.write_skill(self.original, "probe", "检查技能入口")
        for host in ("codex", "claude"):
            executable(home / host, "echo " + host)
        config = home / "Library/Application Support"
        self.registry = config / "com.dimon.kitmesh/registry.json"
        if scene == "old":
            repo = self.original.parent
            update.git(repo, "init", "-q")
            update.git(repo, "add", "probe/SKILL.md")
            update.git(repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                       "commit", "-qm", "合成技能")
            update.git(repo, "remote", "add", "origin", "https://example.invalid/demo/probe.git")
            self.path = home / ".claude/skills/alias"
            self.path.parent.mkdir(parents=True)
            self.path.symlink_to(self.original)
            self.registry.parent.mkdir(parents=True)
            update.save(self.registry, dict(schemaVersion=2, projectScanRoots=[], sourceMappings={},
                                           checkoutObservations={}, visibilityClaims=[]))
            return

        subprocess.run([work / "seed", config, self.original], cwd=home, env=self.env, check=True)
        entry = self.path = home / ".codex/skills/probe"
        if scene in ("shared", "disabled"):
            records = json.loads(self.registry.read_bytes())
            for claim in records["visibilityClaims"]:
                claim.update(previousLevel=claim["exposureLevel"], exposureLevel="disabled")
                shutil.rmtree(home / ("." + claim["host"]) / "skills")
                if scene == "shared" and claim["host"] == "claude":
                    claim["host"] = "pi"
            update.save(self.registry, records)
            if scene == "shared":
                executable(home / "pi", "echo pi")
                self.path = home / ".agents/skills/probe"
                self.path.parent.mkdir(parents=True)
                self.path.symlink_to(self.original)
        elif scene in ("missing", "broken"):
            entry.rename(home / "moved")
            if scene == "broken":
                entry.symlink_to(home / "absent")
        elif scene == "unreadable":
            self.path = entry / "SKILL.md"
            self.body_digest = digest(self.path)
            self.path.chmod(0)
        elif scene == "mismatch":
            with (entry / "SKILL.md").open("a") as body:
                body.write("changed\n")
        elif scene == "index":
            self.path = entry.parent / "kitmesh-skill-index/catalog.tsv"
            header, row = self.path.read_text().splitlines(keepends=True)
            assert row.startswith("probe\t")
            self.path.write_text(header)

    def state(self):
        files = {}
        for root in (".codex", ".claude", ".agents", ".pi", "moved"):
            for path in (self.home / root).rglob("*"):
                key = str(path.relative_to(self.home))
                if path.is_symlink():
                    files[key] = dict(link=os.readlink(path))
                elif self.scene == "unreadable" and path == self.path:
                    files[key] = dict(mode=path.stat().st_mode, size=path.stat().st_size)
                elif path.is_file():
                    files[key] = digest(path)
        return dict(registrySHA256=digest(self.registry), original=update.files(self.original),
                    files=files, path=str(self.path))


def check_labels(scene, labels, path):
    badges = set(labels).intersection(BADGES.values())
    assert badges == ({BADGES[scene]} if scene in BADGES else set()), badges
    level = "停用" if scene in ("shared", "disabled") else "按需搜索"
    assert "probe 档位 " + level in labels, labels
    if scene not in BADGES:
        return
    hosts = {"old": ("Claude Code",), "shared": ("Codex", "Pi")}.get(scene, ("Codex",))
    for host in hosts:
        assert any(host in text and path in text and "请" in text for text in labels), labels
        action = "去修复索引" if scene == "index" else "使用位置　probe · " + host
        assert action in labels, labels
    if scene == "old":
        assert any("Codex 已改为按需搜索" in text and "Claude Code" in text and path in text
                   for text in labels), labels


def capture(window, sample):
    scene = sample.scene
    before = sample.state()
    if scene == "old":
        press_label(window, "交给 KitMesh 接管")
        window.press("takeover-host:codex")
        window.wait("确认接管并启用 probe", enabled="confirm-takeover")
        assert before == sample.state()
        window.press("confirm-takeover")
    tree = window.scene(scene, "更多 probe", *([BADGES[scene]] if scene in BADGES else []))
    check_labels(scene, [node.get("label", "") for node in tree["nodes"]], str(sample.path))
    if scene == "old":
        after = sample.state()
        assert after["original"] == before["original"]
        assert after["files"][".claude/skills/alias"] == before["files"][".claude/skills/alias"]
        claim, = json.loads(sample.registry.read_bytes())["visibilityClaims"]
        assert claim["host"] == "codex" and claim["exposureLevel"] == "indexed"
    else:
        if scene == "index":
            press_label(window, "去修复索引")
            window.wait("技能索引", "完成")
        assert sample.state() == before


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--theme", required=True, choices=("light", "dark"))
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--background", action="store_true", default=True)
    args = parser.parse_args(argv)
    if not __debug__ or sys.platform != "darwin" or platform.machine() != "arm64":
        raise RuntimeError("请在 Apple Silicon Mac 上启用 Python 断言运行。")
    output = args.out.resolve() / args.theme
    output.mkdir(parents=True)
    completed = []
    with monitor_log(output) as reports, tempfile.TemporaryDirectory(dir="/tmp", prefix="entry-") as tmp:
        work = Path(tmp).resolve()
        binary = update.build(work)
        metadata = dict(sha=update.git(update.ROOT, "rev-parse", "HEAD"), platform=platform.platform(),
                        theme=args.theme, background=True, binarySHA256=digest(binary))
        update.save(output / "build.json", metadata)
        for scene in SCENES:
            sample = Sample(work, scene, args.theme)
            run_window(binary, sample, capture, metadata, output, completed, reports)
            if scene == "unreadable":
                sample.path.chmod(0o644)
                assert digest(sample.path) == sample.body_digest
        assert len(reports) == len(SCENES)
        result = update.summary(SCENES, completed, reports)
        update.save(output / "summary.json", dict(metadata, **result))
        print(f"通过 {len(completed)} 个场景，证据位于 {output}")


if __name__ == "__main__":
    main(sys.argv[1:])
