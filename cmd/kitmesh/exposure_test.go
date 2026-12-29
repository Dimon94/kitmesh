package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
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
			view := ui.NewTester(func() { setTheme(); library(a, newWindowState(a), exposureDialog(a)) }, 860, 640)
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
				for _, keyboard := range []bool{false, true} {
					if keyboard {
						focusButton(t, view, "alpha · Codex")
						view.Key(0, ui.KeyEnter)
					} else {
						click("alpha · Codex")
					}
					view.Advance(time.Second)
					if !view.Focused("取消") {
						t.Fatal("更改档位应默认聚焦取消", view.Texts())
					}
					b, _ := view.AccessByRole(ui.RoleButton, "取消")
					img := view.Image()
					x, y := int(b.Bounds.X), int(b.Bounds.Y+0.5)
					edge := img.RGBAAt(int(b.Bounds.Center().X), y-2)
					corner := img.RGBAAt(x-2, y-2)
					if (edge.R < 128) != keyboard || corner.R < 128 {
						t.Fatalf("键盘 %v 取消焦点框边缘 %v 圆角 %v", keyboard, edge, corner)
					}
					if keyboard {
						view.Key(0, ui.KeyEnter)
					} else {
						var path string
						for _, label := range view.Texts() {
							if strings.HasPrefix(label, "安装位置　") {
								path = label
								break
							}
						}
						if path == "" {
							t.Fatal(view.Texts())
						}
						if err := view.Focus(path); err != nil {
							t.Fatal(err)
						}
						view.Key(ui.Cmd, ui.KeyA)
						view.Key(ui.Cmd, ui.KeyC)
						if view.Clipboard() != path {
							t.Fatalf("复制路径 %q，预期 %q", view.Clipboard(), path)
						}
						click("取消")
					}
					view.Advance(time.Second)
					if view.HasExactText("确认更改") {
						t.Fatal("未关闭弹窗")
					}
					verify(p.Direct)
				}
				click("更多 alpha")
				if item, ok := view.AccessNamed("使用位置"); !ok || item.Disabled {
					t.Fatal("使用位置未接通", item)
				}
				{
					label := "移除"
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

func installAlpha(t *testing.T, l p.Locations, levels map[p.Host]p.ExposureLevel) *app.App {
	t.Helper()
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")
	a := app.Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, levels)
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	return a
}
func exposureView(a *app.App) *ui.Tester {
	return ui.NewTester(func() { library(a, newWindowState(a), exposureDialog(a)) }, 860, 640)
}
func registryBytes(t *testing.T, l p.Locations) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLinkedHostRoot(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Claude: p.Direct, p.Codex: p.ManualOnly})
	root := filepath.Join(l.Home, ".claude", "skills")
	if err := os.Rename(root, root+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+".real", root); err != nil {
		t.Fatal(err)
	}
	before := registryBytes(t, l)
	a.Rescan()
	view := exposureView(a)
	defer view.Close()
	if _, ok := view.AccessNamed("alpha 档位 各不相同"); !ok {
		t.Fatal(view.Texts())
	}
	for _, label := range []string{"展开 alpha", "alpha · Claude Code 档位 常驻自动", "仅手动"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	if _, ok := view.AccessNamed("确认更改"); ok || !strings.Contains(strings.Join(view.Texts(), " "), root+"　此位置需要实际目录。") {
		t.Fatal(view.Texts())
	}
	if !bytes.Equal(before, registryBytes(t, l)) {
		t.Fatal("拒绝改档后登记发生变化")
	}
}

func TestHiddenHostRecordsUnchanged(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex", "pi", "antigravity")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Claude: p.Direct, p.Codex: p.ManualOnly, p.Pi: p.Direct, p.Antigravity: p.Direct})
	view := exposureView(a)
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
	if len(levels) != 4 || levels[p.Pi] != p.Direct || levels[p.Antigravity] != p.Direct || levels[p.Claude] != p.Disabled || levels[p.Codex] != p.ManualOnly {
		t.Fatal(records.Claims)
	}
	for _, visible := range []string{"pi", ""} {
		t.Run("可见="+visible, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())
			label := "alpha 档位 停用"
			if visible != "" {
				if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), visible), []byte("#!/bin/sh\n"), 0755); err != nil {
					t.Fatal(err)
				}
				label = "alpha 档位 常驻自动"
			}
			before := registryBytes(t, l)
			view := exposureView(app.Open(l))
			defer view.Close()
			if item, ok := view.AccessNamed(label); !ok || item.Disabled != (visible == "") {
				t.Fatal(view.Texts())
			}
			if err := view.Click("展开 alpha"); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if !bytes.Equal(before, registryBytes(t, l)) {
				t.Fatal("打开界面改变了隐藏宿主的登记")
			}
		})
	}
}

func TestProjectCardReaders(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex", "pi", "antigravity")
	root := filepath.Join(l.Home, "demo-app")
	testkit.Write(t, filepath.Join(root, ".claude/skills/deploy/SKILL.md"), "---\nname: deploy\ndescription: 发布\n---\n")
	testkit.Write(t, filepath.Join(root, ".agents/skills/lint/SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
	a := app.Open(l)
	if err := a.AddProject(root); err != nil {
		t.Fatal(err)
	}
	a.SelectScope(app.Projects)
	view := ui.NewTester(func() { library(a, newWindowState(a), exposureDialog(a)) }, 860, 640)
	defer view.Close()
	for _, label := range []string{"demo-app 档位 常驻自动", "lint 档位 常驻自动", root + " · 文件留在项目里，用法只在你的电脑上生效"} {
		if _, ok := view.AccessNamed(label); !ok {
			t.Fatal(label, view.Texts())
		}
	}
	for _, label := range []string{"demo-app 档位 常驻自动", "lint 档位 常驻自动", "demo-app · Codex", "lint · Pi"} {
		if item, ok := view.AccessNamed(label); !ok || item.Disabled {
			t.Fatal(label, item)
		}
	}
	for _, label := range []string{"deploy · Claude Code", "lint · Antigravity", "deploy · Pi"} {
		if item, ok := view.AccessNamed(label); !ok || !item.Disabled || item.Description == "" {
			t.Fatal(label, item)
		}
	}
	if _, ok := view.AccessNamed("deploy 档位 常驻自动"); ok {
		t.Fatal("Claude Code 不支持项目调档")
	}
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	click("展开 lint")
	click("lint · Codex 档位 常驻自动")
	for _, name := range []string{"按需搜索", "仅手动"} {
		if node, ok := view.AccessNamed(name); !ok || !node.Disabled || !strings.Contains(node.Description, "Codex") {
			t.Fatal(node)
		}
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	click("demo-app 档位 常驻自动")
	click("停用")
	click("确认更改")
	if len(a.Model().Records.ProjectClaims) != 2 {
		t.Fatal(a.Model().Records.ProjectClaims, view.Texts())
	}
	click("lint · Pi")
	click("确认更改")
	if claims := a.Model().Records.ProjectClaims; len(claims) != 1 || claims[0].Host != p.Codex || claims[0].Level != p.Disabled {
		t.Fatal(claims)
	}
	click("lint · Codex 档位 停用")
	click("常驻自动")
	click("确认更改")
	if len(a.Model().Records.ProjectClaims) != 0 {
		t.Fatal(a.Model().Records.ProjectClaims)
	}
}

func TestProjectExposureFeedback(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "pi", "codex")
	root := filepath.Join(l.Home, "sample")
	dir := filepath.Join(root, ".agents/skills/lint")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
	if err := app.Open(l).AddProject(root); err != nil {
		t.Fatal(err)
	}
	posted := make(chan func(), 4)
	a := app.OpenWithPost(l, func(fn func()) { posted <- fn })
	defer a.TerminateInFlight()
	(<-posted)()
	a.SelectScope(app.Projects)
	view := ui.NewTester(func() { windowContent(a, l, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer view.Close()
	view.UseScreenReader()
	enter := func(label string) ui.AccessInfo {
		t.Helper()
		n := focusButton(t, view, label)
		view.Key(0, ui.KeyEnter)
		view.Frame()
		return n
	}
	for i, step := range []struct{ button, choice, after string }{
		{"sample 档位 常驻自动", "按需搜索", "sample 档位 各不相同"},
		{"lint · Codex", "", "lint · Codex"},
		{"lint 档位 各不相同", "仅手动", "lint 档位 停用"},
	} {
		b := enter(step.button)
		if step.choice != "" {
			enter(step.choice)
		}
		if !view.Focused("取消") {
			t.Fatal(view.Texts())
		}
		if i == 0 {
			path := "项目技能　" + dir
			if err := view.Focus(path); err != nil {
				t.Fatal(err)
			}
			view.Key(ui.Cmd, ui.KeyA)
			view.Key(ui.Cmd, ui.KeyC)
			if view.Clipboard() != path {
				t.Fatal(view.Clipboard())
			}
		}
		if i == 2 {
			// 模拟其他窗口已停用 Pi。失败后须读回新登记，不能恢复预览前的旧快照。
			testkit.Write(t, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"), strings.Replace(string(registryBytes(t, l)), `"indexed"`, `"disabled"`, 1))
			testkit.Write(t, filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json"), "{")
		}
		enter("确认更改")
		sameButton(t, view, b, b.Name, false)
		view.Key(0, ui.KeyEnter)
		view.Frame()
		if view.HasExactText("确认更改") || len(a.Model().PendingExposure) != 1 {
			t.Fatal("重复提交", view.Texts())
		}
		view.Advance(uimotion.DelayShow)
		sameButton(t, view, b, b.Name, true)
		if !slices.Contains(view.Announcements(), "正在更改 "+strings.Split(b.Name, " 档位")[0]) {
			t.Fatal(view.Announcements())
		}
		(<-posted)()
		view.Frame()
		sameButton(t, view, b, step.after, true)
		view.Advance(uimotion.MinDwell)
		sameButton(t, view, b, step.after, false)
		result := a.Model().Exposure
		if i == 2 {
			if result.Err == nil || !strings.Contains(strings.Join(view.Texts(), " "), "Pi 项目配置不可解析") || !slices.Contains(view.Announcements(), "未能更改技能档位。"+result.Err.Error()) {
				t.Fatal(result, view.Texts())
			}
		} else if result.Err != nil || !slices.Contains(view.Announcements(), "已更改技能档位") {
			t.Fatal(result, view.Announcements())
		}
		records, err := registry.New(l).Load()
		if err != nil || len(records.ProjectClaims) != min(i+1, 2) || records.ProjectClaims[0].Level != []p.ExposureLevel{p.Indexed, p.Indexed, p.Disabled}[i] || !slices.Equal(records.ProjectClaims, a.Model().Records.ProjectClaims) {
			t.Fatal(err, records.ProjectClaims)
		}
	}
}

func TestCheckTimeoutMessage(t *testing.T) {
	if text := checkFailure(context.DeadlineExceeded); !strings.Contains(text, "超时") || strings.Contains(text, "deadline") {
		t.Fatal(text)
	}
}
