package registry

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ p.SetExposure[Change]        = SetExposure
	_ p.SetProjectExposure[Change] = SetProjectExposure
	_ p.SetIndexMode[Change]       = SetIndexMode
	_ p.FinishExit[Change]         = FinishExit
)

type exposureChange struct {
	claims     []p.Claim
	projects   []p.ProjectClaim
	host       p.Host
	mode       p.IndexMode
	exit       *p.ExitScope
	withdrawal p.Withdrawal
}

// SetExposure 只改已接管技能的所选宿主槽，启用时清除 previousLevel。
// 停用须先撤回宿主入口，只经 FinishExit 提交；本入口遇到任一停用槽整批拒绝。
// 停用槽传 Unselected 表示恢复，按 Claim.Restored 取上次启用档。调用方传入的 PreviousLevel 不生效。
func SetExposure(items []p.Claim) Change {
	return Change{exposure: &exposureChange{claims: append([]p.Claim{}, items...)}}
}

// SetProjectExposure 按规范技能路径与宿主保存项目主张。常驻自动是项目缺省，提交时撤掉该例外。
// 前提：本函数不核对项目根与技能身份。调用方只能传 projection.ApplyProject 已按项目入口绑定、且全部读回无 Issues 的目标。
func SetProjectExposure(items []p.ProjectClaim) Change {
	return Change{exposure: &exposureChange{projects: append([]p.ProjectClaim{}, items...)}}
}

// SetIndexMode 只改所选宿主的个人索引偏好。
func SetIndexMode(host p.Host, mode p.IndexMode) Change {
	return Change{exposure: &exposureChange{host: host, mode: mode}}
}

// FinishExit 只接受已完成的撤回结果。Release 为假时统一停用所列槽，为真时移除接管关系和全部主张，保留原件登记。
func FinishExit(approved p.ExitScope, result p.Withdrawal) Change {
	return Change{exposure: &exposureChange{exit: &approved, withdrawal: result}}
}

// expose 在需要 v3 字段时沿用首装的升级路径，返回迁移来源版本。
func (d *document) expose(e exposureChange, home string) (int, error) {
	s, err := prepareInstall(d.Other)
	if err != nil {
		return 0, err
	}
	var changed bool
	switch {
	case e.exit != nil:
		changed, err = s.finishExit(*e.exit, e.withdrawal, d.Roots, home)
	case e.claims != nil:
		changed, err = s.setClaims(e.claims, false)
	case e.projects != nil:
		changed, err = s.setProjects(e.projects)
	case e.host != "" || e.mode != "":
		changed, err = s.setMode(e.host, e.mode)
	default:
		err = errors.New("没有选中的项目技能。请选择要调整的技能和宿主。")
	}
	if err != nil {
		return 0, err
	}
	if !changed {
		return 0, ErrNoChange
	}
	if d.Other, err = s.encode(); err != nil {
		return 0, err
	}
	return s.migrateFrom, nil
}

func (s *installRecords) claimAt(slot claimSlot) (int, visibilityClaim, error) {
	for i, raw := range s.claims {
		var c visibilityClaim
		if err := json.Unmarshal(raw, &c); err != nil {
			return 0, c, err
		}
		if id, _ := c.id(); id == slot.id && c.Host == slot.host {
			return i, c, nil
		}
	}
	return -1, visibilityClaim{}, nil
}

func (s *installRecords) putClaim(i int, c visibilityClaim) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if i < 0 {
		s.claims = append(s.claims, raw)
	} else {
		s.claims[i] = raw
	}
	s.levels[claimSlot{p.SkillID{Source: c.Source, RelativeDir: *c.Relative}, c.Host}] = c.Level
	return nil
}

// exit 只由 FinishExit 置真：撤回已核实后才允许把启用槽改为停用。
func (s *installRecords) setClaims(items []p.Claim, exit bool) (bool, error) {
	if len(items) == 0 {
		return false, errors.New("没有选中的宿主。请选择要调整的技能和宿主。")
	}
	seen := make(map[claimSlot]bool)
	var changed bool
	for _, item := range items {
		slot := claimSlot{item.ID, item.Host}
		support := hostprofile.Support(p.Profile{Host: item.Host}, p.SurfaceScope{Host: item.Host})
		switch {
		case seen[slot]:
			return false, fmt.Errorf("%s 的 %s 重复出现在本批选择中。请重新选择。", item.ID.Source, item.Host)
		case !validHost(item.Host) || item.Level != p.Unselected && !slices.Contains(support.Levels, item.Level):
			return false, fmt.Errorf("%s 不支持档位 %q。请重新选择。", item.Host, item.Level)
		}
		seen[slot] = true
		if _, ok := s.byID[item.ID]; !ok {
			return false, fmt.Errorf("%s 尚未接管。请先确认接管原件后再调整。", item.ID.Source)
		}
		i, c, err := s.claimAt(slot)
		if err != nil {
			return false, err
		}
		if item.Level == p.Unselected {
			if i < 0 || c.Level != p.Disabled {
				return false, fmt.Errorf("%s 在 %s 未停用，无法恢复上次档位。请选择具体档位。", item.ID.Source, item.Host)
			}
			item.Level = p.Claim{PreviousLevel: c.previous()}.Restored()
		}
		switch {
		case !exit && item.Level == p.Disabled && i >= 0 && c.Level != p.Disabled:
			return false, fmt.Errorf("停用 %s 在 %s 须先撤回宿主入口。本批未保存，请经退出确认停用。", item.ID.Source, item.Host)
		case i < 0 && item.Level == p.Disabled:
			return false, fmt.Errorf("%s 在 %s 没有已有主张，无法停用。请重新读取后选择。", item.ID.Source, item.Host)
		case i < 0:
			c = visibilityClaim{claimFields: claimFields{skill: skill{Source: item.ID.Source, Relative: &item.ID.RelativeDir}, Host: item.Host}}
		case c.Level == item.Level:
			continue
		case item.Level == p.Disabled:
			previous := c.Level
			c.Previous = &previous
		default:
			c.Previous = nil
		}
		c.Level = item.Level
		if err := s.putClaim(i, c); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

type projectRecord struct {
	projectClaim
	Extra jsontext.Value `json:",embed"`
}

func (s *installRecords) setProjects(items []p.ProjectClaim) (bool, error) {
	if len(items) == 0 {
		return false, errors.New("没有选中的项目技能。请选择要调整的技能和宿主。")
	}
	var raws []jsontext.Value
	if field, ok := s.fields["projectVisibilityClaims"]; ok {
		if err := json.Unmarshal(field, &raws); err != nil {
			return false, err
		}
	}
	type slot struct {
		path p.CanonicalPath
		host p.Host
	}
	seen := make(map[slot]bool)
	var changed bool
	for _, item := range items {
		key := slot{item.Path, item.Host}
		support := hostprofile.Support(p.Profile{Host: item.Host}, p.SurfaceScope{Workspace: item.Path, Host: item.Host})
		switch {
		case seen[key]:
			return false, fmt.Errorf("%s 的 %s 重复出现在本批选择中。请重新选择。", item.Path, item.Host)
		case !absolute(string(item.Path)) || !validHost(item.Host):
			return false, fmt.Errorf("%s 不是可设置的项目技能路径。请重新选择。", item.Path)
		case !slices.Contains(support.Levels, item.Level):
			return false, fmt.Errorf("%s 的项目设置不支持档位 %q。%s请重新选择。", item.Host, item.Level, support.Limit)
		}
		seen[key] = true
		found := -1
		var record projectRecord
		for i, raw := range raws {
			var r projectRecord
			if err := json.Unmarshal(raw, &r); err != nil {
				return false, err
			}
			if r.Path == item.Path && r.Host == item.Host {
				found, record = i, r
				break
			}
		}
		switch {
		case item.Level == p.Direct && found < 0, found >= 0 && record.Level == item.Level:
			continue
		case item.Level == p.Direct:
			raws = slices.Delete(raws, found, found+1)
		default:
			record.projectClaim = projectClaim{Path: item.Path, Host: item.Host, Level: item.Level}
			raw, err := json.Marshal(record)
			if err != nil {
				return false, err
			}
			if found < 0 {
				raws = append(raws, raw)
			} else {
				raws[found] = raw
			}
		}
		changed = true
	}
	if !changed {
		return false, nil
	}
	if raws == nil {
		raws = []jsontext.Value{}
	}
	field, err := json.Marshal(raws)
	s.fields["projectVisibilityClaims"] = field
	return true, err
}

func (s *installRecords) setMode(host p.Host, mode p.IndexMode) (bool, error) {
	if !validHost(host) || mode != p.StaticIndex && mode != p.CLIIndex {
		return false, fmt.Errorf("%s 不支持索引模式 %q。请重新选择。", host, mode)
	}
	modes := make(map[p.Host]jsontext.Value)
	if field, ok := s.fields["indexModes"]; ok {
		if err := json.Unmarshal(field, &modes); err != nil {
			return false, err
		}
	}
	var current string
	if raw, ok := modes[host]; ok {
		if err := json.Unmarshal(raw, &current); err != nil {
			return false, err
		}
	}
	if current == string(mode) {
		return false, nil
	}
	raw, err := json.Marshal(string(mode))
	if err != nil {
		return false, err
	}
	modes[host] = raw
	field, err := json.Marshal(modes, json.Deterministic(true))
	s.fields["indexModes"] = field
	return true, err
}

func (s *installRecords) finishExit(scope p.ExitScope, w p.Withdrawal, roots []jsontext.Value, home string) (bool, error) {
	id := scope.ID
	if scope.Scope.Workspace != "" {
		return false, fmt.Errorf("%s 是项目范围。请在项目设置中调整。", scope.Scope.Workspace)
	}
	if len(w.Failed)+len(w.NotRun) > 0 {
		var first string
		if len(w.Failed) > 0 {
			first = fmt.Sprintf("首项：%s（%s）。", w.Failed[0].Path, w.Failed[0].Reason)
		}
		return false, fmt.Errorf("%s 的撤回未完成，%d 项失败、%d 项未执行。%s登记保持原状，请重查后重新选择。", id.Source, len(w.Failed), len(w.NotRun), first)
	}
	done := slices.Concat(w.Removed, w.Missing)
	for _, target := range scope.Targets {
		if !slices.Contains(done, target.Path) {
			return false, fmt.Errorf("%s 的撤回结果未核实。登记保持原状，请重查后重新选择。", target.Path)
		}
	}
	managed, ok := s.byID[id]
	if !ok {
		return false, fmt.Errorf("%s 未接管或已解除。请重新读取后再选择。", id.Source)
	}
	var owned []int
	for i, raw := range s.claims {
		var c visibilityClaim
		if err := json.Unmarshal(raw, &c); err != nil {
			return false, err
		}
		if cid, _ := c.id(); cid == id {
			owned = append(owned, i)
		}
	}
	approved := make(map[claimSlot]bool)
	disabled := true
	for _, claim := range scope.Claims {
		slot := claimSlot{claim.ID, claim.Host}
		i, c, err := s.claimAt(slot)
		if err != nil {
			return false, err
		}
		var previous p.ExposureLevel
		if c.Previous != nil {
			previous = *c.Previous
		}
		if claim.ID != id || i < 0 || approved[slot] || c.Level != claim.Level || previous != claim.PreviousLevel {
			return false, fmt.Errorf("%s 在 %s 的主张已变化。请重新预览后确认。", id.Source, claim.Host)
		}
		approved[slot] = true
		disabled = disabled && c.Level == p.Disabled
	}
	if scope.Release {
		switch {
		case len(approved) != len(owned):
			return false, fmt.Errorf("解除须包含 %s 的全部宿主主张。请重新预览后确认。", id.Source)
		case managed.Handoff != nil:
			return false, fmt.Errorf("%s 有待交接的分发记录。请先完成交接后再解除。", id.Source)
		}
		if _, err := os.Lstat(string(managed.CheckoutRoot)); errors.Is(err, os.ErrNotExist) {
			if err := lostRelease(managed.CheckoutRoot, len(owned), disabled, len(scope.Targets), roots); err != nil {
				return false, err
			}
		} else if err != nil {
			return false, fmt.Errorf("无法核实原件 %s。请检查权限后重新预览。%w", managed.CheckoutRoot, err)
		}
	} else if len(approved) == 0 {
		return false, errors.New("没有选中要停用的宿主。请重新预览后确认。")
	}
	if len(done) == 0 {
		return false, fmt.Errorf("%s 的撤回结果为空，未核实宿主入口。请重查后重新选择。", id.Source)
	}
	for _, entry := range scope.Entries(discovery.Roots(home), managed.Slug) {
		if !slices.Contains(w.Verified, entry) || !slices.Contains(done, entry.Path) {
			return false, fmt.Errorf("%s 的撤回结果未核实。登记保持原状，请重查后重新选择。", entry.Path)
		}
	}
	if !scope.Release {
		claims := slices.Clone(scope.Claims)
		for i := range claims {
			claims[i].Level = p.Disabled
		}
		return s.setClaims(claims, true)
	}
	for _, i := range slices.Backward(owned) {
		s.claims = slices.Delete(s.claims, i, i+1)
	}
	for i, raw := range s.managed {
		var m managedSkill
		if err := json.Unmarshal(raw, &m); err != nil {
			return false, err
		}
		if mid, _ := m.id(); mid == id {
			s.managed = slices.Delete(s.managed, i, i+1)
			break
		}
	}
	delete(s.byID, id)
	return true, nil
}

// lostRelease 只在原件失联时调用。唯一锚点、全部主张已停用且无待撤产物，才允许只去登记。
func lostRelease(root p.CanonicalPath, claims int, disabled bool, targets int, roots []jsontext.Value) error {
	switch {
	case claims == 0:
		return fmt.Errorf("原件 %s 已失联且没有主张。请重新读取后核对。", root)
	case !disabled:
		return fmt.Errorf("原件 %s 已失联，仍有启用的宿主。请先停用全部宿主后再解除。", root)
	case targets > 0:
		return fmt.Errorf("原件 %s 已失联，仍有待撤产物。请先撤回后再解除。", root)
	}
	var anchors []directoryAnchor
	var matched int
	for _, raw := range roots {
		var r rootRecord
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if r.Path == root || strings.HasPrefix(string(r.Path), string(root)+string(os.PathSeparator)) {
			matched++
			if r.Local != nil {
				anchors = append(anchors, *r.Local)
			}
		}
	}
	for _, raw := range roots {
		var r rootRecord
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if r.Local != nil && r.Path != root && slices.ContainsFunc(anchors, func(a directoryAnchor) bool { return a.value() == r.Local.value() }) {
			matched++
		}
	}
	if matched != 1 {
		return fmt.Errorf("原件 %s 已失联，登记锚点不唯一。请核对原件登记后重新选择。", root)
	}
	return nil
}

func (c visibilityClaim) previous() p.ExposureLevel {
	if c.Previous == nil {
		return p.Unselected
	}
	return *c.Previous
}
