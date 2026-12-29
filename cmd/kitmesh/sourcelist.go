package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type action struct {
	title string
	run   func()
}

type agentButton struct {
	name, label string
	on, mixed   bool
	opacity     float32
	toggle      func()
}

type listRow struct {
	key, title, detail, badge, level string
	menu                             []action
	avatar                           *ui.Signal[*ui.Bitmap]
	levels                           []levelChoice
	agents                           []agentButton
	update, project                  bool
	read                             func()
	open                             *ui.Signal[bool]
}

type listCard struct {
	header listRow
	body   func()
	footer string
}

func sourceCard(v listCard) {
	ui.Column().Style(card).Children(func() {
		renderRow(v.header)
		inlineExpansion(v.header.open, func() {
			ui.Box().Style(s.Height(1))
			v.body()
			if v.footer != "" {
				hairline()
				left := 47
				if v.header.project {
					left = 14
				}
				ui.Text(v.footer).Style(muted, s.Height(30), s.Padding(6, 10, 6, float32(left)), s.MaxLines(1))
			}
		})
	})
}

func inlineExpansion(open *ui.Signal[bool], body func()) {
	if open == nil {
		body()
		return
	}
	ui.Show(open, body)
}

func rowMenu(items []action) func(*ui.Menu) {
	return func(m *ui.Menu) {
		for _, item := range items {
			option := m.Item(item.title)
			if item.run == nil {
				option.Disabled(true)
			} else {
				option.OnClick(item.run)
			}
		}
	}
}

// 30 pt 开关的 1 pt 内描边，沿圆角连续排列 3 pt 实线和 2 pt 间隔。
var mixedBorder = ui.MustParsePath("M29.5 15 V22 A7.5 7.5 0 0 1 22 29.5 H8 A7.5 7.5 0 0 1 .5 22 V8 A7.5 7.5 0 0 1 8 .5 H22 A7.5 7.5 0 0 1 29.5 8 Z").Cap(ui.ButtCap).Dash(0, 3, 2)

const projectReadOnly = "当前版本仅支持查看项目技能的档位和宿主状态，暂不支持修改。"

func agentToggle(v agentButton, project bool) {
	b := ui.ButtonBase().Label(v.label).Disabled(v.toggle == nil).DimDisabled(project).Style(s.Width(30), s.Height(30), s.Radius(8),
		s.When(v.on || v.mixed, s.Background(pop())), s.When(v.on, s.BorderWidth(1), s.BorderColor(tone(s.RGBA(0, 0, 0, 46.0/255), s.RGBA(255, 255, 255, 56.0/255)))),
		s.Hover(s.Background(s.Palette.SurfaceHover)))
	if v.mixed {
		b.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Transform(ui.Translation(r.X, r.Y), func() { p.StrokePath(mixedBorder, 1, s.Palette.TextMuted) })
		})
	}
	if v.toggle != nil {
		b.OnClick(v.toggle)
	} else if project {
		b.Tooltip(projectReadOnly)
	}
	b.Children(func() {
		c := ui.Current()
		scale := c.Scale()
		ui.Image(func() ui.ImageSource {
			name := v.name
			if scale.Get() > 1 {
				name += "@2x"
			}
			return logo(name, !v.on && !v.mixed, c.Theme().Dark && v.name == "pi")
		}).Style(s.Width(18), s.Height(18), s.When(!v.on && !v.mixed, s.Opacity(0.3)), s.When(v.mixed, s.Opacity(0.7)), s.When(v.opacity > 0, s.Opacity(v.opacity)))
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
		if v.update {
			pill("更新", false).Disabled(true)
		}
		if v.level != "" {
			levelButton(v)
		}
		if v.level != "" || len(v.agents) > 0 {
			ui.Row().Style(s.Gap(4)).Children(func() {
				for _, agent := range v.agents {
					agentToggle(agent, v.project)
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
}

type member struct {
	readmodel.Entry
	id            p.SkillID
	original      *p.Original
	claims        map[p.Host]p.Claim
	projectLevels map[p.Host]p.ExposureLevel
}

type group struct {
	key, title             string
	local, project, update bool
	all, visible           []member
}

// 只重排展示。搜索沿用 App 给出的行身份，聚合操作始终针对完整来源。
func groups(m app.SkillReadModel, scope windowScope, updates bool) []*group {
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
	candidates := map[p.SkillID]bool{}
	for _, c := range m.Candidates() {
		for _, id := range c.Skills {
			candidates[id] = true
		}
	}
	projectLevels := map[p.CanonicalPath]map[p.Host]p.ExposureLevel{}
	for _, claim := range m.Records.ProjectClaims {
		if projectLevels[claim.Path] == nil {
			projectLevels[claim.Path] = map[p.Host]p.ExposureLevel{}
		}
		projectLevels[claim.Path][claim.Host] = claim.Level
	}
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
		if project {
			r.projectLevels = projectLevels[k.Dir]
		} else if !local {
			r.bind(m.Records)
		}
		g.all = append(g.all, r)
		g.update = g.update || candidates[k.ID]
		if m.Query == "" || matched[k.RowID] {
			g.visible = append(g.visible, r)
		}
	}
	for _, k := range m.Catalog.Skills {
		add(k)
	}
	for _, r := range m.Catalog.Unattributed {
		add(p.Skill{Row: r})
	}
	out = slices.DeleteFunc(out, func(g *group) bool { return len(g.visible) == 0 || updates && !g.update })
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
		return cmp.Compare(a.title, b.title)
	})
	return out
}

func sourceList(a *app.App, window *windowState, edit editExposure) {
	expanded := window.expanded
	state := func(key string, initial bool) *ui.Signal[bool] {
		if expanded[key] == nil {
			expanded[key] = ui.NewSignal(initial)
		}
		return expanded[key]
	}
	ui.Dynamic(func() {
		m := a.Model()
		updates := window.filter.Get() == 1
		list := groups(m, window.current(m), updates)
		if len(list) == 0 {
			switch {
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
		for i, g := range list {
			if g.project && (i == 0 || !list[i-1].project) {
				ui.Text("项目技能，只在各自的项目里用").Style(muted, s.Height(13), s.Translate(0, -1))
			} else if i == 0 && !g.project && m.Query != "" {
				ui.Text("个人技能，所有项目都能用").Style(muted, s.TextColor(canvasMuted()), s.Height(13), s.Translate(0, -1))
			}
			slices.SortStableFunc(g.visible, func(a, b member) int { return cmp.Compare(a.Name, b.Name) })
			single := len(g.all) == 1 && !g.local && !g.project
			first, _ := utf8.DecodeRuneInString(g.title)
			header := listRow{key: g.key, title: g.title, badge: strings.ToUpper(string(first)), detail: fmt.Sprintf("%d 个技能", len(g.all)), update: g.update}
			footer := ""
			if g.local {
				header.badge = "我"
			} else {
				header.open = state(g.key, g.project)
				if m.Query != "" && !single {
					header.open = ui.NewSignal(true)
				}
				header.controls(g.all, m.InstalledHosts, edit)
				if g.project {
					footer = window.projectPath(g.all[0].Workspace) + " · 文件留在项目里，用法只在你的电脑上生效"
				} else {
					footer = header.detail + "来自 " + g.title
					if window.avatars != nil {
						header.avatar = window.avatars.badge(g.all)
					}
				}
				if single {
					header.detail = g.all[0].Description
					header.actions(a, g.all[0])
				}
			}
			sourceCard(listCard{header: header, footer: footer, body: func() {
				for _, r := range g.visible {
					if !single {
						hairline()
						child := listRow{key: string(r.RowID), title: r.Name, detail: r.Description}
						child.actions(a, r)
						child.controls([]member{r}, m.InstalledHosts, edit)
						if g.local {
							child.level = ""
							renderRow(child)
							continue
						}
						child.open = state(child.key, false)
						renderRow(child)
						inlineExpansion(child.open, func() { hostRows(a, r, 64, m.InstalledHosts, edit) })
					} else {
						hostRows(a, r, 48, m.InstalledHosts, edit)
					}
				}
			}})
		}
	})
}

func (v *listRow) actions(a *app.App, r member) {
	v.read = func() { a.Read(r.RowID, "") }
	v.menu = []action{{"查看内容", v.read}, {"使用位置", nil}}
	if r.original != nil {
		v.menu = append(v.menu, action{title: "移除"})
	}
	for _, copy := range r.BindableCopies {
		open := ui.NewSignal(false)
		label := "设置来源绑定…"
		if len(r.BindableCopies) > 1 {
			label += " " + copy.AsFound
		}
		v.menu = append(v.menu, action{label, func() { open.Set(true) }})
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
	title, summary, example string
	run                     func()
}

func levelButton(v listRow) {
	guide := ui.NewSignal(false)
	open := ui.NewSignal(false)
	anchor := ui.ButtonBase().Label(v.title+" 档位 "+v.level).Expanded(open).Disabled(len(v.levels) == 0).DimDisabled(v.project).OnClick(func() { open.Set(!open.Peek()) }).Style(
		s.Width(96), s.Height(28), s.Padding(0, 7),
		s.Radius(7), s.BorderWidth(1), s.BorderColor(inset()), s.Background(inset()), s.Hover(s.Background(s.Palette.SurfaceHover))).
		Children(func() {
			ui.Text(v.level).Style(s.Grow(1), s.TextColor(controlText()), s.When(v.level == "停用", s.TextColor(s.Palette.TextMuted)))
			symbol("chevron-down", 13)
		})

	if v.project && len(v.levels) == 0 {
		anchor.Tooltip(projectReadOnly)
		return
	}
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(s.Width(266), s.Padding(5), s.Gap(2), s.Radius(20), s.Background(tone(s.Hex("#f1f1f1"), s.Hex("#313134"))))
		for _, choice := range v.levels {
			b := ui.ButtonBase().Label(choice.title).Disabled(choice.run == nil).DimDisabled(false).Style(s.Gap(6), s.Align(s.Start), s.Padding(7, 16, 7, 8), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover)))
			if choice.run != nil {
				b.OnClick(func() { open.Set(false); choice.run() })
			}
			b.Children(func() {
				symbol("check", 14).Style(s.AlignSelf(s.Start), s.When(choice.title != v.level, s.Opacity(0)), s.TextColor(s.Palette.Text))
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					ui.Text(choice.title).Style(s.TextColor(tone(s.Palette.Text, s.Hex("#ebebeb"))), s.FontWeight(s.Medium), s.Height(16))
					ui.Text(choice.summary).Style(muted, s.FixedLineHeight(15), s.TextColor(tone(s.Palette.TextMuted, s.Hex("#bdbdbf"))), s.LetterSpacing(0.1))
				})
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
		panel.Label("四种用法").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center))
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
