package readmodel

import (
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Location struct {
	Skill p.Skill
	Root  p.CanonicalPath
}

// Locate 只返回当前目录里的身份和位置。合并展示的一行也可能含有多个物理检出。
func Locate(c p.Catalog, id p.SkillID, checkout p.CanonicalPath) (*Location, string) {
	var found *Location
	for _, skill := range c.Skills {
		if skill.ID != id {
			continue
		}
		roots := []p.CanonicalPath{}
		for _, v := range skill.Checkouts {
			if v.Source == id.Source && !slices.Contains(roots, v.Root) {
				roots = append(roots, v.Root)
			}
		}
		if len(roots) == 0 {
			roots = append(roots, skill.Dir)
		}
		for _, root := range roots {
			if checkout != "" && checkout != root {
				continue
			}
			if found != nil {
				return nil, "当前有多个匹配位置，无法唯一定位。请返回技能列表重新扫描。"
			}
			found = &Location{Skill: skill, Root: root}
		}
	}
	if found == nil {
		return nil, "当前找不到原技能或检出位置。请返回技能列表重新扫描。"
	}
	return found, ""
}
