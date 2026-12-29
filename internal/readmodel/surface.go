package readmodel

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
)

var _ p.Surface[SurfaceFacts, SurfaceReport] = Surface

// SurfaceFacts 是一次只读核对取得的磁盘事实。Readbacks 按主张逐目标读回，Reach 按目录列出读者与候选。
type SurfaceFacts struct {
	Records   p.Records
	Profiles  []p.Profile
	Blocked   []p.BlockedHost
	Readbacks []p.Readback
	Reach     map[p.CanonicalPath][]SurfaceRoute
	Residue   map[p.CanonicalPath][]projection.HostResidue
	Indexes   []p.IndexHealth
	Issues    []p.Issue
	Support   map[p.Host]p.Support
	Command   p.NativeCommand
	At        time.Time
}

// SurfaceReport 只读，不调和。缺证据的格子保持 Unknown。
type SurfaceReport struct {
	Scope      p.SurfaceScope
	At         time.Time
	Paths      []SurfacePath
	Collisions []NameCollision
	Indexes    []p.IndexHealth
	Blocked    []p.BlockedHost
	Issues     []p.Issue
}

// SurfacePath 是一个物理目录。同名两份检出各占一行，不按名称合并。
type SurfacePath struct {
	Location p.Location
	Name     string
	ID       p.SkillID
	Readers  []p.Reach
	Routes   []SurfaceRoute
	Residue  []projection.HostResidue
	Hosts    []SurfaceHost
}

// SurfaceRoute 保留原见路径的实际工作区。写入受限不取消读者身份。
type SurfaceRoute struct {
	p.Reach
	Workspace p.CanonicalPath
	Installed bool
	Support   p.Support
	Blocked   *p.BlockedHost
}

// NameCollision 中 Shadows 为真时，个人 First 遮蔽项目 Second，否则两处存在同名歧义。
type NameCollision struct {
	Host          p.Host
	Name          string
	First, Second p.Location
	Shadows       bool
}

// SurfaceHost 分列期望档位、盘面读回与三维度会话证据。
type SurfaceHost struct {
	Host     p.Host
	Expected p.ExposureLevel
	Mode     p.IndexMode
	Support  p.Support
	Readback *p.Readback
	Command  string
	Cells    []SurfaceCell
}

// SurfaceCell 的 Verdict 只来自匹配当前目标、档位和模式的独立会话。
// Samples 保留全部采用的证据，矛盾时双方都在；Counter 是指向别处的错目标反证。
type SurfaceCell struct {
	Dimension p.Dimension
	Verdict   p.Verdict
	Samples   []p.SessionObservation
	Counter   []p.SessionObservation
	Reason    string
}

var dimensions = []p.Dimension{p.FirstTurn, p.OnDemand, p.Explicit}

// Surface 按范围列出每个实际目录在各宿主的期望、实际与会话证据。其他范围的样本不进入本报告。
func Surface(catalog p.Catalog, scope p.SurfaceScope, facts SurfaceFacts, samples []p.SessionObservation) SurfaceReport {
	report := SurfaceReport{Scope: scope, At: facts.At, Blocked: facts.Blocked, Issues: facts.Issues}
	for _, h := range facts.Indexes {
		if scope.Host == "" || h.Host == scope.Host {
			report.Indexes = append(report.Indexes, h)
		}
	}
	add := func(loc p.Location, name string, id p.SkillID) {
		if slices.ContainsFunc(report.Paths, func(x SurfacePath) bool { return x.Location.Dir == loc.Dir }) {
			return
		}
		path := SurfacePath{Location: loc, Name: name, ID: id, Routes: facts.Reach[loc.Dir]}
		for _, route := range path.Routes {
			path.Readers = append(path.Readers, route.Reach)
		}
		if scope.Workspace == "" {
			for _, h := range facts.Residue[loc.Dir] {
				if scope.Host == "" || scope.Host == h.Host {
					path.Residue = append(path.Residue, h)
				}
			}
		}
		report.Paths = append(report.Paths, path)
	}
	for _, s := range catalog.Skills {
		if s.Workspace != scope.Workspace {
			continue
		}
		add(p.Location{Workspace: s.Workspace, RowID: s.RowID, Dir: s.Dir, DirectoryID: s.DirectoryID}, s.Name, s.ID)
		for _, c := range s.Checkouts {
			dir := p.CanonicalPath(filepath.Join(string(c.Root), filepath.FromSlash(s.ID.RelativeDir)))
			add(p.Location{Workspace: s.Workspace, Root: c.Root, Dir: dir}, s.Name, s.ID)
		}
	}
	// 受管技能的原件和同源检出未必在扫描根内，按登记逐份列出。
	for _, m := range facts.Records.Managed {
		if scope.Workspace != "" {
			break
		}
		roots := []p.CanonicalPath{m.CheckoutRoot}
		for _, c := range catalog.Checkouts {
			if c.Source == m.ID.Source {
				roots = append(roots, c.Root)
			}
		}
		for _, root := range roots {
			dir := p.CanonicalPath(filepath.Join(string(root), filepath.FromSlash(m.ID.RelativeDir)))
			add(p.Location{Root: root, Dir: dir}, m.DirectorySlug, m.ID)
		}
	}
	for _, r := range catalog.Unattributed {
		if r.Workspace == scope.Workspace {
			add(p.Location{Workspace: r.Workspace, RowID: r.RowID, Dir: r.Dir, DirectoryID: r.DirectoryID}, r.Name, p.SkillID{})
		}
	}
	// 会话实际读到的旁路路径单列，好让反证落在真实位置上。无法归因的路径不按名称继承身份，期望保持未选。
	for _, o := range samples {
		if o.Workspace == scope.Workspace && o.Deviation != "" {
			add(o.Target, filepath.Base(string(o.Target.Dir)), p.SkillID{})
		}
	}
	// 只有读者或候选的入口也列出，不可写宿主和项目候选不会从核对中消失。
	for _, entry := range catalog.Installations {
		if (scope.Workspace == "" || entry.Workspace == scope.Workspace) && len(facts.Reach[entry.Dir]) > 0 {
			add(p.Location{Workspace: entry.Workspace, RowID: entry.RowID, Dir: entry.Dir}, entry.Name, p.SkillID{})
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(facts.Reach)) {
		if len(facts.Reach[dir]) > 0 {
			add(p.Location{Dir: dir}, filepath.Base(string(dir)), p.SkillID{})
		}
	}
	slices.SortStableFunc(report.Paths, func(a, b SurfacePath) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Location.Dir, b.Location.Dir))
	})
	report.Collisions = nameCollisions(catalog.Installations, scope)
	sessions := map[string]int{}
	for _, s := range samples {
		if s.Workspace == scope.Workspace && s.Session != "" {
			sessions[s.Session]++
		}
	}
	for i := range report.Paths {
		path := &report.Paths[i]
		for _, profile := range facts.Profiles {
			if scope.Host != "" && profile.Host != scope.Host {
				continue
			}
			host := SurfaceHost{
				Host: profile.Host, Expected: expected(facts.Records, scope, *path, profile.Host),
				Mode: cmp.Or(p.IndexMode(facts.Records.IndexModes[profile.Host]), p.StaticIndex),
			}
			host.Support = facts.Support[profile.Host]
			if facts.Command != nil && path.Name != "" {
				host.Command = facts.Command(profile.Host, path.Name)
			}
			for j := range facts.Readbacks {
				r := facts.Readbacks[j]
				if r.Target.Claim.Host == profile.Host && path.ID != (p.SkillID{}) && r.Target.Claim.ID == path.ID && sameDir(p.CanonicalPath(filepath.Join(string(r.Target.Root), filepath.FromSlash(path.ID.RelativeDir))), path.Location.Dir) {
					host.Readback = &facts.Readbacks[j]
				}
			}
			for _, d := range dimensions {
				host.Cells = append(host.Cells, cell(d, scope, *path, host, samples, sessions))
			}
			path.Hosts = append(path.Hosts, host)
		}
	}
	return report
}

// 同一宿主、同一工作区内的别名只计一个实际目录。不同项目彼此不可见。
func nameCollisions(entries []p.Installation, scope p.SurfaceScope) []NameCollision {
	type key struct {
		host p.Host
		name string
	}
	groups := map[key][]p.Location{}
	var pairs []NameCollision
	for _, entry := range entries {
		if scope.Workspace != "" && entry.Workspace != "" && entry.Workspace != scope.Workspace {
			continue
		}
		name := cmp.Or(strings.TrimSpace(entry.Name), filepath.Base(entry.AsFound))
		loc := p.Location{Workspace: entry.Workspace, RowID: entry.RowID, Dir: entry.Dir}
		for _, host := range entry.Hosts {
			if scope.Host != "" && host != scope.Host {
				continue
			}
			k := key{host, strings.ToLower(name)}
			if slices.ContainsFunc(groups[k], func(x p.Location) bool { return x.Dir == loc.Dir && x.Workspace == loc.Workspace }) {
				continue
			}
			for _, prior := range groups[k] {
				if prior.Dir == loc.Dir || prior.Workspace != "" && loc.Workspace != "" && prior.Workspace != loc.Workspace {
					continue
				}
				first, second := prior, loc
				if second.Workspace == "" && first.Workspace != "" {
					first, second = second, first
				}
				pairs = append(pairs, NameCollision{Host: host, Name: name, First: first, Second: second, Shadows: host == p.Claude && first.Workspace != second.Workspace})
			}
			groups[k] = append(groups[k], loc)
		}
	}
	return pairs
}

func sameDir(a, b p.CanonicalPath) bool {
	return filepath.Clean(string(a)) == filepath.Clean(string(b))
}

func expected(records p.Records, scope p.SurfaceScope, path SurfacePath, host p.Host) p.ExposureLevel {
	if scope.Workspace != "" {
		for _, c := range records.ProjectClaims {
			if c.Host == host && sameDir(c.Path, path.Location.Dir) {
				return c.Level
			}
		}
		return p.Unselected
	}
	if path.ID == (p.SkillID{}) {
		return p.Unselected
	}
	// 个人主张按物理目标匹配：只有受管记录的检出根下的目录继承主张，同源的其他检出各自未选。
	for _, m := range records.Managed {
		if m.ID != path.ID || !sameDir(p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir))), path.Location.Dir) {
			continue
		}
		for _, c := range records.Claims {
			if c.ID == path.ID && c.Host == host {
				return c.Level
			}
		}
	}
	return p.Unselected
}

// cell 只采用目标、宿主、档位与模式都与当前一致，证据位置、平台、版本、运行形态和时间齐全且会话独立的样本。
func cell(d p.Dimension, scope p.SurfaceScope, path SurfacePath, host SurfaceHost, samples []p.SessionObservation, sessions map[string]int) SurfaceCell {
	c := SurfaceCell{Dimension: d}
	var stale, missing, duplicate bool
	for _, s := range samples {
		if s.Dimension != d || s.Host != host.Host || s.Workspace != scope.Workspace || !sameDir(s.Target.Dir, path.Location.Dir) {
			continue
		}
		switch {
		case s.Deviation != "":
			c.Counter = append(c.Counter, s)
		case s.Level != host.Expected || (host.Host == p.Antigravity || host.Expected == p.Indexed) && s.Mode != host.Mode:
			stale = true
		case s.Evidence == "" || s.Session == "" || s.Platform == "" || s.HostVersion == "" || s.Runtime == "" || s.At.IsZero():
			missing = true
		case sessions[s.Session] > 1:
			duplicate = true
			c.Samples = append(c.Samples, s)
		default:
			c.Samples = append(c.Samples, s)
		}
	}
	switch {
	case duplicate:
		c.Reason = "多个维度共用一个会话，证据不独立。请为每个维度新开会话。"
	case len(c.Samples) > 0 && slices.ContainsFunc(c.Samples, func(s p.SessionObservation) bool { return s.Verdict != c.Samples[0].Verdict }):
		c.Reason = "会话证据相互矛盾，双方均保留。请新开会话复核。"
	case len(c.Samples) > 0 && c.Samples[0].Verdict != p.Unknown:
		c.Verdict = c.Samples[0].Verdict
	case len(c.Counter) > 0:
		c.Reason = "会话读取了其他目标，只计为反证。"
	case stale:
		c.Reason = "证据记录的档位或索引模式与当前不符，已过期。请按当前设置新开会话。"
	case missing:
		c.Reason = "缺少会话轨迹、平台、宿主版本、运行形态或时间，不判通过或失败。"
	default:
		c.Reason = "尚无独立新会话证据。"
	}
	return c
}
