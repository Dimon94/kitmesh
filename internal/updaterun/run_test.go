package updaterun_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/checkrun"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/updaterun"
)

type sample struct {
	testkit.Update
	g    *git.Git
	reg  *registry.Registry
	proj *projection.Projection
	log  *audit.Audit
}

func setup(t *testing.T) sample {
	t.Helper()
	x := testkit.NewUpdate(t)
	testkit.Git(t, x.CopyRemote, "config", "uploadpack.allowFilter", "true")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := filepath.Join(bin, "git")
	testkit.Write(t, script, fmt.Sprintf(`#!/bin/sh
export GIT_ALLOW_PROTOCOL=file
remote="%s"
if [ -d "$PWD/.git/isolated" ]; then remote="$PWD/.git/isolated"; fi
exec "%s" -c "url.file://$remote.insteadOf=https://example.invalid/Demo/Repo.git" -c "url.file://%s.insteadOf=https://github.com/Demo/Tools.git" "$@"
`, x.Remote, real, x.CopyRemote))
	if err := os.Chmod(script, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return sample{x, git.New(x.Locations), registry.New(x.Locations), projection.New(x.Locations, x.Helper), audit.New(x.Locations)}
}

func (s sample) check(t *testing.T) {
	t.Helper()
	r, err := s.reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	scan := discovery.Scan(discovery.Roots(s.Home), r.Originals)
	catalog := identity.Resolve(scan, r, identity.ReadEvidence(s.Locations, scan, r))
	checkrun.New(s.g.Inspect, s.g.Fetch, s.reg, s.log.RecordCheckRun).Check(t.Context(), p.Scope{Scan: scan.Outcome, Catalog: catalog, Records: r}, func(e p.Event) {
		if e.Err != nil {
			t.Fatal(e.Err)
		}
	})
}
func (s sample) install(t *testing.T) {
	t.Helper()
	r, err := s.reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	item := p.Registration{Original: s.Original, Install: &p.FirstInstall{ID: r.Managed[0].ID, Root: s.Original.Path, Slug: "probe", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}}}
	impact, err := s.proj.PreviewInstallation([]p.Registration{item}, p.Catalog{}, r)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range s.proj.Install(impact, r) {
		if len(b.Issues) > 0 {
			t.Fatal(b)
		}
	}
}
func (s sample) runner(record p.RecordUpdate) *updaterun.Runner {
	return updaterun.New(s.Locations, s.reg, s.g, s.proj, record)
}
func read(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func TestS1S3S4S8S12S15S18(t *testing.T) {
	s := setup(t)
	s.install(t)
	s.check(t)
	r := s.runner(s.log.RecordUpdate)
	ctx := t.Context()
	selection := p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root, p.CanonicalPath(s.Alias), s.Second.Root}, Originals: []p.CanonicalPath{s.Original.Path, s.Original.Path}}
	review, err := r.Review(ctx, selection)
	if err != nil || len(review.Roots) != 2 || len(review.Roots[0].Candidate.Skills) != 2 || len(review.Roots[0].Readers) == 0 || len(review.Originals) != 1 || len(review.Originals[0].Impact.Targets) != 2 {
		t.Fatal(review, err)
	}
	if err := r.Cancel(review.ID); err != nil {
		t.Fatal(err)
	}
	if r.Apply(ctx, review.ID, func(p.Result) { t.Fatal("取消后发布") }) == nil {
		t.Fatal("取消后可执行")
	}
	again, err := r.Review(ctx, p.UpdateSelection{Roots: selection.Roots})
	if err != nil || len(again.Roots) != 0 || len(again.Excluded) != 2 {
		t.Fatal(again, err)
	}
	s.check(t)
	selection.Roots = selection.Roots[:1]
	review, err = r.Review(ctx, selection)
	if err != nil || len(review.Roots) != 1 || len(review.Originals) != 1 {
		t.Fatal(review, err)
	}
	head := review.Roots[0].Candidate.Tip
	review.Roots[0].Candidate.Tip = "篡改"
	review.Originals[0].Impact.Targets[0].Path = "篡改"
	before := testkit.Git(t, string(s.Second.Root), "rev-parse", "HEAD")
	var results []p.Result
	last, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- r.Apply(ctx, review.ID, func(x p.Result) {
			results = append(results, x)
			if x.Stage == p.UpdateRefresh {
				close(last)
				<-release
			}
		})
	}()
	select {
	case <-last:
	case e := <-done:
		t.Fatal(results, e)
	}
	if r.Apply(ctx, review.ID, func(p.Result) { t.Error("重复发布") }) == nil {
		t.Fatal("重复执行")
	}
	select {
	case <-done:
		t.Fatal("提前返回")
	default:
	}
	close(release)
	if err := <-done; err != nil || len(results) != 3 || results[0].Outcome != p.UpdateSuccess || results[0].Facts.Head != head || results[1].Outcome != p.UpdateSuccess || len(results[2].Readbacks) != 2 || before != testkit.Git(t, string(s.Second.Root), "rev-parse", "HEAD") {
		t.Fatal(results, err)
	}
	records, err := registry.New(s.Locations).Load()
	if err != nil || records.Managed[0].Upstream.Revision != s.Staged.Version.Commit || *records.Originals[0].Anchor == *s.Original.Anchor {
		t.Fatal(records, err)
	}
	for _, b := range results[2].Readbacks {
		if b.Entry != p.Verified || b.Index != p.Verified || read(t, filepath.Join(b.Target.Path, "resource.txt")) != "目标资源\n" {
			t.Fatal(b)
		}
		if b.Target.Claim.Host == p.Claude {
			cmd := exec.Command("./search", "probe")
			cmd.Dir = b.Target.IndexPath
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != filepath.Join(b.Target.Path, "SKILL.md") {
				t.Fatal(string(out), err)
			}
		}
		t.Log(b.Target.Path, b.Target.IndexMode, b.Entry, b.Index)
	}
}

func TestS5S6S13S17(t *testing.T) {
	s := setup(t)
	roots := []p.CanonicalPath{s.First.Root, s.Second.Root}
	for i := 2; i < 6; i++ {
		dir := filepath.Join(filepath.Dir(string(s.First.Root)), fmt.Sprint(i))
		testkit.Git(t, s.Home, "clone", "-q", string(s.First.Root), dir)
		testkit.Git(t, dir, "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
		roots = append(roots, p.CanonicalPath(dir))
	}
	s.check(t)
	gate := testkit.NewWriteGate()
	started, release := gate.Pause(roots[0])
	denied := errors.New("历史拒写")
	r := s.runner(func(e p.UpdateEvent) error {
		if e.Phase == p.UpdateStarted {
			if err := gate.BeforeWrite(t.Context(), e.Checkout); err != nil {
				return err
			}
		}
		if err := s.log.RecordUpdate(e); err != nil {
			return err
		}
		if e.Checkout == roots[0] && e.Phase == p.UpdateTerminal {
			return denied
		}
		return nil
	})
	review, err := r.Review(t.Context(), p.UpdateSelection{Roots: roots})
	if err != nil || len(review.Roots) != 6 {
		t.Fatal(review, err)
	}
	var got []p.Result
	done := make(chan error, 1)
	go func() { done <- r.Apply(t.Context(), review.ID, func(x p.Result) { got = append(got, x) }) }()
	select {
	case <-started:
	case e := <-done:
		t.Fatal(e)
	}
	testkit.Write(t, filepath.Join(string(roots[1]), "README"), "本地")
	testkit.Git(t, string(roots[2]), "commit", "--allow-empty", "-qm", "分叉")
	remote := filepath.Join(string(roots[3]), ".git", "isolated")
	testkit.Git(t, s.Home, "clone", "-q", s.Remote, remote)
	testkit.Git(t, remote, "commit", "--allow-empty", "-qm", "漂移")
	lock := filepath.Join(string(roots[4]), ".git", "index.lock")
	testkit.Write(t, lock, "lock")
	release()
	if err := <-done; err != nil || len(got) != 6 || !errors.Is(got[0].HistoryErr, denied) {
		t.Fatal(err, got)
	}
	history, err := s.log.History()
	if err != nil {
		t.Fatal(err)
	}
	for i, code := range []p.UpdateFailure{"", p.PreconditionChanged, p.PreconditionChanged, p.TipChanged, p.LockBusy, ""} {
		x := got[i]
		u := history.Items[5-i].Update
		if x.Path != roots[i] || x.FailureReason != code || (x.Outcome == p.UpdateSuccess) != (code == "") || u == nil || u.RunID != x.RunID || u.Checkout != x.Path || u.Plan.TargetSHA != review.Roots[i].Candidate.Tip {
			t.Fatal(i, x, u)
		}
		t.Log(x.Path, x.RunID, x.Outcome, x.Reason, x.HistoryErr)
	}
	if read(t, filepath.Join(string(roots[1]), "README")) != "本地" {
		t.Fatal("覆盖本地编辑")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	s.check(t)
	retry, err := r.Review(t.Context(), p.UpdateSelection{Roots: roots[4:5]})
	if err != nil || len(retry.Roots) != 1 {
		t.Fatal(retry, err)
	}
	if err := r.Apply(t.Context(), retry.ID, func(x p.Result) { got = append(got, x) }); err != nil || len(got) != 7 || got[6].RunID == got[4].RunID || got[6].Outcome != p.UpdateSuccess {
		t.Fatal(got, err)
	}
	h, err := s.log.History()
	if err != nil || !slices.ContainsFunc(h.Items, func(it audit.Item) bool {
		return it.Update != nil && it.Update.RunID == got[4].RunID && it.Outcome == "failed"
	}) {
		t.Fatal(h, err)
	}
}

func TestS2S9S10MissingMemberAndEditedCopy(t *testing.T) {
	s := setup(t)
	s.install(t)
	s.check(t)
	r := s.runner(s.log.RecordUpdate)
	sel := p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root}, Originals: []p.CanonicalPath{s.Original.Path}}
	testkit.Git(t, s.Remote, "rm", "-qr", "extra")
	testkit.Git(t, s.Remote, "commit", "-qm", "删除成员")
	rev, err := r.Review(t.Context(), sel)
	if err != nil || len(rev.Roots) != 0 || len(rev.Excluded) != 1 || !strings.Contains(rev.Excluded[0].Reason, "extra") || len(rev.Originals) != 1 {
		t.Fatal(rev, err)
	}
	script := filepath.Join(string(s.Original.Path), "scripts", "run")
	testkit.Write(t, script, "手改")
	var results []p.Result
	if err := r.Apply(t.Context(), rev.ID, func(x p.Result) { results = append(results, x) }); err != nil || len(results) != 1 || results[0].Outcome != p.UpdateFailed || read(t, script) != "手改" {
		t.Fatal(results, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Review(ctx, sel); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := r.Review(t.Context(), sel); err == nil {
		t.Fatal("缺少 Git 仍核对")
	}
}

func TestS3S7S15S17CurrentAndInterrupted(t *testing.T) {
	s := setup(t)
	s.check(t)
	sel := p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root, s.Second.Root}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := s.runner(func(e p.UpdateEvent) error {
		err := s.log.RecordUpdate(e)
		if e.Checkout == s.Second.Root && e.Phase == p.UpdateStarted {
			cancel()
		}
		return err
	})
	rev, err := r.Review(ctx, sel)
	if err != nil || len(rev.Roots) != 2 {
		t.Fatal(rev, err)
	}
	testkit.Git(t, string(s.First.Root), "merge", "--ff-only", rev.Roots[0].Candidate.Tip)
	var got []p.Result
	err = r.Apply(ctx, rev.ID, func(x p.Result) {
		got = append(got, x)
		if _, err := r.Review(ctx, sel); err == nil {
			t.Error("发布期间接受第二次核对")
		}
	})
	if !errors.Is(err, context.Canceled) || len(got) != 1 || got[0].Outcome != p.UpdateSkipped || strings.TrimSpace(testkit.Git(t, string(s.Second.Root), "rev-parse", "HEAD")) != rev.Roots[1].Candidate.Head {
		t.Fatal(got, err)
	}
	history, err := s.log.History()
	if err != nil || history.Items[0].Outcome != "interrupted-unknown" || !history.Items[1].Update.Noop {
		t.Fatal(history, err)
	}
	retry, err := r.Review(t.Context(), p.UpdateSelection{Roots: sel.Roots[:1]})
	if err != nil || retry.ID != "" || len(retry.Excluded) != 1 || retry.Excluded[0].Outcome != p.UpdateSkipped {
		t.Fatal(retry, err)
	}
}

func TestS11S17Denied(t *testing.T) {
	s := setup(t)
	s.install(t)
	s.check(t)
	r := s.runner(s.log.RecordUpdate)
	rev, err := r.Review(t.Context(), p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root}, Originals: []p.CanonicalPath{s.Original.Path}})
	if err != nil || len(rev.Roots) != 1 || len(rev.Originals) != 1 {
		t.Fatal(rev, err)
	}
	dir := filepath.Join(s.ConfigDir, "com.dimon.kitmesh")
	file := filepath.Join(dir, "registry.json")
	before := read(t, file)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	var got []p.Result
	err = r.Apply(t.Context(), rev.ID, func(x p.Result) { got = append(got, x) })
	if err != nil || len(got) != 2 || got[0].Outcome != p.UpdateSuccess || got[0].HistoryErr == nil || got[1].Stage != p.UpdateReplace || got[1].Outcome != p.UpdateFailed || got[1].HistoryErr == nil || before != read(t, file) || read(t, filepath.Join(string(s.Original.Path), "scripts", "run")) != "echo old\n" {
		t.Fatal(got, err)
	}
	t.Log(got[0].Facts.Head, got[0].HistoryErr, got[1].Reason)
}

func TestS12MixedRefresh(t *testing.T) {
	s := setup(t)
	s.install(t)
	remote := filepath.Join(s.Home, "managed-upstream")
	file := filepath.Join(remote, "managed", "SKILL.md")
	testkit.Write(t, file, "---\nname: managed\ndescription: old-version\n---\n旧版\n")
	testkit.Repository(t, remote, "")
	root := p.CanonicalPath(filepath.Join(s.ConfigDir, "com.dimon.kitmesh", "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3"))
	testkit.Git(t, s.Home, "clone", "-q", remote, string(root))
	testkit.Git(t, string(root), "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
	original, err := discovery.OriginalAt(p.CanonicalPath(filepath.Join(string(root), "managed")))
	if err != nil {
		t.Fatal(err)
	}
	items := []p.Registration{{Original: original, Install: &p.FirstInstall{Root: root, ID: p.SkillID{Source: s.First.Source, RelativeDir: "managed"}, Slug: "managed", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}}}}
	records, err := s.reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	impact, err := s.proj.PreviewInstallation(items, p.Catalog{}, records)
	if err != nil {
		t.Fatal(err)
	}
	records, err = s.reg.Commit(registry.RegisterOriginals(items))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range s.proj.Install(impact, records) {
		if b.Entry != p.Verified || b.Index != p.Verified {
			t.Fatal(b)
		}
	}
	testkit.Write(t, file, "---\nname: managed\ndescription: new-version\n---\n新版\n")
	testkit.Git(t, remote, "commit", "-qam", "新版本")
	testkit.Git(t, s.Home, "clone", "-q", remote, filepath.Join(string(root), ".git", "isolated"))
	s.check(t)
	r := s.runner(s.log.RecordUpdate)
	rev, err := r.Review(t.Context(), p.UpdateSelection{Roots: []p.CanonicalPath{root, s.Second.Root}, Originals: []p.CanonicalPath{s.Original.Path}})
	if err != nil || len(rev.Roots) != 2 || len(rev.Roots[0].Impact.Targets) != 2 || len(rev.Originals) != 1 {
		t.Fatal(rev, err)
	}
	before := testkit.Git(t, string(s.First.Root), "rev-parse", "HEAD")
	testkit.Write(t, filepath.Join(string(s.Second.Root), ".git", "index.lock"), "lock")
	var got []p.Result
	err = r.Apply(t.Context(), rev.ID, func(x p.Result) { got = append(got, x) })
	if err != nil || len(got) != 4 || got[0].Outcome != p.UpdateSuccess || got[1].FailureReason != p.LockBusy || got[2].Outcome != p.UpdateSuccess || got[3].Stage != p.UpdateRefresh || len(got[3].Readbacks) != 4 || before != testkit.Git(t, string(s.First.Root), "rev-parse", "HEAD") {
		t.Fatal(got, err)
	}
	for _, b := range got[3].Readbacks {
		if b.Entry != p.Verified || b.Index != p.Verified || b.Target.Root != root && b.Target.Root != s.Original.Path {
			t.Fatal(b)
		}
		if b.Target.Root == root && !strings.Contains(read(t, filepath.Join(b.Target.Path, "SKILL.md")), "新版") {
			t.Fatal(b)
		}
		t.Log(b.Target.Path, b.Target.IndexMode, b.Entry, b.Index)
	}
}

func TestS2S6MappingChangedWithinRoot(t *testing.T) {
	s := setup(t)
	path := p.CanonicalPath(filepath.Join(s.Home, ".claude", "skills", "mapped"))
	testkit.Write(t, filepath.Join(string(path), "SKILL.md"), "---\nname: mapped\ndescription: 本地复制\n---\n正文\n")
	s.check(t)
	old := p.SkillID{Source: s.First.Source}
	if _, err := s.reg.Commit(registry.AddMapping(path, old)); err != nil {
		t.Fatal(err)
	}
	r := s.runner(s.log.RecordUpdate)
	rev, err := r.Review(t.Context(), p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root}, Originals: []p.CanonicalPath{path}})
	if err != nil || len(rev.Roots) != 1 || len(rev.Excluded) != 1 || len(rev.Originals) != 0 {
		t.Fatal(rev, err)
	}
	if _, err := s.reg.Commit(registry.RemoveMapping(path, old)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reg.Commit(registry.AddMapping(path, p.SkillID{Source: s.First.Source, RelativeDir: "extra"})); err != nil {
		t.Fatal(err)
	}
	var got []p.Result
	err = r.Apply(t.Context(), rev.ID, func(x p.Result) { got = append(got, x) })
	if err != nil || len(got) != 1 || got[0].FailureReason != p.PreconditionChanged || strings.TrimSpace(testkit.Git(t, string(s.First.Root), "rev-parse", "HEAD")) != rev.Roots[0].Candidate.Head {
		t.Fatal(got, err)
	}
}

func TestS7AllFailed(t *testing.T) {
	s := setup(t)
	roots := []p.CanonicalPath{s.First.Root, s.Second.Root}
	for _, name := range []string{"command", "verify"} {
		dir := filepath.Join(filepath.Dir(string(s.First.Root)), name)
		testkit.Git(t, s.Home, "clone", "-q", string(s.First.Root), dir)
		testkit.Git(t, dir, "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
		roots = append(roots, p.CanonicalPath(dir))
	}
	s.check(t)
	r := s.runner(s.log.RecordUpdate)
	review, err := r.Review(t.Context(), p.UpdateSelection{Roots: roots})
	if err != nil || len(review.Roots) != 4 {
		t.Fatal(review, err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	cmd := filepath.Join(bin, "git")
	testkit.Write(t, cmd, fmt.Sprintf(`#!/bin/sh
git="%s"
case "$PWD $* " in
 */first\ *" fetch "*) exit 1;;
 */second\ *" merge "*) "$git" -c user.name=Test -c user.email=test@example.invalid commit --allow-empty -qm fork;;
 */command\ *" merge "*) exit 2;;
 */verify\ *" merge "*) "$git" "$@" && echo edited > SKILL.md; exit $?;;
esac
exec "$git" "$@"
`, git))
	if err := os.Chmod(cmd, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.invalid")
	var got []p.Result
	err = r.Apply(t.Context(), review.ID, func(x p.Result) { got = append(got, x) })
	if err != nil || len(got) != 4 {
		t.Fatal(got, err)
	}
	for i, code := range []p.UpdateFailure{p.FetchFailure, p.FFRejected, p.CommandFailure, p.UpdateVerificationFailed} {
		if got[i].Outcome != p.UpdateFailed || got[i].FailureReason != code || got[i].Facts == nil || len(got[i].Readbacks) != 0 {
			t.Fatal(i, got[i])
		}
		t.Log(got[i].Path, got[i].Stage, code, got[i].Facts.Head)
	}
}
