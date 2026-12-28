"""从三端正式窗口复跑 S22 的只读盘点。"""

import json
import subprocess
from urllib.parse import quote_plus


def prepare(phase, home, config, env, write_skill, commit):
    env["GIT_CONFIG_NOSYSTEM"] = "1"
    env["GIT_CONFIG_GLOBAL"] = str(home / ".gitconfig")
    if phase != 15:
        return
    projects = [home / "Work-A", home / "Work-B"]
    for project in projects:
        write_skill(project / ".agents/skills/alpha", "alpha", "核对工作区")
        subprocess.run(["git", "-C", str(project), "init", "-q", "-b", "main"],
                       env=env, check=True)
        commit(project, env)
        (project / "local-change.txt").write_text("脏工作区", encoding="utf-8")
    write_skill(home / ".codex/skills/beta", "beta", "核对个人")
    registry = config / "com.dimon.kitmesh/registry.json"
    registry.parent.mkdir(parents=True, exist_ok=True)
    registry.write_text(json.dumps({
        "schemaVersion": 1,
        "projectScanRoots": [{"canonicalPath": str(p), "asFoundPath": str(p)} for p in projects],
        "sourceMappings": {},
        "checkoutObservations": {},
        "managedSkills": [],
        "visibilityClaims": [],
    }), encoding="utf-8")


def exercise(phase, home, config, request, press, key, search, expect, capture):
    workspace = home / "Work-A"
    skill = workspace / ".agents/skills/alpha"
    registry = config / "com.dimon.kitmesh/registry.json"

    def protected():
        roots = [workspace, home / "Work-B", home / ".codex", registry.parent]
        return {str(path): path.read_bytes() for root in roots for path in root.rglob("*")
                if path.is_file()}

    def select(control, label):
        press(control)
        request("idle")
        choices = [n for n in request("tree")["nodes"]
                   if n.get("label") == label and "press" in n.get("actions", [])
                   and n.get("key") != control]
        assert len(choices) == 1, (control, label, choices)
        request("act", id=choices[0]["id"], action="press")
        request("idle")

    before = protected()
    expect("我的技能", "个人 · 1 个技能")
    if phase == 15:
        press("projects")
        header = "workspace:" + str(workspace)
        press(header)
        expect("alpha", str(workspace))
        search("核对工作区", 2, ["alpha", "alpha"])
        select("surface-workspace", str(workspace))
        expect("找到 1 个技能")
        select("surface-host", "Codex")
        select("surface-state", "已安装")
    else:
        search("核对个人", 1, ["beta"])
        key("Escape")
        press("projects")
        press("workspace:" + str(workspace))
        expect("alpha")
    row = "project:" + quote_plus(str(workspace)) + ":" + quote_plus(str(skill))
    press("surface-row:" + row)
    expect("使用位置", "入口　" + str(skill), "已知读者　Codex")
    press("surface-review:codex:" + str(skill))
    expect("核对新会话", "目标　" + str(skill), "首轮可见　Unknown　期望　Unknown",
           "按需找到　Unknown　期望　Unknown", "点名调用　Unknown　期望　Unknown")
    capture(f"surface-session-{phase}")
    press("surface-back")
    press("surface-refresh")
    expect("使用位置", "入口　" + str(skill))
    press("surface-close")
    if phase == 15:
        expect("找到 1 个技能")
        lookup = next(n for n in request("tree")["nodes"] if n.get("key") == "lookup")
        assert lookup["value"] == "核对工作区", lookup
        press("surface-clear")
        expect("找到 2 个技能")
        request("act", key="lookup", action="focus")
        key("Escape")
        expect("alpha", str(workspace))
    press(row)
    expect(str(skill / "SKILL.md"), "关闭")
    press("close")
    assert protected() == before
    print(f"S22 phase {phase} 路径、三格 Unknown、查询及只读磁盘", skill, flush=True)
    key("CmdOrCtrl+W")
