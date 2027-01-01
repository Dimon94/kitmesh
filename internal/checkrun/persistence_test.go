package checkrun_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestS6RetryAndHistory(t *testing.T) {
	f := setup(t)
	local := f.clone(t, "local")
	testkit.Git(t, string(local.Root), "remote", "remove", "origin")
	f.seed(t, f.Second)
	offline := testkit.NewTransport(filepath.Join(f.Home, "offline"))
	scope := p.Scope{Scan: p.Complete, Catalog: p.Catalog{Checkouts: []p.Checkout{f.First, f.Second, local}}}
	for round, want := range []p.Summary{
		{Outcome: p.RunPartial, Succeeded: 1, Failed: 1, Skipped: 1},
		{Outcome: p.RunFailed, Failed: 2, Skipped: 1},
		{Outcome: p.RunComplete, Succeeded: 2, Skipped: 1},
	} {
		events := f.begin(t.Context(), scope, func(ctx context.Context, target p.Target) error {
			if round == 1 || round == 0 && target.Checkout == f.Second {
				return offline.Fetch(ctx, target)
			}
			return f.Fetch(ctx, target)
		})
		start(t, events, 2)
		if e := await(t, events); e.Checkout != local || e.Result != p.CheckSkipped {
			t.Fatal(e)
		}
		for range 2 {
			e := await(t, events)
			saved := f.load(t).Observations[e.Checkout.Root]
			if e.Observation == nil || saved != *e.Observation || saved.CompletedAt.IsZero() {
				t.Fatal(e, saved)
			}
			if round == 1 || round == 0 && e.Checkout == f.Second {
				if e.Err == nil || e.Result != p.CheckFailed || saved.Succeeded || saved.RemoteTipSHA != "" || e.Assessment.State != p.CheckUnknown || e.Assessment.Recovery == "" {
					t.Fatal(e, saved)
				}
			} else if e.Err != nil || e.Result != p.CheckSucceeded || !saved.Succeeded || saved.RemoteTipSHA == "" {
				t.Fatal(e, saved)
			}
		}
		finish(t, events, want)
		var history struct {
			Records []struct {
				Action  string         `json:"action"`
				Outcome p.Outcome      `json:"outcome"`
				Counts  map[string]int `json:"checkRunScope"`
			} `json:"records"`
		}
		if err := json.Unmarshal(read(t, f.history), &history); err != nil || len(history.Records) != round+1 {
			t.Fatal(history, err)
		}
		last := history.Records[round]
		if last.Action != "check-run" || last.Outcome != want.Outcome || !reflect.DeepEqual(last.Counts, map[string]int{
			"checkableCount": 2, "succeededCount": want.Succeeded, "failedCount": want.Failed, "skippedCount": 1,
		}) {
			t.Fatal(last)
		}
		t.Logf("历史第 %d 条 %+v", round+1, last)
	}
	if len(offline.Events()) != 6 || len(f.Events()) != 6 {
		t.Fatal(offline.Events(), f.Events())
	}
}

func TestS6HistoryUnavailable(t *testing.T) {
	f := setup(t)
	if err := os.MkdirAll(f.history, 0700); err != nil {
		t.Fatal(err)
	}
	events := f.run(t.Context(), f.First)
	start(t, events, 1)
	item, end := await(t, events), await(t, events)
	if end.Err == nil || !strings.Contains(end.Err.Error(), f.history) || end.Summary == nil || *end.Summary != (p.Summary{Outcome: p.RunComplete, Succeeded: 1}) ||
		item.Result != p.CheckSucceeded || item.Observation == nil || f.load(t).Observations[f.First.Root] != *item.Observation {
		t.Fatal(item, end)
	}
	if extra, ok := <-events; ok {
		t.Fatal(extra)
	}
}

func TestS8RegistrationRejected(t *testing.T) {
	for _, cause := range []string{"drift", "permissions"} {
		t.Run(cause, func(t *testing.T) {
			if cause == "permissions" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("当前用户不受 POSIX 写权限限制")
			}
			f := setup(t)
			f.seed(t, f.First)
			started, release := f.Pause(f.First.Root)
			events := f.run(t.Context(), f.First)
			await(t, started)
			reported := func(err error) bool {
				return err != nil && strings.Contains(err.Error(), f.path) && strings.Contains(err.Error(), "重新读取")
			}
			if cause == "drift" {
				testkit.Write(t, f.path, string(read(t, f.path))+"\n")
			} else {
				dir := filepath.Dir(f.path)
				reported = func(err error) bool {
					var pathErr *os.PathError
					return errors.Is(err, os.ErrPermission) && errors.As(err, &pathErr) && filepath.Dir(pathErr.Path) == dir &&
						strings.Contains(err.Error(), dir) &&
						strings.HasPrefix(err.Error(), "无法保存登记 "+f.path+"。请恢复配置目录写入权限后重试。")
				}
				if err := os.Chmod(dir, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0700)
			}
			before := read(t, f.path)
			release()
			start(t, events, 1)
			e := await(t, events)
			if !reported(e.Err) || e.Observation != nil ||
				e.Assessment.Last != nil || e.Assessment.State == p.UpdateAvailable || e.Result != p.CheckFailed {
				t.Fatal(e)
			}
			end := await(t, events)
			if end.Summary == nil || *end.Summary != (p.Summary{Outcome: p.RunFailed, Failed: 1}) || !slices.Equal(before, read(t, f.path)) {
				t.Fatal(end)
			}
			if extra, ok := <-events; ok {
				t.Fatal(extra)
			}
			t.Log(e.Err)
		})
	}
}

func TestS8S14ProjectDuringCheck(t *testing.T) {
	for _, result := range []p.CheckResult{p.CheckSucceeded, p.CheckFailed} {
		t.Run(string(result), func(t *testing.T) {
			f := setup(t)
			testkit.Write(t, f.path, `{"schemaVersion":3,"projectScanRoots":[{"canonicalPath":"/projects","asFoundPath":"/alias"}],
 "sourceMappings":{"/copy":{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":""}},
 "managedSkills":[{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"a","upstreamCheckoutCanonicalPath":"/checkout","directorySlug":"a"}],
 "visibilityClaims":[{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"a","host":"pi","exposureLevel":"disabled"}],"checkoutObservations":{}}`)
			if _, err := f.reg.Load(); err != nil {
				t.Fatal(err)
			}
			f.seed(t, f.First)
			bRoot := f.clone(t, "project")
			f.seed(t, bRoot)
			project, err := discovery.ProjectRoot(f.Home, string(bRoot.Root))
			if err != nil {
				t.Fatal(err)
			}
			if result == p.CheckFailed {
				f.Transport = testkit.NewTransport(filepath.Join(f.Home, "offline"))
			}
			started, release := f.Pause(f.First.Root)
			scope := p.Scope{Scan: p.Complete, Records: f.load(t), Catalog: p.Catalog{Checkouts: []p.Checkout{f.First}}}
			events := f.begin(t.Context(), scope, f.Fetch)
			await(t, started)
			want, err := f.reg.Commit(registry.AddProject(project))
			if err != nil {
				t.Fatal(err)
			}
			scope.Catalog.Checkouts = append(scope.Catalog.Checkouts, bRoot)
			release()
			start(t, events, 1)
			e := await(t, events)
			if e.Checkout != f.First || e.Result != result || e.Observation == nil || e.Observation.CheckoutRoot != f.First.Root || len(f.Events()) != 2 {
				t.Fatal(e, f.Events())
			}
			if result == p.CheckFailed {
				if e.Observation.Succeeded || e.Observation.RemoteTipSHA != "" {
					t.Fatal(e.Observation)
				}
				finish(t, events, p.Summary{Outcome: p.RunFailed, Failed: 1})
			} else {
				if !e.Observation.Succeeded || e.Observation.RemoteTipSHA == "" {
					t.Fatal(e.Observation)
				}
				finish(t, events, p.Summary{Outcome: p.RunComplete, Succeeded: 1})
			}
			want.Observations[f.First.Root] = *e.Observation
			if got := f.load(t); !reflect.DeepEqual(got, want) || !slices.Contains(got.ProjectRoots, project) {
				t.Fatalf("重开登记 %+v，预期 %+v", got, want)
			}
			t.Logf("重开项目 %+v，逐根观察 %+v", want.ProjectRoots, want.Observations)
			tr := testkit.NewTransport(f.Remote)
			events = f.begin(t.Context(), scope, tr.Fetch)
			start(t, events, 2)
			a, b := await(t, events), await(t, events)
			if a.Checkout == b.Checkout || len(tr.Events()) != 4 {
				t.Fatal(a, b, tr.Events())
			}
			finish(t, events, p.Summary{Outcome: p.RunComplete, Succeeded: 2})
		})
	}
}
