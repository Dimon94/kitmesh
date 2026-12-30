package projection_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestS8InspectResidue(t *testing.T) {
	r := newExposureRig(t)
	_, rb := r.apply(t, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	exposureVerified(t, rb)
	inspect := func() []projection.HostResidue { return r.projector.InspectResidue(r.records, r.records.Managed[0]) }
	if got := inspect(); len(got) != 0 {
		t.Fatalf("原件仍在却报残留 %+v", got)
	}
	source := filepath.Join(r.x.MainDir, "SKILL.md")
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	table := func(host p.Host, file string) string {
		return filepath.Join(filepath.Dir(entryOf(r, host)), "kitmesh-skill-index", file)
	}
	entry := func(host p.Host) string { return filepath.Join(entryOf(r, host), "SKILL.md") }
	codex := table(p.Codex, "catalog.tsv")
	claude := table(p.Claude, "index.json")
	pi := table(p.Pi, "catalog.tsv")
	testkit.Write(t, codex, read(t, codex)+"demo\tx\t"+filepath.Join(r.x.LinkedDir, "SKILL.md")+"\nother\ty\t"+source+"\nother\tz\t"+source+"\n")
	testkit.Write(t, claude, fmt.Sprintf(`[{"name":"demo","description":"x","skill_md_path":%q},{"name":"other","description":"y","skill_md_path":%q}]`, entry(p.Claude), source))
	testkit.Write(t, pi, "name\tdescription\tskill_md_path\ndemo\tx\t"+entry(p.Pi)+"\n")
	late := table(p.Pi, "index.json")
	testkit.Write(t, late, fmt.Sprintf(`[{"name":"demo","description":"x","skill_md_path":%q}]`, entry(p.Codex)))
	l := r.x.Locations
	home, config := snapshot(t, l.Home), snapshot(t, l.ConfigDir)
	got := map[p.Host]projection.HostResidue{}
	for _, h := range inspect() {
		got[h.Host] = h
	}
	for host, want := range map[p.Host][]projection.ResidueRow{
		p.Codex:       {{File: codex, Row: 1, Path: entry(p.Codex)}, {File: codex, Row: 3, Path: source}, {File: codex, Row: 4, Path: source}},
		p.Claude:      {{File: claude, Row: 1, Path: entry(p.Claude)}, {File: claude, Row: 2, Path: source}},
		p.Pi:          {{File: pi, Row: 1, Path: entry(p.Pi), Ambiguous: true}, {File: late, Row: 1, Path: entry(p.Codex)}},
		p.Antigravity: {{File: table(p.Antigravity, "catalog.tsv"), Row: 1, Path: entry(p.Antigravity)}},
	} {
		h := got[host]
		if !slices.Equal(h.Rows, want) || host != p.Pi && (h.Entry != entryOf(r, host) || len(h.Gaps) != 0) {
			t.Errorf("%s 残留不符 %+v", host, h)
		}
	}
	if got[p.Antigravity].Rule != filepath.Join(l.Home, ".gemini", "GEMINI.md") {
		t.Error("遗漏受管规则")
	}
	dir := filepath.Dir(codex)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	blocked := inspect()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, h := range blocked {
		if h.Host == p.Codex && !slices.ContainsFunc(h.Gaps, func(g p.Issue) bool { return g.Path == dir || g.Path == codex }) {
			t.Errorf("目录不可读却未报缺口 %+v", h)
		}
		if h.Host == p.Claude && !slices.Equal(h.Rows, got[p.Claude].Rows) {
			t.Error("不可读目录影响其他宿主")
		}
	}
	if !maps.Equal(home, snapshot(t, l.Home)) || !maps.Equal(config, snapshot(t, l.ConfigDir)) {
		t.Fatal("报告改动了宿主、登记或检出")
	}
}
