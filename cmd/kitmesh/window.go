package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/mcp/panel"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	card       = s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(1), s.Radius(9), s.NoShrink(true))
	line       = s.Of(s.Align(s.Center), s.Gap(12))
	disclosure = s.Of(line, s.Justify(s.Start), s.Padding(10, 14), s.Radius(8), s.Hover(s.Background(s.Palette.SurfaceHover)))
	muted      = s.Of(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
)

func mainWindow(a *app.App, loc p.Locations, icon *ui.Bitmap) {
	light, dark := *ui.LightTheme(), *ui.DarkTheme()
	light.Background, light.Surface, light.SurfaceHover = s.Hex("#f6f6f6"), s.Hex("#ffffff"), s.Hex("#f1f1f3")
	dark.Background, dark.Surface, dark.SurfaceHover = s.Hex("#1c1c1e"), s.Hex("#28282b"), s.Hex("#353539")
	light.Text, light.TextMuted, light.Border = s.Hex("#141414"), s.Hex("#64646a"), s.Hex("#dedee0")
	dark.Text, dark.TextMuted, dark.Border = s.Hex("#f2f2f2"), s.Hex("#b4b4bc"), s.Hex("#414145")
	for _, t := range []*ui.Theme{&light, &dark} {
		t.Accent, t.Focus, t.AccentText = t.Text, t.Text, t.Surface
		t.FontSize = 14
		t.Font = "PingFang SC, Microsoft YaHei, Noto Sans CJK SC"
	}
	ui.Current().SetThemes(&light, &dark)
	settings := ui.NewSignal(false)
	skills := func() {
		surfaceDialog(a)
		ui.Show(func() bool { return a.Model().Activity != nil }, func() { historyView(a) }, func() {
			ui.Show(func() bool { return settings.Get() && a.Model().Blocked == nil }, func() {
				ui.Show(func() bool { return a.Model().Loading }, loading, func() {
					projectSettings(a, func() { settings.Set(false) })
				})
			}, func() {
				ui.Show(func() bool { return a.Model().Preview != nil }, func() { sourceView(a) }, func() {
					toolbar(a, icon, func() { settings.Set(true) })
					ui.Show(func() bool { return a.Model().Loading }, loading, func() {
						ui.Show(func() bool { return a.Model().Blocked != nil }, func() {
							recoveryView(a)
						}, func() { library(a) })
					})
				})
			})
		})
	}
	page := ui.NewSignal(0)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MaxWidth(900), s.AlignSelf(s.Center), s.Padding(20, 24, 0), s.Gap(16)).Children(func() {
		tabs := ui.Tabs(page, "技能", "MCP")
		tabs.Choice(0).Key("nav-skills")
		tabs.Choice(1).Key("nav-mcp")
		ui.TabPanels(page, skills, func() { panel.View(loc) }).Style(s.Gap(16))
	})
}

func loading() {
	ui.Text("正在读取技能…").Role(ui.RoleStatus).Style(muted)
}

func toolbar(a *app.App, icon *ui.Bitmap, settings func()) {
	query := ui.NewSignal(ui.Untrack(a.Model).Query)
	ui.Watch(query.Get, func(value, _ string) { a.Search(value) })
	ui.Row().Style(line, s.Wrap(true)).Children(func() {
		ui.Image(icon).Style(s.Width(32), s.Height(32))
		applicationMenu(a)
		ui.Box().Style(s.Grow(1))
		ui.Show(func() bool { return a.Model().Blocked == nil }, func() {
			search := ui.SearchField(query).Placeholder("搜索个人和项目技能").Label("搜索个人和项目技能").Key("lookup").
				Style(s.Grow(1), s.MaxWidth(340), s.Basis(130), s.MinWidth(120), s.Height(34)).Disabled(func() bool { return a.Model().Loading })
			ui.Shortcut(ui.Cmd, ui.KeyF, func() { search.Focus() })
		})
		ui.Button("↻  重新扫描").Key("scan").Label("重新扫描").Style(s.Height(34)).Disabled(func() bool { return a.Model().Loading }).OnClick(a.Rescan)
		ui.Button("技能索引").Key("surface-index").Disabled(func() bool { return a.Model().Loading }).OnClick(func() { a.OpenSurface("") })
		ui.Show(func() bool { return a.Model().Blocked == nil }, func() {
			ui.PrimaryButton("检查更新").Key("check").Style(s.Height(34)).Disabled(func() bool {
				m := a.Model()
				return m.Loading || m.Progress != nil || m.CheckBlocked != ""
			}).OnClick(a.CheckNow)
			addSourceButton(a, "添加", "add-source")
			ui.Button("设置").Key("settings").Style(s.Height(34)).Disabled(func() bool { return a.Model().Loading }).OnClick(settings)
		})
	})
}

func library(a *app.App) {
	readerDialog(a)
	searching := func() bool { return a.Model().Query != "" }
	ui.Row().Style(line).Children(func() {
		ui.Show(searching, func() {
			ui.Text("搜索结果").Style(s.FontSize(21), s.FontWeight(s.Bold), s.Grow(1))
		}, func() {
			ui.Text("我的技能").Style(s.FontSize(21), s.FontWeight(s.Bold))
			selected := ui.NewSignal(int(ui.Untrack(a.Model).ActiveScope() - app.Personal))
			ui.Watch(func() app.Scope { return a.Model().ActiveScope() }, func(value, _ app.Scope) {
				selected.Set(int(value - app.Personal))
			})
			tabs := ui.Segmented(selected, "个人", "项目")
			tabs.Label("技能范围").OnChange(func() { a.SelectScope(app.Personal + app.Scope(selected.Peek())) })
			tabs.Choice(0).Key("personal")
			tabs.Choice(1).Key("projects")
			ui.Box().Style(s.Grow(1))
		})
		ui.Text(func() string {
			m := a.Model()
			if m.Query != "" {
				return fmt.Sprintf("找到 %d 个技能", m.Library.Count)
			}
			if m.ActiveScope() == app.Projects {
				return fmt.Sprintf("%d 个项目 · %d 个技能", len(m.Library.Groups), m.Library.Count)
			}
			return fmt.Sprintf("个人 · %d 个技能", m.Library.Count)
		}).Role(ui.RoleStatus).Style(muted)
	})
	surfaceFilters(a)
	ui.ScrollView().Style(s.Grow(1), s.Gap(10), s.Padding(3, 3, 24)).Children(func() {
		maintenance(a)
		currentSkill(a)
		if m := ui.Untrack(a.Model); m.Preserved != "" {
			ui.Column().Style(card, s.Padding(14), s.Gap(6)).Children(func() {
				ui.Text("登记已重置。原文件已保留在以下位置。").Role(ui.RoleStatus)
				readable(m.Preserved)
			})
		}
		mappingStatus(ui.Untrack(a.Model))
		checkStatus(a)
		ui.Show(func() bool { return !searching() && a.Model().ActiveScope() == app.Personal }, func() {
			m := ui.Untrack(a.Model)
			directories(m)
			if m.Library.Count == 0 && m.Outcome == p.Complete {
				ui.Column().Style(s.Align(s.Center), s.Padding(28, 12), s.Gap(12)).Children(func() {
					ui.Text("还没有个人技能。").Style(muted)
					addSourceButton(a, "添加来源…", "empty-source")
				})
			}
		})
		ui.Show(func() bool { return !searching() && a.Model().ActiveScope() == app.Projects }, func() {
			projectNotices(ui.Untrack(a.Model).Projects)
		})
		ui.Show(func() bool {
			return searching() && (a.Model().Projects.Outcome != p.Complete || a.Model().Outcome != p.Complete)
		}, func() {
			ui.Text("部分目录未能读取。清空搜索后，请在对应范围查看原因。").Style(muted)
		})
		ui.Show(func() bool { return searching() && a.Model().Library.Count == 0 }, func() {
			emptyMessage("没有匹配的技能。试试其他名称或简介。")
		})
		for i, label := range []string{"个人", "项目"} {
			layer := func() readmodel.Library { return a.Model().Library.Layer(i == 1) }
			ui.Show(func() bool { return searching() && layer().Count > 0 }, func() {
				ui.Text(func() string { return fmt.Sprintf("%s · %d 个技能", label, layer().Count) }).Style(s.FontWeight(s.Semibold))
			})
			ui.ForStore(func() []readmodel.Group { return layer().Groups }, func(g readmodel.Group) p.GroupID { return g.ID }, func(g *ui.Store[readmodel.Group]) {
				sourceGroup(a, g)
			})
		}
		ui.Show(func() bool { return !searching() && a.Model().ActiveScope() == app.Projects }, func() {
			ui.Text("没有找到项目？在设置里添加项目文件夹。").Style(muted)
		})
	})
}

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
	open := ui.NewSignal(len(m.Issues) > 0)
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
	ui.Column().Style(card).Children(func() {
		ui.ButtonBase().Style(disclosure).Key("roots").Label("目录情况　" + summary).Expanded(open).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			ui.Text(func() string { return arrow(open.Get()) }).Style(s.FontSize(17))
			ui.Text("目录情况")
			ui.Text(summary).Style(muted)
		})
		ui.Show(open, func() {
			ui.Column().Style(s.Padding(0, 16, 14), s.Gap(8), s.FontSize(13), s.BreakAll(true)).Children(func() {
				for _, root := range m.Roots {
					if root.Missing {
						ui.Text(root.Path + " 尚未创建。创建后重新扫描即可。").Selectable()
					} else {
						ui.Text(root.Path).Style(muted).Selectable()
					}
				}
				for _, issue := range m.Issues {
					ui.Text(issue.Path + "　" + issue.Reason).Selectable()
				}
			})
		})
	})
	switch m.Outcome {
	case p.Partial:
		ui.Text("扫描不完整。请检查目录情况，修复后重新扫描。").Style(muted)
	case p.Failed:
		ui.Text("扫描失败。请检查目录和读取权限后重新扫描。").Style(muted)
	}
}

func sourceGroup(a *app.App, store *ui.Store[readmodel.Group]) {
	g := store.Peek()
	indent := 0
	if g.Nested {
		indent = 24
	}
	expanded := func() bool { return store.Get().Expanded }
	count := func() string {
		group := store.Get()
		n := fmt.Sprintf("%d 个技能", group.Count)
		if group.Workspace != "" {
			project := a.Model().Catalog.Projects[group.Workspace]
			if len(project.Hosts) > 0 {
				n += " · " + hostNames(project.Hosts) + " 自动发现"
			}
			if project.Manual {
				n += " · 手动添加"
			}
		}
		if group.Repositories > 0 {
			return fmt.Sprintf("%d 个仓库 · %s", group.Repositories, n)
		}
		return n
	}
	ui.Column().Style(card, s.MarginLeft(indent)).Children(func() {
		ui.ButtonBase().Key(string(g.ID)).Label(func() string { return g.Label + "　" + count() }).Expanded(expanded).
			Disabled(func() bool { return a.Model().Query != "" }).DimDisabled(false).Style(disclosure, s.MinHeight(48)).
			OnClick(func() { a.Toggle(g.ID) }).Children(func() {
			ui.Text(func() string { return arrow(expanded()) }).Style(s.Width(12), s.FontSize(17), s.TextColor(s.Palette.TextMuted))
			if !g.Nested && g.Label != "本机" && g.Workspace == "" {
				initial, _ := utf8.DecodeRuneInString(g.Label)
				ui.Box().Style(s.Width(26), s.Height(26), s.Radius(7), s.Background(s.Palette.Text), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(string(initial)).Style(s.TextColor(s.Palette.Surface), s.FontWeight(s.Bold))
				})
			}
			ui.Column().Style(s.Grow(1), s.Basis(0), s.BreakAll(true)).Children(func() {
				ui.Text(g.Label).Style(s.FontWeight(s.Semibold))
				if g.Workspace != "" {
					ui.Text(string(g.Workspace)).Style(muted)
				}
			})
			ui.Text(count).Style(muted, s.MaxWidth(s.Percent(50)))
		})
		ui.For(func() []readmodel.Entry { return store.Get().Rows }, func(row readmodel.Entry) p.RowID { return row.RowID }, func(row readmodel.Entry) {
			ui.Column().Children(func() {
				ui.Row().Style(line).Children(func() {
					skillRow(a, row)
					ui.Button("使用位置").Key("surface-row:" + string(row.RowID)).OnClick(func() { a.OpenSurface(row.RowID) })
				})
				retainedRows(a, row)
				mappingLocations(a, row.BindableCopies)
				rowResults(a, row)
			})
		})
	})
}

func skillRow(a *app.App, row readmodel.Entry) {
	ui.Row().Role(ui.RoleListItem).Focusable().Key(string(row.RowID)).OnClick(func() { a.Read(row.RowID, "") }).
		Style(line, s.Grow(1), s.Basis(0), s.Hover(s.Background(s.Palette.SurfaceHover)), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.Padding(12, 16, 12, 44)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
			ui.Text(row.Name).Style(s.FontWeight(s.Semibold), s.BreakAll(true))
			ui.Text(row.Description).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
		})
		ui.Text(hostNames(row.Hosts)).Style(muted, s.MaxWidth(s.Percent(42)))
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
