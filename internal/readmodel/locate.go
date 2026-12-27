package readmodel

import (
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Location struct {
	Skill      p.Skill
	Root       p.CanonicalPath
	IsCheckout bool
}

// Locate 按完整身份和原检出过滤。同根只计一次，旧入口的异源检出不代表当前副本。
func Locate(c p.Catalog, id p.SkillID, checkout p.CanonicalPath) (*Location, string) {
	var found *Location
	for _, skill := range c.Skills {
		if skill.ID != id || c.Mappings[skill.Dir].State == p.Valid {
			continue
		}
		var roots []p.CanonicalPath
		for _, candidate := range skill.Checkouts {
			if candidate.Source == id.Source {
				roots = append(roots, candidate.Root)
			}
		}
		isCheckout := len(roots) > 0
		if !isCheckout && id.RelativeDir == "" && pathmatch.Directory(string(id.Source), string(skill.Dir)) {
			roots = append(roots, skill.Dir)
		}
		for _, root := range roots {
			if checkout != "" && !pathmatch.Directory(string(checkout), string(root)) {
				continue
			}
			if found != nil && found.Root != root {
				return nil, "当前有多个匹配位置，无法唯一定位。请返回技能列表重新扫描。"
			}
			if found == nil {
				found = &Location{Skill: skill, Root: root, IsCheckout: isCheckout}
			}
		}
	}
	if found == nil {
		return nil, "当前找不到原技能或检出位置。请返回技能列表重新扫描。"
	}
	return found, ""
}
