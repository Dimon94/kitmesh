#!/usr/bin/env python3
"""macOS 正式窗口验收。取得 #190 单窗锁后执行
python3 script/verify_update.py --theme light --out /tmp/m08-light --background
"""

import argparse
import base64
from contextlib import ExitStack, contextmanager
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile
import time

if __package__:
    from . import verify_desktop as desktop
else:
    import verify_desktop as desktop

ROOT = Path(__file__).resolve().parents[1]
SCENES = (
    "counts", "select-all", "clear-all", "row", "selected", "cancel",
    "reselect", "direct", "all", "s8-plan", "s8-result", "s8-reopen",
    "s13-first", "s13-history", "s13-locate", "s13-retry", "s13-second",
    "s13-both")


def parse(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--theme", required=True, choices=("light", "dark"))
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--background", action="store_true")
    return parser.parse_args(argv)


def summary(expected, actual, monitors):
    if not expected or tuple(actual) != tuple(expected):
        raise AssertionError(("场景缺失、重复或顺序不符", expected, actual))
    for monitor in monitors:
        if monitor["samples"] <= 0 or monitor["frontmost"]:
            raise AssertionError(("后台采样缺失或抢占前台", monitor))
    return dict(count=len(actual), scenes=actual, monitors=monitors)


def receipts(records, path):
    return [r for r in records if r.get("updateRunPhase") == "terminal"
            and r.get("updateRunPlan", {}).get("checkoutCanonicalPath") == str(path)]


def save(path, value):
    path.write_text(json.dumps(value, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


SEED = r'''package main
import (
    "os"
    "log"
    "github.com/Dimon94/kitmesh/internal/app"
    "github.com/Dimon94/kitmesh/internal/discovery"
    p "github.com/Dimon94/kitmesh/internal/personal"
    "github.com/Dimon94/kitmesh/internal/projection"
    "github.com/Dimon94/kitmesh/internal/registry"
)
func check(err error) {
    if err != nil { log.Fatal(err) }
}
func main() {
    l := p.Locations{Home:os.Getenv("HOME"), ConfigDir:os.Args[1]}
    o, err := discovery.OriginalAt(p.CanonicalPath(os.Args[2]))
    check(err)
    items := []p.Registration{{Original:o, Install:&p.FirstInstall{
        Root:o.Path, ID:p.SkillID{Source:p.SourceKey(o.Path)}, Slug:"probe",
        Targets:map[p.Host]p.ExposureLevel{p.Codex:p.Indexed, p.Claude:p.Indexed},
    }}}
    reg := registry.New(l)
    _, err = reg.Load()
    check(err)
    _, err = reg.Commit(registry.SetIndexMode(p.Claude,"catalog"))
    check(err)
    records, err := reg.Commit(registry.SetIndexMode(p.Codex,"catalog"))
    check(err)
    proj := projection.New(l,"")
    impact, err := proj.PreviewInstallation(items,p.Catalog{},records)
    check(err)
    records, err = reg.Commit(registry.RegisterOriginals(items))
    check(err)
    for _, b := range proj.Install(impact, records) {
        if !app.Installed(b) { log.Fatal(b) }
    }
}
'''

MONITOR = r'''import AppKit
if CommandLine.arguments.count == 2 {
    let image = NSBitmapImageRep(data:FileHandle.standardInput.readDataToEndOfFile())!
    var light = 0
    for x in 1...9 {
        for y in 1...9 {
            let color = image.colorAt(x:x*image.pixelsWide/10, y:y*image.pixelsHigh/10)!
            if color.usingColorSpace(.deviceRGB)!.brightnessComponent > 0.5 { light += 1 }
        }
    }
    let actual = light > 40 ? "light" : "dark"
    if actual != CommandLine.arguments[1] { print("窗口实际主题为 " + actual); exit(1) }
    exit(0)
}
let workspace = NSWorkspace.shared
print("ready")
fflush(stdout)
guard let line = readLine(), let pid = Int32(line) else { exit(1) }
var samples = 0, active = 0
while kill(pid, 0) == 0 {
    if workspace.frontmostApplication?.processIdentifier == pid { active += 1 }
    samples += 1
    RunLoop.current.run(until:Date(timeIntervalSinceNow:0.03))
}
print(#"{"samples":\#(samples),"frontmost":\#(active)}"#)
'''


def build(work):
    main = ROOT / "cmd/kitmesh/main.go"
    source = work / "main.go"
    source.write_text(main.read_text().replace("mygo.App.SetName(",
                      'mygo.Theme.SetSource(mygo.ThemeSource(os.Getenv("S1_THEME")))\n\tmygo.App.SetName(', 1))
    overlay = work / "theme.json"
    save(overlay, {"Replace": {str(main): str(source)}})
    subprocess.run(["bash", "script/build_desktop.sh", "darwin/arm64", "--automation"],
                   env=dict(os.environ, GOFLAGS=f"-overlay={overlay}"), cwd=ROOT, check=True)
    binary = work / "kitmesh"
    shutil.copy2(ROOT / ".build/desktop/darwin/arm64/automation/kitmesh", binary)
    build_seed(work)
    source = work / "monitor.swift"
    source.write_text(MONITOR)
    subprocess.run(["swiftc", source, "-o", work / "monitor"], check=True)
    return binary


def build_seed(work):
    source = work / "seed.go"
    source.write_text(SEED)
    overlay = work / "seed.json"
    save(overlay, {"Replace": {str(ROOT / "cmd/fixture/main.go"): str(source)}})
    subprocess.run(["go", "build", "-overlay", overlay, "-o", work / "seed", "./cmd/fixture"],
                   cwd=ROOT, check=True)


def git(root, *args):
    return subprocess.check_output(["/usr/bin/git", "-C", root, *args], text=True,
                                   env=dict(PATH="/usr/bin:/bin", GIT_CONFIG_NOSYSTEM="1",
                                            GIT_CONFIG_GLOBAL=os.devnull)).strip()


def files(root):
    hashes = {}
    for folder, dirs, names in os.walk(root, followlinks=True):
        if ".git" in dirs:
            dirs.remove(".git")
        for name in names:
            path = Path(folder) / name
            hashes[str(path.relative_to(root))] = hashlib.sha256(path.read_bytes()).hexdigest()
    return hashes


def verify_entry(source, entry):
    body = (source / "SKILL.md").read_bytes()
    indexed = body.replace(b"\n---\n", b"\ndisable-model-invocation: true\n---\n", 1)
    assert (entry / "SKILL.md").read_bytes() == indexed, entry / "SKILL.md"
    for name in ("scripts/run", "resource.txt"):
        assert (entry / name).read_bytes() == (source / name).read_bytes(), entry / name


class Sample:
    def __init__(self, work, mode, background):
        home = self.home = work / mode
        home.mkdir()
        config = home / "Library/Application Support"
        self.support = config / "com.dimon.kitmesh"
        self.registry = self.support / "registry.json"
        self.log = home / "commands"
        self.log.touch()
        self.a, self.b = (home / ".agents/skills" / n for n in ("first", "second"))
        self.copy = home / "original/probe"
        self.entries = [home / host / "skills/probe" for host in (".codex", ".claude")]
        self.env = dict(HOME=str(home), CFFIXED_USER_HOME=str(home), PATH="/usr/bin:/bin",
                        LANG="zh_CN.UTF-8", GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
                        MYGO_DEV_BACKGROUND=str(int(background)))
        remote, upstream = home / "remote", home / "copy-upstream"
        if mode != "s8":
            desktop.write_skill(remote, "demo", "核对检出")
            git(remote, "init", "-q", "-b", "main")
            for root in (self.a, self.b):
                (remote / "version").write_text(root.name)
                desktop.commit(remote, self.env)
                git(home, "clone", "-q", "--no-local", remote, root)
                git(root, "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
            (remote / "version").write_text("latest")
            desktop.commit(remote, self.env)
            self.tip = git(remote, "rev-parse", "HEAD")
        for name in ("codex", "claude"):
            tool = home / name
            tool.write_text("#!/bin/sh\necho " + name + "\n")
            tool.chmod(0o755)
        if mode != "scope":
            src = upstream / "probe"
            desktop.write_skill(src, "probe", "读取资源")
            (src / "scripts").mkdir()
            run = src / "scripts/run"
            run.write_text("echo old\n")
            git(upstream, "init", "-q", "-b", "main")
            git(upstream, "config", "uploadpack.allowFilter", "true")
            desktop.commit(upstream, self.env)
            shutil.copytree(src, self.copy)
            self.base = git(upstream, "rev-parse", "HEAD")
            (src / "SKILL.md").write_text((src / "SKILL.md").read_text() + "新版正文。\n")
            run.write_text("echo new\n")
            (src / "resource.txt").write_text("目标资源\n")
            desktop.commit(upstream, self.env)
            self.target = git(upstream, "rev-parse", "HEAD")
            self.trees = [git(upstream, "rev-parse", ref + ":probe") for ref in (self.base, self.target)]
        wrapper = home / "git"
        wrapper.write_text(f'''#!/bin/sh
export GIT_ALLOW_PROTOCOL=file
echo "$PWD $*" >> "{self.log}"
exec /usr/bin/git -c "url.file://{remote}.insteadOf=https://example.invalid/Demo/Repo.git" -c "url.file://{upstream}.insteadOf=https://github.com/Demo/Tools.git" "$@"
''')
        wrapper.chmod(0o755)
        self.env["PATH"] = str(home) + ":/usr/bin:/bin"
        if mode != "scope":
            subprocess.run([work / "seed", config, self.copy], cwd=home, env=self.env, check=True)
            reg = json.loads(self.registry.read_bytes())
            item, = reg["managedSkills"]
            item["githubUpstream"] = dict(repository="Demo/Tools", file="probe/SKILL.md",
                                          revision=self.base, historical=True, matchesContent=True)
            save(self.registry, reg)
            self.claims = reg["visibilityClaims"]
            if mode == "s13":
                (self.copy / "scripts/run").write_text("local\n")
                self.kept = self.copies()

    def copies(self):
        return {str(p): files(p) for p in [self.copy, *self.entries]}

    def heads(self):
        return [git(p, "rev-parse", "HEAD") for p in (self.a, self.b) if p.exists()]

    def records(self):
        return json.loads((self.support / "audit-history.json").read_bytes())["records"]

    def state(self):
        return dict(home=str(self.home), heads=self.heads(), registry=json.loads(self.registry.read_bytes()),
                    locked=(self.b / ".git/index.lock").exists(),
                    records=self.records(), commands=self.log.read_text().splitlines(),
                    checkouts={str(p): files(p) for p in (self.a, self.b) if p.exists()},
                    copies=self.copies(), indexes={str(p): p.read_text() for p in
                        self.home.glob(".*/*/kitmesh-skill-index/catalog.tsv")})


class Window:
    def __init__(self, stream, sample, output, metadata, completed):
        self.stream, self.sample, self.output = stream, sample, output
        self.metadata, self.completed = metadata, completed
        window, = self.request("windows")["windows"]
        assert window["kind"] == "content" and window["visible"], window

    def request(self, method, **params):
        data = json.dumps(dict(id=1, method=method, params=params))
        self.stream.write((data + "\n").encode())
        reply = json.loads(self.stream.readline())
        if "error" in reply:
            raise RuntimeError(reply)
        return reply["result"]

    def wait(self, *labels, enabled=None, absent=None):
        deadline = time.monotonic() + 45
        while True:
            self.request("idle")
            tree = self.request("tree")
            nodes = tree["nodes"]
            texts = {n.get("label") for n in nodes}
            controls = {n["key"]: n for n in nodes if n.get("key")}
            if (set(labels) <= texts and absent not in controls and
                    (not enabled or enabled in controls and
                     not {"disabled", "busy"}.intersection(controls[enabled].get("states", [])))):
                return tree
            if time.monotonic() >= deadline:
                save(self.output / "failure.json", tree)
                raise AssertionError((labels, enabled, absent, texts))
            time.sleep(.05)

    def press(self, key, keyboard=False):
        self.wait(enabled=key)
        if keyboard:
            self.request("act", key=key, action="focus")
            self.request("idle")
            tree = self.request("tree")
            assert any(n.get("key") == key and n["id"] == tree["focus"] for n in tree["nodes"])
            self.request("input", events=[dict(type="key", key="Enter")])
        else:
            self.request("act", key=key, action="press")
        self.request("idle")

    def scene(self, name, *labels, **conditions):
        tree = self.wait(*labels, **conditions)
        path = self.output / name
        path.mkdir()
        save(path / "tree.json", tree)
        png = base64.b64decode(self.request("capture")["png"], validate=True)
        assert png.startswith(b"\x89PNG\r\n\x1a\n")
        (path / "window.png").write_bytes(png)
        save(path / "state.json", dict(self.metadata, scene=name, **self.sample.state()))
        subprocess.run([self.sample.home.parent / "monitor", self.metadata["theme"]], input=png, check=True)
        self.completed.append(name)
        return tree

    def recheck(self, count):
        self.press("recheck-updates")
        self.wait(f"{count} 个仓库 · 0 份副本可更新", enabled="dismiss-updates")
        self.press("dismiss-updates")
        self.wait(enabled="update-all", absent="dismiss-updates")


def scope(w, s):
    count = "2 个仓库 · 0 份副本可更新"
    choose = "choose-update:" + str(s.a)
    before = s.heads()
    w.scene("counts", count, "全部更新", "全选", "勾选 " + str(s.b), enabled=choose)
    w.press("toggle-select-all", keyboard=True)
    w.scene("select-all", "取消全选", "更新所选 2 项")
    w.press("toggle-select-all")
    w.scene("clear-all", "全选", absent="update-selected")
    w.press(choose)
    tree = w.scene("row", "勾选 " + str(s.a), "更新所选 1 项")
    checked = [n["key"] for n in tree["nodes"] if n.get("key", "").startswith("choose-update:")
               and "checked" in n.get("states", [])]
    assert checked == [choose], checked
    w.press("update-selected", keyboard=True)
    w.scene("selected", "核对所选更新 · 1 项", "仓库　" + str(s.a), "确认更新 1 项")
    w.press("cancel-updates", keyboard=True)
    w.scene("cancel", "已清除选择，旧确认已失效。请重新检查后再选。", absent="confirm-updates")
    assert s.heads() == before
    w.recheck(2)
    w.press(choose)
    w.scene("reselect", "更新所选 1 项", count)
    w.press(choose)
    w.wait(absent="update-selected")
    w.press("disclose-update:" + str(s.a))
    w.wait("本次更新范围 · 核对一致才直接更新", "目标提交　" + s.tip)
    w.press("update:" + str(s.a))
    w.scene("direct", "完整扫描已完成。", "更新结果 · 1 项成功，0 项失败，0 项跳过")
    assert s.heads() == [s.tip, before[1]]
    w.press("dismiss-updates")
    w.press("update-all")
    w.wait("核对全部更新 · 1 项", "仓库　" + str(s.b))
    w.press("confirm-updates")
    w.scene("all", "完整扫描已完成。", "更新结果 · 1 项成功，0 项失败，0 项跳过")
    assert s.heads() == [s.tip, s.tip]


def copy_update(w, s, reopen):
    w.wait("个人 · 1 个技能", enabled="check")
    w.press("check")
    w.wait("检查全部完成：成功 0 · 失败 0 · 不适用 0", enabled="check")
    if reopen:
        w.scene("s8-reopen", "个人 · 1 个技能", absent="update-all")
    else:
        w.wait("0 个仓库 · 1 份副本可更新")
        w.press("update-all")
        w.press("update-details")
        w.scene("s8-plan", "完整树　" + " → ".join(s.trees), "确认更新 1 项",
                "受管副本　" + str(s.copy), "目标提交　" + s.target)
        w.press("confirm-updates", keyboard=True)
        w.scene("s8-result", "已核实整份目录　" + s.target, "完整扫描已完成。")
    reg = json.loads(s.registry.read_bytes())
    item, = reg["managedSkills"]
    assert item["skillSourceKey"] == str(s.copy) and item["githubUpstream"]["revision"] == s.target
    assert reg["visibilityClaims"] == s.claims and not reg.get("checkoutObservations")
    source = s.home / "copy-upstream/probe"
    assert files(s.copy) == files(source), s.copy
    for entry in s.entries:
        verify_entry(source, entry)
        assert "probe" in (entry.parent / "kitmesh-skill-index/catalog.tsv").read_text()


def history(w, s):
    before = s.heads()
    w.wait("2 个仓库 · 0 份副本可更新", enabled="update-all")
    w.press("update-all")
    w.wait("确认更新 2 项", "仓库　" + str(s.a), "仓库　" + str(s.b), str(s.copy), "已保留")
    lock = s.b / ".git/index.lock"
    lock.write_text("M08")
    w.press("confirm-updates")
    w.scene("s13-first", "部分完成 · 1 项成功，1 项失败", "完整扫描已完成。", str(s.b))
    assert lock.read_text() == "M08" and s.heads() == [s.tip, before[1]] and s.copies() == s.kept
    rows = s.records()
    first, = receipts(rows, s.a)
    failed, = receipts(rows, s.b)
    assert first["outcome"] == "success" and failed["updateFailureReason"] == "lock-busy"
    previous = s.log.read_bytes()
    w.press("update-history")
    w.press("record:" + failed["id"])
    w.scene("s13-history", "Git 锁被占用", str(s.b), before[1], s.tip)
    w.press("locate")
    w.scene("s13-locate", "当前状态 · demo", str(s.b), enabled="close-current")
    w.press("close-current")
    assert s.log.read_bytes() == previous
    lock.unlink()
    w.recheck(1)
    w.press("choose-update:" + str(s.b))
    w.press("update-selected")
    w.scene("s13-retry", "仓库　" + str(s.b), "确认更新 1 项", "目标提交　" + s.tip)
    w.press("confirm-updates", keyboard=True)
    w.scene("s13-second", "更新结果 · 1 项成功，0 项失败，0 项跳过", "完整扫描已完成。")
    assert s.heads() == [s.tip, s.tip] and s.copies() == s.kept
    merges = [line for line in s.log.read_bytes()[len(previous):].decode().splitlines()
              if " merge --ff-only " in line]
    assert len(merges) == 1 and merges[0].startswith(str(s.b) + " "), merges
    rows = s.records()
    assert receipts(rows, s.a) == [first]
    old, new = receipts(rows, s.b)
    assert old == failed and new["outcome"] == "success" and old["updateRunID"] != new["updateRunID"]
    w.press("update-history")
    w.press("record:" + new["id"])
    w.scene("s13-both", "当时记录", str(s.b), before[1], s.tip, enabled="record:" + old["id"])


@contextmanager
def foreground_monitor(work, reports, output):
    with subprocess.Popen([work / "monitor"], stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, text=True) as observer:
        try:
            assert observer.stdout.readline().strip() == "ready"
            yield observer
        finally:
            data, _ = observer.communicate()
            if observer.returncode == 0:
                reports.append(json.loads(data))
            save(output / "monitors.json", reports)


def main(argv):
    args = parse(argv)
    if not __debug__:
        raise RuntimeError("验收需要启用断言。请去掉 -O。")
    if sys.platform != "darwin" or platform.machine() != "arm64":
        raise RuntimeError("请在 Apple Silicon Mac 上运行。")
    output = args.out.resolve() / args.theme
    output.mkdir(parents=True)
    completed, monitors = [], []
    metadata = dict(sha=git(ROOT, "rev-parse", "HEAD"), platform=platform.platform(),
                    theme=args.theme, background=args.background, command=["python3", *sys.argv])
    if git(ROOT, "status", "--porcelain", "--", "cmd", "internal", "go.mod", "go.sum", "script/verify_update.py", "script/build_desktop.sh"):
        raise RuntimeError("请在干净工作树执行，以便按提交复跑。")
    with tempfile.TemporaryDirectory(dir="/tmp", prefix="m08-") as tmp:
        work = Path(tmp).resolve()
        binary = build(work)
        metadata["binarySHA256"] = hashlib.sha256(binary.read_bytes()).hexdigest()
        save(output / "build.json", metadata)
        for mode in ("scope", "s8", "s13"):
            sample = Sample(work, mode, args.background)
            for run in range(2 if mode == "s8" else 1):
                address = str(sample.home / f"app{run}.sock")
                env = dict(sample.env, MYGO_AUTOMATION=address, S1_THEME=args.theme)
                with ExitStack() as stack:
                    observer = stack.enter_context(foreground_monitor(work, monitors, output)) if args.background else None
                    with subprocess.Popen([binary], cwd=sample.home, env=env) as process:
                        try:
                            if observer:
                                print(process.pid, file=observer.stdin, flush=True)
                            with desktop.automation_stream(process, address) as stream:
                                window = Window(stream, sample, output, metadata, completed)
                                if mode == "scope":
                                    scope(window, sample)
                                elif mode == "s8":
                                    copy_update(window, sample, run == 1)
                                else:
                                    history(window, sample)
                            subprocess.run(["osascript", "-l", "JavaScript", "-e",
                                            "ObjC.import('AppKit'); "
                                            f"$.NSRunningApplication.runningApplicationWithProcessIdentifier({process.pid}).terminate"],
                                           check=True)
                            assert process.wait(timeout=10) == 0
                        finally:
                            if process.poll() is None:
                                process.terminate()
        if args.background and len(monitors) != 4:
            raise AssertionError(("缺少后台监控", monitors))
        result = summary(SCENES, completed, monitors)
        save(output / "summary.json", dict(metadata, **result))
        print(f"通过 {result['count']} 个场景，证据位于 {output}")


if __name__ == "__main__":
    main(sys.argv[1:])
