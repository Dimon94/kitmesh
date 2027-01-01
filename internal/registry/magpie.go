package registry

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.SelectMagpieSource[Change] = SelectMagpieSource

type magpieSelection struct {
	previous p.SkillID
	options  []p.MagpieOption
}

// SelectMagpieSource 首次登记传零值 previous。切换只迁移原槽，保留停用和上次档位。
func SelectMagpieSource(previous p.SkillID, selected p.Registration, options []p.MagpieOption) Change {
	c := RegisterOriginals([]p.Registration{selected})
	c.magpie = &magpieSelection{previous, options}
	return c
}

type magpieOption struct {
	Name       p.DistributionID `json:"name"`
	Path       p.CanonicalPath  `json:"path"`
	Repository string           `json:"repository,omitzero"`
	File       string           `json:"file,omitzero"`
	Directory  *directoryAnchor `json:"directory,omitzero"`
	Upstream   *upstreamRecord  `json:"upstream,omitzero"`
}

func (o magpieOption) value() (p.MagpieOption, error) {
	if o.Name == "" || !absolute(string(o.Path)) {
		return p.MagpieOption{}, fmt.Errorf("Magpie 候选名称或路径 %s 无效。请重新选择来源。", o.Path)
	}
	v := p.MagpieOption{Name: o.Name, Path: o.Path, Repository: o.Repository, File: o.File}
	if a := o.Directory; a != nil {
		if a.Volume == nil || a.Inode == nil || a.Created == nil {
			return v, fmt.Errorf("%s 的候选目录身份不完整。请重新核实原件。", o.Path)
		}
		v.Directory = new(a.value())
	}
	if o.Upstream != nil {
		var ok bool
		if v.Upstream, ok = o.Upstream.value(); !ok {
			return v, fmt.Errorf("%s 的上游记录不完整。请重新核实来源。", o.Path)
		}
	}
	return v, nil
}

// MagpieOptions 从最近一次 Load 或成功提交的登记读取同名候选。
func (r *Registry) MagpieOptions(id p.SkillID) ([]p.MagpieOption, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return nil, r.notReady()
	}
	if r.known == nil {
		return nil, nil
	}
	var doc struct {
		Managed []managedSkill `json:"managedSkills"`
	}
	if err := json.Unmarshal(r.known, &doc); err != nil {
		return nil, err
	}
	for _, m := range doc.Managed {
		if mid, _ := m.id(); mid != id {
			continue
		}
		var out []p.MagpieOption
		for _, opt := range m.Options {
			v, err := opt.value()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, nil
}

func (s *installRecords) selectMagpie(sel magpieSelection, item p.Registration, path p.CanonicalPath, support string) error {
	in := *item.Install
	prev := sel.previous
	if prev == (p.SkillID{}) && len(s.byID[in.ID].Options) > 0 {
		prev = in.ID
	}
	old, exists := s.byID[prev]
	switching := prev != (p.SkillID{}) && prev != in.ID
	if prev != (p.SkillID{}) && (!exists || old.Slug != in.Slug) {
		return fmt.Errorf("%s 的原接管关系已变化。请重新选择来源。", prev.Source)
	}
	for id, m := range s.byID {
		if id == prev {
			continue
		}
		if id == in.ID || pathmatch.Directory(string(m.CheckoutRoot), string(path)) {
			return fmt.Errorf("%s 已被其他接管关系占用。请重查来源。", path)
		}
		if m.Slug == in.Slug {
			for slot, level := range s.levels {
				if slot.id == id && level != p.Disabled && (in.Targets[slot.host] != "" || switching && s.levels[claimSlot{prev, slot.host}] != "") {
					return fmt.Errorf("%s 的 %s 入口已由 %s 占用。请重查来源。", in.Slug, slot.host, m.CheckoutRoot)
				}
			}
		}
	}
	options, upstream, err := sel.merge(old, path, item.Original.Anchor, switching)
	if err != nil {
		return err
	}
	if switching {
		if len(old.Links) > 0 || old.Handoff != nil {
			return fmt.Errorf("%s 仍有关联入口。请先核实原交接。", old.CheckoutRoot)
		}
		for i, raw := range s.claims {
			var c visibilityClaim
			if err := json.Unmarshal(raw, &c); err != nil {
				return err
			}
			id, _ := c.id()
			if id == in.ID {
				return fmt.Errorf("%s 已有宿主主张。请重查来源。", path)
			}
			if id != prev {
				continue
			}
			c.Source, c.Relative = in.ID.Source, &in.ID.RelativeDir
			if err := s.putClaim(i, c); err != nil {
				return err
			}
			delete(s.levels, claimSlot{prev, c.Host})
		}
		delete(s.byID, prev)
		moved := old
		moved.skill = skill{Source: in.ID.Source, Relative: &in.ID.RelativeDir}
		moved.CheckoutRoot = path
		s.byID[in.ID] = moved
		s.changed = true
	}
	if err := s.add(in, path, item.Original, support); err != nil {
		return err
	}
	m := s.byID[in.ID]
	if !switching && reflect.DeepEqual(m.Options, options) && reflect.DeepEqual(m.Upstream, upstream) {
		return nil
	}
	m.Options, m.Upstream = options, upstream
	for i, raw := range s.managed {
		var key skill
		if err := json.Unmarshal(raw, &key); err != nil {
			return err
		}
		if id, _ := key.id(); id == prev || id == in.ID {
			data, err := json.Marshal(m)
			if err != nil {
				return err
			}
			s.managed[i] = data
			s.changed = true
			return nil
		}
	}
	return errors.New("找不到接管记录。请重查来源。")
}

type magpieExit struct {
	restored  bool
	originals []p.Original
}

// FinishMagpieExit 由 Takeover 核实原名单和入口。Claims 只列新增槽，Release 只用于新增关系。
// unchangedAdded 只列本批新增且已核实内容未变的原件。此处只移除扫描登记。
func FinishMagpieExit(scope p.ExitScope, result p.Withdrawal, restored bool, unchangedAdded []p.Original) Change {
	c := FinishExit(scope, result)
	c.exposure.magpie = &magpieExit{restored, unchangedAdded}
	return c
}

func (d *document) removeMagpieRoots(originals []p.Original, removed managedSkill, s *installRecords) error {
	for _, o := range originals {
		if o.Anchor == nil || !removed.references(o.Path) || d.magpieReferenced(o.Path, s) {
			continue
		}
		for i, raw := range d.Roots {
			var root rootRecord
			if err := json.Unmarshal(raw, &root); err != nil {
				return err
			}
			if root.Path == o.Path && root.Local != nil && root.Local.value() == *o.Anchor {
				d.Roots = slices.Delete(d.Roots, i, i+1)
				break
			}
		}
	}
	return nil
}

func (d *document) magpieReferenced(path p.CanonicalPath, s *installRecords) bool {
	for _, m := range s.byID {
		if m.references(path) {
			return true
		}
	}
	for _, mapping := range d.Mappings {
		if mapping.Source == p.SourceKey(path) {
			return true
		}
	}
	return false
}

func (m managedSkill) references(path p.CanonicalPath) bool {
	return m.CheckoutRoot == path || slices.ContainsFunc(m.Options, func(o magpieOption) bool { return o.Path == path })
}

func (sel magpieSelection) merge(old managedSkill, path p.CanonicalPath, anchor *p.DirectoryAnchor, switching bool) ([]magpieOption, *upstreamRecord, error) {
	options := slices.Clone(old.Options)
	for _, v := range sel.options {
		o := magpieOption{Name: v.Name, Path: v.Path, Repository: v.Repository, File: v.File}
		if a := v.Directory; a != nil {
			o.Directory = &directoryAnchor{&a.Volume, &a.Inode, &a.Created}
		}
		if u := v.Upstream; u != nil {
			o.Upstream = &upstreamRecord{u.Repository, u.File, u.Revision, &u.Historical, &u.MatchesContent}
		}
		i := slices.IndexFunc(options, func(x magpieOption) bool { return x.Path == v.Path })
		if i < 0 {
			options = append(options, o)
			continue
		}
		prior := options[i]
		if prior.Name != o.Name || prior.Directory != nil && !reflect.DeepEqual(prior.Directory, o.Directory) {
			return nil, nil, fmt.Errorf("%s 的候选身份已变化。请重新选择。", o.Path)
		}
		if o.Upstream == nil {
			o.Upstream = prior.Upstream
		}
		if o.Repository == "" {
			o.Repository, o.File = prior.Repository, prior.File
		}
		options[i] = o
	}
	var selected *magpieOption
	foundPrevious := !switching
	for i, o := range options {
		v, err := o.value()
		if err != nil {
			return nil, nil, err
		}
		if o.Path == old.CheckoutRoot {
			foundPrevious = true
			if old.Upstream != nil && options[i].Upstream == nil {
				options[i].Upstream = old.Upstream
			}
		}
		if o.Path == path && v.Directory != nil && reflect.DeepEqual(v.Directory, anchor) {
			selected = &options[i]
		}
	}
	if selected == nil || !foundPrevious {
		return nil, nil, fmt.Errorf("%s 缺少匹配的 Magpie 候选。请重新核实目录。", path)
	}
	return options, selected.Upstream, nil
}
