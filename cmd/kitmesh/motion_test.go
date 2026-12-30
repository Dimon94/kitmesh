package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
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
	view.UseScreenReader()
	scan := focusButton(t, view, "检查更新")
	a.Rescan()
	view.Advance(uimotion.DelayShow)
	sameButton(t, view, scan, scan.Name, true)
	if !view.HasExactText("正在重新扫描") || !slices.Contains(view.Announcements(), "正在重新扫描") {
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
	focusButton(t, view, scan.Name)
	(<-posted)()
	view.Advance(uimotion.MinDwell)
	sameButton(t, view, scan, scan.Name, false)
	if got := view.Announcements(); !slices.Contains(got, "重新扫描完成") {
		t.Fatal(got)
	}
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
			click("确认停用")
			view.Advance(delay)
			if view.HasExactText("正在更改 alpha · Codex") != (delay >= uimotion.DelayShow) {
				t.Fatal(view.Texts())
			}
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
			view.UseScreenReader()
			button := focusButton(t, view, "alpha · Codex")
			view.Key(0, ui.KeyEnter)
			view.Frame()
			click("确认更改")
			view.Advance(delay)
			slow := delay >= uimotion.DelayShow
			sameButton(t, view, button, button.Name, slow)
			if got := view.Announcements(); slices.Contains(got, "正在更改 "+button.Name) != slow {
				t.Fatal(got)
			}
			view.Key(0, ui.KeyEnter)
			view.Frame()
			if view.HasExactText("确认更改") {
				t.Fatal("等待期间重复确认")
			}
			publish()
			view.Advance(uimotion.MinDwell)
			sameButton(t, view, button, button.Name, false)
			if got := view.Announcements(); !slices.Contains(got, "已更改技能档位") {
				t.Fatal(got)
			}
			if view.HasExactText("已更改技能档位") || a.Model().Records.Claims[0].Level != p.Direct {
				t.Fatal(view.Texts())
			}
			level := focusButton(t, view, "alpha 档位 常驻自动")
			view.Key(0, ui.KeyEnter)
			view.Frame()
			focusButton(t, view, "按需搜索")
			view.Key(0, ui.KeyEnter)
			view.Frame()
			fail := delay == 3*time.Second
			if fail {
				path := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "registry.json")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, append(data, ' '), 0600); err != nil {
					t.Fatal(err)
				}
			}
			click("确认更改")
			view.Advance(delay)
			sameButton(t, view, level, level.Name, slow)
			if got := view.Announcements(); slices.Contains(got, "正在更改 alpha") != slow {
				t.Fatal(got)
			}
			publish()
			view.Advance(uimotion.MinDwell)
			name, msg := "alpha 档位 按需搜索", "已更改技能档位"
			if fail {
				if a.Model().Exposure.Err == nil {
					t.Fatal("登记冲突未报告")
				}
				name, msg = level.Name, "未能更改技能档位。"+a.Model().Exposure.Err.Error()
			}
			sameButton(t, view, level, name, false)
			if got := view.Announcements(); !slices.Contains(got, msg) {
				t.Fatal(got)
			}

		})
	}
}

func TestMCPReloadSlot(t *testing.T) {
	a := app.Open(testkit.New(t))
	state := newWindowState(a)
	state.tab.Set(1)
	view := ui.NewTester(func() { toolbar(a, state, ui.NewSignal(false)) }, 860, 52)
	defer view.Close()
	bounds := func(role ui.AccessRole, name string) ui.Rect {
		t.Helper()
		node, ok := view.AccessByRole(role, name)
		if !ok {
			t.Fatalf("缺少 %s，实际 %v", name, view.Texts())
		}
		return node.Bounds
	}
	view.UseScreenReader()
	original := focusButton(t, view, "重新核对")
	button := original.Bounds
	add := bounds(ui.RoleButton, "添加服务器")
	search := bounds(ui.RoleTextField, "搜索 0 个服务器")
	for _, reduced := range []bool{false, true} {
		view.SetReduceMotion(reduced)
		state.ctrl.Reloading.Set(true)
		view.Frame()
		sameButton(t, view, original, original.Name, true)
		if got := view.Announcements(); !slices.Contains(got, "正在刷新") {
			t.Fatal(got)
		}
		icon, _ := view.Find("正在刷新")
		if icon.W != 15 || icon.H != 15 || icon.Center() != button.Center() || view.HasExactText("⋯") != reduced {
			t.Fatalf("刷新图标 %v，按钮 %v，减少动态效果 %v", icon, button, reduced)
		}
		if add != bounds(ui.RoleButton, "添加服务器") || search != bounds(ui.RoleTextField, "搜索 0 个服务器") {
			t.Fatal("刷新改变了顶栏布局或保留了重复操作")
		}
		state.ctrl.Reloading.Set(false)
		view.Frame()
		sameButton(t, view, original, original.Name, false)
		if view.HasExactText("正在刷新") || button != bounds(ui.RoleButton, "重新核对") {
			t.Fatal("刷新按钮未恢复")
		}
	}
}

func TestDisabledFocus(t *testing.T) {
	disabled := ui.NewSignal(false)
	view := ui.NewTester(func() { ui.Button("操作").Disabled(disabled) }, 180, 60)
	defer view.Close()
	if err := view.Focus("操作"); err != nil {
		t.Fatal(err)
	}
	disabled.Set(true)
	view.Frame()
	if view.Focused("操作") {
		t.Fatal("MyGo 的 Disabled 焦点行为已变化")
	}
}

func focusButton(t *testing.T, v *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	if err := v.Focus(name); err != nil {
		t.Fatal(err)
	}
	v.Frame()
	b, ok := v.AccessByRole(ui.RoleButton, name)
	if !ok || !v.Focused(name) {
		t.Fatal(name, b)
	}
	return b
}

func sameButton(t *testing.T, v *ui.Tester, b ui.AccessInfo, name string, busy bool) {
	t.Helper()
	n, ok := v.AccessByRole(ui.RoleButton, name)
	if !ok || n.ID != b.ID || n.Bounds != b.Bounds || !v.Focused(name) || n.Busy != busy || busy && !n.Disabled {
		t.Fatalf("%s 原节点 %d %v，现 %d %v，焦点 %v，忙 %v，禁用 %v", name, b.ID, b.Bounds, n.ID, n.Bounds, v.Focused(name), n.Busy, n.Disabled)
	}
}

func TestInlineExpansionReversesDuringExit(t *testing.T) {
	open := ui.NewSignal(true)
	builds := 0
	view := ui.NewTester(func() {
		ui.Column().Children(func() {
			inlineExpansion(open, func() { builds++; ui.Text("宿主列表") })
			ui.Text("下一行")
		})
	}, 300, 160)
	defer view.Close()
	view.SetReduceMotion(false)
	view.Advance(time.Second)
	y := func() float32 {
		r, ok := view.Find("下一行")
		if !ok {
			t.Fatal(view.Texts())
		}
		return r.Y
	}
	full := y()
	open.Set(false)
	view.Advance(55 * time.Millisecond)
	partial := y()
	open.Set(true)
	view.Frame()
	resumed := y()
	view.Advance(time.Second)
	if builds != 1 || partial <= 0 || partial >= full || resumed <= 0 || resumed >= full || y() != full {
		t.Fatalf("构建 %d 次，下一行位置 %v → %v → %v → %v", builds, full, partial, resumed, y())
	}
}

func TestReaderRetainsDocumentDuringWindowActivation(t *testing.T) {
	loc := testkit.New(t)
	path := filepath.Join(loc.Home, ".agents/skills/alpha/SKILL.md")
	testkit.Write(t, path, "---\nname: alpha\ndescription: 示例\n---\n正文")
	a := app.Open(loc)
	defer a.TerminateInFlight()
	a.Search("alpha")
	view := ui.NewTester(func() { readerDialog(a) }, 860, 640)
	defer view.Close()
	a.Read(a.Model().Catalog.Unattributed[0].RowID, "")
	view.Frame()
	doc := a.Model().Reader
	view.SetFocused(false)
	view.SetWindowActive(false)
	view.ClickAt(ui.Point{X: 10, Y: 10})
	view.SetWindowActive(true)
	view.SetFocused(true)
	if a.Model().Reader != doc || !view.HasExactText(path) || !view.HasExactText("正文") {
		t.Fatal(view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if a.Model().Reader != nil || a.Model().Query != "alpha" {
		t.Fatal("关闭后未返回搜索结果")
	}
}

func TestRefreshFocusCorners(t *testing.T) {
	a := app.Open(testkit.New(t))
	state := newWindowState(a)
	view := ui.NewTester(func() { setTheme(); toolbar(a, state, ui.NewSignal(false)) }, 860, 52)
	defer view.Close()
	for i, name := range []string{"检查更新", "重新核对"} {
		state.tab.Set(i)
		view.Frame()
		b := focusButton(t, view, name).Bounds
		img := view.Image()
		x, y := int(b.X), int(b.Y)
		// 焦点框上边可见，左上角应露出背景。
		bg := img.RGBAAt(x-5, y-5)
		if img.RGBAAt(x-2, y-2) != bg || img.RGBAAt(int(b.Center().X), y-2) == bg {
			t.Errorf("%s 焦点框缺失或为直角", name)
		}
	}
}

func TestReaderFocusAndSubtitle(t *testing.T) {
	for _, keyboard := range []bool{false, true} {
		r := &app.Selection{}
		r.Name = "alpha"
		r.Description = "示例说明"
		want := r.Description
		if keyboard {
			r.Repository = "North/book"
			want = "North/book　·　示例说明"
		}
		open := ui.NewSignal(false)
		view := ui.NewTester(func() {
			setTheme()
			ui.Button("打开").OnClick(func() { open.Set(true) })
			ui.Dialog(open, func(panel ui.Element) {
				panel.Style(s.Width(580), s.Height(520))
				readerContent(nil, r, ui.NewSignal(false), func() { open.Set(false) })
			})
		}, 860, 640)
		defer view.Close()
		if keyboard {
			focusButton(t, view, "打开")
			view.Key(0, ui.KeyEnter)
		} else if err := view.Click("打开"); err != nil {
			t.Fatal(err)
		}
		view.Advance(time.Second)
		b, _ := view.AccessNamed("文件正文")
		img := view.Image()
		x, y := int(b.Bounds.Center().X), int(b.Bounds.Y)
		if !view.Focused("文件正文") || !view.HasExactText(want) {
			t.Errorf("正文焦点或副标题错误 %v", view.Texts())
		}
		if img.RGBAAt(x+80, y-2).R < 200 || (img.RGBAAt(x, y+2).R < 128) != keyboard {
			t.Errorf("正文焦点标记不符合输入方式，键盘 %v", keyboard)
		}
	}
}

func TestActionContrast(t *testing.T) {
	view := ui.NewTester(func() {
		setTheme()
		ui.Row().Children(func() {
			pill("全部更新", true).Disabled(true)
			ui.PrimaryButton("确认安装").Style(disabledButton()).Disabled(true)
			ui.Button("安装…").Style(disabledButton()).Disabled(true)
			uimotion.SpinnerIcon(15, "刷新")
			ui.Box().Style(s.Background(inset())).Children(func() { uimotion.SpinnerIcon(13, "档位") })
			ui.Box().Style(s.Background(pop())).Children(func() { uimotion.SpinnerIcon(18, "宿主") })
			uimotion.SpinnerIcon(16, "保存")
			uimotion.SpinnerIcon(14, "检查")
		})
	}, 460, 60)
	defer view.Close()
	linear := func(v uint8) float64 {
		c := float64(v) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	for _, dark := range []bool{false, true} {
		view.SetDark(dark)
		view.Frame()
		img := view.Image()
		check := func(label string, b ui.Rect, minimum float64) {
			t.Helper()
			lo, hi := 1.0, 0.0
			for y := int(b.Y); y < int(b.Y+b.H); y++ {
				for x := int(b.X); x < int(b.X+b.W); x++ {
					c := img.RGBAAt(x, y)
					v := 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
					lo, hi = min(lo, v), max(hi, v)
				}
			}
			ratio := (hi + 0.05) / (lo + 0.05)
			t.Logf("%s 深色 %v，对比度 %.2f", label, dark, ratio)
			if ratio < minimum {
				t.Errorf("%s 深色 %v，对比度 %.2f 低于 %.1f", label, dark, ratio, minimum)
			}
		}
		for _, label := range []string{"全部更新", "确认安装", "安装…"} {
			r, _ := view.AccessByRole(ui.RoleButton, label)
			b := r.Bounds
			// 排除边框和圆角。
			check(label, ui.Rect{X: b.X + 8, Y: b.Y + 4, W: b.W - 16, H: b.H - 8}, 4.5)
		}
		for _, label := range []string{"刷新", "档位", "宿主", "保存", "检查"} {
			r, _ := view.AccessByRole(ui.RoleStatus, label)
			check(label, r.Bounds, 3)
		}
	}
}
