"""用 MyGo 的原生窗口自动化协议复跑 #193、#215、#216、#221 与 #229 的主窗场景。"""

import base64
from contextlib import contextmanager, ExitStack
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time


def write_skill(directory, name, summary):
    directory.mkdir(parents=True, exist_ok=True)
    (directory / "SKILL.md").write_text(
        f"---\nname: {name}\ndescription: {summary}\n---\n# {summary}\n", encoding="utf-8"
    )


def fixture(home, env, north=True):
    repos = {
        "Demo/one": [("release", "整理提交记录"), ("review", "检查改动")],
        "Demo/two": [("outline", "提取文章提纲")],
    }
    if north:
        repos["North/book"] = [("release", "撰写公告")]
    for repo, rows in repos.items():
        root = home / ".agents/skills" / repo
        for name, summary in rows:
            write_skill(root / name, name, summary)
        subprocess.run(["git", "init", "-q", root], env=env, check=True)
        commit(root, env)
        subprocess.run(["git", "-C", root, "remote", "add", "origin",
                        f"https://github.com/{repo}.git"], env=env, check=True)


def check_fixture(home, env):
    remote = home / "remote"
    root = home / ".agents/skills"
    first, local = root / "demo", root / "local"
    write_skill(remote, "release", "核对上游版本")
    write_skill(local, "notes", "保留本机笔记")
    for path in (remote, local):
        subprocess.run(["git", "init", "-q", "-b", "main", path], env=env, check=True)
        commit(path, env)
    subprocess.run(["git", "clone", "-q", "--no-local", remote, first], env=env, check=True)
    subprocess.run(["git", "-C", first, "remote", "set-url", "origin",
                    "git@example.invalid:Demo/one.git"], env=env, check=True)
    (remote / "release.txt").write_text("下一版", encoding="utf-8")
    commit(remote, env)
    ssh = home / "ssh"
    ssh.write_text("""#!/bin/sh
cd "$HOME" || exit 1
echo $$ $PPID >> transfers
while test ! -f proceed; do sleep 0.02; done
exec git upload-pack remote
""", encoding="utf-8", newline="\n")
    ssh.chmod(0o755)
    env["PATH"] = str(home) + os.pathsep + env["PATH"]


def commit(root, env):
    subprocess.run(["git", "-C", root, "add", "."], env=env, check=True)
    subprocess.run(["git", "-C", root, "-c", "user.name=KitMesh", "-c",
                    "user.email=test@example.invalid", "commit", "-qm", "fixture"], env=env, check=True)


def check_files(home, env):
    files = {}
    for root in (home / ".agents/skills").iterdir():
        for file in ["SKILL.md", ".git/HEAD", ".git/config", ".git/index"]:
            files[str(root / file)] = hashlib.sha256((root / file).read_bytes()).hexdigest()
        files[root.name] = subprocess.check_output(
            ["git", "-C", root, "show-ref", "--heads", "--tags"], env=env, text=True)
    return files


def check_window(home, config, request, press, key, search, expect, capture):
    first, local = (home / ".agents/skills" / name for name in ("demo", "local"))
    gate = home / "proceed"
    summary = "检查全部完成：成功 1 · 失败 0 · 不适用 1"
    row = "one　核对上游版本"
    shown = expect("检查中 0/1")
    toggle, = (n for n in request("tree")["nodes"] if n.get("key") == "check")
    assert toggle.get("role") == "button" and toggle.get("label") == "检查更新" and "检查更新" in shown, (toggle, shown)
    assert {"busy", "disabled"} <= set(toggle.get("states", [])) and "offscreen" not in toggle.get("states", []), toggle
    transfers = home / "transfers"
    deadline = time.monotonic() + 10
    while not transfers.exists() or not transfers.read_text().splitlines():
        if time.monotonic() >= deadline:
            raise AssertionError("首次检查未启动 Git 传输")
        request("idle")
    assert len(transfers.read_text().splitlines()) == 1
    press("check")
    request("idle")
    assert len(transfers.read_text().splitlines()) == 1
    gate.touch()
    expect(summary, "检查更新", "全部更新")
    deadline = time.monotonic() + 10
    while True:
        restored, = (n for n in request("tree")["nodes"] if n.get("key") == "check")
        if restored["id"] != toggle["id"] or "busy" not in restored.get("states", []):
            break
        if time.monotonic() >= deadline:
            raise AssertionError("检查完成后检查更新仍处于忙碌状态", restored)
        request("idle")
    assert restored["id"] == toggle["id"], (toggle, restored)
    assert restored.get("role") == "button" and restored.get("label") == "检查更新", restored
    assert not {"busy", "disabled", "offscreen"} & set(restored.get("states", [])), restored
    assert "press" in restored.get("actions", []), restored
    assert len(transfers.read_text().splitlines()) == 1
    press("repo:example.invalid/Demo/one")
    search("release", 1, [row])
    gate.unlink()
    press("check")
    expect("检查中 0/1", "检查中 · 可更新", "找到 1 个技能")
    capture("check-running")
    gate.touch()
    shown = expect(summary, "关闭", "全部更新", "可更新", str(first), "找到 1 个技能")
    assert next(n for n in request("tree")["nodes"] if n.get("key") == "lookup")["value"] == "release"
    assert any(s.startswith("上次检查于 ") for s in shown)
    details = next(n for n in request("tree")["nodes"] if n.get("label") == "› 查看分支和版本")
    request("act", id=details["id"], action="press")
    request("idle")
    version = next(n["label"] for n in request("tree")["nodes"] if n.get("label", "").startswith("当前分支 main"))
    assert "origin/main" in version and "技能 example.invalid/Demo/one" in version, version
    print("S13 成员与版本", version, flush=True)
    capture("check-versions")
    request("act", id=details["id"], action="press")
    key("CmdOrCtrl+F")
    key("Escape")
    expect("个人 · 2 个技能", row, "local　保留本机笔记", str(first))
    press("repo:" + str(local))
    expect(str(local), "仅本地来源", "此仓库没有可用的远程来源。配置 origin 后重新扫描。")
    capture("check-paths")
    press("repo:" + str(local))
    search("release", 1, [row])
    press("dismiss")
    shown = expect("可更新", str(first), "找到 1 个技能")
    assert summary not in shown and any(s.startswith("上次检查于 ") for s in shown)
    key("CmdOrCtrl+F")
    key("Escape")
    expect("个人 · 2 个技能", row, "可更新")
    capture("check-dismissed")
    open_row(request, key, row)
    expect("关闭", str(first / "SKILL.md"), "核对上游版本")
    capture("check-reader")
    press("close")
    expect("可更新", row)
    assert len((home / "transfers").read_text().splitlines()) == 2
    registry = json.loads((config / "com.dimon.kitmesh/registry.json").read_text(encoding="utf-8"))
    slots = registry["checkoutObservations"]
    assert list(slots) == [str(first)], slots
    print("S13 两轮取回，仅一份观察", slots, flush=True)
    pids = []
    if sys.platform == "darwin":
        gate.unlink()
        press("check")
        expect("检查中 0/1")
        deadline = time.monotonic() + 10
        while len((home / "transfers").read_text().splitlines()) < 3:
            if time.monotonic() >= deadline:
                raise AssertionError("关窗前 Git 尚未进入第三轮传输")
            request("idle")
        ssh_pid = int((home / "transfers").read_text().splitlines()[-1].split()[0])
        git_pid = os.getpgid(ssh_pid)
        pids = [git_pid, ssh_pid]
        command = subprocess.check_output(["ps", "-p", str(git_pid), "-o", "command="], text=True)
        assert " fetch " in command and "example.invalid" in command, command
        print("S3 退出前 Git", git_pid, command.strip(), "传输", ssh_pid, flush=True)
        capture("check-quitting")
    if sys.platform != "darwin" and os.name != "nt":
        key("CmdOrCtrl+W")
    return slots, pids


def request_windows_exit(process):
    import ctypes
    from ctypes import wintypes

    class UniqueProcess(ctypes.Structure):
        _fields_ = [("pid", wintypes.DWORD), ("created", wintypes.FILETIME)]

    target = UniqueProcess(process.pid)
    times = [wintypes.FILETIME() for _ in range(3)]
    if not ctypes.windll.kernel32.GetProcessTimes(
        wintypes.HANDLE(int(process._handle)), ctypes.byref(target.created),
        *(ctypes.byref(t) for t in times)
    ):
        raise ctypes.WinError()
    rm = ctypes.windll.rstrtmgr
    session = wintypes.DWORD()
    status = rm.RmStartSession(ctypes.byref(session), 0, ctypes.create_unicode_buffer(33))
    assert status == 0, ("RmStartSession", status)
    try:
        status = rm.RmRegisterResources(session, 0, None, 1, ctypes.byref(target), 0, None)
        assert status == 0, ("RmRegisterResources", status)
        return rm.RmShutdown(session, 0, None)
    finally:
        rm.RmEndSession(session)


def wait_windows_exit(process):
    from concurrent.futures import Future
    from threading import Thread

    result = Future()

    def shutdown():
        try:
            result.set_result(request_windows_exit(process))
        except Exception as error:
            result.set_exception(error)

    deadline = time.monotonic() + 5
    Thread(target=shutdown, daemon=True).start()
    status = result.result(timeout=max(0, deadline - time.monotonic()))
    assert status == 0, ("RmShutdown", status)
    code = process.wait(timeout=max(0, deadline - time.monotonic()))
    assert code == 0 and time.monotonic() <= deadline, (process.pid, code, deadline)
    print("S13 Windows 非强制退出", process.pid, "RmShutdown", status, "进程返回值", code, flush=True)


def choose_file(request, key, *moves):
    request("act", key="file", action="focus")
    key("Enter")
    for move in moves:
        key(move)
    key("Enter")


def unavailable(expect, path, previous):
    reason = f'在 {path.parent} 中找不到 "{path.name}"。请恢复文件或选择同目录的文件后重试'
    shown = expect("重试", "关闭", reason)
    assert previous not in shown and "复制路径" not in shown and "显示位置" not in shown, shown
    print("S11 读取失败，旧正文已清除", path, flush=True)


def mapping_window(phase, home, config, request, key, search, expect, capture):
    first, second = (home / folder / "skills/release" for folder in (".claude", ".codex"))
    support = config / "com.dimon.kitmesh"
    registry, history = support / "registry.json", support / "audit-history.json"
    target = dict(skillSourceKey="github.com/North/book", repositoryRelativePath="release")

    def enter(name):
        request("act", key=name, action="focus")
        request("idle")
        tree = request("tree")
        assert next(n for n in tree["nodes"] if n["id"] == tree["focus"])["key"] == name
        key("Enter")

    def bindings(*labels):
        more, = (n for n in request("tree")["nodes"] if n.get("label") == "更多 release")
        request("act", id=more["id"], action="press")
        shown = expect(*labels)
        assert sorted(s for s in shown if s.startswith("设置来源绑定…")) == sorted(labels), shown

    def choose(path, host):
        bindings("设置来源绑定… " + str(first), "设置来源绑定… " + str(second))
        label = "设置来源绑定… " + str(path)
        item, = (n for n in request("tree")["nodes"] if n.get("label") == label)
        request("act", id=item["id"], action="press")
        expect("设置来源绑定", str(path), host, "github.com/Demo/one", "github.com/North/book",
               "review　·　review", "release　·　release", "保存映射")
        nodes = request("tree")["nodes"]
        assert not any(n["role"] == "radio" and "checked" in n.get("states", []) for n in nodes)
        assert "disabled" in next(n for n in nodes if n.get("key") == "save-mapping")["states"]

    def records(state):
        request("menu", path=["KitMesh", "来源映射…"])
        expect("来源映射", state, str(second), "github.com/North/book　·　release")

    def readback(outcomes):
        doc = json.loads(registry.read_text(encoding="utf-8"))
        assert doc["sourceMappings"] == ({str(second): target} if len(outcomes) == 1 else {}), doc
        records = json.loads(history.read_text(encoding="utf-8"))["records"]
        assert [r["outcome"] for r in records] == outcomes, records
        assert all(r["action"] == "source-mapping" and r["target"] == target
                   and r["installationCanonicalPath"] == str(second) for r in records)
        print("S12 登记与操作记录", doc, records, flush=True)

    def locations(*rows):
        open_row(request, key, LOCAL)
        expect("关闭", "› 安装位置与来源")
        request("act", key="locations", action="press")
        expect(*rows)
        request("act", key="close", action="press")
        expect("找到 1 个技能", LOCAL)

    expect("个人 · 5 个技能", "本机个人技能", LOCAL)
    if phase == 4:
        search("本地编辑", 1, [LOCAL])
        locations("Claude Code　" + str(first), "Codex　" + str(second))
        capture("mapping-locations")
        choose(second, "Codex")
        enter("target:github.com/Demo/one:release")
        enter("target:github.com/Demo/one:review")
        expect("github.com/Demo/one　·　review　名称不同，仍可绑定。")
        capture("mapping-alias")
        key("Escape")
        expect("找到 1 个技能")
        choose(first, "Claude Code")
        enter("cancel-mapping")
        expect("找到 1 个技能")
        assert not registry.exists() and not history.exists()
        print("S12 取消两次，登记和操作记录都未写入", flush=True)
        choose(second, "Codex")
        enter("target:github.com/North/book:release")
        moved = home / "moved"
        second.rename(moved)
        enter("save-mapping")
        expect(f"安装位置 {second} 已不可用。请核对复制目录后重新读取。", "重新读取")
        capture("mapping-refused")
        moved.rename(second)
        enter("reload-mapping")
        expect("找到 1 个技能", LOCAL)
        locations("Codex　" + str(second))
        assert not registry.exists() and not history.exists()
        choose(second, "Codex")
        enter("target:github.com/North/book:release")
        expect("github.com/North/book　·　release")
        capture("mapping-choose")
        enter("save-mapping")
        expect("来源映射已保存，已核实", "找到 1 个技能", LOCAL)
        locations("Claude Code　" + str(first))
        bindings("设置来源绑定…")
        key("Escape")
        capture("mapping-saved")
        readback(["created"])
    else:
        readback(["created"])
        records("已核实")
        expect("Codex")
        capture("mapping-restart")
        moved = home / "moved"
        second.rename(moved)
        enter("rescan-mapping")
        expect("本机个人技能", LOCAL, "个人 · 5 个技能")
        records("安装已移除或不再是复制目录。请核对安装路径。")
        capture("mapping-missing")
        moved.rename(second)
        enter("rescan-mapping")
        expect("本机个人技能", LOCAL, "个人 · 5 个技能")
        records("已核实")
        readback(["created"])
        enter("unmap:" + str(second))
        expect("映射已移除，技能文件已保留。")
        readback(["created", "deleted"])
        search("本地编辑", 1, [LOCAL])
        locations("Claude Code　" + str(first), "Codex　" + str(second))
        capture("mapping-removed")
    key("CmdOrCtrl+W")


ONE = "one　2 个技能"
RELEASE = "release　整理提交记录"
REVIEW = "review　检查改动"
OUTLINE = "two　提取文章提纲"
BOOK = "book　撰写公告"
ATLAS = "release　核对桌面签名"
DRAFT = "release　为文档站整理版本说明"
LOCAL = "release　本地编辑"


def expand_demo(press, expect, *labels):
    collapsed = expect(*labels, "Demo　多个仓库", "展开 Demo")
    assert not {ONE, OUTLINE, RELEASE, REVIEW}.intersection(collapsed), collapsed
    press("account:Demo")
    opened = expect(*labels, "收起 Demo", ONE, OUTLINE, "展开 one")
    assert RELEASE not in opened and REVIEW not in opened, opened


def open_row(request, key, label):
    row, = (n for n in request("tree")["nodes"] if n["role"] == "button" and n.get("label") == label)
    request("act", id=row["id"], action="focus")
    request("idle")
    assert request("tree")["focus"] == row["id"], row
    key("Enter")
    return row


def exercise(stream, home, config, output, phase):
    def request(method, **params):
        stream.write((json.dumps(dict(id=1, method=method, params=params)) + "\n").encode())
        reply = json.loads(stream.readline())
        if "error" in reply:
            raise RuntimeError(reply)
        return reply["result"]

    def expect(*labels):
        deadline = time.monotonic() + 10
        while True:
            request("idle")
            nodes = request("tree")["nodes"]
            shown = [n.get("label", "") for n in nodes if "offscreen" not in n.get("states", [])]
            if all(label in shown for label in labels):
                print(json.dumps(shown, ensure_ascii=False), flush=True)
                return shown
            if time.monotonic() >= deadline:
                raise AssertionError((labels, nodes))

    def capture(name):
        (output / f"{name}.png").write_bytes(base64.b64decode(request("capture")["png"]))

    def key(name):
        request("input", events=[dict(type="key", key=name)])

    def press(name):
        request("act", key=name, action="press")

    def search(query, count, rows):
        key("CmdOrCtrl+F")
        request("idle")
        key("CmdOrCtrl+A")
        request("input", events=[dict(type="text", text=query)])
        shown = expect(f"找到 {count} 个技能", *rows)
        skills = {RELEASE, REVIEW, OUTLINE, BOOK, ATLAS, DRAFT, LOCAL,
                  "one　核对上游版本", "alpha　整理素材", "beta　生成摘要"}
        assert len(rows) == count and sorted(s for s in shown if s in skills) == sorted(rows), shown
        field = next(n for n in request("tree")["nodes"] if n.get("key") == "lookup")
        assert field["value"] == query, field

    windows = request("windows")["windows"]
    print(sys.platform, windows, flush=True)
    assert len(windows) == 1 and windows[0]["kind"] == "content" and windows[0]["visible"]
    if phase >= 10:
        import verify_install
        return verify_install.exercise(phase, home, config, request, press, key, search, expect, capture)
    if phase in (8, 9):
        import verify_source
        return verify_source.exercise(phase, home, config, request, press, key, search, expect, capture)
    if phase in (6, 7):
        import verify_activity
        return verify_activity.exercise(phase, home, config, request, key, search, expect, capture)
    if phase in (4, 5):
        return mapping_window(phase, home, config, request, key, search, expect, capture)
    if phase == 3:
        return check_window(home, config, request, press, key, search, expect, capture)
    if phase:
        projects(phase, home, config, request, press, key, search, expect, capture)
        return
    total = "个人 · 4 个技能"
    expand_demo(press, expect, total, BOOK, "搜索 4 个技能")
    open_row(request, key, ONE)
    expect(RELEASE, REVIEW, "2 个技能来自 one")
    capture("groups")
    press("repo:github.com/Demo/one")
    assert REVIEW not in expect(ONE, "展开 one")
    press("repo:github.com/Demo/one")
    expect(REVIEW)
    search("demo", 3, [RELEASE, REVIEW, OUTLINE])
    search("one", 2, [RELEASE, REVIEW])
    search("ReLeAsE", 2, [RELEASE, BOOK])
    capture("lookup")
    hosted = os.getenv("RUNNER_ENVIRONMENT") == "github-hosted"
    demo = home / ".agents/skills/Demo/one/release"
    readme = demo / "README"
    guide = demo / "guide.txt"
    readme.write_text("版本说明的准备工作", encoding="utf-8")
    guide.write_text("核对版本范围。", encoding="utf-8")
    for repo_name, summary, body in [
        ("Demo/one", "整理提交记录", "选定两个版本。"),
        ("North/book", "撰写公告", "说明升级步骤。"),
    ]:
        directory = home / ".agents/skills" / repo_name / "release"
        original = directory / "SKILL.md"
        with original.open("a", encoding="utf-8") as f:
            f.write(f"\n{body}\n")
            if directory == demo:
                f.write("\n分段阅读。\n" * 40 + "\n## 文末核对\n")
        before = original.read_bytes()
        focused = open_row(request, key, RELEASE if directory == demo else BOOK)
        assert focused["key"] == ("skill:github.com%2FDemo%2Fone:release" if directory == demo else "repo:github.com/North/book")
        print("同名行", focused["key"], focused["label"], flush=True)
        shown = expect("关闭", str(original), body, "复制路径", "显示位置",
                       f"name: release\ndescription: {summary}", f"{repo_name}　·　{summary}")
        assert "文末核对" not in shown
        print("S9/S12 打开", repo_name, body, original, flush=True)
        capture("reader-" + repo_name.split("/")[0])
        if directory == demo:
            key("End")
            expect("文末核对")
            capture("reader-end")
            press("locations")
            expect("来源　github.com/Demo/one", "检出　" + str(directory.parent),
                   "Codex · Pi · Antigravity　" + str(directory))
            capture("reader-locations")
            press("locations")
            choose_file(request, key, "Down")
            expect(str(readme), "版本说明的准备工作")
            choose_file(request, key, "End")
            expect(str(guide), "核对版本范围。")
            print("S10 滚动、来源、检出、安装、README、文本", guide, flush=True)
            capture("reader-text")
            if hosted:
                press("copy")
                expect("已复制路径")
            else:
                print("S10 剪贴板 Unknown，保留本机剪贴板", flush=True)
            if sys.platform == "darwin":
                press("show")
                expect("已请求显示文件位置", str(guide))
                print("S10 Finder 已接受显示请求", guide, flush=True)
            assert guide.read_text(encoding="utf-8") == "核对版本范围。"
            assert readme.read_text(encoding="utf-8") == "版本说明的准备工作"
            readme.unlink()
            choose_file(request, key, "Home", "Down")
            unavailable(expect, readme, "核对版本范围。")
            capture("reader-unavailable")
            press("retry")
            unavailable(expect, readme, "核对版本范围。")
            readme.write_text("恢复后的版本说明", encoding="utf-8")
            press("retry")
            expect(str(readme), "恢复后的版本说明")
            capture("reader-recovered")
            print("S11 重试仍失败，恢复后重试读到新正文", readme, flush=True)
        key("Escape")
        shown = expect("找到 2 个技能", RELEASE, BOOK)
        assert "关闭" not in shown and shown.count(RELEASE) == shown.count(BOOK) == 1
        field = next(n for n in request("tree")["nodes"] if n.get("key") == "lookup")
        assert field["value"] == "ReLeAsE" and original.read_bytes() == before
        print("S9/S12 关闭", field["value"], "两条同名行，原件未变", flush=True)
        if directory == demo:
            original.unlink()
            open_row(request, key, RELEASE)
            unavailable(expect, original, body)
            capture("reader-missing")
            press("close")
            original.write_bytes(before)
            restored = expect("找到 2 个技能", RELEASE, BOOK)
            assert restored.count(RELEASE) == restored.count(BOOK) == 1
            print("S11 原文缺失，关闭后仍有两条结果", flush=True)
    capture("reader-closed")
    if hosted:
        key("CmdOrCtrl+F")
        key("CmdOrCtrl+A")
        key("CmdOrCtrl+V")
        expect("找到 0 个技能")
        field = next(n for n in request("tree")["nodes"] if n.get("key") == "lookup")
        assert field["value"] == str(guide), field
        print("S10 粘贴读回", field["value"], flush=True)
    search("提纲", 1, [OUTLINE])
    search("找不到", 0, [])
    expect("没有找到“找不到”。", "清除筛选")
    key("Escape")
    restored = expect(total, REVIEW, RELEASE, OUTLINE, BOOK)
    assert "清除筛选" not in restored
    assert not (home / ".claude/skills").exists()
    bad = home / ".agents/skills/bad"
    bad.mkdir()
    (bad / "SKILL.md").write_text("invalid")
    key("CmdOrCtrl+R")
    expect("扫描不完整。请检查目录情况，修复后重新扫描。", total + " · 扫描不完整",
           "目录情况　1 个目录可用 · 4 个尚未创建 · 1 个问题")
    issue = str(bad / "SKILL.md") + "　SKILL.md 不可解析。请检查文件头和 description 后重新扫描。"
    press("roots")
    assert issue not in expect("目录情况　1 个目录可用 · 4 个尚未创建 · 1 个问题")
    press("roots")
    expect(issue)
    capture("roots")
    write_skill(bad, "fixed", "修复后重扫")
    key("CmdOrCtrl+R")
    expect("个人 · 5 个技能", "本机个人技能", "1 个技能", "fixed　修复后重扫")
    registry = config / "com.dimon.kitmesh/registry.json"
    registry.parent.mkdir(parents=True, exist_ok=True)
    for data, reason in [
        ("{", "登记已损坏，请修复文件后重新扫描。"),
        ('{"schemaVersion":4}', "登记版本过高，请升级 KitMesh 后重新扫描。"),
    ]:
        registry.write_text(data)
        key("CmdOrCtrl+R")
        blocked = expect(reason + "文件位置为 " + str(registry))
        assert ONE not in blocked and "个人 · 5 个技能" not in blocked and registry.read_text() == data
    with ExitStack() as cleanup:
        if os.name == "nt":
            import _winapi
            import msvcrt

            original_registry = registry.read_bytes()
            locked = cleanup.enter_context(registry.open("rb"))
            msvcrt.locking(locked.fileno(), msvcrt.LK_NBLCK, 1)
            cleanup.callback(msvcrt.locking, locked.fileno(), msvcrt.LK_UNLCK, 1)
            share_read_write = 0x1 | 0x2
            backup_semantics = 0x02000000
            probe = _winapi.CreateFile(
                str(registry), _winapi.GENERIC_READ, share_read_write, 0,
                _winapi.OPEN_EXISTING, backup_semantics, 0
            )
            cleanup.callback(_winapi.CloseHandle, probe)
            try:
                first_byte, status = _winapi.ReadFile(probe, 1)
            except OSError as error:
                if error.winerror != 33:
                    raise
                print(f"S3 登记首字节拒读 WinError={error.winerror}", registry, flush=True)
            else:
                raise AssertionError(
                    f"S3 登记首字节读取返回 {first_byte!r}，WinError={status}。请检查文件锁。文件位置为 {registry}"
                )
        else:
            registry.chmod(0)
            cleanup.callback(registry.chmod, 0o600)
        key("CmdOrCtrl+R")
        expect("无法读取登记，请检查文件和读取权限后重新扫描。文件位置为 " + str(registry))
    if os.name == "nt":
        assert registry.read_bytes() == original_registry, registry
        print("S3 解锁后读回登记，原件未变", registry, flush=True)
    registry.write_text('{"schemaVersion":1,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{}}')
    key("CmdOrCtrl+R")
    expect("个人 · 5 个技能", ONE, OUTLINE, BOOK)
    root = home / ".agents/skills"
    root.rename(home / "outside")
    key("CmdOrCtrl+R")
    expect("还没有找到技能", "个人 · 0 个技能")
    press("scope-picker")
    press("projects")
    expect("0 个项目 · 0 个技能", "还没有找到项目技能", "用 Claude Code 或 Codex 打开过且包含技能的项目会自动列出；其余项目可在设置页手动添加。")
    capture("project-empty")
    request("menu", path=["KitMesh", "设置…"])
    expect("项目文件夹", str(home / ".claude.json") + " 尚无项目记录。可在设置中手动添加项目文件夹。")
    press("done")
    expect("还没有找到项目技能")
    press("scope-picker")
    press("personal")
    root.write_text("not a directory")
    key("CmdOrCtrl+R")
    expect("扫描失败。请检查目录和读取权限后重新扫描。", "搜索 0 个技能", "扫描失败，请打开 KitMesh 查看详情")


def projects(phase, home, config, request, press, key, search, expect, capture):
    registry = config / "com.dimon.kitmesh/registry.json"
    manual, auto = home / "Handbook", home / "Atlas"

    def selected(name):
        nodes = request("tree")["nodes"]
        tabs = [n for n in nodes if n.get("key") in ("tab-skill", "tab-mcp")]
        assert [(n["key"], n["role"], n["label"]) for n in tabs] == [
            ("tab-skill", "button", "SKILL"), ("tab-mcp", "button", "MCP")]
        assert [n["key"] for n in tabs if "selected" in n.get("states", [])] == ["tab-skill"], tabs
        picker = next(n for n in nodes if n.get("key") == "scope-picker")
        assert picker["label"] == {"personal": "范围：个人", "projects": "范围：全部项目"}[name], picker
        press("scope-picker")
        expect("管理项目文件夹…")
        choices = [n for n in request("tree")["nodes"] if n.get("key") in ("personal", "projects")
                   or isinstance(n.get("key"), str) and n["key"].startswith("scope:")]
        assert [(n["key"], n["role"]) for n in choices[:2]] == [("personal", "button"), ("projects", "button")]
        assert [n["key"] for n in choices if "selected" in n.get("states", [])] == [name], choices
        key("Escape")
        request("idle")
        tree = request("tree")
        picker = next(n for n in tree["nodes"] if n.get("key") == "scope-picker")
        assert "expanded" not in picker.get("states", []) and not any(
            n.get("key") == "manage-projects" for n in tree["nodes"]), (picker, tree.get("focus"))

    def read(summary, directory, after):
        label = "release　" + summary
        open_row(request, key, label)
        expect(str(directory / "SKILL.md"), summary, "关闭")
        if directory == manual / "draft":
            press("locations")
            expect("未安装")
        capture(f"project-reader-{summary}")
        press("close")
        expect(after, label)

    if phase == 1:
        expect("1 个项目 · 1 个技能", "Atlas　1 个技能", ATLAS)
        selected("projects")
        capture("project-only")
        press("scope-picker")
        press("personal")
        expect("还没有找到技能")
        selected("personal")
        press("scope-picker")
        press("projects")
        press("scope-picker")
        press("manage-projects")
        expect("自动发现", str(auto), "Claude Code · 1 个技能", "手动添加")
        press("add")
        press("cancel")
        press("done")
        expect("1 个项目 · 1 个技能")
        assert not registry.exists()
        request("menu", path=["KitMesh", "设置…"])
        press("add")
        request("act", key="folder", action="focus")
        request("input", events=[dict(type="text", text=str(manual))])
        external = '{"schemaVersion":1,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{}}'
        registry.write_text(external)
        press("save")
        expect(f"未能确认添加项目文件夹 {manual}。登记 {registry} 已在外部更改。请重新读取后再选择。", "放弃本次改动并重新读取")
        capture("project-failure")
        assert registry.read_text() == external
        press("reload")
        assert str(manual) not in expect("项目文件夹", str(auto))
        press("add")
        request("act", key="folder", action="focus")
        request("input", events=[dict(type="text", text=str(manual))])
        if os.name != "nt" and os.geteuid() != 0:
            registry.parent.chmod(0o500)
            try:
                press("save")
                shown = expect("未能确认保存")
                assert any(str(registry.parent) in label and "配置目录写入权限" in label for label in shown)
                assert registry.read_text() == external and "移除" not in shown
                capture("project-denied")
            finally:
                registry.parent.chmod(0o700)
        press("save")
        expect(str(manual), "移除")
        capture("project-settings")
        press("done")
        expect("2 个项目 · 2 个技能")
        expect("Handbook　1 个技能", DRAFT, "收起 Handbook")
        read("为文档站整理版本说明", manual / "draft", "2 个项目 · 2 个技能")
        search("ReLeAsE", 2, [ATLAS, DRAFT])
        expect("项目技能，只在各自的项目里用", ATLAS, DRAFT)
        key("Escape")
        expect(DRAFT, "2 个项目 · 2 个技能")
    else:
        expect("个人 · 3 个技能")
        selected("personal")
        expand_demo(press, expect, "个人 · 3 个技能")
        press("repo:github.com/Demo/one")
        expect(REVIEW, RELEASE)
        search("ReLeAsE", 3, [RELEASE, ATLAS, DRAFT])
        expect("个人技能，所有项目都能用", RELEASE, "项目技能，只在各自的项目里用", ATLAS, DRAFT, "Handbook　1 个技能", "Atlas　1 个技能")
        capture("project-search")
        for summary, directory in [("整理提交记录", home / ".agents/skills/Demo/one/release"),
                                   ("核对桌面签名", auto / ".claude/skills/release"),
                                   ("为文档站整理版本说明", manual / "draft")]:
            read(summary, directory, "找到 3 个技能")
            assert next(n for n in request("tree")["nodes"] if n.get("key") == "lookup")["value"] == "ReLeAsE"
        search("Demo", 3, [RELEASE, REVIEW, OUTLINE])
        search("one", 2, [RELEASE, REVIEW])
        search("签名", 1, [ATLAS])
        expect("Atlas　1 个技能", "项目技能，只在各自的项目里用", ATLAS)
        search("HandBook", 1, [DRAFT])
        expect("Handbook　1 个技能", DRAFT)
        search("无此技能", 0, [])
        key("Escape")
        expect("个人 · 3 个技能", REVIEW, RELEASE)
        press("scope-picker")
        press("projects")
        expect("2 个项目 · 2 个技能", "Atlas　1 个技能")
        selected("projects")
        capture("project-restart")
        press("scope-picker")
        expect("管理项目文件夹…")
        press("scope:" + str(auto))
        assert DRAFT not in expect("范围：Atlas", ATLAS, "搜索 5 个技能", "全部", "可更新")
        press("tab-mcp")
        expect("重新核对", "添加服务器", "搜索 0 个服务器")
        controls = {n["key"]: n for n in request("tree")["nodes"] if n.get("key")}
        assert {"lookup", "mcp-reload", "mcp-create"} <= controls.keys()
        assert controls["lookup"]["placeholder"] == "搜索 0 个服务器"
        assert "mcp-count" not in controls
        assert not {"scope-picker", "all", "updates"} & controls.keys()
        assert "selected" in controls["tab-mcp"]["states"]
        assert "selected" not in controls["tab-skill"].get("states", [])
        press("mcp-reload")
        key("CmdOrCtrl+F")
        request("idle")
        request("input", events=[dict(type="text", text="demo")])
        assert next(n for n in request("tree")["nodes"] if n.get("key") == "lookup")["value"] == "demo"
        key("Escape")
        request("idle")
        assert not next(n for n in request("tree")["nodes"] if n.get("key") == "lookup").get("value")
        press("mcp-create")
        expect("新的 MCP 服务器", "从已有配置导入")
        press("mcp-dismiss")
        expect("搜索 0 个服务器")
        press("tab-skill")
        assert DRAFT not in expect("范围：Atlas", ATLAS, "搜索 5 个技能")
        press("scope-picker")
        press("projects")
        expect("2 个项目 · 2 个技能", ATLAS, DRAFT)
        press("workspace:" + str(manual))
        expect(ATLAS, "展开 Handbook")
        search("rEleASe", 3, [RELEASE, ATLAS, DRAFT])
        expect("个人技能，所有项目都能用", RELEASE, "项目技能，只在各自的项目里用", ATLAS, DRAFT)
        key("Escape")
        assert DRAFT not in expect("2 个项目 · 2 个技能", ATLAS, "展开 Handbook")
        selected("projects")
        request("menu", path=["KitMesh", "设置…"])
        expect(str(manual), str(auto), "移除", "Codex · 1 个技能", "手动添加")
        press("remove:" + str(manual))
        assert str(manual) not in expect("项目文件夹", str(auto))
        press("done")
        expect("1 个项目 · 1 个技能")
    roots = json.loads(registry.read_text())["projectScanRoots"]
    assert [item["asFoundPath"] for item in roots] == ([str(manual)] if phase == 1 else []), roots
    print("S11/S12 手动清单", phase, roots, flush=True)


def project_fixture(home, config, env, phase):
    auto = home / "Atlas"
    claude, codex = home / ".claude.json", home / ".codex/config.toml"
    if phase == 1:
        write_skill(auto / ".claude/skills/release", "release", "核对桌面签名")
        write_skill(home / "Handbook/draft", "release", "为文档站整理版本说明")
        subprocess.run(["git", "init", "-q", auto], env=env, check=True)
        commit(auto, env)
        (auto / "notes").write_text("uncommitted")
        support = config / "com.dimon.kitmesh"
        support.mkdir(parents=True)
        (support / "magpie-takeover-journal.json").write_text('{"skills":[]}')
        codex.parent.mkdir()
        codex.write_text("")
    else:
        fixture(home, env, north=False)
        codex.write_text(f"[projects.{json.dumps(str(auto))}]")
    claude.write_text(json.dumps(dict(projects={str(auto): {}} if phase == 1 else {}, mcpServers={"keep": {}})))
    index = home / ".codex/skills/kitmesh-skill-index/catalog.tsv"
    index.parent.mkdir(parents=True, exist_ok=True)
    index.write_text("keep")


def protected_files(home, config, env):
    roots = [home / part for part in ("Atlas", "Handbook", ".agents", ".codex", ".claude.json")]
    roots.append(config / "com.dimon.kitmesh/magpie-takeover-journal.json")
    files = {str(path.relative_to(home)): hashlib.sha256(path.read_bytes()).hexdigest()
             for root in roots for path in ([root] if root.is_file() else root.rglob("*"))
             if path.is_file() and ".git" not in path.parts}
    files["git status"] = subprocess.check_output(["git", "-C", home / "Atlas", "status", "--porcelain"], env=env, text=True)
    return files


@contextmanager
def automation_stream(process, address):
    family = socket.AF_INET if isinstance(address, tuple) else socket.AF_UNIX
    deadline = time.monotonic() + 15
    while process.poll() is None and time.monotonic() < deadline:
        with socket.socket(family) as conn:
            conn.settimeout(15)
            try:
                conn.connect(address)
            except (FileNotFoundError, ConnectionRefusedError):
                try:
                    process.wait(timeout=0.02)
                except subprocess.TimeoutExpired:
                    pass
                continue
            with conn.makefile("rwb", buffering=0) as stream:
                yield stream
            return
    raise RuntimeError(f"无法连接原生窗口 {address}，请检查启动日志和 --automation 构建。")


def main():
    binary, output = (Path(arg).resolve() for arg in sys.argv[1:3])
    output.mkdir(parents=True, exist_ok=True)
    scenarios = [(4, 5)] if sys.argv[3:] == ["--mapping"] else [(3,), (0,), (1, 2), (4, 5)]
    if sys.argv[3:] == ["--activity"]:
        scenarios = [(6, 7)]
    if sys.argv[3:] == ["--source"]:
        scenarios = [(8, 9)]
    if sys.argv[3:] == ["--install"]:
        scenarios = [(10, 11, 12)]
        if os.name != "nt":
            scenarios.extend([(13,), (14,)])
    for phases in scenarios:
        with tempfile.TemporaryDirectory() as temp:
            for phase in phases:
                run(binary, output, Path(temp).resolve(), phase)


def run(binary, output, home, phase):
    config = home / ("Library/Application Support" if sys.platform == "darwin" else ".config")
    env = dict(os.environ, HOME=str(home), CFFIXED_USER_HOME=str(home), USERPROFILE=str(home),
               APPDATA=str(config), LOCALAPPDATA=str(home / "Local"), XDG_CONFIG_HOME=str(config),
               XDG_DATA_HOME=str(home / ".local/share"), XDG_CACHE_HOME=str(home / ".cache"),
               LANG="zh_CN.UTF-8", TZ="Asia/Shanghai")
    if phase >= 10:
        import verify_install
        verify_install.prepare(phase, home, config, env, write_skill, commit)
    elif phase in (8, 9):
        import verify_source
        verify_source.prepare(phase, home, config, env, write_skill, commit)
    elif phase in (6, 7):
        if phase == 6:
            import verify_activity
            verify_activity.prepare(home, config, env, fixture)
    elif phase in (4, 5):
        installs = [home / folder / "skills/release" for folder in (".claude", ".codex")]
        if phase == 4:
            fixture(home, env)
            for path in installs:
                write_skill(path, "release", "本地编辑")
                (path / "asset").write_bytes(b"local asset")
        before = {file: file.read_bytes() for path in installs for file in path.iterdir()}
    elif phase == 3:
        check_fixture(home, env)
        before = check_files(home, env)
    elif phase:
        project_fixture(home, config, env, phase)
        before = protected_files(home, config, env)
    else:
        fixture(home, env)
    if os.name == "nt":
        with socket.socket() as port:
            port.bind(("127.0.0.1", 0))
            address = port.getsockname()
        env["MYGO_AUTOMATION"] = f"tcp:{address[0]}:{address[1]}"
    else:
        address = env["MYGO_AUTOMATION"] = str(home / f"app{phase}.sock")
    print("启动", binary, env["MYGO_AUTOMATION"], flush=True)
    with subprocess.Popen([binary], env=env, cwd=home) as process:
        try:
            with automation_stream(process, address) as stream:
                result = exercise(stream, home, config, output, phase)
            if phase >= 3 and sys.platform == "darwin":
                subprocess.run(["osascript", "-l", "JavaScript", "-e",
                                f"ObjC.import('AppKit'); $.NSRunningApplication.runningApplicationWithProcessIdentifier({process.pid}).terminate"],
                               check=True)
            if phase >= 4:
                if os.name == "nt":
                    code = process.poll()
                    if code is None:
                        wait_windows_exit(process)
                    else:
                        assert code == 0, code
                else:
                    assert process.wait(timeout=5) == 0
            elif phase == 3:
                slots, pids = result
                if os.name == "nt":
                    wait_windows_exit(process)
                else:
                    assert process.wait(timeout=5) == 0
                if pids:
                    for pid in pids:
                        try:
                            os.kill(pid, 0)
                        except ProcessLookupError:
                            continue
                        raise AssertionError(f"退出后 Git 传输仍存活 {pid}")
                    print("S3 应用退出，已回收 Git 和传输进程", pids, flush=True)
        finally:
            if process.poll() is None:
                process.terminate()
    if phase >= 6:
        return
    if phase in (4, 5):
        assert before == {file: file.read_bytes() for path in installs for file in path.iterdir()}
        print("S12 两处安装正文及资源字节未变", list(before), flush=True)
    elif phase == 3:
        after = check_files(home, env)
        assert before == after, (before, after)
        def rev(root, ref):
            return subprocess.check_output(["git", "-C", root, "rev-parse", ref], env=env, text=True).strip()
        first = home / ".agents/skills/demo"
        tip = rev(home / "remote", "HEAD")
        assert tip == rev(first, "origin/main") and tip != rev(first, "HEAD")
        assert slots[str(first)]["remoteTipSHA"] == tip
        registry = json.loads((config / "com.dimon.kitmesh/registry.json").read_text(encoding="utf-8"))
        assert registry["checkoutObservations"] == slots, registry
        assert not (first / "release.txt").exists()
        action = "系统退出" if os.name == "nt" else "应用退出" if sys.platform == "darwin" else "关窗退出"
        print(f"S13 {action}，跟踪版本", tip, "原文、分支、索引和配置未变", after, flush=True)
    elif phase:
        after = protected_files(home, config, env)
        assert before == after and after["git status"].strip(), (before, after)
        print("S12 文件摘要及 Git 状态未变", json.dumps(after, ensure_ascii=False), flush=True)


if __name__ == "__main__":
    main()
