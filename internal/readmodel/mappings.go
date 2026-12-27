package readmodel

import (
	"cmp"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.MappingTargets = MappingTargets

// MappingTargets 只接受可绑定安装的规范路径，从已确认身份的技能行取目标。
// 同一身份只列一次，保留全部实际检出。
func MappingTargets(c p.Catalog, path p.CanonicalPath) []p.Skill {
	selected := slices.IndexFunc(c.BindableCopies, func(i p.Installation) bool { return i.Dir == path })
	if selected < 0 {
		return nil
	}
	name := c.BindableCopies[selected].Name
	var targets []p.Skill
	index := make(map[p.SkillID]int)
	for _, s := range c.Skills {
		if c.Mappings[s.Dir].State == p.Valid {
			continue
		}
		i, found := index[s.ID]
		if !found {
			i = len(targets)
			index[s.ID] = i
			targets = append(targets, p.Skill{Row: s.Row, ID: s.ID})
		}
		for _, checkout := range s.Checkouts {
			if !slices.Contains(targets[i].Checkouts, checkout) {
				targets[i].Checkouts = append(targets[i].Checkouts, checkout)
			}
		}
	}
	slices.SortFunc(targets, func(a, b p.Skill) int {
		if a.ID.Source != b.ID.Source {
			return cmp.Compare(a.ID.Source, b.ID.Source)
		}
		if (a.Name == name) != (b.Name == name) {
			if a.Name == name {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID.RelativeDir, b.ID.RelativeDir))
	})
	return targets
}
