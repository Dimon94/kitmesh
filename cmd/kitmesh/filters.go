package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const filterWidth = 69

type skillFilters struct {
	source, host, status *ui.Signal[string]
}

func (f skillFilters) count() int {
	n := 0
	for _, v := range []*ui.Signal[string]{f.source, f.host, f.status} {
		if v.Get() != "" {
			n++
		}
	}
	return n
}

func (f skillFilters) clear() {
	f.source.Set("")
	f.host.Set("")
	f.status.Set("")
}

type skillSelection struct {
	source string
	host   p.Host
	status string
}

func (f skillFilters) selection() skillSelection {
	return skillSelection{f.source.Get(), p.Host(f.host.Get()), f.status.Get()}
}

// 安装看扫描入口，档位看配置。选择「未安装」时也能找到该宿主没有入口的技能。
func (f skillSelection) matches(r member, installedHosts []p.Host, m app.SkillReadModel) bool {
	installed := len(installedHosts) > 0
	if f.host != "" {
		installed = slices.Contains(installedHosts, f.host)
	}
	switch f.status {
	case "":
		return f.host == "" || installed
	case "installed":
		return installed
	case "missing":
		return !installed
	}
	hosts := m.InstalledHosts
	if f.host != "" {
		hosts = []p.Host{f.host}
	}
	known, active := false, false
	for _, h := range hosts {
		level := r.level(h)
		switch {
		case r.Workspace != "":
			if !slices.Contains(r.Hosts, h) || len(projectSupport(r.Workspace, h).Levels) == 0 {
				continue
			}
			for _, c := range m.Records.ProjectClaims {
				if c.Path == r.Dir && c.Host == h {
					level = c.Level
				}
			}
		case r.claims != nil:
			level = p.Unselected
			for _, c := range m.Records.Claims {
				if c.ID == r.id && c.Host == h {
					level = c.Level
				}
			}
			if level == p.Unselected {
				continue
			}
		case r.id.Source == "" || !slices.Contains(r.Hosts, h):
			// 本机个人技能行没有档位，缺少依据不能算停用。
			continue
		}
		known = true
		if level != p.Disabled {
			active = true
			if string(level) == f.status {
				return true
			}
		}
	}
	return f.status == string(p.Disabled) && known && !active
}

func filterPicker(a *app.App, w *windowState) {
	f := w.skills
	open := ui.NewSignal(false)
	label := func() string {
		if n := f.count(); n > 0 {
			return fmt.Sprintf("筛选 %d", n)
		}
		return "筛选"
	}
	ui.Row().Style(s.Width(filterWidth), s.Height(26), s.Radius(7), s.Background(inset()), s.Align(s.Center)).Children(func() {
		anchor := ui.ButtonBase().Label(label).Expanded(open).Style(s.Grow(1), s.Height(26), s.Radius(7), s.Hover(s.Background(s.Palette.SurfaceHover))).Children(func() { ui.Text(label).Style(s.FontSize(12)) })
		anchor.OnClick(func() { anchor.Focus(); open.Set(!open.Peek()) })
		ui.Show(func() bool { return f.count() > 0 }, func() {
			ui.ButtonBase().Label("清除筛选").Tooltip("清除筛选").Style(s.Width(21), s.Height(26), s.BorderWidth(0, 0, 0, 1), s.BorderColor(s.Palette.Border)).OnClick(f.clear).Children(func() { symbol("x", 13) })
		})
		ui.PopoverBase(anchor, open, func(panel ui.Element) {
			panel.Style(transition(uimotion.Dropdown), s.Width(224), s.Padding(14), s.Gap(10), s.Radius(12), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(pop()), s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.16)}))
			choice := func(title string, selected *ui.Signal[string], options []string, name func(string) string) {
				ui.Row().Style(line, s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(title)
					ui.SelectNamed(selected, options, func(v string) string {
						if v == "" {
							return "全部"
						}
						return name(v)
					}).Label(title).Style(s.Width(146), s.Height(28), s.FontWeight(s.Medium))
				})
			}
			m := ui.Untrack(a.Model)
			sources := []string{""}
			names := map[string]string{}
			scope := ui.Untrack(func() windowScope { return w.current(m) })
			for _, g := range groups(m, scope, w.filter.Peek() == 1, skillSelection{}) {
				sources = append(sources, g.key)
				names[g.key] = g.title
			}
			choice("来源", f.source, sources, func(k string) string {
				if name := names[k]; name != "" {
					return name
				}
				if k == "repo:" {
					return "本机个人技能"
				}
				_, path, _ := strings.Cut(k, ":")
				return filepath.Base(path)
			})
			choice("宿主", f.host, []string{"", string(p.Codex), string(p.Claude), string(p.Pi), string(p.Antigravity)}, func(k string) string { return hostNames([]p.Host{p.Host(k)}) })
			choice("状态", f.status, []string{"", "installed", "missing", string(p.Direct), string(p.Indexed), string(p.ManualOnly), string(p.Disabled)}, func(k string) string {
				switch k {
				case "installed":
					return "已安装"
				case "missing":
					return "未安装"
				}
				return levelNames[p.ExposureLevel(k)]
			})
			hairline()
			ui.Row().Style(line, s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string {
					m := a.Model()
					n := 0
					for _, g := range groups(m, w.current(m), w.filter.Get() == 1, f.selection()) {
						n += len(g.visible)
					}
					return fmt.Sprintf("%d 个技能", n)
				}).Style(muted)
				pill("清除筛选", false).Disabled(func() bool { return f.count() == 0 }).OnClick(f.clear)
			})
		}, ui.Placement{Align: s.End, Offset: 8})
	})
}
