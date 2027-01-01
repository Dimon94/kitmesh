package projection_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func magpieSlot(t *testing.T, item p.Registration, host p.Host, old string) projection.MagpieSlot {
	d := p.Distribution{SkillName: p.DistributionID(item.Install.Slug), OriginalSourcePath: p.CanonicalPath(old), RelocatedSourcePath: item.Original.Path, DefaultLevel: item.Install.Targets[host], ManagedSourceKey: item.Install.ID.Source, ManagedRelativePath: new(""), Phase: p.PhaseCompleted}
	for _, h := range []p.Host{p.Codex, p.Claude, p.Pi, p.Antigravity} {
		if item.Install.Targets[h] != "" {
			d.RevokedHosts = append(d.RevokedHosts, h)
			d.OriginalAgents = append(d.OriginalAgents, string(h))
		}
	}
	digest, err := discovery.TargetDigest(item.Original.Path)
	if err != nil {
		t.Fatal(err)
	}
	d.OriginalContentSHA256 = digest
	d.RevokedAgentNames = d.OriginalAgents
	return projection.MagpieSlot{Distribution: d, Original: item.Original, Slug: item.Install.Slug, Host: host, Agents: []string{}}
}

func TestMagpieS4S10S11S16(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex", "claude", "pi", "antigravity")
	item := f.local("Originals/sample", original, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed, p.Pi: p.Indexed, p.Antigravity: p.Indexed})
	old := filepath.Join(l.Home, "library", "sample")
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	testkit.Write(t, rule, "个人内容\n")
	before := f.records
	f.commit(registry.RegisterOriginals([]p.Registration{item}))
	s := f.reopen()
	a := magpieSlot(t, item, p.Codex, old)
	stale := s.ReconcileMagpie(a, before)
	if !stale.RegistryUnknown || stale.Entry != p.VerificationFailed {
		t.Fatal(stale)
	}
	absent(t, stale.Target.Path, stale.Target.IndexPath)
	batch := p.Batch{BatchID: "undo", Status: p.BatchUndoing, Skills: []p.Distribution{a.Distribution}}
	var slots []projection.MagpieSlot
	var targets []p.InstallTarget
	for _, host := range a.RevokedHosts {
		a.Host = host
		slots = append(slots, a)
		target, err := s.PreviewMagpie(a, f.records)
		if err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target)
		if host == p.Antigravity {
			testkit.Write(t, target.IndexPath, "占位")
			r := s.ReconcileMagpie(a, f.records)
			if r.Entry != p.Verified || r.Index != p.VerificationFailed || r.Rule != p.VerificationFailed {
				t.Fatal(r)
			}
			equal(t, rule, "个人内容\n")
			check := frozen(t, filepath.Join(target.Path, "SKILL.md"))
			remove(t, target.IndexPath, rule)
			if err := os.Mkdir(rule, 0755); err != nil {
				t.Fatal(err)
			}
			r = s.ReconcileMagpie(a, f.records)
			if r.Entry != p.Verified || r.Index != p.Verified || r.Rule != p.VerificationFailed {
				t.Fatal(r)
			}
			remove(t, rule)
			testkit.Write(t, rule, "个人内容\n")
			verified(t, s.ReconcileMagpie(a, f.records))
			check()
		}
		verified(t, s.ReconcileMagpie(a, f.records))
		verified(t, s.InspectInstallation(target))
		entryFacts(t, target, string(item.Original.Path))
		catalogPaths(t, target, filepath.Join(target.Path, "SKILL.md"))
		resource := filepath.Join(target.Path, "resource.txt")
		equal(t, resource, "上游资源")
		info, err := os.Lstat(resource)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatal(resource, err)
		}
		t.Log(runtime.GOOS, resource, info.Mode())
	}
	scope := p.ExitScope{ID: item.Install.ID, Claims: f.records.Claims, Release: true}
	if err := os.CopyFS(old, os.DirFS(string(item.Original.Path))); err != nil {
		t.Fatal(err)
	}
	for i, a := range slots {
		if err := s.StageMagpie(batch, a); err != nil {
			t.Fatal(err)
		}
		absent(t, targets[i].Path)
		if a.Host == p.Antigravity {
			if err := os.CopyFS(targets[i].Path, os.DirFS(old)); err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, filepath.Join(targets[i].Path, ".magpie-library"), "copied from "+old+" by magpie, and copied again when it changes\n")
			digest, err := discovery.TargetDigest(p.CanonicalPath(targets[i].Path))
			if err != nil {
				t.Fatal(err)
			}
			slots[i].RestoredCopyDigest = digest
		} else {
			symlink(t, old, targets[i].Path)
		}
		slots[i].Agents = a.OriginalAgents
	}
	for _, slot := range slots {
		if slot.Host != p.Antigravity {
			continue
		}
		path := filepath.Join(l.Home, ".gemini", "config", "skills", slot.Slug, "SKILL.md")
		saved := read(t, path)
		testkit.Write(t, path, "用户后来内容")
		if w := s.WithdrawMagpie(batch, scope, slots); len(w.Failed) != 1 || w.Failed[0].Path != filepath.Dir(path) || len(w.Verified) != 0 {
			t.Fatal(w)
		}
		equal(t, path, "用户后来内容")
		testkit.Write(t, path, saved)
	}
	w := s.WithdrawMagpie(batch, scope, slots)
	if len(w.Failed) != 0 || len(w.Verified) != 4 {
		t.Fatal(w)
	}
	for _, target := range targets {
		if target.Claim.Host == p.Antigravity {
			equal(t, filepath.Join(target.Path, "resource.txt"), "上游资源")
		} else {
			linkTo(t, target.Path, old)
		}
		catalogPaths(t, target)
	}
	equal(t, rule, "个人内容\n")
	f.commit(registry.FinishMagpieExit(scope, w, true, nil))
	if len(f.load().Claims) != 0 {
		t.Fatal("仍有主张")
	}
}

func TestMagpieS3S9S11(t *testing.T) {
	x := testkit.NewMagpie(t)
	x.Checkpoint(t, p.PhaseProjectionInstalled)
	var b p.Batch
	if err := json.Unmarshal([]byte(read(t, x.Journal)), &b); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(x.Locations)
	f := &fixture{t: t, locations: x.Locations, registry: reg, projector: projection.New(x.Locations, "")}
	f.records = f.load()
	item := registration(t, string(b.Skills[0].RelocatedSourcePath), p.Checkout{}, map[p.Host]p.ExposureLevel{p.Claude: p.ManualOnly})
	a := projection.MagpieSlot{Distribution: b.Skills[0], Host: p.Claude, Slug: "manual", Original: item.Original, Agents: []string{"cursor"}}
	cursor := filepath.Join(filepath.Dir(x.Cursor), "manual")
	raw, err := os.Readlink(cursor)
	if err != nil {
		t.Fatal(err)
	}
	a.Retained = map[string]string{cursor: raw}
	s := f.projector
	target, err := s.PreviewMagpie(a, f.records)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(target.Path, ".kitmesh-managed.json")
	check := frozen(t, marker)
	verified(t, s.InspectInstallation(target))
	if r := s.ReconcileMagpie(a, f.records); r.Entry != p.VerificationFailed {
		t.Fatal(r)
	}
	check()
	f.commit(registry.RegisterOriginals([]p.Registration{item}))
	verified(t, f.reopen().ReconcileMagpie(a, f.records))
	absent(t, target.IndexPath)
	check()
	if err := s.StageMagpie(b, a); err == nil {
		t.Fatal("非撤销状态允许暂存")
	}
	b.Status = p.BatchUndoing
	wrong := a
	wrong.Host = p.Codex
	if err := s.StageMagpie(b, wrong); err == nil {
		t.Fatal("暂存了其他宿主")
	}
	saved := read(t, marker)
	testkit.Write(t, marker, strings.Replace(saved, `"host":"claude"`, `"host":"codex"`, 1))
	if err := s.StageMagpie(b, a); err == nil {
		t.Fatal("暂存了标记宿主不符的入口")
	}
	testkit.Write(t, marker, saved)
	check = frozen(t, marker)
	if err := s.StageMagpie(b, a); err != nil {
		t.Fatal(err)
	}
	absent(t, target.Path)
	s = projection.New(x.Locations, "")
	unknown := a
	unknown.Agents = nil
	if err := s.RestoreMagpie(b, unknown); err == nil {
		t.Fatal("名单未知时放回")
	}
	absent(t, target.Path)
	testkit.Write(t, target.Path, "占位")
	if err := s.RestoreMagpie(b, a); err == nil {
		t.Fatal("覆盖占位")
	}
	equal(t, target.Path, "占位")
	remove(t, target.Path)
	if err := s.RestoreMagpie(b, a); err != nil {
		t.Fatal(err)
	}
	check()
	if err := s.StageMagpie(b, a); err != nil {
		t.Fatal(err)
	}
	scope := p.ExitScope{ID: item.Install.ID, Claims: []p.Claim{target.Claim}, Release: true}
	if w := s.WithdrawMagpie(b, scope, []projection.MagpieSlot{a}); len(w.Failed) == 0 {
		t.Fatal(w)
	}
	symlink(t, string(a.OriginalSourcePath), target.Path)
	a.Agents = a.OriginalAgents
	if err := s.RestoreMagpie(b, a); err == nil {
		t.Fatal("已交回仍放回")
	}
	w := s.WithdrawMagpie(b, scope, []projection.MagpieSlot{a})
	if len(w.Failed) != 0 || len(w.Verified) != 4 {
		t.Fatal(w)
	}
	f.commit(registry.FinishMagpieExit(scope, w, true, nil))
	linkTo(t, cursor, raw)
	linkTo(t, target.Path, string(a.OriginalSourcePath))
	if got := f.load(); len(got.Claims) != 1 || got.Claims[0].Level != p.Disabled || got.Claims[0].PreviousLevel != p.ManualOnly {
		t.Fatal(got.Claims)
	}
}

func TestMagpieS2S3S5S16(t *testing.T) {
	x := testkit.NewMagpie(t)
	s := projection.New(x.Locations, "")
	reg := registry.New(x.Locations)
	records, err := reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	item := registration(t, string(records.Originals[0].Path), p.Checkout{}, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	a := magpieSlot(t, item, p.Codex, x.First)
	a.OriginalAgents = []string{"codex", "cursor"}
	a.RemainingAgents = []string{"cursor"}
	a.Agents = a.RemainingAgents
	a.Retained = map[string]string{}
	for _, path := range []string{x.Cursor, x.Shared} {
		raw, err := os.Readlink(path)
		if err != nil {
			t.Fatal(err)
		}
		a.Retained[path] = raw
	}
	if state, err := s.InspectMagpie(a); state != projection.Distributing || err != nil {
		t.Fatal(state, err)
	}
	remove(t, x.Target)
	if r := s.ReconcileMagpie(a, records); r.Entry != p.VerificationFailed || r.Target.Claim.Level != p.Disabled {
		t.Fatal(r)
	}
	absent(t, x.Target)
	// 独立的新登记不带旧停用槽。
	remove(t, registryPath(x.Locations))
	reg = registry.New(x.Locations)
	if _, err = reg.Load(); err != nil {
		t.Fatal(err)
	}
	records, err = reg.Commit(registry.RegisterOriginals([]p.Registration{item}))
	if err != nil {
		t.Fatal(err)
	}
	a.Agents = []string{"cursor", "pi"}
	if r := s.ReconcileMagpie(a, records); r.Entry != p.VerificationFailed {
		t.Fatal(r)
	}
	a.Agents = a.RemainingAgents
	resource := filepath.Join(string(item.Original.Path), "resource.txt")
	testkit.Write(t, resource, "changed")
	failedAt(t, s.ReconcileMagpie(a, records), string(item.Original.Path))
	absent(t, x.Target)
	testkit.Write(t, resource, "first")
	for path, raw := range a.Retained {
		remove(t, path)
		symlink(t, x.Second, path)
		if r := s.ReconcileMagpie(a, records); r.Entry != p.VerificationFailed {
			t.Fatal(r)
		}
		absent(t, x.Target)
		remove(t, path)
		symlink(t, raw, path)
	}
	r := s.ReconcileMagpie(a, records)
	verified(t, r)
	check := frozen(t, filepath.Join(x.Target, ".kitmesh-managed.json"))
	index := frozen(t, filepath.Join(r.Target.IndexPath, "catalog.tsv"))
	verified(t, s.ReconcileMagpie(a, records))
	check()
	index()
	for path, raw := range a.Retained {
		linkTo(t, path, raw)
		equal(t, filepath.Join(path, "resource.txt"), "first")
	}
	absent(t, x.Calls)
}

func TestMagpieS6S7(t *testing.T) {
	x := testkit.NewMagpie(t)
	s := projection.New(x.Locations, "")
	reg := registry.New(x.Locations)
	before, err := reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	options, err := reg.MagpieOptions(before.Managed[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, x.Locations, "pi")
	remove(t, x.Shared, x.Target, filepath.Join(x.Locations.Home, ".claude", "skills", "sample-other"))
	item := registration(t, string(before.Originals[1].Path), p.Checkout{}, map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Pi: p.Indexed})
	records, err := reg.Commit(registry.SelectMagpieSource(before.Managed[0].ID, item, options))
	if err != nil {
		t.Fatal(err)
	}
	a := magpieSlot(t, item, p.Claude, x.Second)
	a.GroupName = "sample"
	a.SkillName = "sample-other"
	a.GroupHosts = []p.Host{p.Claude, p.Pi}
	a.RevokedHosts = []p.Host{p.Claude}
	a.OriginalAgents = []string{"claude"}
	a.RevokedAgentNames = a.OriginalAgents
	for _, host := range a.GroupHosts {
		a.Host = host
		if host == p.Pi {
			a.Prior = &p.Distribution{SkillName: "sample", GroupName: a.GroupName, OriginalSourcePath: p.CanonicalPath(x.First), RevokedHosts: []p.Host{p.Pi}, OriginalAgents: []string{"pi"}, RevokedAgentNames: []string{"pi"}}
		}
		r := s.ReconcileMagpie(a, records)
		verified(t, r)
		if filepath.Base(r.Target.Path) != "sample" || !strings.Contains(read(t, filepath.Join(r.Target.Path, "SKILL.md")), "\nsecond\n") {
			t.Fatal(r)
		}
		equal(t, filepath.Join(r.Target.Path, "resource.txt"), "second")
		catalogPaths(t, r.Target, filepath.Join(r.Target.Path, "SKILL.md"))
	}
	absent(t, x.Target)
	a.Host = p.Claude
	prior := filepath.Join(x.Locations.Home, ".claude", "skills", "sample")
	marker := filepath.Join(prior, ".kitmesh-managed.json")
	check := frozen(t, marker)
	first := registration(t, string(before.Originals[0].Path), p.Checkout{}, item.Install.Targets)
	records, err = reg.Commit(registry.SelectMagpieSource(item.Install.ID, first, options))
	if err != nil {
		t.Fatal(err)
	}
	next := magpieSlot(t, first, p.Claude, x.First)
	failedAt(t, s.ReconcileMagpie(next, records), prior)
	check()
	equal(t, filepath.Join(prior, "resource.txt"), "second")
}

func TestMagpieS3S10S16Unavailable(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex")
	item := f.local("Originals/sample", original, map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Indexed})
	f.commit(registry.RegisterOriginals([]p.Registration{item}))
	a := magpieSlot(t, item, p.Claude, filepath.Join(l.Home, "library", "sample"))
	s := f.reopen()
	r := s.ReconcileMagpie(a, f.records)
	failedAt(t, r, filepath.Join(l.Home, ".claude", "skills", "sample"))
	absent(t, r.Target.Path)
	a.Host = p.Codex
	root := filepath.Join(l.Home, ".codex", "skills")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := os.Chmod(root, 0555); err != nil {
			t.Fatal(err)
		}
		r = s.ReconcileMagpie(a, f.records)
		if err := os.Chmod(root, 0755); err != nil {
			t.Fatal(err)
		}
		failedAt(t, r, root)
		absent(t, r.Target.Path)
	}
	path := filepath.Join(root, "sample")
	testkit.Write(t, path, "外来内容")
	r = s.ReconcileMagpie(a, f.records)
	failedAt(t, r, path)
	if !r.ClaimSaved || r.Entry != p.VerificationFailed {
		t.Fatal(r)
	}
	equal(t, path, "外来内容")
	absent(t, r.Target.IndexPath)
	remove(t, path)
	verified(t, s.ReconcileMagpie(a, f.records))
}
