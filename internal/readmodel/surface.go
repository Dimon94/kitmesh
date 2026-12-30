package readmodel

import (
	"cmp"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
)

var _ p.Surface[SurfaceFacts, SurfaceReport] = Surface

// SurfaceFacts 是一次只读核对取得的磁盘事实。Readbacks 按主张逐目标读回，Reach 按目录列出读者与候选。
type SurfaceFacts struct {
	Digests     map[p.CanonicalPath]string
	Versions    map[p.Host]map[string]string
	Records     p.Records
	ProjectUses ProjectUses
	Profiles    []p.Profile
	Blocked     []p.BlockedHost
	Readbacks   []p.Readback
	Reach       map[p.CanonicalPath][]SurfaceRoute
	Residue     map[p.CanonicalPath][]projection.HostResidue
	Indexes     []p.IndexHealth
	Issues      []p.Issue
	Support     map[p.Host]p.Support
	Command     p.NativeCommand
	At          time.Time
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
	Host       p.Host
	Expected   p.ExposureLevel
	Mode       p.IndexMode
	Support    p.Support
	Readback   *p.Readback
	ProjectUse *ProjectUse
	Command    string
	Cells      []SurfaceCell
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
	batch := reviewBatch(scope, report.Paths, facts, samples)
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
			target := projection.ProjectTarget{SurfaceScope: p.SurfaceScope{Workspace: path.Location.Workspace, Host: profile.Host}, Dir: path.Location.Dir}
			if use, ok := facts.ProjectUses[target]; ok {
				host.ProjectUse = &use
			}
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
				host.Cells = append(host.Cells, batch.cell(d, *path, host))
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

// 同批已限定工作区和平台，每个宿主的运行形态只接受当前版本。
type sessionKey struct {
	host          p.Host
	runtime, name string
}

// 先排除过期和缺证样本，再核对独立正对照，最后统计实际参与判定的会话。
type sessionBatch struct {
	samples []p.SessionObservation
	used    map[sessionKey]int
	reasons map[sessionCell]string
}
type sessionCell struct {
	host      p.Host
	dir       p.CanonicalPath
	dimension p.Dimension
}

func reviewBatch(scope p.SurfaceScope, paths []SurfacePath, f SurfaceFacts, samples []p.SessionObservation) sessionBatch {
	b := sessionBatch{used: map[sessionKey]int{}, reasons: map[sessionCell]string{}}
	controls := map[sessionKey][]p.SessionObservation{}
	var valid []p.SessionObservation
	for _, s := range samples {
		if s.Workspace != scope.Workspace || scope.Host != "" && s.Host != scope.Host {
			continue
		}
		key := sessionCell{s.Host, s.Target.Dir, s.Dimension}
		i := slices.IndexFunc(paths, func(path SurfacePath) bool {
			return path.Location.Dir == s.Target.Dir && path.Location.Workspace == scope.Workspace
		})
		if i < 0 || !slices.Contains(dimensions, s.Dimension) {
			continue
		}
		version := f.Versions[s.Host][s.Runtime]
		mode := cmp.Or(p.IndexMode(f.Records.IndexModes[s.Host]), p.StaticIndex)
		for _, index := range f.Indexes {
			if index.Host == s.Host && index.Actual != "" {
				mode = index.Actual
				break
			}
		}
		switch {
		case s.Session == "" || s.Evidence == "" || s.Platform == "" || s.Runtime == "" || s.HostVersion == "" || s.At.IsZero() || s.At.After(f.At) || s.TargetDigest == "" || (s.Verdict != p.Yes && s.Verdict != p.No):
			b.reasons[key] = "缺少有效的会话证据、时间或原件摘要。"
		case version == "":
			b.reasons[key] = "无法确认当前版本"
		case s.Target.Workspace != scope.Workspace || s.Platform != runtime.GOOS || s.HostVersion != version || s.Mode != mode || s.Level != expected(f.Records, scope, paths[i], s.Host) || s.TargetDigest != f.Digests[s.Target.Dir]:
			b.reasons[key] = "采样环境、目标内容、档位或索引模式已变化。请新开会话复核。"
		case s.ControlSession == "":
			id := sessionKey{s.Host, s.Runtime, s.Session}
			controls[id] = append(controls[id], s)
			b.reasons[key] = "缺少独立的成功正对照。"
		default:
			valid = append(valid, s)
		}
	}
	referenced := map[sessionKey]bool{}
	observed := map[sessionKey]bool{}
	for _, s := range valid {
		id := sessionKey{s.Host, s.Runtime, s.ControlSession}
		c := controls[id]
		if len(c) != 1 || c[0].Verdict != p.Yes || c[0].Deviation != "" || s.ControlSession == s.Session {
			b.reasons[sessionCell{s.Host, s.Target.Dir, s.Dimension}] = "缺少同一环境下唯一、独立的成功正对照。"
			continue
		}
		referenced[id] = true
		b.samples = append(b.samples, s)
		observed[sessionKey{s.Host, s.Runtime, s.Session}] = true
	}
	// 对照与观测共用会话时，两边都不能作证。缺少合格对照的样本不占用会话。
	b.samples = slices.DeleteFunc(b.samples, func(s p.SessionObservation) bool {
		id := sessionKey{s.Host, s.Runtime, s.Session}
		if !referenced[id] && !observed[sessionKey{s.Host, s.Runtime, s.ControlSession}] {
			b.used[id]++
			return false
		}
		b.reasons[sessionCell{s.Host, s.Target.Dir, s.Dimension}] = "正对照与观测共用一个会话，证据不独立。请新开会话复核。"
		return true
	})
	return b
}

func (b sessionBatch) cell(d p.Dimension, path SurfacePath, host SurfaceHost) SurfaceCell {
	c := SurfaceCell{Dimension: d}
	var duplicate, conflict bool
	for _, s := range b.samples {
		if s.Dimension != d || s.Host != host.Host || s.Target.Dir != path.Location.Dir {
			continue
		}
		duplicate = duplicate || b.used[sessionKey{s.Host, s.Runtime, s.Session}] > 1
		if s.Deviation != "" {
			if d != p.Explicit {
				c.Counter = append(c.Counter, s)
				continue
			}
			s.Verdict = p.No
			c.Counter = append(c.Counter, s)
		} else {
			c.Samples = append(c.Samples, s)
		}
		if c.Verdict != p.Unknown && c.Verdict != s.Verdict {
			conflict = true
		}
		c.Verdict = s.Verdict
	}
	switch {
	case duplicate:
		c.Verdict = p.Unknown
		c.Reason = "多个维度共用一个会话，证据不独立。请为每个维度新开会话。"
	case conflict:
		c.Verdict = p.Unknown
		c.Reason = "会话证据相互矛盾，双方均保留。请新开会话复核。"
	case len(c.Counter) > 0 && len(c.Samples) == 0:
		c.Reason = "会话读取了其他目标，只计为反证。"
	case c.Verdict == p.Unknown:
		c.Reason = cmp.Or(b.reasons[sessionCell{host.Host, path.Location.Dir, d}], "尚无独立新会话证据。")
	}
	return c
}
