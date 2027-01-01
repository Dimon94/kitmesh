package main

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/mcp/panel"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	card       = s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(1), s.Radius(9), s.NoShrink(true))
	line       = s.Of(s.Align(s.Center), s.Gap(12))
	disclosure = s.Of(line, s.Justify(s.Start), s.Padding(10, 14), s.Radius(8), s.Hover(s.Background(s.Palette.SurfaceHover)))
	muted      = s.Of(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
)

func emptyMessage(message string) {
	ui.Text(message).Style(s.Padding(44, 12), s.TextAlign(s.Center), s.TextColor(s.Palette.TextMuted))
}

func arrow(expanded bool) string {
	if expanded {
		return "⌄"
	}
	return "›"
}

func directories(m app.SkillReadModel) {
	open := ui.NewSignal(len(m.Issues) > len(restrictedRoots(m)))
	missing, available := 0, 0
	for _, root := range m.Roots {
		if root.Missing {
			missing++
			continue
		}
		if !slices.ContainsFunc(m.Issues, func(issue p.Issue) bool { return issue.Path == root.Path }) {
			available++
		}
	}
	summary := fmt.Sprintf("%d 个目录可用", available)
	if missing > 0 {
		summary += fmt.Sprintf(" · %d 个尚未创建", missing)
	}
	if len(m.Issues) > 0 {
		summary += fmt.Sprintf(" · %d 个问题", len(m.Issues))
	}
	switch m.Outcome {
	case p.Partial:
		ui.Text("扫描不完整。请检查目录情况，修复后重新扫描。").Style(muted)
	case p.Failed:
		ui.Text("扫描失败。请检查目录和读取权限后重新扫描。").Style(muted)
	}
	ui.Column().Style(card).Children(func() {
		ui.ButtonBase().Style(disclosure).Key("roots").Label("目录情况　" + summary).Expanded(open).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			ui.Text(func() string { return arrow(open.Get()) }).Style(s.FontSize(17))
			ui.Text("目录情况")
			ui.Text(summary).Style(muted)
		})
		inlineExpansion(open, func() {
			ui.Column().Style(s.Padding(0, 16, 14), s.Gap(8), s.FontSize(13), s.BreakAll(true)).Children(func() {
				for _, issue := range m.Issues {
					ui.Text(issue.Path + "　" + issue.Detail()).Selectable()
				}
			})
		})
	})

}

func hostNames(hosts []p.Host) string {
	if len(hosts) == 0 {
		return "未安装"
	}
	labels := map[p.Host]string{p.Claude: "Claude Code", p.Codex: "Codex", p.Pi: "Pi", p.Antigravity: "Antigravity"}
	var names []string
	for _, host := range hosts {
		names = append(names, labels[host])
	}
	return strings.Join(names, " · ")
}

func menuReady(a *app.App, state *windowState, settings *ui.Signal[bool]) bool {
	m := a.Model()
	if settings == nil {
		settings = state.settings
	}
	return state.tab.Peek() == 0 && !m.Loading && m.Reader == nil && m.MagpiePane == nil && m.Preview == nil && m.Activity == nil && !m.ConfirmReset && !settings.Peek() && !state.mapping.Peek() && !state.loadReport.Peek()
}

func rescanShortcut(a *app.App, state *windowState, settings *ui.Signal[bool]) {
	if settings == nil {
		settings = state.settings
	}
	type modalState struct {
		modals          int
		inspection      bool
		exposurePreview bool
		reader          bool
		confirmReset    bool
		loadReport      bool
		mapping         bool
		settings        bool
		magpie          bool
		activity        bool
		preview         bool
		tab             int
	}
	type layerKey struct {
		modalState
		lift int
	}
	baseKey := func() modalState {
		m := a.Model()
		return modalState{
			modals:          state.modals.Get(),
			inspection:      m.Inspection != nil,
			exposurePreview: m.ExposurePreview != nil,
			reader:          m.Reader != nil,
			confirmReset:    m.ConfirmReset,
			loadReport:      state.loadReport.Get(),
			mapping:         state.mapping.Get(),
			settings:        settings.Get(),
			magpie:          m.MagpiePane != nil,
			activity:        m.Activity != nil,
			preview:         m.Preview != nil,
			tab:             state.tab.Get(),
		}
	}
	lift := ui.NewSignal(0)
	needLift := false
	ui.Watch(baseKey, func(_, _ modalState) {
		needLift = true
	})
	ui.AfterFrame(func() {
		if !needLift {
			return
		}
		needLift = false
		lift.Set(lift.Peek() + 1)
	})
	ui.DynamicOn(func() layerKey { return layerKey{modalState: baseKey(), lift: lift.Get()} }, func(layerKey) {
		ui.Overlay(func() {
			ui.Box().PassThrough(true).Style(s.Width(0), s.Height(0)).OverlayShortcut(ui.Cmd, ui.KeyR, func() {
				if menuReady(a, state, settings) {
					a.Rescan()
				}
			})
		})
	})
}

func mainWindow(a *app.App, loc p.Locations, state *windowState) {
	setTheme()
	settings, mapping := state.settings, state.mapping
	state.trackModal(mapping)
	menuItem := func(title, key string, run func()) *mygo.MenuItem {
		return &mygo.MenuItem{Label: title, Accelerator: key, Click: func(*mygo.MenuItem, *mygo.Window) {
			if menuReady(a, state, settings) {
				run()
			}
		}}
	}
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Label: "KitMesh", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout}, menuItem("设置…", "CmdOrCtrl+,", func() {
				if a.Model().Blocked == nil {
					settings.Set(true)
				}
			}),
			menuItem("重新扫描", "CmdOrCtrl+R", a.Rescan),
			menuItem("来源映射…", "", func() {
				if a.Model().Blocked == nil {
					mapping.Set(true)
				}
			}), mygo.Separator(), {Role: mygo.RoleHide}, {Role: mygo.RoleQuit}}},
		{Role: mygo.RoleEditMenu}, {Role: mygo.RoleViewMenu},
		{Label: "技能", Submenu: []*mygo.MenuItem{
			menuItem("技能索引…", "", func() {
				if m := a.Model(); m.Blocked == nil && m.Inspection == nil {
					a.InspectSurface(p.SurfaceScope{})
				}
			}),
			menuItem("批量调整…", "", func() {
				if m := a.Model(); m.Blocked == nil && m.Inspection == nil && state.batch != nil {
					visible, _ := visibleManagedPersonal(m, state)
					state.batch.enter(visible)
				}
			}),
		}},
		{Role: mygo.RoleWindowMenu},
		{Label: "帮助", Submenu: []*mygo.MenuItem{
			{Label: "少加载了多少", Click: func(*mygo.MenuItem, *mygo.Window) { openLoadReport(a, state) }},
			menuItem("操作记录…", "", a.OpenHistory),
		}},
	}))
	mappingPanel(a, mapping, "来源映射", 560, func(finish func(error)) { mappingRecords(a, ui.Untrack(a.Model), finish) })
	windowContent(a, loc, state, settings)
}

func windowContent(a *app.App, loc p.Locations, state *windowState, settings *ui.Signal[bool]) {
	state.home = loc.Home
	ui.Watch(state.query.Get, func(value, _ string) {
		a.Search(value)
		if strings.TrimSpace(value) == "" && state.scope.Peek().Kind != a.Model().Scope {
			a.SelectScope(state.scope.Peek().Kind)
		}
	})

	edit := exposureDialog(a)
	edit.window = state
	edit.batch = state.batch
	state.trackModal(edit.dialogOpen)
	initialResult := ui.Untrack(a.Model).Exposure
	ctx := ui.Current()
	first := waiting(func() bool { m := a.Model(); return m.Loading && !m.Loaded })
	ui.Watch(func() *app.ExposureResult { return a.Model().Exposure }, func(r, prev *app.ExposureResult) {
		if r == nil || r == initialResult {
			return
		}
		m := a.Model()
		if state.tab.Peek() != 0 || settings.Peek() || m.Preview != nil || m.Activity != nil || m.Reader != nil {
			t := ui.Toast{Title: "已更改技能档位", Timeout: uimotion.ToastDuration}
			if r.Err != nil {
				t.Title = "未能更改技能档位"
				t.Description = r.Err.Error() + " 请核对入口后重试。"
				t.Type = "error"
				t.Timeout = -1
			}
			ctx.AddToast(t)
		} else if r.Err != nil {
			ctx.Announce("未能更改技能档位。" + r.Err.Error())
		} else {
			ctx.Announce("已更改技能档位")
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		loadReportDialog(a, state.loadReport)
		ui.Show(func() bool {
			return a.Model().MagpiePane != nil || a.Model().Activity != nil || settings.Get() || a.Model().Preview != nil
		}, func() {
			ui.Column().Style(transition(uimotion.Detail), s.Height(s.Fill), s.Padding(52, 24, 0), s.Gap(16)).Children(func() {
				ui.Show(func() bool { return a.Model().Activity != nil }, func() { historyView(a) }, func() {
					ui.Show(settings, func() {
						busy := waiting(func() bool { return a.Model().Loading })
						ui.Show(func() bool { return a.Model().Loading || busy.Get() }, func() { ui.Show(busy, loading) }, func() { projectSettings(a, func() { settings.Set(false) }) })
					}, func() {
						ui.Show(func() bool { return a.Model().MagpiePane != nil }, func() { magpiePage(a, state) }, func() { sourceView(a) })
					})
				})
			})
		}, func() {
			toolbar(a, state, settings)
			ui.Show(func() bool { return state.tab.Get() == 1 }, func() {
				ui.Column().Style(transition(uimotion.Segment), s.Grow(1), s.Basis(0), s.Padding(0, 12, 12)).Children(func() { panel.ViewWith(loc, state.ctrl) })
			}, func() {
				ui.Show(func() bool { return !a.Model().Loaded || first.Get() }, func() { ui.Show(first, loading) }, func() {
					ui.Show(func() bool { return a.Model().Blocked != nil }, func() { recoveryView(a) }, func() { library(a, state, edit) })
				})
			})
		})
	})
	rescanShortcut(a, state, settings)
}

func loading() {
	ui.Column().Style(s.Padding(2, 14, 0)).Children(func() { uimotion.SkeletonRows(6).Label("正在读取技能…") })
}

type segments struct {
	labels, keys []string
	selected     func() int
	change       func(int)
	accent       bool
}

func segmented(v segments) {
	ctx := ui.Current()
	active := ctx.WindowActive()
	text, mutedText, background := controlText(), controlMuted(), pop()
	height, widths := 28, [2]int{55, 47}
	if v.accent {
		height, widths = 24, [2]int{60, 60}
	}
	ui.Row().Style(s.Height(height), s.Background(inset()), s.Radius(7), s.When(!v.accent, s.Padding(2), s.Gap(2))).Children(func() {
		ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Height(24), s.Radius(5), s.Dynamic(func() s.Attr {
			i := v.selected()
			x, y := float32(i*60), float32(0)
			if !v.accent {
				x, y = float32(2+i*(widths[0]+2)), 2
			}
			t := ctx.Theme()
			bg := background()
			if v.accent && active.Get() {
				bg = t.Accent
			} else if t.Dark {
				bg = t.Text.Alpha(0.15)
			} else if v.accent {
				bg = t.Text.Alpha(0.17)
			}
			spec := uimotion.Segment.Spec()
			return s.Of(s.Top(y), s.Left(0), s.X(x), s.Width(widths[i]), s.Background(bg), ui.Animate(&ui.Transition{Pose: true, Size: true, Animation: ui.Animation{Duration: spec.Enter, Ease: spec.EnterEase}}))
		}))
		for i, label := range v.labels {
			selected := func() bool { return v.selected() == i }
			ui.ButtonBase().Key(v.keys[i]).AccessSelected(selected).
				OnClick(func() { v.change(i) }).Style(
				s.Width(widths[i]), s.Height(24), s.Radius(5), s.FontSize(12), s.Dynamic(func() s.Attr {
					t := ctx.Theme()
					if !selected() {
						if v.accent {
							return s.TextColor(text())
						}
						return s.TextColor(mutedText())
					}
					fg := text()
					if v.accent && active.Get() {
						fg = t.AccentText
					} else if t.Dark {
						fg = s.Hex("#e3e3e3")
					}
					return s.Of(s.TextColor(fg), s.FontWeight(s.Medium), s.When(v.accent, s.FontWeight(s.Regular)))
				})).Children(func() { ui.Text(label).Style(s.When(v.accent, s.FontSize(13))) })
		}
	})
}

// Projects 配空路径表示全部项目，有路径时仅展示该项目。搜索忽略范围。
type windowScope struct {
	Kind    app.Scope
	Project p.CanonicalPath
}

type windowState struct {
	ctrl       *panel.Controller
	home       string
	tab        *ui.Signal[int]
	scope      *ui.Signal[windowScope]
	query      *ui.Signal[string]
	filter     *ui.Signal[int]
	skills     skillFilters
	expanded   map[string]*ui.Signal[bool]
	avatars    *avatarStore
	batch      *batchState
	settings   *ui.Signal[bool]
	mapping    *ui.Signal[bool]
	loadReport *ui.Signal[bool]
	modals     *ui.Signal[int]
}

func newWindowState(a *app.App) *windowState {
	m := ui.Untrack(a.Model)
	state := &windowState{ctrl: panel.NewController(), tab: ui.NewSignal(0), scope: ui.NewSignal(windowScope{Kind: m.Scope}), query: ui.NewSignal(m.Query), filter: ui.NewSignal(0), expanded: map[string]*ui.Signal[bool]{}, batch: newBatchState(), settings: ui.NewSignal(false), mapping: ui.NewSignal(false), loadReport: ui.NewSignal(false), modals: ui.NewSignal(0)}
	state.skills = skillFilters{ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")}
	return state
}

func (state *windowState) trackModal(open *ui.Signal[bool]) {
	if state == nil || state.modals == nil || open == nil {
		return
	}
	counted := false
	update := func(on bool) {
		if on == counted {
			return
		}
		counted = on
		if on {
			state.modals.Set(state.modals.Peek() + 1)
		} else {
			state.modals.Set(max(0, state.modals.Peek()-1))
		}
	}
	update(open.Peek())
	ui.Watch(open.Get, func(on, _ bool) { update(on) })
	ui.OnCleanup(func() { update(false) })
}

func (state *windowState) current(m app.SkillReadModel) windowScope {
	scope := state.scope.Get()
	if scope.Kind == app.Automatic {
		scope.Kind = m.ActiveScope()
	}
	if path := scope.Project; path != "" && m.Catalog.Projects[path].Representative != path &&
		!slices.ContainsFunc(m.Records.ProjectRoots, func(root p.RegisteredRoot) bool { return root.Path == path }) {
		// 已从设置移除且宿主不再记录该项目，回到全部项目。
		scope.Project = ""
	}
	return scope
}

func toolbar(a *app.App, state *windowState, settings *ui.Signal[bool]) {
	titleBar := ui.Current().TitleBar()
	insetLeft := 14
	if runtime.GOOS == "darwin" {
		insetLeft = 93
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Height(52), s.NoShrink(true), s.Dynamic(func() s.Attr {
		bar := titleBar.Get()
		return s.Padding(0, 14+bar.Right, 0, max(float32(insetLeft), bar.Left+14))
	})).Children(func() {
		segmented(segments{[]string{"SKILL", "MCP"}, []string{"tab-skill", "tab-mcp"}, state.tab.Get, func(i int) {
			if i == 0 && state.tab.Peek() == 1 {
				state.ctrl.Leave()
			}
			state.tab.Set(i)
		}, false})
		searchStyle := s.Of(s.PlaceholderColor(controlMuted()), s.MaxWidth(240), s.Grow(1), s.Basis(240), s.Height(28), s.Padding(0, 10), s.Radius(7), s.BorderWidth(0), s.Background(inset()))
		lookup := func(query *ui.Signal[string], placeholder func() string, disabled func() bool) {
			search := ui.TextInput(query).Placeholder(placeholder)
			search.Label(placeholder).Key("lookup").Style(searchStyle).Disabled(disabled)
			search.OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape {
					query.Set("")
					return true
				}
				return false
			})
			ui.Shortcut(ui.Cmd, ui.KeyF, func() { search.Focus() })
		}
		ui.Show(func() bool { return state.tab.Get() == 1 }, func() {
			ctrl := state.ctrl
			lookup(ctrl.Query, func() string { return fmt.Sprintf("搜索 %d 个服务器", ctrl.Count.Get()) }, func() bool { return false })
			ui.Box().DragWindow().Style(s.Width(scopeWidth+120+8), s.Height(52))
			announceStart(ctrl.Reloading.Get, "正在刷新")
			ui.ButtonBase().Label("重新核对").Key("mcp-reload").Style(s.Width(24), s.Height(28), s.Radius(7)).
				AccessDisabled(ctrl.Reloading).Busy(ctrl.Reloading).
				OnClick(func() {
					if !ctrl.Reloading.Peek() {
						ctrl.Reload()
					}
				}).Children(func() {
				ui.Show(ctrl.Reloading, func() { uimotion.SpinnerIcon(15, "正在刷新") }, func() { symbol("rotate-cw", 15) })
			})
			ui.Box().DragWindow().Style(s.Grow(1), s.Height(52))
			pill("添加", false).Label("添加服务器").Key("mcp-create").OnClick(ctrl.OpenCreate)
		}, func() {
			filter := state.filter
			scopePicker(a, state, settings)
			placeholder := ui.NewMemo(func() string {
				return fmt.Sprintf("搜索 %d 个技能", scopeCounts(a.Model()).total)
			})
			lookup(state.query, placeholder.Get, func() bool { return !a.Model().Loaded || a.Model().Blocked != nil })
			segmented(segments{[]string{"全部", "可更新"}, []string{"all", "updates"}, filter.Get, filter.Set, true})
			refreshing := waiting(func() bool { m := a.Model(); return m.Loading && m.Loaded })
			checking := waiting(func() bool { return a.Model().Progress != nil })
			announceStart(refreshing.Get, "正在重新扫描")
			announceStart(checking.Get, "正在检查更新")
			ctx := ui.Current()
			ui.Watch(func() bool { m := a.Model(); return m.Loading && m.Loaded }, func(on, was bool) {
				if was && !on {
					m := a.Model()
					switch {
					case m.Blocked != nil:
						ctx.Announce("扫描失败。" + m.Blocked.Error())
					case m.Outcome != p.Complete || m.Projects.Outcome != p.Complete:
						ctx.Announce("扫描未完成。请检查目录权限后重新扫描。")
					default:
						ctx.Announce("重新扫描完成")
					}
				}
			})
			ui.Watch(func() bool { return a.Model().Progress != nil }, func(on, was bool) {
				if was && !on {
					ctx.Announce(checkMessage(a.Model()))
				}
			})
			blocked := func() bool {
				m := a.Model()
				return m.Updates.Busy() || refreshing.Get() || checking.Get() || m.Blocked != nil || m.Loading || m.Progress != nil || len(m.PendingExposure) > 0 || m.CheckBlocked != ""
			}
			ui.ButtonBase().Label("检查更新").Key("check").Style(s.Width(24), s.Height(28), s.Radius(7)).
				AccessDisabled(blocked).Busy(func() bool { return refreshing.Get() || checking.Get() || a.Model().Progress != nil }).
				OnClick(func() {
					if !blocked() {
						a.CheckNow()
					}
				}).Children(func() {
				ui.Show(refreshing, func() { uimotion.SpinnerIcon(15, "正在重新扫描") }, func() {
					ui.Show(checking, func() { uimotion.SpinnerIcon(14, "正在检查更新") }, func() { symbol("rotate-cw", 15) })
				})
			})
			ui.Row().Style(s.Grow(1), s.Basis(filterWidth), s.Align(s.Center)).Children(func() {
				ui.Box().DragWindow().Style(s.Grow(1), s.Height(52))
				filterPicker(a, state)
			})
			ui.Show(func() bool { return a.Model().Blocked == nil }, func() { addSourceButton(a, "添加", "add-source") })
		})
	})
}

func library(a *app.App, state *windowState, edit editExposure) {
	readerDialog(a)
	surfaceDialog(a)

	updateToolbar(a, state)
	checkStatus(a)
	loadReportEntry(a, state)
	ui.ScrollView().Label(func() string { return trayStatus(a.Model()) }).Style(transition(uimotion.Segment), s.Grow(1), s.Gap(8), s.Padding(2, 14, 60)).Children(func() {
		magpieNotice(a, state)
		updatePanel(a)
		maintenance(a)
		currentSkill(a)
		batchEntryBar(a, state)
		ui.Dynamic(func() {
			m := a.Model()
			if m.Preserved != "" {
				ui.Text("登记已重置。原文件已保留在以下位置。").Role(ui.RoleStatus)
				readable(m.Preserved)
			}
			mappingStatus(m)
		})
		sourceList(a, state, edit)
		ui.Dynamic(func() {
			m := a.Model()
			if m.ActiveScope() == app.Projects && m.Query == "" {
				projectNotices(m.Projects)
			} else if len(m.Issues) > 0 || m.Outcome != p.Complete {
				directories(m)
			}
		})
	})
}

type releaseNotice struct {
	report     *app.ExposureOutcomeReport
	recordOnly bool
	title      string
	id         p.SkillID
}

// 扫描只保留错误文本，按系统操作、根路径和权限错误识别。
func rootPermissionDenied(issue p.Issue) bool {
	for _, op := range []string{"open", "lstat", "stat"} {
		for _, errno := range []syscall.Errno{syscall.EACCES, syscall.EPERM} {
			denied := os.PathError{Op: op, Path: issue.Path, Err: errno}
			if strings.HasSuffix(issue.Reason, denied.Error()) {
				return true
			}
		}
	}
	return false
}

func restrictedRoots(m app.SkillReadModel) []p.Issue {
	if m.ActiveScope() != app.Personal || !m.Loaded || m.Blocked != nil || m.Outcome == p.Complete {
		return nil
	}
	var issues []p.Issue
	for _, issue := range m.Issues {
		if !slices.ContainsFunc(m.Roots, func(r p.RootReport) bool { return !r.Missing && r.Path == issue.Path }) {
			continue
		}
		if rootPermissionDenied(issue) {
			issues = append(issues, issue)
		}
	}
	return issues
}

func usageNotices(a *app.App, window *windowState, edit editExposure) {
	ui.Dynamic(func() {
		m := a.Model()
		if !m.Loaded || m.Blocked != nil {
			return
		}
		var linkedRoots []string
		if m.ActiveScope() == app.Personal && m.Inspection == nil {
			for _, root := range m.Roots {
				if root.LinkedHostRoot {
					linkedRoots = append(linkedRoots, root.Path)
				}
			}
		}
		if m.ActiveScope() == app.Personal && usageFailed(m) {
			ui.Text("用法统计未能更新。"+m.Load.Err.Error()).Role(ui.RoleAlert).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.BreakAll(true)).Selectable()
		}
		if notice := edit.release.Get(); notice.report != nil && m.ExposurePreview == nil && m.ExposureReport == notice.report &&
			!notice.report.Rechecked && !slices.ContainsFunc(m.Records.Managed, func(skill p.ManagedSkill) bool { return skill.ID == notice.id }) {
			window.trackModal(ui.NewSignal(true))
			ui.Row().Style(card, line, s.Padding(12, 14), s.Background(tone(s.Hex("#ecfdf3"), s.Hex("#152c21"))), s.BorderColor(tone(s.Hex("#9ce0bc"), s.Hex("#24573e")))).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(6), s.FontSize(12)).Children(func() {
					ui.Text(notice.title).Role(ui.RoleStatus).Style(s.TextColor(tone(s.Hex("#16794c"), s.Hex("#5fd39a"))), s.FontWeight(s.Semibold), s.BreakAll(true)).Selectable()
					last := len(m.Records.Managed) == 0
					var detail string
					if last {
						detail = "这是最后一个已管理技能。现在没有由 KitMesh 管理的技能。"
					}
					if !notice.recordOnly {
						detail += "仍能直接读取原文件的 AI 会继续使用它，下方列表显示的是实际情况。"
					}
					if detail != "" {
						ui.Text(detail)
					}
					if last && !usageFailed(m) {
						ui.Text("之前的启动和近 30 天历史仍按当时用法计算，不会被清除。").Style(muted)
					}
					ui.ScrollView().Style(s.MaxHeight(148)).Children(func() {
						renderExitItems(notice.report.Exit.Items, exitReportStatusLabel)
					})
				})
				pill("知道了", false).Style(s.AlignSelf(s.End)).Key("dismiss-release").OnClick(func() { edit.release.Set(releaseNotice{}) })
			})
		}
		if issues := restrictedRoots(m); len(issues) > 0 || len(linkedRoots) > 0 {
			ui.Row().Style(card, line, s.Padding(12, 14), s.Background(tone(s.Hex("#fff8eb"), s.Hex("#2e2414"))), s.BorderColor(tone(s.Hex("#e8c07a"), s.Hex("#6b4f1d")))).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(6), s.FontSize(12)).Children(func() {
					alert := s.Of(s.TextColor(tone(s.Hex("#9a5b00"), s.Hex("#f5b851"))), s.FontWeight(s.Semibold))
					if len(linkedRoots) > 0 {
						ui.Text("个人技能目录为符号链接").Role(ui.RoleAlert).Style(alert)
						for _, path := range linkedRoots {
							ui.Text(path).Style(s.BreakAll(true)).Selectable()
						}
						ui.Text("登记可能与实际入口不一致。恢复实际目录后，请检查仍可读的入口，再点右侧「重新检查」。").Style(muted)
					}
					if len(issues) > 0 {
						ui.Text("个人技能目录读取受限").Role(ui.RoleAlert).Style(alert)
						for _, issue := range issues {
							ui.Text(issue.Path + "　" + issue.Detail()).Style(s.BreakAll(true)).Selectable()
						}
						if !usageFailed(m) {
							ui.Text("无法核实入口的 AI 沿用上次用法记录，其他 AI 单独计算。").Style(muted)
						}
						ui.Text("恢复该目录及其上级目录的读取权限后，点右侧「重新检查」刷新当前状态。").Style(muted)
					}
				})
				pill("重新检查", true).Disabled(func() bool { return a.Model().Loading }).OnClick(a.Rescan)
			})
		}
	})
}
