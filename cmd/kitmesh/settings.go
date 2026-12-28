package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func projectNotices(scan discovery.ProjectScan) {
	for _, source := range scan.Sources {
		if source.Missing {
			ui.Text(source.Path+" 尚无项目记录。可在设置中手动添加项目文件夹。").Style(muted, s.BreakAll(true)).Selectable()
		}
	}
	if len(scan.Issues) > 0 {
		ui.Text("项目读取不完整。请检查以下位置，修复后重新扫描。").Role(ui.RoleAlert)
		for _, issue := range scan.Issues {
			ui.Text(issue.Path+"　"+issue.Reason).Style(muted, s.BreakAll(true)).Selectable()
		}
	}
	var skipped []p.Issue
	for _, w := range scan.Warnings {
		if w.Path != "" {
			skipped = append(skipped, w)
		}
	}
	if len(skipped) > 0 {
		open := ui.NewSignal(false)
		ui.ButtonBase().Style(disclosure).Expanded(open).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			ui.Text(func() string { return arrow(open.Get()) })
			ui.Text(fmt.Sprintf("已跳过 %d 个目录", len(skipped))).Style(muted)
		})
		ui.Show(open, func() {
			for _, issue := range skipped {
				ui.Text(issue.Path+"　"+issue.Reason).Style(muted, s.BreakAll(true)).Selectable()
			}
		})
	}
}

func projectSettings(a *app.App, done func()) {
	m := ui.Untrack(a.Model)
	failure := ui.NewSignal("")
	adding := ui.NewSignal(false)
	ui.Row().Style(line).Children(func() {
		ui.Text("项目文件夹").Style(s.Grow(1), s.FontSize(21), s.FontWeight(s.Bold))
		ui.Button("完成").Key("done").OnClick(done)
	})
	ui.Text("KitMesh 只读取项目里的技能。移除手动添加的文件夹会保留磁盘文件。宿主仍有记录的项目会继续显示。").Style(muted)
	ui.Show(func() bool { return failure.Get() != "" }, func() {
		ui.Column().Style(card, s.Gap(6), s.Padding(12)).Children(func() {
			ui.Row().Style(line).Children(func() {
				ui.Text("未能确认保存").Role(ui.RoleAlert).Style(s.FontWeight(s.Semibold), s.Grow(1))
				ui.Button("放弃本次改动并重新读取").Key("reload").OnClick(a.Rescan)
			})
			ui.Text(failure).Style(s.BreakAll(true)).Selectable()
		})
	})
	ui.ScrollView().Style(s.Grow(1), s.Gap(10), s.Padding(3, 3, 24)).Children(func() {
		magpieSettings(a)
		ui.Text("自动发现").Style(s.FontWeight(s.Semibold))
		for _, group := range readmodel.AutomaticProjects(m.Catalog) {
			hosts := m.Catalog.Projects[group.Workspace].Hosts
			ui.Row().Style(line, card, s.Padding(12)).Children(func() {
				folder(string(group.Workspace))
				ui.Text(fmt.Sprintf("%s · %d 个技能", hostNames(hosts), group.Count)).Style(muted)
			})
		}
		ui.Row().Style(line).Children(func() {
			ui.Text("手动添加").Style(s.FontWeight(s.Semibold), s.Grow(1))
			ui.Button("＋ 添加项目文件夹…").Key("add").Disabled(adding).OnClick(func() { adding.Set(true); failure.Set("") })
		})
		ui.Show(adding, func() { folderChoice(a, adding, failure) })
		for i, root := range m.Projects.Manual {
			path := m.Records.ProjectRoots[i].Path
			ui.Row().Style(line, card, s.Padding(12)).Children(func() {
				folder(root.Path)
				switch {
				case root.Missing:
					ui.Text("不可用，请恢复到原位置后重新扫描。").Style(muted)
				case m.Catalog.Projects[path].Representative == "" && len(m.Projects.Issues) == 0:
					ui.Text("未发现技能").Style(muted)
				}
				ui.Button("移除").Key("remove:" + string(path)).OnClick(func() {
					if err := a.RemoveProject(path); err != nil {
						failure.Set("未能确认移除项目文件夹 " + string(path) + "。" + err.Error())
					}
				})
			})
		}
		projectNotices(m.Projects)
	})
}

const magpieReadOnly = "Magpie 当前无限定作用域的写入口，无法安全接管，请在 Magpie 内手动处理"

func magpieSettings(a *app.App) {
	ui.Dynamic(func() {
		skills := a.Model().Catalog.Magpie
		if len(skills) == 0 {
			return
		}
		ui.Column().Role(ui.RoleGroup).Label("Magpie 分发").Style(s.Gap(8)).Children(func() {
			ui.Text("Magpie 分发").Style(s.FontWeight(s.Semibold))
			ui.Text(magpieReadOnly).Role(ui.RoleStatus).Style(muted)
			for _, skill := range skills {
				ui.Column().Style(card, s.Padding(12), s.Gap(4), s.BreakAll(true)).Children(func() {
					ui.Text(skill.Name).Style(s.FontWeight(s.Semibold))
					readable(skill.LibraryPath)
					if len(skill.Agents) > 0 {
						ui.Text("Magpie 名单　" + strings.Join(skill.Agents, " · ")).Style(muted)
					}
					if skill.OffHere {
						ui.Text("本机停用").Style(muted)
					}
					if len(skill.Installations) == 0 {
						ui.Text("当前扫描未核实直链入口").Style(muted)
					}
					for _, installation := range skill.Installations {
						ui.Text("入口读者　" + hostNames(installation.Hosts)).Style(muted)
						readable(installation.AsFound)
						if string(installation.Dir) != skill.LibraryPath {
							readable(string(installation.Dir))
						}
					}
				})
			}
		})
	})
}

func folder(path string) {
	ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(4), s.BreakAll(true)).Children(func() {
		ui.Text(filepath.Base(path)).Style(s.FontWeight(s.Semibold))
		ui.Text(path).Style(muted).Selectable()
	})
}

func folderChoice(a *app.App, adding *ui.Signal[bool], failure *ui.Signal[string]) {
	path := ui.NewSignal("")
	submit := func() {
		if err := a.AddProject(path.Peek()); err != nil {
			failure.Set("未能确认添加项目文件夹 " + path.Peek() + "。" + err.Error())
		}
	}
	ui.Row().Style(line).Children(func() {
		ui.TextInput(path).Placeholder("项目文件夹的完整路径").OnSubmit(submit).Key("folder").Label("项目文件夹路径").AutoFocus().Style(s.Grow(1), s.Basis(0))
		ui.Button("选择…").Key("choose").OnClick(func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: mygo.FocusedWindow(), Title: "选择项目文件夹", Directory: true})
			if err != nil {
				failure.Set("无法选择项目文件夹。请输入完整路径。" + err.Error())
				return
			}
			if len(paths) > 0 {
				path.Set(paths[0])
			}
		})
		ui.Button("取消").Key("cancel").OnClick(func() { adding.Set(false); failure.Set("") })
		ui.Button("添加").Key("save").OnClick(submit)
	})
}
