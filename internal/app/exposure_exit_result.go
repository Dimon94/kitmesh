package app

import (
	"errors"
	"fmt"
	"os"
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
	a.recordExitWithdrawal(report, w)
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

func (a *App) recordExitWithdrawal(report *ExposureOutcomeReport, w p.Withdrawal) {
	exit := report.Exit
	separator := string(filepath.Separator)
	matched := make([]bool, len(w.Failed))
	var items []ExitItem
	for _, item := range exit.Items {
		if item.Status == ExitPreserved || item.Kind == ExitOriginal || item.Kind == ExitRegistry || item.Kind == ExitAuthorization {
			items = append(items, item)
			continue
		}
		if slices.Contains(w.Removed, item.Path) {
			item.Status = ExitRemoved
			items = append(items, item)
			continue
		}
		if slices.Contains(w.Missing, item.Path) {
			item.Status = ExitMissing
		}
		found := false
		for i, f := range w.Failed {
			if item.Path == f.Path || strings.HasPrefix(f.Path, item.Path+separator) {
				failure := item
				failure.Status, failure.FailedPath, failure.Reason, failure.RawErr = ExitFailed, f.Path, f.Reason, f.RawErr
				items = append(items, failure)
				matched[i], found = true, true
			}
		}
		if !found {
			items = append(items, item)
		}
	}
	for i, f := range w.Failed {
		if !matched[i] {
			kind := exitIssueKind(f.Path)
			if f.Path == registryFilePath(a.locations) {
				kind = ExitRegistry
			}
			items = append(items, ExitItem{Status: ExitFailed, Kind: kind, Host: a.exitHost(f.Path),
				Path: f.Path, FailedPath: f.Path, Reason: f.Reason, RawErr: f.RawErr, Dir: exit.Disclosure.Original})
		}
		report.Err = errors.Join(report.Err, fmt.Errorf("%s：%s", f.Path, f.Detail()))
	}
	exit.Items = items
	if len(w.NotRun) != 0 && report.Err == nil {
		report.UnlistedErr = errors.New("撤回未完成。请重新检查后选择。")
		report.Err = report.UnlistedErr
	}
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
	report.Exit.RegistryUnknown = report.Exit.Stage == ExitReadback || registry.CommitStateUnknown(err)
	for i := range report.Exit.Items {
		item := &report.Exit.Items[i]
		if item.Kind == ExitRegistry {
			item.Status = ExitFailed
			item.Reason, item.RawErr = registry.ErrorDetails(err)
			var disk *os.PathError
			if errors.As(err, &disk) && !errors.Is(err, os.ErrPermission) {
				item.FailedPath = disk.Path
			}
			return
		}
	}
	report.UnlistedErr = errors.Join(report.UnlistedErr, err)
}

func (a *App) readExitResult(plan *ExposureConfirm, report *ExposureOutcomeReport, scan Scan) {
	exit := report.Exit
	exit.MayRecreate, exit.RemovalAuthorizationMayPersist = exitRisks(exit.Disclosure, plan.exitManaged, scan)
	// 授权随管理记录一起移除，不能用同路径的入口撤回回执代替登记读回。
	if exit.RemovalAuthorizationMayPersist && scan.Blocked == nil {
		for i := range exit.Items {
			if exit.Items[i].Kind == ExitAuthorization {
				exit.Items[i].Status = ExitPreserved
			}
		}
	}
	if exit.Stage != ExitReadback {
		return
	}
	if err := exitRegistryReadback(exit.Disclosure, scan); err != nil {
		a.failExitRegistry(report, err)
	} else {
		for i := range exit.Items {
			item := &exit.Items[i]
			if (item.Kind == ExitRegistry || item.Kind == ExitAuthorization) && item.Status == ExitNotRun {
				item.Status = ExitPreserved
				if exit.Disclosure.Action == ExitRelease {
					item.Status = ExitRemoved
				}
			}
		}
	}
	if scan.Blocked == nil {
		for _, item := range a.exitDiskReadback(exit.Disclosure, exit.managed, scan) {
			report.Err = errors.Join(report.Err, fmt.Errorf("%s：%s", item.Path, item.Reason+item.RawErr))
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
		add := func(kind ExitItemKind, path, reason, raw string) {
			if path != "" {
				failures = append(failures, ExitItem{Kind: kind, Status: ExitFailed, Host: residue.Host, Path: path, FailedPath: path, Reason: reason, RawErr: raw, Dir: d.Original})
			}
		}
		add(ExitEntry, residue.Entry, "重新核对时仍有宿主入口。请检查该位置。", "")
		add(ExitRule, residue.Rule, "重新核对时仍有独占指引。请检查规则文件。", "")
		for _, r := range residue.Rows {
			add(ExitIndex, r.File, fmt.Sprintf("重新核对时第 %d 行仍指向该技能。请检查索引。", r.Row), "")
		}
		for _, g := range residue.Gaps {
			add(exitIssueKind(g.Path), g.Path, g.Reason, g.RawErr)
		}
	}
	return failures
}

func exitRisks(d ExitDisclosure, old p.ManagedSkill, scan Scan) (recreate, authorization bool) {
	if scan.Blocked != nil {
		return true, len(old.SharedLinks) != 0
	}
	for _, c := range scan.Records.Claims {
		if c.ID == d.ID && c.Level != p.Disabled && (d.Action == ExitRelease || slices.Contains(d.Hosts, c.Host)) {
			recreate = true
		}
	}
	for _, m := range scan.Records.Managed {
		if m.ID == d.ID && len(m.SharedLinks) != 0 {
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
	remaining := a.exitDiskReadback(d, exit.managed, scan)
	if err := exitRegistryReadback(d, scan); err != nil {
		message := err.Error()
		if d.Action != ExitRelease && (exit.Stage == ExitWithdraw || exit.Stage == ExitCommit && !exit.RegistryUnknown) {
			message = "停用未完成，本次没有改动登记。请重新选择。"
			if len(remaining) > 0 {
				message = "停用未完成，本次没有改动登记。请查看下方列出的位置，再重新选择。"
			}
		}
		report.RecheckSummary = append(report.RecheckSummary, message)
	}
	for _, item := range remaining {
		report.RecheckSummary = append(report.RecheckSummary, fmt.Sprintf("%s：%s", item.Path, item.Reason+item.RawErr))
	}
	if len(report.RecheckSummary) == 0 {
		report.RecheckSummary = []string{"已读取登记和宿主位置，退出结果一致。"}
	}
}
