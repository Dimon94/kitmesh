package readmodel

import (
	"path/filepath"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// HiddenUpdates 个人列表展示聚合行的全部检出。搜索和项目行只认命中的实际目录。
func HiddenUpdates(c p.Catalog, selected p.UpdateSelection, visible map[p.RowID]bool, searching bool) p.UpdateSelection {
	var hidden p.UpdateSelection
	for _, root := range selected.Roots {
		if !slices.ContainsFunc(c.Skills, func(s p.Skill) bool {
			return visible[s.RowID] && slices.Contains(s.Checkouts, p.Checkout{Root: root, Source: s.ID.Source}) &&
				((!searching && s.Workspace == "") || string(s.Dir) == filepath.Join(string(root), filepath.FromSlash(s.ID.RelativeDir)))
		}) {
			hidden.Roots = append(hidden.Roots, root)
		}
	}
	for _, dir := range selected.Originals {
		if !slices.ContainsFunc(c.Skills, func(s p.Skill) bool { return visible[s.RowID] && s.Dir == dir }) {
			hidden.Originals = append(hidden.Originals, dir)
		}
	}
	return hidden
}
