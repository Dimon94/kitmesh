package app

import (
	"path/filepath"
	"testing"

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
