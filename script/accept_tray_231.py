"""#231 独立桌面验收。只在专用工作流的隔离桌面运行。"""

import base64
import ctypes
import json
import os
from pathlib import Path
import platform
import select
import signal
import socket
import subprocess
import sys
import tempfile
import time

from verify_desktop import automation_stream, fixture, write_skill


binary, output = (Path(arg).resolve() for arg in sys.argv[1:])
scenario = os.environ["SCENARIO"]
watcher = "org.kde.StatusNotifierWatcher"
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


def bus(*args):
    return run("busctl", "--user", "--auto-start=no", "--json=short", *args)


def panel_state():
    info = bus("call", watcher, "/StatusNotifierWatcher", "org.freedesktop.DBus.Properties", "GetAll", "s", watcher)
    print("Xfce", info)
    return json.loads(info)["data"][0]


def xwindows():
    return run("wmctrl", "-lpx").splitlines()


def xid(pid):
    return next((r.split()[0] for r in xwindows() if r.split()[2] == str(pid) and r.endswith("KitMesh")), None)


def capture(name):
    path = output / (name + ".png")
    if sys.platform == "linux":
        run("scrot", "-o", str(path))
    elif os.name == "nt":
        from PIL import ImageGrab
        ImageGrab.grab().save(path)


def linux_setup():
    wait("Openbox", lambda: subprocess.run(["wmctrl", "-m"], capture_output=True).returncode == 0)
    print(run("wmctrl", "-m"))
    if scenario == "panel":
        subprocess.Popen(["xfce4-panel", "--disable-wm-check"])
        wait("StatusNotifierWatcher", lambda: watcher in run("busctl", "--user", "list"))
        assert panel_state()["IsStatusNotifierHostRegistered"]["data"]
        print("面板", xwindows(), run("xfconf-query", "-c", "xfce4-panel", "-lv"))
        capture("panel-before")
    else:
        assert watcher not in run("busctl", "--user", "list")
        print("D-Bus 可用，无面板", run("busctl", "--user", "list"))


def panel_menu(action):
    # 独立面板仅放一个托盘图标。取实际 X11 面板边界，在图标中心点开 GTK 菜单。
    panel = next(r.split()[0] for r in xwindows() if "xfce4-panel" in r.lower())
    geo = dict(line.split("=") for line in run("xdotool", "getwindowgeometry", "--shell", panel).splitlines())
    print("Xfce 面板", geo)
    x, y = (int(geo[a]) + int(geo[b]) // 2 for a, b in (("X", "WIDTH"), ("Y", "HEIGHT")))
    run("xdotool", "mousemove", str(x), str(y), "click", "1")

    def popup():
        for win in run("xdotool", "search", "--onlyvisible", "--maxdepth", "1", "--name", ".*").splitlines():
            if "POPUP_MENU" in run("xprop", "-id", win, "_NET_WM_WINDOW_TYPE"):
                return win

    popup_id = wait("Xfce 未显示托盘菜单", popup)
    print("原生菜单", popup_id, action)
    run("xdotool", "key", "Home" if action == opening else "End")
    capture("panel-open" if action == opening else "panel-quit")
    run("xdotool", "key", "Return")


def windows_setup():
    global shell, uia
    from ctypes import wintypes
    from pywinauto import Desktop
    user = ctypes.windll.user32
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


def explorer_icon():
    user = ctypes.windll.user32

    def icon():
        for container in (shell, user.FindWindowW("TopLevelWindowForOverflowXamlIsland", None),
                          user.FindWindowW("NotifyIconOverflowWindow", None)):
            if container and user.IsWindowVisible(container):
                for n in uia.window(handle=container).descendants():
                    if n.window_text() == "KitMesh" and n.is_visible() and (
                            container != shell or n.element_info.class_name.startswith("SystemTray")
                            or n.element_info.control_type == "Button" and "Taskbar" not in n.element_info.class_name):
                        return n

    target = icon()
    if not target:
        arrow = next((n for n in uia.window(handle=shell).descendants(control_type="Button")
                      if "hidden icons" in n.window_text().lower()), None)
        if arrow:
            arrow.click_input()
        target = wait("Explorer 未显示 KitMesh 图标", icon)
    print("Explorer 图标", target.element_info, target.rectangle())
    return target


def explorer_menu(action):
    from ctypes import wintypes
    from pywinauto import mouse
    user = ctypes.windll.user32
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
    print("原生菜单", popup, pid.value, labels, action)
    rect = wintypes.RECT()
    assert user.GetMenuItemRect(None, menu, labels.index(action), ctypes.byref(rect))
    point = ((rect.left + rect.right) // 2, (rect.top + rect.bottom) // 2)
    mouse.move(coords=point)
    capture("explorer-open" if action == opening else "explorer-quit")
    mouse.click(coords=point)


def windows_system_exit():
    from ctypes import wintypes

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
        print("Windows Restart Manager 非强制退出", target.pid, state())
        result = rm.RmShutdown(session, 0, None)
        print("RmShutdown", result, "进程返回值", process.poll())
        assert result == 0
    finally:
        rm.RmEndSession(session)


def mac(command, reply=False):
    process.stdin.write(command + "\n")
    process.stdin.flush()
    if reply:
        assert select.select([process.stdout], [], [], 10)[0], command
        return json.loads(process.stdout.readline())


def close():
    if sys.platform == "darwin":
        mac("close")
    elif os.name == "nt":
        from pywinauto import keyboard
        keyboard.send_keys("%{F4}")
    else:
        run("wmctrl", "-ic", window_id)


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
    reading = (str(home / ".agents/skills/North/book/release/SKILL.md"), "North/book　·　撰写公告", "关闭")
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
    if sys.platform == "linux":
        assert xid(process.pid) == window_id and int(run("xdotool", "getactivewindow")) == int(window_id, 16)
    if os.name == "nt":
        assert ctypes.windll.user32.GetForegroundWindow() == window_id
    expect(*reading)
    screenshot(action)


def focus_only():
    if mac("systemPrompt", True):
        unknown("系统提示占用前台")
    reading = read_north()
    for action in ("visible", "minimize", "close"):
        if action == "minimize":
            mac("minimize")
            wait("未最小化", lambda: mac("minimized", True))
        if action == "close":
            close()
            wait("未隐藏", lambda: not state()["visible"])
        menu = mac(opening, True)
        print(action, "NSMenu", menu)
        assert [opening, True] in menu
        assert_focus(action, reading)
        assert not mac("minimized", True)
    mac("quit")


def no_tray():
    names = run("busctl", "--user", "list")
    entry = f"org.kde.StatusNotifierItem-{process.pid}-"
    assert watcher not in names
    if scenario == "reject":
        print("拒收总线", run("busctl", "--address=" + os.environ["REJECT_BUS"], "list"))
        log = (output / "application.log").read_text()
        print("拒收", log)
        assert "系统托盘不可用" in log and "AccessDenied" in log and entry not in names
    else:
        assert entry in names
        print("已导出图标，无宿主", entry)
    read_north()
    request("act", key="close", action="press")
    expect("找到 2 个技能", "release")
    request("input", events=[dict(type="key", key="CmdOrCtrl+F")])
    request("idle")
    request("input", events=[dict(type="key", key="Escape")])
    expect("个人 · 4 个技能")
    write_skill(home / ".agents/skills/local", "local", "重扫新增")
    request("act", key="scan", action="press")
    expect("个人 · 5 个技能", "本机　1 个技能")
    screenshot("rescan")
    close()


def desktop(resident):
    global original, window_id
    original, = request("windows")["windows"]
    print("启动", process.pid, original)
    assert original["visible"]
    expect("个人 · 4 个技能")
    if scenario == "focus":
        focus_only()
        return
    if os.name == "nt":
        window_id = wait("KitMesh 主窗", lambda: ctypes.windll.user32.FindWindowW("MyGoWindow", "KitMesh"))
    else:
        window_id = wait("KitMesh 主窗", lambda: xid(process.pid))
    print("系统窗口", window_id)
    if scenario in ("reject", "no-host"):
        no_tray()
        return
    if scenario == "panel":
        items = panel_state()["RegisteredStatusNotifierItems"]["data"]
        assert any(i.startswith(f"org.kde.StatusNotifierItem-{process.pid}-") for i in items)
        menu = panel_menu
    else:
        menu = explorer_menu
    if not resident:
        if scenario == "windows-system":
            explorer_icon()
            capture("visible-exit")
            windows_system_exit()
            return
        capture("visible-exit")
        if scenario == "panel":
            print("系统退出 SIGTERM")
            process.send_signal(signal.SIGTERM)
        else:
            print("可见窗口下从 Explorer 退出，独立系统退出 Unknown")
            menu(quitting)
        return
    reading = read_north()
    close()
    wait("普通关闭未隐藏", lambda: not state()["visible"])
    print("隐藏", state())
    capture("resident")
    menu(opening)
    assert_focus("restored", reading)
    close()
    wait("第二次关窗未隐藏", lambda: not state()["visible"])
    menu(quitting)


def run_case(resident):
    global home, process, stream
    with tempfile.TemporaryDirectory() as temp:
        home = Path(temp).resolve()
        config = home / ("Library/Application Support" if sys.platform == "darwin" else ".config")
        env = dict(os.environ, HOME=str(home), CFFIXED_USER_HOME=str(home), USERPROFILE=str(home),
                   APPDATA=str(config), LOCALAPPDATA=str(home / "Local"), XDG_CONFIG_HOME=str(config),
                   XDG_DATA_HOME=str(home / ".local/share"), XDG_CACHE_HOME=str(home / ".cache"))
        if scenario == "reject":
            env["DBUS_SESSION_BUS_ADDRESS"] = env["REJECT_BUS"]
        fixture(home, env)
        if os.name == "nt":
            with socket.socket() as port:
                port.bind(("127.0.0.1", 0))
                address = port.getsockname()
            env["MYGO_AUTOMATION"] = f"tcp:{address[0]}:{address[1]}"
        else:
            address = env["MYGO_AUTOMATION"] = str(home / "app.sock")
        cmd = [binary, "--tray-desktop"] if scenario == "focus" else [binary]
        with (output / "application.log").open("a") as log, subprocess.Popen(
                cmd, env=env, cwd=home, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                stderr=log, text=True) as process:
            try:
                with automation_stream(process, address) as stream:
                    desktop(resident)
                assert process.wait(timeout=12) == 0
                print("进程退出", process.pid, process.returncode)
                if scenario == "panel":
                    wait("托盘残留", lambda: not panel_state()["RegisteredStatusNotifierItems"]["data"])
                if sys.platform == "linux":
                    assert not xid(process.pid)
                if os.name == "nt":
                    assert not ctypes.windll.user32.IsWindow(window_id)
                capture("resident-exited" if resident else "visible-exited")
            except BaseException:
                capture("failure")
                print((output / "application.log").read_text())
                if sys.platform == "linux":
                    print(run("xwininfo", "-root", "-tree"))
                raise
            finally:
                if process.poll() is None:
                    process.kill()
    print("PASS", scenario, "resident" if resident else "visible")


if __name__ == "__main__":
    print(scenario, platform.platform(), sys.version, binary)
    if sys.platform == "linux":
        linux_setup()
    elif os.name == "nt":
        windows_setup()
    run_case(scenario != "windows-system")
    if scenario in ("panel", "explorer"):
        run_case(False)
