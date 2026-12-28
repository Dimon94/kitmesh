package main

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

var surfaceStatuses = map[readmodel.SurfaceState]string{
	"":                         "全部状态",
	readmodel.SurfaceInstalled: "已安装",
	readmodel.SurfaceOriginal:  "仅源码",
	readmodel.SurfaceAttention: "待核实",
	readmodel.SurfaceDisabled:  "已停用",
	readmodel.SurfaceCandidate: "版本候选",
}

func surfaceFilters(a *app.App) {
	m := ui.Untrack(a.Model)
	filter := m.Filter
	workspace := ui.NewSignal(string(filter.Workspace))
	host := ui.NewSignal(string(filter.Host))
	state := ui.NewSignal(string(filter.State))
	source := ui.NewSignal(filter.Source)
	spaces := []string{""}
	for _, path := range m.Workspaces() {
		spaces = append(spaces, string(path))
	}
	hosts := []string{""}
	for _, profile := range m.Inventory.Hosts {
		hosts = append(hosts, string(profile.Profile.Host))
	}
	update := func() {
		a.FilterSurface(readmodel.SurfaceFilter{
			SurfaceScope: p.SurfaceScope{Host: p.Host(host.Peek()), Workspace: p.CanonicalPath(workspace.Peek())},
			Source:       source.Peek(), State: readmodel.SurfaceState(state.Peek()),
		})
	}
	ui.Watch(func() readmodel.SurfaceFilter { return a.Model().Filter }, func(value, _ readmodel.SurfaceFilter) {
		workspace.Set(string(value.Workspace))
		host.Set(string(value.Host))
		state.Set(string(value.State))
		source.Set(value.Source)
	})
	ui.Row().Style(line, s.Wrap(true)).Children(func() {
		if len(spaces) > 1 {
			ui.SelectNamed(workspace, spaces, func(value string) string {
				if value == "" {
					return "全部工作区"
				}
				return value
			}).Label("实际工作区").Key("surface-workspace").Style(s.MaxWidth(230)).OnChange(update)
		}
		ui.SelectNamed(host, hosts, func(value string) string {
			if value == "" {
				return "全部宿主"
			}
			return hostNames([]p.Host{p.Host(value)})
		}).Label("宿主筛选").Key("surface-host").OnChange(update)
		ui.SelectNamed(state, []string{"", "installed", "original", "attention", "disabled", "candidate"}, func(value string) string {
			return surfaceStatuses[readmodel.SurfaceState(value)]
		}).Label("调用面状态").Key("surface-state").OnChange(update)
		ui.TextInput(source).Placeholder("来源").OnSubmit(update).Label("来源筛选").Key("surface-source").Style(s.Width(112))
		ui.Show(func() bool { return a.Model().Filter != (readmodel.SurfaceFilter{}) }, func() {
			ui.Button("清除筛选").Key("surface-clear").OnClick(func() { a.FilterSurface(readmodel.SurfaceFilter{}) })
		})
	})
}

func surfaceDialog(a *app.App) {
	ui.Show(func() bool { return a.Model().SurfaceView != nil }, func() {
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(value, _ bool) {
			if !value {
				a.CloseSurface()
			}
		})
		ui.Dialog(open, func(panel ui.Element) {
			panel.Key("surface-panel").Label("使用位置与会话核对").
				Style(s.Width(700), s.MaxWidth(s.Percent(100)), s.Height(565), s.MaxHeight(s.Percent(100)), s.Background(s.Palette.Surface))
			ui.Dynamic(func() { surfaceContent(a, a.Model()) })
		})
	})
}

func surfaceContent(a *app.App, m app.SkillReadModel) {
	view := m.SurfaceView
	if view == nil {
		return
	}
	title := "使用位置"
	if view.Location != nil {
		title = "核对新会话"
	} else if view.RowID == "" {
		title = "技能索引"
	}
	ui.Row().Style(line).Children(func() {
		ui.Text(title).Style(s.FontSize(19), s.FontWeight(s.Semibold), s.Grow(1))
		if view.Location != nil {
			ui.Button("返回使用位置").Key("surface-back").OnClick(a.CloseSurfaceReview)
		}
		ui.Button("关闭").Key("surface-close").OnClick(a.CloseSurface)
	})
	ui.ScrollView().Style(s.Grow(1), s.Basis(0), s.Gap(12), s.Padding(2, 4, 12), s.BreakAll(true)).Children(func() {
		if m.Loading {
			loading()
			return
		}
		if view.Location != nil {
			sessionContent(a, view)
			return
		}
		ui.Button("只读重查").Key("surface-refresh").OnClick(a.Rescan)
		if m.Blocked != nil {
			readable(m.Blocked.Error())
		}
		report := m.Surface(view.RowID)
		if view.RowID == "" {
			for _, host := range m.Inventory.Hosts {
				surfaceHost(host)
			}
			for _, problem := range m.Inventory.Issues {
				readable(problem.Path + "　" + problem.Reason)
			}
			for _, index := range m.Inventory.Indexes {
				if !slices.ContainsFunc(m.Inventory.Locations, func(loc readmodel.SurfaceLocation) bool {
					return loc.RowID != "" && slices.Contains(loc.BodyPaths(), index.Path)
				}) {
					surfaceIndexRow(index, "未归因索引行")
				}
			}
			requestEvidence(a, view.Request)
		} else if len(report.Locations) == 0 {
			ui.Text("仅源码 · 未安装").Style(muted)
		}
		for _, loc := range report.Locations {
			surfaceLocation(a, view.RowID, loc)
		}
		if view.RowID != "" {
			for _, row := range report.Indexes {
				surfaceIndexRow(row, "索引行")
			}
		}
	})
}

func surfaceHost(host readmodel.SurfaceHost) {
	ui.Column().Style(card, s.Padding(12), s.Gap(6)).Children(func() {
		ui.Text(hostNames([]p.Host{host.Profile.Host})).Style(s.FontWeight(s.Semibold))
		readable("专属根　" + host.Profile.Root)
		if host.Program != "" {
			readable("程序　" + host.Program)
		}
		for _, problem := range []p.Issue{host.ProgramIssue, host.RootIssue} {
			if problem.Reason != "" {
				readable(problem.Path + "　" + problem.Reason)
			}
		}
		readable("索引位置　" + host.Path)
		readable("所选模式　" + indexMode(host.SelectedMode) + "　实际模式　" + indexMode(host.ActualMode))
		readable("索引条数　" + estimate(host.RowCount) + "　首轮 token　" + estimate(host.StartupTokens) +
			"　按需 token　" + estimate(host.OnDemandTokens))
		if host.CommandPath != "" {
			readable("查询命令 · " + verification(host.Command) + "　" + host.CommandPath)
		}
		if projection.SuggestCLI(host.IndexHealth) {
			ui.Text("静态表超过 50 条。可考虑 CLI Top-5。").Style(muted)
		}
		for _, problem := range host.Issues {
			readable(problem.Path + "　" + problem.Reason)
		}
		for _, table := range host.Tables {
			if table.Issue != nil {
				readable(table.Issue.Path + "　" + table.Issue.Reason)
			}
		}
		if path := host.Rule.Target.RulePath; path != "" {
			readable("个人规则 · " + verification(host.Rule.Rule) + "　" + path)
			readable(host.Rule.Target.Guidance)
			for _, issue := range host.Rule.Issues {
				readable(issue.Path + "　" + issue.Reason)
			}
		}
	})
}

func surfaceIndexRow(row readmodel.SurfaceIndexRow, label string) {
	readable(label + " · " + hostNames([]p.Host{row.Host}) + " · " + indexMode(row.Mode) + "　" + row.Table)
	readable("索引目标　" + row.Path)
}

func surfaceLocation(a *app.App, row p.RowID, loc readmodel.SurfaceLocation) {
	ui.Column().Style(card, s.Padding(12), s.Gap(6)).Children(func() {
		if loc.Scope.Host == "" {
			readable("原件　" + loc.Path())
			if loc.Scope.Workspace != "" {
				readable("工作区　" + string(loc.Scope.Workspace))
			}
		} else {
			ui.Text(hostNames([]p.Host{loc.Scope.Host}) + " · " + surfaceStatuses[loc.State()]).Style(s.FontWeight(s.Semibold))
			if loc.Scope.Workspace != "" {
				readable("工作区　" + string(loc.Scope.Workspace))
			} else if loc.Entry.Workspace == "" {
				ui.Text("个人").Style(muted)
			}
			readable("入口　" + loc.Path())
			readable("登记档位　" + levelName(loc.Expected) + "　实际档位　" + levelName(loc.Actual))
		}
		if loc.Entry.Dir != "" {
			readable("实际目录　" + string(loc.Entry.Dir))
		}
		if loc.Anchor != "" {
			readable("登记原件　" + string(loc.Anchor))
		}
		for _, alias := range loc.Entry.Aliases {
			readable("别名　" + alias)
		}
		for _, resource := range loc.Resources {
			readable("资源　" + resource)
		}
		if loc.Readback.Entry != p.Unchecked {
			readable("正文与入口 · " + verification(loc.Readback.Entry))
		}
		if path := loc.Readback.Target.Path; path != "" && path != loc.Path() {
			readable("本机配置　" + path)
		}
		if path := loc.Readback.Target.IndexPath; path != "" {
			readable("索引 · " + verification(loc.Readback.Index) + "　" + path)
		}
		if path := loc.Readback.Target.RulePath; path != "" {
			readable("规则 · " + verification(loc.Readback.Rule) + "　" + path)
		}
		for _, reader := range loc.Readers {
			name := hostNames([]p.Host{reader.Scope.Host})
			if reader.Candidate == nil {
				readable("已知读者　" + name)
			} else {
				readable("版本候选　" + name + " · " + reader.Candidate.Runtime + " " + reader.Candidate.Version)
			}
		}
		if len(loc.Readers) > 0 {
			for _, host := range []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity} {
				if !slices.ContainsFunc(loc.Readers, func(r p.Reach) bool { return r.Scope.Host == host }) {
					readable("此位置的读者未核实　" + hostNames([]p.Host{host}))
				}
			}
		}
		for _, problem := range append(slices.Clone(loc.Readback.Issues), loc.Conflicts...) {
			readable(problem.Path + "　" + problem.Reason)
		}
		if loc.Limit != "" {
			readable(loc.Limit)
		}
		if loc.Scope.Host != "" && loc.RowID != "" {
			ui.Button("核对新会话").Key("surface-review:" + string(loc.Scope.Host) + ":" + loc.Path()).OnClick(func() {
				a.OpenSurfaceReview(row, loc.Scope, loc.Path())
			})
		}
	})
}

func sessionContent(a *app.App, view *app.SurfaceSelection) {
	loc := view.Location
	readable(hostNames([]p.Host{loc.Scope.Host}) + " · " + runtime.GOOS)
	if loc.Scope.Workspace == "" {
		readable("个人")
	} else {
		readable("工作区　" + string(loc.Scope.Workspace))
	}
	readable("目标　" + loc.Path())
	mode := indexMode(loc.Mode)
	if loc.ModeKnown && loc.Mode == "" {
		mode = "无该索引"
	}
	readable("实际档位　" + levelName(loc.Actual) + "　实际索引模式　" + mode)
	if loc.Command != "" {
		readable("原生点名　" + loc.Command)
	}
	if loc.Limit != "" {
		readable(loc.Limit)
	}
	readable("用三个独立新会话分别核对。首轮只给中性请求并检查正对照。按需只给业务描述并核对检索、正文和独有资源。点名沿原生轨迹核对实际路径和资源。")
	runtimeForm := ui.NewSignal(view.Session.Form)
	version := ui.NewSignal(view.Session.Version)
	result := ui.NewSignal("")
	ui.Row().Style(line, s.Wrap(true)).Children(func() {
		ui.TextInput(version).Placeholder("宿主版本").Label("宿主版本").Key("surface-version").Style(s.Width(128))
		ui.TextInput(runtimeForm).Placeholder("运行形态").Label("运行形态").Key("surface-form").Style(s.Width(128))
		ui.Button("选择证据索引…").Key("surface-evidence").OnClick(func() {
			chooseSurfaceFile("选择会话证据索引", func(path string) {
				a.SelectSessionRuntime(readmodel.SessionRuntime{Platform: runtime.GOOS, Version: version.Peek(), Form: runtimeForm.Peek()})
				a.ReadSessionEvidence(path)
			})
		})
		ui.Button("复制证据模板").Key("surface-evidence-template").OnClick(func() {
			var entries []p.SessionObservation
			for _, cell := range view.Session.Cells {
				entries = append(entries, p.SessionObservation{
					Scope: loc.Scope, Dir: loc.SessionDirectory(), DirectoryID: loc.Entry.DirectoryID, MarkdownID: loc.Entry.MarkdownID,
					Platform: runtime.GOOS, Version: version.Peek(), RuntimeForm: runtimeForm.Peek(), Level: loc.Actual,
					ActualMode: loc.Mode, Dimension: cell.Dimension, TargetPath: loc.Path(),
				})
			}
			data, err := json.MarshalIndent(entries, "", "  ")
			if err == nil {
				err = mygo.Clipboard.Write(transfer.TextData(string(data)))
			}
			if err != nil {
				result.Set("无法复制证据模板。请检查剪贴板后重试。")
				return
			}
			result.Set("已复制。核对实际轨迹后补入证据位置和结果。")
		})
	})
	ui.Show(func() bool { return result.Get() != "" }, func() {
		ui.Text(result).Role(ui.RoleStatus).Style(muted)
	})
	if view.EvidenceError != nil {
		readable(view.EvidenceError.Error())
	}
	names := map[p.SessionDimension]string{p.FirstRoundVisible: "首轮可见", p.OnDemandFound: "按需找到", p.NativeInvoked: "点名调用"}
	for _, cell := range view.Session.Cells {
		ui.Column().Style(card, s.Padding(10), s.Gap(4)).Children(func() {
			readable(names[cell.Dimension] + "　" + observation(cell.Result) + "　期望　" + observation(cell.Expected))
			if cell.Reason != "" {
				readable(cell.Reason)
			}
			if cell.Result != p.SessionUnknown && cell.Expected != p.SessionUnknown && cell.Result != cell.Expected {
				readable("结果与登记档位的期望有偏差。")
			}
			for _, sample := range cell.Evidence {
				readable(sample.Alias + " · " + sample.At.Format("2006-01-02 15:04:05 MST") + " · " + observation(sample.Result))
				for _, path := range []string{sample.EvidencePath, string(sample.ObservedPath), sample.IndexPath, sample.ResourcePath, sample.ControlPath} {
					if path != "" {
						readable(path)
					}
				}
				if sample.Issue != "" {
					readable(sample.Issue)
				}
				readable(sample.Reason)
			}
		})
	}
	if loc.Scope.Host == p.Antigravity && loc.Scope.Workspace == "" {
		requestEvidence(a, view.Request)
	}
}

func chooseSurfaceFile(title string, read func(string)) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: mygo.FocusedWindow(), Title: title})
	if err == nil && len(paths) > 0 {
		read(paths[0])
	}
}

func requestEvidence(a *app.App, evidence *projection.RequestEvidence) {
	ui.Button("选择 Antigravity 原生请求…").Key("surface-request").OnClick(func() {
		chooseSurfaceFile("选择 Antigravity 原生请求", a.ReadAntigravityRequest)
	})
	if evidence == nil {
		return
	}
	requested := "Unknown"
	if evidence.RequestedAt != nil {
		requested = evidence.RequestedAt.Format("2006-01-02 15:04:05 MST")
	}
	status := map[projection.RequestIndexStatus]string{
		projection.RequestIndexIncluded: "已进入", projection.RequestIndexTrimmed: "已裁剪", projection.RequestIndexNotListed: "未列出",
	}[evidence.IndexStatus]
	if status == "" {
		status = "Unknown"
	}
	readable("最近完整请求　" + requested)
	readable("短指引进入　" + observation(evidence.RulePresent) + "　普通索引　" + status)
	readable(evidence.Source)
	if evidence.Issue != nil {
		readable(evidence.Issue.Path + "　" + evidence.Issue.Reason)
	}
}

func observation(result p.SessionResult) string {
	switch result {
	case p.SessionYes:
		return "是"
	case p.SessionNo:
		return "否"
	default:
		return "Unknown"
	}
}

func estimate(value *int) string {
	if value == nil {
		return "Unknown"
	}
	return fmt.Sprint(*value)
}

func indexMode(mode p.IndexMode) string {
	switch mode {
	case p.IndexCatalog:
		return "静态表"
	case p.IndexCLITop5:
		return "CLI Top-5"
	default:
		return "Unknown"
	}
}

func levelName(level p.ExposureLevel) string {
	if level == p.Disabled {
		return "停用"
	}
	if label := levelNames[level]; label != "" {
		return label
	}
	return "Unknown"
}

func verification(value p.Verification) string {
	switch value {
	case p.Verified:
		return "已核实"
	case p.NotApplicable:
		return "不适用"
	case p.VerificationFailed:
		return "待处理"
	default:
		return "Unknown"
	}
}
