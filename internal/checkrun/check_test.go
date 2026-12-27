package checkrun_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/checkrun"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/eligibility"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type fixture struct {
	testkit.Checkouts
	*testkit.Transport
	reg           *registry.Registry
	history, path string
}

func setup(t *testing.T) fixture {
	t.Helper()
	f := testkit.NewCheckouts(t)
	dir := filepath.Join(f.ConfigDir, "com.dimon.kitmesh")
	r := registry.New(f.Locations)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	return fixture{f, testkit.NewTransport(f.Remote), r, filepath.Join(dir, "audit-history.json"), filepath.Join(dir, "registry.json")}
}

func (f fixture) load(t *testing.T) p.Records {
	t.Helper()
	records, err := registry.New(f.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func (f fixture) clone(t *testing.T, name string) p.Checkout {
	t.Helper()
	dir := filepath.Join(f.Home, name)
	testkit.Git(t, f.Home, "clone", "-q", "--no-local", f.Remote, dir)
	testkit.Git(t, dir, "remote", "set-url", "origin", "https://"+string(f.First.Source)+".git")
	return p.Checkout{Root: p.CanonicalPath(dir), Source: f.First.Source}
}

func (f fixture) linked(t *testing.T, branch string) p.Checkout {
	t.Helper()
	dir := filepath.Join(f.Home, branch)
	testkit.Git(t, string(f.First.Root), "worktree", "add", "-q", "--track", "-b", branch, dir, "origin/main")
	return p.Checkout{Root: p.CanonicalPath(dir), Source: f.First.Source}
}

func (f fixture) run(ctx context.Context, roots ...p.Checkout) <-chan p.Event {
	return f.begin(ctx, p.Scope{Scan: p.Complete, Catalog: p.Catalog{Checkouts: roots}}, f.Fetch)
}

func (f fixture) begin(ctx context.Context, scope p.Scope, fetch p.Fetch) <-chan p.Event {
	events := make(chan p.Event, len(scope.Catalog.Checkouts)+2)
	runner := checkrun.New(git.New(f.Locations).Inspect, fetch, f.reg, audit.New(f.Locations).RecordCheckRun)

	go func() {
		defer close(events)
		runner.Check(ctx, scope, func(e p.Event) { events <- e })
	}()
	return events
}

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatal("等待检查事件超时")
	}
	panic("unreachable")
}

func start(t *testing.T, events <-chan p.Event, total int) {
	t.Helper()
	if e := await(t, events); e.Total != total || e.Result != "" || e.Summary != nil {
		t.Fatalf("启动范围错误 %+v", e)
	}
}

func finish(t *testing.T, events <-chan p.Event, want p.Summary) {
	t.Helper()
	e := await(t, events)
	if e.Err != nil || e.Summary == nil || *e.Summary != want || e.Total != want.Succeeded+want.Failed {
		t.Fatalf("终态 %+v，错误 %v，预期 %+v", e.Summary, e.Err, want)
	}
	if extra, ok := <-events; ok {
		t.Fatalf("多余事件 %+v", extra)
	}
	t.Logf("终态 %+v", *e.Summary)
}

func TestS1S4S10ProgressAndMembers(t *testing.T) {
	f := setup(t)
	other := f.clone(t, "other")
	other.Source = "example.invalid/Other/Repo"
	testkit.Git(t, string(other.Root), "remote", "set-url", "origin", "https://"+string(other.Source))
	scan := discovery.Scan(discovery.Roots(f.Home), nil)
	catalog := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	member := p.SkillID{Source: f.First.Source, RelativeDir: "extra"}
	catalog.Skills = append(catalog.Skills, p.Skill{ID: member, Checkouts: []p.Checkout{f.First}},
		p.Skill{ID: p.SkillID{Source: other.Source}, Row: p.Row{Name: "demo"}, Checkouts: []p.Checkout{other}})
	catalog.Checkouts = append(catalog.Checkouts, other, f.First)
	started, release := f.Pause(f.Second.Root)
	otherStarted, releaseOther := f.Pause(other.Root)
	events := f.begin(t.Context(), p.Scope{Scan: scan.Outcome, Catalog: catalog}, f.Fetch)
	start(t, events, 3)
	await(t, started)
	await(t, otherStarted)
	first := await(t, events)
	slots := f.load(t).Observations
	if first.Checkout != f.First || first.Total != 3 || first.Result != p.CheckSucceeded || first.Observation == nil ||
		len(slots) != 1 || slots[f.First.Root] != *first.Observation || first.Observation.CompletedAt.IsZero() {
		t.Fatalf("首项未独立落槽 %+v %+v", first, slots)
	}
	release()
	second := await(t, events)
	releaseOther()
	third := await(t, events)
	finish(t, events, p.Summary{Outcome: p.RunComplete, Succeeded: 3})
	byRoot := map[p.CanonicalPath]p.Assessment{}
	for _, e := range []p.Event{first, second, third} {
		if e.Result != p.CheckSucceeded || e.Total != 3 || e.Observation == nil || e.Observation.CompletedAt.IsZero() {
			t.Fatal(e)
		}
		byRoot[e.Checkout.Root] = e.Assessment
	}
	candidates := eligibility.Candidates(scan.Outcome, catalog, byRoot)
	if len(candidates) != 2 || len(f.Events()) != 6 {
		t.Fatalf("候选 %+v，传输 %+v", candidates, f.Events())
	}
	tip := strings.TrimSpace(testkit.Git(t, f.Remote, "rev-parse", "HEAD"))
	for _, c := range candidates {
		root := c.Target.Checkout.Root
		want := []p.SkillID{{Source: f.First.Source}}
		rev := "HEAD~1"
		if root == f.First.Root {
			want = append(want, member)
			rev = "HEAD~2"
		} else if root != f.Second.Root {
			t.Fatal(root)
		}
		head := strings.TrimSpace(testkit.Git(t, f.Remote, "rev-parse", rev))
		if !slices.Equal(c.Skills, want) || c.Head != head || c.Tip != tip || strings.TrimSpace(testkit.Git(t, string(root), "rev-parse", "HEAD")) != head {
			t.Fatal(c)
		}
		t.Logf("成员与版本 %+v", c)
	}
}

func TestS5BlockersAndDirty(t *testing.T) {
	f := setup(t)
	local, detached, untracked, fork := f.clone(t, "local"), f.clone(t, "detached"), f.clone(t, "untracked"), f.clone(t, "fork")
	testkit.Git(t, string(local.Root), "remote", "remove", "origin")
	testkit.Git(t, string(detached.Root), "switch", "--detach")
	testkit.Git(t, string(untracked.Root), "branch", "--unset-upstream")
	testkit.Git(t, string(fork.Root), "remote", "add", "fork", "https://example.invalid/Fork/Repo")
	testkit.Git(t, string(fork.Root), "config", "branch.main.remote", "fork")
	testkit.Git(t, string(f.First.Root), "worktree", "add", "--force", filepath.Join(f.Home, "conflict"), "main")
	missing := p.Checkout{Root: p.CanonicalPath(filepath.Join(f.Home, "missing")), Source: f.First.Source}
	testkit.Write(t, filepath.Join(string(f.Second.Root), "untracked"), "保留")
	roots := []p.Checkout{local, detached, untracked, fork, f.First}
	events := f.run(t.Context(), append(roots, missing, f.Second)...)
	start(t, events, 2)
	for i, state := range []p.CheckoutState{p.NoRemote, p.Detached, p.NoUpstream, p.UpstreamMismatch, p.SiblingConflict, p.InspectionFailed, p.Dirty} {
		e := await(t, events)
		if e.Assessment.State != state || e.Total != 2 {
			t.Fatalf("预期 %s，得到 %+v", state, e)
		}
		if i < 5 && (e.Checkout != roots[i] || e.Result != p.CheckSkipped || e.Observation != nil) {
			t.Fatal(e)
		}
		if state == p.InspectionFailed && (e.Err == nil || e.Result != p.CheckFailed || e.Observation != nil) {
			t.Fatal(e)
		}
		if state == p.Dirty && (e.Result != p.CheckSucceeded || e.Observation == nil) {
			t.Fatal(e)
		}
	}
	finish(t, events, p.Summary{Outcome: p.RunPartial, Succeeded: 1, Failed: 1, Skipped: 5})
	if len(f.Events()) != 2 || f.Events()[0].Root != f.Second.Root || len(f.load(t).Observations) != 1 {
		t.Fatal(f.Events())
	}
	events = f.run(t.Context(), roots...)
	start(t, events, 0)
	for range roots {
		if e := await(t, events); e.Result != p.CheckSkipped {
			t.Fatal(e)
		}
	}
	finish(t, events, p.Summary{Outcome: p.RunComplete, Skipped: 5})
}

func TestS13BehindAndLocal(t *testing.T) {
	f := setup(t)
	testkit.Git(t, string(f.Second.Root), "remote", "remove", "origin")
	file := filepath.Join(string(f.First.Root), "SKILL.md")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	events := f.run(t.Context(), f.First, f.Second)
	start(t, events, 1)
	skip, success := await(t, events), await(t, events)
	if skip.Checkout != f.Second || skip.Result != p.CheckSkipped || skip.Assessment.State != p.NoRemote ||
		success.Checkout != f.First || success.Result != p.CheckSucceeded || success.Assessment.State != p.UpdateAvailable {
		t.Fatal(skip, success)
	}
	finish(t, events, p.Summary{Outcome: p.RunComplete, Succeeded: 1, Skipped: 1})
	if after, err := os.ReadFile(file); err != nil || !slices.Equal(before, after) {
		t.Fatal("原件变化", err)
	}
}
