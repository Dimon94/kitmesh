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
