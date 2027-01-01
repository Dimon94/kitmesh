//go:build !windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type indexUIFixture struct {
	loc                     p.Locations
	helper, calls, failure  string
	claude, codex, registry string
}

func newIndexUIFixture(t *testing.T) indexUIFixture {
	t.Helper()
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	toolDir := t.TempDir()
	real := testkit.SkillSearch(t, toolDir)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := indexUIFixture{
		loc:      l,
		helper:   filepath.Join(filepath.Dir(exe), "kitmesh-skill-search"),
		calls:    filepath.Join(toolDir, "calls"),
		failure:  filepath.Join(toolDir, "failure"),
		claude:   filepath.Join(l.Home, ".claude/skills/kitmesh-skill-index"),
		codex:    filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index"),
		registry: filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"),
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$PWD\" >> '%s'\nif [ -f '%s' ]; then /bin/cat '%s' >&2; exit 23; fi\nexec '%s' \"$@\"\n",
		f.calls, f.failure, f.failure, real)
	file, err := os.OpenFile(f.helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(f.helper) })
	_, err = file.WriteString(script)
	closeErr := file.Close()
	if err = errors.Join(err, closeErr); err != nil {
		t.Fatal(err)
	}
	testkit.WarmSkillSearch(t, f.helper)
	// 预热也会记入调用。清掉后，用例仍从零次查询开始计数。
	if err = os.Remove(f.calls); err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, "claude", "codex", "antigravity")
	return f
}

func (f indexUIFixture) assertCalls(t *testing.T, want ...string) {
	t.Helper()
	data, err := os.ReadFile(f.calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var expected string
	if len(want) > 0 {
		expected = strings.Join(want, "\n") + "\n"
	}
	if string(data) != expected {
		t.Fatalf("查询实际调用 %q，预期 %q", data, expected)
	}
}

func (f indexUIFixture) install(t *testing.T, slugs []string, hosts ...p.Host) {
	t.Helper()
	levels := map[p.Host]p.ExposureLevel{}
	for _, host := range hosts {
		levels[host] = p.Indexed
	}
	var items []p.Registration
	for _, slug := range slugs {
		dir := filepath.Join(f.loc.Home, "originals", slug)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+strings.ReplaceAll(slug, "\t", "-")+"\ndescription: 共同关键词\n---\n原件正文。\n")
		o, err := discovery.OriginalAt(p.CanonicalPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, p.Registration{Original: o, Install: &p.FirstInstall{
			Root: o.Path, ID: p.SkillID{Source: p.SourceKey(o.Path)}, Slug: slug, Targets: levels,
		}})
	}
	r := registry.New(f.loc)
	records, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := projection.New(f.loc, f.helper)
	plan, err := proj.PreviewInstallation(items, app.Open(f.loc).Model().Catalog, records)
	if err != nil || len(plan.Skipped) != 0 || len(plan.Targets) != len(items)*len(hosts) {
		t.Fatalf("安装预览：%+v %v", plan, err)
	}
	records, err = r.Commit(registry.RegisterOriginals(items))
	if err != nil {
		t.Fatal(err)
	}
	for _, readback := range proj.Install(plan, records) {
		if readback.Entry != p.Verified || (!strings.ContainsRune(readback.Target.Path, '\t') && readback.Index != p.Verified) {
			t.Fatalf("安装失败：%+v", readback)
		}
	}
}

func openSkillIndexDialog(t *testing.T, a *app.App, l p.Locations) (*ui.Tester, func()) {
	t.Helper()
	previous := mygo.App.Menu()
	t.Cleanup(func() { mygo.App.SetMenu(previous) })
	view := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	t.Cleanup(view.Close)
	var open func()
	for _, group := range mygo.App.Menu().Items() {
		if group.Label == "技能" {
			for _, item := range group.Submenu {
				if item.Label == "技能索引…" && !item.Disabled {
					open = func() { item.Click(item, nil); view.Frame() }
				}
			}
		}
	}
	if open == nil {
		t.Fatal("技能菜单缺少技能索引…")
	}
	open()
	return view, open
}

func TestIndexActionsUIThresholdAndZeroRowReopen(t *testing.T) {
	f := newIndexUIFixture(t)
	var slugs []string
	for i := range 50 {
		slugs = append(slugs, fmt.Sprintf("entry-%02d", i))
	}
	f.install(t, slugs, p.Claude, p.Codex)

	a := app.Open(f.loc)
	view, open := openSkillIndexDialog(t, a, f.loc)
	text := strings.Join(view.Texts(), "\n")
	// 打开「技能索引」绝不自动触发查询
	f.assertCalls(t)
	if !strings.Contains(text, "收录 50 条") {
		t.Fatalf("应展示 50 条：%s", text)
	}
	if strings.Contains(text, "已超过 50 条，建议使用 CLI Top-5。") {
		t.Fatalf("50 条不应提示建议 CLI Top-5：%s", text)
	}
	if _, ok := view.AccessNamed("一键全修"); ok {
		t.Fatal("绝不应提供一键全修")
	}

	// 新增第 51 条后重新打开，触发建议提示
	f.install(t, []string{"entry-50"}, p.Claude)
	a.Rescan()
	if err := view.Click("完成"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	open()
	f.assertCalls(t)
	text = strings.Join(view.Texts(), "\n")
	if !strings.Contains(text, "收录 51 条") || !strings.Contains(text, "已超过 50 条，建议使用 CLI Top-5。") {
		t.Fatalf("51 条应提示建议 CLI Top-5：%s", text)
	}

	// 0 条宿主（Antigravity）切 CLI Top-5：保留偏好且不触发查询，重开后提示「0 条也保留偏好」
	if err := view.Click("Antigravity 使用 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	previewText := strings.Join(view.Texts(), "\n")
	if !strings.Contains(previewText, "仅影响 Antigravity") {
		t.Fatalf("应披露仅影响当前宿主：%s", previewText)
	}
	if err := view.Click("确认切至 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	f.assertCalls(t)
	afterZero := strings.Join(view.Texts(), "\n")
	if !strings.Contains(afterZero, "0 条也保留偏好") {
		t.Fatalf("0 条切 CLI Top-5 后应提示保留偏好：%s", afterZero)
	}

	// 重开窗口与弹窗，仍保留 Antigravity 的 CLI Top-5 偏好且零查询
	a2 := app.Open(f.loc)
	view2, _ := openSkillIndexDialog(t, a2, f.loc)
	f.assertCalls(t)
	reopenText := strings.Join(view2.Texts(), "\n")
	if !strings.Contains(reopenText, "已选 CLI Top-5（0 条也保留偏好）") {
		t.Fatalf("重开后应保留 0 条 CLI Top-5 偏好提示：%s", reopenText)
	}
}

func TestIndexActionsUIS16MigrationCancelExternalAndUnknown(t *testing.T) {
	f := newIndexUIFixture(t)
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex")
	regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
	v2Content := `{"schemaVersion":2,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`
	testkit.Write(t, regPath, v2Content)

	a := app.Open(l)
	view, _ := openSkillIndexDialog(t, a, l)

	// 1. S16 升级披露 + 取消零写
	if err := view.Click("Claude Code 使用 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	previewText := strings.Join(view.Texts(), "\n")
	for _, want := range []string{"仅影响 Claude Code", "升级记录格式", "旧记录原备份只留一份"} {
		if !strings.Contains(previewText, want) {
			t.Fatalf("S16 预览缺少 %q：%s", want, previewText)
		}
	}
	if err := view.Click("取消"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if got, err := os.ReadFile(regPath); err != nil || string(got) != v2Content {
		t.Fatalf("取消后不应改写登记：%v %q", err, got)
	}
	if backups, _ := filepath.Glob(filepath.Join(filepath.Dir(regPath), "registry.v*.pre-migration-*.json")); len(backups) != 0 {
		t.Fatalf("取消后不应生成备份：%v", backups)
	}

	// 2. 确认前外部修改登记
	if err := view.Click("Claude Code 使用 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	testkit.Write(t, regPath, v2Content+"\n")
	if err := view.Click("确认切至 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	extText := strings.Join(view.Texts(), "\n")
	if !strings.Contains(extText, "已在外部更改") || strings.Contains(extText, "已查到预期技能") {
		t.Fatalf("外部修改应如实展示且不报成功：%s", extText)
	}

	// 3. 登记状态未知（损坏链接导致 CurrentUnverified）
	f.install(t, []string{"alpha"}, p.Claude)
	a3 := app.Open(f.loc)
	view3, _ := openSkillIndexDialog(t, a3, f.loc)
	if err := view3.Click("Claude Code 使用 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view3.Frame()
	if err := os.Remove(f.registry); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.loc.ConfigDir, "missing-reg"), f.registry); err != nil {
		t.Fatal(err)
	}
	if err := view3.Click("确认切至 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view3.Frame()
	unknownText := strings.Join(view3.Texts(), "\n")
	for _, want := range []string{"登记状态未知", "请勿按已保存或确定未保存处理", f.registry} {
		if !strings.Contains(unknownText, want) {
			t.Fatalf("登记状态未知缺少 %q：%s", want, unknownText)
		}
	}
	f.assertCalls(t)
}

func TestIndexActionsUIQueryPassFailLoadingAndManualRecheck(t *testing.T) {
	f := newIndexUIFixture(t)
	f.install(t, []string{"alpha"}, p.Claude)
	const stderr = "查询进程返回错误\n第二行详情\n"
	testkit.Write(t, f.failure, stderr)

	posted := make(chan func(), 8)
	a := app.OpenWithPost(f.loc, func(fn func()) { posted <- fn })
	defer a.TerminateInFlight()
	drain := func() {
		t.Helper()
		select {
		case fn := <-posted:
			fn()
		case <-time.After(10 * time.Second):
			t.Fatal("等待异步状态发布超时")
		}
	}
	drain() // 初始检查完成

	previous := mygo.App.Menu()
	t.Cleanup(func() { mygo.App.SetMenu(previous) })
	view := ui.NewTester(func() { mainWindow(a, f.loc, newWindowState(a)) }, 860, 640)
	defer view.Close()
	a.InspectSurface(p.SurfaceScope{})
	drain()
	view.Frame()
	f.assertCalls(t)

	// 1. 切 CLI Top-5：验证加载中状态 + 写入成功但查询未通过（保留偏好不静默切回）
	if err := view.Click("Claude Code 使用 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("确认切至 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	savingText := strings.Join(view.Texts(), "\n")
	if !strings.Contains(savingText, "正在保存偏好并写入索引…") {
		t.Fatalf("保存阶段应展示加载文案：%s", savingText)
	}
	if node, ok := view.AccessNamed("Codex 使用 CLI Top-5"); !ok || !node.Disabled {
		t.Fatalf("执行中应禁用其他操作按钮：%+v", node)
	}
	drain() // 进入 verifying
	view.Frame()
	verifyingText := strings.Join(view.Texts(), "\n")
	if !strings.Contains(verifyingText, "正在运行实际查询核实…") {
		t.Fatalf("核实阶段应展示加载文案：%s", verifyingText)
	}
	drain() // 完成
	view.Frame()
	failText := strings.Join(view.Texts(), "\n")
	for _, want := range []string{"已写入、查询未通过", "未自动切回", f.claude, "查询进程返回错误", "下一步："} {
		if !strings.Contains(failText, want) {
			t.Fatalf("查询未通过缺少 %q：%s", want, failText)
		}
	}
	if strings.Contains(failText, "已查到预期技能，正文可用") {
		t.Fatalf("查询失败时不得声称查询通过：%s", failText)
	}
	if got := app.Open(f.loc).Model().Records.IndexModes[p.Claude]; got != string(p.CLIIndex) {
		t.Fatalf("查询未通过应保留 CLI Top-5 偏好，实际=%q", got)
	}
	f.assertCalls(t, f.claude)

	// 2. 移除故障后显式点「重新检查查询」，不自动查询，点击后验证文案「已查到预期技能，正文可用」
	if err := os.Remove(f.failure); err != nil {
		t.Fatal(err)
	}
	a.InspectSurface(p.SurfaceScope{})
	drain()
	view.Frame()
	f.assertCalls(t, f.claude) // 刷新不自动触发查询

	if err := view.Click("Claude Code 重新检查查询"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	recheckBusy := strings.Join(view.Texts(), "\n")
	if !strings.Contains(recheckBusy, "正在检查索引并运行实际查询…") {
		t.Fatalf("手动重新检查应显示检查中状态：%s", recheckBusy)
	}
	drain()
	view.Frame()
	passText := strings.Join(view.Texts(), "\n")
	if !strings.Contains(passText, "已查到预期技能，正文可用") {
		t.Fatalf("查询通过应严格展示「已查到预期技能，正文可用」：%s", passText)
	}
	f.assertCalls(t, f.claude, f.claude)
}

func TestIndexActionsUISkippedRepairAndProtection(t *testing.T) {
	f := newIndexUIFixture(t)
	f.install(t, []string{"alpha", "bad\tpath"}, p.Claude)

	a := app.Open(f.loc)
	view, open := openSkillIndexDialog(t, a, f.loc)

	// 1. 切换 CLI Top-5：无效路径单列 + 其余有效条目仍可用并查通 + 提供重新生成与切回静态
	if err := view.Click("Claude Code 使用 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	invalid := filepath.Join(filepath.Dir(f.claude), "bad\tpath", "SKILL.md")
	if !strings.Contains(strings.Join(view.Texts(), "\n"), invalid) {
		t.Fatalf("预览应披露无效路径 %s", invalid)
	}
	if err := view.Click("确认切至 CLI Top-5"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	skippedText := strings.Join(view.Texts(), "\n")
	for _, want := range []string{"已查到预期技能，正文可用", "有 1 条无效路径未写入索引（其余 1 条正常可用）", invalid, "制表符", "保留内容：已有记录和其余有效索引保持可用"} {
		if !strings.Contains(skippedText, want) {
			t.Fatalf("无效路径结果缺少 %q：%s", want, skippedText)
		}
	}
	if _, ok := view.AccessNamed("Claude Code 重新生成"); !ok {
		t.Fatal("存在跳过项时应提供重新生成按钮")
	}
	if _, ok := view.AccessNamed("Claude Code 切回静态"); !ok {
		t.Fatal("应提供切回静态按钮")
	}

	// 2. 删除 search 链接 -> 单宿主「修复索引」-> 确认后真实查询通过
	link := filepath.Join(f.claude, "search")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("完成"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	open()
	f.assertCalls(t, f.claude) // 打开不触发查询
	if _, ok := view.AccessNamed("一键全修"); ok {
		t.Fatal("故障态绝不提供一键全修")
	}
	if err := view.Click("Claude Code 修复索引"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("确认修复索引"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	repairedText := strings.Join(view.Texts(), "\n")
	if !strings.Contains(repairedText, "已查到预期技能，正文可用") {
		t.Fatalf("修复后应通过真实查询：%s", repairedText)
	}
	f.assertCalls(t, f.claude, f.claude)

	// 3. 外部占位文件保护：不覆盖、提示保留原索引表和外部文件、保留 CLI Top-5 偏好不静默切回
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, link, "外部占位文件")
	if err := view.Click("完成"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	open()
	if !view.HasText("移走占位") {
		t.Errorf("普通文件占用需先移走：%v", view.Texts())
	}
	if err := view.Click("Claude Code 重查并重建"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("确认修复索引"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	protText := strings.Join(view.Texts(), "\n")
	for _, want := range []string{"已保留原索引表和外部文件，不会直接覆盖", link, "保留你的「CLI Top-5」选择", "已选 CLI Top-5（未自动切回）"} {
		if !strings.Contains(protText, want) {
			t.Fatalf("外部占位保护缺少 %q：%s", want, protText)
		}
	}
	if got, err := os.ReadFile(link); err != nil || string(got) != "外部占位文件" {
		t.Fatalf("外部占位文件被改写：%v %q", err, got)
	}
	if _, ok := view.AccessNamed("Claude Code 重新检查并修复"); !ok {
		t.Fatal("修复失败后应提供「重新检查并修复」")
	}
	if _, ok := view.AccessNamed("一键全修"); ok {
		t.Fatal("修复失败态绝不提供一键全修")
	}

	// 4. 无法识别的索引表内容保护：同样保留原表、展示原文且不静默切回
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.helper, link); err != nil {
		t.Fatal(err)
	}
	table := filepath.Join(f.claude, "index.json")
	rawTable, err := os.ReadFile(table)
	if err != nil {
		t.Fatal(err)
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(rawTable, &rows); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(filepath.Dir(f.claude), "foreign", "SKILL.md")
	rows = append(rows, json.RawMessage(fmt.Sprintf(`{"name":"外来","description":"原文","skill_md_path":%q}`, foreign)))
	updatedTable, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, table, string(updatedTable))
	if err := view.Click("Claude Code 重新检查并修复"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("确认修复索引"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	unknownTableText := strings.Join(view.Texts(), "\n")
	for _, want := range []string{"已保留原索引表和外部文件，不会直接覆盖", table, foreign, "已选 CLI Top-5（未自动切回）"} {
		if !strings.Contains(unknownTableText, want) {
			t.Fatalf("不明索引表保护缺少 %q：%s", want, unknownTableText)
		}
	}
	if got, err := os.ReadFile(table); err != nil || string(got) != string(updatedTable) {
		t.Fatalf("不明索引表被改写：%v", err)
	}
}

func TestFailureCardDedupExternalModifiedPath(t *testing.T) {
	regPath := "/tmp/kitmesh-test/com.dimon.kitmesh/registry.json"
	reason := fmt.Sprintf("登记 %s 已在外部更改。请重新读取后再选择。", regPath)
	card := failureCardData{
		statusLabel: "登记状态未知",
		subject:     "release-notes · Antigravity",
		reason:      reason,
		paths:       []string{regPath},
		copyKey:     "copy-ext-dedup",
	}
	view := ui.NewTester(func() {
		setTheme()
		renderFailureCard(card)
	}, 640, 260)
	defer view.Close()

	joined := strings.Join(view.Texts(), "\n")
	if got := strings.Count(joined, regPath); got != 1 {
		t.Fatalf("失败卡片中完整路径应只出现 1 次（仅在路径行），实际=%d：%s", got, joined)
	}
	if !strings.Contains(joined, "登记已在外部更改。请重新读取后再选择。") {
		t.Fatalf("原因句去重后应保持可读：%s", joined)
	}
	if err := view.Click("复制详情"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	clip := view.Clipboard()
	if got := strings.Count(clip, regPath); got != 1 {
		t.Fatalf("复制详情中完整路径应只出现 1 次，实际=%d：%s", got, clip)
	}
	if !strings.Contains(clip, "路径："+regPath) {
		t.Fatalf("复制详情应保留路径行：%s", clip)
	}
}

func TestFailureCardDedupPreservesPrefixOfOtherPaths(t *testing.T) {
	path := "/tmp/项目"
	for _, reason := range []string{
		"请先移走 /tmp/项目-旧 中的文件。",
		"请先移走「/tmp/项目 旧」中的文件。",
	} {
		card := failureCardData{
			statusLabel: "写入失败",
			subject:     "alpha · Codex",
			reason:      reason,
			paths:       []string{path},
			copyKey:     "copy-prefix-safe",
		}
		view := ui.NewTester(func() {
			setTheme()
			renderFailureCard(card)
		}, 640, 260)
		joined := strings.Join(view.Texts(), "\n")
		if !strings.Contains(joined, reason) {
			view.Close()
			t.Fatalf("原因中其他路径前缀被误删：%s", joined)
		}
		if err := view.Click("复制详情"); err != nil {
			view.Close()
			t.Fatal(err)
		}
		view.Frame()
		clip := view.Clipboard()
		view.Close()
		if !strings.Contains(clip, reason) {
			t.Fatalf("复制详情中其他路径前缀被误删：%s", clip)
		}
	}
}

func TestIndexActionsUIZeroRowsSwitchBackToStatic(t *testing.T) {
	f := newIndexUIFixture(t)
	a := app.Open(f.loc)
	view, _ := openSkillIndexDialog(t, a, f.loc)

	clickAll(t, view, "Codex 使用 CLI Top-5", "确认切至 CLI Top-5")
	view.Frame()
	clickAll(t, view, "Codex 切回静态", "确认切回静态")
	view.Frame()

	joined := strings.Join(view.Texts(), "\n")
	if strings.Contains(joined, "已完成并生成 未知") {
		t.Fatalf("0 条切回静态不得误报已生成未知：%s", joined)
	}
	if !strings.Contains(joined, "尚未生成索引") {
		t.Fatalf("0 条切回静态应明确尚未生成索引：%s", joined)
	}
}

func TestIndexActionsUISkippedWithQueryFailure(t *testing.T) {
	h := p.IndexHealth{
		Host:     p.Codex,
		Selected: p.CLIIndex,
		Actual:   p.CLIIndex,
		State:    p.IndexHealthy,
		Rows:     p.Count{Known: true, Value: 1},
		Command:  p.Verified,
	}
	res := &app.IndexActionResult{
		Host:           p.Codex,
		Operation:      p.SelectIndexMode,
		WriteSucceeded: true,
		Skipped: []p.Skip{
			{Host: p.Codex, Issue: p.Issue{Path: "/tmp/bad\tname", Reason: "路径包含制表符，无法写入索引。"}},
		},
		QueryResult: p.IndexQueryResult{
			Outcome:  p.IndexQueryExit,
			ExitCode: 23,
			Issue:    p.Issue{Path: "/tmp/.codex/skills/kitmesh-skill-index/search", Reason: "查询命令执行失败。"},
			Next:     "请修复该宿主的索引后重新核对。",
		},
	}
	view := ui.NewTester(func() {
		setTheme()
		ui.Column().Children(func() {
			indexHostCard(nil, h, nil, res, false)
		})
	}, 640, 460)
	defer view.Close()

	joined := strings.Join(view.Texts(), "\n")
	if strings.Contains(joined, "正常可用") {
		t.Fatalf("查询未通过时不得宣称其余条目正常可用：%s", joined)
	}
	if strings.Contains(joined, "「重新生成」") {
		t.Fatalf("查询未通过时按钮为修复索引，不得指引点击重新生成：%s", joined)
	}
	for _, want := range []string{"已写入、查询未通过", "其余 1 条已写入，但查询未通过", "「修复索引」"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("缺少预期文案 %q：%s", want, joined)
		}
	}
}

func TestIndexActionsUIPreClickProtectedVsRepairable(t *testing.T) {
	f := newIndexUIFixture(t)
	testkit.SourceHosts(t, f.loc, "codex", "claude", "pi")
	f.install(t, []string{"alpha"}, p.Codex, p.Pi, p.Claude)

	// 将 Pi 和 Claude 切到 CLI Top-5
	r := registry.New(f.loc)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	for _, host := range []p.Host{p.Pi, p.Claude} {
		rec, err := r.Commit(registry.SetIndexMode(host, p.CLIIndex))
		if err != nil {
			t.Fatal(err)
		}
		if h := projection.New(f.loc, f.helper).SyncIndex(host, rec); h.State != p.IndexHealthy {
			t.Fatalf("初始化 %s CLI 索引失败：%+v", host, h)
		}
	}

	// 1. Codex 静态表注入来源不明行（点击前即应保护）
	codexTable := filepath.Join(f.loc.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")
	codexRaw, err := os.ReadFile(codexTable)
	if err != nil {
		t.Fatal(err)
	}
	foreignCodex := "/tmp/foreign/codex-rogue/SKILL.md"
	if err := os.WriteFile(codexTable, append(codexRaw, []byte("rogue\tunknown\t"+foreignCodex+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Pi CLI 表注入来源不明行（点击前即应保护）
	piTable := filepath.Join(f.loc.Home, ".pi", "agent", "skills", "kitmesh-skill-index", "index.json")
	piRaw, err := os.ReadFile(piTable)
	if err != nil {
		t.Fatal(err)
	}
	foreignPi := "/tmp/foreign/pi-rogue/SKILL.md"
	piUpdated := strings.TrimSuffix(strings.TrimSpace(string(piRaw)), "]") + fmt.Sprintf(`,{"name":"rogue","description":"unknown","skill_md_path":%q}]`, foreignPi)
	if err := os.WriteFile(piTable, []byte(piUpdated), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. 对照：Claude 仅缺 search 链接（点击前应标「可修复」并提供「修复索引」）
	claudeSearch := filepath.Join(f.loc.Home, ".claude", "skills", "kitmesh-skill-index", "search")
	if err := os.Remove(claudeSearch); err != nil {
		t.Fatal(err)
	}

	a := app.Open(f.loc)
	view, _ := openSkillIndexDialog(t, a, f.loc)
	f.assertCalls(t)

	joined := strings.Join(view.Texts(), "\n")
	// 静态表与 CLI 表保护项：点击前即展示保护文案、收录未知、表路径、来源不明行路径、重查并重建
	for _, want := range []string{
		"包含未知内容 · 已保留原文件",
		"收录 未知",
		"已保留原索引表和外部文件，不会直接覆盖",
		"位置：" + codexTable,
		"异常来源行：" + foreignCodex,
		"位置：" + piTable,
		"异常来源行：" + foreignPi,
		"Codex 重查并重建",
		"Pi 重查并重建",
		"下一步：手动核对或移走异常内容后点「重查并重建」；其他目录保持不变。",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("点击前受保护索引缺少 %q：\n%s", want, joined)
		}
	}
	for _, forbid := range []string{"Codex 修复索引", "Pi 修复索引", "索引异常 · 可修复"} {
		if strings.Contains(joined, forbid) {
			t.Fatalf("受保护索引不得标可修复或提供修复索引按钮（发现 %q）：\n%s", forbid, joined)
		}
	}
	// 可修复对照项（Claude 缺 search 链接）：仍标「CLI 不可用 · 可修复」与「Claude Code 修复索引」
	for _, want := range []string{"CLI 不可用 · 可修复", "Claude Code 修复索引"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("可修复对照项缺少 %q：\n%s", want, joined)
		}
	}
}
