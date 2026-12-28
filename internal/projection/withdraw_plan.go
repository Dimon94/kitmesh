package projection

import (
	"maps"
	"os"
	"slices"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

func (s *Projection) prepareExit(plan *surfacePlan, selected []p.InstallTarget, profiles map[p.Host]p.Profile, scan p.ScanResult, origins *sources) error {
	scope := &p.ExitScope{Operation: p.DisableExposure}
	if plan.impact.Operation == p.ReleaseManagement {
		scope.Operation = p.ReleaseManagement
	}
	plan.exit = &exitPlan{hosts: make(map[p.Host]exitHost), sources: make(map[p.SkillID]p.Entry), preserved: make(map[string]os.FileInfo)}
	plan.impact.Exit = scope
	groups := make(map[p.Host][]p.InstallTarget)
	for _, target := range selected {
		m, _ := managed(plan.records, target.Claim.ID)
		if slices.ContainsFunc(scope.Managed, func(old p.ManagedSkill) bool { return old.ID == m.ID }) &&
			(scope.Operation == p.ReleaseManagement || target.Claim.Host == "") {
			return blocked(target.Path, "同一接管关系被重复选择。请重新选择。")
		}
		if !slices.ContainsFunc(scope.Managed, func(old p.ManagedSkill) bool { return old.ID == m.ID }) {
			scope.Managed = append(scope.Managed, m)
		}
		source, err := origins.entry(target.Original, target.Root, m.ID)
		if err != nil {
			if scope.Operation != p.ReleaseManagement || len(selected) != 1 {
				return err
			}
			return s.prepareRegistryOnly(plan, m, target.Original, scan)
		}
		plan.exit.sources[m.ID] = source
		if target.SelectedEntry.Dir == source.Dir && !sameSource(source, target.SelectedEntry) {
			return changedEntry(string(source.Dir))
		}
		if target.SelectedEntry.Dir != source.Dir {
			if err := s.checkSelectedProjection(target, source, target.SelectedEntry, scan); err != nil {
				return err
			}
		}
		for _, c := range plan.records.Claims {
			if c.ID != m.ID || scope.Operation != p.ReleaseManagement &&
				(c.Level == p.Disabled || target.Claim.Host != "" && c.Host != target.Claim.Host) {
				continue
			}
			t, _ := s.recordTarget(plan.records, m, c)
			t.RowID, t.SelectedEntry = target.RowID, target.SelectedEntry
			if t.Original.Path == "" {
				t.Original = target.Original
			}
			if slices.ContainsFunc(groups[c.Host], func(old p.InstallTarget) bool {
				return strings.EqualFold(old.Path, t.Path)
			}) || slices.ContainsFunc(plan.impact.Targets, func(other p.InstallTarget) bool {
				return strings.EqualFold(other.Path, t.Path)
			}) {
				return blocked(t.Path, "同一入口被重复选择。请重新选择。")
			}
			groups[c.Host] = append(groups[c.Host], t)
		}
	}
	if len(groups) == 0 && scope.Operation != p.ReleaseManagement {
		return blocked(s.locations.Home, "没有选中的启用主张可停用。请查看使用位置。")
	}
	for _, host := range slices.Sorted(maps.Keys(groups)) {
		if err := s.indexHostIssueIfUnavailable(host, profiles); err != nil {
			return err
		}
		group := groups[host]
		h := exitHost{entry: make(map[string]entryDisk), readers: make(map[string][]readerFact)}
		var indexed []p.InstallTarget
		for i, t := range group {
			source := plan.exit.sources[t.Claim.ID]
			if err := outsideSources(t, plan.records, plan.catalog); err != nil {
				return err
			}
			if err := s.inspectTarget(t); err != nil {
				return err
			}
			preserved, readers, err := s.surfaceReaders(t, source.Name, scan, plan.catalog)
			if err != nil {
				return err
			}
			t.Preserved = preserved
			t.Candidates = sourceCandidates(plan.catalog, t)
			h.readers[t.Path] = readers
			for _, reader := range readers {
				entry := reader.entry
				plan.exit.preserved[entry.AsFound] = reader.info
				for _, readerHost := range entry.Hosts {
					scope.Preserve = appendArtifact(scope.Preserve, exitArtifact(readerHost, p.ExitEntry, entry.AsFound, approvalOf(entry)))
				}
			}
			disk, err := readEntryDisk(t.Path)
			if err != nil {
				return err
			}
			h.entry[t.Path] = disk
			switch {
			case disk.info == nil:
				scope.Absent = appendArtifact(scope.Absent, exitArtifact(host, p.ExitEntry, t.Path, ""))
			case disk.link != "":
				if err := s.verifyOldLink(t, source, disk.link); err != nil {
					return err
				}
				plan.exit.preserved[t.Path] = disk.info
				scope.Preserve = appendArtifact(scope.Preserve, exitArtifact(host, p.ExitEntry, t.Path, disk.link))
			default:
				previous, err := filesFor(t, source)
				if err != nil {
					return err
				}
				if err := disk.verify(t, previous, true, false); err != nil {
					return err
				}
				scope.Withdraw = appendArtifact(scope.Withdraw, exitArtifact(host, p.ExitEntry, t.Path, bodyHash(disk.files["SKILL.md"].data)))
			}
			if t.Claim.Level == p.Indexed {
				indexed = append(indexed, t)
			}
			group[i] = t
		}
		index, err := s.PreviewIndex(p.SelectionSet{Scope: p.SurfaceScope{Host: host}, Operation: scope.Operation}, indexed, plan.records)
		if err != nil {
			return err
		}
		if host == p.Antigravity && index.rule.path == "" {
			t := choice(p.Claim{Host: host, Level: p.Indexed}, p.Original{}, "", "", profiles[host], index.mode)
			index.rule = s.previewRule(t)
			if index.rule.segment != nil {
				return blocked(index.rule.path, "个人指引仍在，缺少已核实的消费者。请核对规则后重新选择。")
			}
		}
		if index.rule.err != nil {
			return index.rule.err
		}
		h.index = index
		discloseExitIndex(scope, index)
		scope.Targets = append(scope.Targets, group...)
		plan.exit.hosts[host] = h
	}
	if scope.Operation == p.ReleaseManagement {
		for _, m := range scope.Managed {
			if err := s.checkUnclaimed(m, scope.Targets, plan.records, scan); err != nil {
				return err
			}
		}
	}
	scope.Preserve = slices.DeleteFunc(scope.Preserve, func(a p.ExitArtifact) bool {
		_, found := artifactFor(scope.Withdraw, p.WithdrawalItem{Host: a.Host, Kind: a.Kind, Path: a.Path})
		return found
	})
	plan.impact.IndexChanges = append(plan.impact.IndexChanges, scope.IndexChanges...)
	return nil
}

func exitArtifact(host p.Host, kind p.ExitArtifactKind, path string, fingerprint string) p.ExitArtifact {
	return p.ExitArtifact{Host: host, Kind: kind, Path: path, Fingerprint: fingerprint}
}

func appendArtifact(list []p.ExitArtifact, a p.ExitArtifact) []p.ExitArtifact {
	if !slices.ContainsFunc(list, func(other p.ExitArtifact) bool {
		return a.Host == other.Host && a.Kind == other.Kind && a.Path == other.Path
	}) {
		return append(list, a)
	}
	return list
}

func discloseExitIndex(scope *p.ExitScope, index IndexPlan) {
	change := index.Change()
	old, next := change.Before.Rows, change.After.Rows
	a := exitArtifact(index.host, p.ExitIndex, index.disk.path, approvalOf(change.Before))
	switch {
	case index.disk.info == nil:
		scope.Absent = appendArtifact(scope.Absent, a)
	case len(next) != len(old):
		scope.IndexChanges = append(scope.IndexChanges, change)
		if len(next) == 0 {
			scope.Withdraw = appendArtifact(scope.Withdraw, a)
		}
	case len(next) == 0 && len(index.before) == len(index.selected) && len(index.selected) != 0:
		scope.Withdraw = appendArtifact(scope.Withdraw, a)
	default:
		scope.Preserve = appendArtifact(scope.Preserve, a)
	}
	if index.rule.path != "" {
		a := exitArtifact(index.host, p.ExitRule, index.rule.path, bodyHash(index.rule.before))
		switch {
		case index.rule.segment == nil:
			scope.Absent = appendArtifact(scope.Absent, a)
		case len(index.before) == len(index.selected) && len(next) == 0:
			scope.Withdraw = appendArtifact(scope.Withdraw, a)
		default:
			scope.Preserve = appendArtifact(scope.Preserve, a)
		}
	}
}
