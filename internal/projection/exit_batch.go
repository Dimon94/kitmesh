package projection

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type exitRulePolicy uint8

const (
	exitRuleCurrent exitRulePolicy = iota
	exitRuleKeep
	exitRuleRemove
)

// previewExitBatch 按技能首次入批的次序安排宿主独占指引。最后一个所选技能负责撤除；存在未选消费者时全批保留。
func (s *Projection) previewExitBatch(targets []p.InstallTarget, records p.Records) {
	var order []p.SkillID
	selected := map[p.Host]map[p.SkillID]bool{}
	for _, t := range targets {
		if t.Claim.Level != p.Disabled {
			continue
		}
		id, host := t.Claim.ID, t.Claim.Host
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
		if selected[host] == nil {
			selected[host] = map[p.SkillID]bool{}
		}
		selected[host][id] = true
	}
	var ruleOwner p.SkillID
	if slots := selected[p.Antigravity]; len(slots) != 0 &&
		!slices.ContainsFunc(indexed(records, p.Antigravity), func(m p.ManagedSkill) bool { return !slots[m.ID] }) {
		for _, id := range slices.Backward(order) {
			if slots[id] {
				ruleOwner = id
				break
			}
		}
	}
	for i := range targets {
		t := &targets[i]
		if t.Claim.Level != p.Disabled {
			continue
		}
		rule := exitRuleCurrent
		if t.Claim.Host == p.Antigravity {
			rule = exitRuleKeep
			if t.Claim.ID == ruleOwner {
				rule = exitRuleRemove
			}
		}
		m, _ := managed(records, t.Claim.ID)
		planned, _, err := s.prepareExitTarget(t.Claim, t.Original, m, records, rule)
		t.RulePath, t.Guidance, t.Undo = planned.RulePath, planned.Guidance, planned.Undo
		t.Work.ExitDigest = planned.Work.ExitDigest
		t.Work.IndexFiles, t.Work.AddIndexRow = planned.Work.IndexFiles, planned.Work.AddIndexRow
		t.Work.AppendRule = planned.Work.AppendRule
		t.Work.KeepExitRule = rule == exitRuleKeep
		if err != nil {
			t.Work.ExitDigest = "unverified"
		}
	}
}

// ExitBatch 承接同一次确认内已提交的登记和共享实物字节。每次撤回只产出候选状态，提交成功才采用。
type ExitBatch struct {
	Records p.Records
	files   map[string]string
	rules   map[string]bool
}

func NewExitBatch(records p.Records, scopes []p.ExitScope) ExitBatch {
	batch := ExitBatch{Records: records, files: make(map[string]string), rules: make(map[string]bool)}
	for _, scope := range scopes {
		for _, target := range scope.Targets {
			if target.Work.AppendRule {
				batch.rules[target.RulePath] = true
			}
		}
	}
	return batch
}

func (b *ExitBatch) matches(records p.Records) bool {
	want := b.Records
	return want.SchemaVersion == records.SchemaVersion &&
		reflect.DeepEqual(want.Claims, records.Claims) && reflect.DeepEqual(want.Managed, records.Managed) &&
		reflect.DeepEqual(want.Originals, records.Originals) && maps.Equal(want.IndexModes, records.IndexModes)
}

func exitFileDigest(data []byte) string {
	if data == nil {
		return ""
	}
	return bodyHash(data)
}

func (b *ExitBatch) track(path string, before []byte, message string) error {
	digest := exitFileDigest(before)
	if expected, ok := b.files[path]; ok && expected != digest {
		return blocked(path, message)
	}
	b.files[path] = digest
	return nil
}

func (b *ExitBatch) trackPatch(target p.InstallTarget, patch exitTargetPatch, written map[string]string) error {
	for _, cut := range patch.index {
		if err := b.track(cut.path, cut.before, "批量撤回期间索引表已变化。请保留当前表并重新确认。"); err != nil {
			return err
		}
		if cut.digest != "" {
			written[cut.path] = bodyHash(cut.after)
		}
	}
	path := target.RulePath
	if !b.rules[path] {
		return nil
	}
	rule := patch.rule
	before := rule.before
	if rule.path == "" {
		var err error
		before, err = readRegular(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := b.track(path, before, "批量撤回期间个人指引已变化。请保留当前文件并重新确认。"); err != nil {
		return err
	}
	if rule.path != "" {
		written[path] = ""
		if !rule.removeFile {
			after := append(bytes.Clone(before[:rule.start]), before[rule.end:]...)
			written[path] = bodyHash(after)
		}
	}
	return nil
}

func (s *Projection) WithdrawNext(approved p.ExitScope, batch *ExitBatch) (p.Withdrawal, ExitBatch) {
	written := make(map[string]string)
	w := s.withdraw(approved, false, false, batch, written)
	next := ExitBatch{Records: batch.Records, files: maps.Clone(batch.files), rules: batch.rules}
	maps.Copy(next.files, written)
	return w, next
}
