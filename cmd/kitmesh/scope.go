package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const scopeWidth = 96

func (state *windowState) projectPath(path p.CanonicalPath) string {
	if rest, ok := strings.CutPrefix(string(path), state.home+string(filepath.Separator)); ok && state.home != "" {
		return filepath.Join("~", rest)
	}
	return string(path)
}

func (scope windowScope) title() string {
	if scope.Project != "" {
		return filepath.Base(string(scope.Project))
	}
	if scope.Kind == app.Projects {
		return "全部项目"
	}
	return "个人"
}

func (scope windowScope) tip() string {
	if scope.Project == "" {
		return ""
	}
	return scope.title() + "\n" + string(scope.Project)
}

type skillCounts struct {
	total, personal int
	projects        map[p.CanonicalPath]int
}

// 与搜索结果共用代表工作树口径。已登记但没有技能的项目仍可选择。
func scopeCounts(m app.SkillReadModel) skillCounts {
	counts := skillCounts{projects: make(map[p.CanonicalPath]int)}
	for _, root := range m.Records.ProjectRoots {
		if m.Catalog.Projects[root.Path].Representative == "" {
			counts.projects[root.Path] = 0
		}
	}
	add := func(path p.CanonicalPath) {
		if path == "" {
			counts.personal++
		} else if m.Catalog.Projects[path].Representative == path {
			counts.projects[path]++
		} else {
			return
		}
		counts.total++
	}
	for _, skill := range m.Catalog.Skills {
		add(skill.Workspace)
	}
	for _, row := range m.Catalog.Unattributed {
		add(row.Workspace)
	}
	return counts
}

func scopePicker(a *app.App, state *windowState, settings *ui.Signal[bool]) {
	open := ui.NewSignal(false)
	current := func() windowScope { return state.current(a.Model()) }
	title := func() string { return current().title() }
	nameStyle := s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(1), s.TextColor(controlText()))
	anchor := ui.ButtonBase().Key("scope-picker").Label(func() string { return "范围：" + title() }).
		Tooltip(func() string { return current().tip() }).Expanded(open).
		Disabled(func() bool { return a.Model().Loading || a.Model().Blocked != nil }).
		Style(
			disabledButton(), s.Width(scopeWidth), s.Height(28), s.Padding(0, 7), s.Radius(7), s.BorderWidth(1),
			s.BorderColor(inset()), s.Background(tone(s.Hex("#ededed"), s.Hex("#313134"))), s.Hover(s.Background(s.Palette.SurfaceHover))).
		Children(func() {
			ui.Text(title).Style(nameStyle, s.FontSize(12))
			symbol("chevron-down", 13)
		})
	anchor.OnClick(func() {
		// 辅助功能触发按钮时不会自动转移焦点，搜索框会先消费 Escape。
		anchor.Focus()
		open.Set(!open.Peek())
	})
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(transition(uimotion.Dropdown), s.Origin(0, 0), s.Width(250), s.Padding(5, 4, 8), s.Radius(12), s.BorderWidth(1),
			s.BorderColor(tone(s.Hex("#d9d9d9"), s.Hex("#505053"))), s.Background(tone(s.Hex("#ffffff"), s.Hex("#313134"))),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.16)}))
		counts := scopeCounts(ui.Untrack(a.Model))
		currentScope := ui.Untrack(current)
		row := s.Of(s.Gap(6), s.Height(27), s.NoShrink(true), s.Padding(0, 10, 0, 6), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover)))
		choice := func(scope windowScope, key string, count int) {
			selected := scope == currentScope
			project := scope.Project != ""
			quantity := fmt.Sprintf("%d 个技能", count)
			ui.ButtonBase().Key(key).Label(scope.title()+" · "+quantity).Tooltip(scope.tip()).AccessSelected(selected).
				Style(row, s.When(project, s.Height(44)), s.When(selected, s.Background(tone(s.Hex("#f1f1f1"), s.Hex("#454548"))))).OnClick(func() {
				open.Set(false)
				state.scope.Set(scope)
				if scope.Kind == app.Projects {
					state.filter.Set(0)
				}
				a.SelectScope(scope.Kind)
			}).Children(func() {
				symbol("check", 16).Style(s.When(!selected, s.Opacity(0)), s.TextColor(s.Palette.Text))
				ui.Column().Style(s.Grow(1), s.Basis(0)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Height(16)).Children(func() {
						ui.Text(scope.title()).Style(nameStyle, s.FontSize(13), s.FontWeight(s.Medium))
						ui.Text(quantity).Style(muted, s.FontSize(10.5), s.FontWeight(s.Regular), s.NoShrink(true))
					})
					if project {
						ui.Text(state.projectPath(scope.Project)).Style(muted, s.FontSize(11), s.FontWeight(s.Regular), s.Height(16), s.MaxLines(1)).TruncateMiddle()
					}
				})
			})
		}
		choice(windowScope{Kind: app.Personal}, "personal", counts.personal)
		ui.Box().Style(s.Height(1))
		choice(windowScope{Kind: app.Projects}, "projects", counts.total-counts.personal)
		if len(counts.projects) > 0 {
			ui.Box().Style(s.Margin(3.5, 1, 5), s.Height(0.5), s.Background(s.Palette.Border))
			ui.ScrollView().Style(s.Height(min(264, len(counts.projects)*44))).Children(func() {
				for _, path := range slices.Sorted(maps.Keys(counts.projects)) {
					choice(windowScope{Kind: app.Projects, Project: path}, "scope:"+string(path), counts.projects[path])
				}
			})
		}
		ui.Box().Style(s.Margin(0.5, 1, 3), s.Height(0.5), s.Background(s.Palette.Border))
		ui.ButtonBase().Key("manage-projects").Style(row, s.Height(25), s.Padding(0, 8, 0, 28), s.Justify(s.Start)).
			OnClick(func() { open.Set(false); settings.Set(true) }).
			Children(func() { ui.Text("管理项目文件夹…").Style(muted, s.FontWeight(s.Regular)) })
	}, ui.Placement{Align: s.Start, Offset: 3})
}
