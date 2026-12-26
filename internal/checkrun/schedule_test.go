package checkrun_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/git"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func (f fixture) seed(t *testing.T, c p.Checkout) p.Observation {
	t.Helper()
	facts, err := git.New(f.Locations).Inspect(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	id := facts.Identity
	old := p.Observation{CheckoutRoot: c.Root, CommonDirID: id.CommonDirID, Branch: id.Branch, NormalizedRemoteURL: id.NormalizedRemoteURL, UpstreamRef: id.UpstreamRef,
		Succeeded: true, RemoteTipSHA: facts.TrackingSHA, CompletedAt: time.Unix(100, 0).UTC()}
	if _, err := f.reg.Commit(registry.PutObservation(old)); err != nil {
		t.Fatal(err)
	}
	return old
}

func TestS3CancelWaitsForTransfer(t *testing.T) {
	f := setup(t)
	second, third := f.linked(t, "next"), f.linked(t, "pending")
	old := f.seed(t, second)
	started, _ := f.Pause(second.Root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := f.run(ctx, f.First, second, third)
	start(t, events, 3)
	first := await(t, events)
	await(t, started)
	cancel()
	if e, ok := <-events; ok {
		t.Fatalf("取消后意外发布 %+v", e)
	}
	slots := f.load(t).Observations
	if len(slots) != 2 || first.Observation == nil || !first.Observation.Succeeded || slots[f.First.Root] != *first.Observation || slots[second.Root] != old {
		t.Fatal(slots)
	}
	want := []testkit.Transfer{{Root: f.First.Root, Started: true}, {Root: f.First.Root}, {Root: second.Root, Started: true}, {Root: second.Root}}
	if !slices.Equal(f.Events(), want) {
		t.Fatal(f.Events())
	}
	if _, err := os.Stat(f.history); !os.IsNotExist(err) {
		t.Fatal("取消不应写历史", err)
	}
	t.Logf("退出后传输 %+v，重开读回 %+v", f.Events(), slots)
}

func TestS11FourGroupsAndLinkedWorktree(t *testing.T) {
	f := setup(t)
	linked := f.linked(t, "linked")
	roots := []p.Checkout{f.First, f.Second, f.clone(t, "third"), f.clone(t, "fourth"), f.clone(t, "fifth"), linked}
	var started []<-chan struct{}
	var release []func()
	for _, c := range roots {
		s, r := f.Pause(c.Root)
		started = append(started, s)
		release = append(release, r)
	}
	events := f.run(t.Context(), roots...)
	start(t, events, 6)
	for _, s := range started[:4] {
		await(t, s)
	}
	if len(f.Events()) != 4 {
		t.Fatal(f.Events())
	}
	for _, i := range []int{1, 0, 5, 4, 3, 2} {
		release[i]()
		e := await(t, events)
		if e.Checkout != roots[i] || e.Result != p.CheckSucceeded || e.Observation == nil || f.load(t).Observations[e.Checkout.Root] != *e.Observation {
			t.Fatal(e)
		}
		if i == 1 {
			await(t, started[4])
		}
		if i == 0 {
			await(t, started[5])
		}
	}
	finish(t, events, p.Summary{Outcome: p.RunComplete, Succeeded: 6})
	log := f.Events()
	active := map[p.CanonicalPath]bool{}
	for _, e := range log {
		key := e.Root
		if key == linked.Root {
			key = f.First.Root
		}
		if active[key] == e.Started {
			t.Fatal("同仓重叠或重复结束", log)
		}
		if e.Started {
			active[key] = true
		} else {
			delete(active, key)
		}
		if len(active) > 4 {
			t.Fatal(log)
		}
	}
	if len(log) != 12 || len(active) != 0 || len(f.load(t).Observations) != 6 {
		t.Fatal(log)
	}
	t.Logf("五仓六根传输顺序 %+v", log)
}

func TestS7ChangedIdentity(t *testing.T) {
	for _, change := range []string{"removed", "replaced", "branch", "origin", "upstream"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t)
			root := string(f.First.Root)
			old := f.seed(t, f.First)
			started, release := f.Pause(f.First.Root)
			events := f.run(t.Context(), f.First)
			await(t, started)
			switch change {
			case "removed", "replaced":
				if err := os.Rename(root, filepath.Join(f.Home, "moved")); err != nil {
					t.Fatal(err)
				}
				if change == "replaced" {
					if err := os.Rename(string(f.Second.Root), root); err != nil {
						t.Fatal(err)
					}
				}
			case "branch":
				testkit.Git(t, root, "switch", "-c", "other", "--track", "origin/main")
			case "origin":
				testkit.Git(t, root, "remote", "set-url", "origin", "https://example.invalid/new")
			case "upstream":
				testkit.Git(t, root, "config", "branch.main.merge", "refs/heads/other")
			}
			release()
			start(t, events, 1)
			e := await(t, events)
			if e.Checkout != f.First || e.Result != p.CheckFailed || e.Observation != nil || e.Assessment.Last != nil || e.Err == nil {
				t.Fatal(e)
			}
			finish(t, events, p.Summary{Outcome: p.RunFailed, Failed: 1})
			if got := f.load(t).Observations; len(got) != 1 || got[f.First.Root] != old {
				t.Fatal(got)
			}
		})
	}
}

func TestUnconfirmedTip(t *testing.T) {
	f := setup(t)
	testkit.Git(t, string(f.First.Root), "update-ref", "-d", "refs/remotes/origin/main")
	scope := p.Scope{Scan: p.Complete, Catalog: p.Catalog{Checkouts: []p.Checkout{f.First}}}
	events := f.begin(t.Context(), scope, func(context.Context, p.Target) error { return nil })
	start(t, events, 1)
	if e := await(t, events); e.Result != p.CheckFailed || e.Err == nil || e.Observation != nil || len(f.load(t).Observations) > 0 {
		t.Fatal(e)
	}
	finish(t, events, p.Summary{Outcome: p.RunFailed, Failed: 1})
}
