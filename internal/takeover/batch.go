package takeover

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type batchEntry interface {
	Start(p.MagpieScope) (p.Batch, error)
	Current() (p.Batch, error)
	Resume(p.BatchID) (p.Batch, error)
}

var _ batchEntry = (*Takeover)(nil)

// HistoryError 同批次结果一起返回。批次已完成，可继续查看结果。
type HistoryError struct{ Err error }

func (e *HistoryError) Error() string { return e.Err.Error() }
func (e *HistoryError) Unwrap() error { return e.Err }

// BatchDetails 读同一账本的原记录计数和宿主明细。失败数包含本批仍待处理的记录。
type BatchDetails struct {
	p.TakeoverSummary
	Disabled, Unselected int
	Skipped              map[p.DistributionID][]p.Skip
	HistoryFailure       string
}

// Details 只读取当前批次的排除原因及历史写入结果。
func (t *Takeover) Details(id p.BatchID) (BatchDetails, error) {
	j, err := t.readJournal()
	if err != nil {
		return BatchDetails{}, err
	}
	if id == "" || id != j.BatchID {
		return BatchDetails{}, errors.New("找不到当前接管批次。请重新查看接管进度")
	}
	out := j.details()
	out.Skipped = make(map[p.DistributionID][]p.Skip)
	for name, d := range j.Disclosures {
		if len(d.Skipped) > 0 {
			out.Skipped[name] = d.Skipped
		}
	}
	out.HistoryFailure = j.HistoryFailure
	return out, nil
}

func (j *journal) details() BatchDetails {
	out := BatchDetails{TakeoverSummary: p.TakeoverSummary{ToolName: j.ToolName, BackupPath: j.BackupDirectory}}
	for _, d := range j.Skills {
		row := j.Disclosures[d.SkillName]
		switch {
		case row.Disabled:
			out.Disabled++
		case row.Unselected:
			out.Unselected++
		case d.Phase == p.PhaseCompleted:
			out.SucceededCount++
		default:
			out.FailedCount++
		}
	}
	return out
}

// Current 读取批次，不续跑也不改写 running 检查点。空批次用零值表示。
func (t *Takeover) Current() (p.Batch, error) {
	idle := t.operation.TryLock()
	if idle {
		defer t.operation.Unlock()
	}
	j, err := t.readJournal()
	if idle && j.Status == p.BatchRunning {
		j.Status = p.BatchInterrupted
	}
	return j.Batch, err
}

// Start 首写前复核披露。已撤销批次允许用相同范围开启新批。
func (t *Takeover) Start(approved p.MagpieScope) (p.Batch, error) {
	t.operation.Lock()
	defer t.operation.Unlock()
	j, err := t.readJournal()
	if err != nil {
		return j.Batch, err
	}
	raw, err := json.Marshal(approved)
	if err != nil {
		return j.Batch, err
	}
	key := fmt.Sprintf("%x", sha256.Sum256(raw))
	switch j.Status {
	case p.BatchUndoing:
		return j.Batch, errors.New("原批正在等待撤销。请先继续撤销")
	case p.BatchRunning:
		j.Status = p.BatchInterrupted
		fallthrough
	case p.BatchInterrupted:
		if j.Approval != key {
			return j.Batch, errors.New("仍有待处理的接管。请继续或撤销原批")
		}
	}
	if j.Status != p.BatchUndone && j.Approval == key {
		return j.Batch, nil
	}
	if _, ok := t.registry.(committingRegistry); !ok {
		return j.Batch, errors.New("当前登记无法提交。请检查登记后重新预览")
	}
	if err := t.Validate(approved); err != nil {
		return j.Batch, err
	}
	next, err := t.newJournal(approved, key)
	if err != nil {
		return j.Batch, err
	}
	if err := t.saveJournal(&next); err != nil {
		return j.Batch, err
	}
	return t.runBatch(&next)
}

type committingRegistry interface {
	Commit(registry.Change) (p.Records, error)
}

func (t *Takeover) newJournal(scope p.MagpieScope, key string) (journal, error) {
	id := rand.Text()
	j := journal{
		Batch: p.Batch{BatchID: p.BatchID(id), ToolName: "Magpie", CreatedAt: journalTime(),
			BackupDirectory: filepath.Join(scope.BackupDirectory, id), Status: p.BatchRunning},
		Approval: key, Disclosures: make(map[p.DistributionID]disclosure),
	}
	lib, err := t.library()
	if err != nil {
		return j, err
	}
	for _, item := range scope.Items {
		d := item.Distribution
		hosts := scope.Selection.Hosts[d.SkillName]
		row := disclosure{Readers: item.Readers, Levels: make(map[p.Host]p.ExposureLevel), Unselected: len(hosts) == 0 && !item.OffHere}
		for _, s := range scope.Impact.Skipped {
			if s.Location.Dir == d.OriginalSourcePath && (s.Host == "" && item.OffHere || slices.Contains(hosts, s.Host)) {
				row.Skipped = append(row.Skipped, s)
			}
		}
		row.Disabled = item.OffHere || len(hosts) > 0 && len(d.RevokedHosts) == 0 && allDisabled(hosts, item.Claims)
		if len(d.RevokedHosts) == 0 {
			d.Phase = p.PhaseFailed
			if row.Disabled {
				d.FailureReason = "本机已停用，保留原分发与用法"
			} else if row.Unselected {
				d.FailureReason = "本次未选，保留原分发"
			} else {
				d.FailureReason += "。请核对该位置后重新预览"
			}
		} else {
			found, exists := lib.skill(d.SkillName)
			if !exists || !sameAgents(found.Agents, d.OriginalAgents) {
				return j, fmt.Errorf("%s：原名单已变化。请重新预览", d.SkillName)
			}
			facts := t.placements(lib, found)
			row.Placements = placementDigest(facts)
			kept := preserved(facts, d.RevokedHosts)
			row.Retained = placementDigest(kept)
			for _, f := range kept {
				row.RetainedPaths = append(row.RetainedPaths, f.entry.AsFound)
			}
			for _, target := range scope.Impact.Targets {
				if !slices.Contains(t.hostPaths(target.Claim.Host, string(d.SkillName)), target.Path) {
					continue
				}
				if row.Placements != target.Work.EntryDigest {
					return j, fmt.Errorf("%s：原入口或保留项已变化。请重新预览", target.Path)
				}
				row.Levels[target.Claim.Host] = target.Claim.Level
				for _, kept := range target.Preserved {
					if kept.Workspace == "" || slices.Contains(row.RetainedPaths, kept.AsFound) {
						continue
					}
					fact, exists := readPlacement(kept.AsFound)
					if !exists || fact.issue != "" || fact.entry.Dir != kept.Dir {
						return j, fmt.Errorf("%s：保留的项目入口已变化。请重新预览", kept.AsFound)
					}
					if row.Projects == nil {
						row.Projects = make(map[string]string)
					}
					row.Projects[kept.AsFound] = placementDigest([]placement{fact})
				}
			}
		}
		j.Disclosures[d.SkillName] = row
		j.Skills = append(j.Skills, d)
	}
	return j, j.selectGroups(scope.Selection)
}

func allDisabled(hosts []p.Host, claims []p.Claim) bool {
	for _, host := range hosts {
		if !slices.ContainsFunc(claims, func(c p.Claim) bool { return c.Host == host && c.Level == p.Disabled }) {
			return false
		}
	}
	return true
}

func (j *journal) selectGroups(selection p.MagpieSelection) error {
	groups := make(map[string][]int)
	for i, d := range j.Skills {
		if d.GroupName != "" {
			groups[d.GroupName] = append(groups[d.GroupName], i)
		}
	}
	for _, group := range slices.Sorted(maps.Keys(groups)) {
		indices := groups[group]
		var hosts []p.Host
		var selected = -1
		for _, i := range indices {
			d := j.Skills[i]
			hosts = append(hosts, d.RevokedHosts...)
			if selection.Sources[p.GroupID(group)] == d.OriginalSourcePath && d.OriginalSourcePath != "" {
				selected = i
			}
		}
		if len(hosts) == 0 {
			continue
		}
		if selected < 0 || len(j.Skills[selected].RevokedHosts) == 0 {
			return fmt.Errorf("%s：请先选择同名组中将接管的来源", group)
		}
		j.Skills[selected].GroupHosts = slices.Compact(slices.Sorted(slices.Values(hosts)))
	}
	return nil
}

func (t *Takeover) finishBatch(j *journal) (p.Batch, error) {
	j.Status = p.BatchCompleted
	for _, d := range j.Skills {
		if unfinished(d.Phase) {
			j.Status = p.BatchInterrupted
			break
		}
	}
	if err := t.saveJournal(j); err != nil {
		return j.Batch, err
	}
	if j.Status != p.BatchCompleted {
		return j.Batch, nil
	}
	summary := j.details().TakeoverSummary
	outcome := audit.TakeoverComplete
	if summary.FailedCount != 0 {
		outcome = audit.TakeoverPartial
		if summary.SucceededCount == 0 {
			outcome = audit.TakeoverFailed
		}
	}
	if err := t.audit.RecordOneClickTakeover(summary, outcome); err != nil {
		j.HistoryFailure = err.Error()
		return j.Batch, errors.Join(&HistoryError{err}, t.saveJournal(j))
	}
	return j.Batch, nil
}
