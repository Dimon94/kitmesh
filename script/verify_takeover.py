#!/usr/bin/env python3
"""取得 #190 单窗锁后在 Apple Silicon Mac 运行。
python3 script/verify_takeover.py --theme light --background --out .build/m09
传入 --official-magpie 可用官方命令执行混合结果和续撤。其他场景固定用隔离替身。
"""

import argparse
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile

if __package__:
    from .verify_update import (MONITOR, ROOT, Window, desktop, foreground_monitor,
                                git, save, summary)
else:
    from verify_update import (MONITOR, ROOT, Window, desktop, foreground_monitor,
                               git, save, summary)

SCENES = ("app", "notice", "shared", "settings", "scope", "off", "choose", "confirm", "chosen", "query",
          "switch", "originals", "paused", "restart", "continued", "mixed", "results",
          "history", "blocked", "blocked-reopen", "restored", "undo-history", "library")


def parse(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--theme", required=True, choices=["light", "dark"])
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--background", action="store_true", default=True)
    parser.add_argument("--official-magpie", type=Path)
    return parser.parse_args(argv)


@contextmanager
def monitor_log(output):
    reports = []
    try:
        yield reports
    finally:
        save(output / "monitors.json", reports)


def build_double(work):
    subprocess.run(["go", "build", "-o", work / "magpie",
                    "internal/testkit/testdata/magpie.go"], cwd=ROOT, check=True)


def build(work):
    main = ROOT / "cmd/kitmesh/main.go"
    source = work / "main.go"
    source.write_text(main.read_text().replace(
        "mygo.App.SetName(",
        'mygo.Theme.SetSource(mygo.ThemeSource(os.Getenv("M09_THEME")))\n\tmygo.App.SetName(', 1))
    overlay = work / "theme.json"
    save(overlay, dict(Replace={str(main): str(source)}))
    subprocess.run(["bash", "script/build_desktop.sh", "darwin/arm64", "--automation"],
                   cwd=ROOT, check=True, env=dict(os.environ, GOFLAGS=f"-overlay={overlay}"))
    binary = work / "kitmesh"
    shutil.copy2(ROOT / ".build/desktop/darwin/arm64/automation/kitmesh", binary)
    monitor = work / "monitor.swift"
    monitor.write_text(MONITOR)
    subprocess.run(["swiftc", monitor, "-o", work / "monitor"], check=True)
    build_double(work)
    return binary


def read(path):
    return json.loads(path.read_bytes()) if path.exists() else {}


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def executable(path, source):
    path.write_text("#!/bin/sh\n" + source + "\n")
    path.chmod(0o755)


class Sample:
    def __init__(self, work, mode, official=None):
        self.home = home = work / mode
        bin_dir = home / "bin"
        bin_dir.mkdir(parents=True)
        self.support = home / "Library/Application Support/com.dimon.kitmesh"
        self.manifest = home / ".config/magpie/library.json"
        self.block = home / "block"
        self.commands = home / "commands"
        self.commands.touch()
        cli = official or shutil.copy2(work / "magpie", bin_dir / "magpie")
        wrapper = bin_dir / "handoff"
        executable(wrapper, '''echo "$*" >> "$HOME/commands"
if [ -f "$HOME/block" ] && [ "$4" = beta ]; then
    set -- library skill agents beta-missing "$5"
fi
exec "$M09_CLI" "$@"''')
        self.env = dict(HOME=str(home), USERPROFILE=str(home), CFFIXED_USER_HOME=str(home),
                        XDG_CONFIG_HOME=str(home / ".config"), CODEX_HOME=str(home / ".codex"),
                        CLAUDE_CONFIG_DIR=str(home / ".claude"), PATH=f"{bin_dir}:/usr/bin:/bin",
                        GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1", LANG="zh_CN.UTF-8",
                        KITMESH_MAGPIE_CLI=str(wrapper), M09_CLI=str(cli), MYGO_DEV_BACKGROUND="1")
        for name in ("codex", "claude", "pi", "agy", "cursor"):
            executable(bin_dir / name, "echo " + name)
        for name in ("codex", "claude", "cursor"):
            (home / ("." + name) / "skills").mkdir(parents=True)
        self.distribution = {"beta": ["claude", "codex", "cursor"]}
        if mode == "choice":
            self.distribution = {"sample": ["codex", "cursor"], "sample-other": ["claude"]}
        if mode == "mixed":
            hosts = ["claude", "codex", "pi", "agy"] if official else ["codex"]
            self.distribution.update(alpha=hosts, manual=["claude"], quick=["codex"])
        rows = []
        root = self.manifest.parent / "library/skills"
        for name in self.distribution:
            folder = root / name
            folder.mkdir(parents=True)
            row = dict(name=name, agents=[])
            owner, slug = name, name
            if mode == "choice":
                owner = "first" if name == "sample" else "second"
                slug = "sample"
                row["source"] = dict(kind="github", repo=owner + "/tools", path=slug)
            extra = "disable-model-invocation: true\n" if name == "manual" else ""
            (folder / "SKILL.md").write_text(
                f"---\nname: {slug}\ndescription: {owner}\n{extra}---\n{owner}\n")
            (folder / "resource.txt").write_text(owner)
            rows.append(row)
        save(self.manifest, dict(skills=rows))
        for name, agents in self.distribution.items():
            self.agents(name, agents)
        if mode == "choice":
            shared = home / ".agents/skills/sample"
            shared.parent.mkdir(parents=True)
            shared.symlink_to(root / "sample")
            data = read(self.manifest)
            data["skills"].append(dict(name="off", agents=["codex"], offHere=True))
            (root / "off").mkdir()
            (root / "off/SKILL.md").write_text("---\nname: off\ndescription: off\n---\n")
            save(self.manifest, data)
        if mode == "mixed":
            data = read(self.manifest)
            data["skills"].append(dict(name="ghost-skill", agents=["codex"]))
            save(self.manifest, data)
        name = "sample" if mode == "choice" else "beta"
        cursor = home / ".cursor/skills" / name
        if not cursor.exists():
            cursor.parent.mkdir(parents=True, exist_ok=True)
            cursor.symlink_to(root / name)
        self.cursor_file = cursor / "SKILL.md"
        self.cursor = digest(self.cursor_file)
        self.original = self.state()["agents"]
        self.before = self.state()

    def agents(self, name, agents):
        subprocess.run([self.env["KITMESH_MAGPIE_CLI"], "library", "skill", "agents",
                        name, ",".join(agents)], cwd=self.home, env=self.env, check=True,
                       capture_output=True)

    def state(self):
        agents = {r["name"]: sorted(r["agents"]) for r in read(self.manifest)["skills"]}
        entries = {}
        for root in (".codex/skills", ".claude/skills", ".cursor/skills", ".agents/skills",
                     ".pi/agent/skills", ".gemini/config/skills"):
            for entry in (self.home / root).glob("*"):
                body = entry / "SKILL.md"
                entries[str(entry)] = dict(link=os.readlink(entry) if entry.is_symlink() else None,
                                           mode=oct(entry.lstat().st_mode), body=digest(body) if body.exists() else None,
                                           managed=(entry / ".kitmesh-managed.json").exists())
        return dict(home=str(self.home), agents=agents, cursor=digest(self.cursor_file),
                    entries=entries, manifest=read(self.manifest),
                    commands=self.commands.read_text().splitlines(),
                    registry=read(self.support / "registry.json"),
                    records=read(self.support / "audit-history.json").get("records", []),
                    batch=read(self.support / "magpie-takeover-journal.json"),
                    backups={str(p): digest(p) for p in (self.support / "TakeoverBackups").rglob("*")
                             if p.is_file()})


def joint_evidence(first, blocked, last):
    phases = (first, blocked, last)
    batch = first["batch"]
    for data, status in zip(phases, ("completed", "undoing", "undone")):
        assert data["batch"]["status"] == status
        assert data["batch"]["batchID"] == batch["batchID"]
        assert data["batch"]["backupDirectory"] == batch["backupDirectory"]
        assert data["cursor"] == first["cursor"]
    rows = [[r for r in data["records"] if r["action"] == "one-click-takeover"]
            for data in phases]
    partial, = rows[0]
    assert rows[1] == [partial]
    original, undo = rows[2]
    assert original == partial
    for record, outcome, reverse, failed in ((partial, "partial", False, 1), (undo, "success", True, 0)):
        assert record["outcome"] == outcome
        assert record["takeoverSummary"] == dict(toolName="Magpie", isUndo=reverse, succeededCount=4,
                                                  failedCount=failed, backupPath=batch["backupDirectory"])
    assert any(d["skillName"] == "beta" and d["failureReason"] for d in blocked["batch"]["skills"])
    assert not last["registry"].get("managedSkills") and not last["registry"].get("visibilityClaims")
    return dict(batchID=batch["batchID"], states=["results", "blocked", "restored"],
                backupDirectory=batch["backupDirectory"], partial=partial, undo=undo,
                restoredAgents=last["agents"])


def reveal(w, label):
    tree = w.wait(label)
    node = next(n for n in tree["nodes"] if n.get("label") == label)
    w.request("act", id=node["id"], action="scrollIntoView")
    w.request("idle")


def choose(w, s):
    w.scene("app", "查看接管范围", enabled="magpie-notice")
    w.press("magpie-notice")
    w.scene("notice", "核对 Magpie 分发范围", "请先选择 sample 的来源", absent="magpie-confirm")
    w.press("magpie-close")
    w.request("act", key="lookup", action="focus")
    w.request("input", events=[dict(type="text", text="sample")])
    tree = w.wait("前往一键接管", "个人技能，所有项目都能用")
    action = next(n for n in tree["nodes"] if n.get("label") == "前往一键接管" and n.get("key"))
    w.press(action["key"])
    w.scene("shared", "保留分发　cursor", "请先选择 sample 的来源")
    w.press("magpie-close")
    w.press("magpie-dismiss")
    w.request("menu", path=["KitMesh", "设置…"])
    w.scene("settings", "接管其他工具的技能", enabled="magpie-settings")
    w.press("magpie-settings")
    w.scene("scope", "3 条原分发 · 2 个接管目标 · 本机停用 1 条", enabled="magpie-choose:sample")
    reveal(w, "本机已停用，保留原分发")
    w.scene("off", "本机已停用，保留原分发", absent="magpie-confirm")
    w.press("magpie-choose:sample")
    reveal(w, "选用 second/tools")
    w.scene("choose", "选用 second/tools", enabled="magpie-confirm")
    w.press("magpie-choose:sample-other")
    w.scene("confirm", "选用 first/tools", enabled="magpie-confirm")
    assert s.before == s.state()
    w.press("magpie-confirm")
    w.scene("chosen", "成功 2 · 未完成 0", enabled="magpie-switch:sample")
    target = s.home / ".codex/skills/sample/resource.txt"
    assert target.read_text() == "second"
    w.press("magpie-close")
    tree = w.scene("query", "个人技能，所有项目都能用", enabled="lookup")
    assert any(n.get("key") == "lookup" and n.get("value") == "sample" for n in tree["nodes"])
    w.request("menu", path=["KitMesh", "设置…"])
    w.press("magpie-progress")
    w.press("magpie-switch:sample")
    w.scene("switch", "当前生效　Claude Code · Codex", enabled="magpie-undo")
    assert target.read_text() == "first"
    w.press("magpie-undo")
    w.scene("originals", "已恢复原分发", enabled="magpie-close")
    assert s.original == s.state()["agents"] and s.cursor == s.state()["cursor"]


def pause(w, s):
    s.block.touch()
    w.press("magpie-notice")
    w.press("magpie-confirm")
    w.scene("paused", "接管待继续", enabled="magpie-resume")
    assert s.state()["batch"]["skills"][0]["phase"] == "originalSecured"
    s.block.unlink()


def resume(w, s):
    before = s.state()
    w.press("magpie-notice")
    w.scene("restart", "接管待继续", enabled="magpie-resume")
    assert s.state() == before
    assert before["batch"] == read(w.output / "paused/state.json")["batch"]
    w.press("magpie-resume")
    w.scene("continued", "成功 1 · 未完成 0", enabled="magpie-undo")
    current = s.state()
    assert current["batch"]["batchID"] == before["batch"]["batchID"]
    assert current["agents"] == {"beta": ["cursor"]}


def mixed(w, s):
    w.press("magpie-notice")
    w.press("magpie-host:beta:claude")
    w.scene("mixed", "核对 Magpie 分发范围", enabled="magpie-confirm")
    assert s.before == s.state()
    w.press("magpie-confirm")
    reveal(w, "ghost-skill · 未接管")
    w.scene("results", "成功 4 · 未完成 1", enabled="magpie-undo")
    first = s.state()
    assert first["agents"] == {"beta": ["claude", "cursor"], "ghost-skill": ["codex"]}
    assert first["cursor"] == s.cursor
    for d in first["batch"]["skills"]:
        if d["skillName"] == "ghost-skill":
            assert "找不到原文件" in d["failureReason"] and "重新预览" in d["failureReason"]
        else:
            assert (Path(d["backupSourcePath"]) / "resource.txt").read_text() == d["skillName"]
    w.press("magpie-close")
    w.request("menu", path=["帮助", "操作记录…"])
    w.scene("history", "成功 4 · 未完成 1", first["batch"]["backupDirectory"])
    w.press("close-history")
    w.press("magpie-notice")
    s.block.touch()
    w.press("magpie-undo")
    reveal(w, "beta · 尚未恢复")
    w.scene("blocked", "撤销待继续", "继续撤销", absent="magpie-resume")
    blocked = s.state()
    assert len(blocked["registry"]["managedSkills"]) == 1
    assert sum(d["phase"] == "undone" for d in blocked["batch"]["skills"]) == 3
    s.block.unlink()


def restore(w, s):
    before = s.state()
    w.press("magpie-notice")
    reveal(w, "beta · 尚未恢复")
    w.scene("blocked-reopen", "撤销待继续", "继续撤销", absent="magpie-confirm")
    assert s.state() == before
    assert before["batch"] == read(w.output / "blocked/state.json")["batch"]
    w.press("magpie-undo")
    w.scene("restored", "已恢复原分发", enabled="magpie-history")
    last = s.state()
    assert last["agents"] == s.original
    assert not any(e["managed"] for path, e in last["entries"].items() if not path.endswith("/kitmesh-skill-index"))
    w.press("magpie-history")
    w.scene("undo-history", "成功 4 · 未完成 0", last["batch"]["backupDirectory"])
    w.press("close-history")
    w.scene("library", "查看接管范围", enabled="magpie-notice")


def run_window(binary, sample, step, metadata, output, completed, reports):
    address = str(sample.home / f"{step.__name__}.sock")
    env = dict(sample.env, MYGO_AUTOMATION=address, M09_THEME=metadata["theme"])
    with foreground_monitor(binary.parent, reports, output) as monitor:
        with subprocess.Popen([binary], cwd=sample.home, env=env) as process:
            try:
                print(process.pid, file=monitor.stdin, flush=True)
                with desktop.automation_stream(process, address) as stream:
                    step(Window(stream, sample, output, metadata, completed), sample)
                subprocess.run(["osascript", "-l", "JavaScript", "-e", "ObjC.import('AppKit'); "
                                f"$.NSRunningApplication.runningApplicationWithProcessIdentifier({process.pid}).terminate"],
                               check=True)
                assert process.wait(timeout=10) == 0
            finally:
                if process.poll() is None:
                    process.terminate()
    assert len(reports) and reports[-1]["samples"] > 0 and reports[-1]["frontmost"] == 0


def main(argv):
    args = parse(argv)
    if not __debug__ or sys.platform != "darwin" or platform.machine() != "arm64":
        raise RuntimeError("请在 Apple Silicon Mac 上启用 Python 断言运行。")
    output = args.out.resolve() / args.theme
    output.mkdir(parents=True)
    completed = []
    with monitor_log(output) as reports, tempfile.TemporaryDirectory(dir="/tmp", prefix="m09-") as tmp:
        if git(ROOT, "status", "--porcelain", "--", "cmd", "internal", "go.mod", "go.sum",
               "script/verify_takeover.py", "script/verify_update.py", "script/build_desktop.sh"):
            raise RuntimeError("请在干净工作树执行。")
        work = Path(tmp).resolve()
        binary = build(work)
        official = args.official_magpie.resolve() if args.official_magpie else None
        metadata = dict(sha=git(ROOT, "rev-parse", "HEAD"), platform=platform.platform(),
                        command=["python3", *sys.argv], theme=args.theme, background=True,
                        binarySHA256=digest(binary), mixedCLI=str(official or "double"))
        save(output / "build.json", metadata)
        for mode, steps in (("choice", [choose]), ("pause", [pause, resume]), ("mixed", [mixed, restore])):
            sample = Sample(work, mode, official if mode == "mixed" else None)
            for step in steps:
                run_window(binary, sample, step, metadata, output, completed, reports)
        assert len(reports) == 5
        result = summary(SCENES, completed, reports)
        evidence = joint_evidence(*(read(output / scene / "state.json") for scene in
                                    ("results", "blocked", "restored")))
        save(output / "s14.json", dict(metadata, **evidence))
        save(output / "summary.json", dict(metadata, **result))
        print(f"通过 {len(completed)} 个场景，证据位于 {output}")


if __name__ == "__main__":
    main(sys.argv[1:])
