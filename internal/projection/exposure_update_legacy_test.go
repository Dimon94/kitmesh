package projection_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestS6UpdateRefusesLegacyTempPerHost(t *testing.T) {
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
	tmp := filepath.Join(x.Locations.Home, ".codex/skills/alpha/SKILL.md.kitmesh-new")
	testkit.Write(t, tmp, "USER")
	impact := preview()
	for _, id := range ids {
		file := filepath.Join(string(id.Source), "SKILL.md")
		testkit.Write(t, file, strings.Replace(read(t, file), "查找", "更新", 1))
	}
	first := f.projector.Reconcile(impact, f.records)
	if len(first) != 2 {
		t.Fatal(first)
	}
	for _, r := range first {
		body := read(t, filepath.Join(r.Target.Path, "SKILL.md"))
		updated := strings.Contains(body, "更新 alpha")
		if r.Target.Claim.Host == p.Codex {
			if updated || r.Entry == p.Verified || !slices.ContainsFunc(r.Issues, func(issue p.Issue) bool { return issue.Path == tmp }) {
				t.Errorf("旧暂存未阻断对应宿主：%+v", r)
			}
		} else if !updated || r.Entry != p.Verified {
			t.Errorf("其他宿主也被阻断：%+v", r)
		}
	}
	if b, e := os.ReadFile(tmp); e != nil || string(b) != "USER" {
		t.Fatal(e)
	}
}
