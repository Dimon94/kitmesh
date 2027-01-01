//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const (
	unreadTitle = "读不到技能位置，无法确认是否已安装"
	unreadNext  = "请先按下方提示处理，再点「重查」。"
)

// dangleLink 在 path 放一个指向不存在目录的链接，返回移除动作。
func dangleLink(t *testing.T, path string) func() {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(path), "gone"), path); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Remove(path) }
}

// unreadableDir 让目录只能写入不能列出，返回恢复动作。
func unreadableDir(t *testing.T, dir string) func() {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	restore := func() { _ = os.Chmod(dir, 0o755) }
	t.Cleanup(restore)
	return restore
}

// unread 断言默认画面按读不到写：不断定未安装，原因与路径各出现一次，下一步先处理再重查。
func (w surfaceWindow) unread(path string) string {
	w.t.Helper()
	panel := w.panel()
	if w.count(unreadTitle) != 1 || strings.Count(panel, "未知（读不到技能位置）") != 1 || w.count(path) != 1 {
		w.t.Errorf("读不到 %s 时应直接说明且路径只出现一次 %d\n%s", path, w.count(path), panel)
	}
	for _, text := range []string{"尚未安装", "当前范围无入口", "检查下方入口", reopenInList, rescanFirst, "核对项目路径"} {
		if strings.Contains(panel, text) {
			w.t.Errorf("读不到时不应出现「%s」\n%s", text, panel)
		}
	}
	if !strings.Contains(panel, "请先按下方提示处理") || !strings.Contains(panel, "「重查」") {
		w.t.Errorf("读不到时应提示先处理下方原因再重查\n%s", panel)
	}
	return panel
}

// missing 断言默认画面仍为尚未安装，且不提读不到。
func (w surfaceWindow) missing(host p.Host) {
	w.t.Helper()
	w.pick(host)
	if panel := w.panel(); !strings.Contains(panel, "尚未安装到") || strings.Contains(panel, "读不到") {
		w.t.Errorf("%s 应为尚未安装\n%s", host, panel)
	}
}

// 个人范围：所选 AI 没有入口，但它读取的位置有问题。恢复后重查回到尚未安装。
func TestSurfaceEntryUnreadDefaultViewF1(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		host       p.Host
		spoil      func(*testing.T, string) func()
	}{
		{"同名链接悬空", ".claude/skills/alpha", p.Claude, dangleLink},
		{"技能根不可读", ".claude/skills", p.Claude, unreadableDir},
		{"共享目录选Pi", ".agents/skills", p.Pi, unreadableDir},
		{"标记损坏", ".claude/skills/alpha/.kitmesh-managed.json", p.Claude, func(t *testing.T, path string) func() {
			testkit.Write(t, path, "{")
			testkit.Write(t, filepath.Join(filepath.Dir(path), "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")
			return func() { _ = os.RemoveAll(filepath.Dir(path)) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			// 别的技能 alpha-2 的坏链接不算 alpha 的问题。
			dangleLink(t, filepath.Join(l.Home, ".claude/skills/alpha-2"))
			path := filepath.Join(l.Home, tc.path)
			restore := tc.spoil(t, path)
			a.Rescan()
			w := openSurfaceWindow(t, a, l)
			w.open("alpha")
			w.pick(tc.host)
			w.unread(path)
			if tc.host == p.Claude {
				w.missing(p.Antigravity)
			}
			w.pick(p.Codex)
			if panel := w.panel(); !strings.Contains(panel, "找到入口") || strings.Contains(panel, "读不到") {
				t.Errorf("Codex 已有入口，不应受影响\n%s", panel)
			}
			restore()
			w.pick(tc.host)
			w.click("重查")
			w.missing(tc.host)
		})
	}
}

// 读不到与受限、其他未核实路径并存时，各问题只出现一次，标题仍按读不到写。
func TestSurfaceEntryUnreadCombinationsF1(t *testing.T) {
	t.Run("加程序受限", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		entry := filepath.Join(l.Home, ".claude/skills/alpha")
		dangleLink(t, entry)
		w := openSurfaceWindow(t, a, l)
		w.open("alpha")
		w.pick(p.Claude)
		panel := w.unread(entry)
		if !strings.Contains(panel, noClaudeApp) || w.count(filepath.Join(l.Home, ".claude/skills")) != 1 || w.count("未知（读不到技能位置），Claude Code 受限") != 1 {
			t.Errorf("程序受限应与读不到并列\n%s", panel)
		}
	})
	t.Run("根悬空由受限说明", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		root := filepath.Join(l.Home, ".claude/skills")
		dangleLink(t, root)
		a.Rescan()
		w := openSurfaceWindow(t, a, l)
		w.open("alpha")
		w.pick(p.Claude)
		w.unread(root)
	})
	t.Run("加其他未核实路径", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		dir := filepath.Join(l.Home, ".codex/skills/sample")
		file := filepath.Join(dir, "data.txt")
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: sample\ndescription: 示例\n---\n")
		testkit.Write(t, file, "正文")
		if err := os.Chmod(file, 0); err != nil {
			t.Fatal(err)
		}
		entry := filepath.Join(l.Home, ".claude/skills/sample")
		dangleLink(t, entry)
		w := openSurfaceWindow(t, app.Open(l), l)
		w.open("sample")
		w.pick(p.Claude)
		w.unread(entry)
		if w.count(file) != 1 {
			t.Errorf("技能自身的问题应同时列出\n%s", w.panel())
		}
	})
	// 项目范围：别的项目读不到不影响；本项目读不到优先于「重新扫描」提示。
	t.Run("项目范围主列表未列出", func(t *testing.T) {
		w, l, a := openAtlas(t, ".codex/skills/release")
		beta := filepath.Join(l.Home, "Beta")
		testkit.Write(t, filepath.Join(beta, ".codex/skills/release/SKILL.md"), "---\nname: release\ndescription: 示例\n---\n")
		dangleLink(t, filepath.Join(beta, ".claude/skills"))
		if err := a.AddProject(beta); err != nil {
			t.Fatal(err)
		}
		testkit.SourceHosts(t, l, "codex", "claude")
		w.pick(p.Claude)
		w.click("重查")
		if panel := w.panel(); strings.Contains(panel, "读不到") || !strings.Contains(panel, rescanFirst) {
			t.Errorf("其他项目的问题不应影响 Atlas\n%s", panel)
		}
		root := filepath.Join(l.Home, "Atlas/.claude/skills")
		restore := dangleLink(t, root)
		w.click("重查")
		w.unread(root)
		restore()
		w.click("重查")
		if panel := w.panel(); strings.Contains(panel, "读不到") || !strings.Contains(panel, rescanFirst) {
			t.Errorf("恢复后应回到先重新扫描的提示\n%s", panel)
		}
	})
}

const conflictNote = "检测到同名入口，请在技术详情中核对。"

// alphaWindow 只给 Codex 安装 alpha，放好所选 AI 的同名目录和坏文件后打开 Claude Code 的使用检查。
func alphaWindow(t *testing.T, hosts []string, conflicts bool, spoil func(l p.Locations)) (surfaceWindow, p.Locations) {
	t.Helper()
	l := testkit.New(t)
	testkit.SourceHosts(t, l, hosts...)
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	if conflicts {
		for _, slug := range []string{"b", "c"} {
			testkit.Write(t, filepath.Join(l.Home, ".claude/skills", slug, "SKILL.md"), "---\nname: alpha\ndescription: "+slug+"\n---\n")
		}
	}
	spoil(l)
	a.Rescan()
	w := openSurfaceWindow(t, a, l)
	w.open("alpha")
	w.pick(p.Claude)
	return w, l
}

// badData 让 alpha 自身的文件不可读，所有 AI 都列为未核实路径。
func badData(t *testing.T, l p.Locations) string {
	file := filepath.Join(l.Home, "alpha/data.txt")
	testkit.Write(t, file, "正文")
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	return file
}

// 同名入口与读不到、未核实、受限并存时，同名提示不被盖住，且技术详情列出这些入口。
func TestSurfaceConflictNoteDefaultViewF1(t *testing.T) {
	t.Run("读不到加同名", func(t *testing.T) {
		var entry string
		w, l := alphaWindow(t, []string{"codex", "claude"}, true, func(l p.Locations) {
			entry = filepath.Join(l.Home, ".claude/skills/alpha")
			dangleLink(t, entry)
		})
		panel := w.unread(entry)
		if w.count(unreadNext+conflictNote) != 1 {
			t.Errorf("读不到时仍应提示同名入口\n%s", panel)
		}
		w.click("查看技术详情")
		for _, slug := range []string{"b", "c"} {
			if !strings.Contains(strings.Join(w.view.Texts(), "\n"), filepath.Join(l.Home, ".claude/skills", slug)) {
				t.Errorf("技术详情应列出同名入口 %s\n%s", slug, strings.Join(w.view.Texts(), "\n"))
			}
		}
	})
	t.Run("未核实加同名加受限", func(t *testing.T) {
		var file string
		w, l := alphaWindow(t, []string{"codex"}, true, func(l p.Locations) { file = badData(t, l) })
		panel := w.panel()
		if w.count("请先按下方提示处理受限原因，再检查未核实的路径，然后点「重查」。"+conflictNote) != 1 ||
			w.count("未知（部分路径未核实），Claude Code 受限") != 1 || !strings.Contains(panel, noClaudeApp) || w.count(file) != 1 {
			t.Errorf("受限、未核实和同名提示都应在\n%s", panel)
		}
		w.click("查看技术详情")
		if !strings.Contains(strings.Join(w.view.Texts(), "\n"), filepath.Join(l.Home, ".claude/skills/b")) {
			t.Errorf("技术详情应列出同名入口\n%s", strings.Join(w.view.Texts(), "\n"))
		}
	})
	t.Run("读不到加受限加其他路径", func(t *testing.T) {
		var entry, file string
		w, _ := alphaWindow(t, []string{"codex"}, false, func(l p.Locations) {
			file = badData(t, l)
			entry = filepath.Join(l.Home, ".claude/skills/alpha")
			dangleLink(t, entry)
		})
		panel := w.unread(entry)
		if w.count(unreadNext) != 1 || w.count(file) != 1 || !strings.Contains(panel, noClaudeApp) {
			t.Errorf("读不到时统一提示先处理下方原因\n%s", panel)
		}
	})
}

// 受限原因与读取问题指向同一路径时合成一张卡，两条原因都保留。
func TestSurfaceSamePathOneCardF1(t *testing.T) {
	var root string
	w, _ := alphaWindow(t, []string{"codex", "claude"}, false, func(l p.Locations) {
		root = filepath.Join(l.Home, ".claude/skills")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(root, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	})
	d := w.a.Model().Inspection.Detail
	panel := w.panel()
	if d.Blocked == nil || len(d.Unread) == 0 || w.count(root) != 1 || w.count("复制路径") != 1 {
		t.Fatalf("同一路径应只出一张卡 blocked=%+v unread=%+v\n%s", d.Blocked, d.Unread, panel)
	}
	if strings.Contains(panel, "重新检测") || strings.Contains(panel, "重新扫描") || strings.Count(panel, root) != 1 {
		t.Error(panel)
	}
	for _, reason := range []string{"请恢复目录的写入权限后点「重查」", "请恢复目录并点「重查」"} {
		if !strings.Contains(panel, reason) {
			t.Errorf("合并后应保留原因「%s」\n%s", reason, panel)
		}
	}
}

// 入口名只差大小写的悬空链接按读不到写，路径显示磁盘上的名字；Alpha-2 不算。
func TestSurfaceEntryUnreadCaseF1(t *testing.T) {
	for _, tc := range []struct {
		slug   string
		unread bool
	}{{"Alpha", true}, {"Alpha-2", false}} {
		t.Run(tc.slug, func(t *testing.T) {
			var entry string
			w, _ := alphaWindow(t, []string{"codex", "claude"}, false, func(l p.Locations) {
				entry = filepath.Join(l.Home, ".claude/skills", tc.slug)
				dangleLink(t, entry)
			})
			if !tc.unread {
				w.missing(p.Claude)
				return
			}
			if panel := w.unread(entry); strings.Contains(panel, filepath.Join(filepath.Dir(entry), "alpha")) {
				t.Errorf("路径应按磁盘上的 Alpha 显示\n%s", panel)
			}
		})
	}
}

func TestSurfaceRescanAndRecheck(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	path := filepath.Join(l.Home, ".claude/skills/alpha")
	restore := dangleLink(t, path)
	a.Rescan()
	w := openSurfaceWindow(t, a, l)
	w.open("alpha")
	w.pick(p.Claude)
	panel := w.unread(path)
	if strings.Count(panel, path) != 1 || strings.Contains(panel, "重新扫描") || strings.Contains(panel, "stat ") || !strings.Contains(panel, "请检查目标后点「重查」") {
		t.Error(panel)
	}
	w.click("查看技术详情")
	if !w.view.HasText("原文") || !w.view.HasText("stat "+path) {
		t.Error(w.view.Texts())
	}
	w.click("收起技术详情")
	restore()
	w.click("重查")
	w.missing(p.Claude)
	if a.Model().Outcome != p.Partial || len(a.Model().Issues) == 0 || !strings.Contains(a.Model().Issues[0].Reason, "重新扫描") {
		t.Fatal("局部重查应保留主列表扫描结果", a.Model().Issues)
	}
	restore = dangleLink(t, path)
	rescanFromMenu(w.view)
	if !strings.Contains(w.panel(), unreadTitle) {
		t.Error("重扫后未发现新断链", w.panel())
	}
	restore()
	rescanFromMenu(w.view)
	w.missing(p.Claude)
	if a.Model().Outcome != p.Complete || strings.Contains(w.panel(), path) {
		t.Error(w.panel(), a.Model().Issues)
	}
}
