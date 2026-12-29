"""在隔离目录实际确认、重开、阅读和首装。远端场景只使用本地受控传输。"""

import json
import os


def prepare(phase, home, config, env, write_skill, commit):
    if phase == 10:
        for name, summary in [("alpha", "整理素材"), ("beta", "生成摘要")]:
            write_skill(home / "local" / name, name, summary)
        (home / "local/alpha/resource.txt").write_text("原件资源", encoding="utf-8")
        return
    if phase >= 13:
        import verify_source
        verify_source.prepare(8, home, config, env, write_skill, commit)
        root = home / "public"
        write_skill(root / "gamma", "gamma", "核对路径")
        (root / "alpha/resource.txt").write_text("原件资源", encoding="utf-8")
        commit(root, env)
    folder = home / "bin"
    folder.mkdir(exist_ok=True)
    for name in (["codex", "claude"] if phase == 14 else ["codex"]):
        program = folder / (name + ".cmd" if os.name == "nt" else name)
        program.write_text("@exit /b 0\n" if os.name == "nt" else "#!/bin/sh\nexit 0\n")
        program.chmod(0o755)
    env["PATH"] = str(folder) + os.pathsep + env["PATH"]


def exercise(phase, home, config, request, press, key, search, expect, capture):
    support = config / "com.dimon.kitmesh"
    registry = support / "registry.json"
    preferences = support / "remembered-source-hosts.json"
    alpha = home / "local/alpha"
    entry = home / ".codex/skills/alpha"

    def choose(name):
        request("act", key=name, action="focus")
        key("Space")
        request("idle")

    def add(value, count):
        expect("还没有找到技能")
        press("empty-source")
        expect("添加来源")
        request("act", key="source-input", action="focus")
        request("input", events=[dict(type="text", text=value)])
        key("Enter")
        expect(f"找到 {count} 个原件", "alpha")

    def verify_disk(directory, names, hosts):
        doc = json.loads(registry.read_bytes())
        assert doc["schemaVersion"] == 3
        assert {r["canonicalPath"] for r in doc["projectScanRoots"]} == {str(directory / n) for n in names}
        assert len(doc["managedSkills"]) == len(names) and len(doc["visibilityClaims"]) == len(names) * len(hosts)
        assert sorted(json.loads(preferences.read_bytes())) == sorted(hosts)
        for host in hosts:
            skills = home / ("." + host) / "skills"
            table = (skills / "kitmesh-skill-index/catalog.tsv").read_text(encoding="utf-8")
            rows = table.splitlines()[1:]
            assert len(rows) == len(names), table
            assert {row.split("\t")[-1] for row in rows} == {str(skills / n / "SKILL.md") for n in names}
            link = skills / "alpha/resource.txt"
            assert link.is_symlink() and link.resolve() == directory / "alpha/resource.txt"
            assert link.read_text(encoding="utf-8") == "原件资源"
            print("登记与宿主读回", phase, host, directory, rows, flush=True)

    if phase == 10:
        add(str(alpha.parent), 2)
        choose("choose:" + str(alpha))
        choose("library-only")
        expect("已选 1 个技能 · 0 个安装位置", "确认仅入库")
        capture("install-store")
        press("confirm-install")
        expect("已入库", "已入库　" + str(alpha))
        press("finish-install")
        expect("个人 · 1 个技能")
        doc = json.loads(registry.read_bytes())
        assert [r["canonicalPath"] for r in doc["projectScanRoots"]] == [str(alpha)]
        assert not doc["managedSkills"] and not doc["visibilityClaims"]
        assert not preferences.exists() and not entry.parent.exists() and not (support / "Sources").exists()
    elif phase in (11, 12):
        before = registry.read_bytes()
        expect("个人 · 1 个技能")
        search("整理素材", 1, ["alpha　整理素材"])
        row_key = "repo:" + str(alpha)
        row, = (n for n in request("tree")["nodes"] if n.get("key") == row_key
                and n["role"] == "button" and n["label"] == "alpha　整理素材" and "focus" in n.get("actions", []))
        request("act", id=row["id"], action="focus")
        key("Enter")
        expect("关闭", str(alpha / "SKILL.md"), "name: alpha\ndescription: 整理素材")
        press("locations")
        expect("未安装" if phase == 11 else "Codex　" + str(entry))
        capture(f"install-reader-{phase}")
        press("close")
        assert registry.read_bytes() == before
        if phase == 11:
            expand, = (n for n in request("tree")["nodes"] if n.get("label") == "展开 alpha")
            request("act", id=expand["id"], action="press")
            expect("预览安装　" + str(alpha))
            press("retained:" + str(alpha))
            expect("从原件安装", "已预选")
            choose("install-host:codex")
            expect("已选 1 个技能 · 1 个安装位置", "确认安装")
            press("confirm-install")
            expect("磁盘安装完成", "已核对档位和本次写入的内容　" + str(entry), "新会话调用尚未验证")
            capture("install-result")
            press("finish-install")
            expect("找到 1 个技能", "alpha　整理素材", "alpha · Codex")
        verify_disk(alpha.parent, ["alpha"], ["codex"])
    else:
        names = ["alpha"] if phase == 13 else ["alpha", "beta", "gamma"]
        hosts = ["codex"] if phase == 13 else ["codex", "claude"]
        add("https://github.com/Demo/Repo.git" if phase == 13 else "Demo/Repo", 3)
        staged, = (support / "SourcePreviews").iterdir()
        for name in names:
            choose("choose:" + str(staged / name))
        for i, host in enumerate(hosts, 1):
            choose("install-host:" + host)
            expect(f"已选 {len(names)} 个技能 · {len(names) * i} 个安装位置", "确认安装")
        capture(f"install-impact-{phase}")
        press("confirm-install")
        expect("磁盘安装完成", "新会话调用尚未验证")
        root, = (support / "Sources").iterdir()
        assert not staged.exists()
        for name in ["alpha", "beta", "gamma"]:
            assert (root / name / "SKILL.md").read_bytes() == (home / "public" / name / "SKILL.md").read_bytes()
        verify_disk(root, names, hosts)
        press("finish-install")
        expect(f"个人 · {len(names)} 个技能")
    print("实际入库、重开与安装", phase, flush=True)
    key("CmdOrCtrl+W")
