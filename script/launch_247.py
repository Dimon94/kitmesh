"""在 GitHub 托管桌面按 PID 查验隔离的 KitMesh 正式窗口。"""
import ctypes
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile
import time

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

def launch(process):
    deadline = time.monotonic() + 20
    while process.poll() is None and time.monotonic() < deadline:
        window = visible_window(process.pid)
        if window:
            print("正式应用可见", process.pid, window)
            return
        time.sleep(0.1)
    raise AssertionError(("未观察到正式窗口", process.pid, process.poll()))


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
    print(platform.platform(), binary, home, config)
    with subprocess.Popen([binary], env=env, cwd=home) as process:
        try:
            launch(process)
        finally:
            if process.poll() is None:
                process.terminate()
