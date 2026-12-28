package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	"github.com/Dimon94/kitmesh/internal/legacyresidue"
	"github.com/Dimon94/kitmesh/internal/loadreport"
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
	Residue   Residue
	Located   *readmodel.Location
	Mapping   *MappingReceipt
	Blocked   error
	Records   p.Records
	Roots     []p.RootReport
	Outcome   p.ScanOutcome
	Issues    []p.Issue
	Catalog   p.Catalog
	Projects  discovery.ProjectScan
	Inventory readmodel.Inventory
	entries   []p.Entry
	evidence  p.LocalEvidence
}

type SkillReadModel struct {
	Preview *SourcePreview
	Scan
	CheckView
	Activity        *Activity
	ConfirmReset    bool
	ResetError      error
	Preserved       string
	Loading         bool
	Scope           Scope
	Query           string
	Library         readmodel.Library
	Reader          *Selection
	Filter          readmodel.SurfaceFilter
	SurfaceView     *SurfaceSelection
	LoadReport      *loadreport.LoadReport
	LoadReportError error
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
	locations                        p.Locations
	registry                         *registry.Registry
	loadHistory                      *loadreport.LoadHistory
	model                            ui.Signal[SkillReadModel]
	expanded                         []p.GroupID
	git                              *git.Git
	audit                            *audit.Audit
	fetch                            p.Fetch
	history                          p.ReadHistory
	post                             func(func())
	now                              func() time.Time
	windowOpen, pendingOpen, exiting bool
	inFlight, scanning               *operation
	previewReads                     sync.WaitGroup
	nextPreview                      PreviewID
	afterScan                        []func()
}

func Open(locations p.Locations) *App {
	g := git.New(locations)
	a := &App{
		locations: locations, registry: registry.New(locations),
		loadHistory: loadreport.New(filepath.Join(locations.ConfigDir, "com.dimon.kitmesh")),
		git:         g, audit: audit.New(locations), fetch: g.Fetch, history: g.History, now: time.Now,
	}
	if mygo.App.IsReady() {
		a.post = mygo.App.WhenReady
	}
	a.RefreshLoadReport()
	return a
}

func (a *App) Model() SkillReadModel { return a.model.Get() }

func (a *App) scan(ctx context.Context, load func() (p.Records, error)) Scan {
	records, err := load()
	if err != nil {
		return Scan{Blocked: err}
	}
	locations := a.locations
	projects := discovery.ScanProjectsContext(ctx, locations.Home, records.ProjectRoots)
	personal := discovery.ScanContext(ctx, discovery.Roots(locations.Home), records.Originals)
	result := projects.WithPersonal(personal)
	evidence := identity.ReadEvidenceContext(ctx, locations, result, records)
	catalog := identity.Resolve(result, records, evidence)
	issues := append(personal.Issues, evidence.Issues...)
	for path, mapping := range catalog.Mappings {
		if mapping.State == p.Invalid {
			issues = append(issues, p.Issue{Path: string(path), Reason: mapping.Reason})
		}
	}
	return Scan{Residue: Residue{Report: legacyresidue.Inspect(locations.Home)}, Records: records, Roots: personal.Roots, Outcome: personal.Outcome, Issues: issues, Catalog: catalog, Projects: projects, evidence: evidence, entries: result.Entries}
}

// Rescan 在桌面事件循环中异步读取，回主线程一次发布。无事件循环时同步完成。
func (a *App) Rescan() {
	a.rescan(false)
}

func (a *App) RefreshLoadReport() {
	a.rescan(true)
}

func (a *App) rescan(observeUsage bool) {
	m := a.model.Peek()
	if m.Loading || m.Reader != nil {
		return
	}
	if m.Preview != nil && m.Preview.Result == nil {
		m.Preview.discard()
		m.Preview = nil
	}
	m.ConfirmReset, m.ResetError, m.Activity, m.Preserved = false, nil, nil, ""
	a.model.Set(m)
	a.refreshFacts(a.registry.Load, nil, observeUsage)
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
	a.refresh(func() (p.Records, error) { return records, nil }, nil)
	return nil
}

// 后台只返回本轮扫描事实。回到主线程后在当前窗口模型上发布，保留其他意图的结果。
func (a *App) refresh(load func() (p.Records, error), prepare func(*Scan, *CheckView)) {
	a.refreshFacts(load, prepare, false)
}

func (a *App) refreshFacts(load func() (p.Records, error), prepare func(*Scan, *CheckView), observeUsage bool) {
	read := func(ctx context.Context) (Scan, CheckView, *loadreport.LoadReport, error) {
		next := a.scan(ctx, load)
		next.Inventory = a.inventory(ctx, next)
		view := a.inspect(ctx, next)
		if prepare != nil && ctx.Err() == nil {
			prepare(&next, &view)
		}
		if ctx.Err() != nil {
			return next, view, nil, ctx.Err()
		}
		report, err := a.loadUsage(next, observeUsage)
		return next, view, report, err
	}
	publish := func(next Scan, view CheckView, report *loadreport.LoadReport, reportErr error) {
		if a.exiting {
			return
		}
		m := a.model.Peek()
		if a.inFlight != nil {
			a.inFlight.rescanned = true
			view.resumeCheck(next, m)
		}
		m.Loading, m.Scan = false, next
		m.CheckView = view
		m.LoadReport, m.LoadReportError = report, reportErr
		if m.SurfaceView != nil {
			m.SurfaceView = &SurfaceSelection{RowID: m.SurfaceView.RowID}
		}
		a.publish(m)
		for _, publish := range a.afterScan {
			publish()
		}
		a.afterScan = nil
		a.checkOnOpen()
	}
	if a.post == nil {
		publish(read(context.Background()))
		return
	}
	m := a.model.Peek()
	m.Loading = true
	a.model.Set(m)
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{cancel: cancel, done: make(chan struct{})}
	a.scanning = op
	go func() {
		defer close(op.done)
		defer cancel()
		next, view, report, err := read(ctx)
		if ctx.Err() == nil {
			a.post(func() {
				a.scanning = nil
				publish(next, view, report, err)
			})
		}
	}()
}

func (a *App) SelectScope(scope Scope) {
	m := a.model.Peek()
	if m.Reader != nil || m.Loading || m.Blocked != nil || m.Query != "" {
		return
	}
	m.Scope = scope
	m.Filter.Workspace, m.SurfaceView = "", nil
	a.publish(m)
}

func (a *App) publish(m SkillReadModel) {
	m.Library = readmodel.BrowseSurface(m.Catalog, m.Query, a.expanded, m.Inventory, m.Filter)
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
