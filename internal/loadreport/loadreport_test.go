package loadreport_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const sentinel = "SECRET-BODY-SENTINEL"

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func claudeSession(t *testing.T, home, name string, at time.Time) string {
	path := filepath.Join(home, ".claude", "projects", "proj", name+".jsonl")
	testkit.Write(t, path, fmt.Sprintf(
		`{"type":"user","message":"%s","timestamp":"%s"}`+"\n"+
			`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":"%s"}`+"\n",
		sentinel, stamp(at), stamp(at)))
	return path
}

func codexSession(t *testing.T, home, name string, at time.Time) string {
	path := filepath.Join(home, ".codex", "sessions", "2026", "12", "01", name+".jsonl")
	testkit.Write(t, path, fmt.Sprintf(
		`{"type":"session_meta","timestamp":"%s","payload":{"timestamp":"%s","instructions":"%s"}}`+"\n",
		stamp(at.Add(time.Hour)), stamp(at), sentinel))
	return path
}

func piSession(t *testing.T, home, name string, at time.Time) string {
	path := filepath.Join(home, ".pi", "agent", "sessions", "dir", name+".jsonl")
	testkit.Write(t, path, fmt.Sprintf(
		`{"type":"session","timestamp":"%s"}`+"\n"+`{"type":"message","text":"<available_skills>%s</available_skills>"}`+"\n",
		stamp(at), sentinel))
	return path
}

func snapshot(at time.Time, host p.Host, index int, skills ...p.SkillUsage) p.LoadSnapshot {
	slices.SortFunc(skills, func(a, b p.SkillUsage) int { return strings.Compare(a.Name, b.Name) })
	return p.LoadSnapshot{At: at.UTC().Truncate(time.Second), Host: host, IndexTokens: index, Skills: skills}
}

func usage(name string, level p.ExposureLevel, tokens int) p.SkillUsage {
	return p.SkillUsage{Name: name, Level: level, Tokens: tokens}
}

// report 经 History 与 Startups 两个公开入口取数后计算。
func report(t *testing.T, l p.Locations, h *loadreport.History, now time.Time) loadreport.Report {
	t.Helper()
	history, err := h.Load()
	if err != nil {
		t.Fatal(err)
	}
	return loadreport.MakeLoadReport(loadreport.Startups(l.Home, loadreport.FirstDay(now)), history, now)
}

func row(r loadreport.Report, host p.Host) (loadreport.HostRow, bool) {
	i := slices.IndexFunc(r.Hosts, func(h loadreport.HostRow) bool { return h.Host == host })
	if i < 0 {
		return loadreport.HostRow{}, false
	}
	return r.Hosts[i], true
}

func daySum(r loadreport.Report) (saved, actual int) {
	for _, d := range r.Days {
		saved += d.Saved
		actual += d.Actual
	}
	return
}

func TestS23AggregatesHostsAndLevels(t *testing.T) {
	l := testkit.New(t)
	now := time.Now()
	h := loadreport.NewHistory(l)
	base := now.Add(-2 * time.Hour)
	tokens := loadreport.StartupTokens("abc", "defghij")
	if tokens != 3 { // (3 + 1 + 7 + 3) / 4
		t.Fatalf("StartupTokens = %d", tokens)
	}
	if err := h.Append([]p.LoadSnapshot{
		snapshot(base, p.Claude, 300, usage("a", p.Direct, 400), usage("b", p.Indexed, 2000), usage("c", p.ManualOnly, 100), usage("d", p.Disabled, 999)),
		snapshot(base, p.Codex, 150, usage("e", p.Indexed, 1000), usage("f", p.ManualOnly, 250)),
	}); err != nil {
		t.Fatal(err)
	}
	claudeSession(t, l.Home, "c1", base.Add(time.Minute))
	claudeSession(t, l.Home, "c2", base.Add(2*time.Minute))
	codexSession(t, l.Home, "x1", base.Add(time.Minute))
	codexSession(t, l.Home, "x2", base.Add(2*time.Minute))

	r := report(t, l, h, now)
	if r.Baseline != 7500 || r.Saved != 5800 {
		t.Fatalf("baseline %d saved %d", r.Baseline, r.Saved)
	}
	saved, actual := daySum(r)
	if saved != 5800 || actual != 1700 || len(r.Days) != 30 {
		t.Fatalf("days saved %d actual %d len %d", saved, actual, len(r.Days))
	}
	if got := fmt.Sprintf("%.0f%%", r.Ratio()*100); got != "77%" {
		t.Fatalf("ratio %s", got)
	}
	c, _ := row(r, p.Claude)
	x, _ := row(r, p.Codex)
	if c.Baseline != 2500 || c.Actual != 700 || c.Startups != (p.Count{Value: 2, Known: true}) ||
		x.Baseline != 1250 || x.Actual != 150 || x.Startups != (p.Count{Value: 2, Known: true}) || !r.HasData() {
		t.Fatalf("rows %+v", r.Hosts)
	}
}

func TestS24CalendarWindowAndNoNegativeSavings(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, loc)
	first := loadreport.FirstDay(now)
	if want := time.Date(2026, 11, 29, 0, 0, 0, 0, loc); !first.Equal(want) {
		t.Fatalf("first day %v", first)
	}
	history := []p.LoadSnapshot{
		snapshot(first, p.Pi, 0, usage("m", p.ManualOnly, 200)),
		snapshot(first.Add(-time.Hour), p.Claude, 0, usage("a", p.Indexed, 900)),
	}
	starts := []p.StartupRecord{
		{Host: p.Pi, At: first.Add(-time.Second)},
		{Host: p.Pi, At: first},
		{Host: p.Pi, At: now.Add(-time.Minute)},
		{Host: p.Pi, At: now.Add(time.Minute)},
		{Host: p.Claude, At: now.Add(-time.Minute)},
	}
	r := loadreport.MakeLoadReport(starts, history, now)
	if r.Saved != 400 || r.Days[0].Saved != 200 || r.Days[29].Saved != 200 || !r.Days[29].Day.Equal(time.Date(2026, 12, 28, 0, 0, 0, 0, loc)) {
		t.Fatalf("saved %d first %d last %+v", r.Saved, r.Days[0].Saved, r.Days[29])
	}
	pi, _ := row(r, p.Pi)
	if _, ok := row(r, p.Claude); ok || pi.Startups.Value != 2 {
		t.Fatalf("rows %+v", r.Hosts)
	}

	direct := loadreport.MakeLoadReport([]p.StartupRecord{{Host: p.Codex, At: now}},
		[]p.LoadSnapshot{snapshot(now.Add(-time.Hour), p.Codex, 0, usage("a", p.Direct, 300))}, now)
	if direct.Saved != 0 || direct.Baseline != 300 || direct.Ratio() != 0 {
		t.Fatalf("direct %+v", direct)
	}
	over := loadreport.MakeLoadReport(
		[]p.StartupRecord{{Host: p.Codex, At: now}, {Host: p.Pi, At: now}},
		[]p.LoadSnapshot{
			snapshot(now.Add(-time.Hour), p.Codex, 500, usage("a", p.Indexed, 100)),
			snapshot(now.Add(-time.Hour), p.Pi, 0, usage("m", p.ManualOnly, 200)),
		}, now)
	if over.Saved != 200 || over.Days[29].Actual != 500 {
		t.Fatalf("index over baseline must not offset others: %+v", over)
	}
}

func TestS25UsageAtStartupAndAppendDedup(t *testing.T) {
	l := testkit.New(t)
	h := loadreport.NewHistory(l)
	now := time.Now()
	t1, t2 := now.Add(-3*time.Hour), now.Add(-2*time.Hour)
	codexSession(t, l.Home, "before", t1.Add(-time.Minute))
	if err := h.Append([]p.LoadSnapshot{snapshot(t1, p.Codex, 100, usage("a", p.Indexed, 1000))}); err != nil {
		t.Fatal(err)
	}
	codexSession(t, l.Home, "indexed", t1.Add(time.Minute))
	if err := h.Append([]p.LoadSnapshot{snapshot(t2, p.Codex, 100, usage("a", p.Direct, 1000))}); err != nil {
		t.Fatal(err)
	}
	codexSession(t, l.Home, "direct", t2.Add(time.Minute))

	r := report(t, l, h, now)
	c, _ := row(r, p.Codex)
	if r.Saved != 900 || r.Baseline != 2000 || c.Startups.Value != 2 || c.Baseline != 1000 || c.Actual != 1000 {
		t.Fatalf("report %+v", r)
	}

	count := func() int {
		history, err := h.Load()
		if err != nil {
			t.Fatal(err)
		}
		return len(history)
	}
	if err := h.Append([]p.LoadSnapshot{snapshot(now.Add(-time.Hour), p.Codex, 100, usage("a", p.Direct, 1000))}); err != nil || count() != 2 {
		t.Fatalf("same usage appended: %v %d", err, count())
	}
	if err := h.Append([]p.LoadSnapshot{snapshot(now.Add(-time.Hour), p.Codex, 120, usage("a", p.Direct, 1000))}); err != nil || count() != 3 {
		t.Fatalf("index change not appended: %v %d", err, count())
	}

	// 过期 Pi 同值在重见时落一条，只计此后一次启动。
	stale := now.AddDate(0, 0, -40)
	if err := h.Append([]p.LoadSnapshot{snapshot(stale, p.Pi, 0, usage("m", p.ManualOnly, 50))}); err != nil {
		t.Fatal(err)
	}
	seen := now.Add(-30 * time.Minute)
	piSession(t, l.Home, "pi-before", seen.Add(-time.Minute))
	if err := h.Append([]p.LoadSnapshot{snapshot(seen, p.Pi, 0, usage("m", p.ManualOnly, 50))}); err != nil || count() != 5 {
		t.Fatalf("stale same value not re-recorded: %v %d", err, count())
	}
	piSession(t, l.Home, "pi-after", seen.Add(time.Minute))
	pi, _ := row(report(t, l, h, now), p.Pi)
	if pi.Startups.Value != 1 {
		t.Fatalf("pi row %+v", pi)
	}
}

func TestS26LastReleaseWritesEmptyUsage(t *testing.T) {
	l := testkit.New(t)
	h := loadreport.NewHistory(l)
	now := time.Now()
	path := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")

	if err := h.Append(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("history created without usage: %v", err)
	}
	if r := report(t, l, h, now); r.HasData() || len(r.Hosts) != 0 || r.Saved != 0 {
		t.Fatalf("empty report %+v", r)
	}

	if err := h.Append([]p.LoadSnapshot{snapshot(now.Add(-2*time.Hour), p.Claude, 10, usage("a", p.Indexed, 1000))}); err != nil {
		t.Fatal(err)
	}
	released := now.Add(-time.Hour)
	for range 2 {
		if err := h.Append([]p.LoadSnapshot{snapshot(released, p.Claude, 0)}); err != nil {
			t.Fatal(err)
		}
	}
	history, err := h.Load()
	if err != nil || len(history) != 2 || len(history[1].Skills) != 0 || history[1].IndexTokens != 0 {
		t.Fatalf("history %+v %v", history, err)
	}
	claudeSession(t, l.Home, "after", released.Add(time.Minute))
	r := report(t, l, h, now)
	c, _ := row(r, p.Claude)
	if r.Baseline != 0 || r.Saved != 0 || c.Baseline != 0 || c.Actual != 0 || c.Startups.Value != 1 || r.HasData() {
		t.Fatalf("released report %+v", r)
	}
}

func TestS27AntigravityRowWithoutStartups(t *testing.T) {
	now := time.Now()
	history := []p.LoadSnapshot{snapshot(now.Add(-time.Hour), p.Antigravity, 0, usage("a", p.Direct, 400), usage("b", p.ManualOnly, 600))}
	starts := []p.StartupRecord{{Host: p.Antigravity, At: now.Add(-time.Minute)}}
	r := loadreport.MakeLoadReport(starts, history, now)
	a, ok := row(r, p.Antigravity)
	saved, actual := daySum(r)
	if !ok || a.Baseline != 1000 || a.Actual != 400 || a.Saved() != 600 || a.Startups.Known ||
		r.Saved != 0 || r.Baseline != 0 || r.Ratio() != 0 || saved != 0 || actual != 0 || !r.HasData() {
		t.Fatalf("antigravity %+v", r)
	}
	later := now.AddDate(0, 0, 31)
	expired := loadreport.MakeLoadReport(starts, history, later)
	if _, ok := row(expired, p.Antigravity); ok || expired.HasData() {
		t.Fatalf("expired %+v", expired)
	}
}

func TestS28SessionResidueAndCorruptHistory(t *testing.T) {
	l := testkit.New(t)
	h := loadreport.NewHistory(l)
	now := time.Now()
	at := now.Add(-time.Hour)
	if err := h.Append([]p.LoadSnapshot{
		snapshot(at.Add(-time.Hour), p.Claude, 0, usage("a", p.ManualOnly, 10)),
		snapshot(at.Add(-time.Hour), p.Codex, 0, usage("a", p.ManualOnly, 10)),
		snapshot(at.Add(-time.Hour), p.Pi, 0, usage("a", p.ManualOnly, 10)),
	}); err != nil {
		t.Fatal(err)
	}
	initial := fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":"%s"}`, stamp(at))
	files := map[string]string{
		// 损坏行在前，有效行随后，重复启动行不再计数，末尾半行。
		filepath.Join(l.Home, ".claude", "projects", "proj", "a.jsonl"): "{broken\n" +
			fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":false},"timestamp":"%s","body":"%s"}`, stamp(at), sentinel) + "\n" +
			initial + "\n" + initial + "\n" + `{"type":"attachment","attach`,
		// 只有半行，不算启动。
		filepath.Join(l.Home, ".claude", "projects", "proj", "half.jsonl"): initial[:len(initial)-5],
		// 窗口外的启动时间不计。
		filepath.Join(l.Home, ".claude", "projects", "proj", "old.jsonl"): fmt.Sprintf(
			`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true},"timestamp":"%s"}`, stamp(now.AddDate(0, 0, -40))) + "\n",
		filepath.Join(l.Home, ".codex", "sessions", "2026", "x.jsonl"): "not json\n" +
			fmt.Sprintf(`{"type":"session_meta","timestamp":"%s","payload":{"instructions":"%s"}}`, stamp(at), sentinel) + "\n" +
			fmt.Sprintf(`{"type":"session_meta","timestamp":"%s"}`, stamp(at)) + "\n",
		filepath.Join(l.Home, ".pi", "agent", "sessions", "dir", "p.jsonl"): "{\"type\":\"sess\n" +
			fmt.Sprintf(`{"type":"session","timestamp":"%s"}`, stamp(at)) + "\n" +
			fmt.Sprintf(`{"type":"session","timestamp":"%s"}`, stamp(at)) + "\n" +
			`{"type":"message","text":"<available_skills>` + sentinel + `</available_skills>"}` + "\n",
		// 没有技能列表标记的 Pi 会话不算启动。
		filepath.Join(l.Home, ".pi", "agent", "sessions", "dir", "plain.jsonl"): fmt.Sprintf(`{"type":"session","timestamp":"%s"}`, stamp(at)) + "\n",
	}
	for path, text := range files {
		testkit.Write(t, path, text)
	}
	stale := filepath.Join(l.Home, ".codex", "sessions", "2026", "stale.jsonl")
	testkit.Write(t, stale, fmt.Sprintf(`{"type":"session_meta","timestamp":"%s"}`, stamp(at))+"\n")
	old := now.AddDate(0, 0, -40)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	starts := loadreport.Startups(l.Home, loadreport.FirstDay(now))
	counts := map[p.Host]int{}
	for _, s := range starts {
		counts[s.Host]++
	}
	if counts[p.Claude] != 1 || counts[p.Codex] != 1 || counts[p.Pi] != 1 || len(starts) != 3 {
		t.Fatalf("startups %+v", starts)
	}
	for path, text := range files {
		if data, err := os.ReadFile(path); err != nil || string(data) != text {
			t.Fatalf("input changed: %s", path)
		}
	}

	path := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), sentinel) || strings.Contains(fmt.Sprint(loadreport.MakeLoadReport(starts, nil, now)), sentinel) {
		t.Fatal("session body leaked")
	}
	want := fmt.Sprintf(`{"at":"%s","host":"claude","indexTokens":0,"skills":[{"level":"manualOnly","name":"a","tokens":10}]}`,
		at.Add(-time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339))
	if !strings.HasPrefix(string(data), "["+want+",") {
		t.Fatalf("history format %s", data)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("extra files %v", entries)
	}

	corrupt := []byte(`[{"at":"2026-12-01T00:00:00Z","host":"claude"`)
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Load(); err == nil {
		t.Fatal("corrupt history loaded")
	}
	if err := h.Append([]p.LoadSnapshot{snapshot(now, p.Claude, 0)}); err == nil {
		t.Fatal("append over corrupt history")
	}
	if data, _ := os.ReadFile(path); string(data) != string(corrupt) {
		t.Fatal("corrupt history overwritten")
	}

	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, data, 0o000); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, 0o600) })
		_, err := h.Load()
		if os.Geteuid() != 0 {
			assertHistoryPermissionFailure(t, err, path)
		}
	}
}

func TestHistoryAppendPermissionFailureReportsDestination(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("需要可限制的目录写入权限")
	}
	l := testkit.New(t)
	h := loadreport.NewHistory(l)
	now := time.Now()
	if err := h.Append([]p.LoadSnapshot{snapshot(now, p.Codex, 10)}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	path := filepath.Join(dir, "load-history.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	assertHistoryPermissionFailure(t, h.Append([]p.LoadSnapshot{snapshot(now, p.Codex, 20)}), path)
	if after, err := os.ReadFile(path); err != nil || string(before) != string(after) {
		t.Fatalf("写入失败改动了历史：%v", err)
	}
}

func assertHistoryPermissionFailure(t *testing.T, err error, path string) {
	t.Helper()
	var raw *os.PathError
	if !errors.Is(err, os.ErrPermission) || !errors.As(err, &raw) || !strings.Contains(err.Error(), path) ||
		!strings.Contains(err.Error(), "修复后重新扫描") || !strings.HasSuffix(err.Error(), "系统原文："+raw.Error()) {
		t.Errorf("历史错误缺少权限、目标路径、恢复操作或系统原文：%v", err)
	}
}
