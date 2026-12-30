package projection

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// PreviewPersonalExit 列出已选入口和实际待撤产物。解除同时核对无主张的宿主，避免遗留入口失去管理。
func (s *Projection) PreviewPersonalExit(scope p.ExitScope, records p.Records, m p.ManagedSkill, original p.Original) p.Impact {
	impact := p.Impact{Operation: p.PersonalLevel}
	if scope.Release {
		impact.Operation = p.ReleaseManaged
	}
	for _, entry := range scope.Entries(discovery.Roots(s.locations.Home), m.DirectorySlug) {
		claim := p.Claim{ID: m.ID, Host: entry.Host, Level: p.Disabled}
		t, residue, issue := s.releaseTarget(claim, original, m, records)
		if issue == nil {
			issue = t.Work.RuleIssue
		}
		if issue != nil {
			impact.Skipped = append(impact.Skipped, p.Skip{Host: entry.Host, Issue: *issue})
			continue
		}

		// 仅其它按需消费者依赖的现有指引属于保留项。
		if t.RulePath != "" && !t.Work.AppendRule &&
			slices.ContainsFunc(indexed(records, entry.Host), func(other p.ManagedSkill) bool { return other.ID != m.ID }) {
			if _, found, _ := ruleRead(t.RulePath, t.Guidance); found {
				t.Work.RuleIssue = &p.Issue{Path: t.RulePath, Reason: "其他按需技能仍在使用此指引。"}
			}
		}
		// 不把已缺失的未登记宿主交给写入，仍在回执中保留核对结果。
		if scope.Release && !residue && !slices.ContainsFunc(scope.Claims, func(c p.Claim) bool { return c.Host == entry.Host }) {
			impact.Skipped = append(impact.Skipped, p.Skip{Host: entry.Host, Issue: p.Issue{Path: entry.Path}})
			continue
		}
		impact.Targets = append(impact.Targets, t)
	}
	return impact
}

// verifyRecordOnlyExit 只生成逐宿主空盘回执，不重建整表或要求其他技能的查询工具。
func (s *Projection) verifyRecordOnlyExit(w *p.Withdrawal, scope p.ExitScope, records p.Records) {
	m, owned := managed(records, scope.ID)
	if !owned {
		w.Failed = append(w.Failed, p.Issue{Path: string(scope.ID.Source), Reason: "接管记录已变化。请重新检查。"})
		return
	}
	for _, h := range s.ExitResidue(records, m) {
		w.Failed = append(w.Failed, h.Gaps...)
		for _, path := range []string{h.Entry, h.Rule} {
			if path != "" {
				w.Failed = append(w.Failed, p.Issue{Path: path, Reason: "失联原件仍有待撤产物。请处理后重查。"})
			}
		}
		for _, row := range h.Rows {
			w.Failed = append(w.Failed, p.Issue{Path: row.File, Reason: fmt.Sprintf("索引第 %d 行仍指向失联原件。请处理后重查。", row.Row)})
		}
	}
	if len(w.Failed) == 0 {
		w.Verified = scope.Entries(discovery.Roots(s.locations.Home), m.DirectorySlug)
		for _, e := range w.Verified {
			w.Missing = append(w.Missing, e.Path)
		}
	}
}

type exitRuleCut struct {
	path       string
	before     []byte
	start, end int
	removeFile bool
}

type exitTargetPatch struct {
	index []exitIndexCut
	rule  exitRuleCut
}

func (patch exitTargetPatch) apply(w *p.Withdrawal) error {
	if r := patch.rule; r.path != "" {
		if err := applyRuleRemoval(r.path, r.before, r.start, r.end, r.removeFile); err != nil {
			return err
		}
		w.Removed = append(w.Removed, r.path)
	}
	for _, cut := range patch.index {
		if cut.digest == "" {
			continue
		}
		if err := extendIndex(cut.path, cut.before, cut.after); err != nil {
			return err
		}
		w.Removed = append(w.Removed, cut.path)
	}
	return nil
}

func (s *Projection) prepareExitTarget(c p.Claim, o p.Original, m p.ManagedSkill, records p.Records, rule exitRulePolicy) (p.InstallTarget, exitTargetPatch, error) {
	index, err := s.indexTarget(c.Host, p.StaticIndex)
	t := choice(c, o, m.CheckoutRoot, m.DirectorySlug, p.Profile{Host: c.Host, Root: s.hostRoot(c.Host)}, records.IndexModes[c.Host])
	var patch exitTargetPatch
	if err != nil {
		return t, patch, err
	}
	indexExists, err := directory(t.IndexPath)
	if err != nil {
		return t, patch, err
	}
	if indexExists {
		path := filepath.Join(t.IndexPath, markerName)
		if owner, err := readMarker(path); err != nil || owner != indexOwner(c.Host) {
			return t, patch, blocked(path, "无法核实该索引的宿主及归属。请核对后重新选择。")
		}
	}
	if t.Work.EntryFiles, err = removeEntry(t, false); err != nil {
		return t, patch, err
	}
	hasTable := false
	for _, mode := range []string{catalogMode, cliMode} {
		name, _ := dataFiles(mode)
		disk, err := readExitIndex(filepath.Join(t.IndexPath, name), mode)
		if err != nil {
			return t, patch, err
		}
		hasTable = hasTable || disk.data != nil
		cut, err := exitIndexRow(disk, mode, filepath.Join(t.Path, "SKILL.md"))
		if err != nil {
			return t, patch, err
		}
		patch.index = append(patch.index, cut)
		if cut.digest != "" {
			t.Work.IndexFiles = append(t.Work.IndexFiles, cut.path)
		}
	}
	if indexExists && !hasTable {
		return t, patch, blocked(t.IndexPath, "索引缺少数据文件。请核对后重新选择。")
	}
	t.Work.AddIndexRow = len(t.Work.IndexFiles) > 0
	t.RulePath, t.Guidance, t.Undo = index.RulePath, index.Guidance, index.Undo
	otherConsumers := slices.ContainsFunc(indexed(records, c.Host), func(other p.ManagedSkill) bool { return other.ID != m.ID })
	var ruleDigest string
	if t.RulePath != "" && (rule == exitRuleRemove || rule == exitRuleCurrent && !otherConsumers) {
		before, found, err := ruleRead(t.RulePath, t.Guidance)
		if err != nil {
			return t, patch, err
		}
		if found {
			head, end, removeFile, err := ruleRemovalRange(t.RulePath, t.Guidance, before)
			if err != nil {
				return t, patch, err
			}
			t.Work.AppendRule = true
			ruleDigest = bodyHash(before[head:end])
			patch.rule = exitRuleCut{t.RulePath, before, head, end, removeFile}
		}
	}
	t.Work.ExitDigest = bodyHash([]byte(exitIndexFingerprint(patch.index) + "\x00" + ruleDigest))
	return t, patch, nil
}
