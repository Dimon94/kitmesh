package app

import (
	"errors"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var _ p.Open[App] = Open

type Scope int

const (
	Automatic Scope = iota
	Personal
	Projects
)

type Scan struct {
	Blocked  error
	Records  p.Records
	Roots    []p.RootReport
	Outcome  p.ScanOutcome
	Issues   []p.Issue
	Catalog  p.Catalog
	Projects discovery.ProjectScan
}

type SkillReadModel struct {
	Scan
	Loading bool
	Scope   Scope
	Query   string
	Library readmodel.Library
	Reader  *Selection
}

func (m SkillReadModel) ActiveScope() Scope {
	if m.Scope != Automatic {
		return m.Scope
	}
	if len(m.Catalog.Projects) > 0 && !slices.ContainsFunc(m.Catalog.Skills, func(s p.Skill) bool { return s.Workspace == "" }) &&
		!slices.ContainsFunc(m.Catalog.Unattributed, func(r p.Row) bool { return r.Workspace == "" }) {
		return Projects
	}
	return Personal
}

type Selection struct {
	readmodel.Reading
	Err error
}

type App struct {
	locations p.Locations
	registry  *registry.Registry
	model     ui.Signal[SkillReadModel]
	expanded  []p.GroupID
}

func Open(locations p.Locations) *App {
	a := &App{locations: locations, registry: registry.New(locations)}
	a.Rescan()
	return a
}

func (a *App) Model() SkillReadModel { return a.model.Get() }

func (a *App) scan(records p.Records, err error) Scan {
	if err != nil {
		return Scan{Blocked: err}
	}
	locations := a.locations
	projects := discovery.ScanProjects(locations.Home, records.ProjectRoots)
	personal := discovery.Scan(discovery.Roots(locations.Home), records.Originals)
	result := projects.WithPersonal(personal)
	evidence := identity.ReadEvidence(locations, result, records)
	catalog := identity.Resolve(result, records, evidence)
	issues := append(personal.Issues, evidence.Issues...)
	for path, mapping := range catalog.Mappings {
		if mapping.State == p.Invalid {
			issues = append(issues, p.Issue{Path: string(path), Reason: mapping.Reason})
		}
	}
	return Scan{Records: records, Roots: personal.Roots, Outcome: personal.Outcome, Issues: issues, Catalog: catalog, Projects: projects}
}

// Rescan 在桌面事件循环中异步读取，回主线程一次发布。无事件循环时同步完成。
func (a *App) Rescan() {
	m := a.model.Peek()
	if m.Loading || m.Reader != nil {
		return
	}
	a.refresh(func() Scan { return a.scan(a.registry.Load()) })
}

func (a *App) AddProject(path string) error {
	root, err := discovery.ProjectRoot(a.locations.Home, path)
	if err != nil {
		return err
	}
	return a.commitProject(registry.AddProject(root))
}

func (a *App) RemoveProject(path p.CanonicalPath) error {
	return a.commitProject(registry.RemoveProject(path))
}

func (a *App) commitProject(change registry.Change) error {
	m := a.model.Peek()
	if m.Loading || m.Reader != nil || m.Blocked != nil {
		return errors.New("当前无法修改项目。请返回技能列表后重试。")
	}
	records, err := a.registry.Commit(change)
	if err != nil {
		return err
	}
	a.refresh(func() Scan { return a.scan(records, nil) })
	return nil
}

// 后台只返回本轮扫描事实。回到主线程后在当前窗口模型上发布，保留其他意图的结果。
func (a *App) refresh(scan func() Scan) {
	publish := func(next Scan) {
		m := a.model.Peek()
		m.Loading, m.Scan = false, next
		a.publish(m)
	}
	if !mygo.App.IsReady() {
		publish(scan())
		return
	}
	m := a.model.Peek()
	m.Loading = true
	a.model.Set(m)
	go func() {
		next := scan()
		mygo.App.WhenReady(func() { publish(next) })
	}()
}

func (a *App) SelectScope(scope Scope) {
	m := a.model.Peek()
	if m.Reader != nil || m.Loading || m.Blocked != nil || m.Query != "" {
		return
	}
	m.Scope = scope
	a.publish(m)
}

func (a *App) publish(m SkillReadModel) {
	m.Library = readmodel.Browse(m.Catalog, m.Query, a.expanded)
	if m.Query == "" {
		m.Library = m.Library.Layer(m.ActiveScope() == Projects)
	}
	a.model.Set(m)
}

func (a *App) Search(query string) {
	m := a.model.Peek()
	query = strings.TrimSpace(query)
	if m.Reader != nil || m.Loading || m.Blocked != nil || m.Query == query {
		return
	}
	m.Query = query
	a.publish(m)
}

func (a *App) Toggle(group p.GroupID) {
	m := a.model.Peek()
	if m.Loading || m.Reader != nil || m.Query != "" || !slices.ContainsFunc(m.Library.Groups, func(g readmodel.Group) bool { return g.ID == group }) {
		return
	}
	if i := slices.Index(a.expanded, group); i >= 0 {
		a.expanded = slices.Delete(a.expanded, i, i+1)
	} else {
		a.expanded = append(a.expanded, group)
	}
	a.publish(m)
}

func (a *App) Read(row p.RowID, file string) {
	m := a.model.Peek()
	if m.Loading || m.Blocked != nil || m.Reader != nil && m.Reader.RowID != row {
		return
	}
	r, err := readmodel.Reader(m.Catalog, row, file)
	if err != nil && m.Reader != nil {
		r.Files = m.Reader.Files
	}
	m.Reader = &Selection{Reading: r, Err: err}
	a.model.Set(m)
}

func (a *App) CloseReader() {
	m := a.model.Peek()
	m.Reader = nil
	a.model.Set(m)
}
