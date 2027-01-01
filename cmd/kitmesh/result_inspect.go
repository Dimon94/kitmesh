package main

import (
	"path/filepath"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/egoist/mygo/ui"
)

// 按技能身份与规范路径定位原行，不用展示名反查。
func resolveInspectTarget(m app.SkillReadModel, id p.SkillID, dir, workspace p.CanonicalPath, host p.Host, fallbackName string) (p.Row, p.SurfaceScope) {
	scope := p.SurfaceScope{Host: host, Workspace: workspace}
	if workspace != "" {
		for _, skill := range m.Catalog.Skills {
			if skill.Workspace == workspace && skill.Dir == dir {
				return skill.Row, scope
			}
		}
		for _, row := range m.Catalog.Unattributed {
			if row.Workspace == workspace && row.Dir == dir {
				return row, scope
			}
		}
	} else {
		for _, skill := range m.Catalog.Skills {
			if skill.Workspace != "" || skill.ID != id {
				continue
			}
			if skill.Dir == dir {
				return skill.Row, scope
			}
			if row := inspectRow(m, id, skill.Row); row.Dir == dir {
				return row, scope
			}
		}
	}
	name := fallbackName
	if name == "" && dir != "" {
		name = filepath.Base(string(dir))
	}
	return p.Row{Workspace: workspace, RowID: p.RowID(dir), Dir: dir, Name: name}, scope
}

// 同源多检出合成一行时，行目录可能是未受管的检出。个人范围改用受管检出的目录，行编号不变，安装入口仍按它关联。
func inspectRow(m app.SkillReadModel, id p.SkillID, row p.Row) p.Row {
	if row.Workspace != "" {
		return row
	}
	for _, managed := range m.Records.Managed {
		if managed.ID == id {
			row.Dir = p.CanonicalPath(filepath.Join(string(managed.CheckoutRoot), filepath.FromSlash(id.RelativeDir)))
		}
	}
	return row
}

func inspectResultButton(a *app.App, key string, id p.SkillID, dir, workspace p.CanonicalPath, host p.Host, name string) ui.Element {
	label := "使用位置　" + name + " · " + hostNames([]p.Host{host})
	return pill("使用位置", false).Key(key).Label(label).OnClick(func() {
		row, scope := resolveInspectTarget(a.Model(), id, dir, workspace, host, name)
		a.InspectSkill(row, scope)
	})
}
