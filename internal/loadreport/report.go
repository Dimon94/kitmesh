package loadreport

import (
	"slices"
	"time"

	"github.com/Dimon94/kitmesh/internal/personal"
)

var _ personal.MakeLoadReport[Report] = MakeLoadReport

const dayCount = 30

var hosts = []personal.Host{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity}

// HostRow 用该宿主最新有效用法给出每次启动的全部常驻值与实际值。
// Antigravity 读不到启动次数，Startups.Known 为假。
type HostRow struct {
	Host             personal.Host
	Startups         personal.Count
	Baseline, Actual int
}

func (r HostRow) Saved() int { return max(0, r.Baseline-r.Actual) }

type Day struct {
	Day           time.Time
	Saved, Actual int
}

// Report 的 Saved 等于 Days 的少加载之和，Baseline 是计入启动的全部常驻总量。
type Report struct {
	Saved, Baseline int
	Days            []Day
	Hosts           []HostRow
}

// Ratio 在分母或合计为零时为零。
func (r Report) Ratio() float64 {
	if r.Baseline <= 0 || r.Saved <= 0 {
		return 0
	}
	return float64(r.Saved) / float64(r.Baseline)
}

// HasData 为真才展示顶部入口：有正的全部常驻总量，或有有效 Antigravity 行。
func (r Report) HasData() bool {
	return r.Baseline > 0 || slices.ContainsFunc(r.Hosts, func(h HostRow) bool { return h.Host == personal.Antigravity })
}

// FirstDay 是 now 所在本地日历往前 29 天的零点。扫描、历史有效期与每日柱共用。
func FirstDay(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d-(dayCount-1), 0, 0, 0, 0, now.Location())
}

func baseline(s personal.LoadSnapshot) int {
	total := 0
	for _, u := range s.Skills {
		if u.Level != personal.Disabled {
			total += u.Tokens
		}
	}
	return total
}

// actual 为常驻项之和，有按需项时加一次索引估算。
func actual(s personal.LoadSnapshot) int {
	total, indexed := 0, false
	for _, u := range s.Skills {
		switch u.Level {
		case personal.Direct:
			total += u.Tokens
		case personal.Indexed:
			indexed = true
		}
	}
	if indexed {
		total += s.IndexTokens
	}
	return total
}

// MakeLoadReport 按 now 的本地日历计算含今天的 30 天。每次启动只用窗口内该宿主不晚于启动时间的最近一条用法。
func MakeLoadReport(starts []personal.StartupRecord, history []personal.LoadSnapshot, now time.Time) Report {
	loc := now.Location()
	since := FirstDay(now)
	var current []personal.LoadSnapshot
	latest := map[personal.Host]personal.LoadSnapshot{}
	for _, s := range history {
		if s.At.Before(since) || s.At.After(now) {
			continue
		}
		current = append(current, s)
		if l, ok := latest[s.Host]; !ok || !s.At.Before(l.At) {
			latest[s.Host] = s
		}
	}
	report := Report{}
	saved := map[time.Time]int{}
	used := map[time.Time]int{}
	counted := map[personal.Host]int{}
	for _, start := range starts {
		if start.Host == personal.Antigravity || start.At.Before(since) || start.At.After(now) {
			continue
		}
		var snapshot personal.LoadSnapshot
		found := false
		for _, s := range current {
			if s.Host == start.Host && !s.At.After(start.At) && (!found || !s.At.Before(snapshot.At)) {
				snapshot, found = s, true
			}
		}
		if !found {
			continue
		}
		counted[start.Host]++
		report.Baseline += baseline(snapshot)
		y, m, d := start.At.In(loc).Date()
		day := time.Date(y, m, d, 0, 0, 0, 0, loc)
		saved[day] += max(0, baseline(snapshot)-actual(snapshot))
		used[day] += actual(snapshot)
	}
	for _, host := range hosts {
		s, ok := latest[host]
		if !ok {
			continue
		}
		count := personal.Count{Value: counted[host], Known: host != personal.Antigravity}
		report.Hosts = append(report.Hosts, HostRow{Host: host, Startups: count, Baseline: baseline(s), Actual: actual(s)})
	}
	y, m, d := since.Date()
	for i := range dayCount {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, loc)
		report.Days = append(report.Days, Day{Day: day, Saved: saved[day], Actual: used[day]})
		report.Saved += saved[day]
	}
	return report
}
