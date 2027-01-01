package app

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// Inspection 是主窗口的只读核对。它不调和，只列期望、读回与会话证据。
type Inspection struct {
	Report                  readmodel.SurfaceReport
	Row                     p.Row
	Detail                  readmodel.SurfaceDetail
	Loading, ReadingRequest bool
	catalog                 p.Catalog
	HostHints               []string
	// Antigravity 只在用户选定请求库时读取，绑定观察时的范围、运行形态与索引模式；重查或关闭核对即释放。
	Antigravity        *projection.AntigravityRequest
	AntigravityRuntime string
	AntigravityMode    p.IndexMode
	facts              readmodel.SurfaceFacts
	samples            []p.SessionObservation
	targets            map[p.CanonicalPath]bool
}

// SelectedResidue 用本轮全部宿主的入口定位唯一原件，只返回当前范围的残留。
// 入口标记缺失或归属有歧义时，不能从该入口反推原件。
func (v *Inspection) SelectedResidue() *readmodel.SurfacePath {
	if v.Report.Scope.Workspace != "" || v.Row.Workspace != "" || v.Row.Dir == "" {
		return nil
	}
	var original p.CanonicalPath
	for dir, hosts := range v.facts.Residue {
		if dir != v.Row.Dir && !slices.ContainsFunc(hosts, func(h projection.HostResidue) bool {
			return h.Entry == string(v.Row.Dir) && !slices.ContainsFunc(h.Gaps, func(g p.Issue) bool { return filepath.Dir(g.Path) == h.Entry })
		}) {
			continue
		}
		if original != "" {
			return nil
		}
		original = dir
	}
	for i := range v.Report.Paths {
		path := &v.Report.Paths[i]
		if path.Location.Dir == original && len(path.Residue) > 0 {
			return path
		}
	}
	return nil
}

// LoadView 是启动时刷新的用法报表。Err 非空时 Report 为零值，不沿用旧合计。
type LoadView struct {
	Report loadreport.Report
	Err    error
}

// InspectSurface 读取当前登记、宿主入口、索引与读者，按范围生成核对。切换范围清空旧会话证据。
func (a *App) InspectSurface(scope p.SurfaceScope) {
	a.InspectSkill(p.Row{}, scope)
}

// entryPlaces 列出所选宿主在本范围读取的技能根，以及本技能在其中的入口名。
func entryPlaces(row p.Row, scope p.SurfaceScope, routes []p.Profile, m Scan) readmodel.EntryPlaces {
	places := readmodel.EntryPlaces{Name: filepath.Base(string(row.Dir)), Issues: m.Issues}
	if i := slices.IndexFunc(m.Catalog.Skills, func(s p.Skill) bool { return s.Dir == row.Dir }); i >= 0 {
		s := m.Catalog.Skills[i]
		places.Name = entryName(s.Dir, s.ID, len(s.Checkouts) > 0, m.Records)
	}
	if scope.Workspace != "" {
		places.Roots = discovery.ProjectRoots(scope.Workspace, scope.Host)
		places.Issues = m.Projects.Issues
		return places
	}
	for _, route := range routes {
		if route.Host == scope.Host {
			places.Roots = append(places.Roots, route.Root)
			for _, shared := range route.SharedRoots {
				places.Roots = append(places.Roots, shared.Path)
			}
		}
	}
	return places
}

// InspectSkill 在独立的只读扫描中定位原行。等待期间不发布上一次的路径或证据。
func (a *App) InspectSkill(row p.Row, scope p.SurfaceScope) {
	a.inspectSkill(row, scope, func() Scan {
		return a.scan(context.Background(), registry.New(a.locations).Load)
	})
}

func (a *App) inspectSkill(row p.Row, scope p.SurfaceScope, scan func() Scan) {
	current := a.model.Peek()
	prev := current.Inspection
	baseUses := current.projectUses
	pending := &Inspection{Row: row, Loading: true, Report: readmodel.SurfaceReport{Scope: scope}}
	a.readInspection(pending, func() *Inspection {
		m := scan()
		next := &Inspection{Row: row, catalog: m.Catalog, Report: readmodel.SurfaceReport{Scope: scope}}
		if m.Blocked != nil {
			next.Detail.Problem = "登记无法读取。请关闭面板，检查登记后重新扫描。"
			return next
		}
		proj := a.projector()
		// 读者、候选和残留索引按完整宿主路由列出；写资格只决定 Blocked，不让宿主从核对中消失。
		routes := hostprofile.Routes(a.locations.Home)
		writable, blocked := hostprofile.InstallOptions(a.locations)
		for _, route := range routes {
			listed := func(h p.Host) bool { return h == route.Host }
			if !slices.ContainsFunc(writable, func(w p.Profile) bool { return listed(w.Host) }) &&
				!slices.ContainsFunc(blocked, func(b p.BlockedHost) bool { return listed(b.Host) }) {
				blocked = append(blocked, p.BlockedHost{Host: route.Host, Issue: p.Issue{Path: route.Root, Reason: "未检测到该宿主程序，只读列出预期入口，不可写入。安装宿主后点「重查」。"}})
			}
		}
		facts := readmodel.SurfaceFacts{
			Records: m.Records, Profiles: routes, Blocked: blocked, At: a.now(),
			Support: map[p.Host]p.Support{}, Reach: map[p.CanonicalPath][]readmodel.SurfaceRoute{},
			Command: hostprofile.NativeCommand, Issues: slices.Clone(m.Issues),
		}
		if scope.Workspace != "" {
			// 个人目录的权限和路径不适用于项目，只保留程序本身的问题。
			facts.Blocked = nil
			for _, b := range blocked {
				if slices.Contains(m.InstalledHosts, b.Host) {
					continue
				}
				if slices.ContainsFunc(routes, func(r p.Profile) bool { return r.Host == b.Host && r.Root == b.Path }) {
					b.Path = ""
				}
				facts.Blocked = append(facts.Blocked, b)
			}
			if m.projectUses == nil {
				m.projectUses = a.readProjectUses(m, scope, nil)
			}
			facts.ProjectUses = *m.projectUses
		}
		for _, profile := range routes {
			facts.Support[profile.Host] = hostprofile.Support(profile, scope)
			facts.Indexes = append(facts.Indexes, proj.InspectIndex(profile.Host, indexMode(m.Records, profile.Host)))
			route := readmodel.SurfaceRoute{Installed: slices.Contains(m.InstalledHosts, profile.Host)}
			for i := range blocked {
				if blocked[i].Host == profile.Host {
					route.Blocked = &blocked[i]
					break
				}
			}
			for _, entry := range m.Catalog.Installations {
				// 个人核对也列项目入口，Readers 将其标为候选；项目核对只列本项目。
				if scope.Workspace == "" || entry.Workspace == scope.Workspace {
					for _, reach := range hostprofile.Readers(profile, entry) {
						route.Reach, route.Workspace = reach, entry.Workspace
						route.Support = hostprofile.Support(profile, p.SurfaceScope{Workspace: entry.Workspace, Host: profile.Host})
						facts.Reach[entry.Dir] = append(facts.Reach[entry.Dir], route)
					}
				}
			}
		}
		var withdrawn *projection.HostResidue
		if scope.Workspace == "" {
			facts.Residue = map[p.CanonicalPath][]projection.HostResidue{}
			disabled := func(id p.SkillID) bool {
				return slices.ContainsFunc(m.Records.Claims, func(c p.Claim) bool {
					return c.ID == id && c.Host == scope.Host && c.Level == p.Disabled
				})
			}
			for _, managed := range m.Records.Managed {
				dir := p.CanonicalPath(filepath.Join(string(managed.CheckoutRoot), filepath.FromSlash(managed.ID.RelativeDir)))
				facts.Residue[dir] = proj.InspectResidue(m.Records, managed)
				if dir == row.Dir && disabled(managed.ID) {
					residue := proj.WithdrawnResidue(m.Records, managed, scope.Host)
					withdrawn = &residue
				}
			}
			targets, issues := proj.ClaimTargets(m.Records)
			for _, profile := range routes {
				if withdrawn != nil && profile.Host == scope.Host {
					// 停用时不做安装读回。所选宿主不可用由 Blocked 说明，不算位置读不到。
					issues = slices.DeleteFunc(issues, func(i p.Issue) bool { return i.Path == profile.Root })
				}
			}
			facts.Issues = append(facts.Issues, issues...)
			for _, t := range targets {
				// 停用没有应有入口，改由残留核对。
				if t.Claim.Level != p.Disabled {
					facts.Readbacks = append(facts.Readbacks, proj.InspectInstallation(t))
				}
			}
		}
		next.facts = facts
		if prev != nil && prev.Report.Scope == scope && prev.Row.RowID == row.RowID {
			next.samples = prev.samples
		}
		next.Report = readmodel.Surface(m.Catalog, scope, facts, nil)
		if len(next.samples) > 0 {
			a.reviewSamples(next)
		}
		if row.RowID != "" {
			places := entryPlaces(row, scope, routes, m)
			places.Withdrawn = withdrawn
			next.Detail = readmodel.DescribeSurface(row, m.Catalog, next.Report, m.Projects.Issues, places)
			for _, hint := range slices.Concat(m.Residue.SharedConfigHints, m.Residue.UnverifiedPi) {
				if hint.Host == scope.Host {
					next.HostHints = append(next.HostHints, hint.Path)
				}
			}
			next.Detail.Format = hostprofile.NativeCommand(scope.Host, "<name>")
			if dir := next.Detail.CommandDir; dir != "" {
				name, _, err := discovery.Metadata(filepath.Join(string(dir), "SKILL.md"))
				if err == nil && name != "" && name == next.Detail.Name {
					next.Detail.Command = hostprofile.NativeCommand(scope.Host, name)
				}
			}
		}
		return next
	}, baseUses)
}

// 每次请求用自己的等待对象。只合并当前请求的结果，保留读取期间发生的搜索等更新。
func (a *App) readInspection(pending *Inspection, read func() *Inspection, baseUses *readmodel.ProjectUses) {
	m := a.model.Peek()
	if m.Inspection == nil || m.Inspection.Report.Scope != pending.Report.Scope || m.Inspection.Row.RowID != pending.Row.RowID {
		a.clearIndexActionPreview(&m)
	}
	m.Inspection = pending
	a.model.Set(m)
	publish := func(result *Inspection) {
		current := a.model.Peek()
		if current.Inspection != pending {
			return
		}
		current.Inspection = result
		if pending.Loading && result.facts.ProjectUses != nil && current.projectUses == baseUses {
			uses := make(readmodel.ProjectUses)
			if current.projectUses != nil {
				maps.Copy(uses, *current.projectUses)
			}
			scope := result.Report.Scope
			maps.DeleteFunc(uses, func(target projection.ProjectTarget, _ readmodel.ProjectUse) bool {
				return target.Workspace == scope.Workspace && (scope.Host == "" || target.Host == scope.Host)
			})
			maps.Copy(uses, result.facts.ProjectUses)
			current.projectUses = &uses
		}
		a.model.Set(current)
	}
	if a.post == nil {
		publish(read())
		return
	}
	go func() {
		result := read()
		a.post(func() { publish(result) })
	}()
}

func indexMode(records p.Records, host p.Host) p.IndexMode {
	if mode := records.IndexModes[host]; mode != "" {
		return p.IndexMode(mode)
	}
	return p.StaticIndex
}

// ReviewSession 记入一次独立新会话的证据位置并重算核对。它不启动宿主，也不发送消息。
func (a *App) ReviewSession(observation p.SessionObservation) {
	m := a.model.Peek()
	if m.Inspection == nil || m.Inspection.Loading || m.Inspection.ReadingRequest {
		return
	}
	next := *m.Inspection
	next.samples = append(slices.Clone(next.samples), observation)
	a.reviewSamples(&next)
	next.Detail.UpdateCells(next.Report)
	m.Inspection = &next
	a.model.Set(m)
}

// 只核对本轮目录中已有的目标，不按会话给出的任意路径读盘，也不回填采样摘要。
func (a *App) reviewSamples(v *Inspection) {
	f := v.facts
	f.At = a.now()
	// 首次接收样本前固定目录范围。旁路反证只列在报告里，不纳入读盘范围。
	if v.targets == nil {
		v.targets = map[p.CanonicalPath]bool{}
		for _, path := range v.Report.Paths {
			if path.Location.Workspace == v.Report.Scope.Workspace {
				v.targets[path.Location.Dir] = true
			}
		}
	}
	f.Digests = map[p.CanonicalPath]string{}
	f.Versions = map[p.Host]map[string]string{}
	for _, s := range v.samples {
		if !v.targets[s.Target.Dir] || s.Workspace != v.Report.Scope.Workspace || v.Report.Scope.Host != "" && s.Host != v.Report.Scope.Host || !slices.ContainsFunc(f.Profiles, func(profile p.Profile) bool { return profile.Host == s.Host }) {
			continue
		}
		if _, ok := f.Digests[s.Target.Dir]; !ok {
			f.Digests[s.Target.Dir], _ = discovery.TargetDigest(s.Target.Dir)
		}
		if f.Versions[s.Host] == nil {
			f.Versions[s.Host] = map[string]string{}
		}
		if _, ok := f.Versions[s.Host][s.Runtime]; !ok {
			f.Versions[s.Host][s.Runtime] = hostprofile.Version(a.locations.Home, s.Host, s.Runtime)
		}
	}
	v.Report = readmodel.Surface(v.catalog, v.Report.Scope, f, v.samples)
}

// ObserveAntigravity 只读用户选定的请求库中最近的完整请求，不保存正文。请求绑定当前范围、所选运行形态和
// Antigravity 索引模式；形态未知时只展示请求事实，不填写会话观测。
func (a *App) ObserveAntigravity(path, runtime string) {
	m := a.model.Peek()
	if m.Inspection == nil || m.Inspection.Loading || m.Inspection.ReadingRequest {
		return
	}
	pending := *m.Inspection
	pending.ReadingRequest = true
	pending.Antigravity = nil
	pending.AntigravityRuntime, pending.AntigravityMode = runtime, indexMode(pending.facts.Records, p.Antigravity)
	a.readInspection(&pending, func() *Inspection {
		next := pending
		next.ReadingRequest = false
		if host := next.Report.Scope.Host; host != "" && host != p.Antigravity {
			next.Antigravity = &projection.AntigravityRequest{Source: path, Issue: &p.Issue{Path: path, Reason: "当前核对范围是 " + string(host) + "，请切换到 Antigravity 后重查。"}}
		} else {
			request := a.projector().ObserveAntigravityRequest(path)
			next.Antigravity = &request
		}
		return &next
	}, nil)
}

func (a *App) CloseInspection() {
	m := a.model.Peek()
	m.Inspection = nil
	a.clearIndexActionPreview(&m)
	a.model.Set(m)
}

type loadUpdate struct {
	version uint64
	past    []p.LoadSnapshot
	now     time.Time
	err     error
}

func (a *App) refreshRecheckedLoad(blocked bool) {
	run := func() {
		u := a.readLoadHistory(a.loadContext, nil, nil, blocked)
		if !a.loadCurrent(u) {
			return
		}
		starts := a.readLoadStartups(u)
		publish := func() {
			if a.loadCurrent(u) {
				m := a.model.Peek()
				a.setLoadView(&m, u, starts)
				a.model.Set(m)
			}
		}
		if a.post == nil {
			publish()
		} else if a.loadCurrent(u) {
			a.post(publish)
		}
	}
	if a.post == nil {
		run()
	} else {
		go run()
	}
}

func (a *App) loadCurrent(u loadUpdate) bool {
	return u.version != 0 && u.version == a.loadVersion.Load() && a.loadContext.Err() == nil
}

func (a *App) readLoadStartups(u loadUpdate) []p.StartupRecord {
	if u.err != nil || len(u.past) == 0 {
		return nil
	}
	return loadreport.StartupsContext(a.loadContext, a.locations.Home, loadreport.FirstDay(u.now))
}

func (a *App) setLoadView(m *SkillReadModel, u loadUpdate, starts []p.StartupRecord) {
	a.loadStarts = starts
	m.Load = &LoadView{Err: u.err}
	if u.err == nil {
		m.Load.Report = loadreport.MakeLoadReport(starts, u.past, u.now)
	}
}

func (a *App) applyLoadUpdate(m *SkillReadModel, u loadUpdate) {
	if !a.loadCurrent(u) {
		return
	}
	if a.post == nil {
		a.setLoadView(m, u, a.readLoadStartups(u))
		return
	}
	starts := a.loadStarts
	a.setLoadView(m, u, starts)
	if u.err != nil || len(u.past) == 0 {
		return
	}
	go func() {
		if !a.loadCurrent(u) {
			return
		}
		next := a.readLoadStartups(u)
		if slices.Equal(starts, next) || !a.loadCurrent(u) {
			return
		}
		a.post(func() {
			if a.loadCurrent(u) {
				m := a.model.Peek()
				a.setLoadView(&m, u, next)
				a.model.Set(m)
			}
		})
	}()
}

func (a *App) readLoadHistory(ctx context.Context, scan *Scan, previous []p.Claim, blocked bool) loadUpdate {
	a.loadMu.Lock()
	defer a.loadMu.Unlock()
	history := loadreport.NewHistory(a.locations)
	now := a.now()
	past, err := history.Load()
	if err == nil && !blocked && (scan != nil && scan.Blocked == nil || scan == nil && !a.loadBlocked.Load()) {
		records, loadErr := registry.New(a.locations).Load()
		if loadErr == nil && records.SchemaVersion != 0 {
			if scan != nil && !slices.Equal(scan.Records.Claims, records.Claims) {
				previous = nil
			}
			changes := a.loadSnapshots(ctx, records, previous, past, now)
			if len(changes) > 0 && ctx.Err() == nil && (scan != nil || !a.loadBlocked.Load()) {
				if err = history.Append(changes); err == nil {
					past, err = history.Load()
				}
			}
		}
	}
	if ctx.Err() != nil {
		return loadUpdate{}
	}
	return loadUpdate{version: a.loadVersion.Add(1), past: past, now: now, err: err}
}

func (a *App) loadSnapshots(ctx context.Context, records p.Records, previous []p.Claim, past []p.LoadSnapshot, now time.Time) []p.LoadSnapshot {
	var hosts []p.Host
	for _, c := range records.Claims {
		hosts = append(hosts, c.Host)
	}
	for _, h := range past {
		hosts = append(hosts, h.Host)
	}
	slices.Sort(hosts)
	projector := a.projector()
	targets, _ := projector.ClaimTargets(records)
	var oldTargets []p.InstallTarget
	if len(previous) > 0 {
		old := records
		old.Claims = previous
		oldTargets, _ = projector.ClaimTargets(old)
	}
	var changes []p.LoadSnapshot
	for _, host := range slices.Compact(hosts) {
		snapshot, ok := a.loadSnapshot(ctx, projector, records, targets, oldTargets, host, now)
		if ok && (len(snapshot.Skills) > 0 || slices.ContainsFunc(past, func(h p.LoadSnapshot) bool { return h.Host == host })) {
			changes = append(changes, snapshot)
		}
	}
	return changes
}

func (a *App) loadSnapshot(ctx context.Context, projector *projection.Projection, records p.Records, targets, oldTargets []p.InstallTarget, host p.Host, now time.Time) (p.LoadSnapshot, bool) {
	snapshot := p.LoadSnapshot{At: now, Host: host}
	indexed := false
	effective := records
	effective.Claims = slices.Clone(records.Claims)
	var nonIndexed []p.ManagedSkill
	for slot, c := range records.Claims {
		if c.Host != host {
			continue
		}
		i := slices.IndexFunc(records.Managed, func(s p.ManagedSkill) bool { return s.ID == c.ID })
		if i < 0 {
			return snapshot, false
		}
		managed := records.Managed[i]
		level := verifiedLoadLevel(ctx, projector, c, targets, oldTargets)
		if level == p.Unselected {
			return snapshot, false
		}
		original := filepath.Join(string(managed.CheckoutRoot), filepath.FromSlash(c.ID.RelativeDir), "SKILL.md")
		name, description, err := discovery.Metadata(original)
		if err != nil {
			return snapshot, false
		}
		snapshot.Skills = append(snapshot.Skills, p.SkillUsage{Name: name, Level: level, Tokens: loadreport.StartupTokens(name, description)})
		indexed = indexed || level == p.Indexed
		effective.Claims[slot].Level = level
		if level != p.Indexed {
			nonIndexed = append(nonIndexed, managed)
		}
	}
	for _, managed := range nonIndexed {
		disabled := slices.ContainsFunc(effective.Claims, func(c p.Claim) bool {
			return c.ID == managed.ID && c.Host == host && c.Level == p.Disabled
		})
		for _, h := range projector.ExitResidue(effective, managed) {
			if h.Host == host && (h.Rule != "" || len(h.Rows) > 0 || len(h.Gaps) > 0 || disabled && h.Entry != "") {
				return snapshot, false
			}
		}
	}
	if indexed {
		health := projector.InspectIndex(host, indexMode(records, host))
		if !health.FirstTurn.Known {
			return snapshot, false
		}
		snapshot.IndexTokens = health.FirstTurn.Value
	}
	return snapshot, true
}

func verifiedLoadLevel(ctx context.Context, projector *projection.Projection, claim p.Claim, targets, oldTargets []p.InstallTarget) p.ExposureLevel {
	if claim.Level == p.Disabled {
		return p.Disabled
	}
	for _, candidates := range [][]p.InstallTarget{targets, oldTargets} {
		i := slices.IndexFunc(candidates, func(t p.InstallTarget) bool { return t.Claim.ID == claim.ID && t.Claim.Host == claim.Host })
		if i >= 0 && Installed(projector.InspectInstallationContext(ctx, candidates[i])) {
			return candidates[i].Claim.Level
		}
	}
	return p.Unselected
}
