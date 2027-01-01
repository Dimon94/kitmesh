package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type action struct {
	title    string
	run      func()
	disabled func() bool
}

type agentButton struct {
	difference          readmodel.EntryDifference
	key                 string
	edit                editExposure
	rows                []member
	name, label, reason string
	on, mixed, unknown  bool
	opacity             float32
	toggle              func()
}

type listRow struct {
	live                             func() *listRow
	window                           *windowState
	edit                             editExposure
	rows                             []member
	key, title, detail, badge, level string
	statusBadge, actionLabel         string
	actionRun                        func()
	menu                             []action
	avatar                           *ui.Signal[*ui.Bitmap]
	levels                           []levelChoice
	agents                           []agentButton
	update                           func()
	project, skillRow                bool
	read                             func()
	open                             *ui.Signal[bool]
}

func inlineExpansion(open *ui.Signal[bool], body func()) {
	if open == nil {
		body()
		return
	}
	ui.For(func() []bool {
		if open.Get() {
			return []bool{true}
		}
		return nil
	}, func(on bool) bool { return on }, func(bool) { ui.Column().Style(transition(uimotion.Expand)).Children(body) })
}

func rowMenu(items []action) func(*ui.Menu) {
	return func(m *ui.Menu) {
		for _, item := range items {
			option := m.Item(item.title)
			if item.run == nil || item.disabled != nil && item.disabled() {
				option.Disabled(true)
			} else {
				option.OnClick(item.run)
			}
		}
	}
}

// 30 pt 开关的 1 pt 内描边，沿圆角连续排列 3 pt 实线和 2 pt 间隔。
var mixedBorder = ui.MustParsePath("M29.5 15 V22 A7.5 7.5 0 0 1 22 29.5 H8 A7.5 7.5 0 0 1 .5 22 V8 A7.5 7.5 0 0 1 8 .5 H22 A7.5 7.5 0 0 1 29.5 8 Z").Cap(ui.ButtCap).Dash(0, 3, 2)

func agentToggle(v agentButton, project bool, current func() agentButton) {
	busy := func() bool { return false }
	if v.edit != nil {
		busy = v.edit.indicator(v.key).Get
		announceStart(busy, "正在更改 "+v.label)
	}
	blocked := func() bool {
		return v.toggle == nil || current().unknown || busy() || v.edit != nil && v.edit.disabled(v.rows)
	}
	bg := pop()
	amber, amberBg, amberBorder := entryColors(false)
	red, _, redBorder := entryColors(true)
	border := tone(s.RGBA(0, 0, 0, 46.0/255), s.RGBA(255, 255, 255, 56.0/255))
	normalFeedback := feedback(v.edit, v.key)
	b := ui.ButtonBase().Label(v.label).Disabled(v.toggle == nil).AccessDisabled(blocked).Busy(busy).DimDisabled(project).
		Style(s.Width(30), s.Height(30), s.Radius(8), s.Dynamic(func() s.Attr {
			a := current()
			if a.difference != 0 {
				fill, stroke := bg, amberBorder
				if !a.on {
					fill = amberBg
				}
				if entryError(a.difference) {
					stroke = redBorder
				}
				// 异常框与结果条必须同帧出现，不沿用正常开关的颜色过渡。
				return s.Of(s.Pressed(s.Opacity(0.65)), s.Background(fill), s.BorderWidth(1), s.BorderColor(stroke))
			}
			return s.Of(normalFeedback, s.When(a.on || a.mixed, s.Background(bg)), s.When(a.on, s.BorderWidth(1), s.BorderColor(border)))
		}), s.Hover(s.Background(s.Palette.SurfaceHover)))
	b.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if kind := current().difference; kind != 0 {
			dot := amber
			if entryError(kind) {
				dot = red
			}
			p.Fill(ui.Rect{X: r.X + r.W - 7, Y: r.Y + 1, W: 6, H: 6}, dot(), 3)
		}
		if current().mixed {
			p.Transform(ui.Translation(r.X, r.Y), func() { p.StrokePath(mixedBorder, 1, s.Palette.TextMuted) })
		}
	})
	if v.toggle != nil {
		b.OnClick(func() {
			if !blocked() {
				current().toggle()
			}
		})
	}
	b.Tooltip(func() string {
		if current().unknown {
			return "实际配置未知，请选择明确档位。"
		}
		return v.reason
	})
	b.Children(func() {
		ui.Show(busy, func() { uimotion.SpinnerIcon(18, "正在更改 "+v.label) }, func() {
			c := ui.Current()
			scale := c.Scale()
			ui.Image(func() ui.ImageSource {
				a := current()
				name := a.name
				if scale.Get() > 1 {
					name += "@2x"
				}
				return logo(name, !a.on && !a.mixed, c.Theme().Dark && a.name == "pi")
			}).Style(s.Width(18), s.Height(18), s.Dynamic(func() s.Attr {
				a := current()
				return s.Of(s.When(!a.on && !a.mixed, s.Opacity(0.3)), s.When(a.mixed, s.Opacity(0.7)), s.When(a.opacity > 0, s.Opacity(a.opacity)))
			}))
		})
	})
}

func rowTitle(title, detail, badge string, avatar *ui.Signal[*ui.Bitmap], project bool) {
	if badge != "" {
		ui.Show(func() bool { return avatar != nil && avatar.Get() != nil }, func() {
			ui.Image(avatar.Peek()).Fit(ui.Cover).Label(title+" 头像").Style(s.Width(28), s.Height(28), s.Radius(7))
		}, func() {
			ui.Box().Style(s.Width(28), s.Height(28), s.Radius(7), s.Background(inset()), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				if project {
					symbol("folder", 17)
					return
				}
				ui.Text(badge).Style(s.TextColor(tone(s.Palette.TextMuted, s.Hex("#a2a2a3"))), s.FontWeight(s.Medium), s.When(badge == "+", s.FontSize(16), s.FontWeight(s.Semibold), s.Translate(0, -0.5)))
			})
		})
	}
	ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.When(utf8.RuneCountInString(title) == len(title), s.LetterSpacing(0.44)), s.Translate(0, -0.5), s.FontWeight(s.Medium), s.Height(16), s.MaxLines(1))
		if detail != "" {
			ui.Text(detail).Style(muted, s.Translate(0, -1), s.Height(15), s.MaxLines(1))
		}
	})
}

func renderRow(v listRow) {
	var hints func() []readmodel.EntryDiscrepancy
	if v.edit != nil && v.skillRow && len(v.rows) == 1 && !v.project && v.rows[0].claims != nil {
		hints = ui.NewMemoFunc(func() []readmodel.EntryDiscrepancy { return v.edit.a.Model().EntryDiscrepancies[v.rows[0].id] }, slices.Equal).Get
	}
	left, height := 47, 46
	if v.badge == "" && v.open == nil {
		height = 45
	}
	if v.badge != "" {
		left, height = 9, 50
	}
	toggle := func() { v.open.Set(!v.open.Peek()) }
	row := ui.Row().Group().Style(line, s.MinHeight(height), s.Padding(6, 9, 6, float32(left)))
	if len(v.menu) > 0 {
		row.ContextMenu(rowMenu(v.menu))
	}
	row.Children(func() {
		title := ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Basis(0))
		if v.open != nil || v.read != nil {
			title.Role(ui.RoleButton).Focusable().Key(v.key).Label(v.title + "　" + v.detail)
			if v.open != nil {
				title.Expanded(v.open).OnClick(toggle)
			} else {
				title.OnClick(v.read)
			}
			title.OnKey(func(k ui.KeyEvent) bool {
				if k.Key != ui.KeyEnter {
					return false
				}
				if v.read != nil {
					v.read()
				} else {
					toggle()
				}
				return true
			})
		}
		title.Children(func() { rowTitle(v.title, v.detail, v.badge, v.avatar, v.project) })
		if len(v.menu) > 0 {
			ui.ButtonBase().Label("更多 "+v.title).PopoverMenuButton(rowMenu(v.menu)).Style(
				s.Width(24), s.Height(26), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Focused(s.Opacity(1))).
				Children(func() { symbol("ellipsis", 16) })
		}
		if v.update != nil {
			v.update()
		}
		if v.statusBadge != "" {
			ui.Text(v.statusBadge).Style(muted)
		}
		if v.actionLabel != "" && v.actionRun != nil {
			ui.Button(v.actionLabel).Key("action:" + v.key).Style(s.Radius(7)).OnClick(v.actionRun)
		}
		if v.level != "" {
			levelButton(v)
		}
		if v.level != "" || len(v.agents) > 0 {
			ui.Row().Style(s.Gap(4)).Children(func() {
				for i, agent := range v.agents {
					agentToggle(agent, v.project, func() agentButton {
						current := agent
						if v.live != nil {
							current = v.live().agents[i]
						}
						if hints != nil {
							for _, d := range hints() {
								if string(d.Host) == agent.name {
									current.difference = d.Kind
									break
								}
							}
						}
						return current
					})
				}
			})
		}
		if v.open != nil {
			ui.ButtonBase().Label(func() string {
				if v.open.Get() {
					return "收起 " + v.title
				}
				return "展开 " + v.title
			}).Style(s.Width(22), s.Height(28)).OnClick(toggle).Children(func() {
				ui.Show(v.open, func() { symbol("chevron-down", 16) }, func() { symbol("chevron-right", 16) })
			})
		}
	})
	if v.edit != nil && v.skillRow && len(v.rows) == 1 {
		if v.project {
			projectRowConfig(v.edit.a, v.rows[0])
		}
		v.edit.rowOutcomes(v.rows[0].Workspace, v.rows[0].Dir)
		if hints != nil {
			ui.Dynamic(func() { rowDiscrepancies(v.edit.a, v.rows[0], hints()) })
		}
		inlineTakeoverCard(v.edit.a, v.rows[0])
		inlineSharedExposureCard(v.edit.a, v.edit, v.rows[0])
	}
}

type member struct {
	readmodel.Entry
	id          p.SkillID
	original    *p.Original
	claims      map[p.Host]p.Claim
	projectUses map[p.Host]readmodel.ProjectUse
	lost        bool
}

type group struct {
	key, title     string
	local, project bool
	targets        []updateTarget
	owner          string
	all, visible   []member
}

// 只重排展示。搜索沿用 App 给出的行身份，聚合操作始终针对完整来源。
func groups(m app.SkillReadModel, scope windowScope, updates bool, f skillSelection) []*group {
	matched := map[p.RowID]bool{}
	for _, g := range m.Library.Groups {
		for _, r := range g.Rows {
			matched[r.RowID] = true
		}
	}
	hosts := map[p.RowID][]p.Host{}
	for _, i := range m.Catalog.Installations {
		hosts[i.RowID] = append(hosts[i.RowID], i.Hosts...)
	}
	copies := map[p.RowID][]p.Installation{}
	for _, i := range m.Catalog.BindableCopies {
		copies[i.RowID] = append(copies[i.RowID], i)
	}
	targets := updateTargets(m)
	byKey := map[string]*group{}
	var out []*group
	add := func(k p.Skill) {
		project := k.Workspace != ""
		if m.Query == "" && (project != (scope.Kind == app.Projects) || scope.Project != "" && scope.Project != k.Workspace) {
			return
		}
		key, title := "repo:"+string(k.ID.Source), filepath.Base(string(k.ID.Source))
		local := !project && k.ID.Source == ""
		if project {
			if m.Catalog.Projects[k.Workspace].Representative != k.Workspace {
				return
			}
			key, title = "workspace:"+string(k.Workspace), filepath.Base(string(k.Workspace))
		} else if local {
			title = "本机个人技能"
		} else if k.Upstream != nil {
			title = filepath.Base(k.Upstream.Repository)
		}
		g := byKey[key]
		if g == nil {
			g = &group{key: key, title: title, local: local, project: project}
			byKey[key] = g
			out = append(out, g)
		}
		r := member{Entry: readmodel.Entry{Row: k.Row, Hosts: hosts[k.RowID], BindableCopies: copies[k.RowID], Checkouts: k.Checkouts}, id: k.ID}
		if !project && !local {
			r.bind(m.Records)
		}
		g.all = append(g.all, r)
		for _, target := range targets {
			if target.includes(k) && !slices.ContainsFunc(g.targets, func(v updateTarget) bool { return v.path == target.path }) {
				g.targets = append(g.targets, target)
			}
		}
		if !project && !local {
			g.owner, _ = readmodel.Repository(k)
		}
		if (m.Query == "" || matched[k.RowID]) && (f.source == "" || f.source == key) && f.matches(r, hosts[k.RowID], m) {
			g.visible = append(g.visible, r)
		}
	}
	seenManaged := map[p.SkillID]bool{}
	for _, k := range m.Catalog.Skills {
		if k.Workspace == "" {
			seenManaged[k.ID] = true
		}
		add(k)
	}
	for _, ms := range m.Records.Managed {
		if seenManaged[ms.ID] {
			continue
		}
		dir := p.CanonicalPath(filepath.Join(string(ms.CheckoutRoot), filepath.FromSlash(ms.ID.RelativeDir)))
		name := cmp.Or(ms.DirectorySlug, filepath.Base(string(dir)))
		if m.Query != "" {
			q := strings.ToLower(strings.TrimSpace(m.Query))
			if !strings.Contains(strings.ToLower(name), q) && !strings.Contains(strings.ToLower(string(dir)), q) {
				continue
			}
		}
		rowID := p.RowID(dir)
		matched[rowID] = true
		add(p.Skill{
			ID:  ms.ID,
			Row: p.Row{RowID: rowID, Dir: dir, Name: name, Description: "原文件失联 · " + string(dir), Upstream: ms.Upstream},
		})
		key := "repo:" + string(ms.ID.Source)
		if g := byKey[key]; g != nil {
			for i := range g.all {
				if g.all[i].id == ms.ID && g.all[i].Dir == dir {
					g.all[i].lost = true
				}
			}
			for i := range g.visible {
				if g.visible[i].id == ms.ID && g.visible[i].Dir == dir {
					g.visible[i].lost = true
				}
			}
		}
	}
	for _, r := range m.Catalog.Unattributed {
		add(p.Skill{Row: r})
	}
	repos := map[string]map[string]bool{}
	for _, g := range out {
		if g.owner == "" {
			continue
		}
		if repos[g.owner] == nil {
			repos[g.owner] = map[string]bool{}
		}
		_, repo := readmodel.Repository(p.Skill{ID: g.all[0].id, Row: g.all[0].Row})
		repos[g.owner][repo] = true
	}
	for _, g := range out {
		if len(repos[g.owner]) < 2 {
			g.owner = ""
		}
	}
	out = slices.DeleteFunc(out, func(g *group) bool { return len(g.visible) == 0 || updates && len(g.targets) == 0 })
	slices.SortStableFunc(out, func(a, b *group) int {
		if a.project != b.project {
			if a.project {
				return 1
			}
			return -1
		}
		if a.local != b.local {
			if a.local {
				return 1
			}
			return -1
		}
		if a.owner != b.owner {
			return cmp.Compare(a.owner, b.owner)
		}
		return cmp.Compare(a.title, b.title)
	})
	return out
}

func (window *windowState) disclosure(key string, initial bool) *ui.Signal[bool] {
	if window.expanded[key] == nil {
		window.expanded[key] = ui.NewSignal(initial)
	}
	return window.expanded[key]
}

type sourceEntry struct {
	g       *group
	hosts   []p.Host
	heading string
}
type sourceRows struct {
	keys []string
	rows map[string]sourceEntry
}

func sourceList(a *app.App, window *windowState, edit editExposure) {
	type filter struct {
		query     string
		scope     windowScope
		selection skillSelection
	}
	ui.DynamicOn(window.filter.Get, func(tab int) {
		ui.Column().Style(transition(uimotion.Segment), s.Gap(8), s.NoShrink(true)).Children(func() {
			exitPreviewCard(a, window, edit)
			exitReportCard(a, window)
			batchOutcomeBanner(a, window)
			renderUnverifiedReportBanner(a, window)
			usageNotices(a, window, edit)
			ui.Show(func() bool {
				return window.batch != nil && window.batch.active.Get() || isBatchPreview(a.Model().ExposurePreview)
			}, func() {
				batchPanel(a, window, edit)
			}, func() {
				// 搜索或切换范围时整组重建；技能页的卡片和行增删、换位都直接到位，不播放过渡。
				ui.DynamicOn(func() filter { m := a.Model(); return filter{m.Query, window.current(m), window.skills.selection()} }, func(f filter) {
					sourceGroups(a, window, edit, f.scope, tab == 1, f.selection)
				})
			})
		})
	})
}

func sourceGroups(a *app.App, window *windowState, edit editExposure, scope windowScope, updates bool, selection skillSelection) {
	data := ui.NewMemoFunc(func() sourceRows {
		m := a.Model()
		list := groups(m, scope, updates, selection)
		result := sourceRows{rows: make(map[string]sourceEntry, len(list))}
		for i, g := range list {
			if g.owner != "" {
				key := "account:" + g.owner
				if i == 0 || list[i-1].owner != g.owner {
					result.keys = append(result.keys, key)
					result.rows[key] = sourceEntry{g: &group{key: key, title: g.owner}}
				}
				if m.Query == "" && !window.disclosure(key, false).Get() {
					continue
				}
			}
			heading := ""
			if g.project && (i == 0 || !list[i-1].project) {
				heading = "项目技能，只在各自的项目里用"
			} else if i == 0 && !g.project && m.Query != "" {
				heading = "个人技能，所有项目都能用"
			}
			slices.SortStableFunc(g.visible, func(a, b member) int { return cmp.Compare(a.Name, b.Name) })
			result.keys = append(result.keys, g.key)
			result.rows[g.key] = sourceEntry{g, m.InstalledHosts, heading}
		}
		return result
	}, nil)

	query := ui.Untrack(a.Model).Query
	searching := query != ""
	filtering := ui.Untrack(window.skills.count) > 0
	tempOpen := map[string]*ui.Signal[bool]{}
	cardOpen := func(g *group) *ui.Signal[bool] {
		if g.local {
			return nil
		}
		if (searching && g.project) || ((searching || filtering) && len(g.all) > 1) {
			if tempOpen[g.key] == nil {
				tempOpen[g.key] = ui.NewSignal(true)
			}
			return tempOpen[g.key]
		}
		return window.disclosure(g.key, g.project)
	}

	ui.Show(func() bool { return len(data.Get().keys) == 0 }, func() { ui.Dynamic(func() { emptySources(a, window, updates) }) })
	ui.For(func() []string { return data.Get().keys }, func(key string) string { return "card:" + key }, func(key string) {
		row := ui.NewMemoFunc(func() sourceEntry { return data.Get().rows[key] }, func(a, b sourceEntry) bool { return reflect.DeepEqual(a, b) })
		ui.Column().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			if strings.HasPrefix(key, "account:") {
				owner := strings.TrimPrefix(key, "account:")
				open := window.disclosure(key, false)
				if ui.Untrack(a.Model).Query != "" {
					ui.Text(owner).Style(muted)
					return
				}
				ui.Column().Style(card).Children(func() {
					renderRow(listRow{title: owner, key: key, detail: "多个仓库", open: open, badge: strings.ToUpper(string([]rune(owner)[0]))})
				})
				return
			}
			sourceCard(a, window, edit, row.Get, cardOpen)
		})
	})
	if edit != nil {
		visible := func() map[skillKey]bool {
			rows := data.Get()
			shown := map[skillKey]bool{}
			for _, key := range rows.keys {
				g := rows.rows[key].g
				if g == nil || strings.HasPrefix(key, "account:") {
					continue
				}
				single := len(g.all) == 1 && !g.local && !g.project
				if !single && !g.local {
					if open := cardOpen(g); open != nil && !open.Get() {
						continue
					}
				}
				for _, r := range g.visible {
					shown[skillKey{r.Workspace, r.Dir}] = true
				}
			}
			return shown
		}
		edit.orphanedOutcomes(visible, scope, query)
	}
}

func emptySources(a *app.App, window *windowState, updates bool) {
	m := a.Model()
	switch {
	case window.skills.count() > 0:
		emptyMessage("没有符合筛选条件的技能。")
	case updates || m.Query != "":
		message := "当前没有可更新的技能。"
		if m.Query != "" {
			message = "没有找到“" + m.Query + "”。"
		}
		ui.Row().Style(line, s.Gap(8), s.Padding(4, 0)).Children(func() {
			ui.Text(message).Style(s.TextColor(s.Palette.TextMuted))
			pill("清除筛选", false).OnClick(func() { window.query.Set(""); window.filter.Set(0) })
		})
	case m.ActiveScope() == app.Projects:
		ui.Column().Style(card, s.Padding(10), s.Gap(6)).Children(func() {
			ui.Text("还没有找到项目技能").Style(s.FontSize(15), s.FontWeight(s.Medium))
			ui.Text("用 Claude Code 或 Codex 打开过且包含技能的项目会自动列出；其余项目可在设置页手动添加。").Style(muted)
		})
	case m.Outcome == p.Complete:
		welcome(a)
	}
}

func sourceCard(a *app.App, window *windowState, edit editExposure, current func() sourceEntry, cardOpen func(*group) *ui.Signal[bool]) {
	initial := ui.Untrack(current)
	g := initial.g
	ui.DynamicOn(func() string { return current().heading }, func(heading string) {
		if heading != "" {
			ui.Text(heading).Style(muted, s.When(!g.project, s.TextColor(canvasMuted())), s.Height(13), s.Translate(0, -1))
		}
	})
	open := cardOpen(g)
	ui.Column().Style(card).Children(func() {
		ui.Dynamic(func() {
			item := current()
			g := item.g
			if g == nil {
				return
			}
			single := len(g.all) == 1 && !g.local && !g.project
			first, _ := utf8.DecodeRuneInString(g.title)
			header := listRow{window: window, key: g.key, title: g.title, badge: strings.ToUpper(string(first)), detail: fmt.Sprintf("%d 个技能", len(g.all))}

			if window.skills.count() > 0 && len(g.visible) < len(g.all) {
				header.detail = fmt.Sprintf("%d 个匹配技能", len(g.visible))
			}
			if g.local {
				header.badge = "我"
			} else {
				header.open = open
				header.bindControls(g.all, item.hosts, edit, false)
				if !g.project && window.avatars != nil {
					header.avatar = window.avatars.badge(g.all)
				}
				if single {
					header.skillRow = true
					header.detail = g.all[0].Description
					header.actions(a, g.all[0], edit)
					header.unmanagedAction(a, g.all[0], false)
				}
			}

			if len(g.targets) == 1 {
				header.update = func() { updateControls(a, g.targets[0], open) }
			}
			renderRow(header)
			if len(g.targets) > 1 {
				for _, target := range g.targets {
					hairline()
					var targetOpen *ui.Signal[bool]
					if target.direct {
						targetOpen = window.disclosure("update-target:"+string(target.path), false)
					}
					ui.Row().Style(line, s.Padding(7, 10)).Children(func() {
						if targetOpen != nil {
							toggleTarget := func() { targetOpen.Set(!targetOpen.Peek()) }
							ui.ButtonBase().Label(func() string {
								if targetOpen.Get() {
									return "收起 " + string(target.path)
								}
								return "展开 " + string(target.path)
							}).Expanded(targetOpen).Key("disclose-update:" + string(target.path)).Style(s.Width(22), s.Height(28)).OnClick(toggleTarget).Children(func() {
								ui.Show(targetOpen, func() { symbol("chevron-down", 16) }, func() { symbol("chevron-right", 16) })
							})
						}
						ui.Text(string(target.path)).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
						updateControls(a, target, targetOpen)
					})
					if targetOpen != nil {
						ui.Show(targetOpen, func() {
							ui.Column().Style(s.Padding(14, 16), s.Gap(6)).Children(func() {
								ui.Text("本次更新范围 · 核对一致才直接更新").Style(s.FontWeight(s.Semibold))
								checkoutDisclosure(a.Model(), target.plan, true)
								ui.Text("只更新这份检出。其他目录、入口和项目设置保持原样。").Style(muted)
							})
						})
					}
				}
			}
			if len(g.targets) == 1 && open != nil && g.targets[0].direct {
				target := g.targets[0]
				ui.Show(open, func() {
					ui.Column().Style(s.Padding(14, 16), s.Gap(6)).Children(func() {
						ui.Text("本次更新范围 · 核对一致才直接更新").Style(s.FontWeight(s.Semibold))
						checkoutDisclosure(a.Model(), target.plan, true)
						ui.Text("只更新这份检出。其他目录、入口和项目设置保持原样。").Style(muted)
					})
				})
			}
		})
		inlineExpansion(open, func() {
			ui.Box().Style(s.Height(1))
			type child struct {
				member
				hosts  []p.Host
				single bool
			}
			ui.For(func() []child {
				item := current()
				var rows []child
				if group := item.g; group != nil {
					for _, r := range group.visible {
						rows = append(rows, child{r, item.hosts, len(group.all) == 1 && !group.local && !group.project})
					}
				}
				return rows
			}, func(c child) string { return "member:" + string(c.RowID) }, func(c child) {
				ui.Column().Style(s.NoShrink(true)).Children(func() {
					r := c.member
					if c.single {
						hostRows(a, r, 48, c.hosts, edit)
						return
					}
					hairline()
					v := listRow{window: window, key: string(r.RowID), title: r.Name, detail: r.Description, skillRow: true}
					v.actions(a, r, edit)
					v.bindControls([]member{r}, c.hosts, edit, false)
					v.unmanagedAction(a, r, g.local)
					if g.local {
						v.level = ""
						renderRow(v)
						return
					}
					v.open = window.disclosure(v.key, false)
					renderRow(v)
					inlineExpansion(v.open, func() { hostRows(a, r, 64, c.hosts, edit) })
				})
			})
			if !g.local {
				hairline()
				left := 47
				if g.project {
					left = 14
				}
				ui.Text(func() string {
					item := current().g
					if item == nil {
						return ""
					}
					if item.project {
						return window.projectPath(item.all[0].Workspace) + " · 文件留在项目里，用法只在你的电脑上生效"
					}
					if window.skills.count() > 0 && len(item.visible) < len(item.all) {
						return fmt.Sprintf("显示 %d 个，共 %d 个技能", len(item.visible), len(item.all))
					}
					return fmt.Sprintf("%d 个技能来自 %s", len(item.all), item.title)
				}).Style(muted, s.Height(30), s.Padding(6, 10, 6, float32(left)), s.MaxLines(1))
			}
		})
	})
}

func (v *listRow) actions(a *app.App, r member, edit editExposure) {
	v.read = func() { a.Read(r.RowID, "") }
	v.menu = []action{{title: "查看内容", run: v.read}, {title: "使用位置", run: func() {
		host := p.Codex
		if hosts := a.Model().InstalledHosts; len(hosts) > 0 {
			host = hosts[0]
		}
		a.InspectSkill(inspectRow(a.Model(), r.id, r.Row), p.SurfaceScope{Host: host, Workspace: r.Workspace})
	}}}
	if r.Workspace == "" && r.claims != nil && edit != nil && edit.openExit != nil {
		if slices.ContainsFunc(ui.Untrack(a.Model).Records.Claims, func(c p.Claim) bool {
			return c.ID == r.id && c.Level != p.Disabled && c.Level != p.Unselected
		}) {
			v.menu = append(v.menu, action{title: "全部停用", run: func() { edit.openExit(v.key+":stop-all", r.id, app.ExitStopAll, "") }})
		}
		disabled := func() bool {
			m := a.Model()
			return m.Loading || m.Progress != nil || m.Updates.Busy() || len(m.PendingExposure) != 0 ||
				m.ExposureRechecking || m.ExposurePreview != nil || v.window.loadReport.Peek()
		}
		v.menu = append(v.menu, action{title: "移除", disabled: disabled, run: func() {
			if !disabled() {
				edit.openExit(v.key+":release", r.id, app.ExitRelease, "")
			}
		}})
	}
	if r.lost {
		v.statusBadge = "原文件失联"
	}
	for _, copy := range r.BindableCopies {
		open := ui.NewSignal(false)
		v.window.trackModal(open)
		label := "设置来源绑定…"
		if len(r.BindableCopies) > 1 {
			label += " " + copy.AsFound
		}
		v.menu = append(v.menu, action{title: label, run: func() { open.Set(true) }})
		mappingPanel(a, open, "设置来源绑定", 520, func(finish func(error)) { mappingChooser(a, copy, finish) })
	}
}

func welcome(a *app.App) {
	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(480), s.AlignSelf(s.Center), s.Padding(96, 0, 0)).Children(func() {
		ui.Text("还没有找到技能").Style(s.FontSize(20), s.Height(24), s.FontWeight(s.Semibold), s.LetterSpacing(-1), s.Translate(0, -2))
		ui.Text("以后在这一个列表里，决定哪个 AI 能用、什么时候用。").Style(s.TextColor(canvasMuted()), s.Height(16), s.LetterSpacing(-0.12), s.Margin(4, 0, 16))
		ui.Row().Style(card, line, s.Gap(12), s.MinHeight(52), s.Padding(6, 9)).Children(func() {
			rowTitle("添加技能", "链接或本机文件夹", "+", nil, false)
			addSourceButton(a, "添加", "empty-source")
		})
	})
}

type levelChoice struct {
	title, summary, example, reason, occupancy string
	run                                        func()
}

func levelButton(v listRow) {
	guide := ui.NewSignal(false)
	v.window.trackModal(guide)
	open := ui.NewSignal(false)
	current := func() *listRow {
		if v.live != nil {
			return v.live()
		}
		return &v
	}
	level := func() string { return current().level }
	busy := func() bool { return false }
	if v.edit != nil {
		busy = v.edit.indicator(v.key).Get
		announceStart(busy, "正在更改 "+v.title)
	}
	blocked := func() bool { return len(v.levels) == 0 || busy() || v.edit != nil && v.edit.disabled(v.rows) }
	// 解除管理后只读档位是新控件，不从原确认卡下方的可编辑档位位置滑入。
	matchEdit := v.edit
	if !v.project && slices.ContainsFunc(v.rows, func(r member) bool { return r.original == nil }) {
		matchEdit = nil
	}
	anchor := ui.ButtonBase().Label(func() string { return v.title + " 档位 " + level() }).Expanded(open).
		Disabled(len(v.levels) == 0).DimDisabled(v.project).AccessDisabled(blocked).Busy(busy).
		OnClick(func() {
			if !blocked() {
				open.Set(!open.Peek())
			}
		}).Style(
		feedback(matchEdit, v.key), s.Width(96), s.Height(28), s.Padding(0, 7),
		s.Radius(7), s.BorderWidth(1), s.BorderColor(inset()), s.Background(inset()), s.Hover(s.Background(s.Palette.SurfaceHover))).
		Children(func() {
			normal := controlText()
			ui.Text(level).Style(s.Grow(1), s.TextColor(func() s.Color {
				if level() == "停用" {
					return s.Palette.TextMuted
				}
				return normal()
			}))
			ui.Show(busy, func() { uimotion.SpinnerIcon(13, "正在更改 "+v.title) }, func() { symbol("chevron-down", 13) })
		})
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(transition(uimotion.Dropdown), s.Origin(0, 0), s.Width(266), s.Padding(5), s.Gap(2), s.Radius(20), s.Background(tone(s.Hex("#f1f1f1"), s.Hex("#313134"))))
		for _, choice := range ui.Untrack(current).levels {
			b := ui.ButtonBase().Label(choice.title).Disabled(choice.run == nil).DimDisabled(false).Style(s.Gap(6), s.Align(s.Start), s.Padding(7, 16, 7, 8), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover)))
			if choice.reason != "" {
				b.Tooltip(choice.reason)
			}
			if choice.run != nil {
				b.OnClick(func() { open.Set(false); anchor.Focus(); choice.run() })
			}
			b.Children(func() {
				symbol("check", 14).Style(s.AlignSelf(s.Start), s.When(choice.title != ui.Untrack(level), s.Opacity(0)), s.TextColor(s.Palette.Text))
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					ui.Text(choice.title).Style(s.TextColor(tone(s.Palette.Text, s.Hex("#ebebeb"))), s.FontWeight(s.Medium), s.Height(16))
					ui.Text(choice.summary).Style(muted, s.FixedLineHeight(15), s.TextColor(tone(s.Palette.TextMuted, s.Hex("#bdbdbf"))), s.LetterSpacing(0.1))
				})
				if choice.occupancy != "" {
					ui.Text(choice.occupancy).Style(muted, s.FontSize(11), s.AlignSelf(s.Start), s.Margin(2, 0, 0), s.NoShrink(true))
				}
			})
		}
		ui.Box().Style(s.Height(1.5))
		hairline()
		ui.ButtonBase().Label("四种用法怎么选？").OnClick(func() {
			open.Set(false)
			anchor.Focus()
			guide.Set(true)
		}).Style(s.Padding(10, 8, 7, 28), s.Justify(s.Start), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover))).Children(func() {
			ui.Text("四种用法怎么选？").Style(s.TextColor(tone(s.Palette.TextMuted, s.Hex("#a8a8aa"))))
		})
	}, ui.Placement{Align: s.Center, Offset: 13})
	exposureGuide(guide, v.levels)
}
func exposureGuide(open *ui.Signal[bool], choices []levelChoice) {
	ui.DialogBase(open, func(back, panel ui.Element) {
		back.Style(s.Background(tone(s.RGBA(153, 153, 153, .5), s.RGBA(23, 24, 25, .65))))
		secondary := tone(s.Hex("#666666"), s.Hex("#b6b6b8"))
		panel.Label("四种用法").Style(transition(uimotion.Dialog), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center))
		ui.Column().Style(s.Width(540), s.Radius(26), s.Padding(18), s.Gap(12), s.Background(tone(s.Hex("#f7f7f7"), s.Hex("#292c2e"))), s.TextColor(tone(s.Hex("#000000"), s.Hex("#ffffff")))).Children(func() {
			ui.Text("四种用法").Style(s.FontSize(14), s.FontWeight(s.Medium), s.Height(17))
			ui.Text("技能全都一直开着，AI 每次启动都要先看一遍，费 token，也容易用错。按用途给每个技能选一种用法就好。拿不准，选「按需搜索」。").Style(s.TextColor(secondary), s.FixedLineHeight(16))
			ui.Column().Style(card, s.Background(tone(s.Hex("#fafafa"), s.Hex("#222225")))).Children(func() {
				for i, choice := range choices {
					if i > 0 {
						hairline()
					}
					ui.Row().Style(s.Align(s.Start), s.Padding(9.75, 11), s.Gap(12)).Children(func() {
						ui.Text(choice.title).Style(s.Width(76), s.FontWeight(s.Medium), s.Height(16))
						ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(3)).Children(func() {
							ui.Text(choice.summary).Style(s.FixedLineHeight(16))
							ui.Text(choice.example).Style(s.FontSize(12), s.FixedLineHeight(15), s.TextColor(secondary))
						})
					})
				}
			})
			pill("知道了", false).Style(s.AlignSelf(s.End), s.Margin(2, 0, 0), s.FontWeight(s.Medium), s.TextColor(tone(s.Hex("#000000"), s.Hex("#ffffff")))).AutoFocus().OnClick(func() { open.Set(false) })
		})
	})
}
