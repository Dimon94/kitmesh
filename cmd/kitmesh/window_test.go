package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/testkit"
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
	view := ui.NewTester(func() {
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
	click(personal)
	expect("个人 · 1 个技能", "全部项目 · 2 个技能")
	click("全部项目 · 2 个技能")
	expect(all, total, "Atlas　1 个技能", long+"　1 个技能")
	click(all)
	click(long + " · 1 个技能")
	expect(project, total, "全部", "可更新", long+"　1 个技能")
	picker, _ := view.AccessNamed(project)
	if picker.Bounds.W != 132 || picker.Bounds.H != 28 || picker.Description != long+"\n"+filepath.Join(loc.Home, long) || view.HasExactText("Atlas　1 个技能") {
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
	expect("重新核对", "添加服务器", "0 台")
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
