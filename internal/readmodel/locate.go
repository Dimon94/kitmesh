package readmodel

import p "github.com/Dimon94/kitmesh/internal/personal"

type Location struct {
	Skill p.Skill
	Root  p.CanonicalPath
}

// Locate 按完整身份和原检出过滤。项目映射只引用来源，跨行相同的检出根只计一次。
func Locate(c p.Catalog, id p.SkillID, checkout p.CanonicalPath) (*Location, string) {
	var found *Location
	for _, skill := range c.Skills {
		if skill.ID != id {
			continue
		}
		roots := skill.Checkouts
		if len(roots) == 0 {
			if c.Mappings[skill.Dir].State == p.Valid {
				continue
			}
			roots = []p.Checkout{{Source: id.Source, Root: skill.Dir}}
		}
		for _, candidate := range roots {
			if candidate.Source != id.Source || checkout != "" && candidate.Root != checkout {
				continue
			}
			if found != nil && found.Root != candidate.Root {
				return nil, "当前有多个匹配位置，无法唯一定位。请返回技能列表重新扫描。"
			}
			if found == nil || c.Mappings[found.Skill.Dir].State == p.Valid {
				found = &Location{Skill: skill, Root: candidate.Root}
			}
		}
	}
	if found == nil {
		return nil, "当前找不到原技能或检出位置。请返回技能列表重新扫描。"
	}
	return found, ""
}
