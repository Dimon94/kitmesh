package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestRowExposure(t *testing.T) {
	for _, tc := range []struct {
		host        p.Host
		label, root string
	}{
		{p.Codex, "Codex", ".codex/skills"},
		{p.Claude, "Claude Code", ".claude/skills"},
		{p.Pi, "Pi", ".pi/agent/skills"},
		{p.Antigravity, "Antigravity", ".gemini/config/skills"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, string(tc.host))
			dir := filepath.Join(l.Home, "alpha")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 整理素材\n---\n# 原件")
			a := app.Open(l)
			a.PreviewSource(dir)
			a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{tc.host: p.Direct})
			a.ConfirmInstall(a.Model().Preview.Review.ID)
			a.CancelPreview()
			view := ui.NewTester(func() { library(a, newWindowState(a), exposureDialog(a)) }, 860, 640)
			defer view.Close()
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err, view.Texts())
				}
				view.Frame()
			}
			verify := func(level p.ExposureLevel) {
				t.Helper()
				records, err := registry.New(l).Load()
				if err != nil || len(records.Claims) != 1 || records.Claims[0].Host != tc.host || records.Claims[0].Level != level {
					t.Fatal(err, records.Claims, view.Texts())
				}
				_, err = os.Stat(filepath.Join(l.Home, tc.root, "alpha/SKILL.md"))
				if level == p.Disabled && !os.IsNotExist(err) || level != p.Disabled && err != nil {
					t.Fatal(level, err)
				}
			}
			if tc.host == p.Codex {
				click("更多 alpha")
				for _, label := range []string{"移除", "使用位置"} {
					item, ok := view.AccessNamed(label)
					if !ok || !item.Disabled || item.Bounds.W == 0 {
						t.Fatalf("%s 不可见或未禁用：%+v", label, item)
					}
					view.ClickAt(item.Bounds.Center())
					view.Frame()
					if _, ok := view.AccessNamed("查看内容"); !ok || a.Model().Reader != nil {
						t.Fatalf("点击 %s 改变菜单或打开内容", label)
					}
					verify(p.Direct)
					t.Logf("实点 %s，disabled=%v，菜单仍打开，登记与入口保留", label, item.Disabled)
				}
				view.Key(0, ui.KeyEscape)
				view.Frame()
			}
			click("alpha 档位 常驻自动")
			if tc.host == p.Codex {
				for _, closeBy := range []string{"知道了", "回车", "Escape"} {
					click("四种用法怎么选？")
					if !view.Focused("知道了") {
						t.Fatal("指南未聚焦默认按钮", view.Texts())
					}
					switch closeBy {
					case "知道了":
						click("知道了")
					case "回车":
						view.Key(0, ui.KeyEnter)
					default:
						view.Key(0, ui.KeyEscape)
					}
					view.Frame()
					if !view.Focused("alpha 档位 常驻自动") {
						t.Fatal("关闭后未聚焦档位", closeBy, view.Texts())
					}
					verify(p.Direct)
					click("alpha 档位 常驻自动")
				}
			}
			click("仅手动")
			verify(p.Direct)
			click("确认更改")
			verify(p.ManualOnly)
			click("alpha · " + tc.label)
			click("确认更改")
			verify(p.Disabled)
			click("alpha · " + tc.label)
			click("确认更改")
			verify(p.ManualOnly)
		})
	}
}

func TestOnlyDetectedHostsContributeToLevel(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude")
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")
	a := app.Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	if err := os.Rename(filepath.Join(l.Home, "bin"), filepath.Join(l.Home, "old-bin")); err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, "codex")
	a.Rescan()
	view := ui.NewTester(func() { library(a, newWindowState(a), exposureDialog(a)) }, 860, 640)
	defer view.Close()
	if _, ok := view.AccessNamed("alpha 档位 停用"); !ok {
		t.Fatal(view.Texts())
	}
	if err := view.Click("展开 alpha"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	for _, name := range []string{"Codex", "Claude Code", "Pi", "Antigravity"} {
		for _, suffix := range []string{"", " 档位 停用"} {
			if _, ok := view.AccessNamed("alpha · " + name + suffix); ok != (name == "Codex") {
				t.Fatal(name, suffix, view.Texts())
			}
		}
	}
}

func TestHiddenHostRecordsUnchanged(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex")
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")
	a := app.Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Claude: p.Direct, p.Codex: p.ManualOnly})
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	show := func(a *app.App) *ui.Tester {
		return ui.NewTester(func() { library(a, newWindowState(a), exposureDialog(a)) }, 860, 640)
	}
	view := show(a)
	for _, label := range []string{"alpha · Claude Code", "确认更改"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	view.Close()
	records, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	levels := map[p.Host]p.ExposureLevel{}
	for _, c := range records.Claims {
		levels[c.Host] = c.Level
	}
	if len(levels) != 2 || levels[p.Claude] != p.Disabled || levels[p.Codex] != p.ManualOnly {
		t.Fatal(records.Claims)
	}
	t.Setenv("PATH", t.TempDir())
	read := func() []byte {
		data, err := os.ReadFile(filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := read()
	view = show(app.Open(l))
	defer view.Close()
	if item, ok := view.AccessNamed("alpha 档位 停用"); !ok || !item.Disabled {
		t.Fatal(view.Texts())
	}
	if err := view.Click("展开 alpha"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !bytes.Equal(before, read()) {
		t.Fatal("打开界面改变了隐藏宿主的登记")
	}
}
