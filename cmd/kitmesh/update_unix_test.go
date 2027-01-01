//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func windowUpdates(t *testing.T) testkit.Update {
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
exec "%s" -c "url.file://%s.insteadOf=https://example.invalid/Demo/Repo.git" -c "url.file://%s.insteadOf=https://github.com/Demo/Tools.git" "$@"
`, real, x.Remote, x.CopyRemote))
	if err := os.Chmod(script, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return x
}

func TestUpdateWindow(t *testing.T) {
	x := windowUpdates(t)
	a := app.Open(x.Locations)
	a.WindowOpened()
	a.Search("probe")
	view := ui.NewTester(func() { windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer view.Close()
	click := func(key string) {
		t.Helper()
		if err := view.Click(key); err != nil {
			t.Fatal(key, err, view.Texts())
		}
		view.Frame()
	}
	activate := func(label string) {
		t.Helper()
		if err := view.Focus(label); err != nil {
			t.Fatal(label, err, view.Texts())
		}
		view.Key(0, ui.KeyEnter)
		view.Frame()
	}
	expect := func(text string) {
		t.Helper()
		if !strings.Contains(strings.Join(view.Texts(), " "), text) {
			t.Fatal(text, view.Texts())
		}
	}
	expect("2 份仓库在搜索和筛选外")
	click("全部更新")
	if m := a.Model(); m.Updates.Phase != app.UpdateShown || len(m.Updates.Review.Roots) != 2 || len(m.Updates.Review.Originals) != 1 {
		t.Fatal(m.Updates, view.Texts())
	}
	expect("搜索和筛选外")
	expect("搜索外）")
	expect(string(x.Second.Root))
	expect("正文、脚本和资源")
	activate("查看完整提交与入口详情")
	expect(x.Staged.Version.Commit)
	activate("取消")
	expect("已取消本次更新")
	activate("重新检查")
	if a.Model().Updates.Phase != app.UpdateCancelled {
		t.Fatal("重新检查自动执行了更新")
	}
	click("勾选 " + string(x.Original.Path))
	click("更新所选 1 项")
	if rev := a.Model().Updates.Review; len(rev.Roots) != 0 || len(rev.Originals) != 1 {
		t.Fatal(rev)
	}
	activate("确认更新 1 项")
	expect("完整扫描")
	if b, err := os.ReadFile(filepath.Join(string(x.Original.Path), "resource.txt")); err != nil || string(b) != "目标资源\n" {
		t.Fatal(string(b), err)
	}
	activate("收起结果")
	a.Search("")
	view.Frame()
	click("更新 " + string(x.First.Root))
	if m := a.Model(); m.Updates.Phase != app.UpdateShown || len(m.Updates.Review.Roots) != 1 {
		t.Fatal(m.Updates, view.Texts())
	}
	lock := filepath.Join(string(x.First.Root), ".git", "index.lock")
	testkit.Write(t, lock, "lock")
	activate("确认更新 1 项")
	expect("占用")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	activate("查看最近活动")
	if m := a.Model(); m.Activity == nil || m.Activity.Detail() == nil || m.Activity.Detail().Update == nil || m.Activity.Detail().Update.FailureReason != "lock-busy" {
		t.Fatal(m.Activity)
	}
	activate("完成")
	activate("重新检查")
	activate("重新核对 " + string(x.First.Root))
	activate("确认更新 1 项")
	expect("上次")
	if m := a.Model(); len(m.Updates.Results) != 1 || m.Updates.Results[0].Outcome != p.UpdateSuccess || m.ByRoot[x.Second.Root].State != p.UpdateAvailable {
		t.Fatal(m.Updates)
	}

	activate("收起结果")
	click("展开 Repo")
	expect("核对一致才直接更新")
	expect(mustTip(t, x.Remote))
	activate("更新 " + string(x.Second.Root))
	if m := a.Model(); m.Updates.Phase != app.UpdateReported || len(m.Updates.Results) != 1 || m.Updates.Results[0].Outcome != p.UpdateSuccess || mustTip(t, string(x.Second.Root)) != mustTip(t, x.Remote) {
		t.Fatal(m.Updates, view.Texts())
	}
}

func mustTip(t *testing.T, path string) string {
	return strings.TrimSpace(testkit.Git(t, path, "rev-parse", "HEAD"))
}

func TestUpdateWindowOwner(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	for _, repo := range []string{"One", "Two"} {
		dir := filepath.Join(l.Home, ".agents", "skills", repo)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+repo+"\ndescription: sample\n---\n")
		testkit.Repository(t, dir, "https://github.com/lake/"+repo+".git")
	}
	a := app.Open(l)
	v := ui.NewTester(func() { windowContent(a, l, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer v.Close()
	if v.HasExactText("One") || v.HasExactText("Two") {
		t.Fatal(v.Texts())
	}
	if err := v.Click("展开 lake"); err != nil {
		t.Fatal(err, v.Texts())
	}
	if !v.HasExactText("One") || !v.HasExactText("Two") {
		t.Fatal(v.Texts())
	}
}

func TestUpdateFilterIntegration(t *testing.T) {
	x := windowUpdates(t)
	reg := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "registry.json")
	testkit.Write(t, reg, strings.Replace(string(registryBytes(t, x.Locations)), `"host":"codex","exposureLevel":"indexed"`, `"host":"pi","exposureLevel":"disabled","previousLevel":"indexed"`, 1))
	project := filepath.Join(x.Home, "Atlas")
	alias := filepath.Join(project, ".agents", "skills", "shared")
	if err := os.MkdirAll(filepath.Dir(alias), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(string(x.First.Root), alias); err != nil {
		t.Fatal(err)
	}
	a := app.Open(x.Locations)
	if err := a.AddProject(project); err != nil {
		t.Fatal(err)
	}
	a.WindowOpened()
	view := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer view.Close()
	for _, label := range []string{"筛选", "来源", "Tools", "宿主", "Claude Code", "状态", "按需搜索"} {
		if err := view.Click(label); err != nil {
			t.Fatal(label, err, view.Texts())
		}
		view.Advance(time.Second)
	}
	view.Key(0, ui.KeyEscape)
	view.Advance(time.Second)
	if !view.HasExactText("筛选 3") || view.HasExactText("Repo") {
		t.Fatal(view.Texts())
	}
	if err := view.Click("全部更新"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	v := a.Model().Updates
	if len(v.Hidden.Roots) != 2 || len(v.Hidden.Originals) != 0 || len(v.Review.Roots) != 2 || len(v.Review.Originals) != 1 {
		t.Fatal(v.Hidden, view.Texts())
	}
	for _, path := range []string{alias, string(x.First.Root), string(x.Second.Root)} {
		if !strings.Contains(strings.Join(view.Texts(), " "), path) {
			t.Fatal(path, view.Texts())
		}
	}
	checkKept := func() {
		t.Helper()
		if !view.HasExactText("保留　Pi　已停用。") || !view.HasText("保留　Claude Code　"+filepath.Join(x.Home, ".claude/skills/probe")) {
			t.Errorf("应区分停用和未核实入口：%v", view.Texts())
		}
	}
	checkKept()
	t.Log("筛选外", v.Hidden, "项目共享", alias)
	activate := func(name string) {
		t.Helper()
		if err := view.Focus(name); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Key(0, ui.KeyEnter)
		view.Frame()
	}
	failed := string(x.Second.Root)
	before := mustTip(t, failed)
	lock := filepath.Join(failed, ".git/index.lock")
	testkit.Write(t, lock, "lock")
	activate("确认更新 3 项")
	if !view.HasExactText("部分完成 · 2 项成功，1 项失败") || mustTip(t, failed) != before || mustTip(t, string(x.First.Root)) != mustTip(t, x.Remote) {
		t.Fatal(view.Texts())
	}
	checkKept()
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	activate("重新检查")
	if !view.HasExactText("重新检查完成 · 请核对仍可更新的目录") || mustTip(t, failed) != before {
		t.Fatal(view.Texts())
	}
	activate("重新核对 " + failed)
	review := a.Model().Updates.Review
	if len(review.Roots) != 1 || review.Roots[0].Candidate.Target.Checkout.Root != x.Second.Root || len(review.Originals) != 0 || mustTip(t, failed) != before {
		t.Fatal(review)
	}
	t.Log("部分完成后仅重新检查，失败检出保持", before)
}

func TestUpdateBusyIntegration(t *testing.T) {
	x := windowUpdates(t)
	queue := make(chan func(), 32)
	a := app.OpenWithPost(x.Locations, func(f func()) { queue <- f })
	defer a.TerminateInFlight()
	a.WindowOpened()
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.After(20 * time.Second)
		for !done() {
			select {
			case f := <-queue:
				f()
			case <-deadline:
				t.Fatal("检查未返回")
			}
		}
	}
	wait(func() bool { return a.Model().Summary != nil })
	v := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer v.Close()
	button := focusButton(t, v, "检查更新")
	a.CheckNow()
	wait(func() bool { return a.Model().Progress.Total > 0 })
	v.Frame()
	sameButton(t, v, button, button.Name, true)
	if _, ok := v.AccessNamed("正在检查更新"); ok {
		t.Fatal("动画提前")
	}
	for _, d := range []time.Duration{0, time.Second} {
		v.Advance(d)
		update, ok := v.AccessNamed("全部更新")
		progress, seen := v.AccessNamed("检查中 0/2")
		search, _ := v.AccessNamed("搜索 3 个技能")
		add, _ := v.AccessNamed("添加")
		if !ok || !seen || !update.Disabled || progress.Bounds.X < update.Bounds.X+update.Bounds.W || progress.Bounds.X+progress.Bounds.W > 860 || search.Bounds.W != 240 || add.Bounds.X+add.Bounds.W > 860 || update.Bounds.Y < add.Bounds.Y+add.Bounds.H {
			t.Fatal(update, progress, search, add, v.Texts())
		}
		t.Log(d, update.Bounds, progress.Bounds, search.Bounds, add.Bounds)
	}
	wait(func() bool { return a.Model().Summary != nil })
	v.Advance(time.Second)
	sameButton(t, v, button, button.Name, false)
}

func TestUpdateVisibleRoots(t *testing.T) {
	x := windowUpdates(t)
	a := app.Open(x.Locations)
	a.WindowOpened()
	v := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer v.Close()
	if strings.Contains(strings.Join(v.Texts(), " "), "筛选外") {
		t.Error("未搜索误报筛选外")
	}
	if err := v.Click("全部更新"); err != nil {
		t.Fatal(err)
	}
	v.Frame()
	if r := a.Model().Updates; r.Review.ID == "" || len(r.Hidden.Roots) != 0 {
		t.Error("确认页误报", r.Hidden)
	}
	a.Search("第二个成员")
	if h := a.Model().HiddenUpdates(a.Model().AllUpdates()); len(h.Roots) != 1 || h.Roots[0] != x.Second.Root {
		t.Fatal("搜索仅命中第一根", h)
	}
	a.Search("")
	a.SelectScope(app.Projects)
	if h := a.Model().HiddenUpdates(a.Model().AllUpdates()); len(h.Roots) != 2 {
		t.Fatal("项目范围外", h)
	}
}

func TestUpdateKeptEntries(t *testing.T) {
	for _, allowed := range []int{0, 1} {
		t.Run(fmt.Sprint(allowed), func(t *testing.T) {
			x := windowUpdates(t)
			if allowed == 1 {
				r, err := registry.New(x.Locations).Load()
				if err != nil {
					t.Fatal(err)
				}
				proj := projection.New(x.Locations, x.Helper)
				item := p.Registration{Original: x.Original, Install: &p.FirstInstall{ID: r.Managed[0].ID, Root: x.Original.Path, Slug: "probe", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}}}
				impact, err := proj.PreviewInstallation([]p.Registration{item}, p.Catalog{}, r)
				if err != nil {
					t.Fatal(err)
				}
				for _, b := range proj.Install(impact, r) {
					if len(b.Issues) > 0 {
						t.Fatal(b)
					}
				}
			}
			a := app.Open(x.Locations)
			a.WindowOpened()
			a.ReviewUpdates(p.UpdateSelection{Originals: []p.CanonicalPath{x.Original.Path}})
			review := a.Model().Updates.Review
			if len(review.Originals) != 1 {
				t.Fatal(review)
			}
			impact := review.Originals[0].Impact
			if len(impact.Targets) != allowed || len(impact.Skipped) != 2-allowed {
				t.Fatal("样本", impact)
			}
			a.ConfirmUpdates(review.ID)
			results := a.Model().Updates.Results
			if len(results) != 1+allowed || results[0].Outcome != p.UpdateSuccess || allowed == 1 && len(results[1].Readbacks) != 1 {
				t.Fatal(results)
			}
			v := ui.NewTester(func() { setTheme(); updatePanel(a) }, 860, 640)
			defer v.Close()
			for _, skip := range impact.Skipped {
				label := "保留　" + hostNames([]p.Host{skip.Host}) + "　" + skip.Path + "　" + skip.Reason
				if !v.HasExactText(label) {
					t.Error("缺少", label)
				}
			}
		})
	}
}
