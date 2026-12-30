package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestSurfaceLostOriginalS8(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "antigravity")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Antigravity: p.Indexed})
	source := filepath.Join(l.Home, "alpha", "SKILL.md")
	root := filepath.Join(l.Home, ".codex/skills")
	entry := filepath.Join(root, "alpha")
	table := filepath.Join(root, "kitmesh-skill-index/catalog.tsv")
	cli := filepath.Join(filepath.Dir(table), "index.json")
	orphan := filepath.Join(l.Home, ".pi/agent/skills/alpha/SKILL.md")
	rule := filepath.Join(l.Home, ".gemini/GEMINI.md")
	view := exposureView(a)
	defer view.Close()
	click := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if err := view.Click(label); err != nil {
				t.Fatal(err, view.Texts())
			}
			view.Frame()
		}
	}
	panel := func() string { _, text, _ := strings.Cut(strings.Join(view.Texts(), " "), "使用检查"); return text }
	click("更多 alpha", "使用位置", "查看技术详情")
	if strings.Contains(panel(), "失联原件") {
		t.Fatal("原件仍在却报告残留")
	}
	if err := os.Rename(source, source+".off"); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, cli, fmt.Sprintf(`[{"name":"alpha","description":"a","skill_md_path":%q},{"name":"alpha","description":"b","skill_md_path":%q}]`, source, orphan))
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := map[string]string{}
	for _, file := range []string{table, cli, rule, filepath.Join(entry, "SKILL.md"), filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json")} {
		before[file] = read(file)
	}
	click("重查")
	for _, want := range []string{"失联原件", source, "Codex · 残留", entry, table, cli, "索引残留 · 数据行 1", "归属歧义 · 数据行 2", orphan} {
		if !strings.Contains(panel(), want) {
			t.Errorf("缺少 %s", want)
		}
	}
	if strings.Contains(panel(), rule) || strings.Contains(panel(), "复制命令") || strings.Count(panel(), "索引残留 · 数据行 1") != 2 {
		t.Error("索引行数、命令或宿主范围错误")
	}
	change := func(key ui.Key) { click("选择 AI 宿主"); view.Key(0, key); view.Key(0, ui.KeyEnter); view.Frame() }
	change(ui.KeyDown)
	if !strings.Contains(panel(), rule) || strings.Contains(panel(), table) {
		t.Error("Antigravity 规则或范围错误", panel())
	}
	change(ui.KeyDown)
	if !strings.Contains(panel(), "检查缺口") || !strings.Contains(panel(), filepath.Join(filepath.Dir(filepath.Dir(orphan)), "kitmesh-skill-index")) || strings.Contains(panel(), rule) {
		t.Error("Pi 缺口或范围错误", panel())
	}
	change(ui.KeyUp)
	change(ui.KeyUp)
	if err := os.Rename(source+".off", source); err != nil {
		t.Fatal(err)
	}
	click("重查")
	if strings.Contains(panel(), "失联原件") || strings.Contains(panel(), "归属歧义") {
		t.Fatal("恢复后仍报残留")
	}
	for file, want := range before {
		if read(file) != want {
			t.Errorf("核对改动了 %s", file)
		}
	}
}

// 原件已失联时，从留下的入口核对。另一处同名入口不能继承残留。
func TestSurfaceResidueSelectionS8(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	source := filepath.Join(l.Home, "alpha", "SKILL.md")
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(l.Home, ".agents/skills/other")
	testkit.Write(t, filepath.Join(other, "SKILL.md"), "---\nname: alpha\ndescription: 不同来源\n---\n")
	a.Rescan()
	for _, dir := range []string{filepath.Join(l.Home, ".codex/skills/alpha"), other} {
		var selected p.Row
		for _, row := range a.Model().Catalog.Unattributed {
			if string(row.Dir) == dir {
				selected = row
			}
		}
		if selected.Dir == "" {
			t.Fatalf("扫描未返回入口 %s", dir)
		}
		a.InspectSkill(selected, p.SurfaceScope{Host: p.Claude})
		view := ui.NewTester(func() { setTheme(); surfaceDialog(a) }, 860, 640)
		if err := view.Click("查看技术详情"); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
		text := strings.Join(view.Texts(), " ")
		if strings.Contains(text, "失联原件") != (dir != other) || strings.Contains(text, source) != (dir != other) {
			t.Errorf("残留归属错误 %s %s", dir, text)
		}
		if dir != other {
			if !strings.Contains(text, "Claude Code · 残留核对") || strings.Contains(text, "catalog.tsv") {
				t.Error("初次打开时未按宿主过滤残留")
			}
			if err := view.Click("选择 AI 宿主"); err != nil {
				t.Fatal(err)
			}
			view.Key(0, ui.KeyEnd)
			view.Key(0, ui.KeyEnter)
			view.Frame()
			text = strings.Join(view.Texts(), " ")
			if !strings.Contains(text, source) || !strings.Contains(text, "Pi · 残留核对") || !strings.Contains(text, "检查缺口") || strings.Contains(text, "catalog.tsv") {
				t.Error("从残留入口切到 Pi 后应仅显示本轮缺口", text)
			}
			marker := filepath.Join(dir, ".kitmesh-managed.json")
			if err := os.Rename(marker, marker+".off"); err != nil {
				t.Fatal(err)
			}
			if err := view.Click("重查"); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if strings.Contains(strings.Join(view.Texts(), " "), "失联原件") {
				t.Error("入口标记已失效却仍沿用旧归属")
			}
			if err := os.Rename(marker+".off", marker); err != nil {
				t.Fatal(err)
			}
		}
		view.Close()
		a.CloseInspection()
	}
}
