"""通过隔离的原生窗口预览来源，再从已登记的实际行读取原件。"""

import json
import os
import shlex
import shutil
import subprocess


def prepare(phase, home, config, env, write_skill, commit):
    env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ALLOW_PROTOCOL="file")
    support = config / "com.dimon.kitmesh"
    root = home / "public" if phase == 8 else support / "Sources/97FC440B-5760-45BC-B13D-EC43B70090B3"
    for name, summary in [("alpha", "整理素材"), ("beta", "生成摘要")]:
        write_skill(root / name, name, summary)
    subprocess.run(["git", "init", "-q", "-b", "main", root], env=env, check=True)
    commit(root, env)
    address = "https://github.com/Demo/Repo.git"
    subprocess.run(["git", "-C", root, "remote", "add", "origin", address], env=env, check=True)
    if phase == 9:
        roots = [dict(canonicalPath=str(root / name), asFoundPath=str(root / name)) for name in ("alpha", "beta")]
        (support / "registry.json").write_text(json.dumps(dict(
            schemaVersion=1, projectScanRoots=roots, sourceMappings={}, checkoutObservations={})), encoding="utf-8")
        return
    write_skill(home / "local folder", "notes", "记录想法")
    if os.name != "nt":
        git = shlex.quote(shutil.which("git"))
        rule = shlex.quote(f"url.{root.as_uri()}.insteadOf={address}")
        wrapper = home / "bin/git"
        wrapper.parent.mkdir()
        wrapper.write_text(f'#!/bin/sh\nexport GIT_ALLOW_PROTOCOL=file\nexec {git} -c {rule} "$@"\n')
        wrapper.chmod(0o755)
        env["PATH"] = str(wrapper.parent) + os.pathsep + env["PATH"]


def exercise(phase, home, config, request, press, key, search, expect, capture):
    support = config / "com.dimon.kitmesh"
    registry = support / "registry.json"
    temporary = support / "SourcePreviews"

    def submit(value):
        request("act", key="source-input", action="focus")
        key("CmdOrCtrl+A")
        request("input", events=[dict(type="text", text=value)])
        request("idle")
        field = next(n for n in request("tree")["nodes"] if n.get("key") == "source-input")
        assert field["value"] == value, field
        key("Enter")

    if phase == 8:
        local = home / "local folder"
        original = (local / "SKILL.md").read_bytes()
        expect("个人 · 0 个技能", "还没有找到技能")
        press("empty-source")
        expect("添加来源", "选择文件夹…", "预览")
        submit(local.as_uri())
        expect("找到 1 个原件", "notes", "记录想法", str(local))
        capture("source-local")
        invalid = "http://example.invalid/Repo"
        submit(invalid)
        shown = expect("请输入不含凭据、查询串或片段的公开 HTTPS 仓库地址或 GitHub owner/repo 简写")
        assert "notes" not in shown
        assert any(n.get("value") == invalid for n in request("tree")["nodes"])
        capture("source-invalid")
        submit("~/local folder")
        expect("找到 1 个原件", "notes", str(local))
        press("cancel-source")
        expect("个人 · 0 个技能")
        press("add-source")
        expect("添加来源")
        if os.name != "nt":
            submit("https://github.com/Demo/Repo/tree/main/alpha")
            expect("找到 2 个原件", "alpha", "已预选", "整理素材", "github.com/Demo/Repo　·　alpha")
            staged, = temporary.iterdir()
            assert (staged / "beta/SKILL.md").read_bytes() == (home / "public/beta/SKILL.md").read_bytes()
            capture("source-public")
        press("cancel-source")
        expect("个人 · 0 个技能")
        assert not registry.exists() and not (support / "Sources").exists()
        assert (local / "SKILL.md").read_bytes() == original
    else:
        original = registry.read_bytes()
        root, = (support / "Sources").iterdir()
        directory = root / "beta"
        expect("个人 · 2 个技能")
        search("生成摘要", 1, ["beta　生成摘要"])
        expand, = (n for n in request("tree")["nodes"] if n.get("label") == "展开 beta")
        request("act", id=expand["id"], action="press")
        expect("预览安装　" + str(directory))
        press("retained:" + str(directory))
        shown = expect("从原件安装", "找到 1 个原件", "beta", "生成摘要", str(directory), "已预选")
        assert "alpha" not in shown and "整理素材" not in shown
        capture("source-retained")
        press("cancel-source")
        expect("找到 1 个技能", "beta　生成摘要")
        assert registry.read_bytes() == original
    assert not list(temporary.glob("*")) and not (home / ".codex/skills").exists()
    print("来源预览已取消，暂存已释放，登记与宿主未写入", phase, flush=True)
    key("CmdOrCtrl+W")
