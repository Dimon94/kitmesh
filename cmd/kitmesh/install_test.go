package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/testkit"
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
