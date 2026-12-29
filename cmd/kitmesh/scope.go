package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const scopeWidth = 132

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
			s.Width(scopeWidth), s.Height(28), s.Padding(0, 7), s.Radius(7), s.BorderWidth(1),
			s.BorderColor(inset()), s.Background(inset()), s.Hover(s.Background(s.Palette.SurfaceHover))).
		Children(func() {
			ui.Text(title).Style(nameStyle)
			symbol("chevron-down", 13)
		})
	anchor.OnClick(func() {
		// 辅助功能触发按钮时不会自动转移焦点，搜索框会先消费 Escape。
		anchor.Focus()
		open.Set(!open.Peek())
	})
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(s.Width(266), s.Padding(5), s.Gap(2), s.Radius(20), s.Background(tone(s.Hex("#f1f1f1"), s.Hex("#313134"))))
		counts := scopeCounts(ui.Untrack(a.Model))
		row := s.Of(s.Gap(6), s.Height(32), s.NoShrink(true), s.Padding(7, 16, 7, 8), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover)))
		choice := func(scope windowScope, key string, count int) {
			selected := scope == current()
			ui.ButtonBase().Key(key).Label(fmt.Sprintf("%s · %d 个技能", scope.title(), count)).Tooltip(scope.tip()).AccessSelected(selected).
				Style(row).OnClick(func() {
				open.Set(false)
				state.scope.Set(scope)
				if scope.Kind == app.Projects {
					state.filter.Set(0)
				}
				a.SelectScope(scope.Kind)
			}).Children(func() {
				symbol("check", 14).Style(s.When(!selected, s.Opacity(0)), s.TextColor(s.Palette.Text))
				ui.Text(scope.title()).Style(nameStyle)
				ui.Text(fmt.Sprint(count)).Style(muted)
			})
		}
		choice(windowScope{Kind: app.Personal}, "personal", counts.personal)
		choice(windowScope{Kind: app.Projects}, "projects", counts.total-counts.personal)
		if len(counts.projects) > 0 {
			hairline()
			ui.ScrollView().Style(s.Height(min(288, len(counts.projects)*32))).Children(func() {
				for _, path := range slices.Sorted(maps.Keys(counts.projects)) {
					choice(windowScope{Kind: app.Projects, Project: path}, "scope:"+string(path), counts.projects[path])
				}
			})
		}
		hairline()
		ui.ButtonBase().Key("manage-projects").Style(row, s.Padding(7, 8, 7, 28), s.Justify(s.Start)).
			OnClick(func() { open.Set(false); settings.Set(true) }).
			Children(func() { ui.Text("管理项目文件夹…").Style(muted) })
	}, ui.Placement{Align: s.Center, Offset: 13})
}
