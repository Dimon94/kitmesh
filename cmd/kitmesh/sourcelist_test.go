package main

import (
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestSingleProjectSearchDisclosure(t *testing.T) {
	loc := testkit.New(t)
	root := filepath.Join(loc.Home, "Handbook")
	testkit.Write(t, filepath.Join(root, ".agents/skills/release/SKILL.md"), "---\nname: release\ndescription: 为文档站整理版本说明\n---\n")
	a := app.Open(loc)
	if err := a.AddProject(root); err != nil {
		t.Fatal(err)
	}
	a.SelectScope(app.Projects)
	view := ui.NewTester(func() { library(a, newWindowState(a), exposureDialog(a)) }, 860, 640)
	defer view.Close()
	if err := view.Click("收起 Handbook"); err != nil {
		t.Fatal(err)
	}
	check := func(visible bool) {
		t.Helper()
		view.Frame()
		if _, ok := view.AccessNamed("release　为文档站整理版本说明"); ok != visible {
			t.Fatalf("搜索 %q，期望技能行可见=%t，实际列表 %v", a.Model().Query, visible, view.Texts())
		}
	}
	check(false)
	a.Search("rEleASe")
	check(true)
	a.Search("")
	check(false)
}
