package updaterun_test

import (
	"fmt"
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

func fixtureRegistryPath(s sample) string {
	return filepath.Join(s.ConfigDir, "com.dimon.kitmesh", "registry.json")
}

func checkMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("预期 %s 不存在，实际 %v", path, err)
	}
}

func addCopyFixture(t *testing.T, s sample, dir, from, repository, file, revision string, installed bool) p.Original {
	t.Helper()
	if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	original := openFixtureOriginal(t, p.CanonicalPath(dir))
	a := original.Anchor
	reg := fixtureRegistryPath(s)
	raw := read(t, reg)
	root := fmt.Sprintf(`{"canonicalPath":%[1]q,"asFoundPath":%[1]q,"localSkillDirectory":{"volume":%[2]d,"inode":%[3]d,"created":%[4]g}},`, dir, a.Volume, a.Inode, a.Created)
	link := ""
	if repository != "" {
		link = fmt.Sprintf(`,"githubUpstream":{"repository":%q,"file":%q,"revision":%q,"historical":true,"matchesContent":true}`, repository, file, revision)
	}
	managed := fmt.Sprintf(`{"skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,"directorySlug":%[2]q%[3]s},`, dir, filepath.Base(dir), link)
	raw = strings.Replace(raw, `"projectScanRoots":[`, `"projectScanRoots":[`+root, 1)
	raw = strings.Replace(raw, `"managedSkills":[`, `"managedSkills":[`+managed, 1)
	if installed {
		claim := fmt.Sprintf(`{"skillSourceKey":%q,"repositoryRelativePath":"","host":"codex","exposureLevel":"indexed"},`, dir)
		raw = strings.Replace(raw, `"visibilityClaims":[`, `"visibilityClaims":[`+claim, 1)
	}
	testkit.Write(t, reg, raw)
	return original
}

func openFixtureOriginal(t *testing.T, path p.CanonicalPath) p.Original {
	t.Helper()
	original, err := discovery.OriginalAt(path)
	if err != nil || original.Anchor == nil {
		t.Fatal(original, err)
	}
	return original
}

func readFixtureRegistry(t *testing.T, s sample) p.Records {
	t.Helper()
	records, err := registry.New(s.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func copyRegistration(t *testing.T, records p.Records, path p.CanonicalPath) (*p.DirectoryAnchor, *p.Upstream) {
	t.Helper()
	var anchor *p.DirectoryAnchor
	for _, original := range records.Originals {
		if original.Path == path {
			anchor = original.Anchor
		}
	}
	for _, managed := range records.Managed {
		if managed.CheckoutRoot == path && managed.ID == (p.SkillID{Source: p.SourceKey(path)}) && anchor != nil {
			return anchor, managed.Upstream
		}
	}
	t.Fatalf("未读到 %s 的原件和关联登记", path)
	return nil, nil
}

func TestS9RunnerCopyExclusions(t *testing.T) {
	s := setup(t)
	s.install(t)
	base := s.History.Previous["probe"][0]
	copyDir := func(name string) string { return filepath.Join(s.Home, "copies", name) }
	old := string(s.Original.Path)
	peer := filepath.Join(s.CopyRemote, "ambiguous-peer", "SKILL.md")
	testkit.Write(t, peer, read(t, filepath.Join(old, "SKILL.md")))
	gonePath := filepath.Join(s.CopyRemote, "gone")
	testkit.Write(t, filepath.Join(gonePath, "SKILL.md"), "---\nname: gone\ndescription: 即将被移除\n---\n")
	testkit.Git(t, s.CopyRemote, "add", ".")
	testkit.Git(t, s.CopyRemote, "commit", "-qm", "准备相同正文和待移除副本")
	goneRev := strings.TrimSpace(testkit.Git(t, s.CopyRemote, "rev-parse", "HEAD"))
	gone := addCopyFixture(t, s, copyDir("gone"), gonePath, "Demo/Tools", "gone/SKILL.md", goneRev, false)
	testkit.Git(t, s.CopyRemote, "rm", "-qr", "gone")
	testkit.Git(t, s.CopyRemote, "commit", "-qm", "上游移除副本")
	ambiguous := addCopyFixture(t, s, filepath.Join(s.ConfigDir, "com.dimon.kitmesh", "TakeoverSources", "ambiguous"), old, "", "", "", false)
	modified := addCopyFixture(t, s, copyDir("modified"), old, "Demo/Tools", "probe/SKILL.md", base.Commit, false)
	resource := filepath.Join(string(modified.Path), "resource.txt")
	testkit.Write(t, resource, "本地附带资源\n")
	unavailable := addCopyFixture(t, s, copyDir("unavailable"), old, "Demo/Unavailable", "probe/SKILL.md", base.Commit, false)
	current := addCopyFixture(t, s, copyDir("current"), filepath.Join(s.CopyRemote, "probe"), "Demo/Tools", "probe/SKILL.md", s.Staged.Version.Commit, false)
	plain := p.CanonicalPath(filepath.Join(s.Home, ".claude", "skills", "unmanaged"))
	testkit.Write(t, filepath.Join(string(plain), "SKILL.md"), "---\nname: unmanaged\ndescription: 普通来源映射\n---\n")
	s.check(t)
	if _, err := s.reg.Commit(registry.AddMapping(plain, p.SkillID{Source: s.First.Source})); err != nil {
		t.Fatal(err)
	}
	if _, err := s.g.History(t.Context(), "Demo/Tools"); err != nil {
		t.Fatal(err)
	}
	testkit.Git(t, s.Remote, "rm", "-qr", "extra")
	testkit.Git(t, s.Remote, "commit", "-qm", "上游移除检出成员")
	head := gitHead(t, s.First.Root)
	selection := p.UpdateSelection{
		Roots:     []p.CanonicalPath{s.First.Root},
		Originals: []p.CanonicalPath{plain, ambiguous.Path, modified.Path, unavailable.Path, gone.Path, current.Path, s.Original.Path},
	}
	files := []string{fixtureRegistryPath(s), resource, filepath.Join(string(s.First.Root), "extra", "SKILL.md")}
	for _, path := range selection.Originals {
		files = append(files, filepath.Join(string(path), "SKILL.md"))
	}
	verifyReviewReadOnly := watchFiles(t, files...)
	r := s.runner(s.log.RecordUpdate)
	review, err := r.Review(t.Context(), selection)
	if err != nil || review.ID == "" || len(review.Roots) != 0 || len(review.Originals) != 1 ||
		len(review.Excluded) != 7 || review.Originals[0].Copy.Dir != s.Original.Path ||
		review.Originals[0].Copy.Base != base || review.Originals[0].Copy.Tip.Tree != s.Staged.Version.Tree {
		t.Fatal(review, err)
	}
	for i, want := range []struct {
		path   p.CanonicalPath
		stage  p.UpdateStage
		code   p.UpdateFailure
		reason string
	}{
		{s.First.Root, p.UpdateReview, p.PreconditionChanged, "目标缺少成员 extra/SKILL.md"},
		{plain, p.UpdateReview, p.IdentityChanged, "没有已核实的接管关联"},
		{ambiguous.Path, p.UpdateReview, p.PreconditionChanged, "多个上游目录匹配"},
		{modified.Path, p.UpdateReview, p.PreconditionChanged, "本地目录与上游历史版本不同"},
		{unavailable.Path, p.UpdateFetch, p.FetchFailure, "无法取回副本历史"},
		{gone.Path, p.UpdateReview, p.PreconditionChanged, "上游已删除这个技能"},
	} {
		checkUpdateFailure(t, review.Excluded[i], want.path, want.stage, want.code, want.reason)
	}
	if v := review.Excluded[6]; v.Path != current.Path || v.Stage != p.UpdateReview || v.Outcome != p.UpdateSkipped || v.Reason != "已是最新。" {
		t.Fatal(v)
	}
	verifyReviewReadOnly()
	before := readFixtureRegistry(t, s)
	excludedFiles := watchFiles(t, files[1:len(files)-1]...)
	results := applyFaultBatch(t, r, review.ID)
	if len(results) != 2 || results[0].Path != s.Original.Path || results[0].Outcome != p.UpdateSuccess ||
		results[1].Stage != p.UpdateRefresh || results[1].Outcome != p.UpdateSuccess || len(results[1].Readbacks) != 2 ||
		gitHead(t, s.First.Root) != head || read(t, filepath.Join(old, "scripts", "run")) != "echo new\n" {
		t.Fatal(results)
	}
	excludedFiles()
	after := readFixtureRegistry(t, s)
	for _, o := range []p.Original{ambiguous, modified, unavailable, gone, current} {
		wantAnchor, wantLink := copyRegistration(t, before, o.Path)
		anchor, link := copyRegistration(t, after, o.Path)
		if *anchor != *wantAnchor || !reflect.DeepEqual(link, wantLink) {
			t.Fatal(o.Path, anchor, link)
		}
	}
}

func secondCopyFixture(t *testing.T, s sample) p.Original {
	t.Helper()
	upstream := filepath.Join(s.CopyRemote, "other")
	testkit.Write(t, filepath.Join(upstream, "SKILL.md"), "---\nname: other\ndescription: 第二份旧版本\n---\n")
	testkit.Write(t, filepath.Join(upstream, "scripts", "run"), "echo other-old\n")
	testkit.Git(t, s.CopyRemote, "add", "other")
	testkit.Git(t, s.CopyRemote, "commit", "-qm", "准备另一份副本")
	base := strings.TrimSpace(testkit.Git(t, s.CopyRemote, "rev-parse", "HEAD"))
	other := addCopyFixture(t, s, filepath.Join(s.Home, "copies", "other"), upstream, "Demo/Tools", "other/SKILL.md", base, true)
	testkit.Write(t, filepath.Join(upstream, "SKILL.md"), "---\nname: other\ndescription: 第二份新版本\n---\n")
	testkit.Write(t, filepath.Join(upstream, "scripts", "run"), "echo other-new\n")
	testkit.Write(t, filepath.Join(upstream, "resource.txt"), "另一份的目标资源\n")
	testkit.Git(t, s.CopyRemote, "add", "other")
	testkit.Git(t, s.CopyRemote, "commit", "-qm", "更新另一份副本")
	records := readFixtureRegistry(t, s)
	entry := p.Registration{Original: other, Install: &p.FirstInstall{
		Root: other.Path, ID: p.SkillID{Source: p.SourceKey(other.Path)}, Slug: "other",
		Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed},
	}}
	impact, err := s.proj.PreviewInstallation([]p.Registration{entry}, p.Catalog{}, records)
	if err != nil || len(impact.Targets) != 1 {
		t.Fatal(impact, err)
	}
	for _, rb := range s.proj.Install(impact, records) {
		if rb.Entry != p.Verified || rb.Index != p.Verified {
			t.Fatal(rb)
		}
	}
	return other
}

func TestS10RunnerSameRepositoryCopiesStayIndependent(t *testing.T) {
	for _, name := range []string{"目录", "脚本", "上游", "目标树", "使用位置"} {
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			s.install(t)
			other := secondCopyFixture(t, s)
			var mapped p.CanonicalPath
			if name == "目录" {
				mapped = p.CanonicalPath(filepath.Join(s.Home, ".claude", "skills", "other-reader"))
				testkit.Write(t, filepath.Join(string(mapped), "SKILL.md"), "---\nname: other-reader\ndescription: 第二份的独立使用位置\n---\n")
				if _, err := s.reg.Load(); err != nil {
					t.Fatal(err)
				}
				if _, err := s.reg.Commit(registry.AddMapping(mapped, p.SkillID{Source: p.SourceKey(other.Path)})); err != nil {
					t.Fatal(err)
				}
			}
			var events []p.UpdateEvent
			r := s.runner(func(e p.UpdateEvent) error {
				events = append(events, e)
				return s.log.RecordUpdate(e)
			})
			review, err := r.Review(t.Context(), p.UpdateSelection{Originals: []p.CanonicalPath{s.Original.Path, other.Path}})
			if err != nil || len(review.Originals) != 2 || len(review.Excluded) != 0 {
				t.Fatal(review, err)
			}
			first, second := review.Originals[0], review.Originals[1]
			if first.Copy.Dir != s.Original.Path || second.Copy.Dir != other.Path ||
				first.Upstream.Repository != second.Upstream.Repository || first.Upstream.File == second.Upstream.File ||
				first.Copy.Tip.Commit != second.Copy.Tip.Commit || first.Copy.Tip.Tree == second.Copy.Tip.Tree ||
				len(first.Impact.Targets) != 2 || len(second.Impact.Targets) != 1 {
				t.Fatal(review)
			}
			if mapped != "" && !slices.Contains(second.Readers, p.Reach{Host: p.Claude, Path: string(mapped), Kind: p.ReachReader}) {
				t.Fatal(second.Readers)
			}
			stage, code, reason := p.UpdateReview, p.PreconditionChanged, "原件或关联已变化"
			dir := string(s.Original.Path)
			script := filepath.Join(dir, "scripts", "run")
			var movedEntry string
			switch name {
			case "目录":
				if err := os.Rename(dir, dir+"-retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(dir, os.DirFS(dir+"-retained")); err != nil {
					t.Fatal(err)
				}
			case "脚本":
				stage, reason = p.UpdateReplace, "目录、上游关联或更新材料已变化"
				testkit.Write(t, script, "用户编辑脚本\n")
			case "上游":
				reg := fixtureRegistryPath(s)
				testkit.Write(t, reg, strings.Replace(read(t, reg), `"probe/SKILL.md"`, `"other/SKILL.md"`, 1))
			case "目标树":
				stage, code, reason = p.UpdateVerify, p.UpdateVerificationFailed, "无法取得匹配目标树"
				blob := strings.TrimSpace(testkit.Git(t, s.CopyRemote, "rev-parse", "HEAD:probe/resource.txt"))
				faultGit(t, fmt.Sprintf(`case " $* " in *" cat-file blob %s "*) printf "损坏的目标资源\n"; exit 0;; esac`, blob))
			case "使用位置":
				reason = "使用位置、读者或保护范围已变化"
				for _, target := range first.Impact.Targets {
					if target.Claim.Host == p.Claude {
						movedEntry = target.Path
					}
				}
				if err := os.Rename(movedEntry, movedEntry+"-moved"); err != nil {
					t.Fatal(err)
				}
			}
			saved := readFixtureRegistry(t, s)
			originalBefore := openFixtureOriginal(t, s.Original.Path)
			files := []string{filepath.Join(dir, "SKILL.md"), script}
			for _, target := range first.Impact.Targets {
				entry := target.Path
				if entry == movedEntry {
					entry += "-moved"
				}
				files = append(files, filepath.Join(entry, "SKILL.md"))
			}
			verifyNoWrites := watchFiles(t, files...)
			results := applyFaultBatch(t, r, review.ID)
			if len(results) != 3 || len(events) != 4 {
				t.Fatal(results, events)
			}
			checkUpdateFailure(t, results[0], s.Original.Path, stage, code, reason)
			if result := results[1]; result.Path != other.Path || result.Stage != p.UpdateReplace || result.Outcome != p.UpdateSuccess || result.HistoryErr != nil ||
				result.RunID == results[0].RunID {
				t.Fatal(result)
			}
			for i, plan := range review.Originals {
				start, end := events[2*i], events[2*i+1]
				if start.Phase != p.UpdateStarted || end.Phase != p.UpdateTerminal || start.RunID != end.RunID || end.RunID != results[i].RunID ||
					start.Checkout != plan.Copy.Dir || end.Checkout != plan.Copy.Dir || end.Branch != plan.Upstream.Repository || end.Upstream != plan.Upstream.File ||
					end.Plan == nil || end.Plan.TargetSHA != plan.Copy.Tip.Commit || end.Outcome != results[i].Outcome {
					t.Fatal(start, end)
				}
			}
			refresh := results[2]
			if refresh.Stage != p.UpdateRefresh || refresh.Outcome != p.UpdateSuccess || len(refresh.Readbacks) != 1 {
				t.Fatal(refresh)
			}
			rb := refresh.Readbacks[0]
			if rb.Target.Root != other.Path || rb.Target.Path != second.Impact.Targets[0].Path || rb.Entry != p.Verified || rb.Index != p.Verified ||
				read(t, filepath.Join(rb.Target.Path, "resource.txt")) != "另一份的目标资源\n" {
				t.Fatal(rb)
			}
			verifyNoWrites()
			checkMissing(t, filepath.Join(dir, "resource.txt"))
			if movedEntry != "" {
				checkMissing(t, movedEntry)
			}
			if name == "目录" && *openFixtureOriginal(t, p.CanonicalPath(dir+"-retained")).Anchor != first.Anchor {
				t.Fatal("被移走的原件身份变化")
			}
			after := readFixtureRegistry(t, s)
			wantAnchor, wantLink := copyRegistration(t, saved, s.Original.Path)
			anchor, link := copyRegistration(t, after, s.Original.Path)
			otherAnchor, otherLink := copyRegistration(t, after, other.Path)
			wantOther := second.Upstream
			wantOther.Revision, wantOther.Historical, wantOther.MatchesContent = second.Copy.Tip.Commit, false, true
			actualFirst, actualOther := openFixtureOriginal(t, s.Original.Path), openFixtureOriginal(t, other.Path)
			if *anchor != *wantAnchor || *link != *wantLink || *actualFirst.Anchor != *originalBefore.Anchor ||
				*otherAnchor != *actualOther.Anchor || *otherAnchor == *other.Anchor || *otherLink != wantOther ||
				read(t, filepath.Join(string(other.Path), "scripts", "run")) != "echo other-new\n" {
				t.Fatal(after)
			}
		})
	}
}

func setFixtureMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestS11RunnerReportsRegistryFailureLocations(t *testing.T) {
	for _, name := range []string{"登记外改", "替换前拒写", "已恢复", "持久结果未知"} {
		t.Run(name, func(t *testing.T) {
			if name != "登记外改" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("实际权限故障需要以非 root 用户运行 POSIX 文件权限")
			}
			s := setup(t)
			s.install(t)
			s.check(t)
			path := string(s.Original.Path)
			reg := fixtureRegistryPath(s)
			support := filepath.Dir(reg)
			before := readFixtureRegistry(t, s)
			raw := read(t, reg)
			var events []p.UpdateEvent
			var supportMode os.FileMode
			r := s.runner(func(e p.UpdateEvent) error {
				events = append(events, e)
				if e.Checkout != s.Original.Path || supportMode == 0 {
					return s.log.RecordUpdate(e)
				}
				if e.Phase == p.UpdateTerminal {
					setFixtureMode(t, support, 0700)
					return s.log.RecordUpdate(e)
				}
				err := s.log.RecordUpdate(e)
				setFixtureMode(t, support, supportMode)
				return err
			})
			review, err := r.Review(t.Context(), p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root}, Originals: []p.CanonicalPath{s.Original.Path}})
			if err != nil || len(review.Roots) != 1 || len(review.Originals) != 1 ||
				len(review.Originals[0].Impact.Targets) != 2 || len(review.Excluded) != 0 {
				t.Fatal(review, err)
			}
			code, reason := p.PreconditionChanged, ""
			switch name {
			case "登记外改":
				reason = "登记 " + reg + " 已在外部更改"
				// StageCopy 取回时改登记，晚于 Runner 的执行前重读。
				faultGit(t, fmt.Sprintf(`case " $* " in
 *" fetch "*"https://github.com/Demo/Tools.git "*) printf '\n ' >> %q;;
esac`, reg))
			case "替换前拒写":
				reason = "无法将 " + path + " 移到 "
				parent := filepath.Dir(path)
				t.Cleanup(func() { setFixtureMode(t, parent, 0755) })
				setFixtureMode(t, parent, 0500)
			case "已恢复":
				reason = "已将原件恢复到 " + path
				supportMode = 0500
			case "持久结果未知":
				code, reason = p.InterruptedUnknown, "无法确认 "+path+" 的更新结果"
				// 允许替换登记文件。目录不可读，替换后的目录同步无法开始。
				supportMode = 0300
			}
			if supportMode != 0 {
				t.Cleanup(func() { setFixtureMode(t, support, 0700) })
			}
			var files []string
			for _, target := range review.Originals[0].Impact.Targets {
				files = append(files, filepath.Join(target.Path, "SKILL.md"))
				table := "catalog.tsv"
				if target.Claim.Host == p.Claude {
					table = "index.json"
				}
				files = append(files, filepath.Join(target.IndexPath, table))
			}
			verifyNoRefresh := watchFiles(t, files...)
			results := applyFaultBatch(t, r, review.ID)
			if len(results) != 2 || len(events) != 4 {
				t.Fatal(results, events)
			}
			ok, failed := results[0], results[1]
			if head := review.Roots[0].Candidate.Tip; ok.Path != s.First.Root || ok.Outcome != p.UpdateSuccess ||
				ok.Facts == nil || ok.Facts.Head != head || gitHead(t, ok.Path) != head || ok.HistoryErr != nil {
				t.Fatal(ok)
			}
			checkUpdateFailure(t, failed, s.Original.Path, p.UpdateReplace, code, reason)
			if end := events[3]; end.Phase != p.UpdateTerminal || end.Checkout != failed.Path || end.RunID != failed.RunID ||
				end.Outcome != p.UpdateFailed || end.FailureReason != code {
				t.Fatal(end)
			}
			verifyNoRefresh()
			actual := openFixtureOriginal(t, s.Original.Path)
			after := readFixtureRegistry(t, s)
			anchor, link := copyRegistration(t, after, s.Original.Path)
			old, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".kitmesh-original-*"))
			if err != nil {
				t.Fatal(err)
			}
			if name == "持久结果未知" {
				if len(old) != 1 || !strings.Contains(failed.Reason, old[0]) || !strings.Contains(failed.Reason, reg) ||
					!strings.Contains(failed.Reason, "已替换登记") || !strings.Contains(failed.Recovery, "人工核对") ||
					*openFixtureOriginal(t, p.CanonicalPath(old[0])).Anchor != *s.Original.Anchor ||
					read(t, filepath.Join(old[0], "scripts", "run")) != "echo old\n" ||
					*anchor != *actual.Anchor || *anchor == *s.Original.Anchor || link.Revision != review.Originals[0].Copy.Tip.Commit ||
					read(t, filepath.Join(path, "scripts", "run")) != "echo new\n" {
					t.Fatal(failed, old, after)
				}
				_, rest, found := strings.Cut(failed.Reason, "、更新目录 ")
				stage, _, ended := strings.Cut(rest, " 和登记 ")
				if !found || !ended || !strings.HasPrefix(filepath.Base(stage), "kitmesh-copy-") {
					t.Fatal(failed.Reason)
				}
				checkMissing(t, stage)
			} else {
				if name == "登记外改" {
					raw += "\n "
				}
				if len(old) != 0 || *actual.Anchor != *s.Original.Anchor || !reflect.DeepEqual(before, after) ||
					read(t, reg) != raw || read(t, filepath.Join(path, "scripts", "run")) != "echo old\n" {
					t.Fatal(failed, old, after)
				}
			}
			if r.Apply(t.Context(), review.ID, func(v p.Result) { t.Fatal(v) }) == nil {
				t.Fatal("登记失败后旧确认仍可执行")
			}
		})
	}
}
