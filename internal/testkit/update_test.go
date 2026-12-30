package testkit_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/checkrun"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/eligibility"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestUpdateSample(t *testing.T) {
	x := testkit.NewUpdate(t)
	reg := registry.New(x.Locations)
	r, err := reg.Load()
	if err != nil || len(r.Originals) != 1 || r.Originals[0].Anchor == nil || *r.Originals[0].Anchor != *x.Original.Anchor {
		t.Fatal(r, err)
	}
	history, err := audit.New(x.Locations).History()
	if err != nil || len(history.Items) != 2 || history.Items[0].Action != "source-mapping" || history.Items[1].Action != "check-run" {
		t.Fatal(history, err)
	}
	scan := discovery.Scan(discovery.Roots(x.Home), r.Originals)
	evidence := identity.ReadEvidence(x.Locations, scan, r)
	catalog := identity.Resolve(scan, r, evidence)
	alias, err := filepath.EvalSymlinks(x.Alias)
	if err != nil || alias != string(x.First.Root) || scan.Outcome != p.Complete || len(catalog.Checkouts) != 2 || !slices.Contains(catalog.Checkouts, x.First) || !slices.Contains(catalog.Checkouts, x.Second) {
		t.Fatal(alias, err, scan.Issues, catalog.Checkouts)
	}
	copies := identity.CompareCopies(r.Managed, evidence, x.History)
	if len(copies) != 1 || copies[0].Dir != x.Original.Path || copies[0].State != p.CopyUpdateAvailable || copies[0].Base != x.History.Previous["probe"][0] || copies[0].Tip != x.Staged.Version || copies[0].Base.Tree == copies[0].Tip.Tree {
		t.Fatal(copies)
	}
	staged := r.Managed[0]
	staged.CheckoutRoot = x.Staged.Dir
	staged.ID.Source = p.SourceKey(x.Staged.Dir)
	newer := identity.CompareCopies([]p.ManagedSkill{staged}, p.LocalEvidence{}, x.History)
	if len(newer) != 1 || newer[0].State != p.CopyCurrent {
		t.Fatal(newer)
	}
	t.Logf("原件 %s，完整树 %+v → %+v", copies[0].Dir, copies[0].Base, copies[0].Tip)

	tr := testkit.NewTransport(x.Remote)
	runner := checkrun.New(git.New(x.Locations).Inspect, tr.Fetch, reg, audit.New(x.Locations).RecordCheckRun)
	byRoot := map[p.CanonicalPath]p.Assessment{}
	started, release := tr.Pause(x.First.Root)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runner.Check(t.Context(), p.Scope{Scan: scan.Outcome, Catalog: catalog, Records: r}, func(e p.Event) {
			if e.Observation != nil {
				byRoot[e.Checkout.Root] = e.Assessment
			}
		})
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("第一根没有取回")
	}
	before := testkit.Git(t, string(x.First.Root), "rev-parse", "origin/main")
	release()
	<-done
	candidates := eligibility.Candidates(scan.Outcome, catalog, byRoot)
	if len(candidates) != 2 || before != testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD") {
		t.Fatal(candidates, byRoot)
	}
	tip := strings.TrimSpace(testkit.Git(t, x.Remote, "rev-parse", "HEAD"))
	members := map[p.Checkout][]p.SkillID{
		x.First:  {{Source: x.First.Source}, {Source: x.First.Source, RelativeDir: "extra"}},
		x.Second: {{Source: x.Second.Source}},
	}
	for _, c := range candidates {
		if c.Head == c.Tip || c.Tip != tip {
			t.Fatal(c)
		}
		want, ok := members[c.Target.Checkout]
		if !ok || len(c.Skills) != len(want) {
			t.Fatal(c)
		}
		for _, id := range want {
			if !slices.Contains(c.Skills, id) {
				t.Fatal(c)
			}
		}
		delete(members, c.Target.Checkout)
		t.Logf("根 %s，成员 %v，%s → %s", c.Target.Checkout.Root, c.Skills, c.Head, c.Tip)
	}
	projector := projection.New(x.Locations, x.Helper)
	item := p.Registration{Original: x.Original, Install: &p.FirstInstall{ID: r.Managed[0].ID, Root: x.Original.Path, Slug: "probe", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}}}
	impact, err := projector.PreviewInstallation([]p.Registration{item}, catalog, r)
	if err != nil {
		t.Fatal(err)
	}
	modes := map[p.Host]p.IndexMode{p.Codex: p.StaticIndex, p.Claude: p.CLIIndex}
	for _, b := range projector.Install(impact, r) {
		target := b.Target
		if b.Entry != p.Verified || b.Index != p.Verified || p.IndexMode(target.IndexMode) != modes[target.Claim.Host] {
			t.Fatal(b)
		}
		delete(modes, target.Claim.Host)
		if target.Claim.Host == p.Claude {
			cmd := exec.Command("./search", "probe")
			cmd.Dir = target.IndexPath
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != filepath.Join(target.Path, "SKILL.md") {
				t.Fatal(string(out), err)
			}
		} else if data, err := os.ReadFile(filepath.Join(target.IndexPath, "catalog.tsv")); err != nil || !strings.Contains(string(data), "probe") {
			t.Fatal(string(data), err)
		}
	}
	if len(modes) != 0 {
		t.Fatal(modes)
	}
}

func TestUpdateWritePause(t *testing.T) {
	dir := t.TempDir()
	old, next := filepath.Join(dir, "old"), filepath.Join(dir, "next")
	testkit.Write(t, old, "旧")
	gate := testkit.NewWriteGate()
	started, release := gate.Pause(p.CanonicalPath(next))
	done := make(chan error, 1)
	go func() {
		if err := gate.BeforeWrite(t.Context(), p.CanonicalPath(next)); err != nil {
			done <- err
			return
		}
		done <- os.Rename(old, next)
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal("未暂停", err)
	}
	if _, err := os.Stat(next); !os.IsNotExist(err) {
		t.Fatal("提前写入", err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(next); err != nil || string(data) != "旧" {
		t.Fatal(string(data), err)
	}
}
