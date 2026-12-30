package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestInspectionLateResults(t *testing.T) {
	l := testkit.New(t)
	testkit.Write(t, filepath.Join(l.Home, ".agents/skills/demo/SKILL.md"), "---\nname: demo\ndescription: 示例\n---\n")
	a := Open(l)
	row := a.Model().Catalog.Unattributed[0]
	posted := make(chan func(), 4)
	a.post = func(fn func()) { posted <- fn }
	inspect := func(s p.SurfaceScope) func() {
		a.InspectSkill(row, s)
		if v := a.Model().Inspection; v == nil || !v.Loading || len(v.Report.Paths) != 0 || v.Antigravity != nil || len(v.samples) != 0 {
			t.Fatal("等待时仍发布旧证据", v)
		}
		return <-posted
	}
	initial := p.SurfaceScope{Host: p.Codex}
	inspect(initial)()
	a.ReviewSession(p.SessionObservation{Host: p.Codex, Session: "old"})
	old := inspect(p.SurfaceScope{Host: p.Pi})
	current := inspect(p.SurfaceScope{Host: p.Pi, Workspace: p.CanonicalPath(l.Home)})
	a.Search("demo")
	current()
	old()
	m := a.Model()
	if m.Query != "demo" || m.Inspection.Report.Scope.Workspace != p.CanonicalPath(l.Home) || len(m.Inspection.Report.Paths) != 0 {
		t.Fatal("迟到结果覆盖范围或查询", m.Query, m.Inspection)
	}
	for _, leave := range []func(){a.CloseInspection, a.WindowClosed} {
		late := inspect(initial)
		leave()
		late()
		if a.Model().Inspection != nil {
			t.Fatal("关闭后重新发布")
		}
	}
}

func TestInspectionRename(t *testing.T) {
	l := testkit.New(t)
	write := func(dir, name string) {
		testkit.Write(t, filepath.Join(l.Home, ".claude/skills", dir, "SKILL.md"), "---\nname: "+name+"\ndescription: "+dir+"\n---\n")
	}
	write("one", "alpha")
	a := Open(l)
	row := a.Model().Catalog.Unattributed[0]
	scope := p.SurfaceScope{Host: p.Claude}
	a.InspectSkill(row, scope)
	write("one", "beta")
	write("two", "beta")
	a.InspectSkill(row, scope)
	d := a.Model().Inspection.Detail
	if d.Command != "/beta" || len(d.Entries) != 1 || d.Entries[0].Dir != row.Dir || len(d.Conflicts) != 1 || filepath.Base(string(d.Conflicts[0].Dir)) != "two" {
		t.Fatalf("改名后重查应仍选 one，且仅与 two 冲突。命令 %q，入口 %v，冲突 %v", d.Command, d.Entries, d.Conflicts)
	}
}

func TestProjectInspectionReadbackLateResult(t *testing.T) {
	l := testkit.New(t)
	aPath, bPath := filepath.Join(l.Home, "a"), filepath.Join(l.Home, "b")
	a := Open(l)
	for _, root := range []string{aPath, bPath} {
		testkit.Write(t, filepath.Join(root, ".codex/skills/beta/SKILL.md"), "---\nname: beta\ndescription: 示例\n---\n")
		if err := a.AddProject(root); err != nil {
			t.Fatal(err)
		}
	}
	var row p.Row
	for _, entry := range a.Model().Catalog.Unattributed {
		if entry.Workspace == p.CanonicalPath(aPath) {
			row = entry
			break
		}
	}
	if row.RowID == "" {
		t.Fatal("未找到 A 的 beta")
	}
	scopeA := p.SurfaceScope{Workspace: row.Workspace, Host: p.Codex}
	scopeB := p.SurfaceScope{Workspace: p.CanonicalPath(bPath), Host: p.Codex}
	config := filepath.Join(l.Home, ".codex/config.toml")
	testkit.Write(t, config, fmt.Sprintf("[[skills.config]]\npath = %q\nenabled = false\n", filepath.Join(string(row.Dir), "SKILL.md")))
	posted := make(chan func(), 2)
	a.post = func(fn func()) { posted <- fn }
	next := func() func() {
		t.Helper()
		select {
		case fn := <-posted:
			return fn
		case <-time.After(5 * time.Second):
			t.Fatal("读回未到达投递点")
			return nil
		}
	}

	a.InspectSkill(row, scopeA)
	late := next()
	a.InspectSkill(row, scopeB)
	if v := a.Model().Inspection; !v.Loading || v.Detail.Host.ProjectUse != nil {
		t.Fatalf("切换工作区后仍有旧证据：%+v", v)
	}
	next()()
	late()
	if v := a.Model().Inspection; v.Report.Scope != scopeB || v.Detail.Host.ProjectUse != nil {
		t.Fatalf("同名项目入口借用了 A 的状态：%+v", v.Detail)
	}
	if u, _ := a.Model().ProjectUse(scopeA.Workspace, row.Dir, p.Codex); u.Level != p.Direct {
		t.Fatalf("迟到读回修改了 A 行：%+v", u)
	}

	a.InspectSkill(row, scopeA)
	next()()
	assertShared := func(want p.ExposureLevel, reason string) {
		t.Helper()
		m := a.Model()
		u, ok := m.ProjectUse(scopeA.Workspace, row.Dir, p.Codex)
		got := m.Inspection.Detail.Host.ProjectUse
		if !ok || got == nil || *got != u || u.Level != want || u.Gap.Reason != reason {
			t.Fatalf("项目行和使用检查的事实不一致：%+v %+v", u, got)
		}
	}
	assertShared(p.Disabled, "")
	testkit.Write(t, config, "[破损")
	a.InspectSkill(row, scopeA)
	next()()
	assertShared(p.Unselected, "项目配置不可解析")
}
