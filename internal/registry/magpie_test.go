package registry_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func receipt(l p.Locations, scope p.ExitScope, slug string) p.Withdrawal {
	w := p.Withdrawal{Verified: scope.Entries(discovery.Roots(l.Home), slug)}
	for _, entry := range w.Verified {
		w.Missing = append(w.Missing, entry.Path)
	}
	return w
}

func TestMagpieS3S7S14(t *testing.T) {
	x := testkit.NewMagpie(t)
	l := x.Locations
	r := registry.New(l)
	before := load(t, r)
	active := before.Managed[0].ID
	opts, err := r.MagpieOptions(active)
	if err != nil || len(opts) != 2 || opts[0].Repository != "first/tools" || opts[1].File != "sample/SKILL.md" {
		t.Fatal(opts, err)
	}
	first, second := before.Originals[0], before.Originals[1]
	targets := map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}
	commit(t, r, registry.RegisterOriginals([]p.Registration{localInstall(first, targets)}))
	if got := reopen(t, l); len(got.Claims) != 2 || got.Claims[0] != before.Claims[0] {
		t.Fatal(got)
	}
	for i := range opts {
		o := &opts[i]
		o.Upstream = &p.Upstream{Repository: o.Repository, File: o.File, Revision: strings.Repeat("a", 40), Historical: true, MatchesContent: i == 0}
	}
	for _, o := range []p.Original{second, first} {
		commit(t, r, registry.SelectMagpieSource(active, localInstall(o, targets), opts))
		r = registry.New(l)
		got := load(t, r)
		active = id(string(o.Path))
		want := opts[0]
		if o.Path == second.Path {
			want = opts[1]
		}
		saved, err := r.MagpieOptions(active)
		if err != nil || !reflect.DeepEqual(saved, opts) || len(got.Managed) != 1 || got.Managed[0].ID != active || got.Managed[0].CheckoutRoot != o.Path || !reflect.DeepEqual(got.Managed[0].Upstream, want.Upstream) || !reflect.DeepEqual(got.Originals, before.Originals) {
			t.Fatal(got, saved, err)
		}
		claims := claimsOf(got, string(o.Path))
		if len(got.Claims) != 2 || claims[p.Codex].Level != p.Disabled || claims[p.Codex].PreviousLevel != p.ManualOnly || claims[p.Claude].Level != p.Indexed {
			t.Fatal(got.Claims)
		}
	}
	occupied := localInstall(second, targets)
	occupied.Install.Slug = "other"
	commit(t, r, registry.RegisterOriginals([]p.Registration{occupied}))
	prior := reopen(t, l)
	rejected(t, r, registry.SelectMagpieSource(active, localInstall(second, targets), opts), string(second.Path))
	if !reflect.DeepEqual(prior, reopen(t, l)) {
		t.Fatal("占位后替换了原登记")
	}
}

func TestMagpieS4S9S10S11S12(t *testing.T) {
	l := testkit.New(t)
	const old = `{"schemaVersion":1,` + common + `,"indexModes":{"pi":"cliTop5"}}`
	testkit.Write(t, registryPath(l), old)
	r := registry.New(l)
	before := load(t, r)
	makeItem := func(name string, targets map[p.Host]p.ExposureLevel) p.Registration {
		dir := filepath.Join(l.Home, "Originals", name)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
		return localInstall(originalAt(t, dir), targets)
	}
	alpha := makeItem("alpha", map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Pi: p.Indexed, p.Codex: p.Direct, p.Antigravity: p.Indexed})
	manual := makeItem("manual", map[p.Host]p.ExposureLevel{p.Claude: p.ManualOnly})
	add := registry.RegisterOriginals([]p.Registration{alpha, manual})
	commit(t, r, add)
	migrationCopies(t, l, old)
	r = registry.New(l)
	got := load(t, r)
	if len(got.Claims) != 5 || len(got.Managed) != 2 || len(got.Originals) != 2 || !reflect.DeepEqual(got.Mappings, before.Mappings) || !reflect.DeepEqual(got.Observations, before.Observations) || got.IndexModes[p.Pi] != "cliTop5" {
		t.Fatal(got)
	}
	for _, item := range []p.Registration{alpha, manual} {
		for host, level := range item.Install.Targets {
			if claimsOf(got, string(item.Original.Path))[host].Level != level {
				t.Fatal(got.Claims)
			}
		}
	}
	if !reflect.DeepEqual(commit(t, r, add), got) {
		t.Fatal("重复登记")
	}
	scope := p.ExitScope{ID: alpha.Install.ID, Release: true, Claims: got.Claims[:4]}
	w := receipt(l, scope, "alpha")
	undo := func(restored bool, result p.Withdrawal) registry.Change {
		return registry.FinishMagpieExit(scope, result, restored, []p.Original{alpha.Original})
	}
	rejected(t, r, undo(false, w), "原分发")
	rejected(t, r, undo(true, p.Withdrawal{}), "未核实")
	data, err := os.ReadFile(registryPath(l))
	if err != nil {
		t.Fatal(err)
	}
	external := string(data) + "\n"
	testkit.Write(t, registryPath(l), external)
	if _, err := r.Commit(undo(true, w)); !registry.CommitStateUnknown(err) {
		t.Fatal(err)
	}
	checkFile(t, registryPath(l), external)
	r = registry.New(l)
	if !reflect.DeepEqual(load(t, r), got) {
		t.Fatal("解除失败后丢失登记")
	}
	commit(t, r, undo(true, w))
	after := reopen(t, l)
	if len(after.Managed) != 1 || after.Managed[0].ID != manual.Install.ID || len(after.Claims) != 1 || after.Claims[0] != got.Claims[4] || !reflect.DeepEqual(after.Originals, []p.Original{manual.Original}) || !reflect.DeepEqual(after.ProjectRoots, before.ProjectRoots) {
		t.Fatal(after)
	}
	rejected(t, r, undo(true, w), "已解除")
	testkit.Write(t, filepath.Join(string(manual.Original.Path), "SKILL.md"), "手改")
	scope = p.ExitScope{ID: manual.Install.ID, Release: true, Claims: after.Claims}
	commit(t, r, registry.FinishMagpieExit(scope, receipt(l, scope, "manual"), true, nil))
	if !reflect.DeepEqual(reopen(t, l).Originals, after.Originals) {
		t.Fatal("丢失手改原件")
	}
}

func TestMagpieS4S12Partial(t *testing.T) {
	l, dir, _, _ := exposureHome(t)
	r := registry.New(l)
	before := load(t, r)
	item := localInstall(originalAt(t, dir), map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	got := commit(t, r, registry.RegisterOriginals([]p.Registration{item}))
	scope := p.ExitScope{ID: id(dir), Claims: got.Claims[len(before.Claims):]}
	commit(t, r, registry.FinishMagpieExit(scope, receipt(l, scope, "demo"), true, []p.Original{item.Original}))
	if !reflect.DeepEqual(before, reopen(t, l)) {
		t.Fatal("撤回新增槽时改动了原有关系")
	}
}

func TestMagpieS9LegacyProjection(t *testing.T) {
	x := testkit.NewMagpie(t)
	x.Checkpoint(t, p.PhaseProjectionInstalled)
	r := registry.New(x.Locations)
	before := load(t, r)
	dir := filepath.Join(filepath.Dir(x.Journal), "Originals", "manual")
	item := localInstall(originalAt(t, dir), map[p.Host]p.ExposureLevel{p.Claude: p.ManualOnly})
	option := p.MagpieOption{Name: "manual", Path: item.Original.Path, Directory: item.Original.Anchor, Repository: "owner/manual", File: "SKILL.md"}
	var got p.Records
	for range 2 {
		commit(t, r, registry.SelectMagpieSource(p.SkillID{}, item, []p.MagpieOption{option}))
		r = registry.New(x.Locations)
		got = load(t, r)
	}
	saved, err := r.MagpieOptions(item.Install.ID)
	if err != nil || !reflect.DeepEqual(saved, []p.MagpieOption{option}) {
		t.Fatal(saved, err)
	}
	if len(got.Claims) != 2 || got.Claims[0] != before.Claims[0] || got.Claims[1] != (p.Claim{ID: id(dir), Host: p.Claude, Level: p.ManualOnly}) || len(got.Managed) != 2 || got.Managed[1].Upstream != nil {
		t.Fatal(got)
	}
}
