"""#232 独立桌面验收。只在专用工作流的隔离桌面运行。"""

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

from verify_desktop import automation_stream, check_fixture, write_skill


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


clipped = []

def menu(name, status, detail=None, action=None):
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

    def layout():
        payload = json.loads(bus("call", service, "/MenuBar", "com.canonical.dbusmenu", "GetLayout", "iias", "0", "1", "0"))
        def labels(item):
            if isinstance(item, dict):
                if "label" in item:
                    yield [item["label"]["data"], item.get("enabled", {"data":True})["data"]]
                for child in item.values():
                    yield from labels(child)
            elif isinstance(item, list):
                for child in item:
                    yield from labels(child)
        return list(labels(payload))
    wanted = [[status, False]] + ([[detail, False]] if detail else []) + [[opening, True], [quitting, True]]
    actual = layout()
    print("GetLayout", actual)
    wait("菜单不符 " + str(wanted), lambda: layout() == wanted)
    print("Xfce 菜单匹配", name, wanted)
    def geometry():
        data = run("xdotool", "getwindowgeometry", "--shell", popup_id)
        return dict(line.split("=") for line in data.splitlines())

    previous = None
    def settled():
        nonlocal previous, since
        current = geometry()
        if current != previous:
            since, previous = time.monotonic(), current
            print("实际弹窗", name, current)
        if time.monotonic() - since >= 0.75:
            return current

    since = time.monotonic()
    stable = wait("同一次展开未稳定", settled)
    capture(name)
    assert popup() == popup_id and geometry() == stable
    print("同次展开稳定", name, stable, wanted)
    if detail:
        minimum = 323 if detail == complete else 236
        if int(stable["WIDTH"]) < minimum or int(stable["HEIGHT"]) < 122:
            clipped.append((name, stable, wanted))
    if action is None:
        run("xdotool", "key", "Escape")
    else:
        run("xdotool", "key", "Home" if action == opening else "End")
        run("xdotool", "key", "Return")
    if action == opening:
        wait("焦点", lambda: state()["visible"] and state()["focused"])
        assert xid(process.pid) == window_id and int(run("xdotool", "getactivewindow")) == int(window_id, 16)
        print("恢复", state(), window_id)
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



case = os.environ["CASE"]
personal = "个人 · 2 个技能"
projects = "2 个项目 · 2 个技能"
found = "找到 3 个技能"
progress = "正在检查 · 已完成 1 / 3 个目录"
complete = "检查完成 · 成功 3 · 失败 0 · 可更新 3 · 跳过 1"
manual = case == "no-host"
quit_case = case in ("menu", "system", "close")
old = "2020-01-01T00:00:00Z"

def start_data():
    check_fixture(home, env)
    for root in roots[1:]:
        subprocess.run(["git", "-C", roots[0], "worktree", "add", "-q", "--track", "-b", root.name, root, "origin/main"], check=True, env=env)
    write_skill(home/"Atlas/.claude/skills/release", "release", "核对桌面签名")
    write_skill(home/"Handbook/draft", "release", "为文档站整理版本说明")
    (home/".codex").mkdir()
    (home/".codex/config.toml").write_text(f'[projects."{home}/Atlas"]')
    manual_root = str(home/"Handbook")
    doc = dict(schemaVersion=1, projectScanRoots=[dict(canonicalPath=manual_root,asFoundPath=manual_root)],sourceMappings={},checkoutObservations={})
    common=(roots[0]/".git").stat()
    if quit_case or manual:
        for root in roots[1:]:
            digest=dict(checkoutCanonicalPath=str(root),gitCommonDirIdentifier=f"{common.st_dev}:{common.st_ino}",
                        normalizedRemoteURL="example.invalid/Demo/one",branchName=root.name,upstreamRefName="origin/main")
            at = time.strftime("%Y-%m-%dT%H:%M:%SZ",time.gmtime()) if manual else old
            doc["checkoutObservations"][str(root)] = dict(result="failure",completedAt=at,identityDigest=digest)
    registry.parent.mkdir(parents=True)
    if case=="scan":
        os.mkfifo(registry)
    else:
        registry.write_text(json.dumps(doc))
    os.mkfifo(home/"release")
    (home/"ssh").write_text("""#!/bin/sh
root=$PWD
echo "$root $$ $PPID" >> "$HOME/transfers"
if [ "$root" = "$HOME/.agents/skills/linked" ]; then
  read go < "$HOME/release" || exit 1
fi
cd "$HOME" || exit 2
exec git upload-pack remote
""")
    (home/"ssh").chmod(0o755)
    return doc

def key(name):
    request("input", events=[dict(type="key",key=name)])

def press(name):
    request("act",key=name,action="press")

def hide():
    run("wmctrl","-ic",window_id)
    wait("未隐藏",lambda:not state()["visible"])
    print("常驻",process.pid, state())

def transfers():
    path=home/"transfers"
    return [line.split() for line in path.read_text().splitlines()] if path.exists() else []

def load(name):
    data = subprocess.check_output([os.environ["LOAD232"]], env=env)
    (output/(name+".json")).write_bytes(data)
    print(name, "Registry.Load",data.decode())
    return json.loads(data)

def controlled():
    expect(personal,"检查中 1/3")
    wait("受控传输",lambda:len(transfers())>=2)
    trace=transfers()
    print("传输",trace)
    assert [line[0] for line in trace] == list(map(str,roots[:2])), trace
    pid=int(trace[1][1])
    git=os.getpgid(pid)
    cmd=run("ps","-o","pid,ppid,pgid,etimes,args","-p",f"{process.pid},{git},{pid}")
    print(cmd)
    assert " fetch " in cmd and "example.invalid" in cmd
    current=load("running")
    assert current[str(roots[0])]["Succeeded"]
    assert current[str(roots[0])]["RemoteTipSHA"] == run("git","-C",home/"remote","rev-parse","HEAD")
    if quit_case:
        assert len(current) == 3
        for root in roots[1:]:
            assert current[str(root)]["CompletedAt"]==old and not current[str(root)]["Succeeded"]
    print("检查按钮",next(n["states"] for n in request("tree")["nodes"] if n.get("key")=="check"))
    assert "disabled" in next(n["states"] for n in request("tree")["nodes"] if n.get("key")=="check")
    screenshot("progress")
    return pid,git,current

def release():
    print("释放前",transfers())
    assert len(transfers())==2
    (home/"release").write_text("go\n")
    wait("终态",history.exists)
    entries=json.loads(history.read_text())["records"]
    print("原批终态",entries)
    item,=entries
    assert item["action"]=="check-run" and item["outcome"]=="complete"
    assert item["checkRunScope"]==dict(checkableCount=3,succeededCount=3,failedCount=0,skippedCount=1)
    assert [line[0] for line in transfers()]==list(map(str,roots))
    print("取回结束",transfers())
    data=load("complete")
    assert len(data)==3 and all(v["Succeeded"] for v in data.values())
    (output/"audit-history.json").write_bytes(history.read_bytes())

def stop(pid,git):
    if case=="menu":
        hide()
    print("退出前",case,process.pid,state())
    capture("before-exit")
    with select.epoll() as poller:
        fds = {os.pidfd_open(p):p for p in (pid,git,process.pid)}
        for fd in fds:
            poller.register(fd,select.EPOLLIN|select.EPOLLONESHOT)
        began=time.monotonic()
        if case=="system":
            process.send_signal(signal.SIGTERM)
        elif case=="menu":
            menu("quit",personal,progress,quitting)
        else:
            run("wmctrl","-ic",window_id)
        order=[]
        while len(order)<3:
            events=poller.poll(5)
            assert events,order
            for fd,flags in events:
                order.append(fds[fd])
                print("pidfd EPOLLIN",len(order),fds[fd],flags,"读取时距退出请求",time.monotonic()-began)
        for fd in fds:
            os.close(fd)
    assert order[-1]==process.pid and time.monotonic()-started<30,order
    print("受控传输",pid,"Git",git,"KitMesh",process.pid,"内核退出顺序",order,"启动至退出秒",time.monotonic()-started)

def search():
    press("projects")
    expect(projects)
    if not manual:
        menu("projects",projects,progress)
    key("CmdOrCtrl+F")
    request("idle")
    request("input",events=[dict(type="text",text="ReLeAsE")])
    nodes=expect(found,"个人 · 1 个技能","项目 · 2 个技能")
    rows=[n for n in nodes if n["role"]=="listItem" and "release" in n.get("label","")]
    print("三条同名",[(n.get("key"),n["label"]) for n in rows])
    assert len(rows)==3
    screenshot("search")
    row=next(n for n in rows if "核对桌面签名" in n["label"])
    press(row["key"])
    reading=(str(home/"Atlas/.claude/skills/release/SKILL.md"),"核对桌面签名","关闭")
    expect(*reading)
    screenshot("reader-before")
    if not manual:
        hide()
        menu("reader-hidden",found,progress,opening)
        expect(*reading)
    release()
    if not manual:
        menu("reader-summary",found,complete)
    expect(*reading)
    screenshot("reader-after")
    press("close")
    nodes=expect(found,complete)
    assert next(n["value"] for n in nodes if n.get("key")=="lookup")=="ReLeAsE"
    key("CmdOrCtrl+F")
    request("idle")
    key("Escape")
    nodes=expect(projects,complete)
    assert [n["key"] for n in nodes if n["role"]=="radio" and "checked" in n["states"]]==["projects"]
    press("results")
    expect("可更新",str(roots[0]))
    screenshot("results")
    print("原文、范围和查询保持，已展开结果")

def desktop(restart):
    global original,window_id,service
    original,=request("windows")["windows"]
    assert original["visible"]
    window_id=wait("主窗口",lambda:xid(process.pid))
    print("启动",case,process.pid,original,window_id)
    if scenario=="panel":
        service=wait("面板登记",lambda:next((x.split("/")[0] for x in panel_state()["RegisteredStatusNotifierItems"]["data"] if x.startswith(f"org.kde.StatusNotifierItem-{process.pid}-")),None))
    else:
        assert watcher not in run("busctl","--user","list")
    if restart:
        nodes=expect(personal,"检查更新")
        labels=[n.get("label","") for n in nodes]
        assert any(l.startswith("上次检查于 ") for l in labels),labels
        assert not any("检查中" in l or "收起摘要" in l for l in labels)
        assert len(transfers())==2 and not history.exists()
        screenshot("restart")
        print("重启未到期",labels,transfers())
    elif case=="scan":
        expect("正在读取技能…")
        screenshot("loading")
        hide()
        menu("loading-hidden","正在读取技能…")
        registry.write_text(json.dumps(doc))
        registry.unlink()
        registry.write_text(json.dumps(doc))
        wait("扫描完成",lambda:any(n.get("label")==personal for n in request("tree")["nodes"]))
        menu("scanned-hidden",personal)
        assert not transfers() and not history.exists() and not load("scanned")
        print("扫描完成，关窗后无迟发取回")
    else:
        if manual:
            expect(personal,"检查更新")
            assert not transfers()
            press("check")
        pid,git,current=controlled()
        if quit_case:
            stop(pid,git)
            return current
        if case=="resident":
            key("CmdOrCtrl+F")
            request("idle")
            request("input",events=[dict(type="text",text="核对")])
            status="找到 2 个技能"
            expect(status,"检查中 1/3")
            hide()
            menu("resident",status,progress,opening)
            expect(status,"检查中 1/3")
            menu("refocus",status,progress,opening)
            nodes=expect(status,"检查中 1/3")
            assert "disabled" in next(n["states"] for n in nodes if n.get("key")=="check")
            screenshot("refocused")
            hide()
            os.kill(pid,0)
            os.kill(git,0)
            release()
            menu("completed-hidden",status,complete,opening)
            expect(status,"检查更新")
            menu("completed-reopened",status)
        else:
            search()
    if scenario=="panel":
        process.send_signal(signal.SIGTERM)
    else:
        run("wmctrl","-ic",window_id)

def launch(restart=False):
    global process,stream,started
    started=time.monotonic()
    with (output/"application.log").open("a") as log,subprocess.Popen([binary],env=env,cwd=home,stderr=log) as process:
        try:
            with automation_stream(process,env["MYGO_AUTOMATION"]) as stream:
                result=desktop(restart)
            assert process.wait(timeout=10)==0
            assert not xid(process.pid)
            if scenario=="panel":
                wait("托盘残留",lambda:not panel_state()["RegisteredStatusNotifierItems"]["data"])
            capture("restart-exited" if restart else "exited")
            print("自然退出",process.pid,process.returncode,transfers())
            return result
        except BaseException:
            capture("failure")
            print("取回",transfers(),"应用日志",(output/"application.log").read_text())
            if process.poll() is None:
                process.kill()
            raise

linux_setup()
with tempfile.TemporaryDirectory() as temp:
    home=Path(temp).resolve()
    config=home/".config"
    registry=config/"com.dimon.kitmesh/registry.json"
    history=registry.with_name("audit-history.json")
    roots=[home/".agents/skills"/name for name in ("demo","linked","pending")]
    env=dict(os.environ,HOME=temp,XDG_CONFIG_HOME=str(config),MYGO_AUTOMATION=str(home/"app.sock"),XDG_CACHE_HOME=str(home/".cache"),XDG_DATA_HOME=str(home/".local/share"))
    doc=start_data()
    if quit_case:
        before=load("before")
    current=launch()
    if quit_case:
        after=load("after")
        assert after==current and all(before[str(root)]==after[str(root)] for root in roots[1:])
        assert len(transfers())==2 and not history.exists()
        launch(True)
        assert load("restarted")==after and len(transfers())==2 and not history.exists()
    elif case!="scan":
        assert len(transfers())==3 and len(json.loads(history.read_text())["records"])==1
    else:
        assert not transfers() and not history.exists()
    assert not clipped, clipped
    print("PASS",case)
