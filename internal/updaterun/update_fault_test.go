package updaterun_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/updaterun"
)

func faultGit(t *testing.T, body string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	testkit.Script(t, filepath.Join(bin, "git"), fmt.Sprintf("git=%q\n%s\nexec \"$git\" \"$@\"\n", git, body))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func gitHead(t *testing.T, root p.CanonicalPath) string {
	t.Helper()
	return strings.TrimSpace(testkit.Git(t, string(root), "rev-parse", "HEAD"))
}

func applyFaultBatch(t *testing.T, r *updaterun.Runner, id p.ReviewID) []p.Result {
	t.Helper()
	var results []p.Result
	if err := r.Apply(t.Context(), id, func(v p.Result) {
		results = append(results, v)
		t.Logf("%s %s %s %s %s %s", v.Path, v.RunID, v.Stage, v.Outcome, v.FailureReason, v.Reason)
	}); err != nil {
		t.Fatal(err)
	}
	return results
}

func checkUpdateFailure(t *testing.T, got p.Result, path p.CanonicalPath, stage p.UpdateStage, code p.UpdateFailure, reason string) {
	t.Helper()
	if got.Path != path || got.RunID == "" || got.Stage != stage || got.Outcome != p.UpdateFailed ||
		got.FailureReason != code || !strings.Contains(got.Reason, reason) || got.Recovery == "" ||
		got.HistoryErr != nil || len(got.Readbacks) != 0 {
		t.Fatalf("预期 %s %s %s (%s)，实际 %+v", path, stage, code, reason, got)
	}
}

func installFaultRoots(t *testing.T, s sample, checkouts []p.Checkout) {
	t.Helper()
	var items []p.Registration
	for _, checkout := range checkouts {
		original, err := discovery.OriginalAt(checkout.Root)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, p.Registration{Original: original, Install: &p.FirstInstall{
			Root: checkout.Root, ID: p.SkillID{Source: checkout.Source},
			Slug: filepath.Base(string(checkout.Root)), Targets: map[p.Host]p.ExposureLevel{p.Claude: p.Indexed},
		}})
	}
	records, err := s.reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	impact, err := s.proj.PreviewInstallation(items, p.Catalog{}, records)
	if err != nil || len(impact.Targets) != len(items) {
		t.Fatal(impact, err)
	}
	records, err = s.reg.Commit(registry.RegisterOriginals(items))
	if err != nil {
		t.Fatal(err)
	}
	for _, rb := range s.proj.Install(impact, records) {
		if rb.Entry != p.Verified || rb.Index != p.Verified {
			t.Fatal(rb)
		}
	}
}

type watchedFile struct {
	text string
	info os.FileInfo
}

func watchFiles(t *testing.T, paths ...string) func() {
	t.Helper()
	files := make(map[string]watchedFile)
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		files[path] = watchedFile{read(t, path), info}
	}
	return func() {
		t.Helper()
		for path, old := range files {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(old.info, info) || !old.info.ModTime().Equal(info.ModTime()) || old.text != read(t, path) {
				t.Fatalf("发生未获准的写入 %s", path)
			}
		}
	}
}

func TestS6RunnerMemberEntryReaderDrift(t *testing.T) {
	for _, name := range []string{"成员", "入口", "读者"} {
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			s.install(t)
			added := filepath.Join(string(s.First.Root), "added")
			if name == "成员" {
				if err := os.Mkdir(added, 0755); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(s.Home, ".agents", "skills", "added")
				if err := os.Symlink(added, link); err != nil {
					t.Fatal(err)
				}
			}
			installFaultRoots(t, s, []p.Checkout{s.First})
			s.check(t)
			r := s.runner(s.log.RecordUpdate)
			review, err := r.Review(t.Context(), p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root, s.Second.Root}})
			if err != nil || len(review.Roots) != 2 || len(review.Excluded) != 0 ||
				len(review.Roots[0].Impact.Targets) != 1 || len(review.Roots[0].Readers) == 0 {
				t.Fatal(review, err)
			}
			entry := review.Roots[0].Impact.Targets[0]
			original := filepath.Join(string(s.First.Root), "SKILL.md")
			entryFile := filepath.Join(entry.Path, "SKILL.md")
			reason := "使用位置、读者或保护范围已变化"
			driftedFile := entryFile
			switch name {
			case "成员":
				reason = "检出或技能成员已变化"
				driftedFile = filepath.Join(added, "SKILL.md")
				testkit.Write(t, driftedFile, "---\nname: added\ndescription: 确认后新增的成员\n---\n")
			case "入口":
				driftedFile = filepath.Join(entry.Path+"-moved", "SKILL.md")
				if err := os.Rename(entry.Path, entry.Path+"-moved"); err != nil {
					t.Fatal(err)
				}
			case "读者":
				link := filepath.Join(s.Home, ".codex", "skills", "new-reader")
				if err := os.Symlink(string(s.First.Root), link); err != nil {
					t.Fatal(err)
				}
				driftedFile = filepath.Join(link, "SKILL.md")
			}
			if name == "入口" {
				entryFile = driftedFile
			}
			verifyNoWrites := watchFiles(t, original, entryFile, driftedFile, filepath.Join(entry.IndexPath, "index.json"), fixtureRegistryPath(s))
			trace := filepath.Join(t.TempDir(), "git-writes")
			faultGit(t, gitWriteTrace(trace))
			got := applyFaultBatch(t, r, review.ID)
			if len(got) != 2 {
				t.Fatal(got)
			}
			checkUpdateFailure(t, got[0], s.First.Root, p.UpdateReview, p.PreconditionChanged, reason)
			after := review.Roots[1].Candidate.Tip
			if got[1].Path != s.Second.Root || got[1].Outcome != p.UpdateSuccess || got[1].Facts == nil ||
				got[1].Facts.Head != after || gitHead(t, s.Second.Root) != after ||
				gitHead(t, s.First.Root) != review.Roots[0].Candidate.Head {
				t.Fatal(got)
			}
			checkGitWrites(t, trace, []p.CanonicalPath{s.Second.Root}, "FM")
			verifyNoWrites()
			if name == "入口" {
				checkMissing(t, entry.Path)
			}
		})
	}
}

func gitWriteTrace(path string) string {
	return fmt.Sprintf(`case " $* " in
 *" fetch "*) printf '%%s\tF\n' "$PWD" >> %q;;
 *" merge "*) printf '%%s\tM\n' "$PWD" >> %q;;
esac`, path, path)
}

func checkGitWrites(t *testing.T, trace string, roots []p.CanonicalPath, writes ...string) {
	t.Helper()
	var want strings.Builder
	for i, commands := range writes {
		for _, command := range commands {
			fmt.Fprintf(&want, "%s\t%c\n", roots[i], command)
		}
	}
	if got := read(t, trace); got != want.String() {
		t.Fatalf("Git 调用顺序或次数不符\n预期\n%s实际\n%s", want.String(), got)
	}
}

func cloneFaultRoot(t *testing.T, s sample, name, from, origin string) p.CanonicalPath {
	t.Helper()
	dir := filepath.Join(filepath.Dir(string(s.First.Root)), name)
	testkit.Git(t, s.Home, "clone", "-q", from, dir)
	testkit.Git(t, dir, "remote", "set-url", "origin", origin)
	return p.CanonicalPath(dir)
}

func TestS5RunnerSixRootsKeepPartialResults(t *testing.T) {
	s := setup(t)
	roots := []p.CanonicalPath{s.First.Root, s.Second.Root}
	for _, name := range []string{"fork", "tip", "lock", "last"} {
		roots = append(roots, cloneFaultRoot(t, s, name, string(s.First.Root), "https://example.invalid/Demo/Repo.git"))
	}
	s.check(t)
	var events []p.UpdateEvent
	r := s.runner(func(e p.UpdateEvent) error {
		events = append(events, e)
		if e.Phase == p.UpdateStarted && e.Checkout == roots[0] {
			testkit.Write(t, filepath.Join(string(roots[1]), "README"), "用户手改\n")
			testkit.Git(t, string(roots[2]), "commit", "--allow-empty", "-qm", "本地分叉")
			remote := filepath.Join(string(roots[3]), ".git", "isolated")
			testkit.Git(t, s.Home, "clone", "-q", s.Remote, remote)
			testkit.Git(t, remote, "commit", "--allow-empty", "-qm", "远端漂移")
			testkit.Write(t, filepath.Join(string(roots[4]), ".git", "index.lock"), "持有的锁")
		}
		return s.log.RecordUpdate(e)
	})
	review, err := r.Review(t.Context(), p.UpdateSelection{Roots: roots})
	if err != nil || len(review.Roots) != len(roots) || len(review.Excluded) != 0 {
		t.Fatal(review, err)
	}
	trace := filepath.Join(t.TempDir(), "git-writes")
	faultGit(t, gitWriteTrace(trace))
	got := applyFaultBatch(t, r, review.ID)
	if len(got) != len(roots) || len(events) != 2*len(roots) {
		t.Fatal(got, events)
	}
	codes := []p.UpdateFailure{"", p.PreconditionChanged, p.PreconditionChanged, p.TipChanged, p.LockBusy, ""}
	reasons := []string{"", "工作树有改动", "分叉", "提交已变化", "锁已被占用", ""}
	for i, root := range roots {
		start, terminal := events[2*i], events[2*i+1]
		candidate := review.Roots[i].Candidate
		result := got[i]
		if start.Checkout != root || terminal.Checkout != root || result.Path != root ||
			start.RunID != result.RunID || terminal.RunID != result.RunID || result.RunID == "" ||
			start.Phase != p.UpdateStarted || terminal.Phase != p.UpdateTerminal ||
			terminal.Outcome != result.Outcome || terminal.FailureReason != codes[i] ||
			terminal.Plan == nil || terminal.Plan.TargetSHA != candidate.Tip || result.HistoryErr != nil ||
			result.Facts == nil || result.Facts.Head != gitHead(t, root) {
			t.Fatal(i, start, terminal, result)
		}
		if codes[i] == "" {
			if result.Stage != p.UpdateForward || result.Outcome != p.UpdateSuccess || result.Facts.Head != candidate.Tip || result.Facts.Dirty {
				t.Fatal(result)
			}
			continue
		}
		checkUpdateFailure(t, result, root, p.UpdateForward, codes[i], reasons[i])
		if i == 2 {
			if result.Facts.Head == candidate.Head || result.Facts.Head == candidate.Tip ||
				strings.TrimSpace(testkit.Git(t, string(root), "log", "-1", "--format=%s")) != "本地分叉" {
				t.Fatal(result.Facts)
			}
		} else if result.Facts.Head != candidate.Head {
			t.Fatal(result.Facts)
		}
	}
	if read(t, filepath.Join(string(roots[1]), "README")) != "用户手改\n" ||
		read(t, filepath.Join(string(roots[4]), ".git", "index.lock")) != "持有的锁" {
		t.Fatal("用户文件或锁变化")
	}
	if r.Apply(t.Context(), review.ID, func(v p.Result) { t.Fatal(v) }) == nil {
		t.Fatal("旧确认仍可执行")
	}
	checkGitWrites(t, trace, roots, "FM", "", "", "F", "FM", "FM")
}

func TestS7RunnerGitResultMatrix(t *testing.T) {
	s := setup(t)
	s.install(t)
	names := []string{"fetch", "reject", "command", "verify", "current"}
	var roots []p.CanonicalPath
	var checkouts []p.Checkout
	nextBody := func(name string) string {
		return fmt.Sprintf("---\nname: %s\ndescription: 确认目标版本\n---\n目标正文\n", name)
	}
	remotes := t.TempDir()
	faultGit(t, fmt.Sprintf(`set -- -c "url.file://%s/.insteadOf=https://example.invalid/Fault/" "$@"`, remotes))
	for _, name := range names {
		remote := filepath.Join(remotes, name+".git")
		file := filepath.Join(remote, "SKILL.md")
		testkit.Write(t, file, fmt.Sprintf("---\nname: %s\ndescription: 原版本\n---\n原正文\n", name))
		testkit.Repository(t, remote, "")
		root := cloneFaultRoot(t, s, name, remote, "https://example.invalid/Fault/"+name+".git")
		roots = append(roots, root)
		checkouts = append(checkouts, p.Checkout{Root: root, Source: p.SourceKey("example.invalid/Fault/" + name)})
		testkit.Write(t, file, nextBody(name))
		testkit.Git(t, remote, "commit", "-qam", "更新技能正文")
	}
	installFaultRoots(t, s, checkouts)
	s.check(t)
	var events []p.UpdateEvent
	r := s.runner(func(e p.UpdateEvent) error {
		events = append(events, e)
		return s.log.RecordUpdate(e)
	})
	review, err := r.Review(t.Context(), p.UpdateSelection{Roots: roots})
	if err != nil || len(review.Roots) != len(names) || len(review.Excluded) != 0 {
		t.Fatal(review, err)
	}
	var files []string
	for _, plan := range review.Roots {
		if len(plan.Impact.Targets) != 1 {
			t.Fatal(plan)
		}
		entry := plan.Impact.Targets[0]
		files = append(files, filepath.Join(entry.Path, "SKILL.md"))
	}
	files = append(files, filepath.Join(review.Roots[0].Impact.Targets[0].IndexPath, "index.json"), fixtureRegistryPath(s))
	verifyNoWrites := watchFiles(t, files...)
	current := len(roots) - 1
	testkit.Git(t, string(roots[current]), "merge", "--ff-only", review.Roots[current].Candidate.Tip)
	trace := filepath.Join(t.TempDir(), "git-writes")
	faultGit(t, gitWriteTrace(trace)+`
case "$PWD $* " in
 */fetch\ *" fetch "*) exit 1;;
 */reject\ *" merge "*) "$git" -c user.name=KitMesh -c user.email=test@example.invalid commit --allow-empty -qm "执行瞬间分叉" || exit $?;;
 */command\ *" merge "*) exit 2;;
 */verify\ *" merge "*) "$git" "$@" && printf '\n用户手改\n' >> SKILL.md; exit $?;;
esac`)
	got := applyFaultBatch(t, r, review.ID)
	if len(got) != len(names) || len(events) != 2*len(names) {
		t.Fatal(got, events)
	}
	stages := []p.UpdateStage{p.UpdateFetch, p.UpdateForward, p.UpdateForward, p.UpdateVerify}
	codes := []p.UpdateFailure{p.FetchFailure, p.FFRejected, p.CommandFailure, p.UpdateVerificationFailed}
	reasons := []string{"无法取回", "拒绝快进", "执行快进失败", "快进后未能核实"}
	for i, code := range codes {
		checkUpdateFailure(t, got[i], roots[i], stages[i], code, reasons[i])
		if end := events[2*i+1]; end.RunID != got[i].RunID || end.Checkout != roots[i] || end.Outcome != p.UpdateFailed || end.FailureReason != code || end.Noop {
			t.Fatal(end)
		}
	}
	for i, result := range got {
		plan := review.Roots[i].Candidate
		head := gitHead(t, roots[i])
		if result.Facts == nil || result.Facts.Head != head || result.Facts.Dirty != (i == 3) {
			t.Fatal(result)
		}
		switch i {
		case 0, 2:
			if head != plan.Head {
				t.Fatal(result)
			}
		case 1:
			if head == plan.Head || head == plan.Tip || strings.TrimSpace(testkit.Git(t, string(roots[i]), "log", "-1", "--format=%s")) != "执行瞬间分叉" {
				t.Fatal(result)
			}
		default:
			if head != plan.Tip {
				t.Fatal(result)
			}
		}
	}
	noop, end := got[current], events[2*current+1]
	if noop.Path != roots[current] || noop.Stage != p.UpdateForward || noop.Outcome != p.UpdateSkipped || noop.FailureReason != "" || noop.Reason != "已是最新。" ||
		noop.HistoryErr != nil || end.RunID != noop.RunID || end.Checkout != noop.Path || end.Outcome != p.UpdateSuccess || !end.Noop ||
		end.Plan == nil || !reflect.DeepEqual(end.Plan.AffectedSkills, review.Roots[current].Candidate.Skills) {
		t.Fatal(noop, end)
	}
	if read(t, filepath.Join(string(roots[3]), "SKILL.md")) != nextBody(names[3])+"\n用户手改\n" ||
		read(t, filepath.Join(string(roots[4]), "SKILL.md")) != nextBody(names[4]) {
		t.Fatal("工作树读回与逐项结果不符")
	}
	checkGitWrites(t, trace, roots, "F", "FM", "FM", "FM", "")
	verifyNoWrites()
}
