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
							if strings.HasPrefix(label, "Codex · 入口　") {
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
					if view.HasExactText("确认停用") {
						t.Fatal("未关闭退出确认")
					}
					verify(p.Direct)
				}
				click("更多 alpha")
				if item, ok := view.AccessNamed("使用位置"); !ok || item.Disabled {
					t.Fatal("使用位置未接通", item)
				}
				{
					label := "解除管理"
					item, ok := view.AccessNamed(label)
					if !ok || item.Disabled || item.Bounds.W == 0 {
						t.Fatalf("%s 不可见或未启用：%+v", label, item)
					}
					click(label)
					if !view.HasExactText("确认解除管理") {
						t.Fatalf("点击 %s 未打开解除管理披露：%v", label, view.Texts())
					}
					click("取消")
					verify(p.Direct)
				}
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
			click("确认停用")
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
	for _, label := range []string{"alpha · Claude Code", "确认停用"} {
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
		cancel, _ := view.AccessNamed("取消")
		confirm, ok := view.AccessNamed("确认更改")
		if !ok || !confirm.Disabled || cancel.Disabled || !view.HasExactText("更改档位") || !view.HasText("正在读取") || view.HasText("实际配置") || view.HasText("重新检查") || view.HasText("已失效") || view.HasText("受阻") {
			t.Fatal(view.Texts())
		}
		(<-posted)()
		view.Frame()
		sameButton(t, view, cancel, "取消", false)
		if ready, ok := view.AccessNamed("确认更改"); !ok || ready.Disabled || ready.Bounds != confirm.Bounds || !view.HasText("实际配置：") {
			t.Fatal(confirm.Bounds, ready.Bounds, view.Texts())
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
		if view.HasExactText("更改档位") {
			t.Fatal("后台提交后弹窗未关闭", view.Texts())
		}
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
			if view.HasExactText("更改档位") || !view.HasExactText("未完成") || !view.HasExactText("路径") || !view.HasExactText(filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json")) || !view.HasExactText("原文") || !view.HasExactText("unexpected end of JSON input") || !view.HasText("上次确认已失效，请重新选择。") {
				t.Error(view.Texts())
			}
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

func TestExposureResultInspectPersonalAndProject(t *testing.T) {
	t.Run("个人改档保留搜索并按身份定位", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		dirA := filepath.Join(l.Home, "repo-a/notes")
		dirB := filepath.Join(l.Home, "repo-b/notes-other")
		testkit.Write(t, filepath.Join(dirA, "SKILL.md"), "---\nname: notes\ndescription: 来源A\n---\n")
		testkit.Write(t, filepath.Join(dirB, "SKILL.md"), "---\nname: notes\ndescription: 来源B\n---\n")
		a := app.Open(l)
		for _, item := range []struct {
			dir  string
			host p.Host
		}{{dirA, p.Codex}, {dirB, p.Pi}} {
			a.PreviewSource(item.dir)
			a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{item.host: p.Direct})
			if a.Model().Preview.Review == nil {
				t.Fatal(a.Model().Preview.Err)
			}
			a.ConfirmInstall(a.Model().Preview.Review.ID)
			a.CancelPreview()
		}
		state := newWindowState(a)
		a.Search("来源A")
		state.query.Set("来源A")
		view := ui.NewTester(func() { setTheme(); library(a, state, exposureDialog(a)) }, 860, 640)
		defer view.Close()
		click := func(label string) {
			t.Helper()
			if err := view.Click(label); err != nil {
				t.Fatal(err, view.Texts())
			}
			view.Frame()
		}
		has := func(text string) bool { return strings.Contains(strings.Join(view.Texts(), " "), text) }

		click("notes 档位 常驻自动")
		click("按需搜索")
		click("确认更改")
		if !has("notes · Codex 已改为按需搜索。") || !has("新会话调用尚未验证") {
			t.Fatal("缺少改档结果或会话未验证提示", view.Texts())
		}
		beforeReg := registryBytes(t, l)
		inspectBtn := "使用位置　notes · Codex"
		click(inspectBtn)
		insp := a.Model().Inspection
		if insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Codex}) || insp.Detail.Original != p.CanonicalPath(dirA) {
			t.Fatalf("个人改档检查定位错误：%+v", insp)
		}
		if !has("使用检查") || !has("仅个人范围") {
			t.Fatal(view.Texts())
		}
		click("关闭")
		if a.Model().Inspection != nil || a.Model().Query != "来源A" || !view.Focused(inspectBtn) {
			t.Fatal("关闭后未保留搜索词或焦点", a.Model().Query, view.Texts())
		}
		if !bytes.Equal(beforeReg, registryBytes(t, l)) {
			t.Fatal("只读检查改变了登记")
		}

		// 反例：原件删除后，同名 repo-b/notes 仍在，不得按名称误定位。
		if err := os.Remove(filepath.Join(dirA, "SKILL.md")); err != nil {
			t.Fatal(err)
		}
		click(inspectBtn)
		if !has("无法定位原选择") || a.Model().Inspection.Detail.Original == p.CanonicalPath(dirB) {
			t.Fatalf("原件删除后误定位同名技能：%+v %v", a.Model().Inspection, view.Texts())
		}
	})

	t.Run("项目改档沿用工作区并覆盖失败与删除反例", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi", "codex")
		alpha := filepath.Join(l.Home, "Alpha")
		beta := filepath.Join(l.Home, "Beta")
		alphaSkill := filepath.Join(alpha, ".agents/skills/lint")
		betaSkill := filepath.Join(beta, ".agents/skills/lint")
		testkit.Write(t, filepath.Join(alphaSkill, "SKILL.md"), "---\nname: lint\ndescription: Alpha检查\n---\n")
		testkit.Write(t, filepath.Join(alpha, ".agents/skills/keep/SKILL.md"), "---\nname: keep\ndescription: 保留项目\n---\n")
		testkit.Write(t, filepath.Join(betaSkill, "SKILL.md"), "---\nname: lint\ndescription: Beta检查\n---\n")
		a := app.Open(l)
		if err := a.AddProject(alpha); err != nil {
			t.Fatal(err)
		}
		if err := a.AddProject(beta); err != nil {
			t.Fatal(err)
		}
		a.SelectScope(app.Projects)
		state := newWindowState(a)
		state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(alpha)})
		a.Search("Alpha检查")
		state.query.Set("Alpha检查")
		view := ui.NewTester(func() { setTheme(); library(a, state, exposureDialog(a)) }, 860, 640)
		defer view.Close()
		click := func(label string) {
			t.Helper()
			if err := view.Click(label); err != nil {
				t.Fatal(err, view.Texts())
			}
			view.Frame()
		}
		has := func(text string) bool { return strings.Contains(strings.Join(view.Texts(), " "), text) }

		click("lint 档位 常驻自动")
		click("按需搜索")
		click("确认更改")
		if !has("lint · Pi 已改为按需搜索。") || !has("新会话调用尚未验证") {
			t.Fatal("缺少项目改档结果", view.Texts())
		}
		beforeReg := registryBytes(t, l)
		piConfig := filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json")
		beforePi, err := os.ReadFile(piConfig)
		if err != nil {
			t.Fatal(err)
		}
		inspectBtn := "使用位置　lint · Pi"
		click(inspectBtn)
		insp := a.Model().Inspection
		if insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Pi, Workspace: p.CanonicalPath(alpha)}) ||
			len(insp.Detail.Entries) == 0 || insp.Detail.Entries[0].Dir != p.CanonicalPath(alphaSkill) {
			t.Fatalf("项目改档检查定位错误：%+v", insp)
		}
		if !has("使用检查") || !has("Alpha") || has(beta) {
			t.Fatal(view.Texts())
		}
		view.Key(0, ui.KeyEscape)
		view.Frame()
		if a.Model().Inspection != nil || state.scope.Peek().Project != p.CanonicalPath(alpha) || a.Model().Query != "Alpha检查" || !view.Focused(inspectBtn) {
			t.Fatal("关闭后未保留项目范围、搜索或焦点", state.scope.Peek(), a.Model().Query)
		}
		if !bytes.Equal(beforeReg, registryBytes(t, l)) {
			t.Fatal("只读检查改变了登记")
		}
		if afterPi, err := os.ReadFile(piConfig); err != nil || !bytes.Equal(beforePi, afterPi) {
			t.Fatal("只读检查改变了 Pi 项目配置", err)
		}

		// 失败分支：破坏 Pi 项目配置后改档失败，行内仍可使用只读“使用位置”。
		testkit.Write(t, piConfig, "{")
		click("lint 档位 各不相同")
		click("仅手动")
		click("确认更改")
		if !has("未完成") || !has("Pi 项目配置不可解析") {
			t.Fatal("未显示项目改档失败", view.Texts())
		}
		click(inspectBtn)
		if a.Model().Inspection == nil || a.Model().Inspection.Report.Scope != (p.SurfaceScope{Host: p.Pi, Workspace: p.CanonicalPath(alpha)}) {
			t.Fatalf("失败后检查定位错误：%+v", a.Model().Inspection)
		}
		click("关闭")
		if data, err := os.ReadFile(piConfig); err != nil || string(data) != "{" {
			t.Fatal("只读检查修改了损坏配置", err, string(data))
		}

		// 反例：删除 Alpha 技能后，同名 Beta 技能存在，不得按名称跳到 Beta。
		if err := os.Remove(filepath.Join(alphaSkill, "SKILL.md")); err != nil {
			t.Fatal(err)
		}
		click(inspectBtn)
		if !has("无法定位原选择") || len(a.Model().Inspection.Detail.Entries) > 0 {
			t.Fatalf("项目技能删除后误定位同名项目技能：%+v %v", a.Model().Inspection, view.Texts())
		}
	})
}

func TestExposureResultFilteredAndEvicted(t *testing.T) {
	t.Run("筛选出空结果后仍保留改档结果与使用位置且不改筛选", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		click := func(labels ...string) {
			t.Helper()
			for _, label := range labels {
				if err := v.Click(label); err != nil {
					t.Fatal(err, v.Texts())
				}
				v.Advance(time.Second)
			}
		}
		has := func(text string) bool { return strings.Contains(strings.Join(v.Texts(), " "), text) }

		click("筛选", "宿主", "Codex", "状态", "常驻自动")
		v.Key(0, ui.KeyEscape)
		v.Advance(time.Second)
		click("alpha 档位 常驻自动", "仅手动", "确认更改")
		if a.Model().Exposure == nil || a.Model().Exposure.Err != nil {
			t.Fatal(a.Model().Exposure)
		}
		if !has("没有符合筛选条件的技能。") {
			t.Fatal("未保留真实筛选空结果", v.Texts())
		}
		if !has("alpha · Codex 已改为仅手动。") || !has("新会话调用尚未验证") {
			t.Fatal("筛选后改档结果消失", v.Texts())
		}
		inspectBtn := "使用位置　alpha · Codex"
		if _, ok := v.AccessNamed(inspectBtn); !ok {
			t.Fatal("筛选后缺少使用位置入口", v.Texts())
		}
		// 不清除筛选直接打开并关闭“使用检查”，筛选条件与空结果保持不变。
		click(inspectBtn)
		insp := a.Model().Inspection
		if insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Codex}) || insp.Detail.Original != p.CanonicalPath(filepath.Join(l.Home, "alpha")) {
			t.Fatalf("筛选后使用检查目标错误：%+v", insp)
		}
		click("关闭")
		if a.Model().Inspection != nil || state.skills.count() != 2 || !has("没有符合筛选条件的技能。") || !v.Focused(inspectBtn) {
			t.Fatal("关闭后筛选状态、空结果或焦点变化", state.skills.count(), v.Texts())
		}
		// 清除筛选后原行恢复，只保留一个“使用位置”入口，不重复。
		click("清除筛选")
		count := 0
		for _, b := range v.AccessAll() {
			if b.Name == inspectBtn {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("清除筛选后使用位置入口重复：%d %v", count, v.Texts())
		}
	})

	t.Run("按实际目标淘汰矛盾旧结果和重复入口并保留其他宿主", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Direct})
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		click := func(labels ...string) {
			t.Helper()
			for _, label := range labels {
				if err := v.Click(label); err != nil {
					t.Fatal(err, v.Texts())
				}
				v.Advance(time.Second)
			}
		}
		click("alpha 档位 常驻自动", "仅手动", "确认更改")
		for _, h := range []p.Host{p.Codex, p.Pi} {
			label := "使用位置　alpha · " + hostNames([]p.Host{h})
			click(label)
			if x := a.Model().Inspection; x == nil || x.Report.Scope.Host != h || x.Detail.Original != p.CanonicalPath(filepath.Join(l.Home, "alpha")) {
				t.Fatal(h, v.Texts())
			}
			click("关闭")
			if !v.Focused(label) {
				t.Fatalf("关闭后未聚焦 %s", label)
			}
		}
		click("alpha · Codex", "确认停用")
		joined := strings.Join(v.Texts(), " ")
		codexCount, piCount := 0, 0
		for _, b := range v.AccessAll() {
			switch b.Name {
			case "使用位置　alpha · Codex":
				codexCount++
			case "使用位置　alpha · Pi":
				piCount++
			}
		}
		if codexCount != 1 || strings.Contains(joined, "alpha · Codex 已改为仅手动") || !strings.Contains(joined, "alpha · Codex 已停用。") {
			t.Fatalf("Codex 矛盾旧结果或重复入口未淘汰：codex=%d texts=%v", codexCount, v.Texts())
		}
		if piCount != 1 || !strings.Contains(joined, "alpha · Pi 已改为仅手动。") {
			t.Fatalf("Pi 结果被误删或重复：pi=%d texts=%v", piCount, v.Texts())
		}
	})

	t.Run("项目搜索折叠与多技能筛选折叠保持唯一入口且退出恢复展开状态", func(t *testing.T) {
		t.Run("项目搜索折叠", func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "pi")
			a := app.Open(l)
			for _, root := range []string{"Atlas", "Other"} {
				dir := filepath.Join(l.Home, root)
				for _, name := range []string{"lint", "keep"} {
					testkit.Write(t, filepath.Join(dir, ".agents/skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: "+root+name+"\n---\n")
				}
				if err := a.AddProject(dir); err != nil {
					t.Fatal(err)
				}
			}
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			click := func(labels ...string) {
				t.Helper()
				for _, label := range labels {
					if err := v.Click(label); err != nil {
						t.Fatal(err, v.Texts())
					}
					v.Advance(time.Second)
				}
			}
			count := func(step string, want int) {
				t.Helper()
				n := 0
				for _, b := range v.AccessAll() {
					if b.Name == "使用位置　lint · Pi" {
						n++
					}
				}
				if n != want {
					t.Fatalf("%s: 预期 %d 个入口，实际 %d %v", step, want, n, v.Texts())
				}
			}

			click("范围：全部项目", "Atlas · 2 个技能", "lint 档位 常驻自动", "仅手动", "确认更改")
			count("initial", 1)
			click("收起 Atlas")
			count("collapsed", 1)
			click("展开 Atlas")
			count("expanded", 1)
			click("范围：Atlas", "Other · 2 个技能")
			count("other", 0)
			click("范围：Other", "Atlas · 2 个技能")
			count("back", 1)
			// 保持 Atlas 折叠进入搜索，验证临时展开、手动折叠、重开及退出搜索恢复原折叠态。
			click("收起 Atlas")
			count("pre-search collapsed", 1)
			click("搜索 4 个技能")
			v.Type("Atlaslint")
			v.Advance(time.Second)
			count("search auto-expanded", 1)
			click("收起 Atlas")
			count("search collapsed", 1)
			click("使用位置　lint · Pi")
			atlas := p.CanonicalPath(filepath.Join(l.Home, "Atlas"))
			insp := a.Model().Inspection
			if insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Pi, Workspace: atlas}) ||
				len(insp.Detail.Entries) == 0 || insp.Detail.Entries[0].Dir != p.CanonicalPath(filepath.Join(l.Home, "Atlas/.agents/skills/lint")) {
				t.Fatalf("搜索折叠后使用检查定位错误：%+v", insp)
			}
			click("关闭")
			if a.Model().Inspection != nil || a.Model().Query != "Atlaslint" || !v.Focused("使用位置　lint · Pi") {
				t.Fatal("关闭后搜索词或焦点丢失", a.Model().Query, v.Texts())
			}
			if _, ok := v.AccessNamed("展开 Atlas"); !ok {
				t.Fatal("关闭后未保持手动折叠状态", v.Texts())
			}
			count("search collapsed after close", 1)
			click("展开 Atlas")
			count("search expanded", 1)
			click("搜索 4 个技能")
			v.Key(0, ui.KeyEscape)
			v.Advance(time.Second)
			if _, ok := v.AccessNamed("展开 Atlas"); !ok {
				t.Fatal("退出搜索后未恢复原折叠状态", v.Texts())
			}
			count("post-search restored", 1)
		})

		t.Run("多技能筛选折叠", func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "pi")
			dir := filepath.Join(l.Home, "team-kit")
			testkit.Write(t, filepath.Join(dir, ".agents/skills/alpha/SKILL.md"), "---\nname: alpha\ndescription: 第一\n---\n")
			testkit.Write(t, filepath.Join(dir, ".agents/skills/beta/SKILL.md"), "---\nname: beta\ndescription: 第二\n---\n")
			a := app.Open(l)
			if err := a.AddProject(dir); err != nil {
				t.Fatal(err)
			}

			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			click := func(labels ...string) {
				t.Helper()
				for _, label := range labels {
					if err := v.Click(label); err != nil {
						t.Fatal(err, v.Texts())
					}
					v.Advance(time.Second)
				}
			}
			count := func(step string, want int) {
				t.Helper()
				n := 0
				for _, b := range v.AccessAll() {
					if b.Name == "使用位置　alpha · Pi" {
						n++
					}
				}
				if n != want {
					t.Fatalf("%s: 预期 %d 个入口，实际 %d %v", step, want, n, v.Texts())
				}
			}

			// 先手动折叠多技能组再进入筛选，验证筛选临时展开、手动折叠、重开均保持唯一入口，清除筛选恢复原折叠态。
			click("收起 team-kit")
			if _, ok := v.AccessNamed("展开 team-kit"); !ok {
				t.Fatal("多技能组未能折叠", v.Texts())
			}
			click("筛选", "宿主", "Pi")
			v.Key(0, ui.KeyEscape)
			v.Advance(time.Second)
			click("alpha 档位 常驻自动", "仅手动", "确认更改")
			count("filtered expanded", 1)
			click("收起 team-kit")
			count("filtered collapsed", 1)
			click("使用位置　alpha · Pi")
			insp := a.Model().Inspection
			if insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Pi, Workspace: p.CanonicalPath(dir)}) ||
				len(insp.Detail.Entries) == 0 || insp.Detail.Entries[0].Dir != p.CanonicalPath(filepath.Join(dir, ".agents/skills/alpha")) {
				t.Fatalf("筛选折叠后使用检查定位错误：%+v", insp)
			}
			click("关闭")
			if a.Model().Inspection != nil || state.skills.count() != 1 || !v.Focused("使用位置　alpha · Pi") {
				t.Fatal("关闭后筛选状态或焦点丢失", state.skills.count(), v.Texts())
			}
			if _, ok := v.AccessNamed("展开 team-kit"); !ok {
				t.Fatal("关闭后未保持手动折叠状态", v.Texts())
			}
			count("filtered collapsed after close", 1)
			click("展开 team-kit")
			count("filtered re-expanded", 1)
			click("清除筛选")
			if _, ok := v.AccessNamed("展开 team-kit"); !ok {
				t.Fatal("清除筛选后未恢复原折叠状态", v.Texts())
			}
			count("post-filter restored", 1)
		})
	})
}
