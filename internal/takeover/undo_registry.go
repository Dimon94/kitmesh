package takeover

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type undoRegistration struct {
	Targets map[p.Host]p.ExposureLevel `json:"targets"`
	Added   []p.Host                   `json:"added,omitempty"`
	Release bool                       `json:"release,omitempty"`
	Roots   []p.Original               `json:"roots,omitempty"`
}

func (j *journal) rememberRegistration(install p.FirstInstall, original p.Original, active p.Distribution, previous p.SkillID, records p.Records) bool {
	key := undoKey(active)
	delta, known := j.UndoRegistrations[key]
	// 已登记的旧组没有增量账本。切源继续沿用原批的实物与登记核对。
	if known && (previous.Source == "" || previous == install.ID) || !known && previous.Source != "" {
		return false
	}
	if !known {
		id := install.ID
		delta.Targets = install.Targets
		delta.Release = !slices.ContainsFunc(records.Managed, func(m p.ManagedSkill) bool { return m.ID == id })
		for _, host := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(active.GroupHosts, active.RevokedHosts)))) {
			if _, ok := install.Targets[host]; ok && !slices.ContainsFunc(records.Claims, func(c p.Claim) bool { return c.ID == id && c.Host == host }) {
				delta.Added = append(delta.Added, host)
			}
		}
	}
	if !slices.ContainsFunc(records.Originals, func(o p.Original) bool { return o.Path == original.Path }) &&
		!slices.ContainsFunc(delta.Roots, func(o p.Original) bool { return o.Path == original.Path }) {
		delta.Roots = append(delta.Roots, original)
	}
	if j.UndoRegistrations == nil {
		j.UndoRegistrations = make(map[string]undoRegistration)
	}
	j.UndoRegistrations[key] = delta
	return true
}

func (t *Takeover) undoProjection(j *journal, key string, ds []p.Distribution, records p.Records) (undoProjection, error) {
	delta := j.UndoRegistrations[key]
	var out undoProjection
	var active p.Distribution
	var managed p.ManagedSkill
	var hosts []p.Host
	for _, d := range ds {
		source := cmp.Or(d.RelocatedSourcePath, d.OriginalSourcePath)
		id := p.SkillID{Source: p.SourceKey(source)}
		slug := cmp.Or(d.GroupName, string(d.SkillName))
		hosts = append(hosts, d.RevokedHosts...)
		i := slices.IndexFunc(records.Managed, func(m p.ManagedSkill) bool {
			return m.ID == id && m.CheckoutRoot == source && m.DirectorySlug == slug
		})
		if i >= 0 && (id.Source == d.ManagedSourceKey || d.GroupName != "" && (delta.Targets != nil || t.generatedCopy(j, d))) {
			if managed.ID.Source != "" {
				return out, fmt.Errorf("%s：同名组仍有多份生效登记。请核对所选来源", source)
			}
			active, managed = d, records.Managed[i]
		} else if managed.ID.Source == "" && (d.Phase == p.PhaseProjectionInstalled || d.Phase == p.PhaseCompleted && d.ManagedSourceKey != "") {
			active = d
		}
	}
	if active.SkillName == "" {
		return out, nil
	}
	id := p.SkillID{Source: p.SourceKey(cmp.Or(active.RelocatedSourcePath, active.OriginalSourcePath))}
	original, err := discovery.OriginalAt(p.CanonicalPath(id.Source))
	if err != nil {
		return out, err
	}
	if active.GroupName != "" {
		active.GroupHosts = slices.Compact(slices.Sorted(slices.Values(hosts)))
	}
	if managed.ID.Source != "" {
		if !slices.ContainsFunc(records.Originals, func(o p.Original) bool {
			return o.Path == original.Path && reflect.DeepEqual(o.Anchor, original.Anchor)
		}) {
			return out, fmt.Errorf("%s：实际副本与登记锚点不符。请核对目录", original.Path)
		}
	} else if active.ManagedSourceKey != id.Source || active.ManagedRelativePath == nil {
		return out, fmt.Errorf("%s：旧投影缺少身份。请核对交接记录", original.Path)
	}

	out.active, out.original = active, original
	out.scope.ID, out.release.ID = id, id
	legacy := delta.Targets == nil
	for _, host := range slices.Compact(slices.Sorted(slices.Values(hosts))) {
		level := active.DefaultLevel
		if !legacy {
			level = delta.Targets[host]
			if level == "" {
				continue
			}
		}
		claim := p.Claim{ID: id, Host: host, Level: level}
		i := slices.IndexFunc(records.Claims, func(c p.Claim) bool { return c.ID == id && c.Host == host })
		if i >= 0 {
			claim = records.Claims[i]
			if !legacy && (claim.Level != level || slices.Contains(delta.Added, host) && claim.PreviousLevel != "") {
				return out, fmt.Errorf("%s：本批宿主档位已变化。请核对后继续撤销", t.hostPaths(host, cmp.Or(active.GroupName, string(active.SkillName)))[0])
			}
			if claim.Level == p.Disabled {
				continue
			}
			if legacy || slices.Contains(delta.Added, host) {
				out.release.Claims = append(out.release.Claims, claim)
			}
		} else if managed.ID.Source != "" {
			return out, fmt.Errorf("%s：缺少本批登记的 %s 主张。请核对登记", original.Path, host)
		}
		out.scope.Claims = append(out.scope.Claims, claim)
	}
	if managed.ID.Source != "" && (legacy || delta.Release) && managed.Handoff == nil && len(managed.SharedLinks) == 0 &&
		!slices.ContainsFunc(records.Claims, func(c p.Claim) bool { return c.ID == id && !slices.Contains(out.release.Claims, c) }) {
		out.scope.Release, out.release.Release = true, true
		out.roots = delta.Roots
		if legacy {
			for _, d := range ds {
				if t.generatedCopy(j, d) {
					for _, root := range records.Originals {
						if root.Path == d.RelocatedSourcePath {
							out.roots = append(out.roots, root)
						}
					}
				}
			}
		}
	}
	return out, nil
}

func (t *Takeover) generatedCopy(j *journal, d p.Distribution) bool {
	return d.RelocatedSourcePath != "" && inside(filepath.Join(canonical(t.supportDir), "TakeoverSources", string(j.BatchID)), string(d.RelocatedSourcePath))
}

func (t *Takeover) undoCopies(j *journal, unit []int) error {
	records, err := t.records()
	if err != nil {
		return err
	}
	for _, i := range unit {
		d := j.Skills[i]
		if !t.generatedCopy(j, d) {
			continue
		}
		path := d.RelocatedSourcePath
		if slices.ContainsFunc(records.Originals, func(o p.Original) bool { return o.Path == path }) {
			continue
		}
		referenced, err := t.copyReferenced(path, records)
		if err != nil {
			return err
		}
		if referenced {
			continue
		}
		if _, err := os.Lstat(string(path)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := checkCandidate(d, string(path)); err != nil {
			return err
		}
		if canonical(string(path)) != string(path) {
			return fmt.Errorf("%s：副本位置已变化。请核对目录", path)
		}
		if err := os.RemoveAll(string(path)); err != nil {
			return err
		}
	}
	return nil
}

func (t *Takeover) copyReferenced(path p.CanonicalPath, records p.Records) (bool, error) {
	for from, to := range records.Mappings {
		if from == path || to.Source == p.SourceKey(path) {
			return true, nil
		}
	}
	for _, m := range records.Managed {
		if m.CheckoutRoot == path {
			return true, nil
		}
		if reader, ok := t.registry.(interface {
			MagpieOptions(p.SkillID) ([]p.MagpieOption, error)
		}); ok {
			options, err := reader.MagpieOptions(m.ID)
			if err != nil || slices.ContainsFunc(options, func(o p.MagpieOption) bool { return o.Path == path }) {
				return err == nil, err
			}
		}
	}
	return false, nil
}
