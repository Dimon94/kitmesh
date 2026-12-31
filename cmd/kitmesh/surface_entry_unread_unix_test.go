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
