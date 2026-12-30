package app_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func batch1InstallPersonal(t *testing.T, l p.Locations, name string, levels map[p.Host]p.ExposureLevel) (*app.App, p.Skill, p.Original) {
	t.Helper()
	dir := filepath.Join(l.Home, name)
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill(name))
	a := app.Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, levels)
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	m := a.Model()
	i := slices.IndexFunc(m.Catalog.Skills, func(s p.Skill) bool { return s.Dir == p.CanonicalPath(dir) })
	j := slices.IndexFunc(m.Records.Originals, func(o p.Original) bool { return o.Path == p.CanonicalPath(dir) })
	if i < 0 || j < 0 {
		t.Fatalf("安装后缺少个人原件：%s %+v %+v", dir, m.Catalog.Skills, m.Records.Originals)
	}
	return a, m.Catalog.Skills[i], m.Records.Originals[j]
}

func batch2Selection(t *testing.T, a *app.App, id p.SkillID, dir p.CanonicalPath, host p.Host, level p.ExposureLevel) p.Selection {
	t.Helper()
	m := a.Model()
	var row p.Row
	for _, s := range m.Catalog.Skills {
		if s.Workspace == "" && s.ID == id {
			row = s.Row
			break
		}
	}
	if row.RowID == "" {
		t.Fatalf("未找到技能行 id=%+v", id)
	}
	var orig p.Original
	for _, o := range m.Records.Originals {
		if o.Path == dir {
			orig = o
			break
		}
	}
	if orig.Path == "" {
		t.Fatalf("未找到原件登记 dir=%s", dir)
	}
	return p.Selection{
		Location: p.Location{RowID: row.RowID, Dir: row.Dir, DirectoryID: row.DirectoryID},
		ID:       id,
		Original: orig,
		Host:     host,
		Level:    level,
	}
}

func planScopedIndex(t *testing.T, a *app.App, items []p.Selection, count int) *app.ExposureConfirm {
	t.Helper()
	plan := a.PreviewExposurePlan("S6", items)
	if plan.ID == 0 || plan.Err != nil || len(plan.Impact.Targets) != count {
		t.Fatalf("目标披露不符，预期 %d 项：%+v", count, plan)
	}
	return plan
}

func exposureClaim(t *testing.T, a *app.App, item p.Selection, level p.ExposureLevel) {
	t.Helper()
	if !slices.ContainsFunc(a.Model().Records.Claims, func(c p.Claim) bool {
		return c.ID == item.ID && c.Host == item.Host && c.Level == level
	}) {
		t.Fatalf("%s 登记未保持在 %s", item.Host, level)
	}
}

func chmodPath(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func indexModeFixture(t *testing.T, mode p.IndexMode, host p.Host, initial p.ExposureLevel) (p.Locations, *app.App, p.Skill, p.Original, string) {
	t.Helper()
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "antigravity", "codex")
	table := "catalog.tsv"
	if mode == p.CLIIndex {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		helper := filepath.Join(filepath.Dir(exe), "kitmesh-skill-search")
		f, err := os.OpenFile(helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
		switch {
		case err == nil:
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(helper) })
		case !os.IsExist(err):
			t.Fatal(err)
		}
		reg := registry.New(l)
		if _, err := reg.Load(); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Commit(registry.SetIndexMode(host, mode)); err != nil {
			t.Fatal(err)
		}
		table = "index.json"
	}
	a, one, original := batch1InstallPersonal(t, l, "one", map[p.Host]p.ExposureLevel{host: initial})
	root := ".gemini/config/skills"
	if host == p.Codex {
		root = ".codex/skills"
	}
	return l, a, one, original, filepath.Join(l.Home, root, "kitmesh-skill-index", table)
}
