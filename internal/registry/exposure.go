package registry

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ p.SetExposure[Change]        = SetExposure
	_ p.SetProjectExposure[Change] = SetProjectExposure
	_ p.SetIndexMode[Change]       = SetIndexMode
	_ p.FinishExit[Change]         = FinishExit
)

type surfaceChange struct {
	exposure []p.Claim
	projects *[]p.ProjectClaim
	mode     *indexSelection
	exit     *exitChange
}

type indexSelection struct {
	host p.Host
	mode p.IndexMode
}

type exitChange struct {
	approved p.ExitScope
	result   p.Withdrawal
}

// SetExposure 保存已接管技能的启用档位。恢复时传入 Claim.ResumeLevel 的结果。
func SetExposure(items []p.Claim) Change { return Change{surface: &surfaceChange{exposure: items}} }

// SetProjectExposure 按规范技能路径和宿主保存例外。常驻移除相应例外。
func SetProjectExposure(items []p.ProjectClaim) Change {
	return Change{surface: &surfaceChange{projects: &items}}
}

func SetIndexMode(host p.Host, mode p.IndexMode) Change {
	return Change{surface: &surfaceChange{mode: &indexSelection{host: host, mode: mode}}}
}

// FinishExit 保存已核实的撤回结果。作用域和结果来自同一次撤回复核。
func FinishExit(approved p.ExitScope, result p.Withdrawal) Change {
	return Change{surface: &surfaceChange{exit: &exitChange{approved: approved, result: result}}}
}

func (d *document) applySurface(c surfaceChange, support string) (bool, int, error) {
	state, err := prepareManaged(d.Other)
	if err != nil {
		return false, 0, err
	}
	switch {
	case c.exit != nil:
		err = state.finishExit(*c.exit, d.Roots, support)
	case c.mode != nil:
		err = state.setIndexMode(*c.mode)
	case c.projects != nil:
		err = state.setProjects(*c.projects)
	default:
		err = state.setExposure(c.exposure)
	}
	if err != nil || !state.changed {
		return false, 0, err
	}
	d.Other, err = state.encode()
	return true, state.migrateFrom, err
}

func (s *managedRecords) setExposure(items []p.Claim) error {
	seen := make(map[claimSlot]bool, len(items))
	for _, item := range items {
		if item.Level == p.Unselected {
			continue
		}
		slot := claimSlot{item.ID, item.Host}
		if seen[slot] {
			return fmt.Errorf("%s %s 的主张重复。请核对选择。", item.ID.Source, item.Host)
		}
		seen[slot] = true
		if _, managed := s.byID[item.ID]; !managed {
			return fmt.Errorf("%s/%s 缺少接管关系。请核实原件后接管。", item.ID.Source, item.ID.RelativeDir)
		}
		if item.Level == p.Disabled {
			return fmt.Errorf("%s/%s 的 %s 档位须先核实撤回。请使用停用操作。", item.ID.Source, item.ID.RelativeDir, item.Host)
		}
		if err := s.setClaim(item); err != nil {
			return err
		}
	}
	return nil
}

func (s *managedRecords) setClaim(item p.Claim) error {
	claim := visibilityClaim{claimFields: claimFields{
		skill: skill{Source: item.ID.Source, Relative: &item.ID.RelativeDir},
		Host:  item.Host, Level: item.Level,
	}}
	if item.PreviousLevel != p.Unselected {
		claim.Previous = &item.PreviousLevel
	}
	slot := claimSlot{item.ID, item.Host}
	i, exists := s.claimSlots[slot]
	if exists {
		var old visibilityClaim
		if err := json.Unmarshal(s.claims[i], &old); err != nil {
			return err
		}
		if old.Level == item.Level {
			return nil
		}
		claim.Extra = old.Extra
	}
	data, err := json.Marshal(claim)
	if err != nil {
		return err
	}
	if exists {
		s.claims[i] = data
	} else {
		s.claimSlots[slot] = len(s.claims)
		s.claims = append(s.claims, data)
	}
	s.changed = true
	return nil
}

func (s *managedRecords) setProjects(items []p.ProjectClaim) error {
	slots := []projectClaim{}
	if raw := s.fields["projectVisibilityClaims"]; s.migrateFrom == 0 && raw != nil {
		if err := json.Unmarshal(raw, &slots); err != nil {
			return err
		}
	}
	seen := make(map[projectSlot]bool, len(items))
	for _, item := range items {
		if reason := item.Host.ProjectSupport().Rejection(item.Level); reason != "" {
			return fmt.Errorf("%s 的项目档位无法保存。%s", item.Path, reason)
		}
		if !absolute(string(item.Path)) {
			return fmt.Errorf("%s 不是规范技能路径。请重新选择实际项目入口。", item.Path)
		}
		key := projectSlot{item.Path, item.Host}
		if seen[key] {
			return fmt.Errorf("%s 的 %s 项目主张重复。请核对选择。", item.Path, item.Host)
		}
		seen[key] = true
		i := slices.IndexFunc(slots, func(old projectClaim) bool { return old.Path == item.Path && old.Host == item.Host })
		switch {
		case item.Level == p.Direct && i >= 0:
			slots = slices.Delete(slots, i, i+1)
		case item.Level == p.Direct || i >= 0 && slots[i].Level == item.Level:
			continue
		case i >= 0:
			slots[i].Level = item.Level
		default:
			slots = append(slots, projectClaim{Path: item.Path, Host: item.Host, Level: item.Level})
		}
		s.changed = true
	}
	if !s.changed {
		return nil
	}
	raw, err := json.Marshal(slots)
	s.fields["projectVisibilityClaims"] = raw
	return err
}

func (s *managedRecords) setIndexMode(selection indexSelection) error {
	host, mode := selection.host, selection.mode
	if !validHost(host) || mode != p.IndexCatalog && mode != p.IndexCLITop5 {
		return fmt.Errorf("%s 的索引模式 %q 无效。请选择静态表或命令索引。", host, mode)
	}
	modes := make(map[p.Host]p.IndexMode)
	if raw := s.fields["indexModes"]; s.migrateFrom == 0 && raw != nil {
		if err := json.Unmarshal(raw, &modes); err != nil {
			return err
		}
	}
	old := modes[host]
	if mode == old || old == "" && mode == p.IndexCatalog {
		return nil
	}
	modes[host], s.changed = mode, true
	raw, err := json.Marshal(modes)
	s.fields["indexModes"] = raw
	return err
}

func (s *managedRecords) finishExit(c exitChange, roots []jsontext.Value, support string) error {
	scope := c.approved
	release := scope.Operation == p.ReleaseManagement
	if !release && scope.Operation != p.DisableExposure || len(scope.Managed) == 0 || !release && len(scope.Targets) == 0 {
		return errors.New("退出范围缺少接管关系或停用槽。请重新选择。")
	}

	expected := make(map[p.SkillID]bool, len(scope.Managed))
	for _, m := range scope.Managed {
		stored, exists := s.byID[m.ID]
		current, _ := stored.record()
		if !exists || !reflect.DeepEqual(current, m) {
			return fmt.Errorf("%s/%s 的接管关系已变化。请重查后重新选择。", m.ID.Source, m.ID.RelativeDir)
		}
		expected[m.ID] = true
	}

	selected := make(map[claimSlot]p.Claim, len(scope.Targets))
	for _, target := range scope.Targets {
		claim := target.Claim
		key := claimSlot{claim.ID, claim.Host}
		if !expected[claim.ID] || !release && claim.Level == p.Disabled {
			return fmt.Errorf("%s/%s 的 %s 主张不在退出范围。请重新选择。", claim.ID.Source, claim.ID.RelativeDir, claim.Host)
		}
		if _, duplicate := selected[key]; duplicate {
			return fmt.Errorf("%s/%s 的 %s 退出主张重复。请重新选择。", claim.ID.Source, claim.ID.RelativeDir, claim.Host)
		}
		selected[key] = claim
	}
	remainingClaims := s.claims[:0:0]
	for _, raw := range s.claims {
		var stored visibilityClaim
		if err := json.Unmarshal(raw, &stored); err != nil {
			return err
		}
		id, _ := stored.id()
		key := claimSlot{id, stored.Host}
		claim, chosen := selected[key]
		if !chosen && !(release && expected[id]) {
			if release {
				remainingClaims = append(remainingClaims, raw)
			}
			continue
		}
		var previous p.ExposureLevel
		if stored.Previous != nil {
			previous = *stored.Previous
		}
		if !chosen || claim.Level != stored.Level || claim.PreviousLevel != previous {
			return fmt.Errorf("%s/%s 的 %s 主张已变化。请重查后重新选择。", id.Source, id.RelativeDir, stored.Host)
		}
		delete(selected, key)
	}
	if len(selected) != 0 {
		return errors.New("所选退出主张已变化。请重查后重新选择。")
	}

	if scope.RegistryOnly != nil {
		if err := checkRegistryOnly(scope, roots, support); err != nil {
			return err
		}
	}
	if err := verifyWithdrawal(scope, c.result); err != nil {
		return err
	}
	if !release {
		for _, target := range scope.Targets {
			claim := target.Claim
			claim.PreviousLevel, claim.Level = claim.Level, p.Disabled
			if err := s.setClaim(claim); err != nil {
				return err
			}
		}
		return nil
	}
	remainingManaged := s.managed[:0]
	for _, raw := range s.managed {
		var m managedSkill
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		id, _ := m.id()
		if !expected[id] {
			remainingManaged = append(remainingManaged, raw)
		}
	}
	s.managed, s.claims, s.changed = remainingManaged, remainingClaims, true
	return nil
}

func checkRegistryOnly(scope p.ExitScope, roots []jsontext.Value, support string) error {
	original := *scope.RegistryOnly
	blocked := fmt.Errorf("%s 的失联接管尚不满足只去登记的条件。请核实原件、档位或剩余产物后重查。", original.Path)
	if scope.Operation != p.ReleaseManagement || len(scope.Managed) != 1 || len(scope.Targets) == 0 ||
		len(scope.Withdraw) != 0 || len(scope.IndexChanges) != 0 {
		return blocked
	}
	m := scope.Managed[0]
	if len(m.SharedLinks) != 0 || p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir))) != original.Path {
		return blocked
	}
	for _, target := range scope.Targets {
		if target.Claim.Level != p.Disabled {
			return blocked
		}
	}
	found := false
	for _, raw := range roots {
		var root rootRecord
		if err := json.Unmarshal(raw, &root); err != nil {
			return err
		}
		var anchor *p.DirectoryAnchor
		if root.Local != nil {
			value := root.Local.value()
			anchor = &value
		}
		if root.Path == original.Path {
			found = (anchor != nil || retainedCheckout(support, root.Path)) &&
				root.AsFound == original.AsFound && reflect.DeepEqual(anchor, original.Anchor)
		} else if original.Anchor != nil && reflect.DeepEqual(anchor, original.Anchor) {
			return blocked
		}
	}
	if !found {
		return blocked
	}
	return nil
}

type withdrawalSlot struct {
	host p.Host
	kind p.ExitArtifactKind
	path string
}

func verifyWithdrawal(scope p.ExitScope, result p.Withdrawal) error {
	if !result.Verified {
		return errors.New("撤回范围尚未核实。请重查入口、索引和规则后重新选择。")
	}
	reported := make(map[withdrawalSlot]p.WithdrawalState, len(result.Items))
	for _, item := range result.Items {
		key := withdrawalSlot{item.Host, item.Kind, item.Path}
		if _, duplicate := reported[key]; duplicate || len(item.Issues) != 0 {
			return fmt.Errorf("%s 的 %s 撤回结果未获核实。请重查后重新选择。", item.Path, item.Host)
		}
		reported[key] = item.State
	}
	checked := make(map[withdrawalSlot]bool, len(reported))
	verify := func(host p.Host, kind p.ExitArtifactKind, path string, want p.WithdrawalState, allowAbsent bool) error {
		key := withdrawalSlot{host, kind, path}
		state := reported[key]
		if state != want && !(allowAbsent && state == p.WithdrawalAbsent) {
			return fmt.Errorf("%s 的 %s 撤回结果未获核实。请重查后重新选择。", path, host)
		}
		checked[key] = true
		return nil
	}
	for _, artifact := range scope.Withdraw {
		if err := verify(artifact.Host, artifact.Kind, artifact.Path, p.WithdrawalRemoved, true); err != nil {
			return err
		}
	}
	for _, change := range scope.IndexChanges {
		if err := verify(change.Host, p.ExitIndex, change.Path, p.WithdrawalRemoved, len(change.After.Rows) == 0); err != nil {
			return err
		}
	}
	for _, artifact := range scope.Preserve {
		if err := verify(artifact.Host, artifact.Kind, artifact.Path, p.WithdrawalPreserved, false); err != nil {
			return err
		}
	}
	for _, artifact := range scope.Absent {
		if err := verify(artifact.Host, artifact.Kind, artifact.Path, p.WithdrawalAbsent, false); err != nil {
			return err
		}
	}
	for _, item := range result.Items {
		if !checked[withdrawalSlot{item.Host, item.Kind, item.Path}] {
			return fmt.Errorf("%s 的 %s 撤回结果超出确认范围。请重查后重新选择。", item.Path, item.Host)
		}
	}
	return nil
}
