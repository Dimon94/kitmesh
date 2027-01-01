//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func faultWindow(t *testing.T, a *app.App, l p.Locations) *ui.Tester {
	state := newWindowState(a)
	v := ui.NewTester(func() { setTheme(); windowContent(a, l, state, ui.NewSignal(false)) }, 860, 640)
	t.Cleanup(v.Close)
	return v
}

func faultPress(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	if err := v.Focus(label); err != nil {
		t.Fatal(label, err, v.Texts())
	}
	v.Key(0, ui.KeyEnter)
	v.Frame()
}

func faultRow(t *testing.T, v *ui.Tester, r p.Result) {
	t.Helper()
	if !v.HasExactText(string(r.Path)) || r.Reason == "" || !v.HasExactText(r.Reason+r.Recovery) || r.Outcome == p.UpdateFailed && r.Recovery == "" {
		t.Fatal(r, v.Texts())
	}
}

func faultRoots(t *testing.T, x testkit.Update, n int) []p.CanonicalPath {
	roots := []p.CanonicalPath{x.First.Root}
	for i := 1; i < n-1; i++ {
		root := x.First.Root + p.CanonicalPath(string(rune('a'+i)))
		testkit.Git(t, x.Home, "clone", "-q", string(x.First.Root), string(root))
		testkit.Git(t, string(root), "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
		roots = append(roots, root)
	}
	return append(roots, x.Second.Root)
}

func TestFaultGitResultsS7(t *testing.T) {
	x := windowUpdates(t)
	roots := faultRoots(t, x, 5)
	a := app.Open(x.Locations)
	a.WindowOpened()
	a.ReviewUpdates(p.UpdateSelection{Roots: roots})
	v := faultWindow(t, a, x.Locations)
	reject := string(roots[1])
	testkit.Git(t, reject, "switch", "-qc", "fork")
	testkit.Git(t, reject, "commit", "--allow-empty", "-qm", "分叉")
	testkit.Git(t, reject, "switch", "-q", "main")
	testkit.Git(t, string(roots[4]), "merge", "--ff-only", "origin/main")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	script := filepath.Join(bin, "git")
	testkit.Write(t, script, `#!/bin/sh
real="`+real+`"
echo "$*" >> "`+log+`"
case "$PWD $* " in
 */first\ *" fetch "*) exit 99;;
 */firstb\ *" merge "*) "$real" update-ref HEAD "$("$real" rev-parse fork)" || exit 98;;
 */firstc\ *" merge "*) exit 99;;
 */firstd\ *" merge "*) "$real" "$@" && echo changed > dirty.txt; exit $?;;
esac
exec "$real" "$@"
`)
	if err := os.Chmod(script, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	id := a.Model().Updates.Review.ID
	faultPress(t, v, "确认更新 5 项")
	results := a.Model().Updates.Results
	if len(results) != 5 {
		t.Fatal(results)
	}
	for i, want := range []p.UpdateFailure{p.FetchFailure, p.FFRejected, p.CommandFailure, p.UpdateVerificationFailed, ""} {
		r := results[i]
		if r.Path != roots[i] || r.FailureReason != want || i == 4 && (r.Outcome != p.UpdateSkipped || r.Reason != "已是最新。") || i < 4 && r.Outcome != p.UpdateFailed {
			t.Fatal(i, r)
		}
		faultRow(t, v, r)
	}
	before, err := os.ReadFile(log)
	if err != nil || len(before) == 0 {
		t.Fatal(err)
	}
	faultPress(t, v, "查看最近活动")
	for _, it := range a.Model().Activity.Items {
		if it.Update != nil {
			a.SelectRecord(it.ID)
			v.Frame()
		}
	}
	faultPress(t, v, "完成")
	a.ConfirmUpdates(id)
	after, err := os.ReadFile(log)
	if err != nil || string(after) != string(before) || a.Model().Updates.Review.ID != "" {
		t.Fatal("查看历史或过期确认触发命令", err)
	}
}

func TestFaultSixRootsS5S15(t *testing.T) {
	x := windowUpdates(t)
	roots := faultRoots(t, x, 6)
	queue := make(chan func(), 64)
	a := app.OpenWithPost(x.Locations, func(f func()) { queue <- f })
	defer a.TerminateInFlight()
	a.WindowOpened()
	wait := func(done func() bool) {
		t.Helper()
		timeout := time.After(30 * time.Second)
		for !done() {
			select {
			case f := <-queue:
				f()
			case <-timeout:
				t.Fatal(a.Model().Updates.Phase, a.Model().Progress)
			}
		}
	}
	wait(func() bool { return a.Model().Summary != nil })
	v := faultWindow(t, a, x.Locations)
	faultPress(t, v, "展开 Repo")
	for _, root := range roots {
		a.ToggleUpdate(root)
	}
	v.Frame()
	faultPress(t, v, "更新所选 6 项")
	stale := p.ReviewID("expired")
	busy := func(phase app.UpdatePhase) {
		t.Helper()
		a.CheckNow()
		a.ReviewUpdates(p.UpdateSelection{Originals: []p.CanonicalPath{x.Original.Path}})
		a.ConfirmUpdates(stale)
		a.ToggleUpdate(x.Original.Path)
		m := a.Model()
		if m.Progress != nil || m.Updates.Phase != phase || len(m.Updates.Requested.Roots) != 6 || len(m.SelectedUpdates.Originals) != 0 {
			t.Fatal(phase, m.Updates)
		}
	}
	busy(app.UpdateChecking)
	wait(func() bool { return a.Model().Updates.Phase == app.UpdateShown })
	busy(app.UpdateShown)
	stale = a.Model().Updates.Review.ID
	testkit.Write(t, filepath.Join(string(roots[1]), "dirty.txt"), "本地修改")
	testkit.Git(t, string(roots[2]), "commit", "--allow-empty", "-qm", "分叉")
	testkit.Git(t, string(roots[3]), "update-ref", "refs/remotes/origin/main", "HEAD")
	testkit.Write(t, filepath.Join(string(roots[4]), ".git/index.lock"), "锁")
	newDir := filepath.Join(filepath.Dir(x.Alias), "late")
	testkit.Git(t, x.Home, "clone", "-q", string(x.First.Root), newDir)
	before := mustTip(t, newDir)
	a.SelectScope(app.Projects)
	if a.Model().ActiveScope() != app.Projects {
		t.Fatal("无法切层")
	}
	a.SelectScope(app.Personal)
	a.Search("probe")
	v.Frame()
	faultPress(t, v, "确认更新 6 项")
	busy(app.UpdateApplying)
	row := a.Model().Library.Groups[0].Rows[0].RowID
	a.Read(row, "SKILL.md")
	wait(func() bool { return a.Model().Updates.Phase == app.UpdateRefreshing })
	busy(app.UpdateRefreshing)
	wait(func() bool {
		m := a.Model()
		return m.Updates.Phase == app.UpdateReported && (m.Reader == nil || !m.Reader.ReadingFile)
	})
	if r := a.Model().Reader; r == nil || r.RowID != row || r.Err != nil || !strings.Contains(r.Text, "检查资源") {
		t.Fatal(r)
	}
	a.CloseReader()
	v.Frame()
	m := a.Model()
	if m.Query != "probe" || m.Progress != nil || m.Summary != nil || len(m.Updates.Results) != 6 || !v.HasExactText("部分完成 · 2 项成功，4 项失败") || mustTip(t, newDir) != before {
		t.Fatal(m.Updates, v.Texts())
	}
	for i, want := range []string{"", "工作树有改动", "分叉", "跟踪提交", "锁", ""} {
		r := m.Updates.Results[i]
		if r.Path != roots[i] {
			t.Fatal(i, r)
		}
		if want == "" {
			if r.Outcome != p.UpdateSuccess || mustTip(t, string(r.Path)) != mustTip(t, x.Remote) || !v.HasExactText(string(r.Path)) {
				t.Fatal(i, r)
			}
		} else {
			if r.Outcome != p.UpdateFailed || !strings.Contains(r.Reason, want) {
				t.Fatal(i, r)
			}
			faultRow(t, v, r)
		}
	}
	a.Search("")
	v.Frame()
	if _, ok := v.AccessNamed("收起 Repo"); !ok {
		t.Fatal("丢失展开状态", v.Texts())
	}
}

func TestFaultOnlyCopiesS8(t *testing.T) {
	for _, file := range []string{"SKILL.md", "probe/SKILL.md"} {
		t.Run(file, func(t *testing.T) {
			x := windowUpdates(t)
			if err := os.Rename(filepath.Dir(x.Alias), filepath.Join(x.Home, "unused")); err != nil {
				t.Fatal(err)
			}
			if file == "SKILL.md" {
				if err := os.Rename(x.CopyRemote, x.CopyRemote+"-sub"); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(x.CopyRemote, os.DirFS(string(x.Original.Path))); err != nil {
					t.Fatal(err)
				}
				testkit.Repository(t, x.CopyRemote, "")
				base := mustTip(t, x.CopyRemote)
				testkit.Write(t, filepath.Join(x.CopyRemote, "scripts/run"), "echo new\n")
				testkit.Write(t, filepath.Join(x.CopyRemote, "resource.txt"), "目标资源\n")
				testkit.Git(t, x.CopyRemote, "add", ".")
				testkit.Git(t, x.CopyRemote, "commit", "-qm", "新版")
				testkit.Git(t, x.CopyRemote, "config", "uploadpack.allowFilter", "true")
				path := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "registry.json")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, path, strings.NewReplacer("probe/SKILL.md", file, x.History.Previous["probe"][0].Commit, base).Replace(string(data)))
			}
			// 无窗测试没有随应用打包的查询工具，两端均用目录索引。
			reg := registry.New(x.Locations)
			if _, err := reg.Load(); err != nil {
				t.Fatal(err)
			}
			records, err := reg.Commit(registry.SetIndexMode(p.Claude, "catalog"))
			if err != nil {
				t.Fatal(err)
			}
			proj := projection.New(x.Locations, x.Helper)
			item := p.Registration{Original: x.Original, Install: &p.FirstInstall{ID: records.Managed[0].ID, Root: x.Original.Path, Slug: "probe", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}}}
			impact, err := proj.PreviewInstallation([]p.Registration{item}, p.Catalog{}, records)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range proj.Install(impact, records) {
				if !app.Installed(b) {
					t.Fatal(b)
				}
			}
			a := app.Open(x.Locations)
			a.WindowOpened()
			v := faultWindow(t, a, x.Locations)
			faultPress(t, v, "检查更新")
			m := a.Model()
			if m.Summary == nil || m.Summary.Succeeded+m.Summary.Failed+m.Summary.Skipped != 0 || len(m.Copies) != 1 || m.Copies[0].State != p.CopyUpdateAvailable || !strings.Contains(strings.Join(v.Texts(), " "), "0 个仓库 · 1 份副本可更新") {
				t.Fatal(m.Summary, m.Copies, v.Texts())
			}
			faultPress(t, v, "全部更新")
			faultPress(t, v, "查看完整提交与入口详情")
			copy := m.Copies[0]
			if !v.HasExactText("完整树　"+copy.Base.Tree+" → "+copy.Tip.Tree) || !strings.Contains(strings.Join(v.Texts(), " "), "Demo/Tools / "+file+"　") {
				t.Fatal(v.Texts())
			}
			faultPress(t, v, "确认更新 1 项")
			results := a.Model().Updates.Results
			if len(results) != 2 || len(results[1].Readbacks) != 2 {
				t.Fatal(results)
			}
			for _, b := range results[1].Readbacks {
				data, err := os.ReadFile(filepath.Join(b.Target.Path, "scripts/run"))
				if !app.Installed(b) || err != nil || string(data) != "echo new\n" {
					t.Fatal(b, err)
				}
			}
			if !v.HasExactText("已核实整份目录　" + mustTip(t, x.CopyRemote)) {
				t.Fatal(v.Texts())
			}
			reopened := app.Open(x.Locations)
			reopened.WindowOpened()
			reopened.CheckNow()
			next := reopened.Model()
			if len(next.Copies) != 1 || next.Copies[0].State != p.CopyCurrent || next.Copies[0].Source != copy.Source || len(next.ByRoot) != 0 || len(next.Records.Managed) != 1 || next.Records.Managed[0].ID != m.Records.Managed[0].ID || next.Records.Managed[0].Upstream.Revision != copy.Tip.Commit || !slices.Equal(next.Records.Claims, m.Records.Claims) || *next.Records.Originals[0].Anchor == *x.Original.Anchor {
				t.Fatal(next.Copies, next.Records)
			}
			for _, name := range []string{"SKILL.md", "scripts/run", "resource.txt"} {
				got, err := os.ReadFile(filepath.Join(string(x.Original.Path), name))
				want, e := os.ReadFile(filepath.Join(string(x.Staged.Dir), name))
				if err != nil || e != nil || string(got) != string(want) {
					t.Fatal(name, err, e)
				}
			}
		})
	}
}

func TestFaultCopyFailuresS11(t *testing.T) {
	for _, kind := range []string{"外改", "拒写", "恢复", "未知"} {
		t.Run(kind, func(t *testing.T) {
			x := windowUpdates(t)
			a := app.Open(x.Locations)
			a.WindowOpened()
			a.Search("probe")
			v := faultWindow(t, a, x.Locations)
			dir := string(x.Original.Path)
			faultPress(t, v, "勾选 "+dir)
			faultPress(t, v, "更新所选 1 项")
			run := filepath.Join(dir, "scripts/run")
			parent := filepath.Dir(dir)
			deny := ""
			reason := ""
			switch kind {
			case "外改":
				testkit.Write(t, run, "external")
				reason = "已变化"
			case "拒写":
				deny = parent
				reason = "无法将"
			case "恢复":
				deny = filepath.Join(x.ConfigDir, "com.dimon.kitmesh")
				reason = "已将原件恢复"
			case "未知":
				deny = filepath.Dir(run)
				reason = "无法确认"
			}
			if deny != "" {
				if err := os.Chmod(deny, 0555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if kind == "未知" {
						paths, _ := filepath.Glob(filepath.Join(parent, ".kitmesh-original-*", "scripts"))
						for _, path := range paths {
							os.Chmod(path, 0755)
						}
					}
					os.Chmod(deny, 0755)
				})
			}
			faultPress(t, v, "确认更新 1 项")
			results := a.Model().Updates.Results
			if len(results) != 1 {
				t.Fatal(results)
			}
			r := results[0]
			if r.Path != x.Original.Path || r.Outcome != p.UpdateFailed || !strings.Contains(r.Reason, reason) || (r.FailureReason == p.InterruptedUnknown) != (kind == "未知") {
				t.Fatal(r)
			}
			faultRow(t, v, r)
			if kind == "未知" && !v.HasExactText("结果未知") {
				t.Fatal(v.Texts())
			}
			reopened := app.Open(x.Locations)
			reopened.WindowOpened()
			want := "echo old\n"
			if kind == "外改" {
				want = "external"
			}
			if kind == "未知" {
				want = "echo new\n"
			}
			got, err := os.ReadFile(run)
			if err != nil || string(got) != want || reopened.Model().Updates.Phase != "" {
				t.Fatal(string(got), err)
			}
			if kind == "未知" {
				paths, err := filepath.Glob(filepath.Join(parent, ".kitmesh-original-*", "scripts/run"))
				if err != nil || len(paths) != 1 || !strings.Contains(r.Reason, filepath.Dir(filepath.Dir(paths[0]))) {
					t.Fatal(paths, err, r)
				}
				// 新树已经落盘。人工核对留存位置后，只有下一版可重新选择。
				if err := os.Chmod(filepath.Dir(paths[0]), 0755); err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, filepath.Join(x.CopyRemote, "probe/resource.txt"), "下一版")
				testkit.Git(t, x.CopyRemote, "commit", "-qam", "下一版")
			} else if deny != "" {
				if err := os.Chmod(deny, 0755); err != nil {
					t.Fatal(err)
				}
			} else {
				testkit.Write(t, run, "echo old\n")
			}
			faultPress(t, v, "重新检查")
			faultPress(t, v, "重新核对 "+dir)
			if rev := a.Model().Updates.Review; rev.ID == "" || len(rev.Originals) != 1 || rev.Originals[0].Copy.Dir != r.Path || len(rev.Roots) != 0 {
				t.Fatal(rev)
			}
		})
	}
}

func TestFaultKeptS9S10(t *testing.T) {
	x := windowUpdates(t)
	testkit.Git(t, x.Remote, "rm", "-qr", "extra")
	testkit.Git(t, x.Remote, "commit", "-qm", "删除第二个成员")
	testkit.Write(t, filepath.Join(x.CopyRemote, "gone", "SKILL.md"), "---\nname: gone\ndescription: removed\n---\n")
	testkit.Git(t, x.CopyRemote, "add", "gone")
	testkit.Git(t, x.CopyRemote, "commit", "-qm", "加入技能")
	gone := mustTip(t, x.CopyRemote)
	testkit.Git(t, x.CopyRemote, "rm", "-qr", "gone")
	testkit.Git(t, x.CopyRemote, "commit", "-qm", "移除技能")
	path := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "registry.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data := string(raw)
	expected := map[p.CanonicalPath]p.CopyState{}
	for name, state := range map[string]p.CopyState{"edited": p.CopyModified, "missing": p.CopyCheckFailed, "gone": p.CopyDeleted, "current": p.CopyCurrent} {
		dir := filepath.Join(x.Home, "original", name)
		if err := os.CopyFS(dir, os.DirFS(string(x.Staged.Dir))); err != nil {
			t.Fatal(err)
		}
		if name == "edited" {
			testkit.Write(t, filepath.Join(dir, "resource.txt"), "手改资源")
		}
		o, err := discovery.OriginalAt(p.CanonicalPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		expected[o.Path] = state
		anchor := o.Anchor
		root := fmt.Sprintf(`{"canonicalPath":%[1]q,"asFoundPath":%[1]q,"localSkillDirectory":{"volume":%[2]d,"inode":%[3]d,"created":%[4]g}},`, dir, anchor.Volume, anchor.Inode, anchor.Created)
		folder := "probe"
		if name == "missing" || name == "gone" {
			folder = name
		}
		item := fmt.Sprintf(`{"skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,"directorySlug":%[2]q,"githubUpstream":{"repository":"Demo/Tools","file":"%[3]s/SKILL.md","revision":%[4]q,"historical":true,"matchesContent":true}},`, dir, name, folder, gone)
		data = strings.Replace(data, `"projectScanRoots":[`, `"projectScanRoots":[`+root, 1)
		data = strings.Replace(data, `"managedSkills":[`, `"managedSkills":[`+item, 1)
	}
	testkit.Write(t, path, data)
	plain := filepath.Join(filepath.Dir(x.Alias), "plain")
	testkit.Write(t, filepath.Join(plain, "SKILL.md"), "---\nname: plain\ndescription: local\n---\n")
	a := app.Open(x.Locations)
	a.WindowOpened()
	v := faultWindow(t, a, x.Locations)
	m := a.Model()
	if len(m.Copies) != 5 || !slices.Equal(m.AllUpdates().Originals, []p.CanonicalPath{x.Original.Path}) || !slices.ContainsFunc(m.Catalog.Unattributed, func(row p.Row) bool { return string(row.Dir) == plain }) {
		t.Fatal(m.Copies, m.Catalog.Unattributed, m.Blocked)
	}
	faultPress(t, v, "全部更新")
	u := a.Model().Updates
	if len(u.Review.Roots) != 1 || u.Review.Roots[0].Candidate.Target.Checkout.Root != x.Second.Root || len(u.Review.Originals) != 1 || len(u.Review.Excluded) != 1 || u.Review.Excluded[0].Path != x.First.Root || !strings.Contains(u.Review.Excluded[0].Reason, "extra/SKILL.md") {
		t.Fatal(u)
	}
	faultRow(t, v, u.Review.Excluded[0])
	for _, c := range m.Copies {
		if c.Dir == x.Original.Path {
			continue
		}
		if expected[c.Dir] != c.State {
			t.Fatal(c)
		}
		i := slices.IndexFunc(u.Kept, func(r p.Result) bool { return r.Path == c.Dir })
		if i < 0 {
			t.Fatal(c, u.Kept)
		}
		r := u.Kept[i]
		if r.Outcome != p.UpdateSkipped || c.State == p.CopyCurrent && r.Reason != "已是最新。" || c.State != p.CopyCurrent && (r.Reason != c.Reason || r.Recovery == "" || r.Recovery != c.Recovery) {
			t.Fatal(c, r)
		}
		faultRow(t, v, r)
		delete(expected, c.Dir)
	}
	if len(expected) != 0 {
		t.Fatal(expected)
	}
	faultPress(t, v, "取消")
	a.CheckNow()
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}})
	v.Frame()
	if r := a.Model().Updates.Review; r.ID != "" || len(r.Roots) != 0 || len(r.Excluded) != 1 || r.Excluded[0].Path != x.First.Root || v.HasExactText("确认更新 1 项") {
		t.Fatal(r)
	}
}
