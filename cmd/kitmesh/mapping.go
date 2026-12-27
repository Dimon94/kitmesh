package main

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func applicationMenu(a *app.App) {
	open := ui.NewSignal(false)
	ui.PopoverMenuButton("KitMesh", func(menu *ui.Menu) {
		menu.Item("来源映射…").Disabled(a.Model().Blocked != nil).OnClick(func() { open.Set(true) })
		menu.Submenu("帮助", func(help *ui.Menu) {
			help.Item("操作记录…").OnClick(a.OpenHistory)
		})
	}).Key("app-menu").Label("KitMesh 应用菜单").Style(s.FontWeight(s.Bold), s.FontSize(16)).Disabled(func() bool {
		m := a.Model()
		return m.Loading || m.ConfirmReset
	})
	mappingPanel(a, open, "来源映射", 560, func(finish func(error)) {
		mappingRecords(a, ui.Untrack(a.Model), finish)
	})
}

func mappingPanel(a *app.App, open *ui.Signal[bool], title string, width int, content func(finish func(error))) {
	ui.Dialog(open, func(panel ui.Element) {
		failure := ui.NewSignal("")
		panel.Label(title).Style(s.Width(width), s.MaxWidth(s.Percent(100)), s.MaxHeight(s.Percent(100)), s.Background(s.Palette.Surface), s.Gap(12), s.Padding(22))
		ui.Text(title).Style(s.FontSize(18), s.FontWeight(s.Bold))
		ui.Show(func() bool { return failure.Get() != "" }, func() {
			ui.ScrollView().Style(s.MaxHeight(300)).Children(func() {
				ui.Text(failure).Role(ui.RoleAlert).Style(s.BreakAll(true)).Selectable()
			})
			ui.Row().Style(line, s.Justify(s.End)).Children(func() {
				ui.Button("关闭").OnClick(func() { open.Set(false) })
				ui.PrimaryButton("重新读取").AutoFocus().Key("reload-mapping").OnClick(func() { open.Set(false); a.Rescan() })
			})
		}, func() {
			content(func(err error) {
				if err != nil {
					failure.Set(err.Error())
					return
				}
				open.Set(false)
			})
		})
	})
}

func mappingLocations(a *app.App, copies []p.Installation) {
	if len(copies) == 0 {
		return
	}
	ui.Column().Style(s.Padding(0, 16, 14, 44), s.Gap(9)).Children(func() {
		label := "来源不明"
		if len(copies) > 1 {
			label += " · 这些安装的目录内容相同。可以分别设置来源。"
		}
		ui.Text(label).Style(muted)
		for _, copy := range copies {
			open := ui.NewSignal(false)
			ui.Row().Style(line).Children(func() {
				ui.Text(hostNames(copy.Hosts)).Style(s.FontWeight(s.Semibold), s.MaxWidth(s.Percent(32)))
				ui.Text(copy.AsFound).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
				ui.Button("设置来源绑定…").Key("bind:" + string(copy.Dir)).Label("设置来源绑定　" + copy.AsFound).OnClick(func() { open.Set(true) })
			})
			mappingPanel(a, open, "设置来源绑定", 520, func(finish func(error)) {
				mappingChooser(a, copy, finish)
			})
		}
	})
}

func mappingDir(id p.SkillID) string {
	if id.RelativeDir == "" {
		return "来源根目录"
	}
	return id.RelativeDir
}

func mappingTarget(id p.SkillID) string { return string(id.Source) + "　·　" + mappingDir(id) }

func mappingChooser(a *app.App, copy p.Installation, finish func(error)) {
	targets := readmodel.MappingTargets(ui.Untrack(a.Model).Catalog, copy.Dir)
	selected := ui.NewSignal(-1)
	ui.Text(hostNames(copy.Hosts)).Style(s.FontWeight(s.Semibold))
	ui.Text(copy.AsFound).Style(muted, s.BreakAll(true)).Selectable()
	ui.Text("选择来源和技能路径。只更改这一处安装的归属，保留本地文件。").Style(muted)
	if len(targets) > 0 {
		ui.ScrollView().Style(card, s.MaxHeight(270), s.NoShrink(false), s.Padding(4)).Children(func() {
			ui.RadioGroup(func() {
				for i, target := range targets {
					if i == 0 || targets[i-1].ID.Source != target.ID.Source {
						ui.Text(string(target.ID.Source)).Style(s.FontWeight(s.Semibold), s.Background(s.Palette.Background), s.Padding(8, 10), s.BreakAll(true)).Selectable()
					}
					ui.Radio(selected, i, target.Name+"　·　"+mappingDir(target.ID)).Style(s.Padding(7, 10), s.BreakAll(true)).Key("target:" + string(target.ID.Source) + ":" + target.ID.RelativeDir)
				}
			}).Label("来源和技能路径")
		})
		ui.Show(func() bool { return selected.Get() >= 0 }, func() {
			ui.Text(func() string {
				target := targets[selected.Get()]
				value := mappingTarget(target.ID)
				if target.Name != copy.Name {
					value += "　名称不同，仍可绑定。"
				}
				return value
			}).Style(s.BreakAll(true))
		})
	}
	ui.Text("没找到技能？请在设置中添加项目文件夹后重新扫描。").Style(muted)
	ui.Text("保存后会重新扫描。绑定来源不会接管或更新技能。").Style(muted)
	ui.Row().Style(line, s.Justify(s.End)).Children(func() {
		ui.Button("取消").Key("cancel-mapping").OnClick(func() { finish(nil) })
		ui.PrimaryButton("保存映射").Key("save-mapping").Disabled(func() bool { return selected.Get() < 0 }).OnClick(func() {
			finish(a.CreateMapping(copy.Dir, targets[selected.Peek()].ID))
		})
	})
}

func mappingRecords(a *app.App, m app.SkillReadModel, finish func(error)) {
	ui.Text("移除只会删除所列的绑定记录，技能文件会保留。").Style(muted)
	if len(m.Catalog.Mappings) == 0 {
		ui.Text("还没有来源映射。").Style(muted)
	}
	hosts := make(map[p.CanonicalPath][]p.Host)
	for _, i := range m.Catalog.Installations {
		if _, mapped := m.Catalog.Mappings[i.Dir]; mapped {
			for _, host := range i.Hosts {
				if !slices.Contains(hosts[i.Dir], host) {
					hosts[i.Dir] = append(hosts[i.Dir], host)
				}
			}
		}
	}
	ui.ScrollView().Style(s.MaxHeight(380), s.Gap(10), s.BreakAll(true)).Children(func() {
		for _, path := range slices.Sorted(maps.Keys(m.Catalog.Mappings)) {
			claim := m.Catalog.Mappings[path]
			ui.Column().Style(card, s.Padding(14), s.Gap(7)).Children(func() {
				ui.Row().Style(line).Children(func() {
					ui.Text(filepath.Base(string(path))).Style(s.FontWeight(s.Semibold), s.Grow(1), s.Basis(0))
					ui.Text(mappingState(claim)).Style(s.MaxWidth(s.Percent(70)))
				})
				ui.Text(string(path)).Style(muted).Selectable()
				ui.Text(mappingTarget(claim.Target)).Selectable()
				ui.Row().Style(line).Children(func() {
					if len(hosts[path]) > 0 {
						ui.Text(hostNames(hosts[path])).Style(muted, s.MaxWidth(s.Percent(60)))
					}
					ui.Box().Style(s.Grow(1))
					ui.Button("移除映射").Key("unmap:" + string(path)).Label("移除映射　" + string(path) + "　" + mappingTarget(claim.Target)).OnClick(func() {
						finish(a.RemoveMapping(path, claim.Target))
					})
				})
			})
		}
		if m.Outcome != p.Complete || m.Projects.Outcome != p.Complete {
			for _, issues := range [][]p.Issue{m.Issues, m.Projects.Issues} {
				for _, issue := range issues {
					ui.Text(issue.Path + "　" + issue.Reason).Style(muted).Selectable()
				}
			}
		}
	})
	ui.Row().Style(line, s.Justify(s.End)).Children(func() {
		ui.Button("重新扫描").Key("rescan-mapping").OnClick(func() { finish(nil); a.Rescan() })
		ui.PrimaryButton("关闭").Key("close-mappings").AutoFocus().OnClick(func() { finish(nil) })
	})
}

func mappingState(claim p.MappingResult) string {
	switch claim.State {
	case p.Valid:
		return "已核实"
	case p.Invalid:
		return claim.Reason
	default:
		return "尚未核实。请处理扫描问题后重新扫描。"
	}
}

func mappingMessage(m app.SkillReadModel) string {
	if m.Mapping.Outcome == audit.MappingDeleted {
		if m.Outcome != p.Complete || m.Projects.Outcome != p.Complete {
			return "映射已移除，安装归属尚未核实。请处理扫描问题后重新扫描。"
		}
		return "映射已移除，技能文件已保留。"
	}
	return "来源映射已保存，" + mappingState(m.Catalog.Mappings[m.Mapping.Path])
}

func mappingStatus(m app.SkillReadModel) {
	if m.Mapping == nil {
		return
	}
	ui.Column().Style(card, s.Gap(5), s.Padding(12), s.BreakAll(true)).Children(func() {
		ui.Text(mappingMessage(m)).Role(ui.RoleStatus).Style(s.FontWeight(s.Semibold))
		ui.Text(string(m.Mapping.Path) + " → " + mappingTarget(m.Mapping.Target)).Style(muted).Selectable()
		if err := m.Mapping.HistoryError; err != nil {
			ui.Text(err.Error()).Role(ui.RoleAlert).Selectable()
		}
	})
}
