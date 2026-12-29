"""M02 的原生旅程。用已构建的自动化窗口，按服务器 ID 和宿主操作。"""
import json
import subprocess
import time
import tomllib
from concurrent.futures import ThreadPoolExecutor

from ..desktop import Desktop
from ..fixture import BLUE, REF, draft, require, stamp, unique
from .host_sessions import probe

FILES = {"claude": ".claude.json", "codex": ".codex/config.toml",
         "pi": ".pi/agent/mcp.json", "antigravity": ".gemini/config/mcp_config.json"}
ALL = tuple(FILES)


def observe(f):
    rows = []
    if f.registry.exists():
        db = json.loads(f.registry.read_bytes())
        rows = [row["Server"] for row in db["Records"] or []]
    targets, files = {}, {}
    for host, path in FILES.items():
        file = f.home / path
        files[host] = stamp(file)
        if not file.exists():
            continue
        if host == "codex":
            doc = tomllib.loads(file.read_text()).get("mcp_servers", {})
        else:
            doc = json.loads(file.read_bytes(), object_pairs_hook=unique).get("mcpServers", {})
        if "demo" in doc:
            targets[host] = doc["demo"]
    return f.redact(dict(rows=rows, files=files, targets=targets, registry=stamp(f.registry)))


def sessions(t, active, hosts=ALL, reference="", failed=False):
    if t.record["scope"] == "window-only":
        return
    for host in hosts:
        expected = "failed" if failed else "active" if host in active else "absent"
        def run():
            try:
                return probe(t.fixture, host, expected, reference)
            except (OSError, subprocess.SubprocessError) as err:
                return dict(status="Unknown", reason=type(err).__name__)
        event = t.take(["host", host, expected, reference], run)
        if event.get("status") == "Unknown":
            continue
        sid, token = event["session"], event["challenge"]
        require(sid and token and sid not in t.sessions and token not in t.challenges, "会话或挑战重复")
        t.sessions.add(sid)
        t.challenges.add(token)
        active_now = expected == "active"
        if host == "claude":
            require(event["exit"] == 0 and event["uses"] == ["toolu_"+token] and event["results"] == 1
                    and set(event["offered"]) == {int(active_now)} and event["errors"] == int(not active_now)
                    and event["servers"] == (["connected"] if active_now else ["failed"] if failed else []),
                    "Claude Code 未完成工具发现与执行")
            listed = event["tools"]
        else:
            listed = event["listed"]
            if not active_now:
                marker = "does not exist" if host == "pi" else "MCP startup failed" if failed else "unknown MCP server"
                require(marker in event.get("denied", "") and not event.get("answer"), host+" 未明确拒绝调用")
        tool = "echo" if host == "codex" else "mcp__demo__echo"
        require(listed == ([tool] if active_now else []), host+" 工具清单不符")
        if active_now:
            require(event["answer"] == dict(challenge=token, argsMatch=True, referenceMatch=True),
                    host+" 挑战、参数或引用不符")
            if host == "pi":
                require(event["exposure"] == "codemode", "Pi 未按实际曝光方式调用")


def exercise(t):
    ui = Desktop(t)
    f = t.fixture
    def state():
        return t.take("personal", lambda: observe(f))

    def add(hosts, env="", name="demo", first=BLUE):
        data = draft(name=name, first=first, assigned="claude" in hosts)
        data["Environment"] = env
        ui.form(data)
        for host in hosts:
            if host != "claude":
                ui.press("mcp-assigned-"+host)
        ui.press("mcp-save")
        ui.screen("已添加", "编辑 "+name)
        return next(row["ID"] for row in state()["rows"] if row["Name"] == name)

    def check(hosts, enabled=True, residual=(), blocked=False):
        labels = ("编辑 demo", "已暂停" if not enabled else "本机命令")
        expected = {"mcp-assign-"+ident+"-"+host: host in hosts for host in ALL}
        seen = ui.screen("分配与配置", *labels, checked=expected)
        disk = state()
        row = next(r for r in disk["rows"] if r["ID"] == ident)
        require(row["Name"] == "demo" and row["Enabled"] == enabled and set(row["Assignments"]) == set(hosts)
                and row["Arguments"] == [BLUE, ""],
                "登记身份、开关、参数或分配不符")
        active = set(hosts if enabled else residual)
        require(set(disk["targets"]) == active, "个人入口范围不符")
        for host in ALL:
            require(seen["mcp-assign-"+ident+"-"+host]["checked"] == (host in hosts), "勾选与分配不符")
            if host in active:
                slot = disk["targets"][host]
                command = "external" if scenario == "S6" and host == "claude" else row["Command"]
                require(slot["args"] == [BLUE, ""] and slot["command"] == command, "宿主丢失参数边界")
        if not blocked:
            ui.press("mcp-edit-"+ident)
            detail = ui.screen("状态核对", "启用 demo")
            require(detail["mcp-enable-"+ident]["checked"] == enabled, "详情内启停开关状态不符")
            ui.press("mcp-dismiss")
        return disk

    def assign(host):
        ui.press("mcp-assign-"+ident+"-"+host)

    def pause(close_after=True):
        ui.toggle_enable(ident, close_after=close_after)

    def block_pi():
        stage = f.private / "projection/pi/stage.json" if f else None
        if f:
            stage.unlink()
            stage.mkdir()
        return stage

    def fix_pi(stage):
        if f:
            stage.rmdir()
        ui.press("mcp-retry-"+ident+"-pi")

    try:
        ui.start()
        scenario = t.scenario.split("-")[-1]
        if scenario == "S1":
            ident = add(["claude"])
            old = check(["claude"])
            if f:
                record = json.loads(f.registry.read_bytes())["Records"][0]
                record["Ownership"] = record.pop("Personal")["claude"]["Ownership"]
                record["Unverified"] = False
                f.registry.write_text(json.dumps(dict(Records=[record])))
            ui.reopen()
            for i, host in enumerate(ALL[1:], 2):
                assign(host)
                check(ALL[:i])
            ui.reopen()
            require(check(ALL)["files"]["claude"] == old["files"]["claude"], "重写了旧入口")
            sessions(t, ALL)
        elif scenario == "S2":
            ident = add(ALL)
            check(ALL)
            for host in ALL:
                old = state()
                assign(host)
                ui.reopen()
                rest = set(ALL) - {host}
                after = check(rest)
                require(all(after["files"][h] == old["files"][h] for h in rest), "撤回波及其他宿主")
                sessions(t, rest)
                assign(host)
                check(ALL)
            for host in ALL:
                assign(host)
            check([])
        elif scenario == "S3":
            old = state()
            ident = add([])
            require(check([])["files"] == old["files"], "仅入库改动个人文件")
            for host in ALL[:3]:
                assign(host)
            pause()
            ui.reopen()
            check(ALL[:3], False)
            sessions(t, [], ALL[:3])
            before = state()
            assign("pi")
            assign("antigravity")
            chosen = ["claude", "codex", "antigravity"]
            require(check(chosen, False)["files"] == before["files"], "暂停中修改了个人配置")
            pause()
            check(chosen)
            sessions(t, chosen)
        elif scenario == "S4":
            ident = add(ALL)
            other = add([], name="second")
            before = state()
            ui.press("mcp-edit-"+ident)
            ui.fill(name="unsaved")
            ui.press("mcp-remove")
            ui.screen("移除范围", "确认移除？")
            ui.press("mcp-back")
            fields = ui.screen("返回草稿", "保存")
            require(fields["mcp-name"]["value"] == "unsaved" and before == state(), "取消丢失草稿或改盘")
            ui.press("mcp-remove")
            ui.press("mcp-confirm")
            ui.reopen()
            ui.expect_count("移除完成", 1, "编辑 second")
            after = state()
            require([r["ID"] for r in after["rows"]] == [other] and not after["targets"], "移除影响不符")
            sessions(t, [])
            ident = add(["pi"])
            ui.press("mcp-edit-"+ident)
            ui.press("mcp-remove")
            other_window = Desktop(t)
            other_window.number = 100
            try:
                other_window.start()
                other_window.toggle_enable(ident)
                other_window.screen("另一窗口暂停", "已暂停")
            finally:
                other_window.close()
            paused = state()
            ui.press("mcp-confirm")
            ui.screen("拒绝旧确认", "关联的服务器登记或操作已改变。请点「取消」退出编辑，再点「重新核对」，打开最新登记后重新确认。")
            require(state() == paused, "旧确认改变了暂停后的登记")
            ui.press("mcp-dismiss")
            ui.press("mcp-reload")
            ui.press("mcp-edit-"+ident)
            ui.press("mcp-remove")
            ui.screen("暂停中移除", "确认移除？")
            ui.press("mcp-confirm")
            require(state()["files"] == paused["files"] and state()["rows"] == after["rows"], "暂停中移除越界")
        elif scenario == "S7":
            ident = add(ALL[:3])
            for removing in [False, True]:
                stage = block_pi()
                if removing:
                    ui.press("mcp-edit-"+ident)
                    ui.press("mcp-remove")
                    ui.press("mcp-confirm")
                else:
                    pause(close_after=False)
                ui.reopen()
                controls = ui.screen("仍可调用", "Pi · demo 入口仍在，仍可能调用", "重试 · Pi")
                require("mcp-cancel" not in controls and "mcp-restore" not in controls, "部分完成仍允许取消或恢复")
                require(set(state()["targets"]) == {"pi"} and state()["rows"][0]["ID"] == ident, "残留状态不符")
                sessions(t, ["pi"], ALL[:3])
                before = state()
                fix_pi(stage)
                controls = ui.screen("继续完成")
                require("mcp-create" in controls and "mcp-reload" in controls, "完成后未恢复顶栏操作")
                after = state()
                require(not after["targets"] and all(before["files"][h] == after["files"][h] for h in ALL[:2]),
                        "重试重写成功项或留下入口")
                if not removing:
                    check(ALL[:3], False)
                    pause()
                else:
                    require(not after["rows"], "移除后仍有登记")
            ident = add(["pi"])
            pause()
            paused = check(["pi"], False)
            stage = block_pi()
            pause(close_after=False)
            ui.screen("单项恢复未写", "取消操作", "重试 · Pi")
            ui.press("mcp-cancel")
            if f:
                stage.rmdir()
            require(check(["pi"], False)["files"] == paused["files"], "取消后未保持暂停")
        elif scenario == "S5":
            ident = add([], name="a-b")
            if f:
                pi = f.home / FILES["pi"]
                pi.write_text('{"mcpServers":{"a_b":{"command":"other"}}}')
            before = state()
            assign("pi")
            ui.screen("等价名称", "重试 · Pi", "取消操作", "Pi 将连字符和下划线视作相同。请同时核对等价名称。")
            ui.press("mcp-cancel")
            require(before["files"] == state()["files"] and not state()["rows"][0]["Assignments"], "接管了等价名称")
            if f:
                item = f.expand(dict(command="@/echo", args=[BLUE, ""], type="stdio", env={}))
                doc = json.loads(f.host.read_bytes())
                doc["mcpServers"]["a-b"] = item
                f.replace(doc)
            before = state()
            assign("claude")
            ui.screen("同值占位", "重试 · Claude Code", "取消操作")
            ui.press("mcp-cancel")
            require(before["files"] == state()["files"] and not state()["rows"][0]["Assignments"], "认领了同值入口")
            if f:
                codex = f.home / FILES["codex"]
                original = codex.read_bytes()
                codex.write_text("[broken")
            assign("codex")
            ui.screen("损坏配置", "重试 · Codex", "个人配置有重复键、语法错误或无法保全的入口格式。核对个人配置，修复后重新载入。")
            require(t.take("damaged", lambda: codex.read_text() == "[broken"), "损坏文件被改写")
            if f:
                codex.write_bytes(original)
            ui.press("mcp-retry-"+ident+"-codex")
            controls = ui.screen("修复后重试", "编辑 a-b")
            require(controls["mcp-assign-"+ident+"-codex"]["checked"], "修复后未分配 Codex")
            require(set(state()["rows"][0]["Assignments"]) == {"codex"}, "重试了非目标宿主")
        elif scenario == "S6":
            ident = add(["claude"])
            if f:
                f.change("drift")
            drift = state()
            ui.press("mcp-reload")
            ui.screen("外部变更", "入口已变更", "Claude Code · demo")
            require(state() == drift, "重新核对发生写入")
            assign("pi")
            check(["claude", "pi"], blocked=True)
            require(state()["files"]["claude"] == drift["files"]["claude"], "Pi 分配覆盖外改")
            if f:
                f.change("repair")
            fixed = state()
            ui.press("mcp-reload")
            controls = ui.screen("恢复原件", "编辑 demo")
            require(controls["mcp-assign-"+ident+"-claude"]["checked"], "恢复原件后分配异常")
            require(state() == fixed, "修复后重新核对发生写入")
        elif scenario == "S8":
            ident = add(["claude"])
            if f:
                pi = f.home / FILES["pi"]
                pi.write_text(json.dumps({"mcpServers": {}, "neighbor": "x" * 250000}))
            for replaced in (False, True):
                if f:
                    inode = f.registry.stat().st_ino
                    def interrupt():
                        deadline = time.monotonic() + 5
                        while f.registry.stat().st_ino == inode:
                            require(time.monotonic() < deadline, "未观察到待办写入")
                        f.registry.parent.chmod(0o500)
                    with ThreadPoolExecutor(1) as executor:
                        stop = executor.submit(interrupt)
                        try:
                            assign("pi")
                            stop.result()
                            ui.screen("登记中断", "完成登记 · Pi")
                        finally:
                            f.registry.parent.chmod(0o700)
                    if replaced:
                        copy = pi.with_suffix(".copy")
                        copy.write_bytes(pi.read_bytes())
                        copy.replace(pi)
                else:
                    ui.screen("登记中断", "完成登记 · Pi")
                ui.reopen()
                action = "keepHost" if replaced else "completeRegistration"
                seen = ui.screen("回执核对", "保留现场并结束 · Pi" if replaced else "完成登记 · Pi")
                require({k for k in seen if k.startswith(("mcp-keepHost-", "mcp-completeRegistration-", "mcp-retry-",
                                                         "mcp-restore", "mcp-cancel"))} == {"mcp-"+action+"-"+ident+"-pi"},
                        "显示未获授权的操作")
                before = state()
                ui.press("mcp-"+action+"-"+ident+"-pi")
                if replaced:
                    ui.screen("处理完成", "需要处理")
                else:
                    controls = ui.screen("处理完成", "编辑 demo")
                    require(controls["mcp-assign-"+ident+"-pi"]["checked"], "补记后未分配 Pi")
                require(state()["files"] == before["files"], "补记或保留现场重写了入口")
                if not replaced:
                    check(["claude", "pi"])
                    assign("pi")
                    check(["claude"])
            assign("pi")
            ui.screen("争议未清", "个人入口的归属未核实。请先在对应宿主中处理争议名称，再向空位分配。")
            require(state()["files"] == before["files"], "接管争议入口")
            if f:
                pi.write_text('{"mcpServers":{}}')
            assign("pi")
            check(["claude", "pi"])
            if f:
                receipt = f.private / "projection/codex/receipt.json"
                receipt.mkdir(parents=True)
            assign("codex")
            ui.reopen()
            controls = ui.screen("未写回执", "保留现场并结束 · Codex")
            require(not any(k.startswith(("mcp-retry-", "mcp-completeRegistration-", "mcp-restore", "mcp-cancel"))
                            for k in controls), "缺证时出现补记、恢复或重试")
            keep = state()
            ui.press("mcp-keepHost-"+ident+"-codex")
            require(state()["files"] == keep["files"], "缺证结束改写配置")
        elif scenario == "S9":
            ident = add(ALL[:3])
            if f:
                pi = f.home / FILES["pi"]
                original = pi.read_bytes()
                doc = json.loads(original)
                doc["mcpServers"]["taken"] = doc["mcpServers"]["demo"]
                pi.write_text(json.dumps(doc))
            ui.press("mcp-edit-"+ident)
            ui.fill(name="taken")
            ui.press("mcp-save")
            seen = ui.screen("部分改名", "改名未完成 · demo → taken", "重试 · Pi")
            before = state()
            require("mcp-restore" not in seen and set(before["targets"]) == {"pi"}, "冲突丢失旧名或允许恢复")
            if f:
                pi.write_bytes(original)
            fix_before = state()
            ui.press("mcp-retry-"+ident+"-pi")
            ui.screen("完成改名", "编辑 taken")
            after = state()
            require(after["rows"][0]["Name"] == "taken" and not after["targets"]
                    and all(fix_before["files"][h] == after["files"][h] for h in ALL[:2]), "改名重试不符")
            other = add([], name="second")
            ui.press("mcp-edit-"+other)
            ui.fill(name="independent")
            ui.press("mcp-save")
            ui.press("mcp-restore")
            ui.screen("恢复范围", "将恢复 demo → taken 上次写入前的关联登记和以下个人配置原件（Claude Code、Codex、Pi）。其他服务器的登记不变。")
            ui.press("mcp-confirm")
            restored = check(ALL[:3])
            require(any(row["ID"] == other and row["Name"] == "independent" for row in restored["rows"]),
                    "恢复覆盖无关编辑")
            pause()
            if f:
                copy = pi.with_suffix(".new")
                copy.write_bytes(pi.read_bytes())
                copy.replace(pi)
            drift = state()
            ui.press("mcp-restore")
            ui.press("mcp-confirm")
            ui.screen("拒绝恢复", "个人配置已变化，无法按原状态写入。重新载入并核对最新配置。")
            require(state() == drift, "恢复覆盖漂移")
        elif scenario == "S10":
            ui.form(draft())
            for host, message in [("codex", "Codex 只转发同名变量。请改用同名引用，或先撤回 Codex 的分配。"),
                                  ("antigravity", "Antigravity 的环境变量展开尚未核实。请移除环境变量，或先撤回该宿主的分配。")]:
                ui.press("mcp-assigned-"+host)
                ui.press("mcp-save")
                fields = ui.screen("保留草稿", message)
                require(fields["mcp-env"]["value"] == REF and not state()["rows"], "不支持的引用被写入或丢失")
                ui.press("mcp-assigned-"+host)
            ui.press("mcp-assigned-pi")
            ui.press("mcp-save")
            ui.screen("异名引用", "编辑 demo")
            ident = state()["rows"][0]["ID"]
            targets = check(["claude", "pi"])["targets"]
            require(all(slot["env"] == {"MODE": "${TEST_MODE}"} for slot in targets.values()), "异名引用丢失")
            sessions(t, targets, targets, "MODE")
            ui.press("mcp-edit-"+ident)
            ui.fill(env="TEST_MODE=${TEST_MODE}")
            ui.press("mcp-save")
            assign("codex")
            require(check(ALL[:3])["targets"]["codex"]["env_vars"] == ["TEST_MODE"], "Codex 未按名称转发")
            sessions(t, ALL[:3], ALL[:3], "TEST_MODE")
            ui.press("mcp-edit-"+ident)
            ui.fill(env="", command=draft(first="failed")["CommandLine"])
            ui.press("mcp-save")
            assign("antigravity")
            controls = ui.screen("无法启动", "编辑 demo")
            require(all(controls["mcp-assign-"+ident+"-"+h]["checked"] for h in ALL), "四宿主未全部分配")
            sessions(t, [], failed=True)
        else:
            raise ValueError("未识别的 M02 场景")
    finally:
        ui.close()
