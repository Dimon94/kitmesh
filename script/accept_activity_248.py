"""仅在 GitHub 托管桌面检查正式窗口或读取临时登记路径。"""

import base64
import ctypes
import json
import os
from pathlib import Path
import platform
import plistlib
import socket
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path.cwd() / "script"))
from verify_desktop import automation_stream


def visible_window(pid):
    if sys.platform == "win32":
        user = ctypes.windll.user32
        hwnd = user.FindWindowW(None, "KitMesh")
        owner = ctypes.c_ulong()
        user.GetWindowThreadProcessId(hwnd, ctypes.byref(owner))
        if owner.value == pid and user.IsWindowVisible(hwnd):
            return {"HWND": hwnd, "title": "KitMesh"}
    elif sys.platform == "linux":
        query = subprocess.run(["xdotool", "search", "--onlyvisible", "--all", "--pid", str(pid),
                                "--name", "^KitMesh$"], stdout=subprocess.PIPE, text=True)
        if query.returncode == 0:
            return {"XID": query.stdout.strip(), "title": "KitMesh"}
    else:
        cg = ctypes.CDLL("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
        cf = ctypes.CDLL("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
        ptr = ctypes.c_void_p
        cg.CGWindowListCopyWindowInfo.restype = ptr
        cf.CFPropertyListCreateData.restype = ptr
        cf.CFDataGetBytePtr.restype = ptr
        cf.CFDataGetLength.restype = ctypes.c_long
        windows = ptr(cg.CGWindowListCopyWindowInfo(1, 0))
        data = ptr(cf.CFPropertyListCreateData(None, windows, 100, 0, None))
        items = plistlib.loads(ctypes.string_at(cf.CFDataGetBytePtr(data), cf.CFDataGetLength(data)))
        cf.CFRelease(data)
        cf.CFRelease(windows)
        return next((w for w in items if w["kCGWindowOwnerPID"] == pid and w["kCGWindowLayer"] == 0
                     and w["kCGWindowBounds"]["Width"] >= 540 and w["kCGWindowBounds"]["Height"] >= 360), None)


def launch(process):
    deadline = time.monotonic() + 20
    while process.poll() is None and time.monotonic() < deadline:
        window = visible_window(process.pid)
        if window:
            print("正式应用可见", process.pid, window)
            return
        time.sleep(0.1)
    raise AssertionError(("未观察到正式窗口", process.pid, process.poll()))


def clipboard():
    if sys.platform == "win32":
        cmd = "[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes((Get-Clipboard -Raw)))"
        result = subprocess.check_output(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", cmd])
        return base64.b64decode(result).decode()
    cmd = ["pbpaste"] if sys.platform == "darwin" else ["xclip", "-selection", "clipboard", "-out"]
    return subprocess.check_output(cmd, timeout=10).decode()


def copy_path(stream, registry, output):
    def request(method, **params):
        stream.write((json.dumps(dict(id=1, method=method, params=params)) + "\n").encode())
        reply = json.loads(stream.readline())
        if "error" in reply:
            raise RuntimeError(reply)
        return reply["result"]

    def focus(**attrs):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            request("idle")
            tree = request("tree")
            for node in tree["nodes"]:
                if all(node.get(k) == v for k, v in attrs.items()) and "offscreen" not in node.get("states", []):
                    request("act", id=node["id"], action="focus")
                    request("idle")
                    assert request("tree")["focus"] == node["id"]
                    return
        raise AssertionError((attrs, tree))

    def key(name):
        request("input", events=[dict(type="key", key=name)])
        request("idle")

    print(request("windows"))
    focus(key="reset")
    key("Enter")
    focus(label=str(registry))
    key("CmdOrCtrl+A")
    (output / "selected.png").write_bytes(base64.b64decode(request("capture")["png"]))
    key("CmdOrCtrl+C")
    actual = clipboard()
    assert actual == str(registry), (str(registry), actual)
    print("系统剪贴板逐字一致", len(actual), actual)


if os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("HOST_TYPE") != "github-hosted":
    sys.exit("此脚本仅供一次性 GitHub 托管 runner 使用。")
mode, binary, output = sys.argv[1:]
binary = Path(binary).resolve()
with tempfile.TemporaryDirectory(dir=None if os.name == "nt" else "/tmp") as temp:
    base = Path(temp).resolve()
    home = base / ("Skill folder with spaces " * 4 + "工作区")
    config = home / ("Library/Application Support" if sys.platform == "darwin" else ".config")
    registry = config / "com.dimon.kitmesh/registry.json"
    registry.parent.mkdir(parents=True)
    env = dict(os.environ, HOME=str(home), USERPROFILE=str(home), CFFIXED_USER_HOME=str(home),
               XDG_CONFIG_HOME=str(config), APPDATA=str(config), LOCALAPPDATA=str(home / "Local"),
               XDG_DATA_HOME=str(home / ".local/share"), XDG_CACHE_HOME=str(home / ".cache"),
               GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1", GIT_ALLOW_PROTOCOL="file")
    if mode == "copy":
        registry.write_text("{")
        if os.name == "nt":
            with socket.socket() as port:
                port.bind(("127.0.0.1", 0))
                address = port.getsockname()
            env["MYGO_AUTOMATION"] = f"tcp:{address[0]}:{address[1]}"
        else:
            env["MYGO_AUTOMATION"] = address = str(base / "app.sock")
    print(platform.platform(), binary, mode, home, config)
    with subprocess.Popen([binary], env=env, cwd=home) as process:
        try:
            if mode == "launch":
                launch(process)
            else:
                with automation_stream(process, address) as stream:
                    copy_path(stream, registry, Path(output))
        finally:
            if process.poll() is None:
                process.terminate()
