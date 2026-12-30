package registry

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func copySample(t *testing.T, root bool) (*Registry, testkit.Update, p.CopyPlan, p.Records) {
	t.Helper()
	x := testkit.NewUpdate(t)
	r := New(x.Locations)
	raw, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(raw), `"githubUpstream":{`, `"externalHandoff":{"host":"codex","entryPath":"/old","distributor":"magpie","entryID":"id","stoppedAt":"2026-12-20T00:00:00Z"},"githubUpstream":{"extra":42,`, 1)
	folder := "probe"
	if root {
		folder = ""
		s = strings.Replace(s, "probe/SKILL.md", "SKILL.md", 1)
	}
	testkit.Write(t, r.path, s)
	before, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	plan := p.CopyPlan{Anchor: *x.Original.Anchor, Upstream: *before.Managed[0].Upstream, Copy: p.CopyAssessment{Dir: x.Original.Path, Source: p.SkillID{Source: "github.com/Demo/Tools", RelativeDir: folder}, State: p.CopyUpdateAvailable, Base: x.History.Previous["probe"][0], Tip: x.Staged.Version}}
	return r, x, plan, before
}

func TestReplaceCopyS8S12(t *testing.T) {
	for _, root := range []bool{false, true} {
		r, x, plan, want := copySample(t, root)
		got, err := r.Commit(ReplaceCopy(plan, x.Staged))
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := New(x.Locations).Load()
		if err != nil {
			t.Fatal(err)
		}
		actual, err := discovery.OriginalAt(plan.Copy.Dir)
		if err != nil || *actual.Anchor == plan.Anchor {
			t.Fatal(actual, err)
		}
		want.Originals[0].Anchor = actual.Anchor
		u := want.Managed[0].Upstream
		u.Revision = plan.Copy.Tip.Commit
		u.Historical = false
		u.MatchesContent = true
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(got, fresh) {
			t.Fatal(got, want, fresh)
		}
		for _, name := range []string{"SKILL.md", "scripts/run", "resource.txt"} {
			a, e := os.ReadFile(filepath.Join(string(plan.Copy.Dir), name))
			b, f := os.ReadFile(filepath.Join(x.CopyRemote, "probe", name))
			if e != nil || f != nil || string(a) != string(b) {
				t.Fatal(name, e, f)
			}
		}
		raw, err := os.ReadFile(r.path)
		if err != nil || !strings.Contains(string(raw), `"extra":42`) {
			t.Fatal(string(raw), err)
		}
	}
}

func TestReplaceCopyS10(t *testing.T) {
	r, x, plan, want := copySample(t, false)
	dir, stage := string(plan.Copy.Dir), string(x.Staged.Dir)
	other := filepath.Join(x.Home, "second")
	if err := os.CopyFS(other, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	second, err := discovery.OriginalAt(p.CanonicalPath(other))
	if err != nil {
		t.Fatal(err)
	}
	a := second.Anchor
	raw := strings.Replace(string(r.known), `"projectScanRoots":[`, fmt.Sprintf(`"projectScanRoots":[{"canonicalPath":%[1]q,"asFoundPath":%[1]q,"localSkillDirectory":{"volume":%[2]d,"inode":%[3]d,"created":%[4]g}},`, other, a.Volume, a.Inode, a.Created), 1)
	raw = strings.Replace(raw, `"managedSkills":[`, fmt.Sprintf(`"managedSkills":[{"skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,"directorySlug":"second","githubUpstream":{"repository":"Demo/Tools","file":"second/SKILL.md","revision":%[2]q,"historical":true,"matchesContent":true}},`, other, plan.Copy.Base.Commit), 1)
	testkit.Write(t, r.path, raw)
	if _, err = r.Load(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []Change{AddProject(p.RegisteredRoot{Path: x.First.Root, AsFound: string(x.First.Root)}), AddMapping(x.Second.Root, want.Managed[0].ID), PutObservation(p.Observation{CheckoutRoot: x.First.Root, CompletedAt: time.Now(), CommonDirID: "new", NormalizedRemoteURL: "github.com/Demo/Tools", Branch: "main", UpstreamRef: "origin/main", Succeeded: true, RemoteTipSHA: plan.Copy.Tip.Commit})} {
		want, err = r.Commit(change)
		if err != nil {
			t.Fatal(err)
		}
	}
	reject := func(c Change) {
		t.Helper()
		got, err := r.Commit(c)
		var ce *CommitError
		if !errors.As(err, &ce) || ce.Reason != ExternallyModified || !reflect.DeepEqual(got, p.Records{}) {
			t.Fatal(got, err)
		}
		fresh, err := New(x.Locations).Load()
		if err != nil || !reflect.DeepEqual(want, fresh) {
			t.Fatal(fresh, err)
		}
	}
	changed := plan
	changed.Upstream.Revision = plan.Copy.Tip.Commit
	reject(ReplaceCopy(changed, x.Staged))
	changed = plan
	changed.Copy.Source.RelativeDir = "second"
	reject(ReplaceCopy(changed, x.Staged))
	wrong := x.Staged
	wrong.Version.Commit = plan.Copy.Base.Commit
	reject(ReplaceCopy(plan, wrong))
	for _, d := range []string{stage, dir} {
		file := filepath.Join(d, "local")
		testkit.Write(t, file, "保留")
		reject(ReplaceCopy(plan, x.Staged))
		if b, err := os.ReadFile(file); err != nil || string(b) != "保留" {
			t.Fatal(err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dir, os.DirFS(dir+".old")); err != nil {
		t.Fatal(err)
	}
	reject(ReplaceCopy(plan, x.Staged))
	if err := os.Rename(dir, dir+".new"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+".old", dir); err != nil {
		t.Fatal(err)
	}
	reject(ReplaceCopy(plan, x.Staged))
	otherPlan := plan
	otherPlan.Copy.Dir = second.Path
	otherPlan.Anchor = *a
	otherPlan.Upstream = *want.Managed[0].Upstream
	otherPlan.Copy.Source.RelativeDir = "second"
	otherStage := x.Staged
	testkit.Write(t, filepath.Join(x.CopyRemote, "second", "SKILL.md"), "---\nname: second\ndescription: 第二份\n---\n第二份正文\n")
	testkit.Git(t, x.CopyRemote, "add", "second")
	testkit.Git(t, x.CopyRemote, "commit", "-qm", "第二份")
	otherStage.Version.Tree = strings.TrimSpace(testkit.Git(t, x.CopyRemote, "rev-parse", "HEAD:second"))
	otherStage.Version.Commit = strings.TrimSpace(testkit.Git(t, x.CopyRemote, "rev-parse", "HEAD"))
	otherPlan.Copy.Tip = otherStage.Version
	reject(ReplaceCopy(otherPlan, otherStage))
	otherStage.Dir = p.CanonicalPath(filepath.Join(x.Home, "second-stage"))
	if err := os.CopyFS(string(otherStage.Dir), os.DirFS(filepath.Join(x.CopyRemote, "second"))); err != nil {
		t.Fatal(err)
	}
	updated, err := r.Commit(ReplaceCopy(otherPlan, otherStage))
	if err != nil {
		t.Fatal(err)
	}
	current, err := discovery.OriginalAt(second.Path)
	if err != nil {
		t.Fatal(err)
	}
	want.Originals[0].Anchor = current.Anchor
	want.Managed[0].Upstream.Revision = otherStage.Version.Commit
	want.Managed[0].Upstream.Historical = false
	fresh, err := New(x.Locations).Load()
	if err != nil || !reflect.DeepEqual(want, updated) || !reflect.DeepEqual(fresh, want) {
		t.Fatal(updated, fresh, err)
	}
	if link, err := os.Readlink(dir); err != nil || link != dir+".old" {
		t.Fatal(link, err)
	}
}

func TestReplaceCopyS11S16(t *testing.T) {
	for _, tc := range []string{"登记外改", "换入失败", "原位被占用", "登记拒写", "换入后手改", "保存未确认", "保存后外改"} {
		t.Run(tc, func(t *testing.T) {
			r, x, plan, before := copySample(t, false)
			dir := string(plan.Copy.Dir)
			want := WriteFailed
			switch tc {
			case "登记外改":
				want = ExternallyModified
				testkit.Write(t, r.path, string(r.known)+" ")
			case "原位被占用":
				want = DurabilityUnconfirmed
				r.move = func(from, to string) error {
					if from == string(x.Staged.Dir) {
						testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\ndescription: 外部目录\n---\n")
					}
					return moveDirectory(from, to)
				}
			case "换入失败":
				r.move = func(from, to string) error {
					if from == string(x.Staged.Dir) {
						return os.ErrPermission
					}
					return moveDirectory(from, to)
				}
			case "登记拒写", "换入后手改":
				if tc == "换入后手改" {
					want = DurabilityUnconfirmed
				}
				r.replace = func(from, to string) (bool, error) {
					if tc == "换入后手改" {
						testkit.Write(t, filepath.Join(dir, "resource.txt"), "用户改动")
					}
					return false, os.ErrPermission
				}
			default:
				want = DurabilityUnconfirmed
				r.replace = func(from, to string) (bool, error) {
					if ok, err := replaceFile(from, to); err != nil {
						t.Fatal(ok, err)
					}
					if tc == "保存后外改" {
						testkit.Write(t, to, string(r.known)+" ")
						return true, nil
					}
					return true, os.ErrPermission
				}
			}
			got, err := r.Commit(ReplaceCopy(plan, x.Staged))
			var ce *CommitError
			if !errors.As(err, &ce) || ce.Reason != want || !reflect.DeepEqual(got, p.Records{}) {
				t.Fatal(got, err)
			}
			t.Log(err)
			fresh, e := New(x.Locations).Load()
			if e != nil {
				t.Fatal(e)
			}
			actual, e := discovery.OriginalAt(plan.Copy.Dir)
			if e != nil {
				t.Fatal(e)
			}
			if tc == "保存未确认" {
				if *fresh.Originals[0].Anchor != *actual.Anchor || fresh.Managed[0].Upstream.Revision != plan.Copy.Tip.Commit {
					t.Fatal(fresh)
				}
			} else if !reflect.DeepEqual(before, fresh) {
				t.Fatal(fresh)
			}
			if want == DurabilityUnconfirmed {
				paths, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), ".kitmesh-original-*"))
				if len(paths) != 1 || !strings.Contains(err.Error(), paths[0]) || *actual.Anchor == plan.Anchor || r.Ready() {
					t.Fatal(paths, actual, err)
				}
				old, e := discovery.OriginalAt(p.CanonicalPath(paths[0]))
				if e != nil || *old.Anchor != plan.Anchor {
					t.Fatal(old, e)
				}
				if tc == "原位被占用" {
					b, e := os.ReadFile(filepath.Join(dir, "SKILL.md"))
					if e != nil || !strings.Contains(string(b), "外部目录") {
						t.Fatal(string(b), e)
					}
				}
				if tc == "换入后手改" {
					b, e := os.ReadFile(filepath.Join(dir, "resource.txt"))
					if e != nil || string(b) != "用户改动" {
						t.Fatal(e)
					}
				}
			} else if *actual.Anchor != plan.Anchor {
				t.Fatal(actual)
			}
			if tc == "登记拒写" {
				r.replace = replaceFile
				retried, e := r.Commit(ReplaceCopy(plan, x.Staged))
				if e != nil || retried.Managed[0].Upstream.Revision != plan.Copy.Tip.Commit {
					t.Fatal(retried, e)
				}
			}
			if tc == "登记外改" || tc == "保存后外改" {
				b, e := os.ReadFile(r.path)
				if e != nil || !strings.HasSuffix(string(b), " ") {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestReplaceCopyExitS16(t *testing.T) {
	type input struct {
		Locations p.Locations
		Plan      p.CopyPlan
		Stage     p.StagedTree
	}
	if point := os.Getenv("KITMESH_TEST_COPY_EXIT"); point != "" {
		var in input
		if err := json.UnmarshalRead(os.Stdin, &in); err != nil {
			t.Fatal(err)
		}
		r := New(in.Locations)
		if _, err := r.Load(); err != nil {
			t.Fatal(err)
		}
		r.replace = func(from, to string) (bool, error) {
			if point == "保存后" {
				if _, err := replaceFile(from, to); err != nil {
					t.Fatal(err)
				}
			}
			os.Exit(42)
			return false, nil
		}
		_, err := r.Commit(ReplaceCopy(in.Plan, in.Stage))
		t.Fatal("未到达退出点", err)
	}
	for _, point := range []string{"换入后", "保存后"} {
		t.Run(point, func(t *testing.T) {
			_, x, plan, before := copySample(t, false)
			data, err := json.Marshal(input{x.Locations, plan, x.Staged})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestReplaceCopyExitS16$")
			cmd.Env = append(os.Environ(), "KITMESH_TEST_COPY_EXIT="+point)
			cmd.Stdin = bytes.NewReader(data)
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 42 {
				t.Fatal(string(out), err)
			}
			fresh, err := New(x.Locations).Load()
			if err != nil {
				t.Fatal(err)
			}
			actual, err := discovery.OriginalAt(plan.Copy.Dir)
			if err != nil || *actual.Anchor == plan.Anchor {
				t.Fatal(actual, err)
			}
			if point == "保存后" {
				before.Originals[0].Anchor = actual.Anchor
				before.Managed[0].Upstream.Revision = plan.Copy.Tip.Commit
				before.Managed[0].Upstream.Historical = false
			}
			if !reflect.DeepEqual(fresh, before) {
				t.Fatal(fresh, before)
			}
			paths, err := filepath.Glob(filepath.Join(filepath.Dir(string(plan.Copy.Dir)), ".kitmesh-original-*"))
			if err != nil || len(paths) != 1 {
				t.Fatal(paths, err)
			}
			old, err := discovery.OriginalAt(p.CanonicalPath(paths[0]))
			if err != nil || *old.Anchor != plan.Anchor {
				t.Fatal(old, err)
			}
		})
	}
}

func TestReplaceCopyRegisteredStageS10(t *testing.T) {
	r, x, plan, _ := copySample(t, false)
	other, err := discovery.OriginalAt(x.Staged.Dir)
	if err != nil {
		t.Fatal(err)
	}
	before, err := r.Commit(RegisterOriginals([]p.Registration{{Original: other}}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Commit(ReplaceCopy(plan, x.Staged))
	var ce *CommitError
	if !errors.As(err, &ce) || ce.Reason != ExternallyModified {
		t.Fatal("另一已登记原件被当作更新材料", err)
	}
	fresh, err := New(x.Locations).Load()
	if err != nil || !reflect.DeepEqual(before, fresh) {
		t.Fatal(fresh, err)
	}
	for _, o := range before.Originals {
		got, err := discovery.OriginalAt(o.Path)
		if err != nil || *got.Anchor != *o.Anchor {
			t.Fatal(got, err)
		}
	}
}
