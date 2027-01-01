//go:build !windows

package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/eligibility"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestUpdatesS1SelectAllAndScope(t *testing.T) {
	x := updateSample(t)
	sharedCopy := filepath.Join(x.Home, ".agents", "skills", "probe-shared")
	if err := os.Symlink(string(x.Original.Path), sharedCopy); err != nil {
		t.Fatal(err)
	}
	a := Open(x.Locations)
	a.WindowOpened()
	a.Search("extra")

	all := a.Model().AllUpdates()
	if len(all.Roots) != 2 || len(all.Originals) != 1 {
		t.Fatalf("别名与共享入口不应重计: %+v", all)
	}
	if h := a.Model().HiddenUpdates(all); !slices.Equal(h.Roots, []p.CanonicalPath{x.Second.Root}) || !slices.Equal(h.Originals, []p.CanonicalPath{x.Original.Path}) {
		t.Fatalf("搜索命中 A 的 extra 时应明确列出搜索外 B 和 C: %+v", h)
	}

	headA := strings.TrimSpace(testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD"))
	headB := strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD"))
	origScript := updateBytes(t, filepath.Join(string(x.Original.Path), "scripts", "run"))

	a.ToggleSelectAllUpdates()
	if !a.Model().AllUpdatesSelected() || len(a.Model().SelectedUpdates.Roots) != 2 || len(a.Model().SelectedUpdates.Originals) != 1 {
		t.Fatalf("独立全选应选中全部可更新项: %+v", a.Model().SelectedUpdates)
	}
	if a.Model().Updates.Phase != "" {
		t.Fatalf("独立全选不应触发核对或更新: %+v", a.Model().Updates)
	}

	a.ToggleUpdate(x.Original.Path)
	if a.Model().AllUpdatesSelected() || len(a.Model().SelectedUpdates.Roots) != 2 || len(a.Model().SelectedUpdates.Originals) != 0 {
		t.Fatalf("全选后取消一项应只减少该项: %+v", a.Model().SelectedUpdates)
	}
	if strings.TrimSpace(testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD")) != headA ||
		strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD")) != headB ||
		updateBytes(t, filepath.Join(string(x.Original.Path), "scripts", "run")) != origScript {
		t.Fatal("全选与取消勾选不应修改磁盘内容")
	}

	a.ToggleSelectAllUpdates()
	if !a.Model().AllUpdatesSelected() {
		t.Fatalf("再次全选应补齐剩余项: %+v", a.Model().SelectedUpdates)
	}
	a.ToggleSelectAllUpdates()
	if a.Model().AllUpdatesSelected() || len(a.Model().SelectedUpdates.Roots)+len(a.Model().SelectedUpdates.Originals) != 0 {
		t.Fatalf("已全选时点击应取消全选: %+v", a.Model().SelectedUpdates)
	}

	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}})
	rev := a.Model().Updates.Review
	if rev.ID == "" || len(rev.Roots) != 1 || rev.Roots[0].Candidate.Target.Checkout.Root != x.First.Root || len(rev.Roots[0].Candidate.Skills) != 2 || len(rev.Originals) != 0 {
		t.Fatalf("单项更新应仅包含 A 且列出全部成员、不扩至 B: %+v", rev)
	}
	a.CancelUpdates(rev.ID)
}

func TestUpdatesS2BlockedRecoveryAndMappings(t *testing.T) {
	t.Run("登记受限", func(t *testing.T) {
		x := updateSample(t)
		regPath := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "registry.json")
		testkit.Write(t, regPath, "{invalid-json")
		a := Open(x.Locations)
		a.WindowOpened()
		m := a.Model()
		if m.Blocked == nil || m.CheckBlocked == "" || !strings.Contains(m.CheckBlocked, regPath) {
			t.Fatalf("登记受限应给出登记路径与阻断说明: blocked=%v checkBlocked=%q", m.Blocked, m.CheckBlocked)
		}
		a.ToggleSelectAllUpdates()
		a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}})
		if a.Model().Updates.Phase != "" || len(a.Model().SelectedUpdates.Roots) != 0 {
			t.Fatalf("登记受限时禁止选择与核对: %+v", a.Model().Updates)
		}
	})

	t.Run("扫描不全", func(t *testing.T) {
		x := updateSample(t)
		unreadable := filepath.Join(x.Home, ".claude", "skills")
		if err := os.MkdirAll(unreadable, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unreadable, 0000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0755) })
		a := Open(x.Locations)
		a.WindowOpened()
		m := a.Model()
		if m.Outcome == p.Complete || m.CheckBlocked == "" || !strings.Contains(m.CheckBlocked, "重新扫描") {
			t.Fatalf("扫描不全应阻断并提示重新扫描: outcome=%v checkBlocked=%q", m.Outcome, m.CheckBlocked)
		}
		if !slices.ContainsFunc(m.Issues, func(i p.Issue) bool { return i.Path == unreadable && i.Detail() != "" }) {
			t.Fatalf("扫描不全应列出受限目录位置与原因: %+v", m.Issues)
		}
		a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}})
		if a.Model().Updates.Phase != "" {
			t.Fatalf("扫描不全时禁止核对更新: %+v", a.Model().Updates)
		}
	})

	t.Run("缺Git", func(t *testing.T) {
		x := updateSample(t)
		t.Setenv("PATH", t.TempDir())
		a := Open(x.Locations)
		a.WindowOpened()
		m := a.Model()
		if !strings.Contains(m.CheckBlocked, "Git") || !strings.Contains(m.CheckBlocked, "重新扫描") {
			t.Fatalf("缺 Git 应提示安装并重新扫描: %q", m.CheckBlocked)
		}
		a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}})
		if a.Model().Updates.Phase != "" {
			t.Fatalf("缺 Git 时禁止核对更新: %+v", a.Model().Updates)
		}
	})

	t.Run("恢复重扫不继承替换与失效映射且普通绑定不换入", func(t *testing.T) {
		x := updateSample(t)
		indepRoot := p.CanonicalPath(filepath.Join(x.Home, ".agents", "skills", "indep"))
		testkit.Git(t, x.Home, "clone", "-q", "--no-local", x.CopyRemote, string(indepRoot))
		testkit.Git(t, string(indepRoot), "reset", "--hard", "HEAD~1")
		testkit.Git(t, string(indepRoot), "remote", "set-url", "origin", "https://github.com/Demo/Tools.git")

		plainCopy := filepath.Join(x.Home, ".claude", "skills", "plain-copy")
		testkit.Write(t, filepath.Join(plainCopy, "SKILL.md"), "---\nname: demo\ndescription: 普通副本\n---\n旧内容\n")
		a := Open(x.Locations)
		a.WindowOpened()
		targetID := p.SkillID{Source: x.First.Source, RelativeDir: ""}
		if err := a.CreateMapping(p.CanonicalPath(plainCopy), targetID); err != nil {
			t.Fatal(err)
		}
		a.CheckNow()
		if slices.Contains(a.Model().AllUpdates().Originals, p.CanonicalPath(plainCopy)) {
			t.Fatalf("普通来源绑定不应成为受管副本候选: %+v", a.Model().AllUpdates())
		}

		a.ToggleUpdate(x.First.Root)
		a.ToggleUpdate(x.Second.Root)
		a.ToggleUpdate(indepRoot)
		if len(a.Model().SelectedUpdates.Roots) != 3 {
			t.Fatalf("应已勾选三根: %+v", a.Model().SelectedUpdates)
		}

		// 移除普通副本所在目录令该映射失效，并替换 First 为新克隆目录。
		if err := os.RemoveAll(plainCopy); err != nil {
			t.Fatal(err)
		}
		moved := filepath.Join(x.Home, "first-moved")
		if err := os.Rename(string(x.First.Root), moved); err != nil {
			t.Fatal(err)
		}
		testkit.Git(t, x.Home, "clone", "-q", "--no-local", x.Remote, string(x.First.Root))
		testkit.Git(t, string(x.First.Root), "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")

		a.Rescan()
		m := a.Model()
		if slices.Contains(m.SelectedUpdates.Roots, x.First.Root) || slices.Contains(m.SelectedUpdates.Roots, x.Second.Root) {
			t.Fatalf("恢复重扫不应继承被替换对象或失效映射关联根的选择: %+v", m.SelectedUpdates)
		}
		if !slices.Equal(m.SelectedUpdates.Roots, []p.CanonicalPath{indepRoot}) {
			t.Fatalf("独立根的选择应保留: %+v", m.SelectedUpdates)
		}
		// 强行请求换入普通绑定应被拒绝，独立根 indepRoot 仍可继续核对与更新。
		a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{indepRoot}, Originals: []p.CanonicalPath{p.CanonicalPath(plainCopy)}})
		rev := a.Model().Updates.Review
		if rev.ID == "" || len(rev.Roots) != 1 || rev.Roots[0].Candidate.Target.Checkout.Root != indepRoot || len(rev.Originals) != 0 || len(rev.Excluded) != 1 || rev.Excluded[0].Path != p.CanonicalPath(plainCopy) {
			t.Fatalf("普通绑定应被排除且独立根 indepRoot 应可继续: %+v", rev)
		}
		a.ConfirmUpdates(rev.ID)
		if res := a.Model().Updates.Results; len(res) != 1 || res[0].Path != indepRoot || res[0].Outcome != p.UpdateSuccess {
			t.Fatalf("独立根 indepRoot 应成功更新: %+v", res)
		}
	})
}

func TestUpdatesS3EmptyScopeMixedPlanAndCancel(t *testing.T) {
	x := updateSample(t)
	r, err := registry.New(x.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	installUpdateCopy(t, x, r)

	// 额外准备一个已最新根 C_current 和一个取回失败根 C_fetchfail，First 制造本地改动，Second 保持可更新。
	skillsRoot := filepath.Join(x.Home, ".agents", "skills")
	currentRoot := p.CanonicalPath(filepath.Join(skillsRoot, "current"))
	testkit.Git(t, x.Home, "clone", "-q", "--no-local", x.Remote, string(currentRoot))
	testkit.Git(t, string(currentRoot), "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")

	badRemote := filepath.Join(x.Home, "missing-remote")
	testkit.Write(t, filepath.Join(badRemote, "SKILL.md"), "---\nname: bad\ndescription: broken\n---\n")
	testkit.Repository(t, badRemote, "")
	fetchFailRoot := p.CanonicalPath(filepath.Join(skillsRoot, "fetchfail"))
	testkit.Git(t, x.Home, "clone", "-q", "--no-local", badRemote, string(fetchFailRoot))
	if err := os.RemoveAll(badRemote); err != nil {
		t.Fatal(err)
	}

	a := Open(x.Locations)
	a.WindowOpened()
	// 检查完成后再对 First 引入本地改动。
	testkit.Write(t, filepath.Join(string(x.First.Root), "README"), "本地手改\n")

	// 1. 空可执行范围：已最新 + 本地改动 + 取回失败同批。
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{currentRoot, x.First.Root, fetchFailRoot}})
	empty := a.Model().Updates
	if empty.Phase != UpdateReported || empty.Review.ID != "" || len(empty.Review.Roots) != 0 || len(empty.Review.Excluded) != 3 {
		t.Fatalf("空可执行范围应直接报告三项排除原因: %+v", empty)
	}
	byPath := map[p.CanonicalPath]p.Result{}
	for _, res := range empty.Review.Excluded {
		byPath[res.Path] = res
	}
	if byPath[currentRoot].Reason == "" || byPath[x.First.Root].Reason == "" || byPath[fetchFailRoot].Reason == "" {
		t.Fatalf("三项应各自给出具体原因: %+v", byPath)
	}
	if byPath[currentRoot].Reason == byPath[x.First.Root].Reason || byPath[x.First.Root].Reason == byPath[fetchFailRoot].Reason {
		t.Fatalf("已最新、本地改动、取回失败应可区分: %+v", byPath)
	}

	// 2. 混合计划（Second + 受管副本 + 排除项 First）后取消。
	obsBefore, err := registry.New(x.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	copyBefore := updateBytes(t, filepath.Join(string(x.Original.Path), "scripts", "run"))
	entryBefore := updateBytes(t, filepath.Join(x.Home, ".codex", "skills", "probe", "scripts", "run"))
	secondBefore := strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD"))

	a.ReviewUpdates(p.UpdateSelection{
		Roots:     []p.CanonicalPath{x.Second.Root, x.First.Root},
		Originals: []p.CanonicalPath{x.Original.Path},
	})
	mixed := a.Model().Updates
	if mixed.Phase != UpdateShown || mixed.Review.ID == "" || len(mixed.Review.Roots) != 1 || len(mixed.Review.Originals) != 1 || len(mixed.Review.Excluded) != 1 {
		t.Fatalf("混合计划应分列可执行根、副本和排除项: %+v", mixed)
	}
	if mixed.Review.Roots[0].Candidate.Head == "" || mixed.Review.Roots[0].Candidate.Tip == "" ||
		mixed.Review.Originals[0].Copy.Base.Commit == "" || mixed.Review.Originals[0].Copy.Tip.Commit == "" ||
		len(mixed.Review.Originals[0].Impact.Targets) == 0 {
		t.Fatalf("混合计划应列出两版提交与宿主影响: %+v", mixed.Review)
	}

	oldID := mixed.Review.ID
	a.CancelUpdates(oldID)
	a.ConfirmUpdates(oldID)
	if a.Model().Updates.Phase != UpdateCancelled || len(a.Model().Updates.Results) != 0 {
		t.Fatalf("取消后旧确认 ID 应失效: %+v", a.Model().Updates)
	}
	obsAfter, err := registry.New(x.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	if obsAfter.Observations[x.Second.Root] != obsBefore.Observations[x.Second.Root] ||
		strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD")) != secondBefore ||
		updateBytes(t, filepath.Join(string(x.Original.Path), "scripts", "run")) != copyBefore ||
		updateBytes(t, filepath.Join(x.Home, ".codex", "skills", "probe", "scripts", "run")) != entryBefore {
		t.Fatal("取消后原件、观察与宿主入口必须保持不变")
	}
}

func TestUpdatesS4DirectDisclosureSingleApplyAndSiblings(t *testing.T) {
	x := updateSample(t)
	// 在 First 的同仓创建不同分支的兄弟工作树，并写入会落盘标记的 post-merge 钩子。
	sibling := filepath.Join(x.Home, "sibling-worktree")
	testkit.Git(t, string(x.First.Root), "worktree", "add", "-q", "-b", "side-branch", sibling)
	hookMarker := filepath.Join(x.Home, "hook-ran")
	hookPath := filepath.Join(string(x.First.Root), ".git", "hooks", "post-merge")
	testkit.Write(t, hookPath, "#!/bin/sh\necho ran > \""+hookMarker+"\"\n")
	if err := os.Chmod(hookPath, 0755); err != nil {
		t.Fatal(err)
	}

	a := Open(x.Locations)
	a.WindowOpened()
	var plan p.CheckoutPlan
	var direct bool
	for _, c := range a.Model().Candidates() {
		if c.Target.Checkout.Root == x.First.Root {
			plan, direct = a.Model().DisclosedCheckout(c)
			break
		}
	}
	if !direct || plan.Candidate.Target.Checkout.Root != x.First.Root {
		t.Fatalf("普通纯检出 A 应允许原页完整披露直接更新: direct=%v plan=%+v", direct, plan)
	}

	headB := strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD"))
	headSibling := strings.TrimSpace(testkit.Git(t, sibling, "rev-parse", "HEAD"))
	rescanCount := 0
	inspect := a.inspectCheckout
	a.inspectCheckout = func(ctx context.Context, c p.Checkout) (p.Facts, error) {
		if c.Root == x.First.Root {
			rescanCount++
		}
		return inspect(ctx, c)
	}
	wait := desktop(t, a)
	a.UpdateCheckout(plan)
	a.UpdateCheckout(plan)
	wait(func(m SkillReadModel) bool { return m.Updates.Phase == UpdateReported })

	m := a.Model()
	tip := strings.TrimSpace(testkit.Git(t, x.Remote, "rev-parse", "HEAD"))
	actualA := strings.TrimSpace(testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD"))
	if len(m.Updates.Results) != 1 || m.Updates.Results[0].Outcome != p.UpdateSuccess || actualA != tip || m.ByRoot[x.First.Root].Facts.Head != tip {
		t.Fatalf("直接更新后窗口与真实 HEAD 应一致: actual=%s tip=%s model=%s results=%+v", actualA, tip, m.ByRoot[x.First.Root].Facts.Head, m.Updates.Results)
	}
	if rescanCount != 1 {
		t.Fatalf("重复提交应只产生一次完整重扫: %d", rescanCount)
	}
	if cmds := updateBytes(t, filepath.Join(x.Home, "commands")); strings.Count(cmds, " merge --ff-only ") != 1 {
		t.Fatalf("重复提交应只产生一次快进执行: %s", cmds)
	}
	if _, err := os.Stat(hookMarker); !os.IsNotExist(err) {
		t.Fatalf("合并钩子不应执行: %v", err)
	}
	if strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD")) != headB ||
		strings.TrimSpace(testkit.Git(t, sibling, "rev-parse", "HEAD")) != headSibling {
		t.Fatal("B 与兄弟工作树必须保持不变")
	}
	if got := eligibility.Evaluate(x.Second, m.ByRoot[x.Second.Root].Facts, m.ByRoot[x.Second.Root].Last); got.State != p.UpdateAvailable {
		t.Fatalf("未选根 B 状态不应被改写: %+v", got)
	}
}
