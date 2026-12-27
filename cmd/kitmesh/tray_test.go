package main

import (
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestTrayScopeDuringPartialProjectScan(t *testing.T) {
	l := testkit.New(t)
	const skill = "---\nname: release\ndescription: 发布说明\n---\n"
	testkit.Write(t, filepath.Join(l.Home, ".agents/skills/release/SKILL.md"), skill)
	testkit.Write(t, filepath.Join(l.Home, ".codex/config.toml"), "[projects.")
	a := app.Open(l)
	expect := func(want string) {
		t.Helper()
		status := trayMenu(a.Model(), nil, nil).Items()[0]
		if !status.Disabled || status.Label != want {
			t.Fatalf("托盘显示 %q，期望只读摘要 %q", status.Label, want)
		}
	}
	expect("个人 · 1 个技能")
	a.SelectScope(app.Projects)
	expect("扫描失败，请打开 KitMesh 查看详情")
	project := filepath.Join(l.Home, "Atlas")
	testkit.Write(t, filepath.Join(project, "draft/SKILL.md"), skill)
	if err := a.AddProject(project); err != nil {
		t.Fatal(err)
	}
	expect("1 个项目 · 1 个技能 · 扫描不完整")
	a.Search("release")
	expect("找到 2 个技能 · 扫描不完整")
}
