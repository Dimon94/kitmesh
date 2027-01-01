//go:build !windows

package main

import (
	"bytes"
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

func sourceHostsWithGitCmd(t *testing.T, l p.Locations, hosts ...string) {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, hosts...)
	if err := os.Symlink(gitBin, filepath.Join(l.Home, "bin", "git")); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
}

func TestBatch2S3S12S16S22WindowTakeoverAndFilter(t *testing.T) {
	l := testkit.New(t)

	// 1. 正常未接管 Git 原件 release-notes + 无依据未归因 audit-log。
	repo := filepath.Join(l.Home, "kit")
	rnDir := filepath.Join(repo, "skills", "release-notes")
	testkit.Write(t, filepath.Join(rnDir, "SKILL.md"), "---\nname: release-notes\ndescription: 生成发布说明\n---\n# release-notes\n")
	testkit.Repository(t, repo, "https://github.com/demo/kit.git")
	sourceHostsWithGitCmd(t, l, "antigravity", "codex")
	if err := os.MkdirAll(filepath.Join(l.Home, ".codex", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rnDir, filepath.Join(l.Home, ".codex", "skills", "release-notes")); err != nil {
		t.Fatal(err)
	}
	// 无依据本机技能 audit-log：按真实筛选规则，筛档位时不得显示。
	testkit.Write(t, filepath.Join(l.Home, ".codex", "skills", "audit-log", "SKILL.md"), "---\nname: audit-log\ndescription: 审计日志\n---\n")

	rulePath := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	testkit.Write(t, rulePath, "# 我的规则\n保留正文。\n")
	regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
	testkit.Write(t, regPath, `{"schemaVersion":2,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`)
	beforeReg, _ := os.ReadFile(regPath)
	beforeRule, _ := os.ReadFile(rulePath)

	a := app.Open(l)
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 按真实筛选规则：筛「停用」时无依据的 audit-log 不得出现。
	clickAll(t, v, "筛选", "状态", "停用")
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if has("audit-log") {
		t.Fatalf("无依据的 audit-log 在停用筛选下不得显示：%v", v.Texts())
	}
	clickAll(t, v, "清除筛选")

	// 展开行内接管确认：合并首次个人指引与 v2 升级；先取消验证零写。
	clickAll(t, v, "交给 KitMesh 接管", "Antigravity")
	for _, want := range []string{
		"确认接管并启用 release-notes",
		"首次为 Antigravity 启用按需搜索 · 个人指引",
		"kitmesh-skill-index/SKILL.md",
		"撤销时只移除此指引的 KitMesh 受管段，保留个人正文。",
		"需要同步升级本机记录格式（只提交一次）",
	} {
		if !has(want) {
			t.Fatalf("合并确认缺少 %q：%v", want, v.Texts())
		}
	}
	clickAll(t, v, "取消")
	if got, _ := os.ReadFile(regPath); !bytes.Equal(got, beforeReg) {
		t.Fatal("取消后不应改写登记")
	}
	if got, _ := os.ReadFile(rulePath); !bytes.Equal(got, beforeRule) {
		t.Fatal("取消后不应改写 GEMINI.md")
	}

	// 重新展开并确认接管 -> 行内读回 -> 使用位置(15) -> 关闭保留状态 -> 重开一致。
	clickAll(t, v, "交给 KitMesh 接管", "Antigravity", "确认接管并启用")
	for _, want := range []string{"release-notes · Antigravity 已改为按需搜索（个人指引与索引已就绪）。", "新会话调用尚未验证"} {
		if !has(want) {
			t.Fatalf("行内读回缺少 %q：%v", want, v.Texts())
		}
	}
	clickAll(t, v, "使用位置　release-notes · Antigravity")
	if insp := a.Model().Inspection; insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Antigravity}) {
		t.Fatalf("使用检查宿主或范围不符：%+v", insp)
	}
	if !has("使用检查") || !has("仅个人范围") {
		t.Fatalf("使用检查弹窗内容缺失：%v", v.Texts())
	}
	clickAll(t, v, "关闭")
	if a.Model().Inspection != nil {
		t.Fatal("关闭后应退出使用检查")
	}

	// 重开窗口验证持久化读回。
	reopened := app.Open(l)
	if len(reopened.Model().Records.Managed) != 1 || reopened.Model().Records.SchemaVersion != 3 {
		t.Fatalf("重开后登记未持久化：%+v", reopened.Model().Records)
	}
}

func TestBatch2S4WindowSharedReadersStaleAndExclusiveOnly(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi", "antigravity")
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 共享技能\n---\n# alpha\n")

	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	sharedEntry := filepath.Join(l.Home, ".agents", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(sharedEntry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, sharedEntry); err != nil {
		t.Fatal(err)
	}
	a.Rescan()

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 展开行并明确选择 Codex 专属入口改为仅手动（不猜多宿主）。
	clickAll(t, v, "展开 alpha", "alpha · Codex 档位 按需搜索", "仅手动")
	for _, want := range []string{"只改专属入口，共享入口仍可读", "个人共享目录　" + sharedEntry, "确认（仅改专属）"} {
		if !has(want) {
			t.Errorf("S4 确认弹窗缺少 %q：%v", want, v.Texts())
		}
	}

	if has("彻底停用") {
		t.Error("改为仅手动不应提到彻底停用")
	}
	// 确认前制造读取方变化 -> 点击确认作废旧确认、零写入 -> 重新检查后确认 -> 提示仅改专属且不提示彻底停用。
	lateReader := filepath.Join(l.Home, ".claude", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(lateReader), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, lateReader); err != nil {
		t.Fatal(err)
	}
	clickAll(t, v, "确认（仅改专属）")
	if strings.Count(strings.Join(v.Texts(), " "), "上次确认") != 1 || !has("上次确认已失效") || !has("新增读取方") || !has(lateReader) || !has("请点「重新检查」") {
		t.Fatalf("读取方变化后应提示旧确认失效：%v", v.Texts())
	}
	clickAll(t, v, "重新检查")
	if !has("Claude Code 个人目录　"+lateReader) || has("个人共享目录　"+lateReader) {
		t.Errorf("读者目录不符：%v", v.Texts())
	}
	clickAll(t, v, "确认（仅改专属）")
	if !has("alpha · Codex 已改为仅手动（仅改专属入口，共享入口仍可读）。") {
		t.Fatalf("完成后未标明仅改专属与共享仍可读：%v", v.Texts())
	}
	if has("已彻底停用") {
		t.Fatalf("共享仍可读时不得提示已彻底停用：%v", v.Texts())
	}

	// 异步延迟发布反例：共享预览后新增读者再点确认，失效卡片留在原行可见、可重新检查与重选，且按钮不残留 disabled+busy。
	t.Run("异步延迟发布失效可见且释放忙碌", func(t *testing.T) {
		l2 := testkit.New(t)
		testkit.SourceHosts(t, l2, "codex", "pi", "antigravity")
		d2 := filepath.Join(l2.Home, "alpha")
		testkit.Write(t, filepath.Join(d2, "SKILL.md"), "---\nname: alpha\ndescription: 共享异步\n---\n# alpha\n")
		seed := installAlpha(t, l2, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
		_ = seed
		shared2 := filepath.Join(l2.Home, ".agents", "skills", "alpha")
		if err := os.MkdirAll(filepath.Dir(shared2), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(d2, shared2); err != nil {
			t.Fatal(err)
		}

		posted := make(chan func(), 8)
		a2 := app.OpenWithPost(l2, func(fn func()) { posted <- fn })
		defer a2.TerminateInFlight()
		(<-posted)()

		v2 := ui.NewTester(func() { mainWindow(a2, l2, newWindowState(a2)) }, 860, 640)
		defer v2.Close()
		has2 := func(sub string) bool { return strings.Contains(strings.Join(v2.Texts(), " "), sub) }

		clickAll(t, v2, "展开 alpha", "alpha · Codex 档位 按需搜索", "仅手动")
		// 02 行内一次披露（非弹窗）。
		if !has2("确认调整 alpha 在 Codex 的入口") || !has2("只改专属入口，共享入口仍可读") {
			t.Fatalf("未在原行内披露共享影响：%v", v2.Texts())
		}
		oldID := a2.Model().ExposurePreview.ID
		late2 := filepath.Join(l2.Home, ".claude", "skills", "alpha")
		if err := os.MkdirAll(filepath.Dir(late2), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(d2, late2); err != nil {
			t.Fatal(err)
		}

		clickAll(t, v2, "确认（仅改专属）")
		// 投递主线程发布失效结果并推进时间越过 MinDwell。
		(<-posted)()
		v2.Advance(time.Second)

		if !has2("上次确认已失效") || has2("已作废") || !has2("重新检查") {
			t.Fatalf("异步失效后原行未显示作废提示与重新检查：%v", v2.Texts())
		}
		if btn, ok := v2.AccessNamed("alpha · Codex 档位 按需搜索"); !ok || btn.Disabled || btn.Busy {
			t.Fatalf("异步失效后 Codex 档位按钮不应残留 disabled/busy：ok=%v btn=%+v", ok, btn)
		}
		// 即使删除新增读者恢复原状，旧凭据仍不可重放。
		if err := os.Remove(late2); err != nil {
			t.Fatal(err)
		}
		if err := a2.ConfirmExposurePlan(oldID); err != nil {
			t.Fatal(err)
		}
		// 重新检查先发布检查结果并恢复按钮，不等待后台会话统计完成；随后确认并排空主线程回调队列。
		clickAll(t, v2, "重新检查", "确认（仅改专属）")
		for len(a2.Model().PendingExposure) > 0 {
			(<-posted)()
		}
		v2.Advance(time.Second)
		if !has2("alpha · Codex 已改为仅手动（仅改专属入口，共享入口仍可读）。") {
			t.Fatalf("异步重查重选后未成功：%v", v2.Texts())
		}
	})
}

func TestBatch2S16WindowProjectDiscrepancyAndRecheck(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "pi")
	proj := filepath.Join(l.Home, "Atlas")
	skillDir := filepath.Join(proj, ".agents", "skills", "lint")
	testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")

	regDir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	regPath := filepath.Join(regDir, "registry.json")
	testkit.Write(t, regPath, `{"schemaVersion":2,"projectScanRoots":[{"canonicalPath":"`+proj+`","asFoundPath":"`+proj+`"}],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`)
	beforeReg, _ := os.ReadFile(regPath)

	a := app.Open(l)
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	clickAll(t, v, "lint 档位 常驻自动", "仅手动")
	if !has("登记将从 v2 升级到 v3") {
		t.Fatalf("v2 项目改档应披露升级：%v", v.Texts())
	}

	if err := os.Chmod(regDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(regDir, 0o700) })

	clickAll(t, v, "确认更改")
	for _, want := range []string{"状态待核实", "未核实 · 不报成功"} {
		if !has(want) {
			t.Fatalf("差异状态应明确标待核实且不报成功，缺少 %q：%v", want, v.Texts())
		}
	}

	if err := os.Chmod(regDir, 0o700); err != nil {
		t.Fatal(err)
	}
	clickAll(t, v, "重新检查")
	if !has("重新检查完成 · 请按当前实际状态重新选择") || !has("上次确认已作废 · 不自动重跑") {
		t.Fatalf("只读重查后应提示按现状重选且不自动重跑：%v", v.Texts())
	}
	if !has("Pi 已应用本机设置（"+skillDir+"）") || !has("Pi 本机实际配置为「仅手动」，登记或默认用法为「常驻自动」。") {
		t.Error(v.Texts())
	}
	if got, _ := os.ReadFile(regPath); !bytes.Equal(got, beforeReg) {
		t.Fatal("只读重查不得自动改写登记")
	}
}

func TestProjectConfigurationReadbackAndTargets(t *testing.T) {
	l := testkit.New(t)
	sourceHostsWithGitCmd(t, l, "pi")
	aRoot, bRoot := filepath.Join(l.Home, "Atlas"), filepath.Join(l.Home, "Boreal")
	install := func(root, name string) string {
		dir := filepath.Join(root, ".pi", "skills", name)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: 测试\n---\n")
		return dir
	}
	alpha, beta := install(aRoot, "alpha"), install(aRoot, "beta")
	other, registered := install(bRoot, "beta"), install(bRoot, "registered")
	setup := app.Open(l)
	for _, root := range []string{aRoot, bRoot} {
		if err := setup.AddProject(root); err != nil {
			t.Fatal(err)
		}
	}
	store := registry.New(l)
	records, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := projection.New(l, "")
	apply := func(root string, targets ...p.InstallTarget) {
		t.Helper()
		impact := p.Impact{Operation: p.ProjectLevel, Scope: p.SurfaceScope{Workspace: p.CanonicalPath(root), Host: p.Pi}, Targets: targets}
		for _, r := range proj.ApplyProject(impact, records) {
			if !app.Installed(r) {
				t.Fatal(r)
			}
		}
	}
	target := func(dir string, level p.ExposureLevel) p.InstallTarget {
		return p.InstallTarget{Path: dir, Claim: p.Claim{Host: p.Pi, Level: level}}
	}
	apply(aRoot, target(beta, p.Disabled))
	apply(bRoot, target(other, p.Indexed), target(registered, p.Disabled))
	if _, err := store.Commit(registry.SetProjectExposure([]p.ProjectClaim{
		{Path: p.CanonicalPath(other), Host: p.Pi, Level: p.Indexed},
		{Path: p.CanonicalPath(registered), Host: p.Pi, Level: p.ManualOnly},
	})); err != nil {
		t.Fatal(err)
	}
	indexes, err := filepath.Glob(filepath.Join(l.ConfigDir, "com.dimon.kitmesh/project-indexes/pi/*/catalog.tsv"))
	if err != nil || len(indexes) != 1 {
		t.Fatal(indexes, err)
	}
	if err := os.Remove(indexes[0]); err != nil {
		t.Fatal(err)
	}
	a := app.Open(l)
	a.SelectScope(app.Projects)
	state := newWindowState(a)
	state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(aRoot)})
	view := ui.NewTester(func() { setTheme(); library(a, state, exposureDialog(a)) }, 860, 740)
	defer view.Close()
	before := treeDigests(t, l.Home, l.ConfigDir)
	expect := func(t *testing.T, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !view.HasExactText(part) {
				t.Errorf("缺少 %q：%v", part, view.Texts())
			}
		}
	}
	checkTarget := func(t *testing.T, path string) {
		t.Helper()
		c := a.Model().ExposurePreview
		if c == nil || c.ID == 0 || c.Impact.Scope.Workspace != p.CanonicalPath(aRoot) || len(c.Impact.Targets) != 1 ||
			c.Impact.Targets[0].Path != path || c.Impact.Targets[0].Claim.Host != p.Pi || c.Impact.Targets[0].Claim.Level != p.Direct {
			t.Fatalf("应只恢复 Atlas 的 %s；不能误选 %s：%+v", path, alpha, c)
		}
		expect(t, "项目技能　"+path, "默认用法：常驻自动", "实际配置：停用", "目标用法：常驻自动")
	}
	t.Run("sharedReadback", func(t *testing.T) {
		expect(t, "Pi · 默认：常驻自动 · 实际：停用")
		clickAll(t, view, "展开 beta", "更多 beta", "使用位置")
		expect(t, "默认用法：常驻自动", "实际配置：停用")
		clickAll(t, view, "关闭")
		state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(bRoot)})
		view.Frame()
		expect(t, "Pi · 登记：按需搜索 · 实际：未知（找不到索引）", "Pi · 登记：仅手动 · 实际：停用")
		clickAll(t, view, "展开 beta", "更多 beta", "使用位置", "重查")
		expect(t, "登记用法：按需搜索", "实际配置：未知（找不到索引）")
		clickAll(t, view, "关闭")
		if item, ok := view.AccessNamed("Boreal · Pi"); !ok || !item.Disabled || !strings.Contains(item.Description, "请选择明确档位") {
			t.Fatalf("配置未知时聚合开关不能决定方向：%+v", item)
		}
		clickAll(t, view, "beta 档位 按需搜索", "按需搜索")
		c := a.Model().ExposurePreview
		if c == nil || c.ID == 0 || c.Impact.Scope.Workspace != p.CanonicalPath(bRoot) || len(c.Impact.Targets) != 1 ||
			c.Impact.Targets[0].Path != other || c.Impact.Targets[0].Claim.Level != p.Indexed {
			t.Fatalf("明确选择只应核对 Boreal 原目标：%+v", c)
		}
		expect(t, "实际配置：未知（找不到索引）", "目标用法：按需搜索")
		clickAll(t, view, "取消")
		state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(aRoot)})
		view.Frame()
	})
	t.Run("explicitDirectIncludesUnregisteredDisabled", func(t *testing.T) {
		clickAll(t, view, "beta 档位 常驻自动", "常驻自动")
		checkTarget(t, beta)
		clickAll(t, view, "取消")
	})
	t.Run("mixedToggleKeepsDirectAlpha", func(t *testing.T) {
		clickAll(t, view, "Atlas · Pi")
		checkTarget(t, beta)
		clickAll(t, view, "取消")
	})
	assertSameDigests(t, "查看、重查、预览与取消", before, treeDigests(t, l.Home, l.ConfigDir))
	t.Run("confirmedArtifactDriftLeavesOtherTargetsAndIndexes", func(t *testing.T) {
		clickAll(t, view, "Atlas · Pi")
		checkTarget(t, beta)
		id := a.Model().ExposurePreview.ID
		ext := filepath.Join(l.Home, ".pi/agent/extensions/kitmesh-project-skills/index.ts")
		if err := os.Remove(ext); err != nil {
			t.Fatal(err)
		}
		drifted := treeDigests(t, l.Home, l.ConfigDir)
		clickAll(t, view, "确认更改")
		rep := a.Model().ExposureReport
		if rep == nil || rep.Err == nil || !strings.Contains(rep.Err.Error(), "上次确认已失效") ||
			len(rep.Outcomes) != 1 || rep.Outcomes[0].Dir != p.CanonicalPath(beta) || rep.Outcomes[0].AppliedProject {
			t.Fatalf("扩展变化应使原确认失效：%+v", rep)
		}
		if err := a.ConfirmExposurePlan(id); err != nil {
			t.Fatal(err)
		}
		assertSameDigests(t, "拒绝旧确认", drifted, treeDigests(t, l.Home, l.ConfigDir))
	})
}

func TestCheckPermissionShowsRegistryPath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 忽略目录写权限")
	}
	l := testkit.New(t)
	r := registry.New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
	root := filepath.Join(l.Home, "Atlas")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(path), 0700)
	_, err := r.Commit(registry.AddProject(p.RegisteredRoot{Path: p.CanonicalPath(root), AsFound: root}))
	if err == nil {
		t.Fatal("应拒写登记")
	}
	reason, raw := registry.ErrorDetails(err)
	msg := checkFailure(err)
	if !strings.Contains(reason, path) || !strings.Contains(msg, "请恢复配置目录写入权限") || !strings.Contains(msg, "原文："+raw) || !strings.Contains(raw, ".registry-") {
		t.Fatal(msg)
	}
}
