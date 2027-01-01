//go:build !windows

package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func seedLoadReportModalFixture(t *testing.T) (p.Locations, *app.App) {
	t.Helper()
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	sourceHostsWithGitCmd(t, l, "codex")
	registerTokenSkill(t, l, "alpha", 400, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	registerTokenSkill(t, l, "beta", 200, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

	// 另建一个可绑定来源的本机副本（含 Git 原件候选），用于触发行内「设置来源绑定」弹窗
	repo := filepath.Join(l.Home, "src-repo")
	testkit.Write(t, filepath.Join(repo, "alpha-copy/SKILL.md"), "---\nname: alpha-copy\ndescription: source candidate\n---\n")
	testkit.Repository(t, repo, "https://github.com/Owner/Repo.git")
	testkit.Write(t, filepath.Join(l.Home, ".codex/skills/loose-copy/SKILL.md"), "---\nname: loose-copy\ndescription: unmanaged copy\n---\n")

	base := time.Now().Add(-2 * time.Hour)
	if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
		{At: base, Host: p.Codex, IndexTokens: 100, Skills: []p.SkillUsage{{Name: "alpha", Level: p.Indexed, Tokens: 400}}},
	}); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo/1.jsonl"),
		fmt.Sprintf(`{"type":"session_meta","timestamp":%q}`, base.Add(time.Minute).Format(time.RFC3339)))

	return l, app.Open(l)
}

func TestLoadReportS23ModalMutex(t *testing.T) {
	l, a := seedLoadReportModalFixture(t)
	prevMenu := mygo.App.Menu()
	defer mygo.App.SetMenu(prevMenu)

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()

	// 1. 打开「四种用法怎么选？」指南弹窗时，帮助菜单不能叠加打开报表
	clickAll(t, v, "alpha 档位 按需搜索", "四种用法怎么选？")
	requireTexts(t, v, "四种用法", "知道了")
	openHelpLoadReport(t, v)
	if state.loadReport.Peek() || v.HasExactText("少加载了多少") {
		t.Fatal("四种用法指南打开时，帮助菜单不应叠加少加载报表")
	}
	clickAll(t, v, "知道了")

	// 2. 进入批量调整时，顶部入口与帮助菜单都不能打开报表
	clickAll(t, v, "批量调整")
	if !state.batch.active.Peek() {
		t.Fatal("未进入批量调整模式")
	}
	openHelpLoadReport(t, v)
	if state.loadReport.Peek() || v.HasExactText("少加载了多少") {
		t.Fatal("批量调整激活时，帮助菜单不应打开少加载报表")
	}
	clickAll(t, v, "近 30 天少加载约 300 token")
	if state.loadReport.Peek() || v.HasExactText("少加载了多少") {
		t.Fatal("批量调整激活时，顶部入口不应打开少加载报表")
	}
	clickAll(t, v, "取消批选")

	// 3. 打开行内「设置来源绑定」弹窗时，帮助菜单不能叠加打开报表
	clickAll(t, v, "绑定来源…")
	requireTexts(t, v, "设置来源绑定")
	openHelpLoadReport(t, v)
	if state.loadReport.Peek() || v.HasExactText("少加载了多少") {
		t.Fatal("行内设置来源绑定打开时，帮助菜单不应叠加少加载报表")
	}
	v.Key(0, ui.KeyEscape)
	v.Frame()

	// 4. 回到主列表后，顶部入口与帮助菜单恢复可正常打开报表
	clickAll(t, v, "近 30 天少加载约 300 token")
	requireTexts(t, v, "少加载了多少", "近 30 天，AI 启动时少加载约 300 token")
	v.Key(0, ui.KeyEscape)
	v.Frame()
}
