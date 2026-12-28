package projection

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// ValidateExposure 供确认方在登记提交前复核本轮完整作用域。提交后按各入口分别读回晚冲突。
func (s *Projection) ValidateExposure(approved p.Impact, catalog p.Catalog, records p.Records) (err error) {
	s.surfaceMu.Lock()
	defer s.surfaceMu.Unlock()
	plan := s.pending
	if plan == nil || plan.approval != approvalOf(approved) {
		return approvalIssue(s.locations.Home)
	}
	defer func() {
		if err != nil {
			s.pending = nil
		}
	}()
	scan := s.personalScan()
	profiles := s.profiles()
	origins := sources{make(map[p.CanonicalPath]p.ScanResult)}
	for _, t := range plan.impact.Targets {
		if approved.Operation == p.SelectIndexMode || approved.Operation == p.RepairIndex {
			break
		}
		t = entryTarget(t)
		if err := s.indexHostIssueIfUnavailable(t.Claim.Host, profiles); err != nil {
			return err
		}
		old, oldOK := claimFor(plan.records, t.Claim.ID, t.Claim.Host)
		current, currentOK := claimFor(records, t.Claim.ID, t.Claim.Host)
		previous, _ := managed(plan.records, t.Claim.ID)
		now, _ := managed(records, t.Claim.ID)
		if old != current || oldOK != currentOK || !reflect.DeepEqual(previous, now) {
			return changedEntry(t.Path)
		}
		if err := s.validateEntry(t, plan.entries[t.Path], scan, catalog, &origins); err != nil {
			return err
		}
	}
	for host, index := range plan.indexes {
		if err := s.indexHostIssueIfUnavailable(host, profiles); err != nil {
			return err
		}
		if err := s.validateIndex(host, index, plan, records); err != nil {
			return err
		}
	}
	if plan.exit != nil {
		if !reflect.DeepEqual(plan.records.Managed, records.Managed) || !reflect.DeepEqual(plan.records.Claims, records.Claims) ||
			!maps.Equal(plan.records.IndexModes, records.IndexModes) || !reflect.DeepEqual(plan.records.Originals, records.Originals) {
			return approvalIssue(s.locations.Home)
		}
		return s.validateExit(plan, catalog, scan, &origins)
	}
	return nil
}

func (s *Projection) validateIndex(host p.Host, index surfaceIndex, plan *surfacePlan, records p.Records) error {
	selection := p.SelectionSet{Scope: p.SurfaceScope{Host: host}, Operation: plan.impact.Operation}
	var targets []p.InstallTarget
	if selection.Operation == p.SelectIndexMode {
		selection.IndexMode = index.plan.mode
	} else if selection.Operation != p.RepairIndex {
		selection.Operation = p.ChangeExposure
		for _, t := range plan.impact.Targets {
			if t.Claim.Host == host {
				targets = append(targets, entryTarget(t))
			}
		}
	}
	if records.IndexModes[host] != plan.records.IndexModes[host] {
		return changedEntry(filepath.Join(s.hostRoot(host), indexName))
	}
	now, err := s.PreviewIndex(selection, targets, records)
	if index.err != nil && err != nil && index.err.Error() == err.Error() {
		return nil
	}
	if err != nil || index.err != nil || !samePersonalIndex(index.plan.disk, now.disk) ||
		!reflect.DeepEqual(index.plan.Change(), now.Change()) || !sameRulePlan(index.plan.rule, now.rule) {
		return changedEntry(filepath.Join(s.hostRoot(host), indexName))
	}
	return nil
}

func sameRulePlan(a, b rulePlan) bool {
	return a.path == b.path && sameIndexFile(a.info, b.info) && bytes.Equal(a.before, b.before) &&
		fmt.Sprint(a.err) == fmt.Sprint(b.err)
}

func (s *Projection) validateEntry(t p.InstallTarget, before entryChange, scan p.ScanResult, catalog p.Catalog, origins *sources) error {
	if err := s.inspectTarget(t); err != nil {
		return err
	}
	source, err := origins.entry(t.Original, t.Root, t.Claim.ID)
	if err != nil {
		return err
	}
	if !sameSource(source, before.source) {
		return changedEntry(string(t.Original.Path))
	}
	preserved, readers, err := s.surfaceReaders(t, source.Name, scan, catalog)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(t.Preserved, preserved) || !sameReaderFacts(before.readers, readers) ||
		!reflect.DeepEqual(t.Candidates, sourceCandidates(catalog, t)) {
		return changedEntry(t.Path)
	}
	disk, err := readEntryDisk(t.Path)
	if err != nil {
		return err
	}
	if !before.before.equal(disk) {
		return changedEntry(t.Path)
	}
	return nil
}

// Reconcile 消费本轮同一 Projection 的确认及成功提交的期望。首装补齐仍走 Install。
func (s *Projection) Reconcile(approved p.Impact, committed p.Records) []p.Readback {
	s.surfaceMu.Lock()
	defer s.surfaceMu.Unlock()
	plan := s.pending
	if plan == nil || plan.approval != approvalOf(approved) ||
		plan.exit != nil && plan.exitApproval != "" {
		// 组合操作先撤回并提交退出，再按成功的启用登记调和入口。
		return []p.Readback{{Entry: p.VerificationNotExecuted, Index: p.VerificationNotExecuted,
			Issues: []p.Issue{issue(s.locations.Home, approvalIssue(s.locations.Home))}}}
	}
	s.pending = nil
	results := slices.Clone(approved.Skipped)
	if approved.Operation == p.SelectIndexMode || approved.Operation == p.RepairIndex {
		host := approved.Scope.Host
		index := plan.indexes[host].plan
		r := readback(approved.Targets[0])
		r.Entry = p.NotApplicable
		result := s.applyApprovedIndex(surfaceIndex{plan: index}, committed, plan.catalog, nil)
		r.Index, r.Rule, r.Issues = result.Index, result.Rule, result.Issues
		return append(results, r)
	}
	profiles := s.profiles()
	scan := s.personalScan()
	origins := sources{make(map[p.CanonicalPath]p.ScanResult)}
	valid := make([]p.InstallTarget, 0, len(approved.Targets))
	for _, t := range approved.Targets {
		wanted := readback(t)
		wanted.Entry, wanted.Index = p.VerificationNotExecuted, p.VerificationNotExecuted
		err := s.approvedTarget(entryTarget(t), committed, profiles)
		if err == nil {
			err = s.validateEntry(entryTarget(withoutWithdrawnReaders(t, plan)), plan.entries[t.Path], scan, plan.catalog, &origins)
		}
		if err != nil {
			if t.RulePath != "" {
				wanted.Rule = p.VerificationNotExecuted
			}
			fail(&wanted, &wanted.Entry, t.Path, err)
			results = append(results, wanted)
			continue
		}
		valid = append(valid, t)
	}
	success := make(map[p.Host][]p.InstallTarget)
	replacements := make(map[string]entryReplacement)
	for _, t := range valid {
		r := readback(t)
		change := plan.entries[t.Path]
		index := plan.indexes[t.Claim.Host]
		replacement, err := s.applyEntry(t, change, index)
		if err != nil {
			fail(&r, &r.Entry, t.Path, err)
			r.Index = p.VerificationNotExecuted
			if t.RulePath != "" {
				r.Rule = p.VerificationNotExecuted
				if index.plan.rule.err != nil {
					r.Rule = p.VerificationFailed
				}
			}
		} else {
			r.Entry = p.Verified
			success[t.Claim.Host] = append(success[t.Claim.Host], entryTarget(t))
			if replacement.saved != "" {
				replacements[t.Path] = replacement
			}
		}
		results = append(results, r)
	}
	for _, host := range slices.Sorted(maps.Keys(success)) {
		index := plan.indexes[host]
		var result IndexResult
		if index.err == nil {
			result = s.applyApprovedIndex(index, committed, plan.catalog, success[host])
		}
		for i := range results {
			r := &results[i]
			t := r.Target
			if t.Claim.Host != host || r.Entry != p.Verified {
				continue
			}
			s.readIndexResult(r, index, result)
			if replacement, ok := replacements[t.Path]; ok {
				finishReplacement(r, replacement, plan.entries[t.Path].after)
			}
		}
	}
	return results
}

func (s *Projection) readIndexResult(r *p.Readback, index surfaceIndex, result IndexResult) {
	t := r.Target
	if index.err != nil {
		fail(r, &r.Index, t.IndexPath, index.err)
	} else if item := index.plan.selected[filepath.Join(t.Path, "SKILL.md")]; item.err != nil {
		fail(r, &r.Index, t.IndexPath, item.err)
	} else {
		r.Index = result.Index
		if r.Index == p.Verified && t.Claim.Level != p.Indexed {
			r.Index = p.NotApplicable
		}
		if r.Index != p.Verified && r.Index != p.NotApplicable {
			for _, problem := range result.Issues {
				if _, selected := index.plan.selected[problem.Path]; !selected || problem.Path == filepath.Join(t.Path, "SKILL.md") {
					r.Issues = append(r.Issues, problem)
				}
			}
			// 单项非法路径不得让同表其余实际行失去核实结果。
			if len(r.Issues) == 0 {
				disk, err := s.readIndex(t)
				checkIndex(r, item.row, disk, err)
			}
		}
	}
	if t.RulePath != "" {
		r.Rule = result.Rule
		if r.Rule == p.Unchecked {
			r.Rule = p.VerificationNotExecuted
		}
		for _, problem := range result.Issues {
			if problem.Path == t.RulePath && !slices.Contains(r.Issues, problem) {
				r.Issues = append(r.Issues, problem)
			}
		}
	}
}

// PreviewRefresh 只接受调用方已确认并核实成功的物理检出或受管副本。登记和 Git 结果归调用方。
func (s *Projection) PreviewRefresh(completed []p.Checkout, catalog p.Catalog, records p.Records) p.Impact {
	s.surfaceMu.Lock()
	defer s.surfaceMu.Unlock()
	plan := &surfacePlan{impact: p.Impact{Operation: p.ChangeExposure}, records: records, catalog: catalog,
		entries: make(map[string]entryChange), indexes: make(map[p.Host]surfaceIndex)}
	profiles := s.profiles()
	scan := s.personalScan()
	origins := sources{make(map[p.CanonicalPath]p.ScanResult)}
	for _, claim := range records.Claims {
		m, ok := managed(records, claim.ID)
		if !ok || claim.Level == p.Disabled || !slices.Contains(completed, p.Checkout{Source: m.ID.Source, Root: m.CheckoutRoot}) {
			continue
		}
		t, found := s.recordTarget(records, m, claim)
		if !found {
			plan.skip(t, blocked(string(originalPath(m)), "未找到已登记的原件。请核对检出范围。"))
			continue
		}
		err := s.indexHostIssueIfUnavailable(claim.Host, profiles)
		var change entryChange
		if err == nil {
			change, err = s.prepareEntry(&t, p.Entry{}, catalog, records, scan, &origins, true)
		}
		if err != nil {
			plan.skip(t, err)
			continue
		}
		plan.entries[t.Path] = change
		plan.impact.Targets = append(plan.impact.Targets, t)
	}
	plan.prepareIndexes(s)
	return s.savePlan(plan)
}

func (s *Projection) recordTarget(records p.Records, m p.ManagedSkill, claim p.Claim) (p.InstallTarget, bool) {
	path := originalPath(m)
	o, found := originalFor(records, path)
	profile := hostprofile.ProfileFor(s.locations.Home, claim.Host)
	return choice(claim, o, m.CheckoutRoot, m.DirectorySlug, profile, cmp.Or(records.IndexModes[claim.Host], catalogMode)), found
}

// InspectDistribution 按登记中的身份和物理根读取专属入口，旧档位本身不证明实物归属。
func (s *Projection) InspectDistribution(id p.SkillID, host p.Host, records p.Records) p.Readback {
	m, owned := managed(records, id)
	c, claimed := claimFor(records, id, host)
	if !owned || !claimed {
		r := p.Readback{Target: p.InstallTarget{Claim: p.Claim{ID: id, Host: host}}, Entry: p.VerificationNotExecuted}
		r.Issues = []p.Issue{issue(s.hostRoot(host), blocked(s.hostRoot(host), "未找到接管与宿主主张。请核对归属。"))}
		return r
	}
	t, found := s.recordTarget(records, m, c)
	if !found {
		t.Original.Path = originalPath(m)
	}
	return s.InspectInstallation(t)
}
func (s *Projection) advanceAfterExit(plan *surfacePlan) {
	removed := func(path string) bool {
		return slices.ContainsFunc(plan.impact.Exit.Withdraw, func(a p.ExitArtifact) bool {
			return a.Kind == p.ExitEntry && a.Path == path
		})
	}
	for _, t := range plan.impact.Targets {
		change := plan.entries[t.Path]
		change.readers = slices.DeleteFunc(slices.Clone(change.readers), func(reader readerFact) bool { return removed(reader.entry.AsFound) })
		plan.entries[t.Path] = change
	}
	for _, c := range plan.impact.Exit.Targets {
		plan.records.Claims = slices.DeleteFunc(slices.Clone(plan.records.Claims), func(claim p.Claim) bool {
			return c.Claim.ID == claim.ID && c.Claim.Host == claim.Host
		})
	}
	for host := range plan.exit.hosts {
		if selected, ok := plan.indexes[host]; ok {
			var targets []p.InstallTarget
			for _, t := range plan.impact.Targets {
				if t.Claim.Host == host {
					targets = append(targets, entryTarget(t))
				}
			}
			next, err := s.PreviewIndex(p.SelectionSet{Scope: p.SurfaceScope{Host: host}, Operation: p.ChangeExposure}, targets, plan.records)
			if err == nil && selected.err == nil {
				// 只接受本轮已撤回产生的表差异。
				exiting := plan.exit.hosts[host].index.Change()
				if !reflect.DeepEqual(next.Change().Before.Rows, exiting.After.Rows) {
					err = changedEntry(next.disk.path)
				}
			}
			plan.indexes[host] = surfaceIndex{next, err}
		}
	}
}

func withoutWithdrawnReaders(t p.InstallTarget, plan *surfacePlan) p.InstallTarget {
	if plan.exit != nil {
		t.Preserved = slices.DeleteFunc(slices.Clone(t.Preserved), func(item p.Installation) bool {
			return slices.ContainsFunc(plan.impact.Exit.Withdraw, func(a p.ExitArtifact) bool {
				return a.Kind == p.ExitEntry && a.Path == item.AsFound
			})
		})
	}
	return t
}

func indexDisclosure(index IndexPlan) p.InstallTarget {
	path, guidance, undo := index.RuleImpact()
	t := p.InstallTarget{Claim: p.Claim{Host: index.host}, IndexPath: index.disk.path, IndexMode: index.mode,
		RulePath: path, Guidance: guidance, Undo: undo}
	if index.rule.err != nil {
		t.Work.RuleIssue = new(issue(path, index.rule.err))
	}
	t.Work.AppendRule = path != "" && index.rule.segment == nil && index.rule.err == nil
	return t
}

func entryTarget(t p.InstallTarget) p.InstallTarget {
	if t.Claim.Level != p.Indexed {
		t.RulePath, t.Guidance, t.Undo = "", "", ""
	}
	return t
}

func (s *Projection) applyApprovedIndex(index surfaceIndex, records p.Records, catalog p.Catalog, success []p.InstallTarget) IndexResult {
	t := indexDisclosure(index.plan)
	if err := outsideSources(t, records, catalog); err != nil {
		return IndexResult{Index: p.VerificationFailed, Rule: p.VerificationNotExecuted, Issues: []p.Issue{issue(t.IndexPath, err)}}
	}
	return s.ApplyIndex(index.plan, records, success)
}
