//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestSurfaceFilteredRoutesS4(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude", "pi")
	shared := filepath.Join(l.Home, ".agents/skills/shared")
	file := filepath.Join(shared, "SKILL.md")
	const body = "---\nname: shared\ndescription: 共享样本\n---\n正文"
	testkit.Write(t, file, body)
	alias := filepath.Join(l.Home, ".claude/skills/solo")
	if err := os.MkdirAll(filepath.Dir(alias), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, alias); err != nil {
		t.Fatal(err)
	}
	pi := filepath.Join(l.Home, ".pi/agent/skills")
	if err := os.MkdirAll(pi, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pi, 0555); err != nil {
		t.Fatal(err)
	}
	a := app.Open(l)
	view := ui.NewTester(func() { setTheme(); windowContent(a, l, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer view.Close()
	click := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if err := view.Click(label); err != nil {
				t.Fatal(label, err, view.Texts())
			}
			view.Advance(time.Second)
		}
	}
	click("筛选", "来源", "本机个人技能", "宿主", "Codex", "状态", "已安装")
	view.Key(0, ui.KeyEscape)
	view.Advance(time.Second)
	click("更多 shared", "使用位置", "查看技术详情")
	check := func(blocked bool) {
		t.Helper()
		_, text, _ := strings.Cut(strings.Join(view.Texts(), " "), "入口 2 个")
		for _, part := range []string{shared, alias, "Codex · 共享读者 · 已安装", "Pi · 共享读者 · 已安装", "Antigravity · 共享读者 · 安装未知", "Claude Code · 独立入口 · 已安装"} {
			if strings.Count(text, part) != 1 {
				t.Errorf("路径或宿主缺失或重复 %q", part)
			}
		}
		if !strings.Contains(text, "支持按需搜索、常驻自动、仅手动、停用") || strings.Contains(text, "个人安装受限 · 此目录无法写入") != blocked || strings.Contains(text, pi) != blocked || strings.Contains(text, "项目候选") {
			t.Error("写入限制或范围错误")
		}
		if t.Failed() {
			t.Fatal(text)
		}
	}
	check(true)
	if err := os.Chmod(pi, 0755); err != nil {
		t.Fatal(err)
	}
	click("重查")
	check(false)
	click("关闭")
	if _, ok := view.AccessNamed("筛选 3"); !ok {
		t.Fatal("丢失筛选")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != body {
		t.Fatal("改动了原件", err)
	}
}
