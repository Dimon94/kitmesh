package readmodel_test

import (
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

// A4：同源两份检出都在目录中时，只有登记的检出根继承个人主张，另一份按物理目标保持未选。
func TestSurfaceCheckoutTargetA4(t *testing.T) {
	id := p.SkillID{Source: "example.invalid/Demo/Exposure", RelativeDir: "demo"}
	main, linked := p.CanonicalPath("/src/main"), p.CanonicalPath("/src/linked")
	catalog := p.Catalog{Checkouts: []p.Checkout{{Source: id.Source, Root: main}, {Source: id.Source, Root: linked}}}
	facts := readmodel.SurfaceFacts{
		Records: p.Records{
			Managed: []p.ManagedSkill{{ID: id, CheckoutRoot: main, DirectorySlug: "demo"}},
			Claims:  []p.Claim{{ID: id, Host: p.Codex, Level: p.Indexed}},
		},
		Profiles: []p.Profile{{Host: p.Codex}},
	}
	want := map[p.CanonicalPath]p.ExposureLevel{"/src/main/demo": p.Indexed, "/src/linked/demo": p.Unselected}
	r := readmodel.Surface(catalog, p.SurfaceScope{}, facts, nil)
	if len(r.Paths) != len(want) {
		t.Fatalf("应分列两份检出：%+v", r.Paths)
	}
	for _, path := range r.Paths {
		if got := path.Hosts[0].Expected; got != want[path.Location.Dir] {
			t.Fatalf("%s 期望 %q，实际 %q", path.Location.Dir, want[path.Location.Dir], got)
		}
	}
}

// 只有技能根下第一级目录名忽略大小写，根路径和更深层按原样比较。
func TestSurfaceEntryUnreadFoldsOnlyEntryName(t *testing.T) {
	for path, want := range map[string]bool{
		"/home/.claude/skills/Alpha":        true,
		"/home/.claude/skills/Alpha/marker": true,
		"/home/.claude/skills/Alpha-2":      false,
		"/home/.Claude/skills":              false,
		"/home/.Claude/skills/alpha":        false,
		"/home/.claude/skills/nested/alpha": false,
	} {
		row := p.Row{Dir: "/src/alpha", Name: "alpha"}
		catalog := p.Catalog{Skills: []p.Skill{{Row: row}}, Installations: []p.Installation{{Dir: row.Dir, Hosts: []p.Host{p.Codex}}}}
		report := readmodel.SurfaceReport{Scope: p.SurfaceScope{Host: p.Claude}}
		d := readmodel.DescribeSurface(row, catalog, report, nil, readmodel.EntryPlaces{
			Roots: []string{"/home/.claude/skills"}, Name: "alpha", Issues: []p.Issue{{Path: path, Reason: "读不到"}},
		})
		if d.EntryUnread != want || len(d.Unread) == 1 != want || d.Problem != "" {
			t.Errorf("%s：EntryUnread %v，Unread %+v，Problem %q，应为 %v", path, d.EntryUnread, d.Unread, d.Problem, want)
		}
	}
}
