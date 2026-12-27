"""在 verify_desktop 的隔离主窗口中核对 #229 的记录、恢复和维护操作。"""

import json
import os
import stat
import sys


def prepare(home, config, env, fixture):
    env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ALLOW_PROTOCOL="file")
    fixture(home, env)
    support = config / "com.dimon.kitmesh"
    support.mkdir(parents=True)
    (support / "registry.json").write_text('{"schemaVersion":99}')
    script = home / ".pi/agent/extensions/reefward-visibility/index.ts"
    script.parent.mkdir(parents=True)
    script.write_text('const REEFWARD_PI_EXTENSION_VERSION = "1";')
    for path, data in [(".claude/settings.json", "{"), (".codex/config.toml", "[[skills.config]]")]:
        file = home / path
        file.parent.mkdir()
        file.write_text(data)
    root = home / ".agents/skills/North/book"
    (root / "local.txt").write_text("local")
    skill = dict(skillSourceKey="github.com/North/book", repositoryRelativePath="release")
    plan = dict(skillIdentity=skill, checkoutCanonicalPath=str(root), branchName="main",
                upstreamRefName="origin/main", currentHeadSHA="1" * 40, targetSHA="2" * 40,
                behindCount=3, affectedSkills=[skill, dict(skill, repositoryRelativePath="review")])
    copy = dict(skillSourceKey="/copies/demo", repositoryRelativePath="")
    records = [
        dict(id="old", outcome="created", target=skill, installationCanonicalPath="/install/demo"),
        dict(id="check", action="check-run", outcome="partial",
             checkRunScope=dict(checkableCount=2, succeededCount=1, failedCount=1, skippedCount=1)),
        *(dict(id=op, action="one-click-takeover", outcome="partial",
               takeoverSummary=dict(toolName="Magpie", succeededCount=3, failedCount=1,
                                    backupPath="/backups/demo", isUndo=op == "undo")) for op in ("take", "undo")),
        dict(id="orphan", action="update-run", updateRunPhase="started", updateRunID="lost", updateRunPlan=plan),
        dict(id="copy", action="update-run", updateRunPhase="terminal", updateRunID="copy", outcome="cancelled",
             updateRunPlan=dict(plan, skillIdentity=copy, affectedSkills=[copy], checkoutCanonicalPath="/copies/demo",
                                 branchName="Owner/Tools", upstreamRefName="tools/demo/SKILL.md")),
        dict(id="failed", action="update-run", updateRunPhase="terminal", updateRunID="failure", outcome="failed",
             updateFailureReason="tip-changed", updateRunPlan=plan),
    ]
    for item in records:
        item["recordedAt"] = "2026-08-25T00:00:00Z"
    (support / "audit-history.json").write_text(json.dumps(dict(schemaVersion=1, records=records)))


def exercise(phase, home, config, request, key, search, expect, capture):
    support = config / "com.dimon.kitmesh"
    registry, history = support / "registry.json", support / "audit-history.json"
    script = home / ".pi/agent/extensions/reefward-visibility/index.ts"
    bad, shared = home / ".claude/settings.json", home / ".codex/config.toml"
    root = home / ".agents/skills/North/book"

    def nodes():
        request("idle")
        return request("tree")["nodes"]

    def enter(name):
        request("act", key=name, action="focus")
        request("idle")
        tree = request("tree")
        focus = next(n for n in tree["nodes"] if n["id"] == tree["focus"])
        assert focus.get("key") == name, (name, focus)
        key("Enter")

    def activity(blocked=False):
        enter("app-menu")
        expect("帮助", "来源映射…")
        if not blocked or sys.platform == "win32":
            key("Down")
        key("Right")
        expect("操作记录…")
        key("Enter")
        expect("操作记录", "当时记录")

    if phase == 6:
        original, audit = registry.read_bytes(), history.read_bytes()
        future = f"登记版本过高，请升级 KitMesh 后重新扫描。文件位置为 {registry}"
        shown = expect("无法读取登记", future, "退出自行修复", "重置为空登记…")
        assert "我的技能" not in shown and "发现旧版文件" not in shown
        capture("restricted")
        activity(True)
        assert not {"clear-history", "locate", "reset"} & {n.get("key") for n in nodes()}
        enter("close-history")
        enter("reset")
        expect("确认重置为空登记？", str(registry), "需要手工重建", "可以重新检查", "仍会保留")
        capture("reset")
        enter("cancel-reset")
        expect(future)
        assert registry.read_bytes() == original and not list(support.glob("registry.reset-*"))
        enter("reset")
        registry.write_text("{")
        enter("confirm-reset")
        expect("重置未完成", f"登记 {registry} 已在外部更改。请重新读取后再选择。")
        capture("changed")
        assert registry.read_text() == "{" and not list(support.glob("registry.reset-*"))
        enter("recover")
        expect(f"登记已损坏，请修复文件后重新扫描。文件位置为 {registry}")
        if sys.platform == "darwin":
            registry.chmod(0)
            try:
                enter("recover")
                expect(f"无法读取登记，请检查文件和读取权限后重新扫描。文件位置为 {registry}")
                assert not {"reset", "uninstall"} & {n.get("key") for n in nodes()}
            finally:
                registry.chmod(0o600)
            enter("recover")
            expect("重置为空登记…")
            enter("reset")
            os.chflags(registry, stat.UF_IMMUTABLE)
            try:
                enter("confirm-reset")
                expect("重置未完成", "原文件保留在", str(registry))
                kept, = support.glob("registry.reset-*")
                expect(str(kept))
                assert kept.read_bytes() == registry.read_bytes() == b"{" and history.read_bytes() == audit
                capture("reset-failed")
            finally:
                os.chflags(registry, 0)
            enter("recover")
            expect("重置为空登记…")
        kept_files = set(support.glob("registry.reset-*"))
        enter("reset")
        enter("confirm-reset")
        expect("我的技能", "登记已重置。原文件已保留在以下位置。")
        saved, = set(support.glob("registry.reset-*")) - kept_files
        expect(str(saved))
        assert saved.read_bytes() == b"{" and json.loads(registry.read_bytes())["schemaVersion"] == 3
        assert history.read_bytes() == audit and script.exists()
        capture("reset-result")
        key("CmdOrCtrl+W")
        return

    expect("我的技能", "发现旧版文件")
    before, audit = registry.read_bytes(), history.read_bytes()
    enter("residue")
    expect("Pi · 可卸载旧扩展", str(script), "Codex · 手动核对共享设置", str(shared),
           "Claude Code · 未能完成检查", str(bad))
    capture("residue")
    enter("residue")
    enter("residue")
    bad.write_text("{}")
    enter("recheck")
    shown = expect("卸载旧扩展", str(shared))
    assert str(bad) not in shown and script.exists()
    if os.name != "nt":
        script.parent.chmod(0o500)
        try:
            enter("uninstall")
            shown = expect("已移除 0 个文件。请核对剩余项。", str(script))
            assert any(str(script) in text and "无法移除" in text for text in shown)
            capture("uninstall-failed")
        finally:
            script.parent.chmod(0o700)
        enter("recheck")
        expect("卸载旧扩展")
        assert script.exists()
    enter("uninstall")
    expect(str(shared))
    assert not script.exists() and shared.read_text() == "[[skills.config]]"
    shared.write_text("")
    enter("recheck")
    assert "发现旧版文件" not in expect("我的技能")
    enter("owner:Demo")
    enter("repo:Demo/one")
    expect("review")
    search("release", 2, ["release", "release"])
    activity()
    assert [n["key"] for n in nodes() if n.get("key", "").startswith("record:")] == [
        "record:" + k for k in ("failed", "copy", "orphan", "undo", "take", "check", "old")]
    expect(str(root), "main → origin/main", "1" * 40, "2" * 40, "3 次提交", "github.com/North/book　·　review",
           "远端目标已变化", "重新发起更新，核对新的计划。")
    capture("history")
    enter("record:copy")
    expect("副本位置", "Owner/Tools", "tools/demo/SKILL.md")
    enter("locate")
    expect("当前找不到原技能或检出位置。请返回技能列表重新扫描。")
    enter("record:orphan")
    expect("结果未知（已中断）")
    for op, title in (("undo", "撤销接管"), ("take", "一键接管")):
        enter("record:" + op)
        expect("成功 3 · 未完成 1", "/backups/demo")
        assert any(n.get("label", "").startswith(title) for n in nodes())
        assert not any(n.get("key") == "locate" for n in nodes())
    enter("record:check")
    expect("应查 2 · 成功 1 · 失败 1 · 跳过 1")
    enter("record:old")
    expect("/install/demo", "github.com/North/book　·　release")
    enter("close-history")
    expect("找到 2 个技能", "release")
    key("CmdOrCtrl+F")
    key("CmdOrCtrl+A")
    key("Backspace")
    expect("review")
    activity()
    enter("locate")
    expect("当前状态 · release", "有本地修改。请先处理本地修改，再检查更新。", str(root))
    capture("current")
    assert history.read_bytes() == audit and (root / "local.txt").read_text() == "local"
    activity()
    enter("clear-history")
    expect("确认清空历史？")
    capture("clear")
    enter("cancel-clear")
    assert history.read_bytes() == audit
    enter("clear-history")
    enter("confirm-clear")
    expect("暂无记录")
    assert json.loads(history.read_bytes())["records"] == [] and registry.read_bytes() == before
    enter("close-history")
    expect("review")
    key("CmdOrCtrl+W")
