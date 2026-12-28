package app

import (
	"time"

	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func (a *App) loadUsage(scan Scan, observe bool) (*loadreport.LoadReport, error) {
	now := a.now()
	history, err := a.loadHistory.Load()
	if err != nil {
		return nil, err
	}
	if observe && scan.Blocked == nil && scan.Records.SchemaVersion != 0 {
		if changes := usageSnapshots(scan, history, now); len(changes) > 0 {
			if err := a.loadHistory.Append(changes); err != nil {
				return nil, err
			}
			history, err = a.loadHistory.Load()
			if err != nil {
				return nil, err
			}
		}
	}
	starts := loadreport.Startups(a.locations.Home, loadreport.FirstDay(now))
	return new(loadreport.MakeLoadReport(starts, history, now)), nil
}

func usageSnapshots(scan Scan, history []p.LoadSnapshot, now time.Time) []p.LoadSnapshot {
	previous := make(map[p.Host]bool)
	for _, snapshot := range history {
		if !snapshot.At.After(now) {
			previous[snapshot.Host] = true
		}
	}
	missing := make(map[p.Host]bool)
	items := make(map[p.Host][]p.SkillUsage)
	for _, loc := range scan.Inventory.Locations {
		if loc.Readback.Target.Claim.Host == "" || loc.Anchor == "" || loc.Expected == p.Unselected || loc.Scope.Workspace != "" {
			continue
		}
		host := loc.Scope.Host
		if loc.Actual != loc.Expected || loc.Expected == p.Indexed &&
			(loc.Readback.Index != p.Verified || loc.Readback.Rule == p.VerificationFailed) {
			missing[host] = true
			continue
		}
		var usage p.SkillUsage
		usage.Level = loc.Actual
		for _, entry := range scan.entries {
			if entry.Original && entry.Dir == loc.Anchor {
				usage.Name = entry.Name
				usage.Tokens = loadreport.StartupTokens(entry.Name, entry.Description)
				break
			}
		}
		if usage.Name == "" {
			missing[host] = true
			continue
		}
		items[host] = append(items[host], usage)
	}
	var snapshots []p.LoadSnapshot
	for _, host := range scan.Inventory.Hosts {
		key := host.Profile.Host
		skills := items[key]
		if missing[key] || len(skills) == 0 && !previous[key] {
			continue
		}
		snapshot := p.LoadSnapshot{At: now, Host: key, Skills: skills}
		if len(skills) != 0 && host.StartupTokens != nil {
			snapshot.IndexTokens = *host.StartupTokens
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots
}
