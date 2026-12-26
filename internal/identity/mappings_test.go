package identity_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestBindableMappingLifecycle(t *testing.T) {
	a, b := p.SkillID{Source: "/repo", RelativeDir: "a"}, p.SkillID{Source: "/other"}
	first := p.Entry{Dir: "/one", AsFound: "/one", Hosts: []p.Host{p.Claude}, Fingerprint: "edited"}
	second := p.Entry{Dir: "/two", AsFound: "/two", Hosts: []p.Host{p.Codex}, Fingerprint: "original"}
	source := p.Entry{Dir: "/repo/a", WorktreeRoot: "/repo", Original: true}
	records := p.Records{Mappings: map[p.CanonicalPath]p.SkillID{second.Dir: a}}
	resolve := func(outcome p.ScanOutcome, target p.Entry, positions ...p.Entry) p.Catalog {
		scan := p.ScanResult{Outcome: outcome, Worktrees: []p.Worktree{{Root: target.WorktreeRoot}}, Entries: []p.Entry{
			second, target, {Dir: "/other", Original: true},
			{Dir: "/one", AsFound: "/alias", LinkTarget: "/one", Root: "/links", Hosts: []p.Host{p.Pi}},
			{Dir: "/managed", Projection: &p.Projection{ID: b, CheckoutRoot: "/missing"}},
		}}
		scan.Entries = append(scan.Entries, positions...)
		return identity.Resolve(scan, records, p.LocalEvidence{})
	}
	c := resolve(p.Complete, source, first)
	if len(c.BindableCopies) != 1 || c.BindableCopies[0].AsFound != "/one" || c.Mappings[second.Dir].State != p.Valid {
		t.Fatalf("只允许未登记的普通副本 %+v", c)
	}
	records.Mappings[first.Dir] = a
	check := func(c p.Catalog, state p.MappingState, reason string) {
		t.Helper()
		m := c.Mappings[first.Dir]
		if m.State != state || m.Target != a || !strings.Contains(m.Reason, reason) || len(c.BindableCopies) != 0 {
			t.Fatalf("原记录或可绑定位置错误 %+v %+v", c.Mappings, c.BindableCopies)
		}
		if state == p.Valid {
			row := skill(t, c, a).RowID
			var paths []string
			for _, i := range c.Installations {
				if i.RowID == row {
					paths = append(paths, i.AsFound)
				}
			}
			if !slices.Equal(paths, []string{"/one", "/two"}) {
				t.Fatalf("同一身份应有两处安装 %+v", c.Installations)
			}
		}
		t.Logf("%s → %+v", first.Dir, m)
	}
	check(resolve(p.Complete, source, first), p.Valid, "")
	check(resolve(p.Complete, source), p.Invalid, "安装路径")
	link := first
	link.Dir, link.LinkTarget = "/other", "/other"
	c = resolve(p.Complete, source, link)
	check(c, p.Invalid, "安装路径")
	actual := skill(t, c, b).RowID
	if !slices.ContainsFunc(c.Installations, func(i p.Installation) bool { return i.AsFound == "/one" && i.RowID == actual }) || c.Mappings[second.Dir].State != p.Valid {
		t.Fatalf("链接没有按实际目标归因或另一处映射失效 %+v", c)
	}
	check(resolve(p.Complete, source, first), p.Valid, "")
	check(resolve(p.Complete, p.Entry{Dir: "/repo/moved", WorktreeRoot: "/repo"}, first), p.Invalid, "相对路径")
	check(resolve(p.Complete, p.Entry{Dir: "/moved/a", WorktreeRoot: "/moved"}, first), p.Invalid, "恢复来源")
	check(resolve(p.Complete, source, first), p.Valid, "")
	check(resolve(p.Partial, source, first), p.Unverified, "")
	delete(records.Mappings, first.Dir)
	c = resolve(p.Complete, source, first)
	if len(c.BindableCopies) != 1 || c.BindableCopies[0].Dir != first.Dir || c.Mappings[second.Dir].State != p.Valid {
		t.Fatalf("重扫恢复了已移除的映射或丢失另一处 %+v", c)
	}
	records.Mappings[first.Dir] = b
	c = resolve(p.Complete, source, first)
	if c.Mappings[first.Dir] != (p.MappingResult{Target: b, State: p.Valid}) || c.Mappings[second.Dir] != (p.MappingResult{Target: a, State: p.Valid}) {
		t.Fatalf("改绑串位 %+v", c.Mappings)
	}
}

func TestBindableProjectAndTakeover(t *testing.T) {
	copyID := p.SkillID{Source: "/taken"}
	scan := p.ScanResult{Outcome: p.Complete, Entries: []p.Entry{
		{Dir: "/taken", Name: "release", Original: true},
		{Dir: "/library", Root: "/shared", LinkTarget: "/library", Hosts: []p.Host{p.Codex, p.Pi}},
		{Dir: "/project/source", Workspace: "/project", Name: "release"},
		{Dir: "/project/release", Workspace: "/project", Hosts: []p.Host{p.Claude}, Name: "release"},
	}}
	history := p.Upstream{Repository: "Fixture/Tools", File: "gone/SKILL.md", Historical: true, MatchesContent: true}
	evidence := p.LocalEvidence{
		Completed: []p.Takeover{{Original: "/library", Copy: "/taken", ID: copyID}},
		History:   map[p.CanonicalPath][]p.Upstream{"/taken": {history}},
	}
	c := identity.Resolve(scan, p.Records{}, evidence)
	if len(c.BindableCopies) != 1 || c.BindableCopies[0].Workspace != "/project" || c.BindableCopies[0].Dir != "/project/release" {
		t.Fatalf("接管入口或纯源码进入了可选安装 %+v", c)
	}
	records := p.Records{Mappings: map[p.CanonicalPath]p.SkillID{"/project/release": copyID}}
	c = identity.Resolve(scan, records, evidence)
	if len(c.BindableCopies) != 0 || len(c.Skills) != 2 || len(c.Installations) != 2 || c.Skills[0].Upstream == nil || *c.Skills[0].Upstream != history ||
		c.Skills[1].ID != copyID || c.Skills[1].Dir != "/project/release" || c.Skills[1].Workspace != "/project" {
		t.Fatalf("项目实际位置、共享入口或历史关联错误 %+v", c)
	}
}
