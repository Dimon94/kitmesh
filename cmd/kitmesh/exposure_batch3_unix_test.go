//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestBatch3S7WindowExitEntryPointsAndCancelZeroWrite(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	before := treeDigests(t, l.Home, l.ConfigDir)

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 1. 单宿主停用（宿主开关）-> 确认按钮可用 -> 取消零写。
	clickAll(t, v, "alpha · Codex")
	if c := a.Model().ExposurePreview; c == nil || c.Exit == nil || c.Exit.Action != app.ExitStopHost || c.ID == 0 {
		t.Fatalf("点击已启用宿主开关应进入有效单停预览：%+v", c)
	}
	if has("更改档位") {
		t.Fatalf("退出预览不应打开旧更改档位弹窗：%v", v.Texts())
	}
	if btn, ok := v.AccessNamed("确认停用"); !ok || btn.Disabled {
		t.Fatalf("有效单停预览应启用确认停用按钮：ok=%v btn=%+v", ok, btn)
	}
	if !has("将撤回") || has("将要撤") || has("单个停用与全部停用共用此确认") {
		t.Error(v.Texts())
	}
	clickAll(t, v, "取消")
	if a.Model().ExposurePreview != nil {
		t.Fatalf("取消退出预览后应清空预览槽：%+v", a.Model().ExposurePreview)
	}

	// 2. 单宿主停用（展开后的宿主档位下拉）。
	clickAll(t, v, "展开 alpha", "alpha · Codex 档位 按需搜索", "停用")
	if c := a.Model().ExposurePreview; c == nil || c.Exit == nil || c.Exit.Action != app.ExitStopHost {
		t.Fatalf("展开后单宿主选停用应进入单停预览：%+v", c)
	}
	clickAll(t, v, "取消")

	// 3. 全部停用（行档位下拉）。
	clickAll(t, v, "alpha 档位 按需搜索", "停用")
	if c := a.Model().ExposurePreview; c == nil || c.Exit == nil || c.Exit.Action != app.ExitStopAll {
		t.Fatalf("技能行选停用应进入全停预览：%+v", c)
	}
	if !has("将撤回") || has("将要撤") || has("单个停用与全部停用共用此确认") {
		t.Error(v.Texts())
	}
	clickAll(t, v, "取消")

	// 4. 全部停用（更多菜单）。
	clickAll(t, v, "更多 alpha", "全部停用")
	if c := a.Model().ExposurePreview; c == nil || c.Exit == nil || c.Exit.Action != app.ExitStopAll {
		t.Fatalf("菜单全部停用应进入全停预览：%+v", c)
	}
	clickAll(t, v, "取消")

	// 5. 解除管理（更多菜单）。
	clickAll(t, v, "更多 alpha", "移除")
	if c := a.Model().ExposurePreview; c == nil || c.Exit == nil || c.Exit.Action != app.ExitRelease {
		t.Fatalf("菜单解除管理应进入解除预览：%+v", c)
	}
	if !has("将撤回") || has("将要撤") || has("单个停用与全部停用共用此确认") {
		t.Error(v.Texts())
	}
	clickAll(t, v, "取消")

	assertSameDigests(t, "退出预览与取消零写入", before, treeDigests(t, l.Home, l.ConfigDir))

	// 6. 失联且仍有在用入口 -> 列表显示原文件失联，点击解除管理必须阻断且零写。
	if err := os.RemoveAll(filepath.Join(l.Home, "alpha")); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	v.Frame()
	if !has("原文件失联") {
		t.Fatalf("失联受管技能应在主列表显示原文件失联：%v", v.Texts())
	}
	afterLost := treeDigests(t, l.Home, l.ConfigDir)
	clickAll(t, v, "更多 alpha", "移除")
	if c := a.Model().ExposurePreview; c == nil || c.Exit == nil || c.Exit.Action != app.ExitRelease || c.ID != 0 {
		t.Fatalf("失联且有在用入口时解除预览应被阻断：%+v", c)
	}
	if btn, ok := v.AccessNamed("确认解除（不可用）"); !ok || !btn.Disabled {
		t.Fatalf("失联阻断时确认按钮必须禁用：ok=%v btn=%+v", ok, btn)
	}
	clickAll(t, v, "关闭")
	assertSameDigests(t, "失联阻断预览与关闭零写入", afterLost, treeDigests(t, l.Home, l.ConfigDir))
}

func TestBatch3S7EndToEndStopHostStopAllReleaseAndReTakeover(t *testing.T) {
	l := testkit.New(t)
	repo := filepath.Join(l.Home, "kit")
	alphaDir := filepath.Join(repo, "skills", "alpha")
	betaDir := filepath.Join(repo, "skills", "beta")
	testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), "---\nname: alpha\ndescription: 目标技能\n---\n# alpha\n")
	testkit.Write(t, filepath.Join(betaDir, "SKILL.md"), "---\nname: beta\ndescription: 邻近技能\n---\n# beta\n")
	testkit.Repository(t, repo, "https://github.com/demo/kit.git")
	sourceHostsWithGitCmd(t, l, "codex", "pi", "antigravity")

	rulePath := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	testkit.Write(t, rulePath, "# 个人规则\n保留正文。\n")

	// 通过独立 Claude 链接提供发现依据以完成初始接管，再放共享入口测试退出不改共享入口。
	alphaSeed := filepath.Join(l.Home, ".claude", "skills", "alpha-seed")
	betaSeed := filepath.Join(l.Home, ".claude", "skills", "beta-seed")
	if err := os.MkdirAll(filepath.Dir(alphaSeed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alphaDir, alphaSeed); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(betaDir, betaSeed); err != nil {
		t.Fatal(err)
	}

	a := app.Open(l)
	var alphaID, betaID p.SkillID
	for _, sk := range a.Model().Catalog.Skills {
		if sk.Dir != p.CanonicalPath(alphaDir) && sk.Dir != p.CanonicalPath(betaDir) {
			continue
		}
		if sk.Name == "alpha" {
			alphaID = sk.ID
		} else if sk.Name == "beta" {
			betaID = sk.ID
		}
		c := a.PreviewTakeover(sk.Name, sk.RowID)
		if c.Err != nil || len(c.Candidates) == 0 {
			t.Fatalf("接管预览 %s 失败：%+v", sk.Name, c)
		}
		c = a.SelectTakeover(c.Candidates[0].Original.Path, map[p.Host]p.ExposureLevel{
			p.Codex: p.Indexed, p.Pi: p.Indexed, p.Antigravity: p.Indexed,
		})
		if c.ID == 0 {
			t.Fatalf("选择接管目标 %s 失败：%+v", sk.Name, c)
		}
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Remove(betaSeed)
	sharedEntry := filepath.Join(l.Home, ".agents", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(sharedEntry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alphaDir, sharedEntry); err != nil {
		t.Fatal(err)
	}
	a.Rescan()

	mustBytes := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(path, err)
		}
		return b
	}
	origAlphaBytes := mustBytes(filepath.Join(alphaDir, "SKILL.md"))
	origBetaBytes := mustBytes(filepath.Join(betaDir, "SKILL.md"))
	geminiRuleBytes := mustBytes(rulePath)
	betaCodexBytes := mustBytes(filepath.Join(l.Home, ".codex/skills/beta/SKILL.md"))
	betaPiBytes := mustBytes(filepath.Join(l.Home, ".pi/agent/skills/beta/SKILL.md"))

	assertPreserved := func(stage string) {
		t.Helper()
		if !bytes.Equal(origAlphaBytes, mustBytes(filepath.Join(alphaDir, "SKILL.md"))) {
			t.Fatalf("%s 改动了 alpha 原件", stage)
		}
		if !bytes.Equal(origBetaBytes, mustBytes(filepath.Join(betaDir, "SKILL.md"))) {
			t.Fatalf("%s 改动了 beta 原件", stage)
		}
		if !bytes.Equal(geminiRuleBytes, mustBytes(rulePath)) {
			t.Fatalf("%s 改动了 beta 仍在用的 GEMINI.md 个人指引", stage)
		}
		if !bytes.Equal(betaCodexBytes, mustBytes(filepath.Join(l.Home, ".codex/skills/beta/SKILL.md"))) ||
			!bytes.Equal(betaPiBytes, mustBytes(filepath.Join(l.Home, ".pi/agent/skills/beta/SKILL.md"))) {
			t.Fatalf("%s 改动了未选技能 beta 的入口", stage)
		}
		target, err := os.Readlink(sharedEntry)
		if err != nil || target != alphaDir {
			t.Fatalf("%s 改动了共享入口：target=%q err=%v", stage, target, err)
		}
	}

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 720)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 展开仓库卡片以便逐技能操作。
	clickAll(t, v, "展开 kit")

	// 1. 单宿主停用 Codex（先取消零写，再确认落盘）。
	regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
	codexIdx := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
	beforeReg := mustBytes(regPath)
	beforeIdx := mustBytes(codexIdx)
	beforeAlphaCodex := mustBytes(filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md"))
	clickAll(t, v, "alpha · Codex")
	for _, want := range []string{"停用 alpha 在 Codex 上的入口", "单个停用", "独立旧入口仍可能被调用", "不标彻底停用", "将撤回", "确认停用"} {
		if !has(want) {
			t.Fatalf("单停披露缺少 %q：%v", want, v.Texts())
		}
	}
	clickAll(t, v, "取消")
	if !bytes.Equal(beforeReg, mustBytes(regPath)) || !bytes.Equal(beforeIdx, mustBytes(codexIdx)) || !bytes.Equal(beforeAlphaCodex, mustBytes(filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md"))) {
		t.Fatal("S7 单停取消后改写了登记、索引或入口")
	}
	assertPreserved("单停取消")

	clickAll(t, v, "alpha · Codex", "确认停用")
	if !has("已更新专属入口") || !has("共享入口仍可读") || has("已彻底停用") {
		t.Errorf("停用结果未说明共享入口仍可读：%v", v.Texts())
	}
	if _, err := os.Stat(filepath.Join(l.Home, ".codex/skills/alpha")); !os.IsNotExist(err) {
		t.Fatalf("单停 Codex 后受管入口仍在：%v", err)
	}
	if _, err := os.Stat(filepath.Join(l.Home, ".pi/agent/skills/alpha/SKILL.md")); err != nil {
		t.Fatalf("单停 Codex 误撤了 Pi 入口：%v", err)
	}
	recs, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == alphaID }) {
		t.Fatal("单停后 alpha 应仍由 KitMesh 管理")
	}
	claimLevel := func(recs p.Records, id p.SkillID, host p.Host) p.ExposureLevel {
		for _, c := range recs.Claims {
			if c.ID == id && c.Host == host {
				return c.Level
			}
		}
		return p.Unselected
	}
	if claimLevel(recs, alphaID, p.Codex) != p.Disabled || claimLevel(recs, alphaID, p.Pi) != p.Indexed || claimLevel(recs, alphaID, p.Antigravity) != p.Indexed {
		t.Fatalf("单停后登记状态不符：%+v", recs.Claims)
	}
	assertPreserved("单停 Codex")

	// 2. 全部停用（保留管理与列表条目）。
	clickAll(t, v, "更多 alpha", "全部停用", "确认停用")
	for _, entry := range []string{".codex/skills/alpha", ".pi/agent/skills/alpha", ".gemini/config/skills/alpha"} {
		if _, err := os.Stat(filepath.Join(l.Home, entry)); !os.IsNotExist(err) {
			t.Fatalf("全停后 %s 仍存在：%v", entry, err)
		}
	}
	recs, err = registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == alphaID }) {
		t.Fatal("全停后 alpha 必须保留管理关系")
	}
	for _, h := range []p.Host{p.Codex, p.Pi, p.Antigravity} {
		if claimLevel(recs, alphaID, h) != p.Disabled {
			t.Fatalf("全停后 %s 未置为停用：%+v", h, recs.Claims)
		}
	}
	if !has("alpha") {
		t.Fatalf("全停后 alpha 仍应在列表中保留：%v", v.Texts())
	}
	assertPreserved("全部停用")

	// 3. 解除管理（移出登记，保留原件、共享入口与 beta 指引），随后可重新接管。
	clickAll(t, v, "更多 alpha", "移除")
	for _, want := range []string{"解除 alpha 的管理", "原文件不变，不恢复旧链。", "以后可以重新交给 KitMesh 管理", "确认解除管理"} {
		if !has(want) {
			t.Fatalf("解除管理披露缺少 %q：%v", want, v.Texts())
		}
	}
	clickAll(t, v, "确认解除管理")
	recs, err = registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == alphaID }) ||
		slices.ContainsFunc(recs.Claims, func(c p.Claim) bool { return c.ID == alphaID }) {
		t.Fatalf("解除管理后 alpha 的登记未移除：managed=%+v claims=%+v", recs.Managed, recs.Claims)
	}
	if !slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == betaID }) {
		t.Fatal("解除 alpha 误移除了 beta 的管理记录")
	}
	assertPreserved("解除管理")

	assertNoDuplicateRoots := func(stage string, recs p.Records) {
		t.Helper()
		seen := map[p.CanonicalPath]int{}
		for _, o := range recs.Originals {
			seen[o.Path]++
		}
		for _, r := range recs.ProjectRoots {
			seen[r.Path]++
		}
		for path, count := range seen {
			if count > 1 {
				t.Fatalf("%s 出现重复根 %s（%d 次）：originals=%+v projectRoots=%+v", stage, path, count, recs.Originals, recs.ProjectRoots)
			}
		}
		if seen[p.CanonicalPath(alphaDir)] != 1 {
			t.Fatalf("%s alpha 原件根计数异常（%d）：originals=%+v", stage, seen[p.CanonicalPath(alphaDir)], recs.Originals)
		}
	}

	// 移除共享冲突占位后，完成界面闭环：重新接管 -> 再解除 -> 再接管，无重复根且原件不变。
	_ = os.Remove(sharedEntry)
	a.Rescan()
	v.Frame()
	for round := 1; round <= 2; round++ {
		clickAll(t, v, "交给 KitMesh 接管", "Codex", "确认接管并启用")
		recs, err = registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == alphaID }) ||
			claimLevel(recs, alphaID, p.Codex) != p.Indexed {
			t.Fatalf("第 %d 次重新接管未落盘：preview=%+v report=%+v managed=%+v claims=%+v", round, a.Model().ExposurePreview, a.Model().ExposureReport, recs.Managed, recs.Claims)
		}
		assertNoDuplicateRoots(fmt.Sprintf("第 %d 次重新接管", round), recs)
		if !bytes.Equal(origAlphaBytes, mustBytes(filepath.Join(alphaDir, "SKILL.md"))) ||
			!bytes.Equal(origBetaBytes, mustBytes(filepath.Join(betaDir, "SKILL.md"))) {
			t.Fatalf("第 %d 次重新接管改动了原件字节", round)
		}
		if round == 1 {
			clickAll(t, v, "更多 alpha", "移除", "确认解除管理")
			recs, err = registry.New(l).Load()
			if err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == alphaID }) ||
				slices.ContainsFunc(recs.Claims, func(c p.Claim) bool { return c.ID == alphaID }) {
				t.Fatalf("再次解除管理后 alpha 登记未移除：managed=%+v claims=%+v", recs.Managed, recs.Claims)
			}
			assertNoDuplicateRoots("再次解除管理", recs)
			if !bytes.Equal(origAlphaBytes, mustBytes(filepath.Join(alphaDir, "SKILL.md"))) ||
				!bytes.Equal(origBetaBytes, mustBytes(filepath.Join(betaDir, "SKILL.md"))) {
				t.Fatal("再次解除管理改动了原件字节")
			}
		}
	}
}

func TestBatch3S8EndToEndLostOriginalBlockedAndRecordOnly(t *testing.T) {
	l := testkit.New(t)
	repo := filepath.Join(l.Home, "kit")
	ghostDir := filepath.Join(repo, "skills", "ghost")
	keepDir := filepath.Join(repo, "skills", "keep")
	testkit.Write(t, filepath.Join(ghostDir, "SKILL.md"), "---\nname: ghost\ndescription: 失联项\n---\n# ghost\n")
	testkit.Write(t, filepath.Join(keepDir, "SKILL.md"), "---\nname: keep\ndescription: 保留项\n---\n# keep\n")
	testkit.SourceHosts(t, l, "codex", "pi")

	a := app.Open(l)
	a.PreviewSource(repo)
	var ids []p.SkillID
	var ghostID, keepID p.SkillID
	for _, c := range a.Model().Preview.Candidates {
		ids = append(ids, c.ID)
		if c.Name == "ghost" {
			ghostID = c.ID
		} else if c.Name == "keep" {
			keepID = c.ID
		}
	}
	a.SelectInstall(ids, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	if prev := a.Model().Preview; prev == nil || prev.Review == nil {
		t.Fatalf("安装预览失败：%+v", prev)
	}
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 720)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 先通过真实全停清空 ghost 的入口和索引，但保留 keep。
	clickAll(t, v, "更多 ghost", "全部停用", "确认停用")

	// 删除 ghost 原件使其失联。
	if err := os.RemoveAll(ghostDir); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	v.Frame()

	regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
	codexIndex := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
	assertBlocked := func(caseName, wantReason string) {
		t.Helper()
		beforeReg, _ := os.ReadFile(regPath)
		beforeIdx, _ := os.ReadFile(codexIndex)
		clickAll(t, v, "更多 ghost", "移除")
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "无法仅移除失联技能 ghost 的记录") || !strings.Contains(joined, wantReason) {
			t.Fatalf("%s 未显示预期阻断原因 %q：%v", caseName, wantReason, v.Texts())
		}
		if strings.Contains(joined, "确认后将失去原目录记录和自动维护") || strings.Contains(joined, "确认仅移除记录") {
			t.Fatalf("%s 阻断时不得披露只去登记损失：%v", caseName, v.Texts())
		}
		if btn, ok := v.AccessNamed("确认解除（不可用）"); !ok || !btn.Disabled {
			t.Fatalf("%s 确认按钮必须禁用：ok=%v btn=%+v", caseName, ok, btn)
		}
		clickAll(t, v, "关闭")
		if got, _ := os.ReadFile(regPath); !bytes.Equal(got, beforeReg) {
			t.Fatalf("%s 阻断后改动了登记", caseName)
		}
		if got, _ := os.ReadFile(codexIndex); !bytes.Equal(got, beforeIdx) {
			t.Fatalf("%s 阻断后改动了索引表", caseName)
		}
	}

	// 阻断 1：索引表仍含指向失联原件的行。
	origIdx, err := os.ReadFile(codexIndex)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, codexIndex, string(origIdx)+"ghost\t失联项\t"+filepath.Join(ghostDir, "SKILL.md")+"\n")
	a.Rescan()
	v.Frame()
	assertBlocked("索引残留", "索引第")
	testkit.Write(t, codexIndex, string(origIdx))

	// 阻断 2：宿主目录无读取权限（缺证）。
	piSkills := filepath.Join(l.Home, ".pi/agent/skills")
	if err := os.Chmod(piSkills, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(piSkills, 0o755) })
	a.Rescan()
	v.Frame()
	assertBlocked("缺证目录不可读", "阻断原因 1")
	if err := os.Chmod(piSkills, 0o755); err != nil {
		t.Fatal(err)
	}

	// 已完成交接允许仅移除记录。旧入口重现时须保留旧链并列出冲突路径。
	cleanReg, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	oldEntry := filepath.Join(l.Home, ".agents/skills/ghost")
	withHandoff := strings.Replace(string(cleanReg), `"directorySlug":"ghost"`, fmt.Sprintf(`"directorySlug":"ghost","externalHandoff":{"host":"codex","entryPath":%q,"distributor":"magpie","entryID":"ghost","stoppedAt":"2026-09-01T01:02:03Z"}`, oldEntry), 1)
	if withHandoff == string(cleanReg) {
		t.Fatal("未找到 ghost 的登记以注入交接事实")
	}
	testkit.Write(t, regPath, withHandoff)
	if err := os.MkdirAll(filepath.Dir(oldEntry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ghostDir, oldEntry); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	v.Frame()
	assertBlocked("旧入口重现", "Magpie 交接："+oldEntry+"：Magpie 交接冲突")
	if target, err := os.Readlink(oldEntry); err != nil || target != ghostDir {
		t.Fatalf("冲突旧链变化：%q %v", target, err)
	}
	if err := os.Remove(oldEntry); err != nil {
		t.Fatal(err)
	}

	// 合格态：清空全部阻断并重扫 -> 仅此时披露“只去登记”及损失 -> 取消零写 -> 确认只删 ghost 登记，保留 keep。
	a.Rescan()
	v.Frame()
	beforeApprove := treeDigests(t, l.Home, l.ConfigDir)
	clickAll(t, v, "更多 ghost", "移除")
	for _, want := range []string{"解除失联技能 ghost 的管理", "已确认清空 · 仅移除记录", "确认后将失去原目录记录和自动维护", "确认仅移除记录"} {
		if !has(want) {
			t.Fatalf("合格失联项缺少 %q：%v", want, v.Texts())
		}
	}
	clickAll(t, v, "取消")
	assertSameDigests(t, "S8 合格取消零写", beforeApprove, treeDigests(t, l.Home, l.ConfigDir))

	clickAll(t, v, "更多 ghost", "移除", "确认仅移除记录")
	recs, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == ghostID }) ||
		slices.ContainsFunc(recs.Claims, func(c p.Claim) bool { return c.ID == ghostID }) {
		t.Fatalf("确认仅移除记录后 ghost 登记仍在：%+v", recs)
	}
	if !slices.ContainsFunc(recs.Managed, func(m p.ManagedSkill) bool { return m.ID == keepID }) {
		t.Fatal("移除失联项 ghost 误删了 keep 登记")
	}
}

// 目录保持可写，让撤回在删除正文时才中断。
func lockExitBody(t *testing.T, entry string) func() {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("仅 macOS 使用 chflags uchg 模拟撤回中断")
	}
	path := filepath.Join(entry, "SKILL.md")
	if out, err := exec.Command("/usr/bin/chflags", "uchg", path).CombinedOutput(); err != nil {
		t.Fatalf("锁定 %s：%v %s", path, err, out)
	}
	locked := true
	unlock := func() {
		if !locked {
			return
		}
		if out, err := exec.Command("/usr/bin/chflags", "nouchg", path).CombinedOutput(); err != nil {
			t.Fatalf("解锁 %s：%v %s", path, err, out)
		}
		locked = false
	}
	t.Cleanup(unlock)
	return unlock
}

func TestBatch3S9EndToEndThreeStageInterruptRecheckAndRecover(t *testing.T) {
	for _, phase := range []app.ExitStage{app.ExitWithdraw, app.ExitCommit} {
		t.Run(string(phase), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "claude", "codex", "pi", "antigravity")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{
				p.Claude: p.Direct, p.Codex: p.Direct, p.Pi: p.Direct, p.Antigravity: p.Direct,
			})
			regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
			raw, err := os.ReadFile(regPath)
			if err != nil {
				t.Fatal(err)
			}
			shared := filepath.Join(l.Home, ".agents/skills/alpha")
			testkit.Write(t, regPath, strings.Replace(string(raw), `"directorySlug":"alpha"`, fmt.Sprintf(`"directorySlug":"alpha","externalHandoff":{"host":"codex","entryPath":%q,"distributor":"magpie","entryID":"alpha","stoppedAt":"2026-09-01T01:02:03Z"}`, shared), 1))
			if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(l.Home, "alpha"), shared); err != nil {
				t.Fatal(err)
			}
			// 提前删除 Claude 入口以覆盖“缺失”类别。
			if err := os.RemoveAll(filepath.Join(l.Home, ".claude/skills/alpha")); err != nil {
				t.Fatal(err)
			}
			a = app.Open(l)
			beforeReg, _ := os.ReadFile(regPath)

			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 760)
			defer v.Close()
			has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

			clickAll(t, v, "更多 alpha", "全部停用")
			oldID := a.Model().ExposurePreview.ID
			if oldID == 0 {
				t.Fatalf("全停预览应有效：%+v", a.Model().ExposurePreview)
			}

			piEntry := filepath.Join(l.Home, ".pi/agent/skills/alpha")
			regDir := filepath.Dir(regPath)
			var restore func()
			if phase == app.ExitWithdraw {
				restore = lockExitBody(t, piEntry)
			} else {
				if err := os.Chmod(regDir, 0o500); err != nil {
					t.Fatal(err)
				}
				restore = func() { _ = os.Chmod(regDir, 0o700) }
				t.Cleanup(restore)
			}

			clickAll(t, v, "确认停用")
			restore()

			wantStage := "撤回入口时中断"
			wantRisk := "旧登记尚未改写 · 后续更新或再次改档可能重建入口"
			if phase == app.ExitCommit {
				wantStage = "记录尚未保存"
				wantRisk = "保存中断 · 后续更新或再次改档可能重建入口"
			}
			for _, want := range []string{
				wantStage,
				wantRisk,
				"已撤回（",
				"保留（",
				"缺失（",
				"失败（",
				"重新检查不改技能、登记和索引，会更新用量统计，不会自动重复执行上次操作",
			} {
				if !has(want) {
					t.Fatalf("阶段 %s 缺少 %q：%v", phase, want, v.Texts())
				}
			}
			if has("旧移除授权仍可能生效") {
				t.Fatalf("只登记交接事实时不应提示移除授权：%v", v.Texts())
			}
			if phase == app.ExitWithdraw && !has("未执行（") {
				t.Fatalf("撤回阶段中断应展示未执行项：%v", v.Texts())
			}
			for _, replay := range []string{"重试", "继续执行", "重新执行"} {
				if _, ok := v.AccessNamed(replay); ok {
					t.Fatalf("中断界面不得提供重放按钮 %q", replay)
				}
			}

			// 点击重新检查：只读核对，不改登记，旧凭据不可重放。
			if err := v.Focus("重新检查"); err != nil {
				t.Fatalf("重查按钮无法聚焦：%v", err)
			}
			v.Key(0, ui.KeyEnter)
			v.Frame()
			if !has("重新检查完成 · 请按当前实际状态重新选择") || !has("上次确认已作废 · 不自动重跑") {
				t.Fatalf("重查后未提示作废与重选：%v", v.Texts())
			}
			if got, _ := os.ReadFile(regPath); !bytes.Equal(got, beforeReg) {
				t.Fatal("只读重查改动了登记")
			}
			if err := a.ConfirmExposurePlan(oldID); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(regPath); !bytes.Equal(got, beforeReg) {
				t.Fatal("旧确认凭据被重放")
			}

			// 用户重新选择恢复：关闭结果卡 -> 重新触发全部停用 -> 确认完成。
			if err := v.Focus("关闭"); err != nil {
				t.Fatalf("关闭按钮无法聚焦：%v", err)
			}
			v.Key(0, ui.KeyEnter)
			v.Frame()
			if err := v.Focus("更多 alpha"); err != nil {
				t.Fatalf("更多 alpha 无法聚焦：%v", err)
			}
			v.Key(0, ui.KeyEnter)
			v.Frame()
			clickAll(t, v, "全部停用", "确认停用")
			if rep := a.Model().ExposureReport; rep == nil || rep.Exit == nil || rep.Exit.Stage != app.ExitComplete {
				t.Fatalf("用户重新选择后未恢复完成：%+v", rep)
			}
		})
	}

	t.Run("readback", func(t *testing.T) {
		l := testkit.New(t)
		repo := filepath.Join(l.Home, "tracked")
		testkit.Write(t, filepath.Join(repo, "SKILL.md"), "---\nname: alpha\ndescription: 读回中断\n---\n# alpha\n")
		testkit.Repository(t, repo, "https://github.com/demo/readback.git")
		gitBin, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		sourceHostsWithGitCmd(t, l, "codex", "pi")
		link := filepath.Join(l.Home, ".claude/skills/alpha")
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(repo, link); err != nil {
			t.Fatal(err)
		}

		a := app.Open(l)
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 760)
		defer v.Close()
		has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

		// 接管到 Codex 和 Pi。
		clickAll(t, v, "交给 KitMesh 接管", "Codex", "Pi", "确认接管并启用")
		clickAll(t, v, "更多 readback", "全部停用")
		c := a.Model().ExposurePreview
		if c == nil || c.ID == 0 {
			t.Fatalf("全停预览失败：%+v", c)
		}
		idx := slices.IndexFunc(c.Impact.Targets, func(t p.InstallTarget) bool { return t.Claim.Host == p.Pi })
		if idx < 0 {
			t.Fatalf("全停预览缺少 Pi 目标：%+v", c.Impact.Targets)
		}
		piPath := c.Impact.Targets[idx].Path
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		bin := filepath.Join(l.Home, "bin", "git")
		_ = os.Remove(bin)
		marker := filepath.Join(l.Home, "late-readback")
		script := fmt.Sprintf(`#!/bin/sh
if /usr/bin/grep -q '"exposureLevel":"disabled"' %q && [ ! -f %q ]; then
 /bin/mkdir -p %q
 echo 'post-commit occupant' > %q
 /usr/bin/touch %q
fi
exec %q "$@"
`, regPath, marker, piPath, filepath.Join(piPath, "SKILL.md"), marker, gitBin)
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}

		clickAll(t, v, "确认停用")
		if rep := a.Model().ExposureReport; rep == nil || rep.Exit == nil || rep.Exit.Stage != app.ExitReadback {
			t.Fatalf("应停在 ExitReadback 阶段：%+v", rep)
		}
		for _, want := range []string{"读回核实未完成", "已撤回（", "失败（", "重新检查不改技能、登记和索引，会更新用量统计，不会自动重复执行上次操作"} {
			if !has(want) {
				t.Fatalf("读回中断缺少 %q：%v", want, v.Texts())
			}
		}
		afterReg, _ := os.ReadFile(regPath)
		if err := v.Focus("重新检查"); err != nil {
			t.Fatalf("读回中断重查按钮无法聚焦：%v", err)
		}
		v.Key(0, ui.KeyEnter)
		v.Frame()
		if !has("重新检查完成 · 请按当前实际状态重新选择") || !has(piPath) {
			t.Fatalf("读回中断重查未展示实际残留位置：%v", v.Texts())
		}
		if got, _ := os.ReadFile(regPath); !bytes.Equal(got, afterReg) {
			t.Fatal("读回中断后重查改动了登记")
		}
	})
}

func TestBatch3S7ExitDisclosureRenderAndStale(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	before := treeDigests(t, l.Home, l.ConfigDir)
	orig := p.CanonicalPath(filepath.Join(l.Home, "alpha"))
	skillID := a.Model().Records.Managed[0].ID

	t.Run("单宿主停用含共享读者与预览状态文案区分", func(t *testing.T) {
		c := &app.ExposureConfirm{
			ID:                11,
			Origin:            "alpha@codex",
			SkillName:         "alpha",
			HasSharedReadable: true,
			SharedReaders: []app.SharedReaderImpact{{
				AsFound: filepath.Join(l.Home, ".agents/skills/alpha"),
				Dir:     orig,
				Hosts:   []p.Host{p.Codex, p.Pi},
			}},
			Exit: &app.ExitDisclosure{
				Action:   app.ExitStopHost,
				ID:       skillID,
				Original: orig,
				Hosts:    []p.Host{p.Codex},
				Items: []app.ExitItem{
					{Status: app.ExitNotRun, Kind: app.ExitEntry, Host: p.Codex, Path: filepath.Join(l.Home, ".codex/skills/alpha")},
					{Status: app.ExitPreserved, Kind: app.ExitEntry, Host: p.Codex, Path: filepath.Join(l.Home, ".agents/skills/alpha"), Reason: "独立共享入口保留"},
					{Status: app.ExitMissing, Kind: app.ExitIndex, Host: p.Codex, Path: filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")},
				},
			},
		}
		v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, c) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"停用 alpha 在 Codex 上的入口",
			"单个停用",
			"仍由 KitMesh 管理，保留列表条目和原文件。",
			"先撤回受管入口和本技能的索引行，再保存停用。",
			"独立旧入口仍可能被调用",
			"不改共享入口，不标彻底停用。",
			"将撤回",
			"保留",
			"已缺失",
			"确认停用",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("单停披露缺少 %q：%v", want, v.Texts())
			}
		}
		if strings.Contains(joined, "未执行") {
			t.Fatalf("预览中的 ExitNotRun 必须显示“将撤回”而非“未执行”：%v", v.Texts())
		}
		clickAll(t, v, "取消")
		assertSameDigests(t, "取消单停零写入", before, treeDigests(t, l.Home, l.ConfigDir))
	})

	t.Run("全停与解除管理共用披露及过期重查", func(t *testing.T) {
		release := &app.ExposureConfirm{
			ID:        12,
			Origin:    "alpha:release",
			SkillName: "alpha",
			Exit: &app.ExitDisclosure{
				Action:   app.ExitRelease,
				ID:       skillID,
				Original: orig,
				Hosts:    []p.Host{p.Codex, p.Pi},
				Items: []app.ExitItem{
					{Status: app.ExitNotRun, Kind: app.ExitEntry, Host: p.Codex, Path: filepath.Join(l.Home, ".codex/skills/alpha")},
					{Status: app.ExitNotRun, Kind: app.ExitRegistry, Path: filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json")},
				},
			},
		}
		v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, release) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"解除 alpha 的管理",
			"解除管理",
			"移除该技能的管理记录、各 AI 的档位和旧链接移除授权。",
			"原文件不变，不恢复旧链。",
			"以后可以重新交给 KitMesh 管理",
			"确认解除管理",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("解除管理披露缺少 %q：%v", want, v.Texts())
			}
		}

		stale := *release
		stale.Stale = true
		stale.StaleReason = "读取方或目录内容已变化"
		v2 := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, &stale) }, 860, 640)
		defer v2.Close()
		if _, ok := v2.AccessNamed("确认解除管理"); ok {
			t.Fatalf("过期预览不应允许确认：%v", v2.Texts())
		}
		if !v2.HasText("请点「重新检查」") || !v2.HasText(stale.StaleReason) {
			t.Fatalf("过期预览缺少作废提示：%v", v2.Texts())
		}
	})
}

func TestBatch3S8LostOriginalBlockedVsApproved(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	before := treeDigests(t, l.Home, l.ConfigDir)
	orig := p.CanonicalPath(filepath.Join(l.Home, "removed", "ghost-skill"))
	skillID := p.SkillID{Source: "https://github.com/demo/kit.git", RelativeDir: "skills/ghost-skill"}

	t.Run("缺证或残留阻断时禁止确认且不披露只去登记损失", func(t *testing.T) {
		blocked := &app.ExposureConfirm{
			ID:        0,
			Origin:    "ghost:release",
			SkillName: "ghost-skill",
			Err:       errors.New("存在残留或目录无法读取，不能仅移除记录。"),
			Exit: &app.ExitDisclosure{
				Action:     app.ExitRelease,
				ID:         skillID,
				Original:   orig,
				RecordOnly: false,
				Items: []app.ExitItem{
					{Status: app.ExitMissing, Kind: app.ExitOriginal, Path: string(orig)},
					{Status: app.ExitFailed, Kind: app.ExitEntry, Host: p.Codex, Path: filepath.Join(l.Home, ".codex/skills/ghost-skill"), Reason: "Codex 仍设为「按需搜索」，尚未全部停用。"},
					{Status: app.ExitFailed, Kind: app.ExitIndex, Host: p.Codex, Path: filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv"), Reason: "索引仍有条目。"},
					{Status: app.ExitFailed, Kind: app.ExitHandoff, Reason: "存在 1 条未结束的旧链移除授权，且 Pi 目录当前无法读取。"},
				},
			},
		}
		v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, blocked) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"无法仅移除失联技能 ghost-skill 的记录",
			"仍有残留或无法核实 · 已保留",
			"阻断原因 1",
			"阻断原因 2",
			"阻断原因 3",
			"已保留原管理记录和完整索引表，未删除任何文件。",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("S8 阻断态缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"确认后将失去原目录记录和自动维护", "确认仅移除记录"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("S8 阻断态不得披露 %q：%v", forbid, v.Texts())
			}
		}
		if btn, ok := v.AccessNamed("确认解除（不可用）"); !ok || !btn.Disabled {
			t.Fatalf("S8 阻断态确认按钮必须禁用：ok=%v btn=%+v", ok, btn)
		}
	})

	t.Run("后端判定合格时才披露只去登记及损失", func(t *testing.T) {
		approved := &app.ExposureConfirm{
			ID:        21,
			Origin:    "ghost:release",
			SkillName: "ghost-skill",
			Exit: &app.ExitDisclosure{
				Action:     app.ExitRelease,
				ID:         skillID,
				Original:   orig,
				RecordOnly: true,
				Items: []app.ExitItem{
					{Status: app.ExitMissing, Kind: app.ExitOriginal, Path: string(orig)},
					{Status: app.ExitNotRun, Kind: app.ExitRegistry, Path: filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json")},
				},
			},
		}
		v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, approved) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"解除失联技能 ghost-skill 的管理",
			"已确认清空 · 仅移除记录",
			"确认后将失去原目录记录和自动维护",
			string(orig),
			"确认仅移除记录",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("S8 合格态缺少 %q：%v", want, v.Texts())
			}
		}
		if btn, ok := v.AccessNamed("确认仅移除记录"); !ok || btn.Disabled {
			t.Fatalf("S8 合格态应启用确认仅移除记录按钮：ok=%v btn=%+v", ok, btn)
		}
		clickAll(t, v, "取消")
		assertSameDigests(t, "S8 取消零写入", before, treeDigests(t, l.Home, l.ConfigDir))
	})
}

func TestBatch3S9ExitReportFiveCategoriesRisksAndReadOnlyRecheck(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi", "claude", "antigravity")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	before := treeDigests(t, l.Home, l.ConfigDir)
	orig := p.CanonicalPath(filepath.Join(l.Home, "alpha"))
	skillID := a.Model().Records.Managed[0].ID

	stages := []struct {
		stage app.ExitStage
		want  string
	}{
		{app.ExitWithdraw, "撤回入口时中断"},
		{app.ExitCommit, "记录尚未保存"},
		{app.ExitReadback, "读回核实未完成"},
	}
	for _, tc := range stages {
		t.Run(string(tc.stage), func(t *testing.T) {
			rep := &app.ExposureOutcomeReport{
				Origin: "alpha:stop-all",
				Err:    errors.New("操作中断"),
				Exit: &app.ExitReport{
					Disclosure: app.ExitDisclosure{
						Action:   app.ExitStopAll,
						ID:       skillID,
						Original: orig,
						Hosts:    []p.Host{p.Codex, p.Pi, p.Claude, p.Antigravity},
					},
					Stage:                          tc.stage,
					MayRecreate:                    true,
					RemovalAuthorizationMayPersist: true,
					Items: []app.ExitItem{
						{Status: app.ExitRemoved, Kind: app.ExitEntry, Host: p.Codex, Dir: orig, Path: filepath.Join(l.Home, ".codex/skills/alpha"), Reason: "已撤回受管入口"},
						{Status: app.ExitPreserved, Kind: app.ExitEntry, Host: p.Codex, Dir: orig, Path: filepath.Join(l.Home, ".agents/skills/alpha"), Reason: "共享链接保持原样"},
						{Status: app.ExitMissing, Kind: app.ExitEntry, Host: p.Claude, Dir: orig, Path: filepath.Join(l.Home, ".claude/skills/alpha"), Reason: "执行前已不存在"},
						{Status: app.ExitFailed, Kind: app.ExitEntry, Host: p.Pi, Dir: orig, Path: filepath.Join(l.Home, ".pi/agent/skills/alpha"), Reason: "目录无写入权限"},
						{Status: app.ExitNotRun, Kind: app.ExitEntry, Host: p.Antigravity, Dir: orig, Path: filepath.Join(l.Home, ".gemini/config/skills/alpha"), Reason: "前一项失败后已停止"},
					},
				},
			}
			v := ui.NewTester(func() { setTheme(); renderExitReport(a, rep, func() {}) }, 860, 760)
			defer v.Close()
			joined := strings.Join(v.Texts(), " ")
			for _, want := range []string{
				tc.want,
				"失败 1 · 未执行 1 · 已撤回 1 · 保留 1 · 缺失 1",
				"请注意两项风险：后续更新或再次改档可能重建入口，旧移除授权仍可能生效",
				"已撤回（1）",
				"保留（1）",
				"缺失（1）",
				"失败（1）",
				"未执行（1）",
				"重新检查不改技能、登记和索引，会更新用量统计，不会自动重复执行上次操作",
			} {
				if !strings.Contains(joined, want) {
					t.Fatalf("阶段 %s 缺少 %q：%v", tc.stage, want, v.Texts())
				}
			}
			if strings.Contains(joined, "将撤回") {
				t.Fatalf("结果中的 ExitNotRun 必须显示“未执行”而非“将撤回”：%v", v.Texts())
			}
			for _, replay := range []string{"重试", "继续执行", "重新执行", "再次执行"} {
				if _, ok := v.AccessNamed(replay); ok {
					t.Fatalf("中断结果不得提供重放按钮 %q", replay)
				}
			}
			if err := v.Focus("重新检查"); err != nil {
				t.Fatalf("重新检查无法聚焦：%v", err)
			}
			v.Key(0, ui.KeyEnter)
			v.Frame()
			historyPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
			after := treeDigests(t, l.Home, l.ConfigDir)
			if _, ok := after[historyPath]; !ok {
				t.Fatalf("重新检查应更新用法历史 %s", historyPath)
			}
			delete(after, historyPath)
			beforeWithoutHistory := maps.Clone(before)
			delete(beforeWithoutHistory, historyPath)
			assertSameDigests(t, "重新检查不改技能、登记、索引、规则与原件", beforeWithoutHistory, after)

			snaps, err := loadreport.NewHistory(l).Load()
			if err != nil {
				t.Fatalf("读取用法历史失败：%v", err)
			}
			gotHosts := map[p.Host]p.ExposureLevel{}
			for _, snap := range snaps {
				for _, sk := range snap.Skills {
					if sk.Name == "alpha" {
						gotHosts[snap.Host] = sk.Level
					}
				}
			}
			if gotHosts[p.Codex] != p.Indexed || gotHosts[p.Pi] != p.Indexed {
				t.Fatalf("用法历史与磁盘实际用法不符：got=%v snaps=%+v", gotHosts, snaps)
			}
			historyAfterFirst, err := os.ReadFile(historyPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := v.Focus("重新检查"); err != nil {
				t.Fatalf("第二次重新检查无法聚焦：%v", err)
			}
			v.Key(0, ui.KeyEnter)
			v.Frame()
			historyAfterSecond, err := os.ReadFile(historyPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(historyAfterFirst, historyAfterSecond) {
				t.Fatalf("再次重新检查不应新增用法历史记录：first=%s second=%s", historyAfterFirst, historyAfterSecond)
			}
		})
	}

	t.Run("实物无法核实时重新检查不写入新用法历史", func(t *testing.T) {
		l2 := testkit.New(t)
		testkit.SourceHosts(t, l2, "codex")
		a2 := installAlpha(t, l2, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		historyPath := filepath.Join(l2.ConfigDir, "com.dimon.kitmesh", "load-history.json")
		_ = os.Remove(historyPath)
		codexSkillsDir := filepath.Join(l2.Home, ".codex", "skills")
		if err := os.Chmod(codexSkillsDir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(codexSkillsDir, 0o755) })
		before2 := treeDigests(t, l2.ConfigDir)
		a2.RecheckExposure()
		if _, err := os.Stat(historyPath); !os.IsNotExist(err) {
			t.Fatalf("实物无法核实时重新检查不应写入新用法历史：%v", err)
		}
		assertSameDigests(t, "实物无法核实时配置目录零写入", before2, treeDigests(t, l2.ConfigDir))
	})

	t.Run("重查后标明上次确认已作废且需重新选择", func(t *testing.T) {
		rep := &app.ExposureOutcomeReport{
			Origin:         "alpha:stop-all",
			Rechecked:      true,
			RecheckSummary: []string{"Codex 入口已不存在，Pi 入口仍在磁盘。"},
			Exit: &app.ExitReport{
				Disclosure: app.ExitDisclosure{Action: app.ExitStopAll, ID: skillID, Original: orig, Hosts: []p.Host{p.Codex, p.Pi}},
				Stage:      app.ExitCommit,
				Items:      []app.ExitItem{{Status: app.ExitFailed, Kind: app.ExitRegistry, Reason: "记录未保存"}},
			},
		}
		v := ui.NewTester(func() { setTheme(); renderExitReport(a, rep, func() {}) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{"重新检查完成 · 请按当前实际状态重新选择", "上次确认已作废 · 不自动重跑", "Codex 入口已不存在，Pi 入口仍在磁盘。"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("重查态缺少 %q：%v", want, v.Texts())
			}
		}
	})
}

func TestBatch3S9MultiReaderPerHostInspectNoGuessing(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi", "claude")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	projRoot := p.CanonicalPath(filepath.Join(l.Home, "Atlas"))
	projSkill := p.CanonicalPath(filepath.Join(string(projRoot), ".claude/skills/alpha"))
	testkit.Write(t, filepath.Join(string(projSkill), "SKILL.md"), "---\nname: alpha\ndescription: 项目版\n---\n")
	if err := a.AddProject(string(projRoot)); err != nil {
		t.Fatal(err)
	}
	orig := p.CanonicalPath(filepath.Join(l.Home, "alpha"))
	skillID := a.Model().Records.Managed[0].ID

	rep := &app.ExposureOutcomeReport{
		Origin: "alpha:stop-all",
		Exit: &app.ExitReport{
			Disclosure: app.ExitDisclosure{
				Action:   app.ExitStopAll,
				ID:       skillID,
				Original: orig,
				Hosts:    []p.Host{p.Codex, p.Pi},
			},
			Stage: app.ExitCommit,
			Items: []app.ExitItem{
				{Status: app.ExitPreserved, Kind: app.ExitEntry, Host: p.Codex, Dir: orig, Path: filepath.Join(l.Home, ".agents/skills/alpha"), Reason: "共享入口由 Codex 读取"},
				{Status: app.ExitPreserved, Kind: app.ExitEntry, Host: p.Pi, Dir: orig, Path: filepath.Join(l.Home, ".agents/skills/alpha"), Reason: "共享入口由 Pi 读取"},
				{Status: app.ExitPreserved, Kind: app.ExitEntry, Host: p.Claude, Workspace: projRoot, Dir: projSkill, Path: string(projSkill), Reason: "项目入口由 Claude Code 读取"},
				{Status: app.ExitFailed, Kind: app.ExitRegistry, Path: filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json"), Reason: "登记未保存"},
			},
		},
	}

	v := ui.NewTester(func() { setTheme(); renderExitReport(a, rep, func() {}) }, 860, 760)
	defer v.Close()

	inspectCount := 0
	for _, b := range v.AccessAll() {
		if strings.HasPrefix(b.Name, "使用位置　") {
			inspectCount++
		}
	}
	if inspectCount != 3 {
		t.Fatalf("应仅对有宿主的 3 项渲染使用位置按钮（无宿主登记项不猜测宿主），实际=%d", inspectCount)
	}

	cases := []struct {
		label string
		scope p.SurfaceScope
	}{
		{"使用位置　alpha · Codex · 入口", p.SurfaceScope{Host: p.Codex}},
		{"使用位置　alpha · Pi · 入口", p.SurfaceScope{Host: p.Pi}},
		{"使用位置　alpha · Claude Code · 入口 · 项目 Atlas", p.SurfaceScope{Host: p.Claude, Workspace: projRoot}},
	}
	for _, tc := range cases {
		clickAll(t, v, tc.label)
		insp := a.Model().Inspection
		if insp == nil || insp.Report.Scope != tc.scope {
			t.Fatalf("点击 %q 期望范围 %+v，实际 %+v", tc.label, tc.scope, insp)
		}
		a.CloseInspection()
	}
}

func removeEntryDigest(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var marker map[string]any
	if err := json.Unmarshal(data, &marker); err != nil {
		t.Fatal(err)
	}
	delete(marker, "generatedBodySHA256")
	data, err = json.Marshal(marker)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, path, string(data))
}

func TestExitEntryRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, file, reason, disabled, confirm, success string
		open                                           []string
	}{
		{"缺摘要解除管理", ".kitmesh-managed.json", "入口标记缺少正文摘要，整处保留。", "确认解除（不可用）", "确认解除管理", "已解除 alpha 的管理", []string{"更多 alpha", "移除"}},
		{"常驻入口含同内容策略停用", "agents/openai.yaml", "常驻入口不应包含此文件，无法确认来源，整处保留。请移走此文件，重新检查或重新预览后再确认。", "确认停用（不可用）", "确认停用", "已停用。", []string{"alpha · Codex"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			entry := filepath.Join(l.Home, ".codex/skills/alpha")
			path := filepath.Join(entry, tc.file)
			move := path
			reason := tc.reason
			if tc.file == ".kitmesh-managed.json" {
				removeEntryDigest(t, path)
				move = entry
				reason += "请把整个入口文件夹 " + entry + " 移到所有 AI 的技能目录之外，保留其中的文件。移走后重新检查或重新预览，再确认。"
			} else {
				testkit.Write(t, path, "policy:\n  allow_implicit_invocation: false\n")
			}
			before := treeDigests(t, l.Home, l.ConfigDir)
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			clickAll(t, v, tc.open...)
			if btn, ok := v.AccessNamed(tc.disabled); !ok || !btn.Disabled {
				t.Fatalf("拒绝时必须禁用确认：%v", v.Texts())
			}
			card := strings.Join(v.Texts(), "\n")
			for _, want := range []string{path, reason, "下一步", "处理上述原因后，点「重新检查」。"} {
				if !strings.Contains(card, want) {
					t.Errorf("卡片缺少 %q：%s", want, card)
				}
			}
			if strings.Contains(card, "恢复目录读取权限") {
				t.Error("误报目录权限问题")
			}
			assertSameDigests(t, "拒绝时原样保留", before, treeDigests(t, l.Home, l.ConfigDir))
			moved := filepath.Join(l.Home, "移出")
			if err := os.Rename(move, moved); err != nil {
				t.Fatal(err)
			}
			saved := treeDigests(t, moved)
			clickAll(t, v, "重新检查")
			if btn, ok := v.AccessNamed(tc.confirm); !ok || btn.Disabled {
				t.Fatalf("移走后应能确认：%v", v.Texts())
			}
			clickAll(t, v, tc.confirm)
			if !v.HasText(tc.success) {
				t.Fatalf("未显示成功：%v", v.Texts())
			}
			if _, err := os.Lstat(entry); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("入口未撤回：%v", err)
			}
			assertSameDigests(t, "移走的文件应原样保留", saved, treeDigests(t, moved))
		})
	}
}

func TestExitEntryPermissionDenied(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	path := filepath.Join(l.Home, ".codex/skills/alpha/.kitmesh-managed.json")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	_, err := os.ReadFile(path)
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("未触发读取权限错误：%v", err)
	}
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	clickAll(t, v, "alpha · Codex")
	for _, want := range []string{path, err.Error(), "无法读取此位置。请恢复访问权限后重新选择。", "确认停用（不可用）"} {
		if !v.HasText(want) {
			t.Fatalf("权限卡片缺少 %q：%v", want, v.Texts())
		}
	}
}

func TestExitEntryBatchRepreview(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	levels := map[p.Host]p.ExposureLevel{p.Codex: p.Direct}
	installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", levels)
	a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", levels)
	entry := filepath.Join(l.Home, ".codex/skills/alpha")
	marker := filepath.Join(entry, ".kitmesh-managed.json")
	removeEntryDigest(t, marker)

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	clickAll(t, v, "批量调整", "Codex", "Codex 默认目标")
	v.Key(0, ui.KeyEnd)
	v.Key(0, ui.KeyEnter)
	v.Frame()
	clickAll(t, v, "预览本次批量调整")
	for _, want := range []string{"已跳过 alpha", marker, "入口标记缺少正文摘要，整处保留。", "请把整个入口文件夹 " + entry + " 移到所有 AI 的技能目录之外，保留其中的文件。移走后重新检查或重新预览，再确认。", "确认停用（1 个技能，1 处改动）"} {
		if !v.HasText(want) {
			t.Fatalf("批量预览缺少 %q：%v", want, v.Texts())
		}
	}

	moved := filepath.Join(l.Home, "移出")
	if err := os.Rename(entry, moved); err != nil {
		t.Fatal(err)
	}
	saved := treeDigests(t, moved)
	clickAll(t, v, "取消", "预览本次批量调整", "确认停用（2 个技能，2 处改动）")
	if !v.HasText("批量调整已完成：2 个技能，2 处改动 全部生效。") {
		t.Fatalf("重新预览后未全部停用：%v", v.Texts())
	}
	records, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(records.Claims) != 2 || records.Claims[0].Level != p.Disabled || records.Claims[1].Level != p.Disabled {
		t.Fatalf("两个技能都应登记为停用：%+v", records.Claims)
	}
	assertSameDigests(t, "批量停用后保留移走的文件", saved, treeDigests(t, moved))
}

func TestExitEntryReadOnlyRecovery(t *testing.T) {
	for _, tc := range []struct {
		name             string
		open             []string
		confirm, success string
	}{
		{"停用", []string{"alpha · Codex"}, "确认停用", "已停用。"},
		{"解除管理", []string{"更多 alpha", "移除"}, "确认解除管理", "已解除 alpha 的管理"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			dir := filepath.Join(l.Home, ".codex/skills/alpha")
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
			before := treeDigests(t, l.Home, l.ConfigDir)
			clickAll(t, v, tc.open...)
			clickAll(t, v, tc.confirm)
			for _, want := range []string{dir, "请检查文件类型与权限，恢复后重新确认。", "permission denied"} {
				if !v.HasText(want) {
					t.Errorf("缺少 %q", want)
				}
			}
			assertSameDigests(t, "权限失败不写入", before, treeDigests(t, l.Home, l.ConfigDir))
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			r, _ := v.Find("重新检查")
			if r.Y+r.H > 640 {
				v.Scroll(ui.Point{X: 420, Y: 180}, 0, 220)
				v.Frame()
			}
			clickAll(t, v, "重新检查")
			if _, ok := v.AccessNamed(tc.confirm); ok || !v.HasText("请按当前实际状态重新选择") {
				t.Fatalf("重查应等待重新选择：%v", v.Texts())
			}
			v.Scroll(ui.Point{X: 420, Y: 180}, 0, 1500)
			v.Frame()
			clickAll(t, v, tc.open...)
			t.Log("重选后", v.Texts())
			if b, ok := v.AccessNamed(tc.confirm); !ok || b.Disabled {
				t.Fatalf("重选后确认不可用：%v", v.Texts())
			}
			clickAll(t, v, tc.confirm)
			if !v.HasText(tc.success) || v.HasText("permission denied") || v.HasText("上次操作结果") || v.HasText("撤回入口时中断") {
				t.Fatalf("未完成：%v", v.Texts())
			}
		})
	}
}

func TestExitEntryReadOnlyBatch(t *testing.T) {
	for _, tc := range []struct {
		host                p.Host
		label, root, locked string
	}{
		{p.Codex, "Codex", ".codex/skills", "beta"},
		{p.Antigravity, "Antigravity", ".gemini/config/skills", "alpha"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, string(tc.host))
			levels := map[p.Host]p.ExposureLevel{tc.host: p.Indexed}
			installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", levels)
			a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", levels)
			root := filepath.Join(l.Home, tc.root)
			dir := filepath.Join(root, tc.locked)
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
			before := treeDigests(t, l.Home, l.ConfigDir)
			readIndex := func() string {
				data, err := os.ReadFile(filepath.Join(root, "kitmesh-skill-index/catalog.tsv"))
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			index := readIndex()

			claims := func() map[string]p.ExposureLevel {
				records, err := registry.New(l).Load()
				if err != nil {
					t.Fatal(err)
				}
				got := map[string]p.ExposureLevel{}
				for _, c := range records.Claims {
					if c.Host == tc.host {
						got[filepath.Base(string(c.ID.Source))] = c.Level
					}
				}
				return got
			}
			initial := claims()
			files := treeDigests(t, dir)
			clickAll(t, v, "批量调整", tc.label, tc.label+" 默认目标")
			v.Key(0, ui.KeyEnd)
			v.Key(0, ui.KeyEnter)
			v.Frame()
			clickAll(t, v, "预览本次批量调整")
			if tc.host == p.Antigravity && !v.HasText("将移除 Antigravity 的按需搜索 · 个人指引") {
				t.Fatalf("预览未覆盖最后两个指引使用者：%v", v.Texts())
			}
			clickAll(t, v, "确认停用（2 个技能，2 处改动）")
			result := strings.Join(v.Texts(), "\n")
			t.Log("批量结果", result)
			for _, want := range []string{"未完成\n" + tc.locked + " · " + tc.label + "\n复制详情", "无法处理此位置。请检查文件类型与权限，恢复后重新确认。", "access " + dir + ": permission denied"} {
				if !strings.Contains(result, want) {
					t.Fatalf("只读入口结果缺少 %q：%s", want, result)
				}
			}
			assertSameDigests(t, "只读入口原样保留", files, treeDigests(t, dir))
			if tc.host == p.Antigravity {
				assertSameDigests(t, "共用指引和两项技能均原样保留", before, treeDigests(t, l.Home, l.ConfigDir))
				_, beta, ok := strings.Cut(result, "未完成\nbeta · Antigravity\n复制详情")
				if !ok || !v.HasText("成功 0 处 · 失败 2 处") {
					t.Fatalf("两项均应显示未完成：%s", result)
				}
				beta, _, _ = strings.Cut(beta, "\nalpha　alpha 技能")
				if !strings.Contains(beta, "待撤内容与确认时不同：同批其他技能未停用，或磁盘内容已变化。请重新预览后确认。") {
					t.Fatalf("beta 未完整显示批量阻断原因：%s", beta)
				}
				return
			}
			if !v.HasText("成功 1 处，失败 1 处") || !v.HasText("alpha · Codex 已停用。") {
				t.Fatalf("批量结果未显示 alpha 停用成功：%s", result)
			}
			assertStopped := func(name string) {
				if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) || strings.Contains(readIndex(), filepath.Join(root, name, "SKILL.md")) || claims()[name] != p.Disabled {
					t.Fatalf("%s 未完整停用：%v %v", name, err, claims())
				}
			}
			assertStopped("alpha")
			if initial["beta"] != p.Indexed || claims()["beta"] != initial["beta"] {
				t.Fatal("beta 登记变化")
			}
			betaRow := ""
			for _, line := range strings.SplitAfter(index, "\n") {
				if strings.HasPrefix(line, "beta\t") {
					betaRow = line
				}
			}
			if betaRow == "" || !strings.Contains(readIndex(), betaRow) {
				t.Fatal("beta 索引行变化")
			}
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			clickAll(t, v, "关闭", "beta · Codex", "确认停用")
			if !v.HasText("beta · Codex 已停用。") || !v.HasText("alpha · Codex 已停用。") || v.HasText("permission denied") {
				t.Fatalf("单独补完 beta 后结果不符：%v", v.Texts())
			}
			assertStopped("alpha")
			assertStopped("beta")
		})
	}
}

func TestExitStaleNextStep(t *testing.T) {
	a := app.Open(testkit.New(t))
	const normal = "请点「重新检查」，核对要移除的入口后再确认。"
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitRelease} {
		for _, tc := range []struct {
			name   string
			reason string
			want   string
		}{
			{"过期", "", normal},
			{"通用说明", "无法确认要移除哪些入口。请点「重新检查」后再确认。", normal},
			{"需移走文件", "请移走此文件。", "先处理上述原因，再点「重新检查」，核对要移除的入口后再确认。"},
		} {
			t.Run(string(action)+tc.name, func(t *testing.T) {
				c := &app.ExposureConfirm{Stale: true, SkillName: "alpha", Exit: &app.ExitDisclosure{Action: action, Hosts: []p.Host{p.Pi}}}
				if tc.reason != "" {
					c.Err = errors.New(tc.reason)
				}
				if tc.name == "需移走文件" {
					c.Exit.Items = []app.ExitItem{{Kind: app.ExitEntry, Status: app.ExitFailed, Host: p.Pi, Path: "/entry", Reason: tc.reason}}
					c.Err = nil
				}
				v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, c) }, 860, 640)
				defer v.Close()
				if b, ok := v.AccessNamed("重新检查"); !ok || b.Disabled || !v.HasText(tc.want) || tc.name == "需移走文件" && !v.HasText(tc.reason) {
					t.Fatal(v.Texts())
				}
			})
		}
	}
}

func TestReleaseMissingOnlyForRegisteredHosts(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	path := filepath.Join(l.Home, ".codex/skills/alpha")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	c := a.PreviewExit("alpha", a.Model().Records.Managed[0].ID, app.ExitRelease, "")
	v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, c) }, 860, 640)
	defer v.Close()
	if c.Err != nil || strings.Count(strings.Join(v.Texts(), " "), "已缺失") != 1 || !v.HasText(path) || v.HasText(filepath.Join(l.Home, ".pi/agent/skills/alpha")) {
		t.Fatal(c.Err, v.Texts())
	}
}
