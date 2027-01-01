package takeover

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type undoProjection struct {
	scope, release p.ExitScope
	active         p.Distribution
	original       p.Original
	roots          []p.Original
}

func (t *Takeover) undoDistributions(j *journal, key string, ds []p.Distribution) error {
	records, err := t.records()
	if err != nil {
		return err
	}
	change, err := t.undoProjection(j, key, ds, records)
	if err != nil {
		return err
	}
	lib, err := t.library()
	if err != nil {
		return err
	}
	batch, slots, err := t.undoSlots(j, ds, change, lib)
	if err != nil {
		return err
	}
	var staged []projection.MagpieSlot
	for _, slot := range slots {
		row, found := lib.skill(p.DistributionID(slot.Slug))
		if found {
			path := t.hostPaths(slot.Host, slot.Slug)[0]
			original, _, err := t.original(row)
			if err == nil {
				if _, owned := t.ownedPlacement(row, path, original.Path); owned {
					// 官方进程已接手此原位，只补后续撤回。
					continue
				}
			}
		}
		if err := t.projection.StageMagpie(batch, slot); err != nil {
			return errors.Join(err, t.putBackMagpie(j, ds, change, staged))
		}
		staged = append(staged, slot)
	}
	for _, d := range ds {
		if err := t.Restore(d); err != nil {
			return errors.Join(fmt.Errorf("%s：恢复原分发受阻：%w", t.librarySlot(string(d.SkillName)), err),
				t.putBackMagpie(j, ds, change, staged))
		}
	}
	lib, err = t.library()
	if err != nil {
		return err
	}
	batch, slots, err = t.undoSlots(j, ds, change, lib)
	if err != nil || len(slots) == 0 {
		return err
	}
	w := t.projection.WithdrawMagpie(batch, change.scope, slots)
	if len(w.Failed) != 0 {
		return fmt.Errorf("%s：%s", w.Failed[0].Path, w.Failed[0].Detail())
	}
	if len(w.NotRun) != 0 {
		return fmt.Errorf("%s：本批入口尚未撤回", w.NotRun[0])
	}
	if len(change.release.Claims) == 0 {
		return nil
	}
	writer, ok := t.registry.(committingRegistry)
	if !ok {
		return errors.New("当前登记无法提交。请恢复登记后继续撤销")
	}
	_, err = writer.Commit(registry.FinishMagpieExit(change.release, w, true, change.roots))
	return err
}

func (t *Takeover) putBackMagpie(j *journal, ds []p.Distribution, change undoProjection, staged []projection.MagpieSlot) error {
	if len(staged) == 0 {
		return nil
	}
	lib, err := t.library()
	if err != nil {
		return err
	}
	batch, slots, err := t.undoSlots(j, ds, change, lib)
	if err != nil {
		return err
	}
	var failures []error
	for _, slot := range slots {
		if !slices.ContainsFunc(staged, func(s projection.MagpieSlot) bool { return s.Host == slot.Host }) {
			continue
		}
		handedOff := true
		for _, d := range ds {
			if !slices.Contains(d.RevokedHosts, slot.Host) {
				continue
			}
			row, found := lib.skill(d.SkillName)
			handedOff = handedOff && revokedList(d, row, found)
		}
		if handedOff {
			failures = append(failures, t.projection.RestoreMagpie(batch, slot))
		}
	}
	return errors.Join(failures...)
}

// Projection 核对入口及目录指纹。原分发树的原始摘要仍由账本和 Restore 核对。
func (t *Takeover) undoSlots(j *journal, ds []p.Distribution, change undoProjection, lib magpieLibrary) (p.Batch, []projection.MagpieSlot, error) {
	batch := j.Batch
	batch.Skills = slices.Clone(batch.Skills)
	active := change.active
	active.RelocatedSourcePath = change.original.Path
	legacy := make(map[p.DistributionID]p.Distribution)
	names := make(map[p.DistributionID][]string)
	retained := make(map[p.DistributionID]map[string]string)
	for _, d := range ds {
		row, found := lib.skill(d.SkillName)
		if !found {
			row.Name = string(d.SkillName)
		}
		kept, err := t.undoRetained(j, ds, d, lib, row)
		if err != nil {
			return batch, nil, err
		}
		links := make(map[string]string)
		for _, f := range kept {
			if f.link != "" && f.entry.Dir == d.OriginalSourcePath {
				links[f.entry.AsFound] = f.link
			}
		}
		if found || !d.WasRemovedFromMagpie {
			d.OriginalContentSHA256, err = discovery.TargetDigest(d.OriginalSourcePath)
			if err != nil {
				return batch, nil, err
			}
		}
		switch {
		case found && !row.OffHere && sameAgents(row.Agents, d.OriginalAgents):
			names[d.SkillName] = d.OriginalAgents
		case revokedList(d, row, found):
			names[d.SkillName] = append([]string{}, d.RemainingAgents...)
		case found && !row.OffHere:
			names[d.SkillName] = row.Agents
		}
		retained[d.SkillName], legacy[d.SkillName] = links, d
		if d.SkillName == active.SkillName {
			active.OriginalContentSHA256 = d.OriginalContentSHA256
		}
	}
	slug := cmp.Or(active.GroupName, string(active.SkillName))
	var slots []projection.MagpieSlot
	for _, claim := range change.scope.Claims {
		var prior p.Distribution
		for _, d := range ds {
			if slices.Contains(d.RevokedHosts, claim.Host) && (prior.SkillName == "" || string(d.SkillName) == slug) {
				prior = legacy[d.SkillName]
			}
		}
		slot := projection.MagpieSlot{Distribution: active, Host: claim.Host, Original: change.original, Slug: slug,
			Agents: names[prior.SkillName], Retained: retained[prior.SkillName]}
		if active.GroupName != "" {
			slot.Prior = &prior
		}
		if claim.Host == p.Antigravity && slices.Equal(slot.Agents, prior.OriginalAgents) {
			path := t.hostPaths(claim.Host, string(prior.SkillName))[0]
			if info, err := os.Lstat(path); err == nil && info.IsDir() {
				row, _ := lib.skill(prior.SkillName)
				if _, owned := t.ownedPlacement(row, path, prior.OriginalSourcePath); owned {
					slot.RestoredCopyDigest, err = discovery.TargetDigest(p.CanonicalPath(path))
					if err != nil {
						return batch, nil, err
					}
				}
			}
		}
		slots = append(slots, slot)
	}
	for i, d := range batch.Skills {
		switch {
		case d.SkillName == active.SkillName:
			batch.Skills[i] = active
		case legacy[d.SkillName].SkillName != "":
			batch.Skills[i] = legacy[d.SkillName]
		}
	}
	// 所选来源也可能是该宿主的原分发。其独立名单仍保留在同一条记录。
	for i := range slots {
		if prior := slots[i].Prior; prior != nil && prior.SkillName == active.SkillName {
			slots[i].Prior = &active
		}
	}
	return batch, slots, nil
}

func (t *Takeover) undoRetained(j *journal, ds []p.Distribution, d p.Distribution, lib magpieLibrary, row magpieSkill) ([]placement, error) {
	disclosed := j.Disclosures[d.SkillName]
	for _, sibling := range ds {
		if d.GroupName == "" {
			break
		}
		for _, host := range sibling.RevokedHosts {
			disclosed.siblingPaths = append(disclosed.siblingPaths, t.hostPaths(host, d.GroupName)[0])
		}
	}
	kept := disclosed.kept(t.placements(lib, row), d.RevokedHosts)
	if disclosed.Retained != "" && disclosed.Retained != placementDigest(kept) {
		return nil, fmt.Errorf("%s：保留入口已变化。请核对原位置 %v", t.librarySlot(string(d.SkillName)), disclosed.RetainedPaths)
	}
	for _, path := range slices.Sorted(maps.Keys(disclosed.Projects)) {
		fact, found := readPlacement(path)
		if !found || fact.issue != "" || placementDigest([]placement{fact}) != disclosed.Projects[path] {
			return nil, fmt.Errorf("%s：保留的项目入口已变化。请核对原位置", path)
		}
	}
	return kept, nil
}
