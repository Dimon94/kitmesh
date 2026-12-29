"""MyGo 原生窗口自动化。回查只读取脱敏的可访问树字段和对应截图。"""
import base64
from contextlib import ExitStack
import json
import os
import re
import socket
import subprocess
import sys
import time

from .fixture import digest, draft, require


def fingerprint(doc):
    return digest(json.dumps(doc, sort_keys=True, ensure_ascii=False).encode())


def endpoint(home, number):
    if os.name == "nt":
        with socket.socket() as port:
            port.bind(("127.0.0.1", 0))
            address = port.getsockname()
        return address, f"tcp:{address[0]}:{address[1]}"
    address = str(home / f"w{number}.sock")
    return address, address


def connect(process, address):
    family = socket.AF_INET if isinstance(address, tuple) else socket.AF_UNIX
    deadline = time.monotonic() + 15
    while process.poll() is None and time.monotonic() < deadline:
        conn = socket.socket(family)
        conn.settimeout(15)
        try:
            conn.connect(address)
            return conn
        except (FileNotFoundError, ConnectionRefusedError):
            conn.close()
            try:
                process.wait(timeout=0.02)
            except subprocess.TimeoutExpired:
                pass
    raise ValueError("无法连接主窗口，请检查 --automation 构建和桌面会话")


class Desktop:
    def __init__(self, journey):
        self.t = journey
        self.f = journey.fixture
        self.process = None
        self.connections = ExitStack()
        self.number = 0
        self.action_deadline = None

    def request(self, method, **params):
        self.stream.write((json.dumps(dict(id=1, method=method, params=params)) + "\n").encode())
        reply = json.loads(self.stream.readline())
        target = params.get("key", method)
        require("result" in reply, f"MyGo {target} 失败，请检查窗口接线和自动化能力")
        return reply["result"]

    def start(self):
        self.action_deadline = None
        if self.f:
            address, endpoint_name = endpoint(self.f.home, self.number)
            env = dict(self.f.env, MYGO_AUTOMATION=endpoint_name)
            if sys.platform == "linux":
                require(os.getenv("DISPLAY") and os.getenv("DBUS_SESSION_BUS_ADDRESS"),
                        "缺少显示或会话总线，请通过 xvfb-run -a dbus-run-session -- 启动")
                env.update({k: os.environ[k] for k in ("DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS")
                            if k in os.environ})
                env["XDG_RUNTIME_DIR"] = str(self.f.home)
            self.process = subprocess.Popen([self.f.binary], cwd=self.f.work, env=env,
                                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
            sock = self.connections.enter_context(connect(self.process, address))
            self.stream = self.connections.enter_context(sock.makefile("rwb", buffering=0))
        for visit in range(2):
            skills = self.screen("技能", "SKILL", "MCP", "可更新")
            require("tab-skill" in skills and "tab-mcp" in skills, "技能页缺少顶栏切换入口")
            require(skills.get("scope-picker", {}).get("visible"), "技能页未显示范围选择按钮")
            require("lookup" in skills and re.fullmatch(r"搜索 [0-9]+ 个技能", skills["lookup"]["label"]),
                    "技能页缺少显示技能数量的搜索框")
            self.press("tab-mcp")
            panel = self.screen("资源库")
            require("mcp-reload" in panel and "mcp-create" in panel and "lookup" in panel
                    and "个服务器" in panel["lookup"]["label"], "MCP 顶栏控件或计数占位不符")
            require(not panel.get("scope-picker", {}).get("visible"), "MCP 面板仍显示技能范围选择按钮")
            if visit == 0:
                require("tab-skill" in panel, "MCP 面板缺少技能入口")
                self.press("tab-skill")

    def close(self):
        if self.process:
            self.connections.close()
            self.process.terminate()
            logs = self.process.communicate(timeout=10)[0]
            self.process = None
            self.f.redact(logs.decode(errors="replace"))

    def reopen(self):
        self.close()
        self.start()

    def observe(self, path, labels, wait_list=False, deadline=None, checked=None, invalid_key=None):
        if deadline is None:
            deadline = time.monotonic() + 8
        while True:
            self.request("idle")
            tree = self.request("tree")
            nodes = tree["nodes"]
            visible = [n for n in nodes if "offscreen" not in n.get("states", [])]
            shown = [n.get("label", "") for n in visible]
            keys = {n.get("key") for n in visible}
            ready = not wait_list or ("mcp-save" not in keys and {"mcp-reload", "mcp-create"} <= keys)
            if checked is not None:
                states = {n.get("key"): n.get("states", []) for n in visible}
                ready = ready and all(key in states and ("checked" in states[key]) == expected
                                      for key, expected in checked.items())
            if invalid_key:
                fields = {n["key"]: n for n in nodes if n.get("key")}
                target = fields.get(invalid_key)
                invalid = target is not None and "invalid" in target.get("states", [])
                focused = target is not None and tree.get("focus") == target["id"]
                error = bool(fields.get("mcp-error", {}).get("label"))
                ready = ready and invalid and focused and error
            if (ready and all(label in shown for label in labels)) or time.monotonic() >= deadline:
                break
        if invalid_key:
            require(ready, f"{invalid_key} 校验未就绪，错误提示={error}，无效标记={invalid}，焦点={focused}")
        if wait_list:
            require(ready, "提交后未回到 MCP 列表")
        if checked is not None:
            require(ready, "勾选与分配不符")
        controls = {n["key"]: dict(label=n.get("label", ""), value=n.get("value", ""),
                                    visible="offscreen" not in n.get("states", []),
                                    checked="checked" in n.get("states", []), focused=tree.get("focus") == n["id"],
                                    invalid="invalid" in n.get("states", [])) for n in nodes if n.get("key")}
        windows = self.request("windows")["windows"]
        require(len(windows) == 1 and windows[0]["visible"] and windows[0]["kind"] == "content", "不是单个可见主窗口")
        summary = self.f.redact(dict(labels=shown, controls=controls))
        if "mcp-command" in controls:
            value = summary["controls"]["mcp-command"]["value"]
            require(self.f.expand(value) == controls["mcp-command"]["value"], "命令路径转义不一致")
        if self.t.scenario.startswith("M03-"):
            for key, item in summary["controls"].items():
                if key not in {"mcp-json", "mcp-headers", "mcp-command", "mcp-url", "mcp-env", "mcp-timeout"}:
                    continue
                value = item["value"]
                item["digest"] = digest(value.encode())
                if key == "mcp-json":
                    try:
                        item["definition"] = fingerprint(self.f.redact(json.loads(controls[key]["value"])))
                    except json.JSONDecodeError:
                        pass
                if key in ("mcp-json", "mcp-headers"):
                    del item["value"]
        png = base64.b64decode(self.request("capture")["png"])
        path.write_bytes(png)
        return dict(summary, image=digest(png))

    def screen(self, title, *labels, wait_list=False, deadline=None, checked=None, invalid_key=None):
        if deadline is None:
            deadline = self.action_deadline
        self.action_deadline = None
        self.number += 1
        path = self.t.output / f"{self.t.scenario}-{self.number:02d}-{title}.png"
        seen = self.t.take(["screen", path.name], lambda: self.observe(path, labels, wait_list, deadline, checked, invalid_key))
        png = path.read_bytes()
        require(png.startswith(b"\x89PNG\r\n\x1a\n") and digest(png) == seen["image"], f"{title} 截图不符")
        require(all(label in seen["labels"] for label in labels), f"{title} 缺少预期文案")
        require(not any("调用成功" in label or "已连接" in label for label in seen["labels"]), "窗口误报调用成功")
        return seen["controls"]

    def wait_controls(self, ready, deadline, message):
        while True:
            self.request("idle")
            states = {n["key"]: n.get("states", []) for n in self.request("tree")["nodes"] if n.get("key")}
            if ready(states):
                return states
            require(time.monotonic() < deadline, message)

    def press(self, key, *, expect_list=False):
        if not self.f:
            return
        asynchronous = self.t.scenario.startswith(("M02-", "M03-"))
        self.action_deadline = None
        deadline = time.monotonic() + 8
        if asynchronous and (key == "mcp-cancel" or key.startswith("mcp-assign-")):
            before = self.wait_controls(lambda states: key in states and "disabled" not in states[key],
                                        deadline, "目标控件尚不可操作")
        else:
            self.request("idle")
        self.request("act", key=key, action="press")
        if not asynchronous:
            return
        if key.startswith("mcp-assign-"):
            def settled(states):
                if any(k.startswith(("mcp-retry-", "mcp-keepHost-", "mcp-completeRegistration-")) for k in states):
                    return True
                if key not in states or "disabled" in states[key]:
                    return False
                return self.t.scenario.startswith("M02-") or ("checked" in states[key]) != ("checked" in before[key])
            self.wait_controls(settled, deadline, "宿主分配未完成")
        elif key in ("mcp-save", "mcp-confirm"):
            def submitted(states):
                if "mcp-confirm" in states:
                    return False
                if "mcp-save" in states:
                    return not expect_list and "mcp-error" in states and "disabled" not in states["mcp-save"]
                return ("mcp-reload" in states and "mcp-create" in states
                        and "disabled" not in states.get("mcp-restore", []))
            message = "保存后未返回 MCP 列表" if expect_list else "提交后未返回列表或显示编辑错误"
            self.wait_controls(submitted, deadline, message)
        elif key == "mcp-cancel" or key.startswith(("mcp-retry-", "mcp-keepHost-", "mcp-completeRegistration-")):
            self.wait_controls(lambda states: key not in states, deadline, "宿主待办尚未处理完成")
        else:
            return
        self.action_deadline = deadline

    def fill(self, **values):
        if self.f:
            for field, value in values.items():
                self.request("idle")
                if field == "json" and "@/" in value:
                    value = json.dumps(self.f.expand(json.loads(value)), ensure_ascii=False)
                self.request("act", key="mcp-" + field, action="setValue", text=self.f.expand(value))

    def form(self, data, edit=False):
        self.press("mcp-edit-" + self.t.identity if edit else "mcp-create")
        if edit:
            controls = self.screen("编辑", "保存")
            require(controls["mcp-command"]["value"] == draft()["CommandLine"], "编辑回填丢失命令路径或参数")
        else:
            controls = self.screen("新建", "新的 MCP 服务器", "添加")
            require(controls["mcp-assigned-claude"]["checked"], "默认分配未选中")
            if not data["Assigned"]:
                self.press("mcp-assigned-claude")
        self.fill(name=data["Name"], command=data["CommandLine"], env=data["Environment"])
        controls = self.screen("填写", "保存" if edit else "添加")
        require(controls["mcp-command"]["value"] == data["CommandLine"] and
                controls["mcp-env"]["value"] == data["Environment"] and
                controls["mcp-name"]["value"] == data["Name"], "表单值不符")
        if not edit:
            require(controls["mcp-assigned-claude"]["checked"] == data["Assigned"], "分配选择不符")

    def expect_count(self, title, count, *labels):
        controls = self.screen(title, *labels)
        require("lookup" in controls and f"搜索 {count} 个服务器" in controls["lookup"]["label"],
                f"{title} 顶栏服务器计数不符")
        return controls

    def toggle_enable(self, server_id, close_after=True):
        self.press("mcp-edit-" + server_id)
        controls = self.screen("详情")
        key = "mcp-enable-" + server_id
        require(key in controls, "详情内缺少暂停/启用开关")
        self.press(key)
        if not self.f:
            return
        deadline = time.monotonic() + 8
        if close_after:
            def toggled(states):
                return (key in states and ("checked" in states[key]) != controls[key]["checked"]
                        and "mcp-dismiss" in states and "disabled" not in states["mcp-dismiss"])
            self.wait_controls(toggled, deadline, "启停后开关未更新或详情不能关闭")
            self.press("mcp-dismiss")
            return deadline
        if self.t.scenario.startswith("M02-"):
            self.wait_controls(lambda states: key not in states and "mcp-reload" in states,
                               deadline, "启停待办尚未返回列表")
            self.action_deadline = deadline

    def submit(self, kind, **params):
        deadline = None
        if kind in ("add", "edit"):
            before = self.t.disk()
            self.form(params["Draft"], kind == "edit")
            require(self.t.disk() == before, "提交前已启动或写入")
            self.press("mcp-save")
        elif kind in ("pause", "resume"):
            deadline = self.toggle_enable(self.t.identity)
        else:
            self.press("mcp-assign-" + self.t.identity + "-claude")
        controls = self.screen("提交", wait_list=kind in ("add", "edit", "pause", "resume"), deadline=deadline)
        require("mcp-reload" in controls and "mcp-create" in controls, "提交后未回到 MCP 列表")

    def row(self, name, assigned, enabled):
        labels = ("编辑 " + name, "分配给 Claude Code · " + name, "已暂停" if not enabled else "本机命令")
        controls = self.screen("列表", *labels)
        require(controls["mcp-assign-" + self.t.identity + "-claude"]["checked"] == assigned, "行内分配不符")
        self.press("mcp-edit-" + self.t.identity)
        detail = self.screen("状态核对", "启用 " + name)
        require(detail["mcp-enable-" + self.t.identity]["checked"] == enabled, "详情内启停开关状态不符")
        self.press("mcp-dismiss")
