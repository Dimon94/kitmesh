package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestSkillIndexMenu(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	before := registryBytes(t, l)
	previous := mygo.App.Menu()
	defer mygo.App.SetMenu(previous)
	view := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	defer view.Close()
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
	check := func(want ...string) {
		t.Helper()
		open()
		text := strings.Join(view.Texts(), " ")
		for _, part := range append(want, "技能索引", "Claude Code", "Pi", "Antigravity", "实际：未生成索引 · 收录 0 条 · CLI 无需使用") {
			if !strings.Contains(text, part) {
				t.Fatal(part, text)
			}
		}
		for _, label := range []string{"修复索引", "重试静态索引", "使用 CLI Top-5", "切回静态", "使用检查"} {
			if _, ok := view.AccessNamed(label); ok {
				t.Fatal(label)
			}
		}
		if err := view.Click("完成"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if a.Model().Inspection != nil || !bytes.Equal(before, registryBytes(t, l)) {
			t.Fatal("检查未关闭或登记已改变")
		}
	}
	check("Codex", "已选 静态 catalog.tsv", "实际：静态 catalog.tsv · 收录 1 条 · CLI 无需使用", "发现预算估算　L1 21 token")
	dir := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index")
	table := filepath.Join(dir, "catalog.tsv")
	testkit.Write(t, table, "bad")
	check("实际：静态 catalog.tsv · 收录 未知", "L1 21 token · L2 未知", "静态索引未就绪。")
	if data, err := os.ReadFile(table); err != nil || string(data) != "bad" {
		t.Fatal("坏表被改写", err)
	}
	if err := os.Rename(dir, dir+".off"); err != nil {
		t.Fatal(err)
	}
	check("实际：未知 · 收录 未知", "L1 未知 · L2 未知", "索引目录缺失")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("缺目录被重建")
	}
}

func TestSkillIndexFields(t *testing.T) {
	for _, tc := range []struct {
		h              p.IndexHealth
		actual, budget string
	}{
		{p.IndexHealth{Selected: p.StaticIndex, Actual: p.StaticIndex, Rows: p.Count{Known: true, Value: 50}, Command: p.NotApplicable, State: p.IndexHealthy, FirstTurn: p.Count{Known: true, Value: 21}, OnDemand: p.Count{Known: true, Value: 1500}}, "静态 catalog.tsv · 收录 50 条 · CLI 无需使用", "L1 21 token · L2 1500 token"},
		{p.IndexHealth{Selected: p.StaticIndex, Actual: p.StaticIndex, Rows: p.Count{Known: true, Value: 51}, Command: p.NotApplicable, State: p.IndexHealthy, SuggestCLI: true, FirstTurn: p.Count{Known: true, Value: 21}, OnDemand: p.Count{Known: true, Value: 1520}}, "静态 catalog.tsv · 收录 51 条 · CLI 无需使用", "L1 21 token · L2 1520 token"},
		{p.IndexHealth{Selected: p.CLIIndex, Actual: p.CLIIndex, Rows: p.Count{Known: true, Value: 51}, Command: p.Verified, State: p.IndexHealthy, FirstTurn: p.Count{Known: true, Value: 21}, OnDemand: p.Count{Known: true, Value: 180}}, "CLI Top-5 · 收录 51 条 · CLI 可执行", "L1 21 token · L2 180 token"},
		{p.IndexHealth{Selected: p.CLIIndex, Actual: p.CLIIndex, Rows: p.Count{Known: true, Value: 51}, Command: p.VerificationFailed, State: p.IndexFailed, FirstTurn: p.Count{Known: true, Value: 21}, Issues: []p.Issue{{Reason: "索引缺少查询链接。"}}}, "CLI Top-5 · 收录 51 条 · CLI 不可用", "L1 21 token · L2 未知"},
		{p.IndexHealth{Selected: p.CLIIndex, Actual: p.StaticIndex, Rows: p.Count{Known: true, Value: 51}, Command: p.VerificationFailed, State: p.IndexMismatch, FirstTurn: p.Count{Known: true, Value: 21}, OnDemand: p.Count{Known: true, Value: 1520}, Issues: []p.Issue{{Reason: "盘面索引模式与所选模式不一致。"}}}, "静态 catalog.tsv · 收录 51 条 · CLI 不可用", "L1 21 token · L2 1520 token"},
	} {
		tc.h.Host = p.Claude
		view := ui.NewTester(func() { indexHost(tc.h) }, 630, 495)
		text := strings.Join(view.Texts(), " ")
		view.Close()
		if !strings.Contains(text, "实际："+tc.actual) || !strings.Contains(text, tc.budget) || strings.Contains(text, "已超过 50 条，建议使用 CLI Top-5。") != tc.h.SuggestCLI || strings.Contains(text, "已选 CLI Top-5") != (tc.h.Selected == p.CLIIndex) {
			t.Error(text)
		}
		for _, issue := range tc.h.Issues {
			if !strings.Contains(text, "CLI 索引不可用。"+issue.Reason) {
				t.Error(text)
			}
		}
	}
}
