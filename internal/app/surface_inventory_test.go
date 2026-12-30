package app_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func inventoryPath(t *testing.T, r readmodel.SurfaceReport, dir string) readmodel.SurfacePath {
	t.Helper()
	var matches []readmodel.SurfacePath
	for _, path := range r.Paths {
		if string(path.Location.Dir) == dir {
			matches = append(matches, path)
		}
	}
	if len(matches) != 1 {
		t.Fatalf("%s 应只列一次，得到 %d", dir, len(matches))
	}
	return matches[0]
}

func TestSurfaceInventoryS1S4(t *testing.T) {
	x := testkit.NewExposure(t)
	l := x.Locations
	project := filepath.Join(l.Home, "project")
	other := filepath.Join(l.Home, "other")
	install := func(root, slug, name string) string {
		dir := filepath.Join(root, ".claude", "skills", slug)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill(name))
		return dir
	}
	one := install(l.Home, "one", "DEMO")
	two := install(l.Home, "two", "demo")
	if err := os.Symlink(one, filepath.Join(filepath.Dir(one), "alias")); err != nil {
		t.Fatal(err)
	}
	cand := install(project, "three", "Demo")
	install(other, "four", "demo")
	if err := os.Remove(filepath.Join(l.Home, "bin", "pi")); err != nil {
		t.Fatal(err)
	}
	a := surfaceOpen(t, x, project, other)
	before := disk(t, l)
	a.Search("unrelated")
	a.InspectSurface(p.SurfaceScope{Host: p.Claude})
	r := a.Model().Inspection.Report
	shared := inventoryPath(t, r, filepath.Join(string(x.Main.Root), "shared"))
	if len(shared.Readers) != 3 || !slices.ContainsFunc(shared.Routes, func(v readmodel.SurfaceRoute) bool {
		return v.Host == p.Pi && v.Path == x.Shared && v.Kind == p.ReachReader && !v.Installed && v.Blocked != nil
	}) {
		t.Fatalf("共享读者丢失 %+v", shared)
	}
	for _, dir := range []string{one, two} {
		if inventoryPath(t, r, dir).Name == "" {
			t.Fatal("遗漏独立入口名称")
		}
	}
	c := inventoryPath(t, r, cand)
	if len(c.Routes) != 1 || !c.Routes[0].Installed || c.Routes[0].Workspace != p.CanonicalPath(project) || c.Routes[0].Kind != p.ReachCandidate || c.Routes[0].Support.Limit == "" || len(c.Routes[0].Support.Levels) != 0 {
		t.Fatalf("候选范围或支持状态错误 %+v", c)
	}
	if len(r.Collisions) != 5 {
		t.Fatalf("个人歧义一对，两项目各两对遮蔽 %+v", r.Collisions)
	}
	a.InspectSurface(p.SurfaceScope{Workspace: p.CanonicalPath(project), Host: p.Claude})
	r = a.Model().Inspection.Report
	if len(r.Collisions) != 3 {
		t.Fatalf("未并列个人歧义与当前项目遮蔽 %+v", r.Collisions)
	}
	var ambiguity, shadow int
	for _, pair := range r.Collisions {
		if pair.Host != p.Claude || pair.First.Dir == pair.Second.Dir {
			t.Fatal(pair)
		}
		if pair.Shadows {
			shadow++
			if pair.Second.Dir != p.CanonicalPath(cand) || pair.First.Workspace != "" {
				t.Fatal(pair)
			}
		} else {
			ambiguity++
			if pair.Second.Workspace != "" {
				t.Fatal(pair)
			}
		}
	}
	if ambiguity != 1 || shadow != 2 {
		t.Fatal(r.Collisions)
	}
	if !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal("核对改动了登记、入口或 Git")
	}
}

func TestSurfaceResidueS8(t *testing.T) {
	x := testkit.NewExposure(t)
	l := x.Locations
	project := filepath.Join(l.Home, "project")
	testkit.Write(t, filepath.Join(project, ".claude/skills/demo/SKILL.md"), skill("demo"))
	source := filepath.Join(x.MainDir, "SKILL.md")
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(l.Home, ".codex", "skills")
	file := filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")
	testkit.Write(t, file, "name\tdescription\tskill_md_path\nx\ty\t"+source+"\nx\ty\t"+filepath.Join(root, "demo", "SKILL.md")+"\n")
	a := surfaceOpen(t, x, project)
	before := disk(t, l)
	a.InspectSurface(p.SurfaceScope{Host: p.Codex})
	h := inventoryPath(t, a.Model().Inspection.Report, x.MainDir).Residue
	if len(h) != 1 || h[0].Host != p.Codex || len(h[0].Rows) != 2 || h[0].Rows[0].Path != source || !h[0].Rows[1].Ambiguous {
		t.Fatalf("残留或歧义丢失 %+v", h)
	}
	a.InspectSurface(p.SurfaceScope{Host: p.Pi})
	h = inventoryPath(t, a.Model().Inspection.Report, x.MainDir).Residue
	if len(h) != 1 || h[0].Host != p.Pi || len(h[0].Gaps) == 0 {
		t.Fatalf("缺口丢失 %+v", h)
	}
	a.InspectSurface(p.SurfaceScope{Workspace: p.CanonicalPath(project)})
	for _, path := range a.Model().Inspection.Report.Paths {
		if len(path.Residue) > 0 {
			t.Fatal("项目混入个人残留")
		}
	}
	if !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal("核对改动了登记、入口或 Git")
	}
}
