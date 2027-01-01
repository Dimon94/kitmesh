//go:build !windows

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func openHelpLoadReport(t *testing.T, v *ui.Tester) {
	t.Helper()
	for _, group := range mygo.App.Menu().Items() {
		if group.Label == "帮助" {
			for _, item := range group.Submenu {
				if item.Label == "少加载了多少" {
					item.Click(item, nil)
					v.Frame()
					return
				}
			}
		}
	}
	t.Fatal("帮助菜单缺少「少加载了多少」")
}

func makeTokenSkill(t *testing.T, l p.Locations, name string, tokens int) string {
	t.Helper()
	dir := filepath.Join(l.Home, "local", name)
	descLen := 4*tokens - len(name) - 1
	if descLen < 1 {
		descLen = 1
	}
	var b strings.Builder
	b.Grow(descLen)
	for i := range descLen {
		if i%8 == 7 && i+1 < descLen {
			b.WriteByte(' ')
		} else {
			b.WriteByte('x')
		}
	}
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: "+b.String()+"\n---\n# "+name+"\n")
	return dir
}

func registerTokenSkill(t *testing.T, l p.Locations, name string, tokens int, targets map[p.Host]p.ExposureLevel) string {
	t.Helper()
	dir := makeTokenSkill(t, l, name, tokens)
	o, err := discovery.OriginalAt(p.CanonicalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	r := registry.New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	item := p.Registration{
		Original: o,
		Install:  &p.FirstInstall{Root: o.Path, ID: p.SkillID{Source: p.SourceKey(o.Path)}, Slug: name, Targets: targets},
	}
	if _, err := r.Commit(registry.RegisterOriginals([]p.Registration{item})); err != nil {
		t.Fatal(err)
	}
	return dir
}

func installTokenSkill(t *testing.T, a *app.App, dir string, targets map[p.Host]p.ExposureLevel) {
	t.Helper()
	a.PreviewSource(dir)
	m := a.Model()
	if m.Preview == nil || m.Preview.Err != nil || len(m.Preview.Candidates) == 0 {
		t.Fatalf("预览来源失败：%+v", m.Preview)
	}
	a.SelectInstall([]p.SkillID{m.Preview.Candidates[0].ID}, targets)
	m = a.Model()
	if m.Preview == nil || m.Preview.Review == nil {
		t.Fatalf("安装确认单未就绪：%+v", m.Preview)
	}
	a.ConfirmInstall(m.Preview.Review.ID)
	if v := a.Model().Preview; v == nil || v.Err != nil || v.Result == nil {
		t.Fatalf("安装失败：%+v", v)
	}
	a.CancelPreview()
}

func joinedTexts(v *ui.Tester) string {
	return strings.Join(v.Texts(), " ")
}

func requireTexts(t *testing.T, v *ui.Tester, want ...string) {
	t.Helper()
	all := joinedTexts(v)
	for _, part := range want {
		if !strings.Contains(all, part) {
			t.Fatalf("缺少 %q；实际文本：%v", part, v.Texts())
		}
	}
}

func hasLoadEntry(v *ui.Tester) bool {
	for _, info := range v.AccessAll() {
		if strings.HasPrefix(info.Name, "近 30 天少加载约 ") {
			return true
		}
	}
	return false
}

func accessPrefix(v *ui.Tester, prefix string) (ui.AccessInfo, bool) {
	for _, info := range v.AccessAll() {
		if strings.HasPrefix(info.Name, prefix) {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func countDailyBars(v *ui.Tester) int {
	n := 0
	for _, info := range v.AccessAll() {
		if strings.Contains(info.Name, " 少加载 ") && strings.Contains(info.Name, " 实际加载 ") {
			n++
		}
	}
	return n
}

func forbidTexts(t *testing.T, v *ui.Tester, banned ...string) {
	t.Helper()
	all := joinedTexts(v)
	for _, part := range banned {
		if strings.Contains(all, part) {
			t.Fatalf("不应出现 %q；实际文本：%v", part, v.Texts())
		}
	}
}

func TestLoadReportS23EntryMenuOccupancyAndReturn(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	sourceHostsWithGitCmd(t, l, "claude", "codex")
	registerTokenSkill(t, l, "alpha", 400, map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Indexed})
	registerTokenSkill(t, l, "beta", 200, map[p.Host]p.ExposureLevel{p.Claude: p.Direct})

	base := time.Now().Add(-2 * time.Hour)
	if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
		{At: base, Host: p.Claude, IndexTokens: 300, Skills: []p.SkillUsage{
			{Name: "a", Level: p.Direct, Tokens: 400},
			{Name: "b", Level: p.Indexed, Tokens: 2000},
			{Name: "c", Level: p.ManualOnly, Tokens: 100},
			{Name: "d", Level: p.Disabled, Tokens: 999},
		}},
		{At: base, Host: p.Codex, IndexTokens: 150, Skills: []p.SkillUsage{
			{Name: "e", Level: p.Indexed, Tokens: 1000},
			{Name: "f", Level: p.ManualOnly, Tokens: 250},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one.jsonl", "two.jsonl"} {
		stamp := base.Add(time.Minute).Format(time.RFC3339)
		testkit.Write(t, filepath.Join(l.Home, ".claude/projects/demo", name), fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":%q}`, stamp))
		testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo", name), fmt.Sprintf(`{"type":"session_meta","payload":{"timestamp":%q}}`, stamp))
	}

	prevMenu := mygo.App.Menu()
	defer mygo.App.SetMenu(prevMenu)

	a := app.Open(l)
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()

	// 顶部入口展示约数
	if _, ok := v.AccessNamed("近 30 天少加载约 5800 token"); !ok {
		t.Fatalf("缺少顶部入口：%v", v.Texts())
	}

	// 设置搜索、非默认筛选与展开层级，并核对档位菜单各档占用估算
	state.query.Set("alph")
	state.skills.status.Set(string(p.Indexed))
	v.Frame()
	clickAll(t, v, "展开 alpha")
	if !v.HasText("Claude Code") || a.Model().Query != "alph" || state.skills.status.Peek() != string(p.Indexed) || !v.HasText("筛选 1") {
		t.Fatalf("搜索、筛选或展开未生效：%q %q %v", a.Model().Query, state.skills.status.Peek(), v.Texts())
	}

	clickAll(t, v, "alpha 档位 按需搜索")
	requireTexts(t, v, "约 400 token", "几乎为 0")
	// 确认仅手动与停用两档均为 "0"
	zeroCount := 0
	for _, txt := range v.Texts() {
		if txt == "0" {
			zeroCount++
		}
	}
	if zeroCount < 2 {
		t.Fatalf("档位菜单应包含仅手动与停用两处 0：%v", v.Texts())
	}
	v.Key(0, ui.KeyEscape)
	v.Frame()

	checkReport := func() {
		t.Helper()
		requireTexts(t, v,
			"少加载了多少",
			"近 30 天，AI 启动时少加载约 5800 token",
			"比全部设为「常驻自动」少 77%",
			"29 天前", "今天",
			"每次启动加载（全部常驻 → 现在）",
			"Claude Code", "近 30 天启动 2 次", "2500 → 700",
			"Codex", "近 30 天启动 2 次", "1250 → 150",
		)
		forbidTexts(t, v, "$", "¥", "美元", "省钱", "费用")
		if got := countDailyBars(v); got != 30 {
			t.Fatalf("日柱数量错误：got=%d want=30", got)
		}
		dayStr := base.Add(time.Minute).In(time.Local).Format("2006-01-02")
		savedBar, okS := v.AccessNamed(dayStr + " 少加载柱 5800")
		actualBar, okA := v.AccessNamed(dayStr + " 实际加载柱 1700")
		if !okS || !okA || savedBar.Bounds.H <= 0 || actualBar.Bounds.H <= 0 {
			t.Fatalf("缺少少加载柱或实际加载柱：saved=%v(%+v) actual=%v(%+v)", okS, savedBar.Bounds, okA, actualBar.Bounds)
		}
		ratio := savedBar.Bounds.H / actualBar.Bounds.H
		if ratio < 2.5 || ratio > 4.5 {
			t.Fatalf("柱高比例错误：savedH=%.2f actualH=%.2f ratio=%.2f（期望约 3.41）", savedBar.Bounds.H, actualBar.Bounds.H, ratio)
		}
	}

	// 1. 从顶部入口打开报表，点击关闭返回并保留搜索、筛选与展开层级
	clickAll(t, v, "近 30 天少加载约 5800 token")
	checkReport()
	clickAll(t, v, "关闭")
	if v.HasExactText("少加载了多少") {
		t.Fatal("点击关闭后报表仍存在")
	}
	if a.Model().Query != "alph" || state.skills.status.Peek() != string(p.Indexed) || !v.HasText("筛选 1") || !v.HasText("Claude Code") {
		t.Fatalf("关闭报表后未保留搜索、筛选或展开层级：%q %q %v", a.Model().Query, state.skills.status.Peek(), v.Texts())
	}

	// 2. 从帮助菜单打开同一报表，按 Esc 关闭并保留搜索、筛选与展开层级
	openHelpLoadReport(t, v)
	checkReport()
	v.Key(0, ui.KeyEscape)
	v.Frame()
	if v.HasExactText("少加载了多少") {
		t.Fatal("按 Esc 后报表仍存在")
	}
	if a.Model().Query != "alph" || state.skills.status.Peek() != string(p.Indexed) || !v.HasText("筛选 1") || !v.HasText("Claude Code") {
		t.Fatalf("Esc 关闭报表后未保留搜索、筛选或展开层级：%q %q %v", a.Model().Query, state.skills.status.Peek(), v.Texts())
	}

	// 3. 打开「使用位置」模态层时，帮助菜单不叠加少加载报表
	clickAll(t, v, "更多 alpha", "使用位置")
	if a.Model().Inspection == nil {
		t.Fatal("未打开使用位置弹窗")
	}
	openHelpLoadReport(t, v)
	if state.loadReport.Peek() || v.HasExactText("少加载了多少") {
		t.Fatal("使用位置弹窗打开时，帮助菜单不应叠加少加载报表")
	}
	a.CloseInspection()
	v.Frame()
}

func TestLoadReportS24LocalCalendarAllDirectAndNegativeDelta(t *testing.T) {
	t.Run("本地日历边界与排除过期", func(t *testing.T) {
		l := testkit.New(t)
		t.Setenv("HOME", l.Home)
		now := time.Now()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		first := today.AddDate(0, 0, -29)

		if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
			{At: first.Add(-time.Hour), Host: p.Claude, Skills: []p.SkillUsage{{Name: "old", Level: p.ManualOnly, Tokens: 500}}},
			{At: first, Host: p.Pi, Skills: []p.SkillUsage{{Name: "m", Level: p.ManualOnly, Tokens: 200}}},
		}); err != nil {
			t.Fatal(err)
		}
		for i, at := range []time.Time{first.Add(-time.Second), first, today} {
			testkit.Write(t, filepath.Join(l.Home, ".pi/agent/sessions/demo", fmt.Sprintf("%d.jsonl", i)),
				fmt.Sprintf("{\"type\":\"session\",\"timestamp\":%q}\n{\"type\":\"message\",\"text\":\"<available_skills></available_skills>\"}\n", at.Format(time.RFC3339)))
		}
		testkit.Write(t, filepath.Join(l.Home, ".claude/projects/demo/today.jsonl"),
			fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":%q}`, today.Format(time.RFC3339)))

		prevMenu := mygo.App.Menu()
		defer mygo.App.SetMenu(prevMenu)

		a := app.Open(l)
		v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "近 30 天少加载约 400 token")
		requireTexts(t, v,
			"近 30 天，AI 启动时少加载约 400 token",
			"比全部设为「常驻自动」少 100%",
			"Pi", "近 30 天启动 2 次", "200 → 0",
		)
		forbidTexts(t, v, "Claude Code")
		if got := countDailyBars(v); got != 30 {
			t.Fatalf("应有 30 根日柱：got=%d", got)
		}
		if _, ok := v.AccessNamed(first.Format("2006-01-02") + " 少加载柱 200"); !ok {
			t.Fatal("首日应有 200 少加载柱")
		}
		if _, ok := v.AccessNamed(today.Format("2006-01-02") + " 少加载柱 200"); !ok {
			t.Fatal("今日应有 200 少加载柱")
		}
		mid := first.AddDate(0, 0, 15).Format("2006-01-02")
		if _, ok := accessPrefix(v, mid+" 少加载柱 "); ok {
			t.Fatal("无启动日不应有少加载柱")
		}
	})

	t.Run("全常驻与负差额不隐藏实际加载", func(t *testing.T) {
		l := testkit.New(t)
		t.Setenv("HOME", l.Home)
		base := time.Now().Add(-time.Hour)
		if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
			{At: base, Host: p.Codex, Skills: []p.SkillUsage{{Name: "d", Level: p.Direct, Tokens: 400}}},
			{At: base, Host: p.Pi, IndexTokens: 500, Skills: []p.SkillUsage{{Name: "i", Level: p.Indexed, Tokens: 100}}},
		}); err != nil {
			t.Fatal(err)
		}
		stamp := base.Add(time.Minute).Format(time.RFC3339)
		testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo/1.jsonl"), fmt.Sprintf(`{"type":"session_meta","timestamp":%q}`, stamp))
		testkit.Write(t, filepath.Join(l.Home, ".pi/agent/sessions/demo/1.jsonl"),
			fmt.Sprintf("{\"type\":\"session\",\"timestamp\":%q}\n{\"type\":\"message\",\"text\":\"<available_skills></available_skills>\"}\n", stamp))

		prevMenu := mygo.App.Menu()
		defer mygo.App.SetMenu(prevMenu)

		a := app.Open(l)
		v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "近 30 天少加载约 0 token")
		requireTexts(t, v,
			"近 30 天，AI 启动时少加载约 0 token",
			"比全部设为「常驻自动」少 0%",
			"Codex", "400 → 400",
			"Pi", "100 → 500",
		)
		dayStr := base.In(time.Local).Format("2006-01-02")
		actualBar, ok := v.AccessNamed(dayStr + " 实际加载柱 900")
		if !ok || actualBar.Bounds.H <= 0 {
			t.Fatalf("超出基线的实际加载柱被隐藏：ok=%v bounds=%+v", ok, actualBar.Bounds)
		}
		if _, ok := accessPrefix(v, dayStr+" 少加载柱 "); ok {
			t.Fatal("全常驻与负差额不应出现少加载柱")
		}
	})

	t.Run("百分比向上舍入", func(t *testing.T) {
		l := testkit.New(t)
		t.Setenv("HOME", l.Home)
		base := time.Now().Add(-time.Hour)
		if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
			{At: base, Host: p.Codex, Skills: []p.SkillUsage{
				{Name: "d", Level: p.Direct, Tokens: 100},
				{Name: "m", Level: p.ManualOnly, Tokens: 200},
			}},
		}); err != nil {
			t.Fatal(err)
		}
		stamp := base.Add(time.Minute).Format(time.RFC3339)
		testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo/1.jsonl"), fmt.Sprintf(`{"type":"session_meta","timestamp":%q}`, stamp))

		prevMenu := mygo.App.Menu()
		defer mygo.App.SetMenu(prevMenu)

		a := app.Open(l)
		v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "近 30 天少加载约 200 token")
		requireTexts(t, v, "近 30 天，AI 启动时少加载约 200 token", "比全部设为「常驻自动」少 67%")
		forbidTexts(t, v, "少 66%")
	})
}

func TestLoadReportS25RealExposureChangeAndNoBackfill(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	sourceHostsWithGitCmd(t, l, "codex", "pi")
	dir := makeTokenSkill(t, l, "demo", 1000)

	a := app.Open(l)
	installTokenSkill(t, a, dir, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

	base := time.Now().Add(-4 * time.Hour)
	first := loadreport.FirstDay(time.Now())
	histPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
	if err := os.Remove(histPath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	h := loadreport.NewHistory(l)
	if err := h.Append([]p.LoadSnapshot{
		{At: first.Add(-time.Hour), Host: p.Pi, Skills: []p.SkillUsage{{Name: "oldpi", Level: p.ManualOnly, Tokens: 300}}},
		{At: base, Host: p.Codex, IndexTokens: 100, Skills: []p.SkillUsage{{Name: "demo", Level: p.Indexed, Tokens: 1000}}},
	}); err != nil {
		t.Fatal(err)
	}
	// 早于首次用法的启动不计；按需期间的启动计入（少加载 900，分母 1000）
	for i, offset := range []time.Duration{-time.Minute, time.Minute} {
		testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo", fmt.Sprintf("%d.jsonl", i)),
			fmt.Sprintf(`{"type":"session_meta","timestamp":%q}`, base.Add(offset).Format(time.RFC3339)))
	}

	prevMenu := mygo.App.Menu()
	defer mygo.App.SetMenu(prevMenu)

	a = app.Open(l)
	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	defer v.Close()

	// 真实改档：按需搜索 → 常驻自动
	clickAll(t, v, "demo 档位 按需搜索", "常驻自动", "确认更改")

	// 改档后的新启动
	afterChange := time.Now().UTC().Truncate(time.Second)
	testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo/2.jsonl"),
		fmt.Sprintf(`{"type":"session_meta","timestamp":%q}`, afterChange.Format(time.RFC3339)))

	// 再次打开并核对：历史两次少加载共 900，分母 2000，当前每次 1000 → 1000
	a2 := app.Open(l)
	v2 := ui.NewTester(func() { mainWindow(a2, l, newWindowState(a2)) }, 860, 640)
	defer v2.Close()

	clickAll(t, v2, "近 30 天少加载约 900 token")
	requireTexts(t, v2,
		"近 30 天，AI 启动时少加载约 900 token",
		"比全部设为「常驻自动」少 45%",
		"Codex", "近 30 天启动 2 次", "1000 → 1000",
	)
	if r := a2.Model().Load.Report; r.Saved != 900 || r.Baseline != 2000 {
		t.Fatalf("合计或分母错误：%+v", r)
	}

	// 重复刷新不增长历史
	beforeHist, err := h.Load()
	if err != nil {
		t.Fatal(err)
	}
	a2.RecheckExposure()
	afterHist, err := h.Load()
	if err != nil || len(afterHist) != len(beforeHist) {
		t.Fatalf("重复刷新增长了历史：before=%d after=%d err=%v", len(beforeHist), len(afterHist), err)
	}

	// 过期 Pi 同值重见时落一条，只计此后一次，绝不回填之前启动
	testkit.Write(t, filepath.Join(l.Home, ".pi/agent/sessions/demo/before.jsonl"),
		fmt.Sprintf("{\"type\":\"session\",\"timestamp\":%q}\n{\"type\":\"message\",\"text\":\"<available_skills></available_skills>\"}\n", time.Now().Add(-10*time.Minute).UTC().Format(time.RFC3339)))
	piDir := makeTokenSkill(t, l, "oldpi", 300)
	installTokenSkill(t, a2, piDir, map[p.Host]p.ExposureLevel{p.Pi: p.ManualOnly})
	piAfter := time.Now().UTC().Truncate(time.Second)
	testkit.Write(t, filepath.Join(l.Home, ".pi/agent/sessions/demo/after.jsonl"),
		fmt.Sprintf("{\"type\":\"session\",\"timestamp\":%q}\n{\"type\":\"message\",\"text\":\"<available_skills></available_skills>\"}\n", piAfter.Format(time.RFC3339)))
	a3 := app.Open(l)
	v3 := ui.NewTester(func() { mainWindow(a3, l, newWindowState(a3)) }, 860, 640)
	defer v3.Close()
	clickAll(t, v3, "近 30 天少加载约 1200 token")
	requireTexts(t, v3, "Pi", "近 30 天启动 1 次", "300 → 0")
}

func TestLoadReportS26LastReleaseEmptyAndBlocked(t *testing.T) {
	t.Run("解除最后一项后当前每次为零", func(t *testing.T) {
		l := testkit.New(t)
		t.Setenv("HOME", l.Home)
		sourceHostsWithGitCmd(t, l, "claude")
		dir := makeTokenSkill(t, l, "solo", 1000)
		a := app.Open(l)
		installTokenSkill(t, a, dir, map[p.Host]p.ExposureLevel{p.Claude: p.Indexed})

		beforeAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
		h := loadreport.NewHistory(l)
		histPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
		_ = os.Remove(histPath)
		if err := h.Append([]p.LoadSnapshot{{At: beforeAt, Host: p.Claude, IndexTokens: 10, Skills: []p.SkillUsage{{Name: "solo", Level: p.Indexed, Tokens: 1000}}}}); err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, filepath.Join(l.Home, ".claude/projects/demo/before.jsonl"),
			fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":%q}`, beforeAt.Add(time.Minute).Format(time.RFC3339)))

		prevMenu := mygo.App.Menu()
		defer mygo.App.SetMenu(prevMenu)

		a = app.Open(l)
		v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "更多 solo", "移除", "确认解除管理", "知道了")
		afterRelease := time.Now().UTC().Truncate(time.Second)
		testkit.Write(t, filepath.Join(l.Home, ".claude/projects/demo/after.jsonl"),
			fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":%q}`, afterRelease.Format(time.RFC3339)))
		a.RecheckExposure()
		v.Frame()

		clickAll(t, v, "关闭", "近 30 天少加载约 990 token")
		requireTexts(t, v, "Claude Code", "0 → 0", "近 30 天，AI 启动时少加载约 990 token")

		snaps, err := h.Load()
		if err != nil || len(snaps) < 2 {
			t.Fatalf("应新增空用法快照：%v %+v", err, snaps)
		}
		last := snaps[len(snaps)-1]
		if len(last.Skills) != 0 || last.IndexTokens != 0 {
			t.Fatalf("末项解除后快照应为空且索引为零：%+v", last)
		}
		a.RecheckExposure()
		snaps2, err := h.Load()
		if err != nil || len(snaps2) != len(snaps) {
			t.Fatalf("重复刷新不应追加空快照：%d -> %d", len(snaps), len(snaps2))
		}
	})

	t.Run("无可计算启动时顶部隐藏且帮助菜单可见空态", func(t *testing.T) {
		l := testkit.New(t)
		t.Setenv("HOME", l.Home)
		prevMenu := mygo.App.Menu()
		defer mygo.App.SetMenu(prevMenu)

		a := app.Open(l)
		v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
		defer v.Close()

		if hasLoadEntry(v) {
			t.Fatal("无数据时顶部入口不应显示或占位")
		}
		histPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
		if _, err := os.Stat(histPath); !os.IsNotExist(err) {
			t.Fatalf("无历史且无受管项不应建历史文件：%v", err)
		}
		openHelpLoadReport(t, v)
		requireTexts(t, v, "少加载了多少", "还没有可计算的启动记录。用 AI 开几次会话后再来看。")
	})

	t.Run("受限登记不覆盖原历史", func(t *testing.T) {
		l := testkit.New(t)
		t.Setenv("HOME", l.Home)
		base := time.Now().Add(-time.Hour)
		histPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
		if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
			{At: base, Host: p.Codex, Skills: []p.SkillUsage{{Name: "keep", Level: p.ManualOnly, Tokens: 100}}},
		}); err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo/1.jsonl"),
			fmt.Sprintf(`{"type":"session_meta","timestamp":%q}`, base.Add(time.Minute).Format(time.RFC3339)))
		before, err := os.ReadFile(histPath)
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"), `{"schemaVersion":99}`)

		prevMenu := mygo.App.Menu()
		defer mygo.App.SetMenu(prevMenu)

		a := app.Open(l)
		v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
		defer v.Close()

		if hasLoadEntry(v) {
			t.Fatal("受限时顶部入口应隐藏")
		}
		openHelpLoadReport(t, v)
		requireTexts(t, v, "少加载了多少", "登记当前受限，暂不显示少加载统计。")
		forbidTexts(t, v, "约 100 token", "100 → 0")
		after, err := os.ReadFile(histPath)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("受限时历史文件被改写：%v", err)
		}
	})
}

func TestLoadReportS27AntigravityOnlyAndExpired(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	sourceHostsWithGitCmd(t, l, "antigravity")
	dirDirect := makeTokenSkill(t, l, "demo", 400)
	dirManual := makeTokenSkill(t, l, "manual", 600)

	prevMenu := mygo.App.Menu()
	defer mygo.App.SetMenu(prevMenu)

	a := app.Open(l)
	installTokenSkill(t, a, dirDirect, map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
	installTokenSkill(t, a, dirManual, map[p.Host]p.ExposureLevel{p.Antigravity: p.ManualOnly})
	a.RecheckExposure()

	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	defer v.Close()

	// 仅 Antigravity 在窗口内时顶部入口可见，且显示每次 1000 → 400、差额 600、次数未知且不计入合计
	clickAll(t, v, "近 30 天少加载约 0 token")
	requireTexts(t, v,
		"近 30 天，AI 启动时少加载约 0 token",
		"比全部设为「常驻自动」少 0%",
		"Antigravity", "读不到启动次数，未计入合计", "1000 → 400", "每次少加载约 600 token",
	)
	for _, info := range v.AccessAll() {
		if strings.Contains(info.Name, " 少加载柱 ") || strings.Contains(info.Name, " 实际加载柱 ") {
			t.Fatalf("未知次数不应计入每日柱：%q", info.Name)
		}
	}
	v.Key(0, ui.KeyEscape)
	v.Frame()

	// 打开使用位置确认调用面各项仍 Unknown
	a.InspectSurface(p.SurfaceScope{Host: p.Antigravity})
	for _, path := range a.Model().Inspection.Report.Paths {
		if string(path.Location.Dir) == dirDirect {
			for _, h := range path.Hosts {
				if h.Host == p.Antigravity {
					for _, cell := range h.Cells {
						if cell.Verdict != p.Unknown {
							t.Fatalf("Antigravity 使用位置应保持 Unknown：%+v", cell)
						}
					}
				}
			}
		}
	}
	a.CloseInspection()

	// 过期后隐藏顶部入口，帮助菜单无 Antigravity 行
	lExpired := testkit.New(t)
	t.Setenv("HOME", lExpired.Home)
	expiredAt := loadreport.FirstDay(time.Now()).Add(-time.Hour)
	if err := loadreport.NewHistory(lExpired).Append([]p.LoadSnapshot{{
		At: expiredAt, Host: p.Antigravity,
		Skills: []p.SkillUsage{{Name: "demo", Level: p.Direct, Tokens: 400}, {Name: "manual", Level: p.ManualOnly, Tokens: 600}},
	}}); err != nil {
		t.Fatal(err)
	}
	aExp := app.Open(lExpired)
	vExp := ui.NewTester(func() { mainWindow(aExp, lExpired, newWindowState(aExp)) }, 860, 640)
	defer vExp.Close()

	if hasLoadEntry(vExp) {
		t.Fatal("过期后顶部入口应隐藏")
	}
	openHelpLoadReport(t, vExp)
	requireTexts(t, vExp, "还没有可计算的启动记录。用 AI 开几次会话后再来看。")
	forbidTexts(t, vExp, "Antigravity", "1000 → 400")
}

func TestLoadReportS28CorruptUnreadableAndPrivacy(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	sourceHostsWithGitCmd(t, l, "codex", "pi")
	registerTokenSkill(t, l, "alpha", 1000, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

	const sentinel = "SECRET_BODY_SENTINEL_259"
	base := time.Now().Add(-2 * time.Hour)
	expired := loadreport.FirstDay(time.Now()).Add(-time.Hour).Format(time.RFC3339)
	valid := base.Add(time.Minute).Format(time.RFC3339)
	dup := base.Add(2 * time.Minute).Format(time.RFC3339)

	sessionFile := filepath.Join(l.Home, ".codex/sessions/demo/mixed.jsonl")
	sessionRaw := strings.Join([]string{
		"{broken-json " + sentinel,
		fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"body":%q}`, expired, sentinel),
		fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"body":%q}`, valid, sentinel),
		fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"body":%q}`, dup, sentinel),
		`{"type":"session_meta","timestamp":"half-line`,
	}, "\n")
	testkit.Write(t, sessionFile, sessionRaw)

	histPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
	if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
		{At: base, Host: p.Codex, IndexTokens: 100, Skills: []p.SkillUsage{{Name: "alpha", Level: p.Indexed, Tokens: 1000}}},
	}); err != nil {
		t.Fatal(err)
	}

	prevMenu := mygo.App.Menu()
	defer mygo.App.SetMenu(prevMenu)

	a := app.Open(l)
	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	defer v.Close()

	// 正常历史：只计首个有效启动一次，不含正文哨兵，会话原文件逐字节不变
	clickAll(t, v, "近 30 天少加载约 900 token")
	requireTexts(t, v, "近 30 天，AI 启动时少加载约 900 token", "近 30 天启动 1 次", "1000 → 100")
	forbidTexts(t, v, sentinel)
	v.Key(0, ui.KeyEscape)
	v.Frame()

	if got, err := os.ReadFile(sessionFile); err != nil || string(got) != sessionRaw {
		t.Fatalf("会话原文件被改写：%v", err)
	}
	for _, f := range []string{histPath, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")} {
		if data, err := os.ReadFile(f); err == nil && strings.Contains(string(data), sentinel) {
			t.Fatalf("%s 泄露会话正文哨兵", f)
		}
	}

	// 历史损坏：同一 App 实例 RecheckExposure 后旧合计立即消失，原损坏字节逐字节不变，不回显损坏正文
	const damaged = "{corrupt-SECRET_HIST_259"
	testkit.Write(t, histPath, damaged)
	a.RecheckExposure()
	v.Frame()
	if hasLoadEntry(v) {
		t.Fatal("同实例刷新发现历史损坏时顶部入口应隐藏")
	}
	openHelpLoadReport(t, v)
	requireTexts(t, v, "用法历史读取失败，当前不显示历史合计。", histPath, "修复后重新扫描")
	forbidTexts(t, v, "约 900 token", "1000 → 100", "近 30 天启动 1 次", "SECRET_HIST_259", sentinel)
	v.Key(0, ui.KeyEscape)
	v.Frame()

	aCorrupt := app.Open(l)
	vCorrupt := ui.NewTester(func() { mainWindow(aCorrupt, l, newWindowState(aCorrupt)) }, 860, 640)
	defer vCorrupt.Close()

	if hasLoadEntry(vCorrupt) {
		t.Fatal("历史损坏时顶部入口应隐藏")
	}
	openHelpLoadReport(t, vCorrupt)
	requireTexts(t, vCorrupt, "用法历史读取失败，当前不显示历史合计。", histPath, "修复后重新扫描")
	forbidTexts(t, vCorrupt, "约 900 token", "1000 → 100", "近 30 天启动 1 次", "SECRET_HIST_259", sentinel)
	vCorrupt.Key(0, ui.KeyEscape)
	vCorrupt.Frame()

	if got, err := os.ReadFile(histPath); err != nil || string(got) != damaged {
		t.Fatalf("损坏历史文件被改写：%v %q", err, string(got))
	}
	// 技能读取不受影响
	if len(aCorrupt.Model().Catalog.Skills) == 0 {
		t.Fatal("历史损坏不应影响技能目录读取")
	}
	aCorrupt.Read(aCorrupt.Model().Catalog.Skills[0].RowID, "")
	if r := aCorrupt.Model().Reader; r == nil || r.Err != nil || !strings.Contains(r.Text, "# alpha") {
		t.Fatalf("历史损坏不应影响技能文件阅读：%+v", r)
	}
	aCorrupt.CloseReader()

	// 历史拒读（权限 000）：旧合计消失，原文件逐字节不变
	if os.Geteuid() != 0 {
		validBytes := `[{"at":"` + base.UTC().Format(time.RFC3339) + `","host":"codex","indexTokens":100,"skills":[{"level":"indexed","name":"alpha","tokens":1000}]}]`
		testkit.Write(t, histPath, validBytes)
		if err := os.Chmod(histPath, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(histPath, 0600)

		aDenied := app.Open(l)
		vDenied := ui.NewTester(func() { mainWindow(aDenied, l, newWindowState(aDenied)) }, 860, 640)
		defer vDenied.Close()

		if hasLoadEntry(vDenied) {
			t.Fatal("历史拒读时顶部入口应隐藏")
		}
		openHelpLoadReport(t, vDenied)
		requireTexts(t, vDenied, "用法历史读取失败，当前不显示历史合计。", histPath)
		forbidTexts(t, vDenied, "约 900 token", "1000 → 100", "近 30 天启动 1 次", sentinel)

		if err := os.Chmod(histPath, 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(histPath); err != nil || string(got) != validBytes {
			t.Fatalf("拒读历史文件被改写：%v", err)
		}
	}
}
