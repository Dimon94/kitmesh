package app

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

// Inspection 是主窗口的只读核对。它不调和，只列期望、读回与会话证据。
type Inspection struct {
	Report readmodel.SurfaceReport
	// Antigravity 只在用户选定请求库时读取，关闭核对即释放。
	Antigravity *projection.AntigravityRequest
	facts       readmodel.SurfaceFacts
	samples     []p.SessionObservation
}

// LoadView 是启动时刷新的用法报表。Err 非空时 Report 为零值，不沿用旧合计。
type LoadView struct {
	Report loadreport.Report
	Err    error
}

// InspectSurface 读取当前登记、宿主入口、索引与读者，按范围生成核对。切换范围清空旧会话证据。
func (a *App) InspectSurface(scope p.SurfaceScope) {
	m := a.model.Peek()
	proj := a.projector()
	profiles, blocked := hostprofile.InstallOptions(a.locations)
	facts := readmodel.SurfaceFacts{
		Records: m.Records, Profiles: profiles, Blocked: blocked, At: a.now(),
		Support: map[p.Host]p.Support{}, Reach: map[p.CanonicalPath][]p.Reach{},
		Command: hostprofile.NativeCommand, Issues: slices.Clone(m.Issues),
	}
	for _, profile := range profiles {
		facts.Support[profile.Host] = hostprofile.Support(profile, scope)
		facts.Indexes = append(facts.Indexes, proj.InspectIndex(profile.Host, indexMode(m.Records, profile.Host)))
		for _, entry := range m.Catalog.Installations {
			if entry.Workspace == scope.Workspace {
				facts.Reach[entry.Dir] = append(facts.Reach[entry.Dir], hostprofile.Readers(profile, entry)...)
			}
		}
	}
	if scope.Workspace == "" {
		targets, issues := proj.ClaimTargets(m.Records)
		facts.Issues = append(facts.Issues, issues...)
		for _, t := range targets {
			facts.Readbacks = append(facts.Readbacks, proj.InspectInstallation(t))
		}
	}
	next := &Inspection{facts: facts}
	if m.Inspection != nil && m.Inspection.Report.Scope == scope {
		next.samples, next.Antigravity = m.Inspection.samples, m.Inspection.Antigravity
	}
	next.Report = readmodel.Surface(m.Catalog, scope, facts, next.samples)
	m.Inspection = next
	a.model.Set(m)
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
	if m.Inspection == nil {
		return
	}
	next := *m.Inspection
	next.samples = append(slices.Clone(next.samples), observation)
	next.Report = readmodel.Surface(m.Catalog, next.Report.Scope, next.facts, next.samples)
	m.Inspection = &next
	a.model.Set(m)
}

// ObserveAntigravity 只读用户选定的请求库中最近的完整请求，不保存正文。
func (a *App) ObserveAntigravity(path string) {
	m := a.model.Peek()
	if m.Inspection == nil {
		return
	}
	next := *m.Inspection
	request := a.projector().ObserveAntigravityRequest(path)
	next.Antigravity = &request
	m.Inspection = &next
	a.model.Set(m)
}

func (a *App) CloseInspection() {
	m := a.model.Peek()
	m.Inspection = nil
	a.model.Set(m)
}

// RefreshLoadReport 在启动扫描后写入本次用法快照并重算报表。登记受限或历史损坏时不写入。
// 某宿主没有主张且历史中也没有它时不写空记录；有历史而主张已清空时写空用法，表示最后一次解除。
func (a *App) RefreshLoadReport() {
	m := a.model.Peek()
	history := loadreport.NewHistory(a.locations)
	now := a.now()
	past, err := history.Load()
	if err == nil && m.Blocked == nil {
		if changes := a.loadSnapshots(m, past, now); len(changes) > 0 {
			if err = history.Append(changes); err == nil {
				past, err = history.Load()
			}
		}
	}
	view := &LoadView{Err: err}
	if err == nil {
		view.Report = loadreport.MakeLoadReport(loadreport.Startups(a.locations.Home, loadreport.FirstDay(now)), past, now)
	}
	m = a.model.Peek()
	m.Load = view
	a.model.Set(m)
}

// loadSnapshots 按登记主张为每个宿主生成一条用法。原件读不到或索引估算未知时跳过该宿主，不写猜测值。
func (a *App) loadSnapshots(m SkillReadModel, past []p.LoadSnapshot, now time.Time) []p.LoadSnapshot {
	var hosts []p.Host
	for _, c := range m.Records.Claims {
		hosts = append(hosts, c.Host)
	}
	for _, h := range past {
		hosts = append(hosts, h.Host)
	}
	slices.Sort(hosts)
	var changes []p.LoadSnapshot
	for _, host := range slices.Compact(hosts) {
		snapshot, ok := a.loadSnapshot(m, host, now)
		if ok && (len(snapshot.Skills) > 0 || slices.ContainsFunc(past, func(h p.LoadSnapshot) bool { return h.Host == host })) {
			changes = append(changes, snapshot)
		}
	}
	return changes
}

func (a *App) loadSnapshot(m SkillReadModel, host p.Host, now time.Time) (p.LoadSnapshot, bool) {
	snapshot := p.LoadSnapshot{At: now, Host: host}
	indexed := false
	for _, c := range m.Records.Claims {
		if c.Host != host {
			continue
		}
		i := slices.IndexFunc(m.Records.Managed, func(s p.ManagedSkill) bool { return s.ID == c.ID })
		if i < 0 {
			return snapshot, false
		}
		original := filepath.Join(string(m.Records.Managed[i].CheckoutRoot), filepath.FromSlash(c.ID.RelativeDir), "SKILL.md")
		name, description, err := discovery.Metadata(original)
		if err != nil {
			return snapshot, false
		}
		snapshot.Skills = append(snapshot.Skills, p.SkillUsage{Name: name, Level: c.Level, Tokens: loadreport.StartupTokens(name, description)})
		indexed = indexed || c.Level == p.Indexed
	}
	if indexed {
		health := a.projector().InspectIndex(host, indexMode(m.Records, host))
		if !health.FirstTurn.Known {
			return snapshot, false
		}
		snapshot.IndexTokens = health.FirstTurn.Value
	}
	return snapshot, true
}
