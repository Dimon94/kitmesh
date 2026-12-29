"""python3 -BS script/verify_mcp.py run|readback S编号 外部证据目录 [--binary 自动化主窗口] [--window-only]。
M02-S1 至 M02-S10 走四宿主实窗，M03-S1 至 M03-S8 验收单台定义与双路径会话，独立于原 Claude 场景。缺少调用证据时返回 Unknown 和非零退出码。
M05-S1 至 S12 使用隔离对端，仅列举工具。S7 只核对登记变化，窗口生命周期由应用旅程接续。
原 S8–S10 只用当前源码。窗口场景的运行与回查都需要同一份 --automation 构建。
--window-only 仅验证窗口和配置，证据单独存放，Claude Code 调用仍为 Unknown。
Linux 运行时用 xvfb-run -a dbus-run-session -- 启动。离线编译复用 GOMODCACHE 和 GOCACHE。
"""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

from mcp import faults
from mcp.build import build, sources, window
from mcp.fixture import BLUE, ROOT, Fixture, digest, draft, require, stdio


FAULTS = {"S8": faults.s8, "S9": faults.s9, "S10": faults.s10}


class Journey:
    def __init__(self, scenario, output, record, fixture):
        self.scenario, self.output, self.record, self.fixture = scenario, output, record, fixture
        self.index = 0
        self.ids = {}
        self.sessions = set()
        self.challenges = set()
        self.ui = None

    def take(self, action, observe):
        events = self.record["events"]
        if self.fixture:
            events.append({"input": action, "value": observe()})
        event = events[self.index]
        require(event["input"] == action, "读回动作或顺序不符")
        self.index += 1
        return event["value"]

    def disk(self):
        return self.take("disk", lambda: self.fixture.disk())

    def change(self, action):
        return self.take(["external", action], lambda: self.fixture.change(action))

    def panel(self, kind, **params):
        if kind in ("pause", "resume", "edit", "remove", "assign", "revoke"):
            params.setdefault("ID", self.ids["demo"])
        request = dict(Kind=kind, **params)
        state = self.take(request, lambda: self.fixture.submit(request))
        for entry in state.get("Entries") or []:
            server = entry["Server"]
            self.ids[server["Name"]] = server["ID"]
        return state

    def submit(self, kind, **params):
        if self.ui:
            self.ui.submit(kind, **params)
            result = self.panel("read")
        else:
            result = self.panel(kind, **params)
        require(not result["Failure"] and not result["Actions"], f"{kind} 未完成")
        return result

    def add(self, first=BLUE, assigned=True):
        self.submit("add", Draft=draft(first=first, assigned=assigned))
        self.identity = self.ids["demo"]

    def state(self, name="demo", first=BLUE, enabled=True, assigned=True, extra=False):
        snapshot = self.panel("read")
        entries = snapshot["Entries"] or []
        require(not snapshot["Failure"] and not snapshot["Actions"] and len(entries) == 1 + extra, "登记数量或待办不符")
        rows = {e["Server"]["Name"]: e for e in entries}
        if extra:
            other = rows["second"]["Server"]
            require(other["Arguments"] == ["green", ""] and not other["Assignments"] and
                    other["ID"] == self.second, "独立登记被更改")
        row = rows[name]
        target = stdio(first)
        expected = dict(ID=self.identity, Name=name, Command=target["command"], Arguments=target["args"],
                        Environment=target["env"], Enabled=enabled, Assignments={"claude": {}} if assigned else {})
        require(self.identity and row["Server"] == expected and not row["Unverified"], "身份、命令、开关或分配不符")
        active = enabled and assigned
        require(row["HostState"] == ("managed" if active else "missing"), "归属不符")
        disk = self.disk()
        require(disk["targets"] == ({name: target} if active else {}), "个人入口与登记不符")
        if self.ui:
            self.ui.row(name, assigned, enabled)
        return disk

    def call(self, first=BLUE, name="demo"):
        if self.record["scope"] == "window-only":
            return
        before = self.disk()
        seen = self.take(["session", name, first], lambda: self.fixture.call(name, first))
        after = self.disk()
        challenge = seen["challenge"]
        require(seen["version"].endswith("(Claude Code)") and seen["exit"] == 0 and seen["session"]
                and seen["session"] not in self.sessions and challenge and challenge not in self.challenges,
                "缺少独立 Claude Code 会话")
        self.sessions.add(seen["session"])
        self.challenges.add(challenge)
        require(seen["uses"] == ["toolu_" + challenge] and seen["results"] == 1, "工具调用与返回无法配对")
        active = first not in ("failed", "absent")
        require(seen["offered"] and set(seen["offered"]) == {int(active)}, "模型收到错误工具清单")
        require(seen["tools"] == ([f"mcp__{name}__echo"] if active else []), "新会话工具清单不符")
        require(after["targets"] == before["targets"] and after["starts"] - before["starts"] == int(active),
                "服务启动次数或宿主入口异常")
        if active:
            require(seen["servers"] == ["connected"] and not seen["errors"] and
                    seen["answer"] == dict(challenge=challenge, argsMatch=True, referenceMatch=True), "挑战值、参数或引用不符")
        else:
            require(seen["servers"] == ([] if first == "absent" else ["failed"]) and
                    seen["errors"] == 1 and not seen["answer"], "未拒绝不存在或启动失败的工具")

    def run(self):
        s = self.scenario
        if s.startswith("M05-"):
            m05(self)
            require(self.index == len(self.record["events"]), "读回有多余步骤")
            return
        if s.startswith(("M02-", "M03-")):
            if s.startswith("M03-"):
                from mcp.m03.journey import exercise
            else:
                from mcp.multihost import exercise
            exercise(self)
            require(self.index == len(self.record["events"]), "读回有多余步骤")
            return
        if s in faults.TESTS:
            result = self.take(["go", s], lambda: faults.tests(s, self.fixture))
            require(result["exit"] == 0 and set(faults.TESTS[s]) <= set(result["passed"]), "缺少 Go 故障检查")
        baseline = self.disk()
        if s in FAULTS:
            FAULTS[s](self)
        else:
            from mcp.journeys import exercise
            exercise(self, baseline)
        require(self.disk()["samples"] == baseline["samples"], "命令、技能或其他范围样本被改变")
        require(self.index == len(self.record["events"]), "读回有多余步骤")


def m05(t):
    """只保存合成行的界面事实、文件摘要和对端计数。回查不启动对端。"""
    from contextlib import ExitStack
    from dataclasses import replace
    from threading import Event
    import time
    from mcp.desktop import Desktop
    from mcp.multihost import FILES

    sys.path.insert(0, str(ROOT / "script/mcp/m05"))
    import peer

    f, ui = t.fixture, Desktop(t)
    scene = int(t.scenario.split("-S")[1])
    samples = {s.name: s for s in peer.samples()}
    endpoints, gates, arrived, ids = {}, {}, {}, {}
    token = f.env["TEST_MODE"] if f else ""
    if f:
        f.env["TEST_MCP_VALUE"] = token

    def files():
        def hashes():
            paths = [f.home / path for path in FILES.values()] + [f.registry]
            paths.extend(sorted(p for p in f.private.rglob("*.json") if p != f.registry))
            return [digest(p.read_bytes()) if p.exists() else None for p in paths]
        require(t.take("隔离目录回收", lambda: not any(f.home.glob("kitmesh-mcp-*"))), "隔离目录未回收")
        return t.take("登记和个人配置", hashes)

    def observe(title, expected):
        def capture():
            end = time.monotonic() + 8
            while True:
                tree = ui.request("tree")["nodes"]
                labels = {n["key"]: n.get("label", "") for n in tree if n.get("key")}
                if all(labels.get(k, "").startswith(v) and k in labels for k, v in expected.items()):
                    break
                require(time.monotonic() < end, title+" 未出现预期行状态")
            return {k: labels[k] for k in expected}
        labels = t.take(["阶段", title], capture)
        require(all(labels[k].startswith(v) for k, v in expected.items()), title+" 行状态不符")
        ui.screen(title)
        return labels

    def facts():
        def read():
            result = {}
            for name, ep in endpoints.items():
                verdict = peer.judge_list(ep.sample, ep)
                result[name] = dict(ep.readback(), stage=verdict.stage.value, failure=verdict.failure,
                                    methods=[m for m, _ in ep.requests()], stream=ep.stream_open)
            return result
        result = t.take("对端阶段", read)
        require(all(not item["calls"] for item in result.values()), "发生工具调用")
        return result

    def add(name, sample, *, host=None, pause=False, hold=None):
        if f:
            ep = peer.start(replace(sample, token=token), work=f.work)
            stack.callback(ep.close)
            endpoints[name] = ep
            doc = dict(ep.server, name=name)
            if hold:
                gate = gates[name] = Event()
                waiting = arrived[name] = Event()
                stack.callback(gate.set)
                send = ep.message

                def controlled(headers, path, request):
                    if request["method"] == hold and (hold != "tools/list" or request.get("params")):
                        waiting.set()
                        gate.wait(30)
                    return send(headers, path, request)
                ep.message = controlled
            if name == "missing":
                doc["headers"] = {"Authorization": "${M05_ABSENT}"}
            elif name == "broken":
                doc["command"] = str(f.work / "absent")
            elif name == "list-timeout":
                doc["timeout"] = 1000
            elif name in ("HOME", "tmp"):
                doc["env"][name] = str(f.work / "external")
            elif name == "locked":
                script = f.work / "locked.py"
                script.write_text(LOCKED_PEER, encoding="utf-8")
                doc["args"].insert(2, str(script))
            ui.press("mcp-create")
            if host != "claude":
                ui.press("mcp-assigned-claude")
            if host == "pi":
                ui.press("mcp-assigned-pi")
            ui.press("mcp-show-json")
            ui.fill(json=json.dumps(doc))
            ui.press("mcp-save")
        def identity():
            state = f.submit(dict(Kind="read"))
            require(not state["Failure"] and not state["Actions"], "保存失败或留下待办")
            return {e["Server"]["Name"]: e["Server"]["ID"] for e in state["Entries"] or []}
        order = t.take(["登记", name], identity)
        require(name in order and len(order) == len(ids)+1, "未保存合成登记")
        ids.clear()
        ids.update(order)
        if pause:
            ui.press("mcp-enable-"+ids[name])
        ui.press("mcp-reload")

    def review(name=None):
        selected = [name] if name else list(ids)
        ui.press("mcp-test-"+ids[name] if name else "mcp-test-all")
        controls = ui.screen("清单", "开始测试", "返回")
        targets = [key.removeprefix("mcp-target-") for key in controls if key.startswith("mcp-target-")]
        require(targets == [ids[n] for n in selected], "清单顺序或范围不符")
        for n in selected:
            label = controls["mcp-target-"+ids[n]]["label"]
            require(label.startswith(n+" · ") and label.endswith(("将执行本地命令", "将访问远端")), "清单缺少目标或动作")
            if n == "paused":
                require("stdio · 已暂停 · Pi" in label, "暂停或分配不符")
            if n == "inventory":
                require("HTTP · 已启用 · 仅入库" in label, "仅入库状态不符")

    def passed(name, tools, expand=True):
        key = "mcp-tools-"+ids[name]
        observe("通过", {key: f"测试通过 · {len(tools)} 个工具"})
        if expand:
            ui.press(key)
            prefix = "mcp-tool-"+ids[name]+"-"
            expected = {prefix+str(i): tool["name"] for i, tool in enumerate(tools)}
            if tools and tools[0] == peer.SEARCH:
                expected[prefix+"0-description"] = peer.SEARCH["description"]
                expected[prefix+"0-parameters"] = "limit · string · 可选\nquery · string · 必填"
            if scene == 8:
                expected[prefix+"0-description"] = "未提供描述"
                for i, text in enumerate(("无参数", "未限定字段", "复杂结构", "未提供参数摘要")):
                    expected[prefix+str(i)+"-parameters"] = text
            require(observe("工具", expected) == expected, "参数摘要或描述不符")
            ui.press(key)

    def check_list(name):
        item = facts()[name]
        # #314 的 stdio 和 HTTP 关闭可能没有对端释放事件，单独保留该事实。
        require(item["stage"] == "release" and item["failure"] in (None, "incomplete"),
                "对端未确认完整列举")
        require(item["methods"][:3] == ["initialize", "notifications/initialized", "tools/list"] and
                item["methods"].count("initialize") == 1, "握手顺序或次数不符")
        if name == "sse-relative":
            require(not item["stream"], "旧版 SSE 流未关闭")

    def reset(name, sample):
        if f:
            ep = endpoints[name]
            with ep.lock:
                ep.sample = replace(sample, token=token)
                ep.sent.clear()
                ep.observed.clear()
                ep.version = ""

    def start(name=None):
        review(name)
        ui.press("mcp-test-start")

    local, remote = samples["stdio-round-1"], samples["http-json-two-pages"]
    with ExitStack() as stack:
        stack.callback(ui.close)
        ui.start()
        if scene == 5:
            require(t.take("空库禁用", lambda: any(n.get("key") == "mcp-test-all" and
                    "disabled" in n.get("states", []) for n in ui.request("tree")["nodes"])), "空库允许开始")
        if scene in (1, 2, 3, 4, 8):
            cases = [s for s in samples.values() if s.scenario == t.scenario]
            if scene == 1:
                cases = [local]
            if scene == 3:
                cases.extend([replace(remote, name="missing"), replace(local, name="broken")])
            if scene == 8:
                schemas = (dict(type="object", properties={}, additionalProperties=False),
                           dict(type="object"), {"$ref": "#/sample"}, None)
                tools = tuple(dict(name=f"tool{i}", **({"inputSchema": schema} if schema else {}))
                              for i, schema in enumerate(schemas))
                cases = [replace(remote, name="boundary", pages=(tools,))]
            for sample in cases:
                name = sample.name
                add(name, sample)
                before = files()
                review(name)
                require(not facts()[name]["connections"], "开始前已连接")
                ui.press("mcp-test-start")
                if scene in (3, 4):
                    reason = {"missing": "配置错误 · 请补齐变量 M05_ABSENT", "broken": "启动失败",
                              "refused": "连接失败", "missing-endpoint": "连接失败",
                              "protocol-mismatch": "协议握手失败", "repeat-cursor": "列举失败",
                              "list-timeout": "列举超时"}.get(name, "需要授权")
                    observe("诊断", {"mcp-status-"+ids[name]: reason})
                    item = facts()[name]
                    if name in ("missing", "broken", "refused"):
                        require(not item["connections"], "失败项意外连接")
                    if name == "repeat-cursor":
                        require(item["failure"] == "repeat_cursor", "未观察到第二页重复游标")
                    if scene == 4:
                        require(item["requests"] == (1 if name.startswith("init") else 3), "授权失败后重发")
                    if scene == 4 or name in ("repeat-cursor", "protocol-mismatch"):
                        reset(name, remote)
                        start(name)
                        passed(name, (peer.SEARCH, peer.FETCH, *peer.BOUNDARY))
                        check_list(name)
                else:
                    passed(name, [tool for page in sample.pages for tool in page])
                    check_list(name)
                    if scene == 1:
                        reset(name, samples["stdio-round-2"])
                        start(name)
                        passed(name, [peer.FETCH])
                        check_list(name)
                        require(facts()[name]["processes"] == 2, "未换进程")
                require(before == files(), "测试改变登记或宿主配置")
            return

        if scene in (5, 6, 11):
            count = {5: 6, 6: 5, 11: 4}[scene]
            names = ["locked" if scene == 11 else "first", "second", "third", "fourth", "fifth", "sixth"][:count]
            for i, name in enumerate(names):
                sample = local if name == "locked" else samples["protocol-mismatch"] if i == 5 else remote
                hold = "initialize" if i < 3 or (scene == 5 and i == 3) else None
                if scene == 6:
                    hold = (None, "initialize", "tools/list", "initialize", None)[i]
                add(name, sample, hold=hold, pause=scene == 5 and i == 1)
            before = files()
            start()

            def barrier(names):
                require(t.take(["到达屏障", names], lambda: all(arrived[n].wait(8) for n in names)),
                        "未到达预期握手或分页屏障")

            def release(name):
                if f:
                    gates[name].set()

            def phases(values):
                observe("并发", {"mcp-status-"+ids[n]: v for n, v in values.items()})
            if scene == 5:
                barrier(names[:3])
                phases(dict(first="测试中", second="测试中", third="测试中", fourth="排队中"))
                initial = facts()
                require(all(not initial[n]["connections"] for n in names[3:]), "提前补位")
                release("second")
                passed("second", remote.tools, False)
                barrier(["fourth"])
                phases(dict(first="测试中", third="测试中", fourth="测试中", fifth="排队中"))
                require(not facts()["fifth"]["connections"], "释放一席却补入多项")
                release("fourth")
                release("third")
                release("first")
                observe("汇总", {"mcp-test-progress": "已结束 6/6 · 通过 5 · 失败 1 · 需要授权 0 · 取消 0"})
                for n in names[:5]:
                    check_list(n)
                phases(dict(sixth="协议握手失败"))
            elif scene == 6:
                barrier(names[1:4])
                passed("first", remote.tools, False)
                phases(dict(second="测试中", third="测试中", fourth="测试中", fifth="排队中"))
                ui.press("mcp-test-cancel")
                observe("取消", {"mcp-test-progress": "已结束 5/5 · 通过 1 · 失败 0 · 需要授权 0 · 取消 4"})
                require(not facts()["fifth"]["connections"], "排队项已启动")
                start("fifth")
                passed("fifth", remote.tools, False)
                for n in names[1:4]:
                    release(n)
                check_list("fifth")
            else:
                if f:
                    stack.callback(unlock, f)
                for cancel in (False, True):
                    if cancel:
                        for n in names:
                            reset(n, local if n == "locked" else remote)
                            if f and n in gates:
                                gates[n].clear()
                                arrived[n].clear()
                        start()
                    barrier(names[:3])
                    if f and os.name == "nt":
                        held, = f.home.glob("kitmesh-mcp-*/work/locked/held")
                        handle = stack.enter_context(held.open("rb"))
                    release("locked")
                    phases(dict(locked="清理中", fourth="排队中"))
                    phases(dict(locked="清理未完成 · 临时目录", fourth="排队中"))
                    ui.press("mcp-check-"+ids["locked"])
                    phases(dict(locked="清理未完成", fourth="排队中"))
                    if cancel:
                        ui.press("mcp-test-cancel")
                        phases(dict(locked="清理未完成", fourth="已取消"))
                    require(not facts()["fourth"]["requests"], "受阻时提前补位")
                    if f:
                        if os.name == "nt":
                            handle.close()
                        unlock(f)
                    if not cancel:
                        passed("locked", local.tools, False)
                        passed("fourth", remote.tools, False)
                    release("second")
                    release("third")
                    counts = "通过 0 · 失败 0 · 需要授权 0 · 取消 4" if cancel else "通过 4"
                    observe("释放", {"mcp-test-progress": "已结束 4/4 · "+counts})
                    check_list("locked")
            require(before == files(), "批量测试写入配置")
            return

        if scene == 7:
            add("original", local)
            start("original")
            passed("original", local.tools, False)
            key = ids["original"]
            for action in ("edit", "remove"):
                if f:
                    state = f.submit(dict(Kind=action, ID=key, Draft=draft("changed", assigned=False)))
                    require(not state["Failure"], "独立变更失败")
                ui.press("mcp-reload")
                if action == "edit":
                    observe("替换", {"mcp-status-"+key: "未测试", "mcp-edit-"+key: "编辑 changed"})
                else:
                    controls = ui.screen("移除", "0 台")
                    require("mcp-test-"+key not in controls, "移除后旧行重现")
            check_list("original")
            return

        if scene == 9:
            add("paused", local, host="pi", pause=True)
            add("inventory", remote)
            add("ordinary", local, host="claude")
            before = files()
            for name in ("paused", None):
                review(name)
                ui.press("mcp-test-back")
            require(not any(v["connections"] for v in facts().values()), "返回后已连接")
            start("paused")
            passed("paused", local.tools, False)
            check_list("paused")
            review("paused")
            ui.press("mcp-test-back")
            passed("paused", local.tools, False)
            reset("paused", local)
            start()
            observe("全库", {"mcp-test-progress": "已结束 3/3 · 通过 3"})
            for name in ids:
                check_list(name)
        elif scene == 10:
            add("stale", local)
            review()
            if f:
                extra = f.submit(dict(Kind="add", Draft=draft("extra", assigned=False)))
                require(not extra["Failure"], "独立新增失败")
            ui.press("mcp-test-start")
            ui.screen("新增后撤回", "测试范围已变化，请重新选择")
            ui.press("mcp-reload")
            for action in ("pause", "resume", "assign", "revoke", "edit", "damage", "remove"):
                review("stale")
                if f:
                    if action == "damage":
                        saved = f.registry.read_bytes()
                        f.registry.write_bytes(b"{")
                    else:
                        state = f.submit(dict(Kind=action, ID=ids["stale"], Draft=draft("stale", assigned=False)))
                        require(not state["Failure"], "独立修改失败")
                ui.press("mcp-test-start")
                message = "无法读取资源库，请重新核对后再选择" if action == "damage" else "测试范围已变化，请重新选择"
                ui.screen("撤回", message)
                if f and action == "damage":
                    f.registry.write_bytes(saved)
                ui.press("mcp-reload")
            require(not facts()["stale"]["connections"], "清单失效后仍执行")
            return
        else:
            conflicts = ["HOME", "tmp"] if os.name == "nt" else ["HOME"]
            for key in conflicts:
                add(key, local)
            add("normal", local)
            before = files()
            start()
            passed("normal", local.tools, False)
            check_list("normal")
            for key in conflicts:
                observe("冲突", {"mcp-status-"+ids[key]: "配置错误 · 请移除隔离目录变量 "+key})
                require(not facts()[key]["connections"], "冲突项启动")
            require(t.take("外部目录未写入", lambda: not (f.work / "external").exists()), "写入外部目录")
        require(before == files(), "测试改变登记或宿主配置")


LOCKED_PEER = """
import pathlib, runpy, sys
locked = pathlib.Path.cwd() / 'locked'
locked.mkdir()
(locked / 'held').touch()
locked.chmod(0o500)
sys.argv = sys.argv[1:]
runpy.run_path(sys.argv[0], run_name='__main__')
"""


def unlock(f):
    for path in f.home.glob("kitmesh-mcp-*/work/locked"):
        path.chmod(0o700)


def execute(args, path, scope):
    identity = dict(scenario=args.scenario, scope=scope, source=sources())
    with tempfile.TemporaryDirectory(dir=args.scratch, prefix="km-") as temp:
        root = Path(temp).resolve()
        if args.binary:
            binary = args.binary.resolve()
            env = dict(HOME=str(root), USERPROFILE=str(root), PATH=os.environ["PATH"], GOENV="off")
            if os.name == "nt":
                env["SystemRoot"] = os.environ["SystemRoot"]
            identity["window"] = window(binary, env)
        if args.mode == "readback":
            record = json.loads(path.read_bytes())
            require(record["complete"] and all(record[k] == v for k, v in identity.items()),
                    "证据不完整，或当前源码、窗口、场景、验收范围不匹配")
            Journey(args.scenario, path.parent, record, None).run()
            return record
        path.parent.mkdir(parents=True, exist_ok=True)
        if args.binary:
            require(not root.is_relative_to(Path.home().resolve()),
                    "临时目录会在窗口显示个人路径，请用 --scratch 指定用户目录外的临时目录")
        fixture = Fixture(root / "MCP Home", root / ("panel.exe" if os.name == "nt" else "panel"))
        if args.binary:
            fixture.binary = binary
        if not args.scenario.startswith("M02-") or os.name == "nt":
            build(fixture, probe=args.scenario in ("M03-S2", "M03-S3", "M03-S7") and not args.window_only)
        record = dict(identity, complete=False, events=[])
        try:
            Journey(args.scenario, path.parent, record, fixture).run()
            record["complete"] = True
        finally:
            path.write_text(json.dumps(fixture.redact(record), ensure_ascii=False, indent=2), encoding="utf-8")
    return record


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["run", "readback"])
    parser.add_argument("scenario", choices=[f"S{i}" for i in range(1, 13)] + [f"M02-S{i}" for i in range(1, 11)]
                        + [f"M03-S{i}" for i in range(1, 9)]
                        + [f"M05-S{i}" for i in range(1, 13)])
    parser.add_argument("output", type=Path)
    parser.add_argument("--binary", type=Path, help="当前检出的 --automation 主窗口")
    parser.add_argument("--window-only", action="store_true", help="跳过新会话调用，仅验窗口和配置")
    parser.add_argument("--scratch", type=Path, help="用户目录外的临时目录，默认使用系统临时目录")
    args = parser.parse_args()
    if args.scenario in FAULTS:
        if args.binary or args.window_only:
            parser.error("S8–S10 只用 Panel 和 Go 故障检查，请移除窗口参数")
        scope = "faults"
    else:
        if not args.binary:
            parser.error("窗口场景需要 --binary 指向当前 --automation 构建")
        scope = "window-only" if args.window_only else "full"
        if args.scenario.startswith("M05-"):
            scope = "panel-reload" if args.scenario == "M05-S7" else "panel-list"
    output = args.output.resolve()
    if args.window_only:
        output /= "window-only"
    path = output / f"{args.scenario}.json"
    try:
        record = execute(args, path, scope)
        events = record["events"]
        sessions = [e["value"] for e in events if isinstance(e["input"], list) and e["input"][0] == "session"]
        summary = dict(steps=len(events), sha256=digest(path.read_bytes()),
                       screens=sum(isinstance(e["input"], list) and e["input"][0] == "screen" for e in events),
                       sessions=[dict(version=s["version"], servers=s["servers"], results=s["results"],
                                      errors=s["errors"]) for s in sessions])
        ok = True
        if args.scenario.startswith("M05-"):
            summary["platform"] = record["window"]["target"]
            if args.scenario == "M05-S7":
                summary["windowLifecycle"] = "Unknown"
            summary["stages"] = [e["value"] for e in events if e["input"] == "对端阶段"]
        if args.scenario in ("M03-S2", "M03-S3", "M03-S7"):
            summary["calls"] = [dict(client=e["input"][1], case=e["input"][2], **e["value"])
                                for e in events if isinstance(e["input"], list) and e["input"][0] == "call"]
            ok = bool(summary["calls"]) and not any(c.get("status") == "Unknown" for c in summary["calls"])
        if args.scenario.startswith("M02-"):
            calls = [e for e in events if e["input"][0] == "host"]
            summary["hosts"] = [dict(host=e["input"][1], expected=e["input"][2],
                                     version=e["value"].get("version", "Unknown"),
                                     result=e["value"].get("status", "verified")) for e in calls]
            ok = not any(h["result"] == "Unknown" for h in summary["hosts"])
    except (OSError, ValueError, IndexError, KeyError, TypeError, subprocess.SubprocessError) as err:
        summary = {"failed": str(err) if type(err) is ValueError else type(err).__name__}
        ok = False
    summary["scope"] = scope
    if args.window_only and not args.scenario.startswith("M05-"):
        summary["calls" if args.scenario.startswith(("M02-", "M03-")) else "claude"] = "Unknown"
    seen = dict(locator=str(path.relative_to(args.output.resolve())), observed=json.dumps(summary, ensure_ascii=False, sort_keys=True))
    print(json.dumps(dict(scenario=args.scenario, cases=[dict(input=args.scenario, seen=seen, ok=ok)]),
                     ensure_ascii=False))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
