//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func updateSample(t *testing.T) testkit.Update {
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
echo "$PWD $*" >> "%s/commands"
exec "%s" -c "url.file://$remote.insteadOf=https://example.invalid/Demo/Repo.git" -c "url.file://%s.insteadOf=https://github.com/Demo/Tools.git" "$@"
`, x.Remote, x.Home, real, x.CopyRemote))
	if err := os.Chmod(script, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return x
}

func updateBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// 同一登记内让 A 有已安装的入口，B 保留实际占锁的工作树，C 有本地修改。
func TestUpdatesS13(t *testing.T) {
	x := updateSample(t)
	remote := filepath.Join(x.Home, "managed-upstream")
	file := filepath.Join(remote, "managed", "SKILL.md")
	testkit.Write(t, file, "---\nname: managed\ndescription: old-version\n---\n旧版\n")
	testkit.Repository(t, remote, "")
	root := p.CanonicalPath(filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3"))
	testkit.Git(t, x.Home, "clone", "-q", remote, string(root))
	testkit.Git(t, string(root), "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
	original, err := discovery.OriginalAt(p.CanonicalPath(filepath.Join(string(root), "managed")))
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(x.Locations)
	r, err := reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := projection.New(x.Locations, x.Helper)
	items := []p.Registration{{Original: original, Install: &p.FirstInstall{Root: root, ID: p.SkillID{Source: x.First.Source, RelativeDir: "managed"}, Slug: "managed", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}}}}
	impact, err := proj.PreviewInstallation(items, p.Catalog{}, r)
	if err != nil {
		t.Fatal(err)
	}
	r, err = reg.Commit(registry.RegisterOriginals(items))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range proj.Install(impact, r) {
		if !Installed(b) {
			t.Fatal(b)
		}
	}
	installUpdateCopy(t, x, r)
	testkit.Write(t, file, "---\nname: managed\ndescription: new-version\n---\n新版\n")
	testkit.Git(t, remote, "commit", "-qam", "新版本")
	testkit.Git(t, x.Home, "clone", "-q", remote, filepath.Join(string(root), ".git", "isolated"))
	probe := filepath.Join(string(x.Original.Path), "scripts", "run")
	testkit.Write(t, probe, "local\n")
	entry := filepath.Join(x.Home, ".codex", "skills", "probe", "scripts", "run")
	before := updateBytes(t, entry)
	a := Open(x.Locations)
	a.WindowOpened()
	b := x.Second.Root
	head := func(path string) string { return strings.TrimSpace(testkit.Git(t, path, "rev-parse", "HEAD")) }
	oldB := head(string(b))
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{root, b}, Originals: []p.CanonicalPath{x.Original.Path}})
	rev := a.Model().Updates.Review
	if rev.ID == "" || len(rev.Roots) != 2 || len(rev.Excluded) != 1 || rev.Excluded[0].Path != x.Original.Path {
		t.Fatal(rev, a.Model().Updates.Err)
	}
	lock := filepath.Join(string(b), ".git", "index.lock")
	testkit.Write(t, lock, "lock")
	a.ConfirmUpdates(rev.ID)
	got := a.Model().Updates.Results
	if len(got) != 3 || got[0].Outcome != p.UpdateSuccess || got[1].FailureReason != p.LockBusy || got[2].Stage != p.UpdateRefresh || len(got[2].Readbacks) != 1 || !Installed(got[2].Readbacks[0]) || head(string(root)) != head(remote) || head(string(b)) != oldB {
		t.Fatal(got)
	}
	read := got[2].Readbacks[0]
	if !strings.Contains(updateBytes(t, filepath.Join(read.Target.Path, "SKILL.md")), "新版") {
		t.Fatal(read)
	}
	t.Log("首轮", root, head(string(root)), read.Target.Path, read.Entry, read.Index, b, oldB, got[1].RunID, got[1].FailureReason)
	commands := filepath.Join(x.Home, "commands")
	previous := updateBytes(t, commands)
	a.OpenHistory()
	for _, it := range a.Model().Activity.Items {
		if it.Update != nil && it.Update.RunID == got[1].RunID && it.Outcome == "failed" && it.Update.Checkout == b && it.Update.Plan != nil && it.Update.Plan.CurrentHeadSHA == oldB {
			a.SelectRecord(it.ID)
			a.LocateSkill(it.ID)
			break
		}
	}
	if m := a.Model(); m.Located == nil || m.Located.Root != b || updateBytes(t, commands) != previous {
		t.Fatal(m.Located, m.Activity)
	}
	a.CloseLocation()
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	a.CheckNow()
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{b}})
	next := a.Model().Updates.Review
	if next.ID == "" || next.ID == rev.ID || len(next.Roots) != 1 {
		t.Fatal(next)
	}
	a.ConfirmUpdates(next.ID)
	second := a.Model().Updates.Results
	if len(second) != 1 || second[0].Outcome != p.UpdateSuccess || second[0].Path != b || head(string(b)) != head(x.Remote) || updateBytes(t, probe) != "local\n" || updateBytes(t, entry) != before || strings.Count(updateBytes(t, commands), " merge --ff-only ") != strings.Count(previous, " merge --ff-only ")+1 {
		t.Fatal(second)
	}
	a.OpenHistory()
	outcomes := map[string]string{}
	for _, it := range a.Model().Activity.Items {
		if it.Update != nil {
			outcomes[it.Update.RunID] = it.Outcome
		}
	}
	if len(outcomes) != 4 || outcomes[got[0].RunID] != "success" || outcomes[got[1].RunID] != "failed" || outcomes[second[0].RunID] != "success" {
		t.Fatal(outcomes)
	}
	t.Log("次轮", b, head(string(b)), second[0].RunID, outcomes, "C", probe, entry, before)
}

func TestUpdatesSelectionCancelAndRescan(t *testing.T) {
	x := updateSample(t)
	a := Open(x.Locations)
	a.WindowOpened()
	a.Search("probe")
	all := a.Model().AllUpdates()
	if len(all.Roots) != 2 || len(all.Originals) != 1 || len(a.Model().HiddenUpdates(all).Roots) != 2 {
		t.Fatal(all, a.Model().Copies)
	}
	a.ToggleUpdate(x.First.Root)
	a.ToggleUpdate(x.Original.Path)
	a.ToggleUpdate(x.First.Root)
	if s := a.Model().SelectedUpdates; len(s.Roots) != 0 || len(s.Originals) != 1 {
		t.Fatal(s)
	}
	a.ReviewUpdates(all)
	id := a.Model().Updates.Review.ID
	if id == "" {
		t.Fatal(a.Model().Updates)
	}
	a.CancelUpdates(id)
	a.ConfirmUpdates(id)
	if m := a.Model(); m.Updates.Phase != UpdateCancelled || len(m.SelectedUpdates.Originals) != 0 || len(m.Candidates()) != 0 || len(m.Updates.Results) != 0 {
		t.Fatal(m.Updates)
	}
	a.CheckNow()
	checks := 0
	inspect := a.inspectCheckout
	a.inspectCheckout = func(ctx context.Context, c p.Checkout) (p.Facts, error) { checks++; return inspect(ctx, c) }
	wait := desktop(t, a)
	a.ReviewUpdates(all)
	a.CheckNow()
	a.Search("")
	a.SelectScope(Projects)
	a.Search("probe")
	a.Read(a.Model().Library.Groups[0].Rows[0].RowID, "SKILL.md")
	wait(func(m SkillReadModel) bool {
		return m.Updates.Phase == UpdateShown || m.Updates.Phase == UpdateReported
	})
	rev := a.Model().Updates.Review
	if rev.ID == "" || len(rev.Originals) != 1 || a.Model().Progress != nil || a.ConfirmExposure(ExposureReview{}) == nil {
		t.Fatal(rev)
	}
	a.WindowClosed()
	a.WindowOpened()
	a.ConfirmUpdates(rev.ID)
	a.ConfirmUpdates(rev.ID)
	a.CancelUpdates(rev.ID)
	a.Rescan()
	wait(func(m SkillReadModel) bool {
		return m.Updates.Phase == UpdateReported && (m.Reader == nil || !m.Reader.ReadingFile)
	})
	m := a.Model()
	if checks != 2 || m.Query != "probe" || m.Scope != Projects || m.Reader == nil || m.Reader.Err != nil || !slices.Contains(m.Reader.Files, "resource.txt") || updateBytes(t, filepath.Join(string(x.Original.Path), "scripts", "run")) != "echo new\n" || len(m.Updates.Results) < 3 || m.Updates.ScanErr != nil {
		t.Fatal(checks, m.Reader, m.Updates)
	}
}

func installUpdateCopy(t *testing.T, x testkit.Update, r p.Records) {
	proj := projection.New(x.Locations, x.Helper)
	copyItems := []p.Registration{{Original: x.Original, Install: &p.FirstInstall{ID: p.SkillID{Source: p.SourceKey(x.Original.Path)}, Root: x.Original.Path, Slug: "probe", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}}}}
	ci, err := proj.PreviewInstallation(copyItems, p.Catalog{}, r)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range proj.Install(ci, r) {
		if !Installed(b) {
			t.Fatal(b)
		}
	}
}

func TestUpdatesTerminateS16(t *testing.T) {
	for _, phase := range []string{"T14", "T15", "T16", "T17"} {
		t.Run(phase, func(t *testing.T) {
			x := updateSample(t)
			r, err := registry.New(x.Locations).Load()
			if err != nil {
				t.Fatal(err)
			}
			installUpdateCopy(t, x, r)
			a := Open(x.Locations)
			a.WindowOpened()
			all := a.Model().AllUpdates()
			if len(all.Roots) != 2 || len(all.Originals) != 1 {
				t.Fatal(all)
			}
			if phase == "T17" {
				all.Roots = nil
			}
			if phase != "T14" {
				a.ReviewUpdates(all)
				if a.Model().Updates.Review.ID == "" {
					t.Fatal(a.Model().Updates)
				}
			}
			git, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			file := filepath.Join(bin, "git")
			pids := filepath.Join(bin, "pids")
			testkit.Write(t, file, fmt.Sprintf(`#!/bin/sh
case "%s $PWD $* " in
"T14 "*" fetch "*|"T16 %s "*" fetch "*)
 exec "%s" -c 'alias.pause=!echo $$ $PPID > "%s"; exec /bin/sleep 60' pause ;;
esac
exec "%s" "$@"
`, phase, x.Second.Root, git, pids, git))
			if err := os.Chmod(file, 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			queue := make(chan func(), 16)
			a.post = func(f func()) {
				if phase == "T17" {
					testkitPath := filepath.Join(bin, "git")
					if err := os.WriteFile(testkitPath, []byte(fmt.Sprintf("#!/bin/sh\nexec %q -c 'alias.pause=!echo $$ $PPID > \"%s\"; exec /bin/sleep 60' pause\n", git, pids)), 0755); err != nil {
						t.Error(err)
					}
				}
				queue <- f
			}
			id := a.Model().Updates.Review.ID
			if phase == "T14" {
				a.ReviewUpdates(all)
			} else if phase != "T15" {
				a.ConfirmUpdates(id)
			}
			var ids []string
			if phase != "T15" {
				for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
					data, _ := os.ReadFile(pids)
					ids = strings.Fields(string(data))
					if len(ids) == 2 {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			a.TerminateInFlight()
			for len(queue) > 0 {
				(<-queue)()
			}
			a.ConfirmUpdates(id)
			if phase != "T15" && len(ids) != 2 {
				t.Fatal("未到真实 Git 阻塞点", phase)
			}
			for _, id := range ids {
				pid, err := strconv.Atoi(id)
				if err != nil || pid <= 0 {
					t.Fatal(ids)
				}
				for deadline := time.Now().Add(time.Second); syscall.Kill(pid, 0) == nil && time.Now().Before(deadline); {
					time.Sleep(10 * time.Millisecond)
				}
				if syscall.Kill(pid, 0) != syscall.ESRCH {
					t.Fatal("进程未回收", pid)
				}
			}
			t.Setenv("PATH", strings.TrimPrefix(os.Getenv("PATH"), bin+":"))
			reopened := Open(x.Locations)
			reopened.OpenHistory()
			var outcomes []string
			for _, it := range reopened.Model().Activity.Items {
				if it.Update != nil {
					outcomes = append(outcomes, it.Outcome)
				}
			}
			expected := map[string]string{"T16": "interrupted-unknown success", "T17": "success"}
			if strings.Join(outcomes, " ") != expected[phase] || len(a.Model().Updates.Results) != 0 || reopened.Model().Updates.Review.ID != "" {
				t.Fatal(outcomes, a.Model().Updates)
			}
			for _, c := range []p.Checkout{x.First, x.Second} {
				f := reopened.Model().ByRoot[c.Root].Facts
				if (f.Head == f.TrackingSHA) != (phase == "T16" && c == x.First) {
					t.Fatal(c, f)
				}
			}
			if _, err := os.Stat(filepath.Join(string(x.Original.Path), "resource.txt")); (err == nil) != (phase == "T17") {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(x.Home, ".codex", "skills", "probe", "resource.txt")); !os.IsNotExist(err) {
				t.Fatal("退出后刷新了入口", err)
			}
			t.Log(phase, ids, outcomes)
		})
	}
}

func TestUpdatesRetainIdentity(t *testing.T) {
	x := updateSample(t)
	a := Open(x.Locations)
	a.WindowOpened()
	all := a.Model().AllUpdates()
	for _, dir := range []p.CanonicalPath{x.First.Root, x.Second.Root, x.Original.Path} {
		a.ToggleUpdate(dir)
	}
	a.Rescan()
	if m := a.Model(); len(m.SelectedUpdates.Roots) != 2 || len(m.SelectedUpdates.Originals) != 1 {
		t.Fatal(m.SelectedUpdates)
	}
	moved := filepath.Join(x.Home, "moved")
	if err := os.Rename(string(x.First.Root), moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(string(x.Second.Root), string(x.First.Root)); err != nil {
		t.Fatal(err)
	}
	m := a.Model()
	m.Records.Managed = slices.Clone(m.Records.Managed)
	m.Records.Managed[0].Upstream = nil
	a.model.Set(m)
	a.ReviewUpdates(p.UpdateSelection{Roots: all.Roots[:1], Originals: all.Originals})
	if got := a.Model().Updates.Review; got.ID != "" || len(got.Excluded) != 2 || got.Excluded[0].Path != x.First.Root {
		t.Fatal("旧选择被转给另一根", got)
	}
	excluded := a.Model().Updates.Review.Excluded
	a.OpenHistory()
	seen := map[p.CanonicalPath]string{}
	for _, it := range a.Model().Activity.Items {
		u := it.Update
		if u == nil {
			continue
		}
		if it.Outcome != "failed" || u.FailureReason != "identity-changed" || u.Plan != nil || seen[u.Checkout] != "" || u.RunID == "" {
			t.Fatal(it, u)
		}
		switch u.Checkout {
		case x.First.Root:
			if it.Target.Source != x.First.Source || u.Branch != "main" || u.Upstream != m.ByRoot[x.First.Root].Facts.Identity.UpstreamRef {
				t.Fatal(it, u)
			}
		case x.Original.Path:
			if it.Target.Source != p.SourceKey(x.Original.Path) || u.Branch != "Demo/Tools" || u.Upstream != "probe/SKILL.md" {
				t.Fatal(it, u)
			}
		default:
			t.Fatal(u)
		}
		seen[u.Checkout] = u.RunID
	}
	if len(seen) != 2 || seen[x.First.Root] == seen[x.Original.Path] || seen[x.First.Root] != excluded[0].RunID || seen[x.Original.Path] != excluded[1].RunID {
		t.Errorf("阻断记录 %v", seen)
	}
	a.CloseHistory()
	history := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "audit-history.json")
	raw := updateBytes(t, history)
	for root, id := range seen {
		if strings.Count(raw, id) != 1 {
			t.Fatal("每项阻断只追加终态", root, id)
		}
		t.Log("阻断终态", root, id)
	}
	if err := os.Remove(history); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(history, 0700); err != nil {
		t.Fatal(err)
	}
	a.ReviewUpdates(p.UpdateSelection{Originals: all.Originals})
	if r := a.Model().Updates.Review.Excluded[0]; r.HistoryErr == nil || r.FailureReason != p.IdentityChanged {
		t.Fatal("拒写", r)
	}
}

func TestUpdatesDisclosedAndAllFailed(t *testing.T) {
	x := updateSample(t)
	a := Open(x.Locations)
	a.WindowOpened()
	one := p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}}
	a.ReviewUpdates(one)
	review := a.Model().Updates.Review
	if len(review.Roots) != 1 || len(review.Roots[0].Candidate.Skills) != 2 {
		t.Fatal(review)
	}
	a.CancelUpdates(review.ID)
	a.Rescan()
	if len(a.Model().Candidates()) != 1 {
		t.Fatal("重扫恢复了已取消的检查")
	}
	a.CheckNow()
	a.UpdateCheckout(review.Roots[0])
	m := a.Model()
	if m.Updates.Phase != UpdateReported || len(m.Updates.Results) != 1 || m.Updates.Results[0].Outcome != p.UpdateSuccess || m.ByRoot[x.First.Root].Facts.Head != review.Roots[0].Candidate.Tip {
		t.Fatal(m.Updates)
	}
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.Second.Root}})
	id := a.Model().Updates.Review.ID
	if id == "" {
		t.Fatal(a.Model().Updates)
	}
	testkit.Write(t, filepath.Join(string(x.Second.Root), ".git", "index.lock"), "lock")
	checks := 0
	inspect := a.inspectCheckout
	a.inspectCheckout = func(ctx context.Context, c p.Checkout) (p.Facts, error) { checks++; return inspect(ctx, c) }
	a.ConfirmUpdates(id)
	if m := a.Model(); checks != 2 || len(m.Updates.Results) != 1 || m.Updates.Results[0].FailureReason != p.LockBusy || len(m.Candidates()) != 0 {
		t.Fatal(checks, m.Updates)
	}
}

func TestUpdatesChangedDisclosure(t *testing.T) {
	x := updateSample(t)
	a := Open(x.Locations)
	a.WindowOpened()
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}})
	rev := a.Model().Updates.Review
	if len(rev.Roots) != 1 {
		t.Fatal(rev)
	}
	a.CancelUpdates(rev.ID)
	a.CheckNow()
	testkit.Write(t, filepath.Join(x.Remote, "README"), "第四版\n")
	testkit.Git(t, x.Remote, "commit", "-qam", "第四版")
	a.UpdateCheckout(rev.Roots[0])
	m := a.Model()
	if m.Updates.Phase != UpdateReported || len(m.Updates.Review.Excluded) != 1 || strings.TrimSpace(testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD")) != rev.Roots[0].Candidate.Head {
		t.Fatal(m.Updates)
	}
	a.OpenHistory()
	var outcomes []string
	for _, it := range a.Model().Activity.Items {
		if it.Update != nil {
			outcomes = append(outcomes, it.Outcome)
		}
	}
	if !slices.Equal(outcomes, []string{"failed", "cancelled"}) {
		t.Fatal(outcomes)
	}
}

func TestUpdatesDiskLostBindingS17(t *testing.T) {
	x := updateSample(t)
	a := Open(x.Locations)
	a.WindowOpened()
	sel := a.Model().AllUpdates()
	if len(sel.Originals) != 1 {
		t.Fatal(sel)
	}
	dir := filepath.Join(x.ConfigDir, "com.dimon.kitmesh")
	file := filepath.Join(dir, "registry.json")
	var d map[string]any
	if err := json.Unmarshal([]byte(updateBytes(t, file)), &d); err != nil {
		t.Fatal(err)
	}
	delete(d["managedSkills"].([]any)[0].(map[string]any), "githubUpstream")
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	before := a.Model().Records.Managed[0]
	if before.Upstream == nil {
		t.Fatal("应保留所见关联")
	}
	review := func() p.Result {
		t.Helper()
		a.ReviewUpdates(p.UpdateSelection{Originals: sel.Originals})
		v := a.Model().Updates
		if v.Err != nil || v.Review.ID != "" || len(v.Review.Excluded) != 1 {
			t.Fatal(v)
		}
		r := v.Review.Excluded[0]
		if r.Path != x.Original.Path || r.Stage != p.UpdateReview || r.Outcome != p.UpdateFailed || r.FailureReason != p.IdentityChanged || r.RunID == "" {
			t.Fatal(r)
		}
		return r
	}
	first := review()
	if first.HistoryErr != nil {
		t.Fatal(first.HistoryErr)
	}
	a.OpenHistory()
	count := 0
	for _, it := range a.Model().Activity.Items {
		u := it.Update
		if u == nil {
			continue
		}
		count++
		if it.Outcome != "failed" || u.RunID != first.RunID || u.Checkout != x.Original.Path || u.Plan != nil || it.Target != before.ID || u.Branch != before.Upstream.Repository || u.Upstream != before.Upstream.File || u.FailureReason != string(first.FailureReason) {
			t.Fatal(it, u)
		}
		t.Log(u.RunID, u.Checkout, u.Branch, u.Upstream, u.FailureReason)
	}
	a.CloseHistory()
	history := filepath.Join(dir, "audit-history.json")
	if count != 1 || strings.Count(updateBytes(t, history), first.RunID) != 1 {
		t.Error("阻断只应写一条终态", count)
	}
	if err := os.Remove(history); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(history, 0700); err != nil {
		t.Fatal(err)
	}
	if second := review(); second.HistoryErr == nil || second.FailureReason != first.FailureReason || second.RunID == first.RunID {
		t.Fatal("拒写应单列", second)
	}
}
