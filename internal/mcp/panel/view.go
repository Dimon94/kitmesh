package panel

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	line          = s.Of(s.Align(s.Center), s.Gap(10))
	card          = s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(1), s.Radius(10), s.NoShrink(true))
	muted         = s.Of(s.TextColor(s.Palette.TextMuted), s.FontSize(11))
	heading       = s.Of(s.FontSize(18), s.FontWeight(s.Bold), s.BreakAll(true))
	chevronButton = s.Of(s.Width(22), s.Height(28), s.Padding(0), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Hover(s.Background(s.Palette.SurfaceHover)))
)

func tone(light, dark s.Color) func() s.Color {
	c := ui.Current()
	return func() s.Color {
		if c.Theme().Dark {
			return dark
		}
		return light
	}
}

func insetColor() func() s.Color {
	return tone(s.RGBA(0, 0, 0, 13.0/255), s.RGBA(255, 255, 255, 20.0/255))
}

func popColor() func() s.Color {
	return tone(s.Hex("#ffffff"), s.Hex("#2c2c30"))
}

func hostOnBorder() func() s.Color {
	return tone(s.RGBA(0, 0, 0, 46.0/255), s.RGBA(255, 255, 255, 56.0/255))
}

func avatarTextColor() func() s.Color {
	return tone(s.Palette.TextMuted, s.Hex("#a2a2a3"))
}

func controlTextColor() func() s.Color {
	return tone(s.Palette.Text, s.Hex("#dfdfe0"))
}

type result struct {
	mcp.Snapshot
	auth      map[string]authReading
	problem   *mcp.Failure
	endpoints map[mcp.AgentHost]string
	startErr  *mcp.Failure
}

type screen struct {
	api           mcp.Panel
	authLib       mcp.OAuthLibrary
	logins        map[string]context.CancelFunc
	authNotes     *ui.Signal[map[string]string]
	run           *run.Run
	discovery     mcp.Discovery
	sourceLib     mcp.SourceLibrary
	ctrl          *Controller
	uiCtx         *ui.Context
	current       *ui.Signal[*result]
	editing       *ui.Signal[*mcp.Entry]
	routeOpen     *ui.Signal[bool]
	runSeq        *ui.Signal[uint64]
	catalogs      map[string]toolCatalog
	toolRun       *run.Run
	reloading     *ui.Signal[bool]
	busyKeys      *ui.Signal[map[string]bool]
	generation    uint64
	authSequence  atomic.Uint64
	disposed      atomic.Bool
	refresh       *waitSlot
	after         uimotion.AfterFunc
	toast         *ui.Signal[bool]
	stopToast     *time.Timer
	toastDeadline time.Time
	rowErrors     map[string]*mcp.Failure

	runMu   sync.RWMutex
	runRows map[string]run.Row

	pollMu   sync.Mutex
	pollStop chan struct{}
}

// View 在独立夹具或单测中构建 MCP 面板，自带默认 Controller 与回退顶栏。
func View(loc personal.Locations) {
	renderView(loc, NewController(), true)
}

// ViewWith 挂入主窗口 MCP 分区，由主窗口通过 ctrl 驱动顶栏搜索、总数、刷新、添加与切离回收。
func ViewWith(loc personal.Locations, ctrl *Controller) {
	if ctrl == nil {
		ctrl = NewController()
		ui.OnCleanup(ctrl.Shutdown)
	}
	renderView(loc, ctrl, false)
}

func renderView(loc personal.Locations, ctrl *Controller, standalone bool) {
	ctrl.ensure()
	proj := projection.New(loc)
	ctrl.mu.Lock()
	if ctrl.closed {
		ctrl.mu.Unlock()
		return
	}
	if ctrl.router == nil {
		ctrl.initRouter(loc, proj)
	}
	ctrl.mu.Unlock()
	lib := library.NewWithRouter(loc, proj, ctrl.router)
	// 只有通过代次检查的快照才能更新本轮连接测试。
	_, runner := Open(lib)
	srcLib, _ := lib.(mcp.SourceLibrary)
	var disc mcp.Discovery
	if srcProj, ok := proj.(mcp.SourceProjection); ok {
		disc = library.NewDiscovery(loc, srcProj, lib)
	}

	v := &screen{
		api:       panel{library: lib},
		authLib:   lib.(mcp.OAuthLibrary),
		run:       runner,
		discovery: disc,
		sourceLib: srcLib,
		ctrl:      ctrl,
		uiCtx:     ui.Current(),
	}
	v.mount(standalone)
}

func (v *screen) mount(standalone bool) {
	ctrl := v.ctrl
	v.logins = map[string]context.CancelFunc{}
	v.authNotes = ui.NewSignalFunc(map[string]string{}, nil)
	v.current = ui.NewSignal[*result](nil)
	v.reloading = ui.NewSignal(true)
	v.refresh = v.waitSlot(ctrl.Reloading)
	v.busyKeys = ui.NewSignalFunc(map[string]bool{}, nil)
	v.rowErrors = map[string]*mcp.Failure{}
	v.editing = ui.NewSignal[*mcp.Entry](nil)
	v.routeOpen = ui.NewSignal(false)
	v.runSeq = ui.NewSignal[uint64](0)
	v.runRows = map[string]run.Row{}
	v.catalogs = map[string]toolCatalog{}
	stop := func() {
		v.disposed.Store(true)
		v.cancelLogins()
		if v.toolRun != nil {
			v.toolRun.Cancel()
		}
		v.stopPolling()
		if v.run != nil {
			v.run.Cancel()
		}
	}
	ui.OnCleanup(func() {
		stop()
		if ctrl.Reloading.Peek() {
			v.uiCtx.Post(func() { ctrl.Reloading.Set(false) })
		}
		ctrl.bind(nil, nil, nil, nil)
		if standalone && ctrl.router != nil {
			ctrl.Shutdown()
		}
	})
	v.read()
	ctrl.bind(v.reload, v.openCreate, v.leave, stop)
	if standalone {
		ui.Row().Style(line, s.NoShrink(true)).Children(func() {
			placeholder := func() string {
				return fmt.Sprintf("搜索 %d 个服务器", ctrl.Count.Get())
			}
			ui.SearchField(ctrl.Query).Placeholder(placeholder).Label(placeholder).Key("lookup").
				Style(s.Grow(1), s.MaxWidth(260), s.Height(30))
			ui.Box().Style(s.Grow(1))
			v.refresh.overlay(func() {
				ui.Button("").Label("重新核对").Key("mcp-reload").Style(s.Width(42), s.Height(30)).OnClick(ctrl.Reload).Children(func() {
					ui.Text("↻").Hidden(ctrl.Reloading.Get)
				})
			}, func() { uimotion.SpinnerIcon(16, "正在刷新") })
			ui.PrimaryButton("添加").Label("添加服务器").Key("mcp-create").Style(s.Height(30)).
				Disabled(func() bool { return v.reloading.Get() || !canCreate(v.current.Get()) }).OnClick(ctrl.OpenCreate)
		})
	}

	v.notices()
	v.authNotice("")
	ui.ScrollView().Style(s.Grow(1), s.Gap(8), s.Padding(2, 2, 24)).Children(func() {
		// 首次读完后只替换一次骨架。后续刷新保留滚动容器与行身份。
		loaded := false
		ui.Show(func() bool {
			if !loaded && v.current.Get() != nil && !ctrl.Reloading.Get() {
				loaded = true
			}
			return loaded
		}, func() {
			ui.Column().Style(s.Gap(8), s.NoShrink(true), transition(uimotion.Row)).Children(v.list)
		}, func() { ui.Show(ctrl.Reloading.Get, func() { uimotion.SkeletonRows(6) }) })
	})
	instantDismiss(v.editing)
	ui.DialogFor(v.editing, v.editor)
	instantDismiss(v.routeOpen)
	ui.Dialog(v.routeOpen, v.routeDialog)
}

func newResult(snapshot mcp.Snapshot, err error) *result {
	f, ok := err.(*mcp.Failure)
	if err != nil && !ok {
		f = &mcp.Failure{Reason: "无法完成操作。", Remedy: "请重新核对资源库。"}
	}
	return &result{Snapshot: snapshot, problem: f}
}

func canCreate(r *result) bool {
	return r != nil && r.Pending == nil && (r.problem == nil || len(r.Entries) > 0)
}

func countOf(r *result) int {
	if r == nil || (r.problem != nil && len(r.Entries) == 0 && r.Pending == nil) {
		return 0
	}
	return len(r.Entries)
}

func (v *screen) syncCount(r *result) {
	n := countOf(r)
	if v.ctrl.Count.Peek() != n {
		v.ctrl.Count.Set(n)
	}
}

func (v *screen) show(r *result) {
	previous := v.current.Peek()
	if previous != nil {
		for id, reading := range r.auth {
			if last := previous.auth[id]; last.newerThan(reading) {
				r.auth[id] = last
			}
		}
	}
	if previous != nil && r.Route.On && r.address() == "" && r.startErr == nil {
		r.startErr = previous.startErr
	}
	if r.problem == nil && v.run != nil {
		v.run.Sync(r.Entries)
	}
	v.syncCount(r)
	v.current.Set(r)
	v.syncRunRows()
}

func (v *screen) openCreate() {
	if v.reloading.Peek() || v.routeOpen.Peek() || v.editing.Peek() != nil || !canCreate(v.current.Peek()) {
		return
	}
	v.editing.Set(&mcp.Entry{})
}

func (v *screen) leave() {
	v.cancelLogins()
	if v.toolRun != nil {
		v.toolRun.Cancel()
	}
	if v.run != nil {
		done := v.run.Done()
		v.run.Cancel()
		v.syncRunRows()
		// 保持轮询/终态监听，确保取消后清理完成时自动同步终态（如「测试已取消」）。
		select {
		case <-done:
			v.stopPolling()
			v.syncRunRows()
		default:
			v.ensurePolling(done)
		}
		return
	}
	v.syncRunRows()
}

func (v *screen) syncRunRows() {
	if v.run == nil {
		return
	}
	rows := v.run.Rows()
	next := make(map[string]run.Row, len(rows))
	for _, row := range rows {
		next[row.Target.Server.ID] = row
	}
	v.runMu.Lock()
	v.runRows = next
	v.runMu.Unlock()
	v.runSeq.Set(v.runSeq.Peek() + 1)
}

func (v *screen) runRowFor(id string) run.Row {
	v.runMu.RLock()
	defer v.runMu.RUnlock()
	return v.runRows[id]
}

func (v *screen) publish(fn func()) {
	if v.disposed.Load() {
		return
	}
	v.uiCtx.Post(func() {
		if !v.disposed.Load() {
			fn()
		}
	})
}

func (v *screen) stopPolling() {
	v.pollMu.Lock()
	if v.pollStop != nil {
		close(v.pollStop)
		v.pollStop = nil
	}
	v.pollMu.Unlock()
}

func (v *screen) ensurePolling(done <-chan struct{}) {
	v.pollMu.Lock()
	if v.pollStop != nil {
		v.pollMu.Unlock()
		return
	}
	stop := make(chan struct{})
	v.pollStop = stop
	v.pollMu.Unlock()

	go func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				v.pollMu.Lock()
				if v.pollStop == stop {
					v.pollStop = nil
				}
				v.pollMu.Unlock()
				v.publish(v.syncRunRows)
				return
			case <-stop:
				return
			case <-ticker.C:
				v.publish(v.syncRunRows)
			}
		}
	}()
}

func (v *screen) startTest(entry mcp.Entry) error {
	if v.run == nil {
		return nil
	}
	sel := run.Selection{
		Targets: []run.Target{{Server: entry.Server, Version: entry.Version}},
	}
	if err := v.run.Start(sel); err != nil {
		return err
	}
	v.syncRunRows()
	v.stopPolling()
	v.ensurePolling(v.run.Done())
	return nil
}

func (v *screen) resolve(id string, kind mcp.ResolutionKind, op mcp.OperationID, host mcp.AgentHost) {
	v.submit(id, mcp.Action{Resolution: &mcp.Resolution{Kind: kind, Operation: op, Host: host}}, nil, nil)
}

func problem(f *mcp.Failure) {
	where := strings.TrimSpace(f.Path + " " + f.Field)
	if where != "" {
		ui.Text(where).Style(muted, s.BreakAll(true)).Selectable()
	}
	ui.Text(f.Reason+f.Remedy).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
}

func matchesQuery(e mcp.Entry, rawQuery string) bool {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" {
		return true
	}
	server := e.Server
	if strings.Contains(strings.ToLower(server.Name), q) {
		return true
	}
	switch link := server.Link.(type) {
	case definition.Stdio:
		if strings.Contains(strings.ToLower(link.Command), q) {
			return true
		}
		for _, arg := range link.Args {
			if strings.Contains(strings.ToLower(arg), q) {
				return true
			}
		}
	case definition.HTTP:
		return strings.Contains(strings.ToLower(link.URL), q)
	case definition.SSE:
		return strings.Contains(strings.ToLower(link.URL), q)
	}
	return false
}

func (v *screen) list() {
	ui.Watch(v.ctrl.Query.Get, func(string, string) { v.uiCtx.DisableAnimations() })
	if v.ctrl.router != nil {
		ui.Show(func() bool { return v.current.Get().RouteHosts != nil }, v.routeBar)
	}
	ui.DynamicOn(v.current.Get, v.summary)
	ui.Show(func() bool {
		r := v.current.Get()
		q := v.ctrl.Query.Get()
		return len(r.Entries) > 0 && !slices.ContainsFunc(r.Entries, func(e mcp.Entry) bool { return matchesQuery(e, q) })
	}, func() {
		ui.Text("没有匹配的服务器。").Style(card, s.Padding(36), s.TextAlign(s.Center), muted)
	})
	ui.ForStore(func() []mcp.Entry { return v.current.Get().Entries }, func(e mcp.Entry) string { return e.Server.ID }, func(item *ui.Store[mcp.Entry]) {
		ui.Column().Hidden(func() bool { return !matchesQuery(item.Get(), v.ctrl.Query.Get()) }).Style(s.NoShrink(true), transition(uimotion.Row)).Children(func() { v.row(item) })
	})
	ui.DynamicOn(v.current.Get, v.restore)
}

func (v *screen) summary(r *result) {
	reported := false
	for id, f := range v.rowErrors {
		if !slices.ContainsFunc(r.Entries, func(e mcp.Entry) bool { return e.Server.ID == id }) {
			problem(f)
		}
	}
	if r.Pending != nil {
		v.pending(r.Pending, r.Entries)
		for _, d := range r.Pending.Hosts {
			reported = reported || d.Problem == r.problem
		}
	}
	for _, e := range r.Entries {
		for _, fact := range e.Hosts {
			reported = reported || fact.Problem == r.problem
		}
	}
	if r.problem != nil && !reported {
		ui.Column().Style(card, s.Padding(12, 14), s.Gap(4)).Children(func() {
			problem(r.problem)
		})
	}
	if len(r.Entries) == 0 && r.problem == nil && r.Pending == nil {
		ui.Text("还没有服务器。点「添加」配置本地命令或远程地址。").Style(card, s.Padding(36), s.TextAlign(s.Center), muted)
	}
}
func (v *screen) restore(r *result) {
	if r.LastWrite != nil && r.Pending == nil {
		last := r.LastWrite
		asking := ui.NewSignal(false)
		ui.Row().Style(card, s.MinHeight(50), s.Padding(6, 9, 6, 9), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text("上次写入 · "+names(last)).Style(muted, s.FontSize(12), s.Grow(1), s.BreakAll(true))
			ui.ButtonBase().Label("恢复到上次写入前").Key("mcp-restore").Disabled(v.blocked(changeID(last))).
				Style(s.Height(26), s.Padding(0, 11), s.Radius(7), s.Background(insetColor()), s.TextColor(controlTextColor()), s.FontWeight(s.Regular), s.Hover(s.Background(s.Palette.SurfaceHover))).
				OnClick(func() { asking.Set(true) }).
				Children(func() { ui.Text("恢复到上次写入前") })
		})
		scope := hostNames(last.Targets)
		if len(last.Targets) == 0 {
			// 旧登记的单槽只对应 Claude Code。
			scope = "Claude Code"
		}
		confirm(asking, v.blocked(changeID(last)), "恢复", "将恢复 "+names(last)+" 上次写入前的关联登记和以下个人配置原件（"+scope+"）。其他服务器的登记不变。", func() {
			v.resolve(changeID(last), mcp.Restore, last.Operation, "")
		})
	}
}

func names(c *mcp.RegistrationChange) string {
	if c.Before == nil {
		return c.After.Server.Name
	}
	if c.After == nil || c.After.Server.Name == c.Before.Server.Name {
		return c.Before.Server.Name
	}
	return c.Before.Server.Name + " → " + c.After.Server.Name
}

func changeID(c *mcp.RegistrationChange) string {
	if c.Before != nil {
		return c.Before.Server.ID
	}
	return c.After.Server.ID
}

func pendingTitle(c *mcp.RegistrationChange) string {
	switch {
	case c.Operation.RestoreOf != "":
		return "恢复未完成"
	case c.After == nil:
		return "移除未完成"
	case c.Before == nil:
		return "添加未完成"
	case c.Before.Server.Enabled && !c.After.Server.Enabled:
		return "暂停未完成"
	case !c.Before.Server.Enabled && c.After.Server.Enabled:
		return "启用未完成"
	case c.Before.Server.Name != c.After.Server.Name:
		return "改名未完成"
	default:
		return "变更未完成"
	}
}

func (v *screen) pending(p *mcp.Pending, entries []mcp.Entry) {
	c := &p.Change
	id := changeID(c)
	var facts map[mcp.AgentHost]mcp.HostStatus
	for _, e := range entries {
		if e.Server.ID == id {
			facts = e.Hosts
		}
	}
	ui.Column().Style(card, s.Padding(12, 14), s.Gap(6)).Children(func() {
		ui.Text(pendingTitle(c)+" · "+names(c)).Style(s.FontWeight(s.Bold), s.BreakAll(true))
		ui.Text("请先处理以下宿主，再修改资源库。").Style(muted)
		cancel := false
		for _, h := range hosts {
			d, ok := p.Hosts[h.id]
			if !ok {
				continue
			}
			detail := h.name + " · " + names(c)
			switch {
			case d.Evidence == mcp.Written:
				detail += " · 只需完成登记"
			case d.Evidence == mcp.WriteUnknown:
				detail += " · 入口未核实，仍可能调用。结束后保留现场，不再认领争议入口。"
			case facts[h.id].State == mcp.Managed:
				detail = h.name + " · " + d.Target.Name + " 入口仍在，仍可能调用"
			default:
				detail += " · 尚未写入"
			}
			ui.Text(detail).Role(ui.RoleStatus).Style(s.BreakAll(true))
			if h.id == personal.Pi && d.Problem != nil && d.Problem.Code == mcp.NameConflict {
				ui.Text("Pi 将连字符和下划线视作相同。请同时核对等价名称。").Style(muted)
			}
			if d.Problem != nil {
				problem(d.Problem)
			}
			ui.Row().Style(line).Children(func() {
				for _, kind := range d.Actions {
					if kind == mcp.Cancel {
						cancel = true
						continue
					}
					label := map[mcp.ResolutionKind]string{
						mcp.Retry: "重试", mcp.CompleteRegistration: "完成登记", mcp.KeepHost: "保留现场并结束",
					}[kind]
					ui.Button(label + " · " + h.name).Key("mcp-" + string(kind) + "-" + id + "-" + string(h.id)).Disabled(v.blocked(id)).OnClick(func() {
						v.resolve(id, kind, d.Target.Operation, h.id)
					})
				}
			})
		}
		if cancel {
			ui.Button("取消操作").Key("mcp-cancel").Disabled(v.blocked(id)).OnClick(func() { v.resolve(id, mcp.Cancel, c.Operation, "") })
		}
	})
}

func transportSubtitle(link any) string {
	switch link.(type) {
	case definition.HTTP:
		return "远程地址 · HTTP"
	case definition.SSE:
		return "远程地址 · SSE"
	default:
		return "本机命令"
	}
}

func serverInitial(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError || r == 0 {
		return "M"
	}
	return string(unicode.ToUpper(r))
}

func runStatusLabel(rr run.Row) (text string, isErr bool) {
	switch rr.Phase {
	case run.Queued, run.Running:
		return "测试中…", false
	case run.Stopping:
		return "停止中…", false
	case run.Cleaning:
		return "清理中…", false
	case run.Blocked:
		return "清理受阻", true
	case run.Auth:
		return "需要认证", true
	case run.Failed:
		if rr.Problem != nil {
			switch rr.Problem.Category {
			case transport.Timeout:
				return "连接超时", true
			case transport.MissingVariable:
				return "缺少环境变量", true
			case transport.Authentication:
				return "需要认证", true
			case transport.ProtocolError:
				return "协议错误", true
			}
		}
		return "连接失败", true
	default:
		return "", false
	}
}

func hasHostIssue(e mcp.Entry) bool {
	for _, fact := range e.Hosts {
		if fact.Problem != nil || fact.Unverified {
			return true
		}
	}
	return false
}

func (v *screen) row(item *ui.Store[mcp.Entry]) {
	ui.Column().Role(ui.RoleListItem).Style(card).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(12), s.MinHeight(50), s.Padding(6, 9, 6, 9)).Children(func() {
			ui.Dynamic(func() {
				e := item.Get()
				pending := v.current.Get().Pending
				_ = v.runSeq.Get()
				rr := v.runRowFor(e.Server.ID)
				server := e.Server
				affected := pending != nil && changeID(&pending.Change) == server.ID

				statusText, statusErr := "", false
				if txt, isErr := runStatusLabel(rr); txt != "" {
					statusText, statusErr = txt, isErr
				} else if affected {
					statusText, statusErr = pendingTitle(&pending.Change), true
				} else if hasHostIssue(e) && pending == nil {
					statusText, statusErr = "需要处理", true
				} else if !server.Enabled {
					statusText, statusErr = "已暂停", false
				}

				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Basis(0)).Children(func() {
					ui.Box().Style(s.Width(28), s.Height(28), s.Radius(7), s.Background(insetColor()), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
						ui.Text(serverInitial(server.Name)).Style(s.TextColor(avatarTextColor()), s.FontWeight(s.Medium))
					})
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2), s.Align(s.Start)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(server.Name).Style(
								s.FontSize(13),
								s.When(utf8.RuneCountInString(server.Name) == len(server.Name), s.LetterSpacing(0.44)),
								s.Translate(0, -0.5),
								s.FontWeight(s.Medium),
								s.Height(16),
								s.MaxLines(1),
							)
							if server.OAuth.Enabled {
								authBadge(v.current.Get().auth[server.ID].status)
							}
							v.toolBadges(server)
							if server.Direct {
								directBadge()
							}
						})
						ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Height(15), s.Translate(0, -1)).Children(func() {
							ui.Text(transportSubtitle(server.Link)).Style(muted, s.MaxLines(1))
							if hint := v.current.Get().routeSubtitle(e); hint != "" {
								if hint == "经共享路由" && server.OAuth.Enabled && v.current.Get().auth[server.ID].status == oauth.SignedIn {
									hint += " · 共用授权"
								}
								ui.Text("· "+hint).Style(muted, s.MaxLines(1))
							}
							if statusText != "" {
								ui.Text("·").Style(muted)
								st := s.Of(muted, s.MaxLines(1))
								if statusErr {
									st = s.Of(s.TextColor(s.Palette.Danger), s.FontSize(11), s.MaxLines(1))
								}
								ui.Text(statusText).Role(ui.RoleStatus).Style(st)
							}
						})
					})
				})
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
				ui.Show(func() bool { return item.Get().Server.OAuth.Enabled }, func() {
					v.authButton(func() mcp.LocalServer { return item.Get().Server }, nil, func() { e := item.Peek(); v.editing.Set(&e) })
				})
				for _, h := range hosts {
					v.hostButton(item, h)
				}
			})
			ui.ButtonBase().Label(func() string { return "编辑 " + item.Get().Server.Name }).Key("mcp-edit-" + item.Peek().Server.ID).Disabled(func() bool {
				id := item.Get().Server.ID
				return v.current.Get().Pending != nil || hasHostIssue(item.Get()) || (v.busyKeys.Get()[id] && v.logins[id] != nil)
			}).Style(chevronButton).OnClick(func() {
				copyEntry := item.Peek()
				v.editing.Set(&copyEntry)
			}).Children(func() {
				ui.Icon(chevronRightIcon).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
			})
		})
		v.authNotice(item.Peek().Server.ID)
		ui.Dynamic(func() {
			e := item.Get()
			server := e.Server
			pending := v.current.Get().Pending
			affected := pending != nil && changeID(&pending.Change) == server.ID
			var hostIssues []struct {
				host hostChoice
				fact mcp.HostStatus
			}
			for _, h := range hosts {
				fact := e.Hosts[h.id]
				if affected {
					if _, waiting := pending.Hosts[h.id]; waiting {
						continue
					}
				}
				if fact.Problem != nil {
					hostIssues = append(hostIssues, struct {
						host hostChoice
						fact mcp.HostStatus
					}{h, fact})
				}
			}

			if f := v.rowErrors[server.ID]; f != nil {
				problem(f)
			}
			if len(hostIssues) > 0 {
				ui.Column().Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.Padding(8, 9, 8, 9), s.Gap(4)).Children(func() {
					for _, item := range hostIssues {
						_, assigned := server.Assignments[item.host.id]
						ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
							ui.Text(item.host.name+" · "+server.Name).Style(s.FontWeight(s.Semibold), s.FontSize(12))
							ui.Text(configuration(item.fact, assigned, server.Enabled)).Role(ui.RoleStatus).Style(muted)
						})
						problem(item.fact.Problem)
					}
				})
			}
		})
	})
}

// 按钮跟随稳定的服务器行，读回只更新绑定，保留键盘焦点。
func (v *screen) hostButton(item *ui.Store[mcp.Entry], h hostChoice) {
	id := item.Peek().Server.ID
	wait := v.waitSlot(ui.NewSignal(false))
	assigned := func() bool { _, ok := item.Get().Server.Assignments[h.id]; return ok }
	background, border := popColor(), hostOnBorder()
	wait.overlay(func() {
		ui.ButtonBase().Checked(assigned).Label(func() string {
			e := item.Get()
			label := "分配给 "
			if e.Hosts[h.id].Unverified {
				label = "重新分配给 "
			}
			return label + h.name + " · " + e.Server.Name
		}).Key("mcp-assign-"+id+"-"+string(h.id)).
			AccessDisabled(v.blocked(id)).
			Disabled(func() bool {
				fact := item.Get().Hosts[h.id]
				return v.reloading.Get() || v.current.Get().Pending != nil || fact.Problem != nil && !fact.Unverified
			}).Style(
			s.Width(30), s.Height(30), s.Padding(0), s.Radius(8),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.When(assigned(), s.Background(background()), s.BorderWidth(1), s.BorderColor(border()))
			}),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
		).OnClick(func() {
			e := item.Peek()
			kind := mcp.Assign
			if _, ok := e.Server.Assignments[h.id]; ok && !e.Hosts[h.id].Unverified {
				kind = mcp.Revoke
			}
			v.submit(id, mcp.Action{Change: &mcp.Change{Kind: kind, ServerID: id, Before: &e, Host: h.id}}, wait, nil)
		}).Children(func() {
			c := ui.Current()
			scale := c.Scale()
			ui.Image(func() ui.ImageSource {
				name := h.key
				if scale.Get() > 1 {
					name += "@2x"
				}
				return hostLogo(name, !assigned(), c.Theme().Dark && h.key == "pi")
			}).Style(s.Width(18), s.Height(18), s.When(func() bool { return !assigned() }, s.Opacity(0.3))).Hidden(wait.visible.Get)
		})
	}, func() { uimotion.SpinnerIcon(18, "正在更新 "+h.name+" · "+item.Peek().Server.Name) })
}
