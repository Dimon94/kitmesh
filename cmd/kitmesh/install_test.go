package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestInstallNativeChoices(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	blocked := filepath.Join(l.Home, ".pi", "agent")
	testkit.Write(t, blocked, "已有文件")
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 整理素材\n---\n# 原件")
	a := app.Open(l)
	a.PreviewSource(dir)
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12)).Children(func() {
			ui.Show(func() bool { return a.Model().Preview != nil }, func() { sourceView(a) })
		})
	}, 800, 750)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	click("选择 alpha　" + dir)
	if !view.HasText("Pi 当前无法安装") || !view.HasText(blocked) ||
		!view.HasText("此位置需要实际目录。请移走占位或恢复目录后重新检测。") {
		t.Fatal("可用 Codex 旁缺少 Pi 的阻断位置和恢复动作", view.Texts())
	}
	if err := view.Click("Pi"); err == nil {
		t.Fatal("不可用的 Pi 可以选择")
	}
	click("仅入库")
	if !view.HasText("确认仅入库") {
		t.Fatal(view.Texts())
	}
	click("Codex")
	entry := filepath.Join(l.Home, ".codex/skills/alpha")
	if !view.HasText("安装位置　" + entry) {
		t.Fatal(view.Texts())
	}
	click("确认安装")
	if !view.HasText("磁盘安装完成") || !view.HasText("新会话调用尚未验证") {
		t.Fatal(view.Texts())
	}
	if _, err := os.Stat(filepath.Join(entry, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(blocked); err != nil || string(data) != "已有文件" {
		t.Fatal("不可用宿主的占位被改动", err)
	}
	click("返回列表")
	if a.Model().Preview != nil || a.Model().Library.Count != 1 {
		t.Fatal(a.Model().Library)
	}
}

func TestInstallResultInspect(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "antigravity")
	dir := filepath.Join(l.Home, "release-notes")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: release-notes\ndescription: 发布说明\n---\n# 原件")

	a := app.Open(l)
	a.Search("release")
	a.PreviewSource(dir)
	targets := map[p.Host]p.ExposureLevel{
		p.Codex:       p.Indexed,
		p.Antigravity: p.Indexed,
	}
	ids := []p.SkillID{a.Model().Preview.Candidates[0].ID}
	a.SelectInstall(ids, targets)
	if a.Model().Preview.Review == nil {
		t.Fatal(a.Model().Preview.Err)
	}
	// 制造 Antigravity 按需索引占位，使同一批安装出现 Codex 成功、Antigravity 部分失败。
	var indexBlocker string
	for _, target := range a.Model().Preview.Review.Impact.Targets {
		if target.Claim.Host == p.Antigravity {
			indexBlocker = target.IndexPath
		}
	}
	testkit.Write(t, indexBlocker, "个人文件")
	a.SelectInstall(ids, targets)
	if a.Model().Preview.Review == nil {
		t.Fatal(a.Model().Preview.Err)
	}
	a.ConfirmInstall(a.Model().Preview.Review.ID)

	view := ui.NewTester(func() {
		setTheme()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12)).Children(func() {
			ui.Show(func() bool { return a.Model().Preview != nil }, func() { sourceView(a) })
		})
	}, 860, 640)
	defer view.Close()

	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	has := func(text string) bool { return strings.Contains(strings.Join(view.Texts(), " "), text) }

	if !has("已入库，部分位置待处理") || !has("新会话调用尚未验证") {
		t.Fatal("缺少部分失败标题或会话未验证提示", view.Texts())
	}
	beforeReg := registryBytes(t, l)
	codexBtn := "使用位置　release-notes · Codex"
	agBtn := "使用位置　release-notes · Antigravity"
	if _, ok := view.AccessNamed(codexBtn); !ok {
		t.Fatal("Codex 卡片缺少使用位置入口", view.Texts())
	}
	if _, ok := view.AccessNamed(agBtn); !ok {
		t.Fatal("部分失败的 Antigravity 卡片缺少使用位置入口", view.Texts())
	}
	if _, ok := view.AccessNamed("处理后重新预览原目标"); !ok {
		t.Fatal("部分失败卡片丢失原重试按钮", view.Texts())
	}

	// 点击成功宿主的“使用位置”，检查目标身份与只读属性。
	click(codexBtn)
	insp := a.Model().Inspection
	if insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Codex}) || insp.Detail.Original != p.CanonicalPath(dir) {
		t.Fatalf("Codex 检查目标错误：%+v", insp)
	}
	if !has("使用检查") || !has("仅个人范围") || !has("会话加载情况未知") {
		t.Fatal(view.Texts())
	}
	click("关闭")
	if a.Model().Inspection != nil || a.Model().Preview == nil || a.Model().Preview.Result == nil || a.Model().Query != "release" || !view.Focused(codexBtn) {
		t.Fatal("关闭后未返回安装结果原位或丢失搜索/焦点", view.Texts())
	}

	// 点击部分失败宿主的“使用位置”，只读检查，不触发重试或写入。
	click(agBtn)
	insp = a.Model().Inspection
	if insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Antigravity}) || insp.Detail.Original != p.CanonicalPath(dir) {
		t.Fatalf("Antigravity 检查目标错误：%+v", insp)
	}
	if a.Model().Preview == nil || a.Model().Preview.Retry != nil || a.Model().Preview.Result == nil {
		t.Fatal("点开使用位置错误触发了重试", a.Model().Preview)
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if a.Model().Inspection != nil || a.Model().Preview == nil || !view.Focused(agBtn) {
		t.Fatal("Esc 关闭后未回到部分失败卡片", view.Texts())
	}
	if !bytes.Equal(beforeReg, registryBytes(t, l)) {
		t.Fatal("只读使用位置改动了登记")
	}
	if data, err := os.ReadFile(indexBlocker); err != nil || string(data) != "个人文件" {
		t.Fatal("只读使用位置改动了占位文件", err, string(data))
	}

	// 反例：原件删除后，即使 Codex 存在同名干扰技能，点击“使用位置”也不得按名称猜中干扰技能。
	decoy := filepath.Join(l.Home, ".codex/skills/release-notes-decoy")
	testkit.Write(t, filepath.Join(decoy, "SKILL.md"), "---\nname: release-notes\ndescription: 同名干扰\n---\n")
	if err := os.Remove(filepath.Join(dir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	click(codexBtn)
	if !has("无法定位原选择") || a.Model().Inspection.Detail.Original == p.CanonicalPath(decoy) {
		t.Fatalf("原件消失后按名称误定位了同名技能：%+v %v", a.Model().Inspection, view.Texts())
	}
}

func TestInstallResultInspectTiming(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")

	posted := make(chan func(), 8)
	a := app.OpenWithPost(l, func(fn func()) { posted <- fn })
	defer a.TerminateInFlight()
	(<-posted)() // 初始扫描
	a.PreviewSource(dir)
	(<-posted)() // 读取预览
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	(<-posted)() // 预览影响
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	(<-posted)() // 安装完成并触发 Rescan
	(<-posted)() // Rescan 完成

	view := ui.NewTester(func() {
		setTheme()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(func() bool { return a.Model().Preview != nil }, func() { sourceView(a) })
		})
	}, 860, 640)
	defer view.Close()

	if err := view.Click("使用位置　alpha · Codex"); err != nil {
		t.Fatal(err, view.Texts())
	}
	view.Frame()
	if view.HasText("正在读取…") {
		t.Fatal("未到 150ms 不应显示读取提示", view.Texts())
	}
	view.Advance(uimotion.DelayShow)
	if !view.HasText("正在读取…") {
		t.Fatal("达到 150ms 后应显示读取提示", view.Texts())
	}
	(<-posted)() // InspectSkill 完成
	view.Frame()
	if !view.HasText("正在读取…") {
		t.Fatal("未满 300ms 停留时间不应提前隐藏读取提示", view.Texts())
	}
	view.Advance(uimotion.MinDwell)
	if view.HasText("正在读取…") || !view.HasText("在 Codex 中找到入口") {
		t.Fatal("满 300ms 后应结束提示并展示检查结果", view.Texts())
	}
	view.Advance(time.Millisecond)
}
