package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestSurfaceMenu(t *testing.T) {
	l := testkit.New(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, "claude", "codex")
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+filepath.Dir(git))
	root := filepath.Join(l.Home, "Atlas")
	other := filepath.Join(l.Home, "Other")
	dir := filepath.Join(l.Home, ".claude/skills/local")
	file := filepath.Join(dir, "SKILL.md")
	testkit.Write(t, file, "---\ndescription: 本机\n---\n")
	config := filepath.Join(l.Home, ".codex/config.toml")
	testkit.Write(t, config, "# config\n")
	a := app.Open(l)
	for _, r := range []string{root, other} {
		testkit.Write(t, filepath.Join(r, ".claude/skills/release/SKILL.md"), "---\nname: release\ndescription: 项目\n---\n")
		testkit.Repository(t, r, "")
		if err := a.AddProject(r); err != nil {
			t.Fatal(err)
		}
	}
	reg := filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json")
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := read(reg)
	status := testkit.Git(t, root, "status", "--porcelain")
	a.SelectScope(app.Personal)
	state := newWindowState(a)
	view := ui.NewTester(func() { setTheme(); library(a, state, exposureDialog(a)) }, 860, 640)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	has := func(s string) bool { return strings.Contains(strings.Join(view.Texts(), " "), s) }
	open := func(name string) {
		t.Helper()
		click("更多 " + name)
		click("使用位置")
		if !has("使用检查") {
			t.Fatal(view.Texts())
		}
	}
	a.Search("local")
	view.Frame()
	open("local")
	if !has("仅个人范围") || !has("实际名称未核实") {
		t.Fatal(view.Texts())
	}
	click("查看技术详情")
	if !has("未知") || !has("尚无独立新会话证据") {
		t.Fatal(view.Texts())
	}
	if err := os.Rename(file, file+".off"); err != nil {
		t.Fatal(err)
	}
	click("重查")
	if !has("无法定位原选择") {
		t.Fatal(view.Texts())
	}
	if err := os.Rename(file+".off", file); err != nil {
		t.Fatal(err)
	}
	click("重查")
	if !has("找到入口") {
		t.Fatal(view.Texts())
	}
	click("关闭")
	if a.Model().Inspection != nil || a.Model().Query != "local" || !view.Focused("更多 local") {
		t.Fatal("返回未保留搜索或焦点", view.Texts())
	}
	a.Search("")
	a.SelectScope(app.Projects)
	state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(root)})
	view.Frame()
	click("展开 release")
	open("release")
	if a.Model().Inspection.Report.Scope.Workspace != p.CanonicalPath(root) || !has("Atlas") {
		t.Fatal(view.Texts())
	}
	click("查看技术详情")
	if !has("项目工作区 · 候选尚未核实实际读取") || !has("Claude Code · 项目候选 · 已安装") || !has("不支持项目改档") || !has("全局设置按名称覆盖") || !has(filepath.Join(root, ".claude/skills/release")) || has("共享读者") || has("独立入口") {
		t.Fatal("当前项目候选或限制说明错误", view.Texts())
	}
	if has(other) || !has("复制命令") {
		t.Fatal(view.Texts())
	}
	click("复制命令")
	if view.Clipboard() != "/release" {
		t.Fatal(view.Clipboard())
	}
	click("选择 AI 宿主")
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if a.Model().Inspection.Report.Scope.Host != p.Codex || has("复制命令") || !has("尚未安装到 Codex") {
		t.Fatal("宿主未切换", view.Texts())
	}
	click("选择检查范围")
	view.Key(0, ui.KeyHome)
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if a.Model().Inspection.Report.Scope.Workspace != "" || has(filepath.Join(root, ".claude")) || has(other) || len(a.Model().Inspection.Detail.Entries) != 0 {
		t.Fatal("范围残留", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	_, expanded := view.AccessNamed("收起 release")
	if a.Model().Inspection != nil || !view.Focused("更多 release") || !expanded || state.scope.Peek().Project != p.CanonicalPath(root) {
		t.Fatal("返回未保留项目或焦点", view.Texts())
	}
	if read(reg) != before || read(config) != "# config\n" || testkit.Git(t, root, "status", "--porcelain") != status {
		t.Fatal("只读操作改变了登记、配置或 Git")
	}
}

func TestInspectionUnknownRuntime(t *testing.T) {
	l := testkit.New(t)
	testkit.Write(t, filepath.Join(l.Home, ".agents/skills/demo/SKILL.md"), "---\nname: demo\ndescription: 示例\n---\n")
	a := app.Open(l)
	a.InspectSkill(a.Model().Catalog.Unattributed[0], p.SurfaceScope{Host: p.Antigravity})
	view := ui.NewTester(func() { setTheme(); surfaceDialog(a) }, 860, 640)
	defer view.Close()
	if err := view.Click("查看技术详情"); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(l.Home, "sample.db")
	prompt := []byte("<skills>\n- other (x)\n</skills>")
	data := append([]byte{10, byte(len(prompt) + 2), 10, byte(len(prompt))}, prompt...)
	sql := fmt.Sprintf("CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY, data BLOB); CREATE TABLE steps(idx INTEGER PRIMARY KEY, metadata BLOB); INSERT INTO gen_metadata VALUES(1,X'%x');", data)
	if err := exec.Command("sqlite3", db, sql).Run(); err != nil {
		t.Fatal(err)
	}
	a.ObserveAntigravity(db, "")
	view.Frame()
	for _, text := range []string{"请求时间 未知", "个人短规则进入请求：否", "运行形态未知", "普通索引未列入技能段", "尚无独立新会话证据", "sample.db · 请求 1"} {
		if !strings.Contains(strings.Join(view.Texts(), " "), text) {
			t.Fatal(text, view.Texts())
		}
	}
	v := a.Model().Inspection
	if v.AntigravityRuntime != "" || v.Antigravity == nil || v.Antigravity.Issue != nil || v.Antigravity.Index != projection.IndexNotListed || v.Antigravity.Request != 1 || len(v.Report.Paths) == 0 {
		t.Fatal(v.Antigravity)
	}
	for _, cell := range v.Report.Paths[0].Hosts[0].Cells {
		if cell.Verdict != p.Unknown || cell.Reason == "" {
			t.Fatal(cell)
		}
	}
	a.InspectSurface(p.SurfaceScope{Host: p.Pi})
	if a.Model().Inspection.Antigravity != nil {
		t.Fatal("切换后保留了请求")
	}
}

func TestSurfaceRefresh(t *testing.T) {
	l := testkit.New(t)
	write := func(dir, name string) {
		testkit.Write(t, filepath.Join(l.Home, ".claude/skills", dir, "SKILL.md"), "---\nname: "+name+"\ndescription: "+dir+"\n---\n")
	}
	write("one", "alpha")
	posted := make(chan func(), 4)
	a := app.OpenWithPost(l, func(fn func()) { posted <- fn })
	state := newWindowState(a)
	view := ui.NewTester(func() { setTheme(); library(a, state, exposureDialog(a)) }, 860, 640)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	finish := func() {
		for a.Model().Inspection.Loading {
			(<-posted)()
			view.Frame()
		}
	}
	for len(a.Model().Catalog.Unattributed) == 0 {
		(<-posted)()
		view.Frame()
	}
	click("更多 alpha")
	click("使用位置")
	finish()
	click("复制命令")
	if view.Clipboard() != "/alpha" {
		t.Fatal(view.Clipboard())
	}
	write("one", "beta")
	for _, conflict := range []bool{true, false} {
		if conflict {
			write("two", "beta")
		} else {
			write("two", "other")
		}
		click("重查")
		pending := strings.Join(view.Texts(), " ")
		if !strings.Contains(pending, "当前状态") || !strings.Contains(pending, "技术详情") || strings.Contains(pending, "复制命令") || strings.Contains(pending, "/alpha") || strings.Contains(pending, "/beta") {
			t.Error("重查期间正文塌空或仍可复制旧命令")
		}
		finish()
		body := strings.Join(view.Texts(), " ")
		if !strings.Contains(body, "beta 使用检查") || strings.Contains(body, "检测到同名入口") != conflict || !strings.Contains(body, "/beta") {
			t.Errorf("改名后标题、冲突和命令不一致，预期冲突 %t，%s", conflict, body)
		}
		click("复制命令")
		if view.Clipboard() != "/beta" {
			t.Fatal(view.Clipboard())
		}
	}
}

func TestSurfaceRelatedPathsS4(t *testing.T) {
	for _, kind := range []string{".agents", ".claude"} {
		t.Run(kind, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "claude", "codex", "pi")
			atlas, other := filepath.Join(l.Home, "Atlas"), filepath.Join(l.Home, "Other")
			install := func(root, folder, slug string) string {
				dir := filepath.Join(root, folder, "skills", slug)
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: release\ndescription: "+filepath.Base(root)+slug+"\n---\n")
				return dir
			}
			personal := install(l.Home, kind, "release")
			project := install(atlas, kind, "release")
			sibling := install(other, kind, "release")
			var unrelated string
			if kind == ".agents" {
				unrelated = install(other, ".claude", "unrelated")
			}
			a := app.Open(l)
			for _, root := range []string{atlas, other} {
				if err := a.AddProject(root); err != nil {
					t.Fatal(err)
				}
			}
			before := string(registryBytes(t, l))
			a.SelectScope(app.Personal)
			state := newWindowState(a)
			view := ui.NewTester(func() { setTheme(); library(a, state, exposureDialog(a)) }, 860, 640)
			defer view.Close()
			click := func(labels ...string) {
				t.Helper()
				for _, label := range labels {
					if err := view.Click(label); err != nil {
						t.Fatal(err, view.Texts())
					}
					view.Frame()
				}
			}
			panel := func() string { _, text, _ := strings.Cut(strings.Join(view.Texts(), " "), "使用检查"); return text }
			if kind == ".agents" {
				click("更多 release", "使用位置", "查看技术详情")
				text := panel()
				if !strings.Contains(text, "入口 1 个") || !strings.Contains(text, personal) || !strings.Contains(text, project) || !strings.Contains(text, sibling) || strings.Contains(text, unrelated) || strings.Count(text, "· 项目候选 ·") != 6 || strings.Count(text, "· 共享读者 ·") != 3 {
					t.Fatal("项目候选缺失或混入当前入口", text)
				}
			} else {
				a.SelectScope(app.Projects)
				state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(atlas)})
				view.Frame()
				click("展开 release", "更多 release", "使用位置", "查看技术详情")
				check := func() {
					t.Helper()
					text := panel()
					_, shadow, _ := strings.Cut(text, "个人入口遮蔽项目入口")
					if !strings.Contains(shadow, personal) || !strings.Contains(shadow, project) || strings.Contains(text, sibling) {
						t.Fatal("遮蔽路径缺失或跨项目", text)
					}
				}
				check()
				second := install(atlas, kind, "second")
				click("重查")
				check()
				if text := panel(); !strings.Contains(text, "同范围歧义") || !strings.Contains(text, second) {
					t.Fatal("同范围冲突未与遮蔽并列", text)
				}
			}
			if string(registryBytes(t, l)) != before {
				t.Fatal("核对改变了登记")
			}
		})
	}
}
