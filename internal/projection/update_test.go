package projection_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestUpdateExistingS12S14(t *testing.T) {
	x := testkit.NewExposure(t)
	t.Setenv("HOME", x.Locations.Home)
	f := newFixture(t, x.Locations, x.Helper, "codex", "claude")
	ids := f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}, "alpha", "beta")
	set := p.SelectionSet{Operation: projection.UpdateExisting}
	for _, host := range []p.Host{p.Codex, p.Claude} {
		set.Items = append(set.Items, p.Selection{ID: ids[0], Host: host, Location: p.Location{Root: p.CanonicalPath(ids[0].Source)}})
	}
	preview := func() p.Impact {
		impact, err := f.projector.PreviewExposure(set, f.catalog(), f.records)
		if err != nil || len(impact.Targets) != 2 {
			t.Fatal(impact, err)
		}
		return impact
	}
	impact := preview()
	for _, id := range ids {
		file := filepath.Join(string(id.Source), "SKILL.md")
		testkit.Write(t, file, strings.Replace(read(t, file), "查找", "更新", 1))
	}
	first := f.projector.Reconcile(impact, f.records)
	if len(first) != 2 {
		t.Fatal(first)
	}
	var unchanged []func()
	for _, b := range first {
		verified(t, b)
		name := "catalog.tsv"
		if b.Target.Claim.Host == p.Claude {
			name = "index.json"
		}
		table := filepath.Join(b.Target.IndexPath, name)
		data := read(t, table)
		if !strings.Contains(data, "更新 alpha") || !strings.Contains(data, "查找 beta") || strings.Contains(data, "更新 beta") {
			t.Fatal(data)
		}
		unchanged = append(unchanged, frozen(t, table), frozen(t, filepath.Join(b.Target.Path, "SKILL.md")))
	}
	again := preview()
	for _, b := range f.projector.Reconcile(again, f.records) {
		verified(t, b)
	}
	for _, assert := range unchanged {
		assert()
	}
	body := filepath.Join(again.Targets[0].Path, "SKILL.md")
	testkit.Write(t, body, "手改")
	table := filepath.Join(again.Targets[1].IndexPath, "index.json")
	testkit.Write(t, table, `[{"name":"unknown","description":"外来","skill_md_path":"/other/SKILL.md"}]`)
	keep := frozen(t, table)
	result := f.projector.Reconcile(again, f.records)
	if result[0].Entry != p.VerificationFailed || read(t, body) != "手改" || result[1].Entry != p.Verified || result[1].Index != p.VerificationFailed {
		t.Fatal(result)
	}
	keep()
	if err := os.Remove(body); err != nil {
		t.Fatal(err)
	}
	f.projector.Reconcile(again, f.records)
	absent(t, body)
}

func TestUpdateSkippedGuidance(t *testing.T) {
	x := testkit.NewExposure(t)
	f := newFixture(t, x.Locations, x.Helper, "codex", "pi")
	id := f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed}, "alpha")[0]
	f.records = withLevel(f.records, p.Pi, p.Disabled)
	if err := os.RemoveAll(filepath.Join(x.Locations.Home, ".pi/agent/skills/alpha")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	set := p.SelectionSet{Operation: projection.UpdateExisting}
	for _, host := range []p.Host{p.Pi, p.Codex} {
		set.Items = append(set.Items, p.Selection{ID: id, Host: host, Location: p.Location{Root: p.CanonicalPath(id.Source)}})
	}
	impact, err := f.projector.PreviewExposure(set, f.catalog(), f.records)
	if err != nil || len(impact.Skipped) != 2 {
		t.Fatal(err, impact)
	}
	if s := impact.Skipped[0]; s.Path != "" || s.Reason != "已停用。" {
		t.Errorf("已停用项不应显示来源路径：%+v", s)
	}
	if s := impact.Skipped[1]; s.Path != filepath.Join(x.Locations.Home, ".codex/skills/alpha") || !strings.Contains(s.Reason, "无法核实") {
		t.Errorf("应保留未核实的宿主入口：%+v", s)
	}
}
