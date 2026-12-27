package loadreport

import (
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/go-text/typesetting/segmenter"
)

const dayCount = 30

var reportHosts = [...]p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity}

type LoadReport struct {
	SavedTokens    int
	BaselineTokens int
	Days           []Day
	Hosts          []HostRow
}

type Day struct {
	Day          time.Time
	SavedTokens  int
	ActualTokens int
}

type HostRow struct {
	Host               p.Host
	Startups           *int
	BaselinePerStartup int
	ActualPerStartup   int
}

func (h HostRow) SavedPerStartup() int {
	return max(0, h.BaselinePerStartup-h.ActualPerStartup)
}

func (r LoadReport) Ratio() float64 {
	if r.BaselineTokens == 0 {
		return 0
	}
	return float64(r.SavedTokens) / float64(r.BaselineTokens)
}

func (r LoadReport) HasData() bool {
	if r.BaselineTokens > 0 {
		return true
	}
	for _, row := range r.Hosts {
		if row.Host == p.Antigravity {
			return true
		}
	}
	return false
}

func StartupTokens(name, description string) int {
	var text segmenter.Segmenter
	characters := 1
	for _, field := range []string{name, description} {
		text.Init([]rune(field))
		for graphemes := text.GraphemeIterator(); graphemes.Next(); {
			characters++
		}
	}
	return p.EstimateTokens(characters)
}

// FirstDay 给出刷新窗口的含边界首日。扫描、历史和每日柱共用本地日历。
func FirstDay(now time.Time) time.Time {
	return localDay(now).AddDate(0, 0, 1-dayCount)
}

func localDay(at time.Time) time.Time {
	year, month, day := at.In(time.Local).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.Local)
}

func MakeLoadReport(starts []p.StartupRecord, history []p.LoadSnapshot, now time.Time) LoadReport {
	since := FirstDay(now)
	current := make(map[p.Host][]p.LoadSnapshot)
	for _, snapshot := range history {
		if !snapshot.At.Before(since) && !snapshot.At.After(now) {
			current[snapshot.Host] = append(current[snapshot.Host], snapshot)
		}
	}

	report := LoadReport{Days: make([]Day, dayCount)}
	byDay := make(map[time.Time]*Day, dayCount)
	for i := range report.Days {
		day := &report.Days[i]
		day.Day = since.AddDate(0, 0, i)
		byDay[day.Day] = day
	}

	counted := make(map[p.Host]int)
	for _, start := range starts {
		if start.Host == p.Antigravity || start.At.Before(since) || start.At.After(now) {
			continue
		}
		snapshot, ok := latestSnapshot(current[start.Host], start.Host, start.At)
		if !ok {
			continue
		}
		baseline, actual := startupLoad(snapshot)
		saved := max(0, baseline-actual)
		day := byDay[localDay(start.At)]
		day.ActualTokens += actual
		day.SavedTokens += saved
		report.BaselineTokens += baseline
		report.SavedTokens += saved
		counted[start.Host]++
	}

	for _, host := range reportHosts {
		snapshot, ok := latestSnapshot(current[host], host, now)
		if !ok {
			continue
		}
		baseline, actual := startupLoad(snapshot)
		row := HostRow{Host: host, BaselinePerStartup: baseline, ActualPerStartup: actual}
		if host != p.Antigravity {
			row.Startups = new(counted[host])
		}
		report.Hosts = append(report.Hosts, row)
	}
	return report
}

func latestSnapshot(history []p.LoadSnapshot, host p.Host, through time.Time) (p.LoadSnapshot, bool) {
	var latest p.LoadSnapshot
	found := false
	for _, snapshot := range history {
		if snapshot.Host == host && !snapshot.At.After(through) && (!found || !snapshot.At.Before(latest.At)) {
			latest, found = snapshot, true
		}
	}
	return latest, found
}

func startupLoad(snapshot p.LoadSnapshot) (baseline, actual int) {
	hasIndex := false
	for _, skill := range snapshot.Skills {
		if skill.Level == p.Disabled {
			continue
		}
		baseline += skill.Tokens
		switch skill.Level {
		case p.Direct:
			actual += skill.Tokens
		case p.Indexed:
			hasIndex = true
		}
	}
	if hasIndex {
		actual += snapshot.IndexTokens
	}
	return baseline, actual
}
