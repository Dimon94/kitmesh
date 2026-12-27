package loadreport_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestLoadReportS23(t *testing.T) {
	now := referenceTime()
	home := t.TempDir()
	store := loadreport.New(filepath.Join(home, "data"))
	seen := now.AddDate(0, 0, -8)
	must(t, store.Append([]p.LoadSnapshot{
		{At: seen, Host: p.Claude, IndexTokens: 300, Skills: []p.SkillUsage{
			{Name: "manual", Level: p.ManualOnly, Tokens: 100},
			{Name: "indexed", Level: p.Indexed, Tokens: 1500},
			{Name: "direct", Level: p.Direct, Tokens: 400},
			{Name: "disabled", Level: p.Disabled, Tokens: 999},
			{Name: "another-indexed", Level: p.Indexed, Tokens: 500},
		}},
		{At: seen, Host: p.Codex, IndexTokens: 150, Skills: []p.SkillUsage{
			{Name: "indexed", Level: p.Indexed, Tokens: 1000},
			{Name: "manual", Level: p.ManualOnly, Tokens: 250},
		}},
	}))
	for i, offset := range []int{-4, -3} {
		at := now.AddDate(0, 0, offset)
		write(t, home, fmt.Sprintf(".claude/projects/project/c%d.jsonl", i), startupLine(p.Claude, at))
		line := startupLine(p.Codex, at)
		if i == 1 {
			line = fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{}}`, at.Format(time.RFC3339))
		}
		write(t, home, fmt.Sprintf(".codex/sessions/2025/01/01/c%d.jsonl", i), line)
	}
	history := read(t, store)
	r := loadreport.MakeLoadReport(loadreport.Startups(home, loadreport.FirstDay(now)), history, now)
	if r.BaselineTokens != 7500 || r.SavedTokens != 5800 || r.Ratio() != 5800.0/7500 || !r.HasData() {
		t.Fatalf("S23 总量 = %d，少加载 = %d，比例 = %f", r.BaselineTokens, r.SavedTokens, r.Ratio())
	}
	actual, saved := 0, 0
	for _, day := range r.Days {
		actual += day.ActualTokens
		saved += day.SavedTokens
	}
	if actual != 1700 || saved != 5800 || len(r.Days) != 30 || len(r.Hosts) != 2 {
		t.Fatalf("S23 每日及宿主合计不符，实际 = %d，少加载 = %d", actual, saved)
	}
	checkRow(t, r.Hosts[0], p.Claude, 2, 2500, 700, 1800)
	checkRow(t, r.Hosts[1], p.Codex, 2, 1250, 150, 1100)
	if got := history[0].Skills; got[0].Name != "another-indexed" || got[4].Name != "manual" {
		t.Fatal("读回的技能未按名称排列")
	}
	if got := loadreport.StartupTokens("技能", "abcde"); got != 2 {
		t.Fatalf("技能启动估算 = %d，期望 2", got)
	}
	if got := loadreport.StartupTokens("e\u0301", "中文"); got != 1 {
		t.Fatalf("组合字符的启动估算 = %d，期望 1", got)
	}
}

func TestLoadReportS24(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	must(t, err)
	previous := time.Local
	time.Local = location
	t.Cleanup(func() { time.Local = previous })
	now := time.Date(2025, 3, 20, 14, 0, 0, 0, time.UTC)
	first := time.Date(2025, 2, 19, 0, 0, 0, 0, location)
	last := time.Date(2025, 3, 20, 0, 0, 0, 0, location)
	if got := loadreport.FirstDay(now); !got.Equal(first) {
		t.Fatalf("S24 首日 = %v，期望 %v", got, first)
	}
	before := first.Add(-time.Second)
	home := t.TempDir()
	store := loadreport.New(filepath.Join(home, "data"))
	must(t, store.Append([]p.LoadSnapshot{
		snapshot(before, p.Claude, p.ManualOnly, 500, 0),
		snapshot(first, p.Pi, p.ManualOnly, 200, 0),
		snapshot(now.Add(time.Second), p.Pi, p.ManualOnly, 900, 0),
	}))
	for i, at := range []time.Time{before, first, now, now.Add(time.Second)} {
		write(t, home, fmt.Sprintf(".pi/agent/sessions/project/s%d.jsonl", i), startupLine(p.Pi, at))
	}
	write(t, home, ".claude/projects/project/s.jsonl", startupLine(p.Claude, first))
	r := loadreport.MakeLoadReport(loadreport.Startups(home, first), read(t, store), now)
	if len(r.Days) != 30 || !r.Days[0].Day.Equal(first) || !r.Days[29].Day.Equal(last) ||
		r.Days[0].SavedTokens != 200 || r.Days[29].SavedTokens != 200 ||
		r.SavedTokens != 400 || r.BaselineTokens != 400 || len(r.Hosts) != 1 {
		t.Fatalf("S24 跨夏令时的自然日结果不符，少加载 = %d", r.SavedTokens)
	}
	checkRow(t, r.Hosts[0], p.Pi, 2, 200, 0, 200)

	over := loadreport.MakeLoadReport(
		[]p.StartupRecord{{Host: p.Pi, At: now}, {Host: p.Codex, At: now}},
		[]p.LoadSnapshot{
			snapshot(first, p.Pi, p.Indexed, 100, 500),
			snapshot(first, p.Codex, p.Direct, 40, 20),
		}, now)
	if over.SavedTokens != 0 || over.Ratio() != 0 || over.BaselineTokens != 140 || over.Days[29].ActualTokens != 540 {
		t.Fatal("索引超出基线或常驻的实际加载不符")
	}
	checkRow(t, over.Hosts[0], p.Codex, 1, 40, 40, 0)
	checkRow(t, over.Hosts[1], p.Pi, 1, 100, 500, 0)
}

func TestLoadReportS25(t *testing.T) {
	now := referenceTime()
	first := now.AddDate(0, 0, -8)
	switched := now.AddDate(0, 0, -4)
	dir := t.TempDir()
	store := loadreport.New(dir)
	indexed := snapshot(first, p.Claude, p.Indexed, 1000, 100)
	direct := snapshot(switched, p.Claude, p.Direct, 1000, 0)
	must(t, store.Append([]p.LoadSnapshot{direct, indexed}))
	duplicate := indexed
	duplicate.At = first.Add(time.Hour)
	must(t, store.Append([]p.LoadSnapshot{duplicate}))
	r := loadreport.MakeLoadReport([]p.StartupRecord{
		{Host: p.Claude, At: first.Add(-time.Second)},
		{Host: p.Claude, At: switched},
		{Host: p.Claude, At: first.Add(time.Second)},
	}, read(t, store), now)
	if r.BaselineTokens != 2000 || r.SavedTokens != 900 || len(r.Hosts) != 1 {
		t.Fatal("S25 每次启动应使用当时的用法")
	}
	checkRow(t, r.Hosts[0], p.Claude, 2, 1000, 1000, 0)
	if history := read(t, store); len(history) != 2 {
		t.Fatalf("S25 较晚落盘的未来记录干扰去重，得到 %d 条", len(history))
	}

	direct.At, direct.IndexTokens = now, 5
	earlier := now.AddDate(0, 0, -35)
	observed := now.Add(-time.Hour)
	must(t, store.Append([]p.LoadSnapshot{
		direct,
		snapshot(earlier, p.Pi, p.Indexed, 1000, 100),
		snapshot(observed, p.Pi, p.Indexed, 1000, 100),
		snapshot(now, p.Pi, p.Indexed, 1000, 100),
	}))
	history := read(t, loadreport.New(dir))
	if len(history) != 5 || history[2].IndexTokens != 5 || !history[4].At.Equal(observed) {
		t.Fatal("S25 索引变化或过期再见的落盘记录不符")
	}
	r = loadreport.MakeLoadReport([]p.StartupRecord{
		{Host: p.Pi, At: observed.Add(-time.Second)}, {Host: p.Pi, At: now},
	}, history, now)
	if r.SavedTokens != 900 || r.BaselineTokens != 1000 {
		t.Fatal("S25 过期再见不应回填")
	}
	checkRow(t, r.Hosts[1], p.Pi, 1, 1000, 100, 900)
}

func TestLoadReportS26(t *testing.T) {
	now := referenceTime()
	before := now.Add(-time.Hour)
	dir := filepath.Join(t.TempDir(), "data")
	store := loadreport.New(dir)
	path := filepath.Join(dir, "load-history.json")
	must(t, store.Append([]p.LoadSnapshot{{Host: p.Claude, At: before}}))
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("S26 从未管理的宿主不应创建历史文件")
	}
	if r := loadreport.MakeLoadReport(nil, read(t, store), now); r.HasData() || len(r.Hosts) != 0 {
		t.Fatal("S26 无历史时应为空态")
	}
	must(t, store.Append([]p.LoadSnapshot{snapshot(before, p.Claude, p.Indexed, 1000, 10)}))
	// 登记受限时，调用者不提交用法观测。
	must(t, store.Append(nil))
	if history := read(t, store); len(history) != 1 || len(history[0].Skills) != 1 {
		t.Fatal("S26 未提交退出时原档应保留")
	}
	exited := now.Add(-time.Minute)
	must(t, store.Append([]p.LoadSnapshot{
		{Host: p.Claude, At: exited, IndexTokens: 10},
		{Host: p.Claude, At: now},
	}))
	history := read(t, loadreport.New(dir))
	if len(history) != 2 || !history[1].At.Equal(exited) || history[1].Skills == nil ||
		len(history[1].Skills) != 0 || history[1].IndexTokens != 0 {
		t.Fatal("S26 最后一项解除应只追加一次空技能和零索引")
	}
	r := loadreport.MakeLoadReport([]p.StartupRecord{{Host: p.Claude, At: now}}, history, now)
	if r.SavedTokens != 0 || r.BaselineTokens != 0 || r.HasData() || len(r.Hosts) != 1 {
		t.Fatal("S26 解除后启动不应复用旧用法")
	}
	checkRow(t, r.Hosts[0], p.Claude, 1, 0, 0, 0)
}

func TestLoadReportS27(t *testing.T) {
	now := referenceTime()
	history := []p.LoadSnapshot{{At: now.Add(-time.Hour), Host: p.Antigravity, Skills: []p.SkillUsage{
		{Name: "one", Level: p.Direct, Tokens: 400}, {Name: "two", Level: p.ManualOnly, Tokens: 600},
	}}}
	starts := []p.StartupRecord{{Host: p.Antigravity, At: now}}
	r := loadreport.MakeLoadReport(starts, history, now)
	if !r.HasData() || len(r.Hosts) != 1 || r.BaselineTokens != 0 || r.SavedTokens != 0 || r.Ratio() != 0 {
		t.Fatal("S27 只有 Antigravity 也应展示，其用法不进入合计")
	}
	row := r.Hosts[0]
	if row.Host != p.Antigravity || row.Startups != nil ||
		row.BaselinePerStartup != 1000 || row.ActualPerStartup != 400 || row.SavedPerStartup() != 600 {
		t.Fatal("S27 Antigravity 的每次差额和未知次数不符")
	}
	for _, day := range r.Days {
		if day.SavedTokens != 0 || day.ActualTokens != 0 {
			t.Fatal("S27 Antigravity 不计入每日数值")
		}
	}
	r = loadreport.MakeLoadReport(starts, history, now.AddDate(0, 0, 30))
	if r.HasData() || len(r.Hosts) != 0 {
		t.Fatal("S27 过期的 Antigravity 行应消失")
	}
}

func TestLoadReportS28(t *testing.T) {
	const secret = "S28-FIXTURE-PRIVATE-TEXT"
	now := referenceTime()
	first := now.Add(-2 * time.Hour)
	later := first.Add(time.Hour)
	old := now.AddDate(0, 0, -32)
	home := t.TempDir()
	files := map[string]string{}
	for _, fixture := range []struct {
		host p.Host
		dir  string
	}{
		{p.Claude, ".claude/projects/project"},
		{p.Codex, ".codex/sessions/year/month/day"},
		{p.Pi, ".pi/agent/sessions/project"},
	} {
		event := startupLine(fixture.host, first)
		duplicate := startupLine(fixture.host, later)
		if fixture.host == p.Pi {
			event = fmt.Sprintf(
				`{"type":"session","timestamp":%q}`+"\n"+`{"type":"message","timestamp":123,"text":"<available_skills>"}`,
				first.Format(time.RFC3339Nano))
			duplicate = fmt.Sprintf(`{"type":"session","timestamp":%q}`, later.Format(time.RFC3339Nano))
		}
		files[fixture.dir+"/good.jsonl"] = "{broken\n" +
			fmt.Sprintf("{\"type\":\"message\",\"text\":%q}\n", secret) +
			event + "\n" + duplicate + "\n" + event[:len(event)-1]
		files[fixture.dir+"/partial.jsonl"] = event[:len(event)-1]
		files[fixture.dir+"/old.jsonl"] = startupLine(fixture.host, old)
	}
	files[".pi/agent/sessions/project/no-marker.jsonl"] = fmt.Sprintf(
		`{"type":"session","timestamp":%q}`+"\n"+`{"text":"<available_skills>"`, first.Format(time.RFC3339Nano))
	files[".pi/agent/sessions/project/marker-only.jsonl"] = `{"type":"message","text":"<available_skills>"}`
	files["data/registry.json"] = "{}"
	files["data/audit-history.json"] = "{}"
	for path, content := range files {
		write(t, home, path, content)
	}
	starts := loadreport.Startups(home, loadreport.FirstDay(now))
	if len(starts) != 3 {
		t.Fatalf("S28 启动次数 = %d，期望 3", len(starts))
	}
	for _, host := range []p.Host{p.Claude, p.Codex, p.Pi} {
		if !slices.ContainsFunc(starts, func(s p.StartupRecord) bool { return s.Host == host && s.At.Equal(first) }) {
			t.Fatalf("S28 %s 未取到首个有效启动时间", host)
		}
	}

	dir := filepath.Join(home, "data")
	path := filepath.Join(dir, "load-history.json")
	legacy := fmt.Sprintf(`[{"at":%q,"host":"claude","indexTokens":0,"skills":[{"name":"alpha","level":"direct","tokens":100}]}]`,
		first.Add(-time.Hour).UTC().Format(time.RFC3339))
	write(t, dir, "load-history.json", legacy)
	store := loadreport.New(dir)
	must(t, store.Append([]p.LoadSnapshot{snapshot(first, p.Codex, p.Indexed, 1000, 150)}))
	r := loadreport.MakeLoadReport(starts, read(t, store), now)
	if !r.HasData() || r.BaselineTokens != 1100 || r.SavedTokens != 850 {
		t.Fatal("S28 原用法格式未能用于真实统计入口")
	}
	persisted, err := os.ReadFile(path)
	must(t, err)
	if bytes.Contains(persisted, []byte(secret)) {
		t.Fatal("S28 合成正文出现在历史中")
	}
	var records []struct {
		At     string
		Host   p.Host
		Index  int `json:"indexTokens"`
		Skills []p.SkillUsage
	}
	decoder := json.NewDecoder(bytes.NewReader(persisted))
	decoder.DisallowUnknownFields()
	must(t, decoder.Decode(&records))
	if len(records) != 2 || records[1].At != first.UTC().Format(time.RFC3339) {
		t.Fatal("S28 历史的原时间格式或记录数有误")
	}
	for path, content := range files {
		got, err := os.ReadFile(filepath.Join(home, path))
		must(t, err)
		if string(got) != content {
			t.Fatalf("S28 样本文件经统计后变化 %s", path)
		}
	}

	for _, corrupt := range []string{
		`[{"` + secret,
		fmt.Sprintf(`[{"at":%q,"host":"claude","skills":[]}]`, first.UTC().Format(time.RFC3339)),
		`null`,
	} {
		write(t, dir, "load-history.json", corrupt)
		if history, err := store.Load(); history != nil || !errors.Is(err, loadreport.ErrInvalidHistory) ||
			bytes.Contains([]byte(err.Error()), []byte(secret)) {
			t.Fatal("S28 损坏历史须失败，错误不得包含原文")
		}
		if err := store.Append([]p.LoadSnapshot{snapshot(now, p.Pi, p.Direct, 50, 0)}); !errors.Is(err, loadreport.ErrInvalidHistory) {
			t.Fatal("S28 追加遇到损坏历史须失败")
		}
		got, err := os.ReadFile(path)
		must(t, err)
		if string(got) != corrupt {
			t.Fatal("S28 损坏历史的原字节有变化")
		}
	}

	unreadable := filepath.Join(home, "unreadable")
	must(t, os.MkdirAll(filepath.Join(unreadable, "load-history.json"), 0o700))
	write(t, unreadable, "load-history.json/original", secret)
	store = loadreport.New(unreadable)
	if history, err := store.Load(); err == nil || history != nil {
		t.Fatal("S28 不可读历史须失败")
	}
	if err := store.Append([]p.LoadSnapshot{snapshot(now, p.Pi, p.Direct, 50, 0)}); err == nil {
		t.Fatal("S28 不可读历史不能覆盖")
	}
	got, err := os.ReadFile(filepath.Join(unreadable, "load-history.json/original"))
	must(t, err)
	if string(got) != secret {
		t.Fatal("S28 不可读历史原件有变化")
	}
}

func referenceTime() time.Time {
	return time.Date(2025, 6, 14, 16, 0, 0, 0, time.Local)
}

func snapshot(at time.Time, host p.Host, level p.ExposureLevel, tokens, index int) p.LoadSnapshot {
	return p.LoadSnapshot{At: at, Host: host, IndexTokens: index,
		Skills: []p.SkillUsage{{Name: "alpha", Level: level, Tokens: tokens}}}
}

func startupLine(host p.Host, at time.Time) string {
	stamp := at.Format(time.RFC3339Nano)
	switch host {
	case p.Claude:
		return fmt.Sprintf(`{"type":"attachment","timestamp":%q,"attachment":{"type":"skill_listing","isInitial":true}}`, stamp)
	case p.Codex:
		return fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"timestamp":%q}}`, at.Add(time.Minute).Format(time.RFC3339Nano), stamp)
	case p.Pi:
		return fmt.Sprintf(`{"type":"session","timestamp":%q}`+"\n"+`{"type":"message","text":"<available_skills>"}`, stamp)
	}
	panic("没有该宿主的启动样本")
}

func checkRow(t *testing.T, row loadreport.HostRow, host p.Host, starts, baseline, actual, saved int) {
	t.Helper()
	want := loadreport.HostRow{Host: host, Startups: &starts, BaselinePerStartup: baseline, ActualPerStartup: actual}
	if !reflect.DeepEqual(row, want) || row.SavedPerStartup() != saved {
		t.Fatalf("%s 宿主行不符，得到 %+v，期望 %+v", host, row, want)
	}
}

func read(t *testing.T, store *loadreport.LoadHistory) []p.LoadSnapshot {
	t.Helper()
	history, err := store.Load()
	must(t, err)
	return history
}

func write(t *testing.T, root, path, text string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(path))
	must(t, os.MkdirAll(filepath.Dir(target), 0o700))
	must(t, os.WriteFile(target, []byte(text), 0o600))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
