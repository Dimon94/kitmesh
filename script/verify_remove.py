#!/usr/bin/env python3
"""取得 #190 单窗锁后在 Apple Silicon Mac 运行。
python3 script/verify_remove.py --theme light --out .build/remove --background
--compare-v1 指向同主题、同名合成技能的第一版截图目录，含 menu.png 和 result.png。
"""

import argparse
import base64
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile

if __package__:
    from . import verify_update as update
    from .verify_takeover import digest, executable, monitor_log, run_window
else:
    import verify_update as update
    from verify_takeover import digest, executable, monitor_log, run_window

SCENES = ("menu", "preview", "cancel", "result", "lost-menu", "lost-preview",
          "lost-result", "partial")


class Sample:
    def __init__(self, work, mode, theme):
        home = self.home = work / mode
        home.mkdir()
        self.env = dict(HOME=str(home), CFFIXED_USER_HOME=str(home),
                        PATH=str(home) + os.pathsep + "/usr/bin:/bin",
                        GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
                        LANG="zh_CN.UTF-8", MYGO_DEV_BACKGROUND="1", S1_THEME=theme)
        self.original = home / "original/probe"
        update.desktop.write_skill(self.original, "probe", "核对移除")
        self.entries = {}
        self.indexes = {}
        for host in ("codex", "claude"):
            executable(home / host, "echo " + host)
            root = home / ("." + host) / "skills"
            self.entries[host] = root / "probe"
            self.indexes[host] = root / "kitmesh-skill-index/catalog.tsv"
        config = home / "Library/Application Support"
        self.registry = config / "com.dimon.kitmesh/registry.json"
        subprocess.run([work / "seed", config, self.original], cwd=home, env=self.env, check=True)
        records = json.loads(self.registry.read_bytes())
        if mode == "lost":
            self.original.rename(home / "moved")
            for entry in self.entries.values():
                shutil.rmtree(entry)
                shutil.rmtree(entry.parent / "kitmesh-skill-index")
            for claim in records["visibilityClaims"]:
                claim.update(previousLevel=claim["exposureLevel"], exposureLevel="disabled")
        else:
            records["managedSkills"][0]["confirmedSharedLinks"] = [
                dict(path=str(home / ".agents/skills/probe"), device=1, inode=1,
                     creationSeconds=1, creationNanoseconds=0)]
        update.save(self.registry, records)

    def state(self):
        return dict(registry=json.loads(self.registry.read_bytes()), registrySHA256=digest(self.registry),
                    original=update.files(self.original) if self.original.exists() else None,
                    moved=update.files(self.home / "moved"),
                    entries={k: update.files(p) if p.exists() else None for k, p in self.entries.items()},
                    indexes={k: p.read_text() if p.exists() else None for k, p in self.indexes.items()})


def check_result(mode, before, after):
    assert before["original"] == after["original"] and before["moved"] == after["moved"]
    if mode == "lost":
        assert before["moved"] and before["original"] is None
        assert before["indexes"] == after["indexes"] and before["entries"] == after["entries"]
    else:
        assert before["original"]
        for key, old in before["indexes"].items():
            header, row = old.splitlines(keepends=True)
            assert row.startswith("probe\t") and before["entries"][key]["SKILL.md"]
            assert after["indexes"][key] == header and after["entries"][key] is None
    records = after["registry"]
    if mode == "partial":
        assert before["registrySHA256"] == after["registrySHA256"]
    else:
        assert not records["managedSkills"] and not records["visibilityClaims"]
        assert records["projectScanRoots"] == ([] if mode == "lost" else before["registry"]["projectScanRoots"])


def press_label(window, label):
    node, = (n for n in window.wait(label)["nodes"] if n.get("label") == label)
    assert "disabled" not in node.get("states", [])
    window.request("act", id=node["id"], action="press")
    window.request("idle")


def managed(w, sample):
    press_label(w, "更多 probe")
    w.scene("menu", "移除", "使用位置")
    before = sample.state()
    press_label(w, "移除")
    tree = w.scene("preview", "确认解除管理", "取消", enabled="confirm-exit")
    labels = {n.get("label") for n in tree["nodes"]}
    for host, name in (("codex", "Codex"), ("claude", "Claude Code")):
        assert name + " · 入口　" + str(sample.entries[host]) in labels
        assert name + " · 索引　" + str(sample.indexes[host]) in labels
    assert "管理记录　" + str(sample.registry) in labels
    assert "原件　" + str(sample.original) in labels
    assert "旧链接移除授权　" + str(sample.home / ".agents/skills/probe") in labels
    w.press("cancel-exit")
    w.scene("cancel", "更多 probe", absent="confirm-exit")
    assert sample.state() == before
    press_label(w, "更多 probe")
    press_label(w, "移除")
    w.press("confirm-exit")
    w.scene("result", "已撤回", "保留", "已解除 probe 的管理 · 原文件已保留在 " + str(sample.original),
            enabled="dismiss-release")
    check_result("managed", before, sample.state())
    w.press("dismiss-release")


def lost(w, sample):
    press_label(w, "更多 probe")
    w.scene("lost-menu", "原文件失联", "移除")
    before = sample.state()
    press_label(w, "移除")
    w.scene("lost-preview", "确认仅移除记录", enabled="confirm-exit")
    w.press("confirm-exit")
    w.scene("lost-result", "probe 已仅移除管理记录（未改动磁盘目录或 AI 配置）。", enabled="dismiss-release")
    check_result("lost", before, sample.state())


def partial(w, sample):
    press_label(w, "更多 probe")
    press_label(w, "移除")
    w.wait("确认解除管理", enabled="confirm-exit")
    before = sample.state()
    directory = sample.registry.parent
    mode = directory.stat().st_mode
    directory.chmod(0o500)
    try:
        w.press("confirm-exit")
        tree = w.scene("partial", "未完成：解除 probe 的管理 · 记录尚未保存", "已撤回", "保留",
                       "重新检查", enabled="dismiss-exit-report")
        text = " ".join(n.get("label", "") for n in tree["nodes"])
        assert str(sample.registry) in text and "权限" in text and str(sample.original) in text
        check_result("partial", before, sample.state())
    finally:
        directory.chmod(mode)


def compare(output, v1):
    page = ['<!doctype html><meta charset="utf-8"><title>移除受管技能</title>',
            '<style>body{font:16px system-ui;margin:2em}section{display:flex;gap:1em}img{width:100%}div{width:50%}</style>']
    for scene, title in (("menu", "技能行菜单"), ("result", "移除结果")):
        page.append(f"<h2>{title}</h2><section>")
        for label, path in (("第一版 SwiftUI", v1 / (scene + ".png")),
                            ("Go", output / scene / "window.png")):
            data = path.read_bytes()
            assert data.startswith(b"\x89PNG\r\n\x1a\n"), path
            image = base64.b64encode(data).decode()
            page.append(f'<div>{label}<img alt="{title} · {label}" src="data:image/png;base64,{image}"></div>')
        page.append("</section>")
    page.append('<p>第一版直接确认。Go 版另有<a href="preview/window.png">移除预览</a>和<a href="cancel/window.png">取消后列表</a>。</p>')
    (output / "compare-v1.html").write_text("\n".join(page), encoding="utf-8")


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--theme", required=True, choices=("light", "dark"))
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--background", action="store_true", default=True)
    parser.add_argument("--compare-v1", type=Path)
    args = parser.parse_args(argv)
    if not __debug__ or sys.platform != "darwin" or platform.machine() != "arm64":
        raise RuntimeError("请在 Apple Silicon Mac 上启用 Python 断言运行。")
    output = args.out.resolve() / args.theme
    output.mkdir(parents=True)
    completed = []
    with monitor_log(output) as reports, tempfile.TemporaryDirectory(dir="/tmp", prefix="remove-") as tmp:
        work = Path(tmp).resolve()
        binary = update.build(work)
        metadata = dict(sha=update.git(update.ROOT, "rev-parse", "HEAD"), platform=platform.platform(),
                        theme=args.theme, background=True, binarySHA256=digest(binary))
        update.save(output / "build.json", metadata)
        for step in (managed, lost, partial):
            sample = Sample(work, step.__name__, args.theme)
            run_window(binary, sample, step, metadata, output, completed, reports)
        assert len(reports) == 3
        result = update.summary(SCENES, completed, reports)
        if args.compare_v1:
            compare(output, args.compare_v1)
        update.save(output / "summary.json", dict(metadata, **result,
                    comparison="compare-v1.html" if args.compare_v1 else "Unknown"))
        print(f"通过 {len(completed)} 个场景，证据位于 {output}")


if __name__ == "__main__":
    main(sys.argv[1:])
