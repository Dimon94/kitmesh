"""M03 只通过原生编辑窗修改定义。中断由已有 Panel 验收入口卡在替换完成后。"""
from contextlib import nullcontext
import json
import subprocess

from ..desktop import Desktop, fingerprint
from ..fixture import BLUE, digest, draft, require, stdio
from ..multihost import observe
from .calls import call, cases, check, definition, local_endpoint


def exercise(t):
    ui = t.ui = Desktop(t)
    scene = t.scenario.split("-")[-1]
    try:
        ui.start()
        if scene in ("S2", "S3", "S7"):
            remote(t, scene)
            return
        original = t.disk()
        if scene in ("S6", "S8"):
            multiple(t, scene)
        else:
            t.add()
            saved = t.state()
            if scene == "S1":
                rename(t)
            elif scene == "S4":
                invalid(t, saved)
            else:
                conflicts(t, saved)
        after = t.disk()
        require(original["samples"] == after["samples"] and original["neighbors"] == after["neighbors"]
                and after["starts"] == 0, "编辑启动了命令或改变了项目、插件或邻项")
    finally:
        ui.close()


def rename(t):
    ui = t.ui
    ui.press("mcp-edit-"+t.identity)
    ui.screen("打开表单", "保存")
    ui.press("mcp-show-json")
    doc = dict(stdio(), name="demo")
    shown = ui.screen("单台配置", "单台服务器配置")
    require(shown["mcp-json"]["definition"] == fingerprint(doc), "表单转 JSON 改变了参数或引用")
    doc.update(name="green", notes="只读\n文档", timeout=15000)
    doc["args"].append(r"C:\Program Files\echo.exe")
    doc["env"]["PAIR"] = "a=b"
    ui.fill(json=json.dumps(doc, ensure_ascii=False))
    ui.press("mcp-show-form")
    shown = ui.screen("转回表单", "保存")
    require(shown["mcp-name"]["value"] == "green" and shown["mcp-timeout"]["value"] == "15000"
            and shown["mcp-notes"]["value"] == doc["notes"], "回填丢失名称、超时或备注")
    ui.press("mcp-save", expect_list=True)
    ui.reopen()
    ui.screen("重开改名", "编辑 green")
    row, = t.panel("read")["Entries"]
    server = row["Server"]
    require(server["ID"] == t.identity and server["Assignments"] == {"claude": {}} and server["Enabled"]
            and server["Name"] == doc.pop("name") and server["Notes"] == doc.pop("notes")
            and server["TimeoutMS"] == 15000 and server["Arguments"] == doc["args"]
            and server["Environment"] == doc["env"] and t.disk()["targets"] == {"green": doc},
            "改名丢失定义或遗留旧入口")


def rejected(ui, title, field, value):
    ui.press("mcp-save")
    controls = ui.screen(title, "保存", invalid_key="mcp-"+field)
    item = controls["mcp-"+field]
    require(item["focused"] and item["invalid"] and controls["mcp-error"]["label"]
            and item["digest"] == digest(value.encode()), "未定位错误、保留原文或展示修正动作")


def invalid(t, saved):
    ui = t.ui
    ui.press("mcp-edit-"+t.identity)
    for key, bad, fixed in [("command", 'echo "', "echo"), ("env", "K=${123}", ""),
                            ("env", "K=x\nK=y", ""), ("timeout", "999", "1000")]:
        ui.fill(**{key: bad})
        rejected(ui, "表单错误-"+key, key, bad)
        ui.fill(**{key: fixed})
    ui.press("mcp-http")
    ui.fill(url="http://")
    rejected(ui, "缺主机", "url", "http://")
    ui.fill(url="http://127.0.0.1/mcp")
    for value in ("X: a\nx: b", "X: a\nb", "Authorization: Bearer ${BAD"):
        ui.fill(headers=value)
        rejected(ui, "请求头错误", "headers", value)
    ui.fill(headers="X: a:b")
    ui.press("mcp-show-json")
    ui.screen("表单修正", "单台服务器配置")
    ui.press("mcp-show-form")
    ui.press("mcp-dismiss")
    require(t.disk() == saved, "取消表单仍有写入")
    ui.press("mcp-edit-"+t.identity)
    ui.press("mcp-show-json")
    local = dict(name="demo", command="echo")
    remote = dict(name="demo", type="http", url="http://127.0.0.1/mcp")
    for bad in ['{"name":', '{"name":"demo","name":"other","command":"echo"}',
                dict(local, env={"A": "${A"}), dict(local, assignments={}), dict(remote, url="https://"),
                dict(local, url=remote["url"]), dict(remote, headers={"X": "a", "x": "b"}),
                dict(remote, headers={"X": "a\nb"}), dict(local, timeout=999)]:
        raw = bad if isinstance(bad, str) else json.dumps(bad)
        ui.fill(json=raw)
        rejected(ui, "JSON 错误", "json", raw)
    ui.fill(json=json.dumps(local))
    ui.press("mcp-show-form")
    ui.screen("JSON 修正", "命令")
    ui.press("mcp-show-json")
    ui.press("mcp-dismiss")
    ui.reopen()
    require(t.disk() == saved and not t.panel("read")["Actions"], "取消 JSON 后定义或待办改变")


def conflicts(t, saved):
    from ..journeys import conflict
    ui = t.ui
    ui.form(draft())
    ui.press("mcp-save")
    duplicate = ui.screen("重名", "资源库中已有同名服务器。请换一个名称。", invalid_key="mcp-name")
    require(duplicate["mcp-name"]["focused"] and t.disk() == saved, "重名未回到名称或已写盘")
    ui.press("mcp-dismiss")
    ui.press("mcp-edit-"+t.identity)
    ui.fill(name="green")
    drift = t.change("drift")
    ui.press("mcp-save")
    ui.screen("入口漂移", "重试 · Claude Code", wait_list=True)
    require(t.panel("read")["Actions"] == ["retry"] and t.disk()["host"] == drift["host"], "漂移仍写入或允许取消")
    t.change("repair")
    ui.press("mcp-reload")
    ui.press("mcp-cancel")
    conflict(t, t.state())
    for changed, action in [(False, "completeRegistration"), (True, "keepHost")]:
        t.panel("edit", ID=t.identity, Draft=draft("taken", first="green" if not changed else BLUE), Interrupt=True)
        before = t.change("same") if changed else t.disk()
        ui.reopen()
        items = ui.screen("中断后核对", "保留现场并结束 · Claude Code" if changed else "完成登记 · Claude Code")
        key = "mcp-"+action+"-"+t.identity+"-claude"
        require({k for k in items if k.startswith(("mcp-cancel", "mcp-restore", "mcp-retry-",
                                                  "mcp-keepHost-", "mcp-completeRegistration-"))} == {key}
                and t.panel("read")["Actions"] == [action], "待办允许了未经回执授权的动作")
        ui.press(key)
        ui.screen("处理结果", "编辑 taken")
        read = t.panel("read")
        row = next(r for r in read["Entries"] if r["Server"]["ID"] == t.identity)
        require(not read["Actions"] and row["Unverified"] == changed and row["Server"]["Arguments"] == ["green", ""]
                and before["host"] == t.disk()["host"], "补登记或保留现场重写了入口")


def multiple(t, scene):
    ui = t.ui
    def state():
        return t.take("personal", lambda: observe(t.fixture))

    data = draft()
    data["Environment"] = ""
    ui.form(data)
    ui.press("mcp-assigned-codex")
    extra = {"nested": [900719925474099312345]}
    if scene == "S6":
        ui.press("mcp-show-json")
        ui.fill(json=json.dumps(dict(name="demo", command="demo", args=[BLUE, ""], extra=extra)))
    ui.press("mcp-save")
    controls = ui.screen("两端已分配", "编辑 demo", wait_list=True)
    initial = state()
    require(set(initial["targets"]) == {"claude", "codex"}, "未写入两端个人入口")
    ident = initial["rows"][0]["ID"]
    require(controls["mcp-assign-"+ident+"-claude"]["checked"] and controls["mcp-assign-"+ident+"-codex"]["checked"],
            "两端分配状态未同步")
    ui.press("mcp-edit-"+ident)
    if scene == "S6":
        ui.fill(notes="只改备注")
        ui.press("mcp-save", expect_list=True)
        ui.reopen()
        changed = state()
        row, = changed["rows"]
        require(changed["files"] == initial["files"] and row["Notes"] == "只改备注"
                and row["Extra"] == {"extra": extra}, "备注触发写入或扩展丢失精度")
        ui.toggle_enable(ident)
        paused = state()
        require(not paused["targets"], "暂停后仍有个人入口")
        ui.press("mcp-edit-"+ident)
        ui.fill(command='paused "blue sky" ""')
        ui.press("mcp-save", expect_list=True)
        ui.reopen()
        updated = state()
        row, = updated["rows"]
        require(paused["files"] == updated["files"] and not row["Enabled"] and row["Command"] == "paused"
                and set(row["Assignments"]) == {"claude", "codex"}, "暂停编辑写入或丢失分配")
        ui.press("mcp-edit-"+ident)
        ui.press("mcp-show-json")
        raw = '{"name":"demo","command":"stale"}'
        ui.fill(json=raw)
        other = Desktop(t)
        other.number = 100
        try:
            other.start()
            other.press("mcp-assign-"+ident+"-codex")
            other.screen("另窗撤回", "编辑 demo", checked={"mcp-assign-"+ident+"-codex": False})
        finally:
            other.close()
        current = state()
        ui.press("mcp-save")
        controls = ui.screen("旧 JSON 被拒", "关联的服务器登记或操作已改变。请点「取消」退出编辑，再点「重新核对」，打开最新登记后重新确认。")
        require(controls["mcp-json"]["digest"] == digest(raw.encode()) and state() == current
                and set(current["rows"][0]["Assignments"]) == {"claude"} and not t.panel("read")["Actions"],
                "旧稿被覆盖或已复活分配")
        return
    ui.press("mcp-http")
    ui.fill(url="http://127.0.0.1/mcp")
    ui.press("mcp-save")
    ui.screen("不兼容", "Codex 暂不支持此连接类型。请使用 stdio，或先撤回该宿主的分配。")
    require(state() == initial, "不兼容变更改写了原件")
    ui.press("mcp-stdio")
    ui.fill(command='demo "corrected arg" ""')
    ui.press("mcp-save", expect_list=True)
    ui.reopen()
    updated = state()
    require(updated["rows"][0]["ID"] == ident and set(updated["targets"]) == {"claude", "codex"}
            and all(target["args"] == ["corrected arg", ""] for target in updated["targets"].values()),
            "修正后两端不一致")
    for host in ("claude", "codex"):
        ui.press("mcp-assign-"+ident+"-"+host)
    before = state()
    ui.press("mcp-edit-"+ident)
    ui.press("mcp-http")
    ui.fill(url="http://127.0.0.1/mcp")
    ui.press("mcp-save", expect_list=True)
    ui.reopen()
    controls = ui.screen("远程仅入库", "远程地址 · HTTP",
                         checked={"mcp-assign-"+ident+"-"+h: False for h in ("claude", "codex", "pi", "antigravity")})
    require(not any(controls["mcp-assign-"+ident+"-"+h]["checked"] for h in ("claude", "codex", "pi", "antigravity")),
            "远程仅入库不应选中任何宿主")
    after = state()
    row, = after["rows"]
    require(row["ID"] == ident and not row["Assignments"] and row["Type"] == "http"
            and not {"Command", "Arguments", "Environment"}.intersection(row)
            and after["files"] == before["files"], "未分配切换保留旧分支或改写宿主")


def remote(t, scene):
    ui, f = t.ui, t.fixture
    ident = None
    for client in ("go", "claude"):
        for case, sample in cases(scene):
            with local_endpoint(sample, f.work) if f else nullcontext() as endpoint:
                doc = definition(endpoint, case) if f else {}
                if scene == "S3":
                    ui.press("mcp-create" if not ident else "mcp-edit-"+ident)
                    ui.press("mcp-http")
                    ui.fill(name="echo", url="http://127.0.0.1/old", headers="Authorization: Bearer ${TEST_MCP_VALUE}",
                            timeout="15000", notes="只读\n文档")
                    ui.press("mcp-save", expect_list=True)
                    ui.reopen()
                    ident = remote_state(t, ident)
                    ui.press("mcp-edit-"+ident)
                    ui.press("mcp-sse")
                    ui.fill(url=doc.get("url"))
                    ui.screen("旧版地址", "SSE（旧版）")
                    ui.press("mcp-show-json")
                    ui.screen("SSE 定义", "单台服务器配置")
                    ui.press("mcp-show-form")
                else:
                    ui.press("mcp-create" if not ident else "mcp-edit-"+ident)
                    ui.press("mcp-show-json")
                    ui.fill(json=json.dumps(doc, ensure_ascii=False))
                    if scene == "S2":
                        ui.screen("粘贴 HTTP", "单台服务器配置")
                        ui.press("mcp-show-form")
                        fields = ui.screen("HTTP 表单", "服务器地址", "请求头")
                        require(fields["mcp-http"]["checked"] and fields["mcp-timeout"]["value"] == "15000",
                                "HTTP 表单回填不符")
                        ui.press("mcp-show-json")
                    ui.screen("直接保存-"+case, "单台服务器配置")
                ui.press("mcp-save", expect_list=True)
                ui.reopen()
                ident = remote_state(t, ident)
                controls = ui.screen("重开-"+case, "编辑 echo", checked={"mcp-assign-"+ident+"-claude": True})
                require(controls["mcp-assign-"+ident+"-claude"]["checked"], "重开后未保持分配")

                def verify():
                    require(len(endpoint.events()) == 1, "保存或重开提前连接了工具")
                    row, = observe(f)["rows"]
                    return row.get("Notes") == doc["notes"] and row.get("TimeoutMS") == doc["timeout"] and (
                        row.get("Type", "stdio") == doc["type"] and row.get("URL") == doc.get("url")
                        and row.get("Headers") == doc.get("headers"))
                require(t.take(["definition", case], verify), "重开后定义不符")
                if t.record["scope"] == "window-only":
                    continue

                def run():
                    try:
                        return call(f, case, endpoint, client, t.sessions)
                    except (OSError, subprocess.SubprocessError) as err:
                        return dict(status="Unknown", reason=type(err).__name__)
                value = t.take(["call", client, case], run)
                if value.get("status") != "Unknown":
                    check(case, client, value)


def remote_state(t, ident):
    def read():
        state = t.fixture.submit(dict(Kind="read"))
        entry, = state["Entries"]
        row = entry["Server"]
        return dict(id=row["ID"], active=row["Enabled"], name=row["Name"], hosts=list(row["Assignments"]),
                    managed=entry["HostState"] == "managed" and not state["Actions"] and not state["Failure"])
    info = t.take("remote", read)
    require(info["managed"] and info["active"] and info["hosts"] == ["claude"] and info["name"] == "echo"
            and info["id"] and (not ident or info["id"] == ident), "保存未保留身份、开关、分配或个人入口")
    return info["id"]
