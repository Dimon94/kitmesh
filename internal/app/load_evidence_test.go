package app_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func usageSource(t *testing.T, l p.Locations, name string, tokens int) string {
	t.Helper()
	dir := filepath.Join(l.Home, "local", name)
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: "+strings.Repeat("x", 4*tokens-len(name)-1)+"\n---\n")
	return dir
}

func loadOriginal(t *testing.T, l p.Locations, name string, tokens int, targets map[p.Host]p.ExposureLevel) {
	t.Helper()
	dir := usageSource(t, l, name, tokens)
	o, err := discovery.OriginalAt(p.CanonicalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	r := registry.New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	item := p.Registration{Original: o, Install: &p.FirstInstall{Root: o.Path, ID: p.SkillID{Source: p.SourceKey(o.Path)}, Slug: name, Targets: targets}}
	if _, err := r.Commit(registry.RegisterOriginals([]p.Registration{item})); err != nil {
		t.Fatal(err)
	}
}

func openedLoad(t *testing.T, a *app.App) loadreport.Report {
	t.Helper()
	m := a.Model()
	if !m.Loaded || m.Blocked != nil || m.Load == nil || m.Load.Err != nil {
		t.Fatalf("启动报表不可用 %v %+v", m.Blocked, m.Load)
	}
	return m.Load.Report
}

func TestLoadEvidenceS23(t *testing.T) {
	l := testkit.New(t)
	// 当前索引缺失，启动时应沿用两宿主最后一次有估算的用法。
	loadOriginal(t, l, "sample", 10, map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Indexed})
	base := time.Now().Add(-2 * time.Hour)
	if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{
		{At: base, Host: p.Claude, IndexTokens: 300, Skills: []p.SkillUsage{
			{Name: "a", Level: p.Direct, Tokens: 400}, {Name: "b", Level: p.Indexed, Tokens: 2000}, {Name: "c", Level: p.ManualOnly, Tokens: 100}, {Name: "d", Level: p.Disabled, Tokens: 999}}},
		{At: base, Host: p.Codex, IndexTokens: 150, Skills: []p.SkillUsage{{Name: "e", Level: p.Indexed, Tokens: 1000}, {Name: "f", Level: p.ManualOnly, Tokens: 250}}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one.jsonl", "two.jsonl"} {
		stamp := base.Add(time.Minute).Format(time.RFC3339)
		testkit.Write(t, filepath.Join(l.Home, ".claude/projects/demo", name), fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":%q}`, stamp))
		testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo", name), fmt.Sprintf(`{"type":"session_meta","payload":{"timestamp":%q}}`, stamp))
	}
	a := app.Open(l)
	r := openedLoad(t, a)
	twice := p.Count{Known: true, Value: 2}
	want := []loadreport.HostRow{{Host: p.Claude, Startups: twice, Baseline: 2500, Actual: 700}, {Host: p.Codex, Startups: twice, Baseline: 1250, Actual: 150}}
	saved, actual := 0, 0
	for _, day := range r.Days {
		saved += day.Saved
		actual += day.Actual
	}
	if !r.HasData() || r.Baseline != 7500 || r.Saved != 5800 || saved != r.Saved || actual != 1700 || fmt.Sprintf("%.0f%%", 100*r.Ratio()) != "77%" || !slices.Equal(r.Hosts, want) {
		t.Fatalf("合计或宿主行错误 %+v", r)
	}
	a.SelectScope(app.Projects)
	a.Search("sample")
	a.RefreshLoadReport()
	if m := a.Model(); m.Query != "sample" || m.Scope != app.Projects || !reflect.DeepEqual(openedLoad(t, a), r) {
		t.Fatal("刷新改变搜索、范围或报表", m.Query, m.Scope, m.Load)
	}
}

func TestLoadEvidenceS24(t *testing.T) {
	l := testkit.New(t)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	first := today.AddDate(0, 0, -29)
	if err := loadreport.NewHistory(l).Append([]p.LoadSnapshot{{At: first, Host: p.Pi, Skills: []p.SkillUsage{{Name: "m", Level: p.ManualOnly, Tokens: 200}}}}); err != nil {
		t.Fatal(err)
	}
	for i, at := range []time.Time{first.Add(-time.Second), first, today} {
		testkit.Write(t, filepath.Join(l.Home, ".pi/agent/sessions/demo", fmt.Sprintf("%d.jsonl", i)), fmt.Sprintf(`{"type":"session","timestamp":%q}
{"type":"message","text":"<available_skills></available_skills>"}`, at.Format(time.RFC3339)))
	}
	r := openedLoad(t, app.Open(l))
	if len(r.Days) != 30 || r.Days[0] != (loadreport.Day{Day: first, Saved: 200}) || r.Days[29] != (loadreport.Day{Day: today, Saved: 200}) || r.Saved != 400 || len(r.Hosts) != 1 || r.Hosts[0].Host != p.Pi || r.Hosts[0].Startups != (p.Count{Known: true, Value: 2}) {
		t.Fatalf("本地日界错误 %+v", r)
	}
}

func TestLoadEvidenceS25Reopen(t *testing.T) {
	l := testkit.New(t)
	loadOriginal(t, l, "demo", 1000, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	base := time.Now().Add(-4 * time.Hour)
	h := loadreport.NewHistory(l)
	if err := h.Append([]p.LoadSnapshot{
		{At: base, Host: p.Codex, IndexTokens: 100, Skills: []p.SkillUsage{{Name: "demo", Level: p.Indexed, Tokens: 1000}}},
		{At: base.Add(time.Hour), Host: p.Codex, Skills: []p.SkillUsage{{Name: "demo", Level: p.Direct, Tokens: 1000}}},
	}); err != nil {
		t.Fatal(err)
	}
	for i, offset := range []time.Duration{-time.Minute, time.Minute, time.Hour + time.Minute} {
		testkit.Write(t, filepath.Join(l.Home, ".codex/sessions/demo", fmt.Sprintf("%d.jsonl", i)), fmt.Sprintf(`{"type":"session_meta","timestamp":%q}`, base.Add(offset).Format(time.RFC3339)))
	}
	for range 2 {
		r := openedLoad(t, app.Open(l))
		want := loadreport.HostRow{Host: p.Codex, Baseline: 1000, Actual: 1000, Startups: p.Count{Known: true, Value: 2}}
		if r.Saved != 900 || r.Baseline != 2000 || !slices.Equal(r.Hosts, []loadreport.HostRow{want}) {
			t.Fatalf("重开后按启动时间取用法错误 %+v", r)
		}
	}
	if history, err := h.Load(); err != nil || len(history) != 2 {
		t.Fatal("重开重复追加用法", history, err)
	}
}

func TestLoadEvidenceS27(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "antigravity")
	dir := usageSource(t, l, "demo", 400)
	a := app.Open(l)
	for _, target := range []struct {
		dir   string
		level p.ExposureLevel
	}{{dir, p.Direct}, {usageSource(t, l, "manual", 600), p.ManualOnly}} {
		a.PreviewSource(target.dir)
		a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Antigravity: target.level})
		a.ConfirmInstall(a.Model().Preview.Review.ID)
		if v := a.Model().Preview; v == nil || v.Err != nil || v.Result == nil || len(v.Result.Readbacks) != 1 || !app.Installed(v.Result.Readbacks[0]) {
			t.Fatalf("合成入口安装未核实：%+v", v)
		}
		a.CancelPreview()
	}
	a.RefreshLoadReport()
	a.InspectSurface(p.SurfaceScope{Host: p.Antigravity})
	r := openedLoad(t, a)
	if !r.HasData() || len(r.Hosts) != 1 || r.Hosts[0].Host != p.Antigravity || r.Hosts[0].Startups.Known || r.Hosts[0].Baseline != 1000 || r.Hosts[0].Actual != 400 || r.Hosts[0].Saved() != 600 || r.Saved != 0 || r.Baseline != 0 || r.Ratio() != 0 || len(r.Days) != 30 {
		t.Fatalf("仅 Antigravity 的报表错误 %+v", r)
	}
	for _, d := range r.Days {
		if d.Saved != 0 || d.Actual != 0 {
			t.Fatal("未知次数计入每日用量", d)
		}
	}
	h := surfaceHost(t, a.Model().Inspection.Report, dir, p.Antigravity)
	if !reflect.DeepEqual(verdicts(h), map[p.Dimension]p.Verdict{p.FirstTurn: p.Unknown, p.OnDemand: p.Unknown, p.Explicit: p.Unknown}) {
		t.Fatal("用法估算改变调用判定", h.Cells)
	}
}
