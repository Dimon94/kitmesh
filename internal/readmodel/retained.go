package readmodel

import (
	"path/filepath"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// Retained 只列本行已登记的个人原件。同一行的多份检出各自提供实际目录。
func Retained(c p.Catalog, originals []p.Original, row p.RowID) []p.Original {
	for _, s := range c.Skills {
		if s.RowID != row || s.Workspace != "" {
			continue
		}
		var paths []p.Original
		for _, o := range originals {
			if o.Anchor != nil && p.SourceKey(o.Path) == s.ID.Source {
				paths = append(paths, o)
				continue
			}
			for _, checkout := range s.Checkouts {
				dir := filepath.Join(string(checkout.Root), filepath.FromSlash(s.ID.RelativeDir))
				if checkout.Source == s.ID.Source && dir == string(o.Path) {
					paths = append(paths, o)
					break
				}
			}
		}
		return paths
	}
	return nil
}
