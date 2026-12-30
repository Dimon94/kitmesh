package main

import (
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	mcplib "github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestWindowScopesAndMCP(t *testing.T) {
	loc := testkit.New(t)
	long := strings.Repeat("很长的项目名称", 6)
	write := func(root, name string) {
		testkit.Write(t, filepath.Join(root, ".agents/skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: 同一关键词\n---\n")
	}
	write(loc.Home, "personal-note")
	a := app.Open(loc)
	for name, skill := range map[string]string{"Atlas": "atlas-note", long: "long-note"} {
		root := filepath.Join(loc.Home, name)
		write(root, skill)
		if err := a.AddProject(root); err != nil {
			t.Fatal(err)
		}
	}
	var popupMotion uimotion.Spec
	view := ui.NewTester(func() {
		popupMotion = uimotion.Dropdown.Spec()
		windowContent(a, loc, newWindowState(a), ui.NewSignal(false))
	}, 860, 640)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	expect := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if _, ok := view.AccessNamed(label); !ok {
				t.Fatal(label, view.Texts())
			}
		}
	}
	const total = "搜索 3 个技能"
	const all = "范围：全部项目"
	const personal = "范围：个人"
	project := "范围：" + long
	expect(personal, total)
	anchor, _ := view.AccessNamed(personal)
	search, _ := view.AccessNamed(total)
	filter, _ := view.AccessNamed("全部")
	if search.Bounds.X != anchor.Bounds.X+104 || filter.Bounds.X != search.Bounds.X+248 {
		t.Fatal(anchor.Bounds, search.Bounds, filter.Bounds)
	}
	click(personal)
	expect("个人 · 1 个技能", "全部项目 · 2 个技能")
	view.Advance(popupMotion.Enter)
	popup, ok := view.AccessByRole(ui.RolePopup, "")
	if !ok || popup.Bounds.X != anchor.Bounds.X || popup.Bounds.Y != anchor.Bounds.Y+31 || popup.Bounds.W != 250 || popup.Bounds.H != 196 {
		t.Fatal(anchor.Bounds, popup.Bounds)
	}
	first, _ := view.AccessByRole(ui.RoleButton, "个人 · 1 个技能")
	if first.Bounds.X != anchor.Bounds.X+5 || first.Bounds.Y != anchor.Bounds.Y+37 || first.Bounds.W != 240 || !first.Selected {
		t.Fatal(anchor.Bounds, first)
	}
	for _, text := range []string{"1 个技能", "2 个技能", filepath.Join("~", "Atlas"), filepath.Join("~", long)} {
		if !view.HasExactText(text) {
			t.Fatal(text, view.Texts())
		}
	}
	click("全部项目 · 2 个技能")
	expect(all, total, "Atlas　1 个技能", long+"　1 个技能")
	expect(filepath.Join("~", "Atlas") + " · 文件留在项目里，用法只在你的电脑上生效")
	click(all)
	click(long + " · 1 个技能")
	expect(project, total, "全部", "可更新", long+"　1 个技能")
	picker, _ := view.AccessNamed(project)
	if picker.Bounds.W != 96 || picker.Bounds.H != 28 || picker.Description != long+"\n"+filepath.Join(loc.Home, long) || view.HasExactText("Atlas　1 个技能") {
		t.Fatal(picker, view.Texts())
	}
	click("可更新")
	expect("当前没有可更新的技能。")
	click("全部")
	click(total)
	view.Type("同一关键词")
	view.Frame()
	expect("Atlas　1 个技能", long+"　1 个技能", "本机个人技能")
	click("MCP")
	expect("重新核对", "添加服务器", "搜索 0 个服务器")
	view.UseScreenReader()
	click("重新核对")
	// 刷新保留旧列表。旧空态也可能可见，等本次刷新实际完成。
	waitWindow(t, view, "MCP 刷新结果", func() bool { return slices.Contains(view.Announcements(), "MCP 资源库已刷新。") })
	click("添加服务器")
	expect("新的 MCP 服务器", "从已有配置导入")
	click("名称")
	view.Type("local-test")
	click("命令")
	view.Type("local-command")
	click("添加")
	waitWindowLabel(t, view, "编辑 local-test")
	expect("搜索 1 个服务器", "编辑 local-test")
	view.Key(ui.Cmd, ui.KeyF)
	view.Frame()
	view.Type("missing")
	view.Frame()
	expect("没有匹配的服务器。", "搜索 1 个服务器")
	view.Key(0, ui.KeyEscape)
	view.Frame()
	expect("编辑 local-test")
	for _, label := range []string{project, "全部", "可更新", total} {
		if _, ok := view.AccessNamed(label); ok {
			t.Fatal(label, view.Texts())
		}
	}
	click("SKILL")
	expect(project, total, "Atlas　1 个技能", long+"　1 个技能")
	if field, _ := view.AccessNamed(total); field.Value != "同一关键词" {
		t.Fatal(field)
	}
	click(total)
	view.Key(0, ui.KeyEscape)
	view.Frame()
	click(project)
	expect("管理项目文件夹…")
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if item, _ := view.AccessNamed(project); item.Expanded || view.HasExactText("管理项目文件夹…") {
		t.Fatal("Escape 未关闭范围菜单", view.Texts())
	}
	click(project)
	click("个人 · 1 个技能")
	expect(personal, total)
	click(personal)
	click("管理项目文件夹…")
	expect("项目文件夹", "完成")
	click("完成")
	expect(personal, total)
}

func TestDarkWindowTabs(t *testing.T) {
	a := app.Open(testkit.New(t))
	var slide uimotion.Spec
	view := ui.NewTester(func() {
		slide = uimotion.Segment.Spec()
		setTheme()
		toolbar(a, newWindowState(a), ui.NewSignal(false))
	}, 860, 52)
	defer view.Close()
	view.SetWindowActive(false)
	view.Frame()
	background := func(label string) [3]uint8 {
		t.Helper()
		item, ok := view.AccessNamed(label)
		if !ok {
			t.Fatal(label, view.Texts())
		}
		r := item.Bounds
		pixel := view.Image().RGBAAt(int(r.X+6), int(r.Y+4))
		return [3]uint8{pixel.R, pixel.G, pixel.B}
	}
	if got := background("SKILL"); got != [3]uint8{255, 255, 255} {
		t.Fatalf("浅色选中底色 %v", got)
	}
	view.SetDark(true)
	view.Frame()
	want := background("全部")
	for _, label := range []string{"SKILL", "MCP"} {
		if label == "MCP" {
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			view.Advance(slide.Enter)
		}
		if got := background(label); got != want {
			t.Fatalf("%s 选中底色 %v，全部选中底色 %v", label, got, want)
		}
	}
}

func waitWindowLabel(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	waitWindow(t, view, label, func() bool { _, ok := view.AccessNamed(label); return ok })
}
func waitWindow(t *testing.T, view *ui.Tester, label string, ready func() bool) {
	t.Helper()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		view.Frame()
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal(label, view.Texts())
}

func TestWillQuitWaitsForMCPSave(t *testing.T) {
	loc := testkit.New(t)
	a := app.Open(loc)
	state := newWindowState(a)
	state.tab.Set(1)
	view := ui.NewTester(func() { windowContent(a, loc, state, ui.NewSignal(false)) }, 860, 640)
	defer view.Close()
	waitWindowLabel(t, view, "还没有服务器。点「添加」配置本地命令或远程地址。")
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
	}
	click("添加服务器")
	view.Frame()
	click("名称")
	view.Type("local-test")
	click("命令")
	view.Type("local-command --read-only")
	view.Frame()
	click("添加")
	// 保存后不再驱动界面帧，退出必须等到磁盘可独立读回完整定义。
	onWillQuit(a, state, nil)(&mygo.QuitEvent{})
	disk, err := mcplib.New(loc, projection.New(loc)).Read()
	if err != nil || len(disk.Entries) != 1 || disk.Pending != nil {
		t.Fatal(disk, err)
	}
	server := disk.Entries[0].Server
	stdio, ok := server.Link.(definition.Stdio)
	if !ok || server.Name != "local-test" || stdio.Command != "local-command" || !slices.Equal(stdio.Args, []string{"--read-only"}) {
		t.Fatal(server)
	}
}

func TestToolbarFilters(t *testing.T) {
	loc := testkit.New(t)
	testkit.SourceHosts(t, loc, "codex", "claude")
	for name, root := range map[string]string{"codex": ".agents", "claude": ".claude"} {
		testkit.Write(t, filepath.Join(loc.Home, root, "skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: 同一关键词\n---\n"+name+"正文")
	}
	a := installAlpha(t, loc, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Claude: p.Indexed})
	before := string(registryBytes(t, loc))
	view := ui.NewTester(func() { setTheme(); windowContent(a, loc, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer view.Close()
	click := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if err := view.Click(label); err != nil {
				t.Fatal(label, err, view.Texts())
			}
			view.Advance(time.Second)
		}
	}
	bounds := func(label string) ui.Rect {
		t.Helper()
		x, ok := view.AccessNamed(label)
		if !ok {
			t.Fatal(label, view.Texts())
		}
		return x.Bounds
	}
	escape := func() { view.Key(0, ui.KeyEscape); view.Advance(time.Second) }
	const search = "搜索 3 个技能"
	click(search)
	view.Type("关键词")
	view.Frame()
	for _, dark := range []bool{false, true} {
		if dark {
			view.Resize(1100, 720)
		}
		view.SetDark(dark)
		view.Frame()
		refresh, add := bounds("检查更新"), bounds("添加")
		click("筛选", "来源", "本机个人技能", "宿主", "Codex", "状态", "已安装")
		escape()
		if bounds(search).W != 240 || bounds("检查更新") != refresh || bounds("添加") != add || view.HasExactText("claude") {
			t.Fatal(bounds(search), refresh, add, view.Texts())
		}
		bounds("筛选 3")
		click("codex　同一关键词")
		if r := a.Model().Reader; r == nil || r.Path != filepath.Join(loc.Home, ".agents/skills/codex/SKILL.md") || !strings.Contains(r.Text, "codex正文") || r.Err != nil || len(r.Installations) != 1 || !slices.Equal(r.Installations[0].Hosts, []p.Host{p.Codex, p.Pi, p.Antigravity}) {
			t.Fatal(r)
		}
		click("关闭", "MCP")
		if bounds("重新核对") != refresh || bounds("添加服务器") != add {
			t.Fatal(refresh, bounds("重新核对"), add, bounds("添加服务器"))
		}
		click("SKILL", "筛选 3", "状态", "未安装")
		escape()
		bounds("claude　同一关键词")
		if view.HasExactText("codex") {
			t.Fatal(view.Texts())
		}
		click("可更新")
		bounds("没有符合筛选条件的技能。")
		click("清除筛选")
		bounds("可更新")
		if q, _ := view.AccessNamed(search); q.Value != "关键词" || !view.HasExactText("没有找到“关键词”。") {
			t.Fatal(q, view.Texts())
		}
		click("全部")
		bounds("codex　同一关键词")
		bounds("claude　同一关键词")
	}

	click(search)
	escape()
	click("筛选", "状态", "按需搜索")
	escape()
	bounds("alpha 档位 各不相同")
	click("筛选 1", "宿主", "Codex")
	escape()
	bounds("没有符合筛选条件的技能。")
	click("筛选 2", "状态", "常驻自动")
	escape()
	bounds("alpha 档位 各不相同")
	click("筛选 2", "状态", "停用")
	escape()
	bounds("没有符合筛选条件的技能。")
	if string(registryBytes(t, loc)) != before {
		t.Fatal("筛选改变了登记")
	}
}

func TestAppRouteStartup(t *testing.T) {
	for _, name := range []string{"enabled", "disabled"} {
		t.Run(name, func(t *testing.T) {
			loc := testkit.New(t)
			t.Setenv("HOME", loc.Home)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("PI_CODING_AGENT_DIR", "")
			lib := mcplib.New(loc, projection.New(loc))
			before, err := lib.Read()
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := ln.Addr().String()
			route := before.Route
			route.On = name == "enabled"
			route.Port = ln.Addr().(*net.TCPAddr).Port
			ln.Close()
			if _, err := lib.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &before.Route, Route: route}); err != nil {
				t.Fatal(err)
			}

			a, state := startApp(loc)
			quit := onWillQuit(a, state, nil)
			func() {
				defer quit(&mygo.QuitEvent{})
				if state.tab.Get() != 0 {
					t.Fatal("启动时未停在技能页")
				}
				// 后台读取登记期间持续探测，避免把尚未启动误判为未启用。
				for end := time.Now().Add(time.Second); time.Now().Before(end); {
					conn, err := net.DialTimeout("tcp4", addr, 100*time.Millisecond)
					if err == nil {
						conn.Close()
						if !route.On {
							t.Fatal("未启用的共享路由已监听")
						}
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				if route.On {
					t.Fatal("停在技能页时无法连接已启用的共享路由")
				}
			}()
			if conn, err := net.DialTimeout("tcp4", addr, 100*time.Millisecond); err == nil {
				conn.Close()
				t.Fatal("退出后共享路由仍可连接")
			}
		})
	}
}
