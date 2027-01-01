package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/identity"
	"github.com/Dimon94/kitmesh/internal/legacyresidue"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/updaterun"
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
	EntryDiscrepancies map[p.SkillID][]readmodel.EntryDiscrepancy

	Magpie         MagpieProgress
	home           string
	entries        []p.Entry
	InstalledHosts []p.Host
	Residue        Residue
	Located        *readmodel.Location
	Mapping        *MappingReceipt
	Blocked        error
	Records        p.Records
	Roots          []p.RootReport
	Outcome        p.ScanOutcome
	Issues         []p.Issue
	Catalog        p.Catalog
	Projects       discovery.ProjectScan
	projectUses    *readmodel.ProjectUses
	evidence       p.LocalEvidence
}

type SkillReadModel struct {
	MagpiePane      *MagpiePane
	MagpieDismissed bool
	invalidUpdates  map[p.CanonicalPath]p.Observation
	Updates         UpdateView
	SelectedUpdates p.UpdateSelection
	Preview         *SourcePreview
	Scan
	CheckView
	Activity           *Activity
	ConfirmReset       bool
	ResetError         error
	Preserved          string
	Loading, Loaded    bool
	PendingExposure    []*ExposureReview
	Exposure           *ExposureResult
	ExposurePreview    *ExposureConfirm
	ExposureReport     *ExposureOutcomeReport
	ExposureRechecking bool
	Scope              Scope
	Query              string
	Library            readmodel.Library
	Reader             *Selection
	Inspection         *Inspection
	IndexActionPreview *IndexActionPreview
	IndexActionResult  *IndexActionResult
	Load               *LoadView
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
	Err         error
	ReadingFile bool
}

type App struct {
	magpie                             *takeover.Takeover
	rejectingDisclosure                bool
	updates                            *updaterun.Runner
	locations                          p.Locations
	registry                           *registry.Registry
	model                              ui.Signal[SkillReadModel]
	expanded                           []p.GroupID
	git                                *git.Git
	audit                              *audit.Audit
	inspectCheckout                    p.Inspect
	fetch                              p.Fetch
	history                            p.ReadHistory
	post                               func(func())
	now                                func() time.Time
	windowOpen, pendingOpen, exiting   bool
	inFlight, scanning                 *operation
	previewReads                       sync.WaitGroup
	readFile                           p.Reader[readmodel.Reading]
	writeExposure                      func(ExposureReview) ([]p.Readback, bool, error)
	exposureTail                       *exposureBatch
	exposureVersion, publishedExposure uint64
	codexReplaceMu                     sync.Mutex
	codexWriteSeq                      atomic.Uint64
	piReplaceMu                        sync.Mutex
	piWriteSeq                         atomic.Uint64
	loadMu                             sync.Mutex
	loadVersion                        atomic.Uint64
	loadBlocked                        atomic.Bool
	loadContext                        context.Context
	cancelLoad                         context.CancelFunc
	loadStarts                         []p.StartupRecord
	nextPreview                        PreviewID
	indexActionConfirmation            *indexActionConfirmation
	afterScan                          []func()
}

func Open(locations p.Locations) *App {
	if mygo.App.IsReady() {
		return OpenWithPost(locations, mygo.App.WhenReady)
	}
	return OpenWithPost(locations, nil)
}

// OpenWithPost 用桌面事件循环投递结果。无事件循环时同步完成。
func OpenWithPost(locations p.Locations, post func(func())) *App {
	g := git.New(locations)
	loadContext, cancelLoad := context.WithCancel(context.Background())
	a := &App{
		locations: locations, registry: registry.New(locations), loadContext: loadContext, cancelLoad: cancelLoad,
		git: g, audit: audit.New(locations), inspectCheckout: g.Inspect, fetch: g.Fetch, history: g.History, now: time.Now,
	}
	a.magpie = takeover.New(locations, filepath.Dir(registryFilePath(locations)), nil, a.registry, a.projector(), a.audit)
	a.updates = updaterun.New(locations, a.registry, g, a.projector(), a.recordUpdate)
	a.post = post
	a.readFile, a.writeExposure = readmodel.Reader, a.applyExposure
	a.Rescan()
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
	hosts := hostprofile.Installed(locations)
	return Scan{Magpie: a.magpieProgress(), home: locations.Home, entries: result.Entries, InstalledHosts: hosts, Residue: Residue{Report: legacyresidue.Inspect(locations.Home)}, Records: records, Roots: personal.Roots, Outcome: personal.Outcome, Issues: issues, Catalog: catalog, Projects: projects, evidence: evidence}
}

// Rescan 在桌面事件循环中异步读取，回主线程一次发布。无事件循环时同步完成。
func (a *App) Rescan() {
	m := a.model.Peek()
	if m.Updates.Busy() || m.Loading || len(m.PendingExposure) > 0 || m.Reader != nil || (m.ExposurePreview != nil && m.ExposurePreview.Saving) {
		return
	}
	if m.Preview != nil && m.Preview.Result == nil {
		m.Preview.discard()
		m.Preview = nil
	}
	if m.MagpiePane != nil && (m.MagpiePane.Review != nil || m.MagpiePane.Reading) {
		m.MagpiePane = nil
	}
	m.ExposurePreview = nil
	a.clearIndexActionPreview(&m)
	m.IndexActionResult = nil
	m.ConfirmReset, m.ResetError, m.Activity, m.Preserved = false, nil, nil, ""
	a.model.Set(m)
	a.refresh(a.registry.Load, func(next *Scan, view *CheckView) {
		if len(m.SelectedUpdates.Originals) > 0 && view.CheckBlocked == "" {
			view.copyHistory = m.copyHistory
			view.Copies = copyBatch{history: m.copyHistory}.compare(*next)
		}
	})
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
	if m.Updates.Busy() || m.Loading || len(m.PendingExposure) > 0 || m.Reader != nil || m.Blocked != nil {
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
	current := a.model.Peek()
	refreshUsage := !current.Loaded || current.Blocked != nil || (current.Load != nil && current.Load.Err != nil)
	read := func(ctx context.Context) (Scan, CheckView, loadUpdate) {
		next := a.scanForDisplay(ctx, load)
		view := a.inspect(ctx, next)
		if prepare != nil && ctx.Err() == nil {
			prepare(&next, &view)
		}
		var usage loadUpdate
		if refreshUsage && ctx.Err() == nil {
			usage = a.readLoadHistory(ctx, &next, nil, false)
		}
		return next, view, usage
	}
	publish := func(next Scan, view CheckView, usage loadUpdate) {
		if a.exiting {
			return
		}
		m := a.model.Peek()
		if a.inFlight != nil {
			a.inFlight.rescanned = true
			view.resumeCheck(next, m)
		}
		m.retainUpdates(next, view)
		m.Loading, m.Loaded, m.Scan = false, true, next
		if next.Blocked != nil {
			m.MagpiePane = nil
			m.Inspection = nil
		}
		m.CheckView = view
		a.applyLoadUpdate(&m, usage)
		a.publish(m)
		if v := m.Inspection; v != nil && v.Row.RowID != "" {
			a.inspectSkill(v.Row, v.Report.Scope, func() Scan { return next })
		}
		for _, publish := range a.afterScan {
			publish()
		}
		a.afterScan = nil
		a.checkOnOpen()
	}
	if a.post == nil {
		// 无事件循环时同步读取，调用返回前不会触发退出，没有可取消的本轮操作。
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
		next, view, usage := read(ctx)
		if ctx.Err() == nil {
			a.post(func() {
				a.scanning = nil
				publish(next, view, usage)
			})
		}
	}()
}

func (a *App) SelectScope(scope Scope) {
	m := a.model.Peek()
	if m.Reader != nil || m.Blocked != nil || m.Query != "" {
		return
	}
	m.Scope = scope
	a.publish(m)
}

func (a *App) publish(m SkillReadModel) {
	a.loadBlocked.Store(m.Blocked != nil)
	m.Library = readmodel.Browse(m.Catalog, m.Query, a.expanded)
	if m.Query == "" {
		m.Library = m.Library.Layer(m.ActiveScope() == Projects)
	}
	a.model.Set(m)
}

func (a *App) Search(query string) {
	m := a.model.Peek()
	query = strings.TrimSpace(query)
	if m.Reader != nil || m.Blocked != nil || m.Query == query {
		return
	}
	m.Query = query
	a.publish(m)
}

func (a *App) Toggle(group p.GroupID) {
	m := a.model.Peek()
	if m.Reader != nil || m.Query != "" || !slices.ContainsFunc(m.Library.Groups, func(g readmodel.Group) bool { return g.ID == group }) {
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
	if a.exiting || m.Blocked != nil || m.Reader != nil && m.Reader.RowID != row {
		return
	}
	if file == "" {
		file = "SKILL.md"
	}
	pending := &Selection{ReadingFile: true}
	pending.File, pending.RowID = file, row
	if m.Reader != nil {
		pending.Skill, pending.Files = m.Reader.Skill, m.Reader.Files
	} else {
		for _, skill := range m.Catalog.Skills {
			if skill.RowID == row {
				pending.Skill = skill
				break
			}
		}
		if pending.Dir == "" {
			for _, local := range m.Catalog.Unattributed {
				if local.RowID == row {
					pending.Row = local
					break
				}
			}
		}
	}
	m.Reader = pending
	a.model.Set(m)
	read := func() {
		r, err := a.readFile(m.Catalog, row, file)
		if err != nil {
			r.Files = pending.Files
		}
		publish := func() {
			current := a.model.Peek()
			if a.exiting || current.Reader != pending {
				return
			}
			current.Reader = &Selection{Reading: r, Err: err}
			a.model.Set(current)
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
	}
	if a.post == nil {
		read()
		return
	}
	a.previewReads.Go(read)
}

func (a *App) CloseReader() {
	m := a.model.Peek()
	m.Reader = nil
	a.model.Set(m)
}
