package projection

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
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

// indexConsumersRemain 按登记和获准档位判断指引与索引是否仍有消费者。缺行不改变归属。
func indexConsumersRemain(records p.Records, host p.Host, changes []p.Claim) bool {
	if slices.ContainsFunc(changes, func(c p.Claim) bool { return c.Host == host && c.Level == p.Indexed }) {
		return true
	}
	return slices.ContainsFunc(indexed(records, host), func(m p.ManagedSkill) bool {
		return !slices.ContainsFunc(changes, func(c p.Claim) bool { return c.Host == host && c.ID == m.ID })
	})
}

// previewExitBatch 按整批档位安排末位指引。停用先提交，因此同宿主改档有待撤索引行时接手末位撤回。
func (s *Projection) previewExitBatch(targets []p.InstallTarget, records p.Records) {
	var order []p.SkillID
	stops := make(map[p.SkillID]bool)
	var changes []p.Claim
	lastActive := make(map[p.Host]int)
	for i, t := range targets {
		if t.Work.IndexIssue == nil {
			changes = append(changes, t.Claim)
		}
		if t.Claim.Level == p.Disabled && !slices.Contains(order, t.Claim.ID) {
			order = append(order, t.Claim.ID)
		}
		if t.Work.IndexExit != nil && t.Work.IndexIssue == nil {
			lastActive[t.Claim.Host] = i
		}
		if t.Claim.Host == p.Antigravity && t.Claim.Level == p.Disabled {
			stops[t.Claim.ID] = true
		}
	}
	for host, i := range lastActive {
		if !indexConsumersRemain(records, host, changes) {
			t := &targets[i]
			t.Work.IndexExit.Retire = true
			t.Work.IndexFiles = slices.Clone(t.Work.IndexExit.Artifacts)
		}
	}
	var ruleOwner p.SkillID
	if !indexConsumersRemain(records, p.Antigravity, changes) {
		if i, ok := lastActive[p.Antigravity]; ok {
			t := &targets[i]
			index, _ := s.indexTarget(t.Claim.Host, p.IndexMode(t.IndexMode))
			cut, err := planRuleRemoval(index.RulePath, index.Guidance)
			if err != nil {
				t.Work.RuleIssue = new(issue(index.RulePath, err))
			} else if cut.path != "" {
				t.Work.RemoveRulePath = cut.path
				t.Work.RemoveRuleText = index.Guidance
				t.Work.RemoveRuleDigest = bodyHash(cut.before)
			}
		} else {
			for _, id := range slices.Backward(order) {
				if stops[id] {
					ruleOwner = id
					break
				}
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
			t.Work.ExitIssue = new(issue(t.Path, err))
		}
	}
}

// WatchIndex 冻结获准改档使用的表，已提交的撤回才可更新它的摘要。
func (b *ExitBatch) WatchIndex(targets []p.InstallTarget) {
	for _, t := range targets {
		if t.Work.IndexExit != nil {
			scope := indexScopeOf(t)
			b.indexExits[scope] = append(b.indexExits[scope], t)
		}
		if t.Work.IndexDigest != nil {
			name, _ := dataFiles(t.IndexMode)
			b.files[filepath.Join(t.IndexPath, name)] = *t.Work.IndexDigest
		}
		if path := t.Work.RemoveRulePath; path != "" {
			b.files[path] = t.Work.RemoveRuleDigest
			b.rules[path] = true
		}
	}
}

// ExitBatch 承接同一次确认内已提交的登记和共享实物字节。每次撤回只产出候选状态，提交成功才采用。
type ExitBatch struct {
	Records    p.Records
	files      map[string]string
	rules      map[string]bool
	indexExits map[indexBatchScope][]p.InstallTarget
}

func NewExitBatch(records p.Records, scopes []p.ExitScope) ExitBatch {
	batch := ExitBatch{Records: records, files: make(map[string]string), rules: make(map[string]bool), indexExits: make(map[indexBatchScope][]p.InstallTarget)}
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
	next := ExitBatch{Records: batch.Records, files: maps.Clone(batch.files), rules: batch.rules, indexExits: batch.indexExits}
	maps.Copy(next.files, written)
	return w, next
}
