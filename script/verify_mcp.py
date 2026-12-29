"""python3 -BS script/verify_mcp.py run|readback S编号 外部证据目录 [--binary 自动化主窗口] [--window-only]。
M02-S1 至 M02-S10 走四宿主实窗，M03-S1 至 M03-S8 验收单台定义与双路径会话，独立于原 Claude 场景。缺少调用证据时返回 Unknown 和非零退出码。
M04-S1 至 M04-S10 在 macOS 用合成查询验证来源和逐组反馈。原 S8–S10 只用当前源码。窗口场景的运行与回查都需要同一份 --automation 构建。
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
        if s.startswith(("M02-", "M03-", "M04-")):
            if s.startswith("M04-"):
                exercise = discovery
            elif s.startswith("M03-"):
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


def discovery(t):
    """M04 只在隔离目录回放合成 Codex 列举。实窗和离线回查使用同一组断言。"""
    from mcp.desktop import Desktop
    from mcp.fixture import stamp

    f, ui = t.fixture, Desktop(t)
    case = t.scenario.split("-")[1]
    names = ["local-echo"]
    if case in ("S5", "S6", "S8", "S10"):
        names.append("second-echo")
    if f:
        require(sys.platform == "darwin", "本平台隔离查询为 Unknown")
        folder = f.home / "personal"
        folder.mkdir()
        f.env.update(PATH=str(folder), CODEX_HOME=str(folder), PI_CODING_AGENT_DIR=str(folder))
        subprocess.run(["go", "build", "-o", folder / "codex", "./internal/mcp/panel/testdata/codex.go"],
                       cwd=ROOT, env=f.build_env, check=True, capture_output=True)
        command = str(f.home / "echo")
        hosts = [f.host, folder / "config.toml", folder / "mcp.json", f.home / ".gemini/config/mcp_config.json"]
        table, items = "", []
        for name in names:
            table += (f'[mcp_servers.{name}]\ncommand = {json.dumps(command)}\n'
                      'args = ["--mode", ""]\nenv_vars = ["SAMPLE_REF"]\n')
            items.append(dict(name=name, enabled=True, disabled_reason=None,
                              transport=dict(type="stdio", command=command, args=["--mode", ""], env_vars=["SAMPLE_REF"])))
        listing = folder / "list.json"
        listing.write_text(json.dumps(items))
        hosts[1].write_text(table)
        entries = {}
        if case == "S1":
            hosts[2].write_text('{"mcpServers":{"personal-pi":{"command":"sample"}}}')
            (f.work / ".pi").mkdir()
            (f.work / ".pi/mcp.json").write_text('{"mcpServers":{"project-pi":{"command":"sample"}}}')
        elif case == "S4":
            entries = {"route": {"command": "mcp-proxy"}, "plugin": {"command": "${CLAUDE_PLUGIN_ROOT}/demo"},
                       "Magpie": {"command": "ordinary"}}
        elif case == "S5":
            entries = {"same-key": {"command": "demo"}, "same_key": {"command": "demo"},
                       "conflict": {"command": "demo", "args": ["a"]}}
            hosts[2].write_text('{"mcpServers":{"conflict":{"command":"demo","args":["b"]}}}')
        elif case == "S7":
            entries = {"color": {"command": "demo", "env": {"COLOR": "hidden-value"}},
                       "token": {"command": "demo", "args": ["--token=hidden-value"]},
                       "address": {"type": "http", "url": "https://example.invalid/?q=hidden-value"},
                       "header": {"type": "http", "url": "https://example.invalid", "headers": {"X": "hidden-value"}},
                       "template": {"command": "demo", "args": ["${unknown}"]},
                       "disabled": {"command": "demo", "disabled": True}}
        elif case == "S9":
            hosts[1].write_text(table + '\n[mcp_servers.neighbor]\ncommand = "demo"\nenabled = false\n')
        f.replace(dict(mcpServers=entries, projects={"work": {"mcpServers": {"project-claude": {"command": "sample"}}}}))
        if case == "S6":
            f.host.write_text("{")

    def observe():
        db = json.loads(f.registry.read_bytes()) if f.registry.exists() else {}
        ids = {}
        records = db.get("Records") or []
        for record in records:
            server = record["Server"]
            require(not record.get("Personal") and server["Assignments"] == {} and server["ID"]
                    and server["Command"] == command and server["Arguments"] == ["--mode", ""]
                    and server["Environment"] == {"SAMPLE_REF": "${SAMPLE_REF}"}, "定义边界、分配或归属异常")
            ids[server["Name"]] = server["ID"]
        require(len(ids) == len(records) and not f.starts.exists(), "登记重复或服务器已启动")
        return dict(files=[stamp(p) for p in hosts], registry=stamp(f.registry), ids=ids,
                    pending=bool(db.get("Pending")), receipt=bool(db.get("LastWrite")), started=False)

    def state():
        value = t.take("个人原件与登记", observe)
        require(not value["started"], "服务器已启动")
        return value

    def scan(window, title):
        window.press("mcp-sources")
        controls = window.screen(title, "重新扫描", "核对所选")
        choices = {key.removeprefix("mcp-source-") for key in controls if key.startswith("mcp-source-")}
        require(choices == set(names), "可选组范围错误")
        labels = t.record["events"][t.index-1]["value"]["labels"]
        require(not any("project-" in label or "hidden-value" in label for label in labels), "项目项或敏感值进入来源")
        if case == "S1":
            require("Pi · 已读取" in labels and "Codex · 已读取" in labels, "未读取个人覆盖目录")
        if case == "S6":
            require(any(label.startswith("Claude Code · 读取失败") for label in labels)
                    and "Pi · 未配置" in labels, "坏文件与空端未区分")

    def review(window):
        for name in reversed(names):
            window.press("mcp-source-"+name)
        window.press("mcp-review")
        window.screen("确认", "仅复制定义", "不接管原入口，不改分配，不启动服务器。")

    before = state()
    try:
        ui.start()
        scan(ui, "来源")
        if case in ("S1", "S4"):
            ui.press("mcp-source-local-echo")
            ui.press("mcp-scan")
            controls = ui.screen("重扫", "重新扫描")
            require(not controls["mcp-source-local-echo"]["checked"], "重扫未清选择")
            ui.press("mcp-library")
            ui.screen("返回", "添加服务器")
            require(state() == before, "扫描改变原件或登记")
            return
        if case == "S10":
            for title, evidence in (("空列举", []), ("重键", [0, 0]), ("少空参数", [0])):
                if f:
                    changed = [dict(items[i]) for i in evidence]
                    if title == "少空参数":
                        changed[0]["transport"] = dict(items[0]["transport"], args=["--mode"])
                    listing.write_text(json.dumps(changed))
                ui.press("mcp-scan")
                controls = ui.screen(title, "重新扫描")
                require(not any(k.startswith("mcp-source-") for k in controls), "失证时仍可选")
            if f:
                listing.write_text(json.dumps(items))
            ui.press("mcp-scan")
        if case == "S5":
            ui.fill(filter="echo")
            ui.screen("筛选", "选择 local-echo")
        review(ui)
        if case == "S2":
            ui.press("mcp-copy-cancel")
            ui.screen("取消", "核对所选")
            require(state() == before, "取消发生写入")
            ui.press("mcp-review")
        if case == "S3":
            if f:
                import fcntl
                f.registry.parent.mkdir(parents=True, exist_ok=True)
                lock = Path(str(f.registry)+".lock").open("a")
                fcntl.flock(lock, fcntl.LOCK_EX)
            try:
                ui.press("mcp-copy")
                ui.screen("争锁", "local-echo · 未复制 · 另一个 KitMesh 窗口正在写入资源库，本组未登记。请等待对方完成后重新扫描，再选择。")
                require(state() == before, "争锁后写入登记")
            finally:
                if f:
                    lock.close()
            ui.press("mcp-scan")
            review(ui)
            other = Desktop(t)
            other.number = 100
            try:
                other.start()
                scan(other, "另一窗口")
                review(other)
                other.press("mcp-copy")
                other.screen("提交完成", "重新扫描")
                created = state()
                other.screen("首笔登记", "local-echo · 已新增 · "+created["ids"]["local-echo"])
            finally:
                other.close()
        if f and case == "S6":
            hosts[1].write_text(table.replace("second-echo", "changed"))
        if f and case == "S10":
            listing.write_text(json.dumps(items[1:]))
        if f and case == "S8":
            f.registry.parent.mkdir(parents=True, exist_ok=True)
            Path(str(f.registry)+".lock").touch()
            f.registry.parent.chmod(0o500)
        original = state()
        try:
            ui.press("mcp-copy")
            feedback = ui.screen("提交", "重新扫描")["mcp-copy-results"]["label"]
        finally:
            if f and case == "S8":
                f.registry.parent.chmod(0o700)
        after = state()
        expected = {"S6": names[:1], "S8": [], "S10": names[1:]}.get(case, names)
        require(after["files"] == original["files"] and set(after["ids"]) == set(expected)
                and not after["pending"] and not after["receipt"], "导入范围或回执错误")
        if case == "S3":
            require(after == created, "重复提交改写登记")
        for name in expected:
            status = "已在库中" if case == "S3" else "已新增"
            require(name+" · "+status+" · "+after["ids"][name] in feedback, "逐组状态或 ID 不符")
        if case in ("S6", "S8", "S10"):
            rejected = "second-echo" if case == "S6" else "local-echo"
            require(rejected+" · 未复制" in feedback, "缺少失证或写入失败反馈")
        if case == "S8":
            require("second-echo · 未执行" in feedback and after == before, "登记失败后继续执行")
        ui.reopen()
        require(state() == after, "重开后登记或宿主改变")
        if case == "S9":
            ident = after["ids"]["local-echo"]
            ui.press("mcp-assign-"+ident+"-codex")
            ui.screen("占位", "取消操作", "Codex · local-echo · 尚未写入")
            pending = state()
            require(pending["pending"] and pending["files"] == before["files"], "原键被覆盖或未保留待办")
            ui.press("mcp-cancel")
            ui.screen("撤销待办", "编辑 local-echo")
            cleared = state()
            require(not cleared["pending"] and cleared["ids"] == after["ids"], "待办未取消")
            for key in ("mcp-edit-"+ident, "mcp-remove", "mcp-confirm"):
                ui.press(key)
            ui.screen("移除", "0 台")
            final = state()
            require(not final["ids"] and final["files"] == before["files"], "移除改变原件或保留登记")
        elif case != "S8":
            if f and case == "S6":
                f.replace({"mcpServers": {}})
                hosts[1].write_text(table)
            repaired = state()
            ui.press("mcp-sources")
            controls = ui.screen("重开重扫", "重新扫描")
            require(all("mcp-source-"+name not in controls for name in expected), "已登记组仍可选")
            if case == "S6":
                require(not controls["mcp-source-second-echo"]["checked"], "修复后未清选择")
            require(state() == repaired, "重扫发生写入")
    finally:
        ui.close()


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
                        + [f"M03-S{i}" for i in range(1, 9)] + [f"M04-S{i}" for i in range(1, 11)])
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
        if args.scenario.startswith("M04-"):
            scope = "synthetic-window"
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
        if args.scenario.startswith("M04-"):
            summary["codex"] = "合成查询"
            summary["registrations"] = [e["value"]["ids"] for e in events if e["input"] == "个人原件与登记"]
            if args.scenario == "M04-S4":
                summary["manager_and_plugin"] = "Unknown"
                ok = False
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
    if args.window_only and not args.scenario.startswith("M04-"):
        summary["calls" if args.scenario.startswith(("M02-", "M03-")) else "claude"] = "Unknown"
    seen = dict(locator=str(path.relative_to(args.output.resolve())), observed=json.dumps(summary, ensure_ascii=False, sort_keys=True))
    print(json.dumps(dict(scenario=args.scenario, cases=[dict(input=args.scenario, seen=seen, ok=ok)]),
                     ensure_ascii=False))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
