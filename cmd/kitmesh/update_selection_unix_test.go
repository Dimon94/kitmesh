//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestUpdateSelectionS1Window(t *testing.T) {
	x := windowUpdates(t)

	// 多仓账号 acme（repo-one, repo-two）和单仓账号 solo（only-repo）与项目同名技能 demo。
	skillsRoot := filepath.Join(x.Home, ".agents", "skills")
	for _, repo := range []struct{ owner, name string }{
		{"acme", "repo-one"},
		{"acme", "repo-two"},
		{"solo", "only-repo"},
	} {
		dir := filepath.Join(skillsRoot, repo.name)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: demo\ndescription: "+repo.owner+"-"+repo.name+"\n---\n")
		testkit.Repository(t, dir, "https://github.com/"+repo.owner+"/"+repo.name+".git")
	}
	project := filepath.Join(x.Home, "ProjectDemo")
	testkit.Write(t, filepath.Join(project, ".agents", "skills", "demo", "SKILL.md"), "---\nname: demo\ndescription: project-demo\n---\n")

	// 受管副本 C 的共享入口不应重计。
	if err := os.Symlink(string(x.Original.Path), filepath.Join(skillsRoot, "probe-shared")); err != nil {
		t.Fatal(err)
	}

	a := app.Open(x.Locations)
	if err := a.AddProject(project); err != nil {
		t.Fatal(err)
	}
	a.WindowOpened()
	a.Search("demo")

	v := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer v.Close()
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(label, err, v.Texts())
		}
		v.Frame()
	}

	joined := strings.Join(v.Texts(), " ")
	if !v.HasExactText("acme") || !v.HasExactText("only-repo") || !strings.Contains(joined, "项目技能，只在各自的项目里用") {
		t.Fatalf("搜索同名技能应单仓直接列仓库、多仓先列账号并分列项目技能: %v", v.Texts())
	}
	if v.HasExactText("solo") {
		t.Fatalf("单仓账号不应先列账号头: %v", v.Texts())
	}
	if !strings.Contains(joined, "2 个仓库 · 1 份副本可更新") {
		t.Fatalf("工具栏应展示准确的可更新检出与副本数量（别名与共享入口不重计）: %v", v.Texts())
	}

	// 独立「全选 / 取消全选」与「全部更新」区分，全选后取消勾选其中一项不改内容。
	headA := mustTip(t, string(x.First.Root))
	headB := mustTip(t, string(x.Second.Root))
	click("全选")
	if !v.HasExactText("取消全选") || !v.HasExactText("更新所选 3 项") || a.Model().Updates.Phase != "" {
		t.Fatalf("点击全选应切换为取消全选并展示更新所选 3 项，且不触发核对: %v", v.Texts())
	}
	a.ToggleUpdate(x.Original.Path)
	v.Frame()
	if !v.HasExactText("全选") || !v.HasExactText("更新所选 2 项") {
		t.Fatalf("全选后取消一项应回切全选并更新数量: %v", v.Texts())
	}
	if mustTip(t, string(x.First.Root)) != headA || mustTip(t, string(x.Second.Root)) != headB {
		t.Fatal("全选与取消勾选不应修改 Git HEAD")
	}

	activate := func(label string) {
		t.Helper()
		if err := v.Focus(label); err != nil {
			t.Fatal(label, err, v.Texts())
		}
		v.Key(0, ui.KeyEnter)
		v.Frame()
	}

	// 全部更新明确列出搜索外的 B，且 A 列全部成员。
	click("全部更新")
	joined = strings.Join(v.Texts(), " ")
	if !strings.Contains(joined, "搜索和筛选外　"+string(x.Second.Root)) || !strings.Contains(joined, "一起更新　demo（来源根目录）、extra（extra）") {
		t.Fatalf("全部更新应明确列出搜索外 B 和 A 的全部成员: %v", v.Texts())
	}
	activate("取消")
	activate("重新检查")
	activate("收起结果")

	// 单项更新 A 不扩至同源其他根 B。
	activate("更新 " + string(x.First.Root))
	rev := a.Model().Updates.Review
	if len(rev.Roots) != 1 || rev.Roots[0].Candidate.Target.Checkout.Root != x.First.Root || len(rev.Roots[0].Candidate.Skills) != 2 || len(rev.Originals) != 0 {
		t.Fatalf("单项更新应只含 A 及其全部成员: %+v", rev)
	}
}

func TestUpdateSelectionS2BlockedWindow(t *testing.T) {
	t.Run("登记受限", func(t *testing.T) {
		x := windowUpdates(t)
		regPath := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "registry.json")
		testkit.Write(t, regPath, "{bad")
		a := app.Open(x.Locations)
		a.WindowOpened()
		v := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, regPath) || !strings.Contains(joined, "修复后重新扫描") {
			t.Fatalf("登记受限应显示登记路径与修复办法: %v", v.Texts())
		}
	})

	t.Run("扫描不全", func(t *testing.T) {
		x := windowUpdates(t)
		unreadable := filepath.Join(x.Home, ".claude", "skills")
		if err := os.MkdirAll(unreadable, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unreadable, 0000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0755) })
		a := app.Open(x.Locations)
		a.WindowOpened()
		v := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "扫描不完整") || !strings.Contains(joined, unreadable) {
			t.Fatalf("扫描不全应显示受限目录位置与处理办法: %v", v.Texts())
		}
	})

	t.Run("缺Git", func(t *testing.T) {
		x := windowUpdates(t)
		t.Setenv("PATH", t.TempDir())
		a := app.Open(x.Locations)
		a.WindowOpened()
		v := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "找不到 Git") || !strings.Contains(joined, "重新扫描") {
			t.Fatalf("缺 Git 应显示安装与重扫提示: %v", v.Texts())
		}
	})
}

func TestUpdateSelectionS3EmptyAndMixedWindow(t *testing.T) {
	x := windowUpdates(t)
	r, err := registry.New(x.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Managed) == 0 {
		t.Fatal("缺少受管副本样本")
	}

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

	a := app.Open(x.Locations)
	a.WindowOpened()
	testkit.Write(t, filepath.Join(string(x.First.Root), "README"), "本地改动\n")

	v := ui.NewTester(func() { setTheme(); updatePanel(a) }, 860, 640)
	defer v.Close()

	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{currentRoot, x.First.Root, fetchFailRoot}})
	v.Frame()
	joined := strings.Join(v.Texts(), " ")
	if !strings.Contains(joined, "本次没有可更新项") ||
		!strings.Contains(joined, string(currentRoot)) ||
		!strings.Contains(joined, string(x.First.Root)) ||
		!strings.Contains(joined, string(fetchFailRoot)) {
		t.Fatalf("空可执行范围应在原页分列已最新、本地改动与取回失败: %v", v.Texts())
	}

	a.ReviewUpdates(p.UpdateSelection{
		Roots:     []p.CanonicalPath{x.Second.Root, x.First.Root},
		Originals: []p.CanonicalPath{x.Original.Path},
	})
	v.Frame()
	joined = strings.Join(v.Texts(), " ")
	if !strings.Contains(joined, "仓库　"+string(x.Second.Root)) ||
		!strings.Contains(joined, "受管副本　"+string(x.Original.Path)) ||
		!strings.Contains(joined, "保留") {
		t.Fatalf("混合计划应按根和副本列出两版、宿主与保留项: %v", v.Texts())
	}

	oldID := a.Model().Updates.Review.ID
	if err := v.Click("取消"); err != nil {
		t.Fatal(err)
	}
	v.Frame()
	a.ConfirmUpdates(oldID)
	v.Frame()
	if !strings.Contains(strings.Join(v.Texts(), " "), "旧确认已失效") || a.Model().Updates.Phase != app.UpdateCancelled {
		t.Fatalf("取消后应提示旧确认失效并保持已取消态: %v", v.Texts())
	}
}

func TestUpdateSelectionS4DirectRowWindow(t *testing.T) {
	x := windowUpdates(t)
	sibling := filepath.Join(x.Home, "sibling-worktree")
	testkit.Git(t, string(x.First.Root), "worktree", "add", "-q", "-b", "side", sibling)

	a := app.Open(x.Locations)
	a.WindowOpened()
	v := ui.NewTester(func() { setTheme(); windowContent(a, x.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer v.Close()

	// 同源两根（First 与 Second）并存时，展开 First 行完成完整披露，单击直接更新不再弹窗。
	if err := v.Click("展开 " + string(x.First.Root)); err != nil {
		t.Fatal(err, v.Texts())
	}
	v.Frame()
	if !strings.Contains(strings.Join(v.Texts(), " "), "本次更新范围 · 核对一致才直接更新") {
		t.Fatalf("展开检出行后应展示完整披露: %v", v.Texts())
	}

	headB := mustTip(t, string(x.Second.Root))
	headSibling := mustTip(t, sibling)
	if err := v.Click("更新 " + string(x.First.Root)); err != nil {
		t.Fatal(err, v.Texts())
	}
	v.Frame()

	tip := mustTip(t, x.Remote)
	m := a.Model()
	if m.Updates.Phase != app.UpdateReported || len(m.Updates.Results) != 1 || m.Updates.Results[0].Outcome != p.UpdateSuccess {
		t.Fatalf("完整披露后单击展开行应直接完成更新，不弹窗: %+v", m.Updates)
	}
	if mustTip(t, string(x.First.Root)) != tip || m.ByRoot[x.First.Root].Facts.Head != tip {
		t.Fatalf("窗口与真实 HEAD 应一致: disk=%s model=%s tip=%s", mustTip(t, string(x.First.Root)), m.ByRoot[x.First.Root].Facts.Head, tip)
	}
	if mustTip(t, string(x.Second.Root)) != headB || mustTip(t, sibling) != headSibling {
		t.Fatal("B 与兄弟工作树应保持不变")
	}
}
