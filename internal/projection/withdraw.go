package projection

import (
	"errors"
	"maps"
	"os"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type exitPlan struct {
	hosts     map[p.Host]exitHost
	sources   map[p.SkillID]p.Entry
	preserved map[string]os.FileInfo
}

type exitHost struct {
	index   IndexPlan
	entry   map[string]entryDisk
	readers map[string][]readerFact
}

func (s *Projection) validateExit(plan *surfacePlan, catalog p.Catalog, scan p.ScanResult, origins *sources) error {
	scope := plan.impact.Exit
	if scope.RegistryOnly != nil {
		return s.validateRegistryOnly(plan, catalog, scan, new(withdrawalResult(*scope)))
	}
	if scope.Operation == p.ReleaseManagement {
		for _, m := range scope.Managed {
			if err := s.checkUnclaimed(m, scope.Targets, plan.records, scan); err != nil {
				return err
			}
		}
	}
	for _, host := range slices.Sorted(maps.Keys(plan.exit.hosts)) {
		if err := s.validateExitHost(plan, host, catalog, scan, origins); err != nil {
			return err
		}
	}
	return nil
}

func (s *Projection) validateExitHost(plan *surfacePlan, host p.Host, catalog p.Catalog, scan p.ScanResult, origins *sources) error {
	h := plan.exit.hosts[host]
	for _, t := range plan.impact.Exit.Targets {
		if t.Claim.Host != host {
			continue
		}
		source, err := origins.entry(t.Original, t.Root, t.Claim.ID)
		if err != nil {
			return err
		}
		if !sameSource(source, plan.exit.sources[t.Claim.ID]) {
			return changedEntry(string(source.Dir))
		}
		_, readers, err := s.surfaceReaders(t, source.Name, scan, catalog)
		if err != nil {
			return err
		}
		// 已确认且已撤的同批宿主入口不再属于保留项。
		check := func(items []readerFact) []readerFact {
			return slices.DeleteFunc(slices.Clone(items), func(item readerFact) bool {
				return slices.ContainsFunc(plan.impact.Exit.Withdraw, func(a p.ExitArtifact) bool {
					return a.Kind == p.ExitEntry && a.Path == item.entry.AsFound
				})
			})
		}
		if !sameReaderFacts(check(h.readers[t.Path]), check(readers)) {
			return changedEntry(t.Path)
		}
		if err := s.inspectTarget(t); err != nil {
			return err
		}
		disk, err := readEntryDisk(t.Path)
		if err != nil {
			return err
		}
		if !disk.equal(h.entry[t.Path]) {
			return changedEntry(t.Path)
		}
	}
	now, err := s.readPersonalIndex(host, h.index.mode)
	if err != nil {
		return err
	}
	if !samePersonalIndex(now, h.index.disk) {
		return changedEntry(h.index.disk.path)
	}
	if h.index.rule.path != "" {
		rule := s.previewRule(p.InstallTarget{RulePath: h.index.rule.path, Guidance: h.index.rule.guidance, Undo: h.index.rule.undo})
		if !sameRulePlan(rule, h.index.rule) {
			return changedEntry(h.index.rule.path)
		}
	}
	return nil
}

// Withdraw 消费同一轮确认。部分失败保留已核实的结果，后续项保持未执行。
func (s *Projection) Withdraw(approved p.ExitScope) (result p.Withdrawal) {
	s.surfaceMu.Lock()
	defer s.surfaceMu.Unlock()
	plan := s.pending
	result = withdrawalResult(approved)
	if plan == nil || plan.exitApproval == "" || plan.exitApproval != approvalOf(approved) {
		recordWithdrawalFailure(&result, "", approvalIssue(s.locations.Home))
		return result
	}
	plan.exitApproval = ""
	if len(plan.impact.Targets) == 0 {
		s.pending = nil
	}
	if approved.RegistryOnly != nil {
		if err := s.validateRegistryOnly(plan, plan.catalog, s.personalScan(), &result); err != nil {
			recordWithdrawalFailure(&result, "", err)
			return result
		}
		for i := range result.Items {
			if result.Items[i].State == p.WithdrawalNotExecuted {
				result.Items[i].State = p.WithdrawalAbsent
			}
		}
		result.Verified = true
		return result
	}
	defer func() {
		if !result.Verified {
			_ = verifyPreservedEntries(approved, plan.exit, &result)
		}
	}()
	profiles := s.profiles()
	origins := sources{make(map[p.CanonicalPath]p.ScanResult)}
	for _, host := range slices.Sorted(maps.Keys(plan.exit.hosts)) {
		if err := s.indexHostIssueIfUnavailable(host, profiles); err != nil {
			recordWithdrawalFailure(&result, host, err)
			return result
		}
		scan := s.personalScan()
		if approved.Operation == p.ReleaseManagement {
			for _, m := range approved.Managed {
				if err := s.checkUnclaimed(m, approved.Targets, plan.records, scan); err != nil {
					recordWithdrawalFailure(&result, host, err)
					return result
				}
			}
		}
		if err := s.validateExitHost(plan, host, plan.catalog, scan, &origins); err != nil {
			recordWithdrawalFailure(&result, host, err)
			return result
		}
		if err := s.withdrawHost(plan, host, &result); err != nil {
			recordWithdrawalFailure(&result, host, err)
			return result
		}
	}
	if err := verifyPreservedEntries(approved, plan.exit, &result); err != nil {
		recordWithdrawalFailure(&result, "", err)
		return result
	}
	result.Verified = !slices.ContainsFunc(result.Items, func(item p.WithdrawalItem) bool {
		return item.State == p.WithdrawalNotExecuted || item.State == p.WithdrawalFailed || len(item.Issues) != 0
	})
	if result.Verified && len(plan.impact.Targets) != 0 {
		s.advanceAfterExit(plan)
	}
	return result
}

func (s *Projection) withdrawHost(plan *surfacePlan, host p.Host, result *p.Withdrawal) error {
	h := plan.exit.hosts[host]
	scope := *plan.impact.Exit
	if len(h.index.selected) != 0 {
		at := s.WithdrawIndex(h.index, plan.records)
		for _, item := range at.Withdrawal.Items {
			i := withdrawalItem(result, item)
			if i < 0 {
				continue
			}
			if _, absent := artifactFor(scope.Absent, item); absent && item.Kind == p.ExitRule &&
				item.State == p.WithdrawalPreserved {
				item.State = p.WithdrawalAbsent
			}
			result.Items[i] = item
		}
		if at.Index != p.Verified || at.Rule == p.VerificationFailed || at.Rule == p.VerificationNotExecuted {
			for _, problem := range at.Issues {
				return issueError(problem)
			}
			return blocked(h.index.disk.path, "索引或规则未完成撤回。请重查当前实物后重新选择。")
		}
	}
	for i := range result.Items {
		item := &result.Items[i]
		if item.Host != host || item.State != p.WithdrawalNotExecuted {
			continue
		}
		if _, ok := artifactFor(scope.Absent, *item); ok {
			if item.Kind == p.ExitEntry {
				if _, err := os.Lstat(item.Path); !errors.Is(err, os.ErrNotExist) {
					return changedEntry(item.Path)
				}
			}
			item.State = p.WithdrawalAbsent
			continue
		}
		if _, ok := artifactFor(scope.Withdraw, *item); !ok {
			if item.Kind != p.ExitEntry {
				item.State = p.WithdrawalPreserved
			}
			continue
		}
		before, ok := h.entry[item.Path]
		if !ok {
			return changedEntry(item.Path)
		}
		disk, err := readEntryDisk(item.Path)
		if err != nil || !before.equal(disk) {
			return changedEntry(item.Path)
		}
		if err := disk.remove(item.Path); err != nil {
			return err
		}
		if _, err := os.Lstat(item.Path); !errors.Is(err, os.ErrNotExist) {
			return changedEntry(item.Path)
		}
		item.State = p.WithdrawalRemoved
	}
	return nil
}

func withdrawalResult(scope p.ExitScope) p.Withdrawal {
	var result p.Withdrawal
	for _, group := range [][]p.ExitArtifact{scope.Withdraw, scope.Preserve, scope.Absent} {
		for _, a := range group {
			item := p.WithdrawalItem{Host: a.Host, Kind: a.Kind, Path: a.Path}
			if withdrawalItem(&result, item) < 0 {
				result.Items = append(result.Items, item)
			}
		}
	}
	for _, index := range scope.IndexChanges {
		item := p.WithdrawalItem{Host: index.Host, Kind: p.ExitIndex, Path: index.Path}
		if withdrawalItem(&result, item) < 0 {
			result.Items = append(result.Items, item)
		}
	}
	return result
}

func withdrawalItem(result *p.Withdrawal, item p.WithdrawalItem) int {
	return slices.IndexFunc(result.Items, func(other p.WithdrawalItem) bool {
		return other.Host == item.Host && other.Kind == item.Kind && other.Path == item.Path
	})
}

func artifactFor(list []p.ExitArtifact, item p.WithdrawalItem) (p.ExitArtifact, bool) {
	for _, a := range list {
		if a.Host == item.Host && a.Kind == item.Kind && a.Path == item.Path {
			return a, true
		}
	}
	return p.ExitArtifact{}, false
}

func recordWithdrawalFailure(result *p.Withdrawal, host p.Host, err error) {
	problem := issue("", err)
	for i := range result.Items {
		item := &result.Items[i]
		if (host == "" || item.Host == host) && (item.Path == problem.Path || inside(item.Path, problem.Path)) &&
			item.State != p.WithdrawalRemoved && item.State != p.WithdrawalFailed {
			item.State, item.Issues = p.WithdrawalFailed, []p.Issue{problem}
			return
		}
	}
	if !slices.ContainsFunc(result.Items, func(item p.WithdrawalItem) bool { return slices.Contains(item.Issues, problem) }) {
		result.Items = append(result.Items, p.WithdrawalItem{Host: host, Kind: p.ExitEntry, Path: problem.Path,
			State: p.WithdrawalFailed, Issues: []p.Issue{problem}})
	}
}

func verifyPreservedEntries(approved p.ExitScope, plan *exitPlan, result *p.Withdrawal) error {
	for i := range result.Items {
		item := &result.Items[i]
		if item.Kind != p.ExitEntry || item.State != p.WithdrawalNotExecuted {
			continue
		}
		if _, found := artifactFor(approved.Preserve, *item); !found {
			continue
		}
		info, err := os.Lstat(item.Path)
		if err != nil || !sameIndexFile(info, plan.preserved[item.Path]) {
			return changedEntry(item.Path)
		}
		item.State = p.WithdrawalPreserved
	}
	return nil
}

func (s *Projection) validateRegistryOnly(plan *surfacePlan, catalog p.Catalog, scan p.ScanResult, result *p.Withdrawal) error {
	scope := plan.impact.Exit
	if err := s.verifyRegistryOnly(scope.Managed[0], *scope.RegistryOnly, plan.records, catalog, scan); err != nil {
		return err
	}
	for _, problem := range scan.Issues {
		if _, known := plan.exit.preserved[problem.Path]; !known && lostLink(problem.Path, scope.RegistryOnly.Path) {
			return changedEntry(problem.Path)
		}
	}
	return verifyPreservedEntries(*scope, plan.exit, result)
}
