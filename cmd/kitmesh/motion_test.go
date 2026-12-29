package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	"github.com/egoist/mygo/ui"
)

func TestWindowDelayedLoading(t *testing.T) {
	for _, d := range []time.Duration{0, 100 * time.Millisecond, 500 * time.Millisecond, 3 * time.Second} {
		t.Run(d.String(), func(t *testing.T) {
			loc := testkit.New(t)
			dir := filepath.Join(loc.Home, ".agents/skills/alpha")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n正文")
			posted := make(chan func(), 8)
			a := app.OpenWithPost(loc, func(fn func()) { posted <- fn })
			defer a.TerminateInFlight()
			view := ui.NewTester(func() { windowContent(a, loc, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
			defer view.Close()
			status := func(label string, want bool) {
				t.Helper()
				if _, ok := view.AccessByRole(ui.RoleStatus, label); ok != want {
					t.Fatalf("%s 应显示 %v，实际 %v", label, want, view.Texts())
				}
			}
			slow := d >= uimotion.DelayShow
			view.Advance(d)
			status("正在读取技能…", slow)
			(<-posted)()
			view.Frame()
			status("正在读取技能…", false)
			if !view.HasExactText("alpha") {
				t.Fatal(view.Texts())
			}
			a.Read(a.Model().Catalog.Unattributed[0].RowID, "")
			view.Frame()
			if !view.HasExactText("alpha") || !a.Model().Reader.ReadingFile {
				t.Fatal(view.Texts())
			}
			view.Advance(d)
			status("正在加载正文", slow)
			(<-posted)()
			view.Frame()
			status("正在加载正文", false)
			if !view.HasExactText("正文") {
				t.Fatal(view.Texts())
			}
		})
	}
}

func TestRescanKeepsSearchAndScroll(t *testing.T) {
	loc := testkit.New(t)
	for i := range 24 {
		name := fmt.Sprintf("note-%02d", i)
		testkit.Write(t, filepath.Join(loc.Home, ".agents/skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: 示例\n---\n正文")
	}
	posted := make(chan func(), 8)
	a := app.OpenWithPost(loc, func(fn func()) { posted <- fn })
	defer a.TerminateInFlight()
	(<-posted)()
	view := ui.NewTester(func() { windowContent(a, loc, newWindowState(a), ui.NewSignal(false)) }, 860, 560)
	defer view.Close()
	view.SetReduceMotion(true)
	view.Frame()
	a.Rescan()
	view.Advance(uimotion.DelayShow)
	if _, ok := view.AccessByRole(ui.RoleStatus, "正在重新扫描"); !ok {
		t.Fatal(view.Texts())
	}
	if err := view.Click("搜索 24 个技能"); err != nil {
		t.Fatal(err)
	}
	view.Type("note")
	view.Frame()
	if a.Model().Query != "note" {
		t.Fatal(a.Model().Query)
	}
	row := func() float32 {
		n, ok := view.AccessNamed("note-07　示例")
		if !ok {
			t.Fatal(view.Texts())
		}
		return n.UnclippedBounds.Y
	}
	before := row()
	view.Scroll(ui.Point{X: 300, Y: 300}, 0, 180)
	view.Frame()
	y := row()
	if y >= before {
		t.Fatalf("未滚动 %v -> %v", before, y)
	}
	(<-posted)()
	view.Advance(uimotion.MinDwell)
	if a.Model().Query != "note" || row() != y || a.Model().Loading {
		t.Fatalf("扫描后 %v -> %v，查询 %q", y, row(), a.Model().Query)
	}
}

func TestInstallAndExposureFeedback(t *testing.T) {
	for _, delay := range []time.Duration{0, 100 * time.Millisecond, 500 * time.Millisecond, 3 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			loc := testkit.New(t)
			testkit.SourceHosts(t, loc, "codex")
			dir := filepath.Join(loc.Home, "alpha")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n# 原件")
			posted := make(chan func(), 12)
			a := app.OpenWithPost(loc, func(fn func()) { posted <- fn })
			defer a.TerminateInFlight()
			(<-posted)()
			view := ui.NewTester(func() { windowContent(a, loc, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
			defer view.Close()
			publish := func() {
				t.Helper()
				select {
				case fn := <-posted:
					fn()
					view.Frame()
				case <-time.After(10 * time.Second):
					t.Fatal("未收到后台结果", view.Texts())
				}
			}
			busy := func(label string) {
				t.Helper()
				view.Advance(delay)
				if _, ok := view.AccessByRole(ui.RoleStatus, label); ok != (delay >= uimotion.DelayShow) {
					t.Fatalf("缺少 %s %v", label, view.Texts())
				}
			}
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err, view.Texts())
				}
				view.Frame()
			}
			click("添加")
			a.PreviewSource(dir)
			busy("正在读取来源…")
			publish()
			a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			busy("正在核对安装位置…")
			publish()
			click("确认安装")
			busy("正在保存选择并核对安装位置…")
			publish()
			publish()
			click("返回列表")
			click("alpha · Codex")
			click("确认更改")
			busy("正在更改 alpha · Codex")
			if a.Model().Records.Claims[0].Level != p.Direct {
				t.Fatal("确认前已显示成功")
			}
			click("MCP")
			publish()
			if a.Model().Records.Claims[0].Level != p.Disabled || !view.HasExactText("已更改技能档位") {
				t.Fatal(a.Model().Records.Claims, view.Texts())
			}
			view.Advance(uimotion.ToastDuration + time.Second)
			if view.HasExactText("已更改技能档位") {
				t.Fatal("提示未消失")
			}
			click("SKILL")
			click("alpha · Codex")
			click("确认更改")
			publish()
			if view.HasExactText("已更改技能档位") || a.Model().Records.Claims[0].Level != p.Direct {
				t.Fatal(view.Texts())
			}

		})
	}
}
