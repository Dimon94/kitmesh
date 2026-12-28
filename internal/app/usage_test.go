package app_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestSurfaceStartupS23ToS28(t *testing.T) {
	now := time.Now()
	prior := now.AddDate(0, 0, -4)
	start := prior.Add(time.Minute)
	t.Run("S23", func(t *testing.T) {
		l := testkit.New(t)
		store := loadreport.New(support(l))
		if err := store.Append([]p.LoadSnapshot{
			{At: prior, Host: p.Claude, IndexTokens: 300, Skills: []p.SkillUsage{
				{Name: "direct", Level: p.Direct, Tokens: 400}, {Name: "indexed", Level: p.Indexed, Tokens: 2000},
				{Name: "manual", Level: p.ManualOnly, Tokens: 100}, {Name: "off", Level: p.Disabled, Tokens: 999},
			}},
			{At: prior, Host: p.Codex, IndexTokens: 150, Skills: []p.SkillUsage{
				{Name: "indexed", Level: p.Indexed, Tokens: 1000}, {Name: "manual", Level: p.ManualOnly, Tokens: 250},
			}},
		}); err != nil {
			t.Fatal(err)
		}
		for _, host := range []p.Host{p.Claude, p.Codex} {
			writeStartup(t, l, host, "one", start)
			writeStartup(t, l, host, "two", start.Add(time.Minute))
		}
		a := app.Open(l)
		a.Search("保持此查询")
		a.Rescan()
		m := a.Model()
		r := m.LoadReport
		if r == nil || r.SavedTokens != 5800 || r.BaselineTokens != 7500 || len(r.Hosts) != 2 || m.Query != "保持此查询" {
			t.Fatalf("S23：%+v %q", r, m.Query)
		}
		t.Log("启动 Model 合计 7500 → 1700，少加载 5800，两个宿主，搜索保留")
	})
	t.Run("S24", func(t *testing.T) {
		l := testkit.New(t)
		first := loadreport.FirstDay(now)
		today := first.AddDate(0, 0, 29)
		seedUsage(t, l, p.Pi, p.ManualOnly, 200, 0, first)
		writeStartup(t, l, p.Pi, "before", first.Add(-time.Second))
		writeStartup(t, l, p.Pi, "first", first)
		writeStartup(t, l, p.Pi, "today", today)
		r := app.Open(l).Model().LoadReport
		if r == nil || len(r.Days) != 30 || r.SavedTokens != 400 ||
			r.Days[0].SavedTokens != 200 || r.Days[29].SavedTokens != 200 {
			t.Fatal(r)
		}
		t.Log("启动 Model 30 个本地日历日，首末各 200")
	})
	t.Run("S25", func(t *testing.T) {
		l := testkit.New(t)
		change := now.AddDate(0, 0, -1)
		seedUsage(t, l, p.Codex, p.Indexed, 1000, 100, prior)
		seedUsage(t, l, p.Codex, p.Direct, 1000, 0, change)
		writeStartup(t, l, p.Codex, "too-early", prior.Add(-time.Second))
		writeStartup(t, l, p.Codex, "before", start)
		writeStartup(t, l, p.Codex, "after", change.Add(time.Minute))
		for range 2 {
			r := app.Open(l).Model().LoadReport
			if r == nil || r.SavedTokens != 900 || r.BaselineTokens != 2000 ||
				len(r.Hosts) != 1 || *r.Hosts[0].Startups != 2 {
				t.Fatal(r)
			}
		}
		t.Log("两次打开都只计按需与常驻当时的两次启动，少加载 900")
	})
	t.Run("S26", func(t *testing.T) {
		l := testkit.New(t)
		path := filepath.Join(support(l), "load-history.json")
		app.Open(l)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("空环境出现历史", err)
		}
		seedUsage(t, l, p.Claude, p.Indexed, 1000, 10, prior)
		before := readFile(t, path)
		record := filepath.Join(support(l), "registry.json")
		testkit.Write(t, record, "损坏登记")
		a := app.Open(l)
		if a.Model().Blocked == nil || !bytes.Equal(before, readFile(t, path)) {
			t.Fatal("受限登记制造了空用法")
		}
		writeJSON(t, record, registration(3))
		a.Rescan()
		if !bytes.Equal(before, readFile(t, path)) {
			t.Fatal("只读重查写入了历史")
		}
		app.Open(l)
		store := loadreport.New(support(l))
		history, err := store.Load()
		if err != nil || len(history) != 2 || len(history[1].Skills) != 0 || history[1].IndexTokens != 0 {
			t.Fatalf("S26 可核实为空的许可范围：%+v %v", history, err)
		}
		writeStartup(t, l, p.Claude, "after-release", history[1].At)
		r := app.Open(l).Model().LoadReport
		if r == nil || r.SavedTokens != 0 || r.BaselineTokens != 0 || r.Hosts[0].ActualPerStartup != 0 {
			t.Fatal(r)
		}
		t.Log("空历史零文件，受限/只读重查零追加，重启确认空用法后新启动为零")
	})
	t.Run("S27S28", func(t *testing.T) {
		l := testkit.New(t)
		seedUsage(t, l, p.Antigravity, p.ManualOnly, 600, 0, prior)
		testkit.Write(t, filepath.Join(l.Home, ".claude/skills/readable/SKILL.md"), skill("readable"))
		a := app.Open(l)
		r := a.Model().LoadReport
		if r == nil || !r.HasData() || r.SavedTokens != 0 || r.Hosts[0].Startups != nil ||
			r.Hosts[0].SavedPerStartup() != 600 {
			t.Fatal(r)
		}
		path := filepath.Join(support(l), "load-history.json")
		testkit.Write(t, path, "无效历史")
		a.Rescan()
		a.Search("readable")
		m := a.Model()
		if m.LoadReport != nil || m.LoadReportError == nil || string(readFile(t, path)) != "无效历史" || m.Library.Count != 1 {
			t.Fatalf("S28：%+v %v", m.LoadReport, m.LoadReportError)
		}
		a.Read(m.Library.Groups[0].Rows[0].RowID, "")
		if r := a.Model().Reader; r.Err != nil || r.Text != skill("readable") {
			t.Fatal(r)
		}
		t.Log("S27 Antigravity 仅预计每次 600，次数 Unknown。S28 损坏撤下旧报表，技能仍可读")
	})
}

func seedUsage(t *testing.T, l p.Locations, host p.Host, level p.ExposureLevel, tokens, index int, at time.Time) {
	t.Helper()
	store := loadreport.New(support(l))
	if err := store.Append([]p.LoadSnapshot{{
		At: at, Host: host, IndexTokens: index, Skills: []p.SkillUsage{{Name: "alpha", Level: level, Tokens: tokens}},
	}}); err != nil {
		t.Fatal(err)
	}
}

func writeStartup(t *testing.T, l p.Locations, host p.Host, name string, at time.Time) {
	t.Helper()
	stamp := at.Format(time.RFC3339Nano)
	dir, row := "", ""
	switch host {
	case p.Claude:
		dir = ".claude/projects/test"
		row = fmt.Sprintf(`{"type":"attachment","timestamp":%q,"attachment":{"type":"skill_listing","isInitial":true}}`, stamp)
	case p.Codex:
		dir = ".codex/sessions/test"
		row = fmt.Sprintf(`{"type":"session_meta","payload":{"timestamp":%q}}`, stamp)
	case p.Pi:
		dir = ".pi/agent/sessions/test"
		row = fmt.Sprintf(`{"type":"session","timestamp":%q}`, stamp) + "\n" + `{"type":"message","text":"<available_skills>"}`
	}
	testkit.Write(t, filepath.Join(l.Home, dir, name+".jsonl"), strings.TrimSpace(row)+"\n")
}
