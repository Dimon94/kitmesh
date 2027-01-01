package takeover

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// Undo 先保存撤销意图。重开后仍按原批次号核对并补齐未完成动作。
func (t *Takeover) Undo(id p.BatchID) (p.Batch, error) {
	t.operation.Lock()
	defer t.operation.Unlock()
	j, err := t.readJournal()
	if err != nil {
		return j.Batch, err
	}
	if id == "" || id != j.BatchID {
		return j.Batch, errors.New("找不到待撤销的接管批次。请重新查看进度")
	}
	if j.Status == p.BatchUndone {
		return j.Batch, nil
	}
	if j.Status != p.BatchUndoing {
		// 旧 Go 账本可能省略根技能的空相对路径。
		if j.Approval != "" {
			for i := range j.Skills {
				d := &j.Skills[i]
				if d.ManagedSourceKey != "" && d.ManagedRelativePath == nil {
					d.ManagedRelativePath = new("")
				}
			}
		}
		j.Status = p.BatchUndoing
		if err := t.saveJournal(&j); err != nil {
			return j.Batch, err
		}
	}

	var blocked []error
	seen := make(map[string]bool)
	for i, d := range j.Skills {
		key := undoKey(d)
		if seen[key] || d.Phase == p.PhaseUndone || len(d.RevokedHosts) == 0 || d.Phase == p.PhasePlanned {
			continue
		}
		seen[key] = true
		unit := []int{i}
		if d.GroupName != "" {
			unit = nil
			for k, member := range j.Skills {
				if member.GroupName == d.GroupName && len(member.RevokedHosts) != 0 && member.Phase != p.PhaseUndone {
					unit = append(unit, k)
				}
			}
		}
		// 旧残链失败仍须核对真实停发状态与恢复依据。
		for _, k := range unit {
			if t.legacyResidualPath(j.Skills[k]) != "" {
				j.Skills[k].Phase = p.PhaseOriginalSecured
				if err := t.saveJournal(&j); err != nil {
					return j.Batch, err
				}
			}
		}
		unit = slices.DeleteFunc(unit, func(k int) bool {
			d := j.Skills[k]
			return d.Phase == p.PhasePlanned || d.Phase == p.PhaseFailed
		})
		if len(unit) == 0 {
			continue
		}
		if err := t.undoUnit(&j, key, unit); err != nil {
			blocked = append(blocked, err)
			for _, k := range unit {
				j.Skills[k].FailureReason = err.Error()
			}
			if err := t.saveJournal(&j); err != nil {
				return j.Batch, errors.Join(errors.Join(blocked...), err)
			}
			continue
		}
		delete(j.UndoCleanup, key)
		for _, k := range unit {
			j.Skills[k].Phase, j.Skills[k].FailureReason = p.PhaseUndone, ""
		}
		if err := t.saveJournal(&j); err != nil {
			return j.Batch, err
		}
	}
	if len(blocked) != 0 {
		return j.Batch, errors.Join(blocked...)
	}
	j.Status = p.BatchUndone
	j.HistoryFailure = ""
	if err := t.saveJournal(&j); err != nil {
		return j.Batch, err
	}
	summary := j.details().TakeoverSummary
	if err := t.audit.RecordOneClickTakeover(summary, audit.TakeoverSuccess); err != nil {
		j.HistoryFailure = err.Error()
		return j.Batch, errors.Join(&HistoryError{err}, t.saveJournal(&j))
	}
	return j.Batch, nil
}

// 同名组共用登记和投影，仍按各自原分发记录恢复。
func undoKey(d p.Distribution) string {
	if d.GroupName != "" {
		return d.GroupName + "/"
	}
	return string(d.SkillName)
}

func (t *Takeover) undoUnit(j *journal, key string, unit []int) error {
	if !j.UndoCleanup[key] {
		distributions := make([]p.Distribution, 0, len(unit))
		for _, i := range unit {
			d := j.Skills[i]
			if err := t.secured(d); err != nil {
				return err
			}
			if d.Phase == p.PhaseOriginalSecured {
				lib, err := t.library()
				if err != nil {
					return err
				}
				row, exists := lib.skill(d.SkillName)
				if exists && !row.OffHere && sameAgents(row.Agents, d.OriginalAgents) {
					continue
				}
				if !revokedList(d, row, exists) {
					return fmt.Errorf("%s：无法核实是否已停发。请核对 Magpie 名单", t.librarySlot(string(d.SkillName)))
				}
				d.Phase = p.PhaseLegacyRevoked
				j.Skills[i] = d
				if err := t.saveJournal(j); err != nil {
					return err
				}
			}
			distributions = append(distributions, d)
		}
		if len(distributions) != 0 {
			if err := t.undoDistributions(j, key, distributions); err != nil {
				return err
			}
		}
		if !slices.ContainsFunc(unit, func(i int) bool { return t.generatedCopy(j, j.Skills[i]) }) {
			return nil
		}
		// 解除已经核实。中断后可继续清理副本，即使上次已删除其中一份。
		if j.UndoCleanup == nil {
			j.UndoCleanup = make(map[string]bool)
		}
		j.UndoCleanup[key] = true
		if err := t.saveJournal(j); err != nil {
			delete(j.UndoCleanup, key)
			return err
		}
	}
	return t.undoCopies(j, unit)
}
