package readmodel

import (
	"path/filepath"
	"slices"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// SurfaceDetail 仅保留原选择在当前工作区的入口。名称只用于提供线索或提示冲突，不能给同名技能归属。
type SurfaceDetail struct {
	Name, Problem, Command, Format string
	CommandDir, Original           p.CanonicalPath
	Entries, Conflicts             []p.Installation
	SameNameHints                  []p.Installation
	Checkouts                      []p.Checkout
	Gaps                           []string
	Host                           SurfaceHost
	Blocked                        *p.BlockedHost
	target                         p.CanonicalPath
	Status                         SurfaceStatus
}

type SurfaceStatus int

const (
	SurfaceMissing SurfaceStatus = iota
	SurfaceUnverified
	SurfaceConflict
	SurfacePresent
)

func DescribeSurface(row p.Row, c p.Catalog, r SurfaceReport, projectIssues []p.Issue) SurfaceDetail {
	scope := r.Scope
	d := SurfaceDetail{Host: SurfaceHost{Host: scope.Host}}
	var id p.RowID
	d.Name = row.Name
	for _, s := range c.Skills {
		if s.Dir == row.Dir && s.Workspace == scope.Workspace {
			id, d.Name = s.RowID, s.Name
			d.Checkouts = s.Checkouts
			if scope.Workspace == "" {
				d.Original = s.Dir
			}
		}
	}
	for _, s := range c.Unattributed {
		if s.Dir == row.Dir && s.Workspace == scope.Workspace {
			id, d.Name = s.RowID, s.Name
		}
	}
	// 切换工作区后，单个同名入口只提供线索。歧义须有当前宿主在本范围的实际目标对。
	ambiguous := slices.ContainsFunc(r.Collisions, func(pair NameCollision) bool {
		return pair.Host == scope.Host && pair.First.Workspace == scope.Workspace &&
			pair.Second.Workspace == scope.Workspace && strings.EqualFold(pair.Name, strings.TrimSpace(d.Name))
	})
	for _, e := range c.Installations {
		if e.Workspace != scope.Workspace {
			continue
		}
		if e.Dir == row.Dir || id != "" && e.RowID == id {
			d.Entries = append(d.Entries, e)
			if slices.Contains(e.Hosts, scope.Host) {
				d.CommandDir = e.Dir
			}
		} else if strings.EqualFold(strings.TrimSpace(e.Name), strings.TrimSpace(d.Name)) && slices.Contains(e.Hosts, scope.Host) {
			if ambiguous {
				d.Conflicts = append(d.Conflicts, e)
			} else {
				d.SameNameHints = append(d.SameNameHints, e)
			}
		}
	}
	if scope.Workspace != "" {
		if _, ok := c.Projects[scope.Workspace]; !ok {
			d.Problem = "范围已消失。本轮未见所选项目，请重新选择检查范围。"
			return d
		}
	}
	if id == "" && len(d.Entries) == 0 && scope.Workspace == row.Workspace {
		d.Problem = "无法定位原选择。请恢复技能入口后重查，或关闭详情并从列表重新选择技能。"
		return d
	}
	for _, b := range r.Blocked {
		if b.Host == scope.Host {
			d.Blocked = &b
		}
	}
	issues := r.Issues
	if scope.Workspace != "" {
		issues = projectIssues
	}
	for _, issue := range issues {
		// 技能自身的问题影响所有宿主，入口和技能目录的问题只影响其读者。
		if (scope.Workspace == row.Workspace && (issue.Path == string(row.Dir) || filepath.Dir(issue.Path) == string(row.Dir))) || slices.ContainsFunc(d.Entries, func(e p.Installation) bool {
			return slices.Contains(e.Hosts, scope.Host) && (e.AsFound == issue.Path || e.Root == issue.Path)
		}) {
			d.Gaps = append(d.Gaps, issue.Path)
		}
	}
	if id != "" || len(d.Entries) > 0 {
		d.target = row.Dir
	}
	d.UpdateCells(r)
	if b := d.Host.Readback; b != nil && b.Entry == p.VerificationFailed {
		d.Gaps = append(d.Gaps, b.Target.Path)
	}
	switch {
	case len(d.Gaps) > 0:
		d.Status = SurfaceUnverified
	case len(d.Conflicts) > 0:
		d.Status = SurfaceConflict
	case d.CommandDir != "":
		d.Status = SurfacePresent
	}
	return d
}

func (d *SurfaceDetail) UpdateCells(r SurfaceReport) {
	for _, path := range r.Paths {
		if path.Location.Dir == d.target && path.Location.Workspace == r.Scope.Workspace {
			for _, h := range path.Hosts {
				if h.Host == r.Scope.Host {
					d.Host = h
					return
				}
			}
		}
	}
}
