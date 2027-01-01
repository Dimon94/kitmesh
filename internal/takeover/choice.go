package takeover

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// SelectSource 只接受原批保全的实际目录。旧批次没有组名时从已交出的副本恢复分组。
func (t *Takeover) SelectSource(group p.GroupID, source p.CanonicalPath) (p.Batch, error) {
	t.operation.Lock()
	defer t.operation.Unlock()
	j, err := t.readJournal()
	if err != nil {
		return j.Batch, err
	}
	if j.Status != p.BatchCompleted && j.Status != p.BatchInterrupted {
		return j.Batch, errors.New("请先核对当前批次的接管进度")
	}
	if _, ok := t.registry.(committingRegistry); !ok {
		return j.Batch, errors.New("当前登记无法提交。请恢复登记后重选")
	}
	before := j.Batch
	j.Skills = slices.Clone(j.Skills)
	var unit []int
	var hosts []p.Host
	selected := -1
	slug := strings.ToLower(string(group))
	for i, d := range j.Skills {
		if j.Disclosures[d.SkillName].excluded() || d.RelocatedSourcePath == "" || len(d.RevokedHosts) == 0 {
			continue
		}
		name := d.GroupName
		if name == "" && j.Approval == "" {
			declared, _ := skillUsage(string(d.RelocatedSourcePath))
			name = originalName(d, declared)
		}
		if !strings.EqualFold(name, slug) || d.Phase != p.PhaseCompleted && d.Phase != p.PhaseLegacyRevoked {
			continue
		}
		if d.RelocatedSourcePath == source {
			selected = i
		}
		unit = append(unit, i)
		hosts = append(hosts, d.RevokedHosts...)
		j.Skills[i].GroupName = slug
	}
	if selected < 0 || len(unit) < 2 || !distributionName(slug) {
		return before, fmt.Errorf("%s：请选择同名组内已保全的候选目录", source)
	}
	records, err := t.records()
	if err != nil {
		return before, err
	}
	legacyBodies := make(map[string][]byte)
	originals := make(map[int]p.Original, len(unit))
	lib, err := t.library()
	if err != nil {
		return before, err
	}
	for _, i := range unit {
		d := &j.Skills[i]
		row, exists := lib.skill(d.SkillName)
		if validateDifference(*d) != nil || !revokedList(*d, row, exists) {
			return before, fmt.Errorf("%s：原分发名单已变化。请核对停发范围", d.SkillName)
		}
		originals[i], err = discovery.OriginalAt(d.RelocatedSourcePath)
		if err != nil {
			return before, err
		}
		if err := t.secured(*d); err != nil {
			dir := string(d.RelocatedSourcePath)
			if j.Approval != "" || before.Skills[i].GroupName != "" || !inside(filepath.Join(canonical(t.supportDir), "TakeoverSources"), canonical(dir)) {
				return before, err
			}
			if rawErr := t.secured(before.Skills[i]); rawErr != nil {
				return before, rawErr
			}
			body, bodyErr := aliasBody(*d)
			if bodyErr != nil || body == nil {
				return before, err
			}
			legacyBodies[dir] = body
		}
		d.GroupHosts = nil
		d.ManagedSourceKey, d.ManagedRelativePath = "", nil
		d.Phase = p.PhaseLegacyRevoked
	}
	active := &j.Skills[selected]
	active.GroupHosts = slices.Compact(slices.Sorted(slices.Values(hosts)))
	exit, err := t.choiceExit(j.Skills, originals, *active, records)
	if err != nil {
		return before, err
	}
	for _, i := range unit {
		d := j.Skills[i]
		for _, host := range d.RevokedHosts {
			if strings.EqualFold(string(d.SkillName), slug) && exit.ID.Source != "" {
				continue
			}
			path := t.hostPaths(host, string(d.SkillName))[0]
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return before, fmt.Errorf("%s：原分发入口仍被占用。请核对该位置", path)
			}
		}
	}
	if exit.ID.Source == p.SourceKey(source) && before.Skills[selected].Phase == p.PhaseCompleted && len(before.Skills[selected].GroupHosts) > 0 {
		return before, nil
	}
	for dir, body := range legacyBodies {
		if err := restoreAlias(dir, body); err != nil {
			return before, err
		}
	}
	j.Status = p.BatchRunning
	if err = t.saveJournal(&j); err != nil {
		return before, err
	}
	if err = t.installUnit(&j, unit, selected, originals, records, exit); err != nil {
		return j.Batch, err
	}
	j.Status = p.BatchCompleted
	for _, d := range j.Skills {
		if unfinished(d.Phase) {
			j.Status = p.BatchInterrupted
			break
		}
	}
	if err = t.saveJournal(&j); err != nil {
		return j.Batch, err
	}
	for _, i := range unit {
		if reason := j.Skills[i].FailureReason; reason != "" {
			return j.Batch, errors.New(reason)
		}
	}
	return j.Batch, nil
}

// 同名只用于查冲突。依据候选实际目录及锚点定位当前登记，撤回仅限本组已授权的槽。
func (t *Takeover) choiceExit(skills []p.Distribution, originals map[int]p.Original, active p.Distribution, records p.Records) (p.ExitScope, error) {
	var scope p.ExitScope
	var current p.ManagedSkill
	for _, m := range records.Managed {
		candidate := false
		for _, o := range originals {
			if o.Path == m.CheckoutRoot {
				candidate = true
				break
			}
		}
		if !candidate {
			if strings.EqualFold(m.DirectorySlug, active.GroupName) && slices.ContainsFunc(records.Claims, func(c p.Claim) bool {
				return c.ID == m.ID && c.Level != p.Disabled && slices.Contains(active.GroupHosts, c.Host)
			}) {
				return scope, fmt.Errorf("%s：同名入口已由其他来源占用", m.CheckoutRoot)
			}
			continue
		}
		if scope.ID.Source != "" || m.ID != (p.SkillID{Source: p.SourceKey(m.CheckoutRoot)}) || m.DirectorySlug != active.GroupName || m.Handoff != nil || len(m.SharedLinks) > 0 {
			return scope, fmt.Errorf("%s：候选已被其他接管关系占用", m.CheckoutRoot)
		}
		current = m
		scope.ID = m.ID
	}
	if scope.ID.Source == "" {
		return scope, nil
	}
	reader, ok := t.registry.(interface {
		MagpieOptions(p.SkillID) ([]p.MagpieOption, error)
	})
	if !ok {
		return scope, errors.New("无法读取同名候选。请重新打开登记")
	}
	options, err := reader.MagpieOptions(scope.ID)
	if err != nil {
		return scope, err
	}
	var original p.Original
	for i, o := range originals {
		d := skills[i]
		if len(options) > 0 && !slices.ContainsFunc(options, func(v p.MagpieOption) bool {
			return v.Path == o.Path && v.Name == d.SkillName && reflect.DeepEqual(v.Directory, o.Anchor)
		}) {
			return scope, fmt.Errorf("%s：候选目录已变化。请重新核实来源", o.Path)
		}
		if o.Path == current.CheckoutRoot {
			original = o
		}
	}
	for _, c := range records.Claims {
		if c.ID != scope.ID || c.Level == p.Disabled {
			continue
		}
		if !slices.Contains(active.GroupHosts, c.Host) {
			return scope, fmt.Errorf("%s：%s 不在原批授权范围", current.CheckoutRoot, c.Host)
		}
		scope.Claims = append(scope.Claims, c)
	}
	if len(scope.Claims) == 0 && current.CheckoutRoot != active.RelocatedSourcePath && !slices.ContainsFunc(active.GroupHosts, func(host p.Host) bool {
		return !slices.ContainsFunc(records.Claims, func(c p.Claim) bool { return c.ID == scope.ID && c.Host == host })
	}) {
		return scope, fmt.Errorf("%s：组内宿主均已停用。请先启用一个宿主再切换", current.CheckoutRoot)
	}
	if current.CheckoutRoot == active.RelocatedSourcePath {
		return scope, nil
	}
	impact := t.projection.PreviewPersonalExit(scope, records, current, original)
	for _, s := range impact.Skipped {
		return scope, fmt.Errorf("%s：%s", s.Issue.Path, s.Issue.Detail())
	}
	scope.Targets = impact.Targets
	for _, target := range scope.Targets {
		if issue := target.Work.ExitIssue; issue != nil {
			return scope, fmt.Errorf("%s：%s", target.Path, issue.Detail())
		}
	}
	return scope, nil
}
