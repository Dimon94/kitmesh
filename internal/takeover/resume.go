package takeover

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// Resume 只推进原批次，依据当前名单、登记与实物跳过已完成的动作。
func (t *Takeover) Resume(id p.BatchID) (p.Batch, error) {
	t.operation.Lock()
	defer t.operation.Unlock()
	j, err := t.readJournal()
	if err != nil {
		return j.Batch, err
	}
	if id == "" || id != j.BatchID {
		return j.Batch, errors.New("找不到待继续的接管批次。请重新查看进度")
	}
	switch j.Status {
	case p.BatchUndoing:
		return j.Batch, errors.New("原批正在等待撤销。请继续撤销")
	case p.BatchUndone:
		return j.Batch, errors.New("原批已撤销。请重新预览")
	}
	if j.Approval == "" {
		for i, d := range j.Skills {
			if t.recoverableLegacyFailure(d) {
				j.Skills[i].Phase = p.PhaseLegacyRevoked
				j.Status = p.BatchInterrupted
			}
		}
	}
	if j.Status == p.BatchCompleted {
		return j.Batch, nil
	}
	return t.runBatch(&j)
}

func unfinished(phase p.DistributionPhase) bool {
	return phase != p.PhaseCompleted && phase != p.PhaseFailed && phase != p.PhaseUndone
}

func (t *Takeover) legacyResidualPath(d p.Distribution) string {
	_, path, found := strings.Cut(d.FailureReason, " 旧入口仍存在：")
	if d.Phase != p.PhaseFailed || !found || validateDifference(d) != nil {
		return ""
	}
	for _, host := range d.RevokedHosts {
		if slices.Contains(t.hostPaths(host, string(d.SkillName)), path) {
			return path
		}
	}
	return ""
}

func (t *Takeover) recoverableLegacyFailure(d p.Distribution) bool {
	path := t.legacyResidualPath(d)
	if path == "" || !t.residualLink(d, path) || t.secured(d) != nil {
		return false
	}
	lib, err := t.library()
	row, exists := lib.skill(d.SkillName)
	return err == nil && revokedList(d, row, exists)
}

func (t *Takeover) runBatch(j *journal) (p.Batch, error) {
	if _, ok := t.registry.(committingRegistry); !ok {
		return j.Batch, errors.New("当前登记无法提交。请恢复登记后继续原批")
	}
	j.Status = p.BatchRunning
	seen := make(map[string]bool)
	for i, d := range j.Skills {
		if !unfinished(d.Phase) || d.GroupName != "" && seen[d.GroupName] {
			continue
		}
		unit, selected := []int{i}, i
		if d.GroupName != "" {
			seen[d.GroupName] = true
			unit, selected = j.group(d.GroupName)
		}
		if err := t.runUnit(j, unit, selected); err != nil {
			j.Status = p.BatchInterrupted
			return j.Batch, err
		}
	}
	return t.finishBatch(j)
}

func (j *journal) group(name string) ([]int, int) {
	var members []int
	selected := -1
	for i, d := range j.Skills {
		if d.GroupName != name || j.Disclosures[d.SkillName].excluded() || !unfinished(d.Phase) && d.Phase != p.PhaseFailed {
			continue
		}
		members = append(members, i)
		if len(d.GroupHosts) > 0 {
			selected = i
		}
	}
	return members, selected
}

func (t *Takeover) runUnit(j *journal, unit []int, selected int) error {
	if selected < 0 {
		return t.pause(j, unit[0], errors.New("同名组缺少已选来源。请核对原批选择"))
	}
	for _, i := range unit {
		d := j.Skills[i]
		if d.Phase == p.PhaseFailed {
			return t.pause(j, selected, fmt.Errorf("%s 尚未交出同名组目标。%s", d.SkillName, d.FailureReason))
		}
	}
	// 组内所有原件先保全。保全受阻时，不停发这一组中的任何新目标。
	originals := make(map[int]p.Original, len(unit))
	for _, i := range unit {
		d := j.Skills[i]
		if d.Phase == p.PhasePlanned {
			item := p.MagpieItem{Distribution: d}
			item.FailureReason = ""
			next, err := t.Secure(item, j.BackupDirectory)
			if err != nil {
				return t.pause(j, i, err)
			}
			j.Skills[i] = next
			if err := t.saveJournal(j); err != nil {
				return err
			}
			d = next
		}
		if err := t.secured(d); err != nil {
			return t.pause(j, i, err)
		}
		source := cmp.Or(d.RelocatedSourcePath, d.OriginalSourcePath)
		original, err := discovery.OriginalAt(source)
		if err != nil {
			return t.pause(j, i, err)
		}
		originals[i] = original
	}

	records, err := t.records()
	if err != nil {
		return t.pause(j, selected, err)
	}
	active := j.Skills[selected]
	var exit p.ExitScope
	if active.GroupName != "" && active.Phase == p.PhaseLegacyRevoked {
		exit, err = t.choiceExit(j.Skills, originals, active, records)
		if err != nil {
			return t.pause(j, selected, err)
		}
	}
	return t.installUnit(j, unit, selected, originals, records, exit)
}

// 切源和中断续办共用同一组实物。先撤回旧槽，再用原主张登记并补齐新入口。
func (t *Takeover) installUnit(j *journal, unit []int, selected int, originals map[int]p.Original, records p.Records, exit p.ExitScope) error {
	active := j.Skills[selected]
	original := originals[selected]
	slug := cmp.Or(active.GroupName, string(active.SkillName))
	previous := exit.ID
	if len(exit.Targets) > 0 {
		w := t.projection.Withdraw(exit)
		for _, issue := range w.Failed {
			return t.pause(j, selected, fmt.Errorf("%s：%s", issue.Path, issue.Detail()))
		}
		if len(w.NotRun) > 0 {
			return t.pause(j, selected, fmt.Errorf("%s：未能撤回原入口", w.NotRun[0]))
		}
	}
	magpie := make(map[p.Host]projection.MagpieSlot)
	for _, i := range unit {
		kept, err := t.handoff(j, i, active, original, slug)
		if err != nil {
			return err
		}
		if kept == nil {
			return nil // 该原记录的受阻原因已保存。
		}
		for _, slot := range kept {
			prior := magpie[slot.Host].Prior
			// 原名入口在其中一条记录上时，安装读回沿用该记录的保留证据。
			if prior != nil && string(prior.SkillName) == slug {
				continue
			}
			magpie[slot.Host] = slot
		}
	}

	id := p.SkillID{Source: p.SourceKey(original.Path)}
	active = j.Skills[selected]
	if active.ManagedSourceKey != "" && active.ManagedSourceKey != id.Source ||
		active.ManagedRelativePath != nil && *active.ManagedRelativePath != id.RelativeDir {
		return t.pause(j, selected, fmt.Errorf("%s：已保存投影的身份与原件不符。请核对标记", original.Path))
	}
	targets := make(map[p.Host]p.ExposureLevel, len(magpie))
	type confirmedSlot struct {
		slot projection.MagpieSlot
		read p.Readback
	}
	var slots []confirmedSlot
	hosts := active.RevokedHosts
	if active.GroupName != "" {
		hosts = active.GroupHosts
	}
	for _, host := range hosts {
		slot, ok := magpie[host]
		if !ok {
			return t.pause(j, selected, fmt.Errorf("%s：同名组的 %s 目标尚未交出", slug, host))
		}
		d := slot.Distribution
		approved := j.Disclosures[active.SkillName].Levels[host]
		if slot.Prior != nil && approved == "" {
			approved = j.Disclosures[slot.Prior.SkillName].Levels[host]
		}
		if previous.Source != "" {
			for _, c := range records.Claims {
				if c.ID == previous && c.Host == host {
					approved = c.Level
				}
			}
			if approved == p.Disabled {
				continue
			}
		}
		d.DefaultLevel = cmp.Or(approved, active.DefaultLevel)
		slot.Distribution = d
		target, err := t.projection.PreviewMagpie(slot, records)
		if err != nil {
			return t.pause(j, selected, err)
		}
		if target.Claim.Level != d.DefaultLevel {
			return t.pause(j, selected, fmt.Errorf("%s：已登记档位变化。请核对原批目标", target.Path))
		}
		read := t.projection.InspectInstallation(target)
		if active.Phase == p.PhaseProjectionInstalled && !verified(read) {
			return t.pause(j, selected, installationError(read))
		}
		targets[host] = target.Claim.Level
		slots = append(slots, confirmedSlot{slot, read})
	}

	install := p.FirstInstall{ID: id, Root: original.Path, Slug: slug, Targets: targets}
	remembered := j.rememberRegistration(install, original, active, previous, records)
	if active.ManagedSourceKey == "" || active.ManagedRelativePath == nil || remembered {
		j.Skills[selected].ManagedSourceKey, j.Skills[selected].ManagedRelativePath = id.Source, &id.RelativeDir
		if err := t.saveJournal(j); err != nil {
			return err
		}
	}
	if !registered(install, original, records) {
		registration := p.Registration{Original: original, Install: &install}
		change := registry.RegisterOriginals([]p.Registration{registration})
		if active.GroupName != "" {
			options := make([]p.MagpieOption, 0, len(unit))
			for _, i := range unit {
				d, o := j.Skills[i], originals[i]
				options = append(options, p.MagpieOption{Name: d.SkillName, Path: o.Path, Directory: o.Anchor, Repository: d.GitHubRepository, File: d.GitHubFile})
			}
			change = registry.SelectMagpieSource(previous, registration, options)
		}
		var err error
		records, err = t.registry.(committingRegistry).Commit(change)
		if err != nil {
			return t.pause(j, selected, fmt.Errorf("登记尚未确认：%w", err))
		}
		if !registered(install, original, records) {
			return t.pause(j, selected, fmt.Errorf("%s：登记读回缺少已确认的宿主或原件", original.Path))
		}
	}
	var pending []error
	for _, slot := range slots {
		if verified(slot.read) {
			continue
		}
		read := t.projection.ReconcileMagpie(slot.slot, records)
		if !read.ClaimSaved || read.RegistryUnknown || !verified(read) {
			pending = append(pending, installationError(read))
		}
	}
	if err := errors.Join(pending...); err != nil {
		return t.pause(j, selected, fmt.Errorf("登记已保存，安装尚未核实：%w", err))
	}
	for _, i := range unit {
		d := &j.Skills[i]
		d.Phase, d.FailureReason = p.PhaseCompleted, ""
	}
	return t.saveJournal(j)
}

func (t *Takeover) pause(j *journal, i int, err error) error {
	j.Skills[i].FailureReason = err.Error()
	return t.saveJournal(j)
}

func registered(install p.FirstInstall, original p.Original, records p.Records) bool {
	if records.SchemaVersion != 3 || !slices.ContainsFunc(records.Managed, func(m p.ManagedSkill) bool {
		return m.ID == install.ID && m.CheckoutRoot == install.Root && m.DirectorySlug == install.Slug
	}) || !slices.ContainsFunc(records.Originals, func(o p.Original) bool {
		return o.Path == original.Path && o.Anchor != nil && original.Anchor != nil && *o.Anchor == *original.Anchor
	}) {
		return false
	}
	for host, level := range install.Targets {
		if !slices.ContainsFunc(records.Claims, func(c p.Claim) bool { return c.ID == install.ID && c.Host == host && c.Level == level }) {
			return false
		}
	}
	return true
}

func verified(r p.Readback) bool {
	return r.Entry == p.Verified && (r.Index == p.Verified || r.Index == p.NotApplicable) &&
		(r.Rule == p.Verified || r.Rule == p.NotApplicable)
}

func installationError(r p.Readback) error {
	reasons := make([]string, 0, len(r.Issues))
	for _, issue := range r.Issues {
		reason := issue.Detail()
		if issue.Path != "" && issue.Path != r.Target.Path {
			reason = issue.Path + "：" + reason
		}
		reasons = append(reasons, reason)
	}
	return fmt.Errorf("%s：%s", r.Target.Path, cmp.Or(strings.Join(reasons, "；"), "入口、索引或规则尚未齐全。请核对该位置"))
}

// handoff 同一 Projection 核实旧入口。旧 phase 只表明曾达到的位置。
func (t *Takeover) handoff(j *journal, i int, active p.Distribution, original p.Original, slug string) ([]projection.MagpieSlot, error) {
	d := j.Skills[i]
	d.FailureReason = ""
	disclosed := j.Disclosures[d.SkillName]
	if active.GroupName != "" && active.ManagedSourceKey != "" && d.Phase == p.PhaseLegacyRevoked {
		for _, host := range active.GroupHosts {
			if !slices.Contains(d.RevokedHosts, host) {
				disclosed.siblingPaths = append(disclosed.siblingPaths, t.hostPaths(host, slug)[0])
			}
		}
	}
	var slots []projection.MagpieSlot
	verify := func(d p.Distribution, lib magpieLibrary, row magpieSkill, kept []placement) error {
		for _, path := range slices.Sorted(maps.Keys(disclosed.Projects)) {
			fact, exists := readPlacement(path)
			if !exists || fact.issue != "" || placementDigest([]placement{fact}) != disclosed.Projects[path] {
				return fmt.Errorf("%s：保留的项目入口已变化。请核对原位置", path)
			}
		}
		if err := t.verifyRetained(d, kept, disclosed.kept(t.placements(lib, row), d.RevokedHosts)); err != nil {
			return err
		}
		var err error
		slots, err = t.magpieSlots(d, active, original, slug, row.Agents, kept)
		if err != nil {
			return err
		}
		handedOff := make(map[p.Host]bool)
		if d.Phase != p.PhaseProjectionInstalled {
			if err := t.clearRevokedLinks(d, func(path string) bool {
				for _, slot := range slots {
					if path != t.hostPaths(slot.Host, string(d.SkillName))[0] {
						continue
					}
					state, err := t.projection.InspectMagpie(slot)
					handedOff[slot.Host] = err == nil && state == projection.HandedOff
					return handedOff[slot.Host]
				}
				return false
			}); err != nil {
				return err
			}
		}
		for _, slot := range slots {
			if handedOff[slot.Host] {
				continue
			}
			state, err := t.projection.InspectMagpie(slot)
			if err != nil {
				return err
			}
			if state != projection.HandedOff {
				return fmt.Errorf("%s：%s 仍由 Magpie 分发。请核对旧入口", d.SkillName, slot.Host)
			}
		}
		return nil
	}

	var failed error
	if d.Phase == p.PhaseProjectionInstalled {
		lib, err := t.library()
		if err != nil {
			failed = err
		} else if row, exists := lib.skill(d.SkillName); !revokedList(d, row, exists) {
			failed = fmt.Errorf("%s：旧投影存在，但无法核实名单已交出", d.SkillName)
		} else {
			row.Name = string(d.SkillName)
			failed = verify(d, lib, row, preserved(t.placements(lib, row), d.RevokedHosts))
		}
	} else {
		var saveErr error
		_, failed = t.revoke(p.MagpieItem{Distribution: d, Readers: disclosed.Readers}, disclosed, func(next p.Distribution) error {
			j.Skills[i] = next
			saveErr = t.saveJournal(j)
			return saveErr
		}, verify)
		if saveErr != nil {
			return nil, saveErr
		}
	}
	if failed != nil {
		return nil, t.pause(j, i, failed)
	}
	return slots, nil
}

func (t *Takeover) magpieSlots(d, active p.Distribution, original p.Original, slug string, agents []string, kept []placement) ([]projection.MagpieSlot, error) {
	// Journal 使用 Swift 树摘要。Projection 使用 Discovery 的安装指纹。
	fingerprint, err := discovery.TargetDigest(original.Path)
	if err != nil {
		return nil, err
	}
	retained := make(map[string]string)
	for _, f := range kept {
		if f.link != "" && f.entry.Dir == d.OriginalSourcePath {
			retained[f.entry.AsFound] = f.link
		}
	}
	prior := d
	prior.OriginalAgents, prior.RemainingAgents = sortedAgents(d.OriginalAgents), sortedAgents(d.RemainingAgents)
	if len(retained) != 0 || !d.WasRemovedFromMagpie {
		prior.OriginalContentSHA256, err = discovery.TargetDigest(d.OriginalSourcePath)
		if err != nil {
			return nil, err
		}
	}
	active.RelocatedSourcePath = original.Path
	active.OriginalContentSHA256 = fingerprint
	var slots []projection.MagpieSlot
	for _, host := range d.RevokedHosts {
		a := projection.MagpieSlot{Distribution: active, Host: host, Slug: slug, Original: original, Agents: sortedAgents(agents), Retained: retained}
		if active.GroupName != "" {
			a.Prior = &prior
		} else {
			a.OriginalAgents, a.RemainingAgents = prior.OriginalAgents, prior.RemainingAgents
		}
		slots = append(slots, a)
	}
	return slots, nil
}

func sortedAgents(agents []string) []string {
	out := append([]string{}, agents...)
	slices.Sort(out)
	return out
}
