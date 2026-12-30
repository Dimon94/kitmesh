package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

func (a *App) withdrawExit(plan *ExposureConfirm) *ExposureOutcomeReport {
	scope := plan.exits[0]
	w := a.projector().WithdrawReviewed(scope, plan.Exit.RecordOnly)
	exit := &ExitReport{Disclosure: *plan.Exit, Stage: ExitWithdraw, Items: slices.Clone(plan.Exit.Items), managed: plan.exitManaged}
	report := &ExposureOutcomeReport{Origin: plan.Origin, Kind: plan.Kind, Exit: exit}
	separator := string(filepath.Separator)
	for i := range exit.Items {
		item := &exit.Items[i]
		if item.Status == ExitPreserved || item.Kind == ExitOriginal || item.Kind == ExitRegistry {
			continue
		}
		if slices.Contains(w.Removed, item.Path) {
			item.Status = ExitRemoved
			continue
		}
		if slices.Contains(w.Missing, item.Path) {
			item.Status = ExitMissing
		}
		for _, f := range w.Failed {
			if item.Path == f.Path || strings.HasPrefix(f.Path, item.Path+separator) {
				item.Status, item.Reason = ExitFailed, f.Reason
				break
			}
		}
	}
	for _, f := range w.Failed {
		if !slices.ContainsFunc(exit.Items, func(item ExitItem) bool {
			return item.Status == ExitFailed && (item.Path == f.Path || strings.HasPrefix(f.Path, item.Path+separator))
		}) {
			host := a.exitHost(f.Path)
			kind := exitIssueKind(f.Path)
			if f.Path == registryFilePath(a.locations) {
				kind = ExitRegistry
			}
			exit.Items = append(exit.Items, ExitItem{Status: ExitFailed, Kind: kind, Host: host, Path: f.Path, Reason: f.Reason, Dir: plan.Exit.Original})
		}
		report.Err = errors.Join(report.Err, fmt.Errorf("%s：%s", f.Path, f.Reason))
	}
	if len(w.NotRun) != 0 && report.Err == nil {
		report.Err = errors.New("撤回未完成。请重新检查后选择。")
	}
	if report.Err == nil {
		exit.Stage = ExitCommit
		change := registry.FinishExit(scope, w)
		if plan.Exit.RecordOnly {
			change = registry.FinishRecordOnlyExit(scope, w)
		}
		_, err := a.registry.Commit(change)
		if err != nil && !errors.Is(err, registry.ErrNoChange) {
			a.failExitRegistry(report, err)
		} else {
			exit.Stage = ExitReadback
		}
	}
	for _, t := range scope.Targets {
		report.Outcomes = append(report.Outcomes, ExposureTargetOutcome{
			Target: t, Dir: plan.Exit.Original, ID: scope.ID, Name: plan.SkillName,
			Host: t.Claim.Host, Level: p.Disabled, Err: report.Err,
			SharedReadable: targetHasSharedReader(t), RegistryPath: registryFilePath(a.locations),
			RegistryPending: exit.Stage == ExitCommit, Unverified: true,
		})
	}
	return report
}

func (a *App) exitHost(path string) p.Host {
	for _, route := range hostprofile.Routes(a.locations.Home) {
		if path == route.RulePath || path == route.Root || strings.HasPrefix(path, route.Root+string(filepath.Separator)) {
			return route.Host
		}
	}
	return ""
}

func (a *App) failExitRegistry(report *ExposureOutcomeReport, err error) {
	report.Err = errors.Join(report.Err, err)
	for i := range report.Exit.Items {
		item := &report.Exit.Items[i]
		if item.Kind == ExitRegistry {
			item.Status, item.Reason = ExitFailed, err.Error()
			return
		}
	}
}

func (a *App) readExitResult(plan *ExposureConfirm, report *ExposureOutcomeReport, scan Scan) {
	exit := report.Exit
	exit.MayRecreate, exit.RemovalAuthorizationMayPersist = exitRisks(exit.Disclosure, plan.exitManaged, scan)
	if exit.Stage != ExitReadback {
		return
	}
	if err := exitRegistryReadback(exit.Disclosure, scan); err != nil {
		a.failExitRegistry(report, err)
	} else {
		for i := range exit.Items {
			item := &exit.Items[i]
			if item.Kind == ExitRegistry && item.Status == ExitNotRun {
				item.Status = ExitPreserved
				if exit.Disclosure.Action == ExitRelease {
					item.Status = ExitRemoved
				}
			}
		}
	}
	if scan.Blocked == nil {
		for _, item := range a.exitDiskReadback(exit.Disclosure, exit.managed, scan) {
			report.Err = errors.Join(report.Err, fmt.Errorf("%s：%s", item.Path, item.Reason))
			exit.Items = append(exit.Items, item)
		}
	}
	if report.Err == nil {
		exit.Stage = ExitComplete
	}
	for i := range report.Outcomes {
		report.Outcomes[i].Err = report.Err
		report.Outcomes[i].Unverified = report.Err != nil
	}
}

func exitRegistryReadback(d ExitDisclosure, scan Scan) error {
	if scan.Blocked != nil {
		return scan.Blocked
	}
	managed := slices.ContainsFunc(scan.Records.Managed, func(m p.ManagedSkill) bool { return m.ID == d.ID })
	if d.Action == ExitRelease && !managed &&
		!slices.ContainsFunc(scan.Records.Claims, func(c p.Claim) bool { return c.ID == d.ID }) {
		return nil
	}
	if d.Action != ExitRelease && managed && !slices.ContainsFunc(d.Hosts, func(host p.Host) bool {
		return !slices.ContainsFunc(scan.Records.Claims, func(c p.Claim) bool {
			return c.ID == d.ID && c.Host == host && c.Level == p.Disabled
		})
	}) {
		return nil
	}
	return errors.New("重新读取的登记与本次退出不一致。请检查登记后重新选择。")
}

func (a *App) exitDiskReadback(d ExitDisclosure, m p.ManagedSkill, scan Scan) []ExitItem {
	var failures []ExitItem
	for _, residue := range a.projector().ExitResidue(scan.Records, m) {
		if d.Action != ExitRelease && !slices.Contains(d.Hosts, residue.Host) {
			continue
		}
		add := func(kind ExitItemKind, path, reason string) {
			if path != "" {
				failures = append(failures, ExitItem{Kind: kind, Status: ExitFailed, Host: residue.Host, Path: path, Reason: reason, Dir: d.Original})
			}
		}
		add(ExitEntry, residue.Entry, "重新核对时仍有宿主入口。请检查该位置。")
		add(ExitRule, residue.Rule, "重新核对时仍有独占指引。请检查规则文件。")
		for _, r := range residue.Rows {
			add(ExitIndex, r.File, fmt.Sprintf("重新核对时第 %d 行仍指向该技能。请检查索引。", r.Row))
		}
		for _, g := range residue.Gaps {
			add(exitIssueKind(g.Path), g.Path, g.Reason)
		}
	}
	return failures
}

func exitRisks(d ExitDisclosure, old p.ManagedSkill, scan Scan) (recreate, authorization bool) {
	if scan.Blocked != nil {
		return true, old.Handoff != nil || len(old.SharedLinks) != 0
	}
	for _, c := range scan.Records.Claims {
		if c.ID == d.ID && c.Level != p.Disabled && (d.Action == ExitRelease || slices.Contains(d.Hosts, c.Host)) {
			recreate = true
		}
	}
	for _, m := range scan.Records.Managed {
		if m.ID == d.ID && (m.Handoff != nil || len(m.SharedLinks) != 0) {
			authorization = true
		}
	}
	return recreate, authorization
}

func (a *App) recheckExit(report *ExposureOutcomeReport, scan Scan) {
	exit := *report.Exit
	report.Exit = &exit
	d := exit.Disclosure
	exit.MayRecreate, exit.RemovalAuthorizationMayPersist = exitRisks(d, exit.managed, scan)
	if scan.Blocked != nil {
		report.RecheckSummary = []string{"无法读取登记，当前状态未知：" + scan.Blocked.Error()}
		return
	}
	if err := exitRegistryReadback(d, scan); err != nil {
		report.RecheckSummary = append(report.RecheckSummary, err.Error())
	}
	for _, item := range a.exitDiskReadback(d, exit.managed, scan) {
		report.RecheckSummary = append(report.RecheckSummary, fmt.Sprintf("%s：%s", item.Path, item.Reason))
	}
	if len(report.RecheckSummary) == 0 {
		report.RecheckSummary = []string{"已读取登记和宿主位置，退出结果一致。"}
	}
}
