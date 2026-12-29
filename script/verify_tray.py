"""在 macOS 运行 go test -v -tags mygo_nowebview ./cmd/kitmesh。"""

import base64
import json
import os
from pathlib import Path
import select
import shlex
import shutil
import subprocess
import sys
import tempfile
import time

from verify_desktop import automation_stream, check_fixture, fixture


def exercise(process, stream, home, registry, scenario):
    def request(method, **params):
        stream.write((json.dumps(dict(id=1, method=method, params=params)) + "\n").encode())
        reply = json.loads(stream.readline())
        assert "result" in reply, reply
        return reply["result"]

    def native(command, reply=False, timeout=8):
        process.stdin.write(command + "\n")
        process.stdin.flush()
        if reply:
            assert select.select([process.stdout], [], [], timeout)[0], command
            return json.loads(process.stdout.readline())

    def expect(*labels, moving=False):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if not moving:
                request("idle")
            nodes = request("tree")["nodes"]
            shown = [n.get("label") for n in nodes if "offscreen" not in n.get("states", [])]
            if all(label in shown for label in labels):
                print("窗口", *labels)
                return shown
        raise AssertionError((labels, shown))

    def menu(status, action="menu", check=None):
        items = native(action, True)
        print("NSMenu", items, action)
        labels = [[status, False]]
        if check:
            labels.append([check, False])
        assert items == labels + [["打开 KitMesh", True], ["退出 KitMesh", True]], items

    def key(name):
        request("input", events=[dict(type="key", key=name)])

    def press(name):
        request("act", key=name, action="press")

    def expect_search(count):
        shown = expect(f"找到 {count} 个技能")
        rows = [label for label in shown if label and "　" in label]
        expected = ["book　撰写公告", "one　2 个技能", "release　整理提交记录"] if count else []
        assert sorted(rows) == sorted(expected), rows

    def search(query, count):
        key("CmdOrCtrl+F")
        request("idle")
        key("CmdOrCtrl+A")
        request("input", events=[dict(type="text", text=query)])
        status = f"找到 {count} 个技能"
        expect_search(count)
        menu(status)
        assert lookup() == query

    def lookup():
        return next(n["value"] for n in request("tree")["nodes"] if n.get("key") == "lookup")

    def capture(name):
        if output := os.environ.get("TRAY_SCREENSHOTS"):
            (Path(output) / f"{name}.png").write_bytes(base64.b64decode(request("capture")["png"]))

    def window(visible):
        deadline = time.monotonic() + 3
        while time.monotonic() < deadline:
            current, = request("windows")["windows"]
            assert current["id"] == original["id"]
            if visible:
                current["minimized"] = native("minimized", True, max(0, deadline - time.monotonic()))
            if current["visible"] == visible and (not visible or current["focused"] and not current["minimized"]):
                print("窗口", process.pid, current)
                return
        raise AssertionError(current)

    original, = request("windows")["windows"]
    assert original["visible"] and original["kind"] == "content"
    total = "个人 · 4 个技能"
    if scenario == "检查":
        status = "个人 · 2 个技能"
        expect(status, "检查中 0/1")
        capture("checking")
        native("close")
        window(False)
        menu(status, check="正在检查 · 已完成 0 / 1 个目录")
        (home / "proceed").touch()
        summary = "检查全部完成 · 成功 1 · 失败 0 · 可更新 1 · 跳过 1"
        deadline = time.monotonic() + 10
        while [summary, False] not in native("menu", True):
            assert time.monotonic() < deadline, "未收到原批检查摘要"
        menu(status, "打开 KitMesh", summary)
        window(True)
        expect(status, "检查更新")
        menu(status)
        assert len((home / "transfers").read_text().splitlines()) == 1
        native("quit")
        return
    if scenario == "可见":
        expect(total)
        native("quit")
        return

    expect("正在读取技能…", moving=True)
    native("close")
    window(False)
    menu("正在读取技能…")
    registry.write_text('{"schemaVersion":1,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{}}')
    registry.unlink()
    deadline = time.monotonic() + 10
    while native("menu", True)[0][0] != total:
        assert time.monotonic() < deadline, "常驻期间未读到新值"
    trace = home / "git.log"
    before = trace.read_bytes()
    assert before and b"fetch" not in before
    menu(total, "打开 KitMesh")
    window(True)
    expect(total)
    menu(total, "打开 KitMesh")
    window(True)
    menu(total)
    press("repo:github.com/Demo/one")
    expect("review　检查改动")
    search("ReLeAsE", 2)
    search("无匹配词", 0)
    key("Escape")
    expect(total, "review　检查改动")
    menu(total)

    search("ReLeAsE", 2)
    root = home / ".agents/skills"
    path = root / "North/book/release/SKILL.md"
    body = path.read_bytes()
    row = next(n for n in request("tree")["nodes"] if "撰写公告" in n.get("label", "") and n.get("key"))
    request("act", key=row["key"], action="focus")
    key("Enter")
    reading = (str(path), "North/book　·　撰写公告", "撰写公告", "关闭")
    expect(*reading)
    for action in ("visible", "minimize", "close"):
        print("原窗恢复", action, process.pid, original["id"])
        if action == "minimize":
            native("minimize")
            deadline = time.monotonic() + 10
            while not native("minimized", True):
                assert time.monotonic() < deadline
        if action == "close":
            native("close")
            window(False)
            menu("找到 2 个技能")
        menu("找到 2 个技能", "打开 KitMesh")
        window(True)
        expect(*reading)
        if action == "minimize":
            capture("restored-reader")
    press("close")
    expect_search(2)
    assert lookup() == "ReLeAsE"
    key("CmdOrCtrl+F")
    key("Escape")
    expect(total, "review　检查改动")
    assert trace.read_bytes() == before, "操作菜单或恢复窗口后出现额外 Git 调用"
    print("S1/S3/S6/S8 查询、展开、正文保留，Git 调用记录未增加", before.decode())

    registry.write_text("{")
    key("CmdOrCtrl+R")
    expect("登记已损坏，请修复文件后重新扫描。文件位置为 " + str(registry))
    menu("登记受限，请打开 KitMesh 查看详情")
    assert registry.read_text() == "{"
    registry.unlink()
    broken = root / "broken"
    broken.symlink_to("missing")
    key("CmdOrCtrl+R")
    expect(total + " · 扫描不完整", "扫描不完整。请检查目录情况，修复后重新扫描。")
    menu(total + " · 扫描不完整")
    broken.unlink()
    root.rename(home / "outside")
    roots = [home / x for x in (".agents/skills", ".claude/skills", ".codex/skills",
                                ".pi/agent/skills", ".gemini/config/skills")]
    for item in roots:
        item.parent.mkdir(parents=True, exist_ok=True)
        item.write_text("not a directory")
    key("CmdOrCtrl+R")
    expect("扫描失败。请检查目录和读取权限后重新扫描。")
    menu("扫描失败，请打开 KitMesh 查看详情")
    for item in roots:
        item.unlink()
    key("CmdOrCtrl+R")
    expect("还没有找到技能", "添加技能", "链接或本机文件夹", "个人 · 0 个技能")
    menu("个人 · 0 个技能")
    (home / "outside").rename(root)
    key("CmdOrCtrl+R")
    expect(total)
    menu(total)
    assert path.read_bytes() == body
    native("close")
    window(False)
    menu(total, "退出 KitMesh")


def run(scenario):
    with tempfile.TemporaryDirectory() as temp:
        home = Path(temp).resolve()
        config = home / "Library/Application Support"
        address = str(home / "app.sock")
        env = dict(os.environ, HOME=str(home), CFFIXED_USER_HOME=str(home),
                   MYGO_AUTOMATION=address, LANG="zh_CN.UTF-8", TZ="Asia/Shanghai")
        if scenario == "检查":
            check_fixture(home, env)
        else:
            fixture(home, env)
        git = home / "git"
        git.write_text(f'#!/bin/sh\nGIT_TRACE={shlex.quote(str(home / "git.log"))} exec {shlex.quote(shutil.which("git"))} "$@"\n')
        git.chmod(0o700)
        env["PATH"] = str(home) + os.pathsep + env["PATH"]
        registry = config / "com.dimon.kitmesh/registry.json"
        if scenario == "常驻":
            registry.parent.mkdir(parents=True)
            os.mkfifo(registry)
        with subprocess.Popen([sys.argv[1], "--tray-desktop"], cwd=home, env=env,
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as process:
            try:
                with automation_stream(process, address) as stream:
                    exercise(process, stream, home, registry, scenario)
                assert process.wait(timeout=10) == 0
                print("S6" if scenario == "检查" else "S5", scenario, process.pid, process.returncode)
            finally:
                if process.poll() is None:
                    process.kill()


if __name__ == "__main__":
    for scenario in ("常驻", "可见", "检查"):
        run(scenario)
