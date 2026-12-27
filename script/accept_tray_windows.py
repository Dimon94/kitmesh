import base64
import ctypes
import json
import os
from pathlib import Path
import platform
import psutil
from ctypes import wintypes
from PIL import ImageGrab
from pywinauto import keyboard, mouse
import socket
import subprocess
import sys
import tempfile
import time

from verify_desktop import automation_stream, fixture, check_fixture


binary, output = (Path(arg).resolve() for arg in sys.argv[1:])
scenario = os.environ["SCENARIO"]
user = ctypes.windll.user32
kernel = ctypes.windll.kernel32
opening, quitting = "打开 KitMesh", "退出 KitMesh"


def wait(description, read):
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        value = read()
        if value:
            return value
        time.sleep(0.08)
    raise AssertionError(description)


def run(*args):
    return subprocess.check_output(args, text=True).strip()


def unknown(reason):
    print("Unknown", reason)
    sys.exit(77)


def capture(name):
    ImageGrab.grab().save(output / (name + ".png"))


def windows_setup():
    global shell, uia
    from pywinauto import Desktop
    session = wintypes.DWORD()
    ctypes.windll.kernel32.ProcessIdToSessionId(os.getpid(), ctypes.byref(session))
    desktop = user.OpenInputDesktop(0, False, 1)
    shell = user.FindWindowW("Shell_TrayWnd", None)
    owner = wintypes.DWORD()
    user.GetWindowThreadProcessId(shell, ctypes.byref(owner))
    print("Windows", platform.platform(), "session", session.value, "desktop", desktop,
          "Shell_TrayWnd", shell, "owner", owner.value)
    if not desktop or not shell or not session.value:
        unknown("无可交互的 Explorer 通知区域")
    user.CloseDesktop(desktop)
    explorer = run("tasklist", "/fi", f"PID eq {owner.value}", "/fo", "csv", "/nh")
    print(explorer)
    assert "explorer.exe" in explorer.lower()
    uia = Desktop(backend="uia")
    print("通知区域", [(n.element_info.class_name, n.window_text())
                       for n in uia.window(handle=shell).descendants(control_type="Button")])
    capture("explorer-before")



def overflow():
    for cls in ("TopLevelWindowForOverflowXamlIsland", "NotifyIconOverflowWindow"):
        hwnd = user.FindWindowW(cls, None)
        if hwnd and user.IsWindowVisible(hwnd):
            return hwnd


def expand():
    if not overflow():
        arrow = next(n for n in uia.window(handle=shell).descendants(control_type="Button")
                     if "hidden icons" in n.window_text().lower())
        arrow.click_input()
    return wait("通知区域未展开", overflow)


def icon():
    for container in (shell, overflow()):
        if container:
            for n in uia.window(handle=container).descendants():
                if n.window_text() == "KitMesh" and n.is_visible() and (container != shell or n.element_info.class_name.startswith("SystemTray")):
                    return n


def explorer_icon():
    target = icon()
    if not target:
        expand()
        target = wait("Explorer 未显示 KitMesh 图标", icon)
    print("Explorer 图标", target.element_info, target.rectangle())
    return target


def exited(name):
    assert process.wait(timeout=12) == 0
    print("自然退出", process.pid, process.returncode, "原 HWND", window_id, "IsWindow", user.IsWindow(window_id))
    assert not user.IsWindow(window_id)
    panel = expand()
    wait("Explorer 图标残留", lambda: icon() is None)
    entries = [n.window_text() for n in uia.window(handle=panel).descendants(control_type="Button") if n.is_visible()]
    print("退出后通知区域", panel, entries)
    assert "KitMesh" not in entries
    capture(name + "-exited")
    keyboard.send_keys("{ESC}")


def explorer_menu(action, name, *status):
    target = explorer_icon()
    target.right_click_input()
    popup = wait("缺少 Win32 弹出菜单", lambda: user.FindWindowW("#32768", None))
    pid = ctypes.c_uint()
    user.GetWindowThreadProcessId(popup, ctypes.byref(pid))
    assert pid.value == process.pid
    menu = user.SendMessageW(popup, 0x01E1, 0, 0)
    labels = []
    for index in range(user.GetMenuItemCount(menu)):
        title = ctypes.create_unicode_buffer(256)
        user.GetMenuStringW(menu, index, title, len(title), 0x400)
        labels.append(title.value)
    enabled = [label for i, label in enumerate(labels) if label and not user.GetMenuState(menu, i, 0x400) & 3]
    print("原生菜单", popup, pid.value, labels, "可操作", enabled, "选择", action)
    assert enabled == [opening, quitting] and [s for s in labels if s] == [*status, opening, quitting]
    rect = wintypes.RECT()
    assert user.GetMenuItemRect(None, menu, labels.index(action), ctypes.byref(rect))
    point = ((rect.left + rect.right) // 2, (rect.top + rect.bottom) // 2)
    mouse.move(coords=point)
    capture(name)
    mouse.click(coords=point)


def windows_system_exit():

    class UniqueProcess(ctypes.Structure):
        _fields_ = [("pid", wintypes.DWORD), ("created", wintypes.FILETIME)]

    target = UniqueProcess(process.pid)
    times = [wintypes.FILETIME() for _ in range(3)]
    assert ctypes.windll.kernel32.GetProcessTimes(
        wintypes.HANDLE(int(process._handle)), ctypes.byref(target.created),
        *(ctypes.byref(t) for t in times))
    rm = ctypes.windll.rstrtmgr
    session = wintypes.DWORD()
    assert rm.RmStartSession(ctypes.byref(session), 0, ctypes.create_unicode_buffer(33)) == 0
    try:
        assert rm.RmRegisterResources(session, 0, None, 1, ctypes.byref(target), 0, None) == 0
        assert state()["visible"] and user.IsWindowVisible(window_id)
        print("Windows Restart Manager 非强制退出 flags=0", target.pid, target.created.dwHighDateTime, target.created.dwLowDateTime, state())
        result = rm.RmShutdown(session, 0, None)
        print("RmShutdown", result, "进程返回值", process.poll())
        assert result == 0
    finally:
        rm.RmEndSession(session)


def request(method, **params):
    stream.write((json.dumps(dict(id=1, method=method, params=params)) + "\n").encode())
    reply = json.loads(stream.readline())
    assert "result" in reply, reply
    return reply["result"]


def state():
    current, = request("windows")["windows"]
    assert current["id"] == original["id"] and current["kind"] == "content", current
    return current


def expect(*labels):
    def visible():
        request("idle")
        nodes = request("tree")["nodes"]
        shown = [n.get("label") for n in nodes if "offscreen" not in n.get("states", [])]
        if all(label in shown for label in labels):
            print("窗口", process.pid, labels)
            return nodes
    return wait(labels, visible)


def screenshot(name):
    (output / (name + ".png")).write_bytes(base64.b64decode(request("capture")["png"]))


def read_north():
    request("input", events=[dict(type="key", key="CmdOrCtrl+F")])
    request("idle")
    request("input", events=[dict(type="text", text="ReLeAsE")])
    nodes = expect("找到 2 个技能", "撰写公告")
    row = next(n for n in nodes if "撰写公告" in n.get("label", "") and n.get("key"))
    request("act", key=row["key"], action="focus")
    request("input", events=[dict(type="key", key="Enter")])
    reading = (str(home / ".agents/skills/North/book/release/SKILL.md"), "North/book　·　撰写公告", "撰写公告", "关闭")
    expect(*reading)
    screenshot("reading")
    return reading


def assert_focus(action, reading):
    def focused():
        current = state()
        if current["visible"] and current["focused"]:
            return current
    print("操作后", state())
    print(action, "前置", wait("未恢复焦点", focused))
    print("前台 HWND", user.GetForegroundWindow(), "最小化", user.IsIconic(window_id))
    assert user.GetForegroundWindow() == window_id and not user.IsIconic(window_id)
    expect(*reading)
    screenshot(action)


def hide():
    assert user.GetForegroundWindow() == window_id
    keyboard.send_keys("%{F4}")
    wait("普通关闭未隐藏", lambda: not state()["visible"] and not user.IsWindowVisible(window_id))
    assert user.IsWindow(window_id) and process.poll() is None
    print("常驻", process.pid, window_id, state())


def idle():
    total = "个人 · 4 个技能"
    expect(total)
    if scenario == "windows-system":
        explorer_icon()
        capture("visible-exit")
        windows_system_exit()
        return
    press("owner:Demo")
    press("repo:Demo/one")
    expect("review")
    reading = read_north()
    hide()
    capture("resident")
    explorer_menu(opening, "explorer-open", "找到 2 个技能")
    assert_focus("restored", reading)
    press("close")
    nodes = expect("找到 2 个技能")
    query = next(n["value"] for n in nodes if n.get("key") == "lookup")
    assert query == "ReLeAsE"
    screenshot("query")
    key("CmdOrCtrl+F")
    key("Escape")
    nodes = expect(total, "review")
    scope = [n["key"] for n in nodes if n["role"] == "radio" and "checked" in n["states"]]
    print("关闭阅读器后查询", query, "清空后范围", scope, "展开项 review")
    assert scope == ["personal"]
    screenshot("scope")
    hide()
    explorer_menu(quitting, "explorer-quit", total)


def key(name):
    request("input", events=[dict(type="key", key=name)])


def press(name):
    request("act", key=name, action="press")


personal = "个人 · 2 个技能"
progress = "正在检查 · 已完成 1 / 3 个目录"
complete = "检查完成 · 成功 3 · 失败 0 · 可更新 3 · 跳过 1"
old = "2020-01-01T00:00:00Z"


def start_data():
    check_fixture(home, env)
    for root in roots[1:]:
        subprocess.run(["git", "-C", roots[0], "worktree", "add", "-q", "--track", "-b",
                        root.name, root, "origin/main"], check=True, env=env)
    common = (roots[0] / ".git").stat()
    slots = {}
    for root in roots[1:]:
        digest = dict(checkoutCanonicalPath=str(root), gitCommonDirIdentifier=f"{common.st_dev}:{common.st_ino}",
                      normalizedRemoteURL="example.invalid/Demo/one", branchName=root.name, upstreamRefName="origin/main")
        slots[str(root)] = dict(result="failure", completedAt=old, identityDigest=digest)
    registry.parent.mkdir(parents=True)
    registry.write_text(json.dumps(dict(schemaVersion=1, projectScanRoots=[], sourceMappings={}, checkoutObservations=slots)))
    (home / "ssh").write_text('#!/bin/sh\nexec python "$HOME/transport.py"\n', newline="\n")
    (home / "transport.py").write_text("""import os, subprocess, sys, time
from pathlib import Path
root = Path.cwd()
home = Path(os.environ["USERPROFILE"])
with (home / "transfers").open("a") as trace:
    print(root.name, os.getpid(), file=trace)
with subprocess.Popen(["git", "upload-pack", str(home / "remote")], cwd=home, stdout=subprocess.PIPE) as upload:
    header = upload.stdout.read(4)
    assert len(header) == 4 and int(header, 16) > 4
    if root.name == "linked":
        (home / "waiting").write_text(str(upload.pid) + " " + header.decode())
        while not (home / "proceed").exists():
            time.sleep(0.02)
    sys.stdout.buffer.write(header)
    sys.stdout.buffer.flush()
    while data := upload.stdout.read1():
        sys.stdout.buffer.write(data)
        sys.stdout.buffer.flush()
    sys.exit(upload.wait())
""")


def transfers():
    path = home / "transfers"
    return [line.split() for line in path.read_text().splitlines()] if path.exists() else []


def load(name):
    data = subprocess.check_output([os.environ["LOAD232"]], env=env)
    (output / (name + ".json")).write_bytes(data)
    print(name, "Registry.Load", data.decode())
    return json.loads(data)


def handles():
    upload, header = (home / "waiting").read_text().split()
    trace = transfers()
    print("真实传输", trace, "upload-pack", upload, "首包长度", header)
    assert [row[0] for row in trace] == ["demo", "linked"]
    chain = [psutil.Process(int(upload))]
    while chain[-1].pid != process.pid:
        chain.append(chain[-1].parent())
    names = {}
    held = {}
    kernel.OpenProcess.restype = wintypes.HANDLE
    for child in chain:
        pid = child.pid
        names[pid] = " ".join(child.cmdline())
        print("在途", pid, child.ppid(), names[pid])
        handle = kernel.OpenProcess(0x101000, False, pid)
        assert handle
        held[pid] = wintypes.HANDLE(handle)
    assert int(trace[1][1]) in held
    assert any(" fetch " in c and "example.invalid" in c for c in names.values())
    assert any("upload-pack" in c for c in names.values())
    return held


def running(held):
    assert all(kernel.WaitForSingleObject(h, 0) == 258 for h in held.values())
    assert len(transfers()) == 2 and not history.exists()
    print("同一批进程仍在", list(held), "无第三次取回或历史")


def record_exit(held):
    times = {}
    for pid, handle in held.items():
        result = kernel.WaitForSingleObject(handle, 3000)
        stamps = [wintypes.FILETIME() for _ in range(4)]
        assert kernel.GetProcessTimes(handle, *(ctypes.byref(t) for t in stamps))
        code = wintypes.DWORD()
        assert kernel.GetExitCodeProcess(handle, ctypes.byref(code))
        times[pid] = stamps[1].dwHighDateTime << 32 | stamps[1].dwLowDateTime
        print("GetProcessTimes", pid, "wait", result, "exit", code.value, "FILETIME", times[pid])
        kernel.CloseHandle(handle)
    elapsed = time.monotonic() - started
    print("启动至回收秒", elapsed, "按内核退出时间排序", sorted(times, key=times.get))
    (output / "exit-times.json").write_text(json.dumps(times))
    return elapsed < 30 and all(0 < t < times[process.pid] for p, t in times.items() if p != process.pid)


def in_flight():
    nodes = expect(personal, "检查中 1/3")
    assert "disabled" in next(n["states"] for n in nodes if n.get("key") == "check")
    wait("第二根未进入受控传输", lambda: (home / "waiting").exists())
    held = handles()
    current = load("running")
    first = current[str(roots[0])]
    tip = subprocess.check_output(["git", "-C", home / "remote", "rev-parse", "HEAD"], env=env, text=True).strip()
    assert first["Succeeded"] and first["RemoteTipSHA"] == tip
    assert all(current[str(r)] == before[str(r)] for r in roots[1:])
    assert not history.exists()
    screenshot("progress")
    if scenario == "resident":
        key("CmdOrCtrl+F")
        request("idle")
        request("input", events=[dict(type="text", text="核对")])
        status = "找到 1 个技能"
        expect(status, "检查中 1/3")
        hide()
        explorer_menu(opening, "resident", status, progress)
        assert_focus("refocused", (status, "检查中 1/3"))
        hide()
        running(held)
        (home / "proceed").touch()
        wait("原批未完成", history.exists)
        entries = json.loads(history.read_bytes())["records"]
        item, = entries
        print("常驻完成", transfers(), item)
        assert item["action"] == "check-run" and item["outcome"] == "complete"
        assert item["checkRunScope"] == dict(checkableCount=3, succeededCount=3, failedCount=0, skippedCount=1)
        assert [line[0] for line in transfers()] == [r.name for r in roots]
        (output / "audit-history.json").write_bytes(history.read_bytes())
        slots = load("complete")
        assert len(slots) == 3 and all(v["Succeeded"] for v in slots.values())
        explorer_menu(opening, "completed-hidden", status, complete)
        assert_focus("completed-reopened", (status, "检查更新"))
        hide()
        explorer_menu(quitting, "completed-quit", status)
    elif scenario == "menu":
        hide()
        running(held)
        explorer_menu(quitting, "inflight-quit", personal, progress)
    else:
        explorer_icon()
        capture("visible-exit")
        running(held)
        windows_system_exit()
    return current, held


def launch(restart=False):
    global process, stream, original, window_id, started
    with socket.socket() as port:
        port.bind(("127.0.0.1", 0))
        address = port.getsockname()
    env["MYGO_AUTOMATION"] = f"tcp:{address[0]}:{address[1]}"
    started = time.monotonic()
    with (output / "application.log").open("a") as log, subprocess.Popen([binary], env=env, cwd=home, stderr=log) as process:
        try:
            with automation_stream(process, address) as stream:
                original, = request("windows")["windows"]
                assert original["visible"]
                window_id = wait("KitMesh 主窗", lambda: user.FindWindowW("MyGoWindow", "KitMesh"))
                owner = wintypes.DWORD()
                user.GetWindowThreadProcessId(window_id, ctypes.byref(owner))
                print("启动", scenario, process.pid, original, "HWND", window_id, "owner", owner.value)
                assert owner.value == process.pid
                uia.window(handle=window_id).set_focus()
                if restart:
                    nodes = expect(personal, "检查更新")
                    labels = [n.get("label", "") for n in nodes]
                    assert any(l.startswith("上次检查于 ") for l in labels)
                    assert not any("检查中" in l or "收起摘要" in l for l in labels)
                    print("重启未续跑", labels, transfers())
                    screenshot("restart")
                    explorer_menu(quitting, "restart-quit", personal)
                elif scenario in ("explorer", "windows-system"):
                    idle()
                else:
                    current, held = in_flight()
            exited("restart" if restart else scenario)
            if not restart and scenario in ("menu", "system"):
                return current, record_exit(held)
        except BaseException:
            capture("failure")
            print("取回", transfers(), "应用日志", (output / "application.log").read_text())
            if process.poll() is None:
                print("验收失败，清理夹具，不计通过", process.pid)
                subprocess.run(["taskkill.exe", "/T", "/F", "/PID", str(process.pid)])
            raise


windows_setup()
with tempfile.TemporaryDirectory() as temp:
    home = Path(temp).resolve()
    config = home / ".config"
    env = dict(os.environ, HOME=str(home), USERPROFILE=str(home), APPDATA=str(config), LOCALAPPDATA=str(home / "Local"),
               XDG_CONFIG_HOME=str(config), XDG_DATA_HOME=str(home / ".local/share"), XDG_CACHE_HOME=str(home / ".cache"))
    registry = config / "com.dimon.kitmesh/registry.json"
    history = registry.with_name("audit-history.json")
    roots = [home / ".agents/skills" / name for name in ("demo", "linked", "pending")]
    if scenario in ("explorer", "windows-system"):
        fixture(home, env)
        launch()
        assert not transfers() and not history.exists()
    else:
        start_data()
        before = load("before")
        result = launch()
        if scenario in ("menu", "system"):
            current, ordered = result
            after = load("after")
            assert after == current and all(before[str(r)] == after[str(r)] for r in roots[1:])
            assert len(transfers()) == 2 and not history.exists()
            print("退出后保留已完成槽，未完成槽与历史不变，待查未启动", transfers())
            launch(True)
            assert load("restarted") == after and len(transfers()) == 2 and not history.exists()
            assert ordered, "未证明全部传输和 Git 早于 KitMesh 退出"
        else:
            assert len(transfers()) == 3 and len(json.loads(history.read_bytes())["records"]) == 1
    print("PASS", scenario)
