package registry

import (
	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.RegisterOriginals[Change] = RegisterOriginals

// RegisterOriginals 接收已确认的原件。检出须已落位，Install 为 nil 时仅入库。
func RegisterOriginals(items []p.Registration) Change { return Change{originals: &items} }

func (d *document) register(items []p.Registration, support string, selection *magpieSelection) (bool, int, error) {
	if len(items) == 0 {
		return false, 0, errors.New("没有选中的原件。请选择要入库的技能。")
	}
	if selection != nil && items[0].Install == nil {
		return false, 0, errors.New("未指定 Magpie 安装目标。请重新选择来源和宿主。")
	}
	var install *installRecords
	var changed bool
	for _, item := range items {
		path, added, err := d.addOriginal(item.Original, support, item.Install)
		if err != nil {
			return false, 0, err
		}
		changed = changed || added
		if item.Install == nil {
			continue
		}
		if install == nil {
			install, err = prepareInstall(d.Other)
			if err != nil {
				return false, 0, err
			}
		}
		if selection != nil {
			err = install.selectMagpie(*selection, item, path, support)
		} else {
			err = install.add(*item.Install, path, item.Original, support)
		}
		if err != nil {
			return false, 0, err
		}
	}
	if install == nil || !install.changed {
		return changed, 0, nil
	}
	other, err := install.encode()
	if err != nil {
		return false, 0, err
	}
	d.Other = other
	return true, install.migrateFrom, nil
}

func (d *document) addOriginal(o p.Original, support string, install *p.FirstInstall) (p.CanonicalPath, bool, error) {
	if o.Anchor == nil && !retainedCheckout(support, o.Path) && (install == nil || !absolute(string(o.Path))) {
		return "", false, fmt.Errorf("%s 不在已保留检出内。请选择已保留的技能原件。", o.Path)
	}
	managedPaths := managedOriginalPaths(d.Other)
	var anchoredPath p.CanonicalPath
	for i, raw := range d.Roots {
		var root rootRecord
		if err := json.Unmarshal(raw, &root); err != nil {
			return "", false, err
		}
		sameAnchor := root.Local != nil && o.Anchor != nil && root.Local.value() == *o.Anchor
		if pathmatch.Directory(string(root.Path), string(o.Path)) {
			switch {
			case !root.isOriginal(support, managedPaths):
				return "", false, fmt.Errorf("%s 已登记为项目根。请选择个人原件。", o.Path)
			case root.ReleasedGit != nil:
				id, _ := root.ReleasedGit.id()
				if install == nil || install.ID != id || o.Anchor != nil {
					return "", false, fmt.Errorf("%s 与解除前登记的 Git 原件身份不符。请重新选择原件。", o.Path)
				}
				if err := d.setReleasedGitOriginal(i, nil); err != nil {
					return "", false, err
				}
				return root.Path, true, nil
			case sameAnchor || root.Local == nil && o.Anchor == nil:
				return root.Path, false, nil
			default:
				return "", false, fmt.Errorf("%s 与登记的原件不符。请恢复原件后重新选择。", o.Path)
			}
		}
		if sameAnchor {
			anchoredPath = root.Path
		}
		if root.ReleasedGit != nil && install != nil {
			id, _ := root.ReleasedGit.id()
			if id == install.ID {
				return "", false, fmt.Errorf("%s 的 Git 原件已登记在 %s。请选择原登记位置。", o.Path, root.Path)
			}
		}
	}
	if anchoredPath != "" {
		return "", false, fmt.Errorf("%s 的原件已登记在 %s。请将原件移回登记位置后重新选择。", o.Path, anchoredPath)
	}
	root := rootRecord{Path: o.Path, AsFound: o.AsFound}
	if a := o.Anchor; a != nil {
		root.Local = &directoryAnchor{Volume: &a.Volume, Inode: &a.Inode, Created: &a.Created}
	}
	raw, err := json.Marshal(root)
	if err != nil {
		return "", false, err
	}
	d.Roots = append(d.Roots, raw)
	return root.Path, true, nil
}

type claimSlot struct {
	id   p.SkillID
	host p.Host
}

type installRecords struct {
	fields          map[string]jsontext.Value
	managed, claims []jsontext.Value
	byID            map[p.SkillID]managedSkill
	levels          map[claimSlot]p.ExposureLevel
	migrateFrom     int
	changed         bool
}

func prepareInstall(other jsontext.Value) (*installRecords, error) {
	s := &installRecords{
		managed: []jsontext.Value{}, claims: []jsontext.Value{},
		byID: make(map[p.SkillID]managedSkill), levels: make(map[claimSlot]p.ExposureLevel),
	}
	if err := json.Unmarshal(other, &s.fields); err != nil {
		return nil, err
	}
	var version int
	if err := json.Unmarshal(s.fields["schemaVersion"], &version); err != nil {
		return nil, err
	}
	if version == 3 {
		if err := json.Unmarshal(s.fields["managedSkills"], &s.managed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(s.fields["visibilityClaims"], &s.claims); err != nil {
			return nil, err
		}
	} else {
		s.migrateFrom = version
		if version == 2 {
			var doc v3
			if err := doc.decodeV2(other); err != nil {
				return nil, err
			}
			for _, claim := range doc.Claims {
				raw, err := json.Marshal(claim)
				if err != nil {
					return nil, err
				}
				s.claims = append(s.claims, raw)
			}
		}
	}
	for _, raw := range s.managed {
		var m managedSkill
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		id, _ := m.id()
		s.byID[id] = m
	}
	for _, raw := range s.claims {
		var c claimFields
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		id, _ := c.id()
		s.levels[claimSlot{id, c.Host}] = c.Level
	}
	return s, nil
}

func (s *installRecords) add(install p.FirstInstall, path p.CanonicalPath, original p.Original, support string) error {
	id, root := install.ID, install.Root
	skill := skill{Source: id.Source, Relative: &id.RelativeDir}
	if len(install.Targets) == 0 {
		return fmt.Errorf("没有为 %s 选中安装目标。请选择宿主或仅入库。", original.Path)
	}
	if !pathmatch.Directory(string(path), string(original.Path)) || !matchesInstall(install, path, original.Anchor != nil, support) {
		return fmt.Errorf("%s 的原件、身份与安装根不一致。请重新预览后选择。", original.Path)
	}
	if strings.ContainsAny(install.Slug, `\:`) {
		return fmt.Errorf("%s 的安装目录名无效。请重新预览后选择。", original.Path)
	}
	current, managed := s.byID[id]
	if managed && (!pathmatch.Directory(string(current.CheckoutRoot), string(root)) || current.Slug != install.Slug) {
		return fmt.Errorf("%s 已关联其他安装根或目录名。请从原关联重新选择。", original.Path)
	}
	for _, host := range slices.Sorted(maps.Keys(install.Targets)) {
		level := install.Targets[host]
		if level == p.Disabled {
			return fmt.Errorf("%s 的 %s 目标已停用。请选择启用档位或取消该目标。", original.Path, host)
		}
		slot := claimSlot{id, host}
		if existing, ok := s.levels[slot]; ok {
			if !managed || existing != level {
				return fmt.Errorf("%s 的 %s 主张缺少匹配的首装授权。请重新读取后核对原目标。", original.Path, host)
			}
			continue
		}
		raw, err := json.Marshal(claimFields{skill: skill, Host: host, Level: level})
		if err != nil {
			return err
		}
		s.levels[slot] = level
		s.claims = append(s.claims, raw)
		s.changed = true
	}
	if !managed {
		m := managedSkill{skill: skill, CheckoutRoot: root, Slug: install.Slug}
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		s.byID[id] = m
		s.managed = append(s.managed, raw)
	}
	return nil
}

func matchesInstall(install p.FirstInstall, path p.CanonicalPath, local bool, support string) bool {
	root, id := string(install.Root), install.ID
	if local {
		return id == (p.SkillID{Source: p.SourceKey(path)}) && pathmatch.Directory(string(path), root)
	}
	if !absolute(root) || absolute(string(id.Source)) {
		return false
	}
	rel, err := filepath.Rel(root, string(path))
	if rel == "." {
		rel = ""
	}
	return err == nil && filepath.ToSlash(rel) == id.RelativeDir
}

func (s *installRecords) encode() (jsontext.Value, error) {
	var err error
	s.fields["schemaVersion"] = jsontext.Value("3")
	if s.fields["managedSkills"], err = json.Marshal(s.managed); err != nil {
		return nil, err
	}
	if s.fields["visibilityClaims"], err = json.Marshal(s.claims); err != nil {
		return nil, err
	}
	return json.Marshal(s.fields, json.Deterministic(true))
}

// MigrationPath 用已读取的 v1 或 v2 登记原字节推导留存位置。普通提交后须重新核对。
func (r *Registry) MigrationPath(version int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.migrationPath(version)
}

func (r *Registry) migrationPath(version int) string {
	return filepath.Join(filepath.Dir(r.path), fmt.Sprintf("registry.v%d.pre-migration-%x.json", version, sha256.Sum256(r.known)))
}

func (r *Registry) preserveMigration(version int) (string, error) {
	path := r.migrationPath(version)
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		occupied := errors.New("留存路径已被其他内容占用。请移走占用文件后重新选择。")
		if !info.Mode().IsRegular() {
			return path, occupied
		}
		if original, err := os.Stat(r.path); err == nil && os.SameFile(info, original) {
			return path, occupied
		}
		existing, err := os.ReadFile(path)
		if err != nil {
			return path, err
		}
		if !bytes.Equal(existing, r.known) {
			return path, occupied
		}
		return path, nil
	case !errors.Is(err, os.ErrNotExist):
		return path, err
	}
	tmp, err := r.writeSynced(".registry-*", r.known)
	if err != nil {
		return path, err
	}
	defer os.Remove(tmp)
	_, err = replaceFile(tmp, path)
	return path, err
}
