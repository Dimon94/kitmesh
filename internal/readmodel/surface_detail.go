package readmodel

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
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
	// EntryUnread 表示当前宿主没有入口，且它读取的位置有问题，不能断定尚未安装。
	// Unread 逐条给出原因和路径，已由 Blocked 说明的问题不再列入。
	EntryUnread bool
	Unread      []p.Issue
	// Withdrawn 仅在当前宿主已停用时存在，列出残留。Readable 是残留之外仍会读到本技能的入口。
	// 停用时读不到的位置都进 Unread，不用 Gaps。
	Withdrawn *projection.HostResidue
	Readable  []p.Installation
}

// EntryPlaces 是所选宿主在当前范围读取的技能根、本技能的入口名和本轮扫描的问题。
type EntryPlaces struct {
	Roots  []string
	Name   string
	Issues []p.Issue
	// Withdrawn 是停用后的残留核对结果，未停用时为空。
	Withdrawn *projection.HostResidue
}

type SurfaceStatus int

const (
	SurfaceMissing SurfaceStatus = iota
	SurfaceUnverified
	SurfaceConflict
	SurfacePresent
	SurfaceDisabled
)

func DescribeSurface(row p.Row, c p.Catalog, r SurfaceReport, projectIssues []p.Issue, places EntryPlaces) SurfaceDetail {
	scope := r.Scope
	d := SurfaceDetail{Host: SurfaceHost{Host: scope.Host}}
	var id p.RowID
	d.Name = row.Name
	selected := slices.IndexFunc(c.Skills, func(s p.Skill) bool { return s.Dir == row.Dir && s.Workspace == scope.Workspace })
	if selected < 0 && row.Workspace == "" && scope.Workspace == "" {
		// 同源多检出合成一行，行目录可能是另一份检出。受管检出按行编号认回这一行。
		selected = slices.IndexFunc(c.Skills, func(s p.Skill) bool { return s.Workspace == "" && s.RowID == row.RowID })
	}
	if selected >= 0 {
		s := c.Skills[selected]
		id, d.Name = s.RowID, s.Name
		d.Checkouts = s.Checkouts
		if scope.Workspace == "" {
			d.Original = row.Dir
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
			if places.Withdrawn != nil {
				d.Unread = append(d.Unread, issue)
			} else {
				d.Gaps = append(d.Gaps, issue.Path)
			}
		}
	}
	if id != "" || len(d.Entries) > 0 {
		d.target = row.Dir
	}
	d.UpdateCells(r)
	if b := d.Host.Readback; b != nil && b.Entry == p.VerificationFailed {
		d.Gaps = append(d.Gaps, b.Target.Path)
	}
	if d.CommandDir == "" || places.Withdrawn != nil {
		d.findUnread(places)
	}
	if places.Withdrawn != nil {
		d.describeWithdrawn(places.Withdrawn)
	}
	switch {
	case d.Withdrawn != nil:
		d.Status = SurfaceDisabled
	case d.EntryUnread || len(d.Gaps) > 0:
		d.Status = SurfaceUnverified
	case len(d.Conflicts) > 0:
		d.Status = SurfaceConflict
	case d.CommandDir != "":
		d.Status = SurfacePresent
	}
	return d
}

// describeWithdrawn 把残留、仍可读的入口和读不到的位置分开。残留入口不再算作可读入口。
func (d *SurfaceDetail) describeWithdrawn(h *projection.HostResidue) {
	d.Withdrawn = h
	residue := func(e p.Installation) bool { return h.Entry != "" && e.AsFound == h.Entry }
	for _, e := range d.Entries {
		if slices.Contains(e.Hosts, d.Host.Host) && !residue(e) {
			d.Readable = append(d.Readable, e)
		}
	}
	d.Conflicts = slices.DeleteFunc(d.Conflicts, residue)
	d.SameNameHints = slices.DeleteFunc(d.SameNameHints, residue)
	for _, gap := range h.Gaps {
		if !d.rootUnread(gap.Path) && !slices.ContainsFunc(d.Unread, func(u p.Issue) bool { return within(u.Path, gap.Path) }) {
			d.Unread = append(d.Unread, gap)
		}
	}
	d.EntryUnread = d.EntryUnread || len(d.Unread) > 0 || len(h.Gaps) > 0
}

// rootUnread 判断该路径读不到的原因是否已由 Blocked 说明。
func (d *SurfaceDetail) rootUnread(path string) bool {
	b := d.Blocked
	return b != nil && (b.Reason == hostprofile.RootUnreadable || b.Reason == hostprofile.RootNotDirectory) && within(b.Path, path)
}

// findUnread 只在当前宿主没有入口或已停用时调用。同一问题已由 Blocked 或 Unread 说明时，不再重复列出。
func (d *SurfaceDetail) findUnread(places EntryPlaces) {
	var paths []string
	for _, issue := range places.Issues {
		place, ok := places.locate(issue.Path)
		if !ok {
			continue
		}
		d.EntryUnread = true
		paths = append(paths, place)
		if d.rootUnread(issue.Path) {
			continue
		}
		if !slices.Contains(d.Unread, issue) {
			d.Unread = append(d.Unread, issue)
		}
	}
	d.Gaps = slices.DeleteFunc(d.Gaps, func(gap string) bool {
		gap, _ = places.locate(gap)
		return slices.ContainsFunc(paths, func(path string) bool { return within(path, gap) || within(gap, path) })
	})
}

// locate 判断路径是否为技能根、本技能入口或其内部，并把入口目录名统一成 Name 的写法。
// 只有入口目录名忽略大小写，与同名判断一致；根路径和更深层按原样比较。
func (places EntryPlaces) locate(path string) (string, bool) {
	for _, root := range places.Roots {
		if path == root {
			return path, true
		}
		if rest, ok := strings.CutPrefix(path, root+string(filepath.Separator)); ok {
			name, inner, _ := strings.Cut(rest, string(filepath.Separator))
			if strings.EqualFold(name, places.Name) {
				return filepath.Join(root, places.Name, inner), true
			}
		}
	}
	return path, false
}

// within 按完整路径层级比较，alpha-2 不在 alpha 内。
func within(dir, path string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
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
