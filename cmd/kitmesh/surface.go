package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func surfaceDialog(a *app.App) {
	ui.Show(func() bool { return a.Model().Inspection != nil }, func() {
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(on, _ bool) {
			if !on {
				a.CloseInspection()
			}
		})
		ui.DialogBase(open, func(back, panel ui.Element) {
			size := ui.Current().Size()
			back.Style(s.Dynamic(func() s.Attr { return s.Padding(min(float32(52), max(float32(0), size.Get().Height-560)), 0, 0) }), s.Background(s.RGBA(0, 0, 0, 0.16)))
			m := ui.Untrack(a.Model)
			v := m.Inspection
			if v.Row.RowID == "" && v.Report.Scope == (p.SurfaceScope{}) {
				indexPanel(a, panel)
				return
			}
			panel.Focusable().AutoFocus().FocusRing(false).Label("使用检查").Style(transition(uimotion.Dialog), s.Width(620), s.Height(560), s.MaxHeight(s.Percent(100)), s.Padding(20), s.Gap(12), s.Radius(24), s.Background(s.Palette.Background), s.FontSize(11))
			row := v.Row
			host := ui.NewSignal(string(v.Report.Scope.Host))
			workspace := ui.NewSignal(string(row.Workspace))
			inspect := func() {
				a.InspectSkill(row, p.SurfaceScope{Host: p.Host(host.Peek()), Workspace: p.CanonicalPath(workspace.Peek())})
			}
			loading := func() bool { v := a.Model().Inspection; return v != nil && (v.Loading || v.ReadingRequest) }
			busy := waiting(loading)
			announceStart(busy.Get, "正在只读核实入口")
			ui.Row().Style(line, s.Gap(8), s.Height(26)).Children(func() {
				title := ui.NewSignal(row.Name)
				ui.Watch(func() *app.Inspection { return a.Model().Inspection }, func(v, _ *app.Inspection) {
					if v != nil && !v.Loading && v.Detail.Name != "" {
						title.Set(v.Detail.Name)
					}
				})
				ui.Text(title).Style(s.FontSize(18), s.FontWeight(s.Bold), s.MaxLines(1), s.NoShrink(false))
				ui.Text("使用检查").Style(muted, s.FontSize(10))
				ui.Box().Style(s.Grow(1))
				ui.Show(busy, func() { uimotion.SpinnerIcon(15, "正在只读核实入口"); ui.Text("正在读取…").Style(muted) })
				ui.ButtonBase().Label("重查").Disabled(loading).OnClick(inspect).Style(s.Height(26), s.Radius(7), s.Background(inset()), s.Padding(0, 11), s.Gap(6), s.FontSize(13), s.Hover(s.Background(s.Palette.SurfaceHover))).Children(func() { symbol("rotate-cw", 15).Style(s.TextColor(controlText())); ui.Text("重查") })
				pill("关闭", false).Style(s.FontSize(13)).OnClick(a.CloseInspection)
			})
			options := []string{""}
			names := map[string]int{}
			for _, root := range slices.Sorted(maps.Keys(m.Catalog.Projects)) {
				options = append(options, string(root))
				names[filepath.Base(string(root))]++
			}
			scopeName := func(path string) string {
				if path == "" {
					return "仅个人范围"
				}
				name := filepath.Base(path)
				if names[name] > 1 {
					return path
				}
				return name
			}
			ui.Row().Style(line, s.Gap(7), s.Height(20)).Children(func() {
				picker := s.Of(s.MinWidth(0), s.Height(20), s.Padding(0, 9), s.FontSize(11), s.Background(inset()), s.Radius(5), s.BorderWidth(0))
				ui.Text("AI 宿主")
				ui.SelectNamed(host, []string{string(p.Claude), string(p.Codex), string(p.Antigravity), string(p.Pi)}, func(v string) string { return hostNames([]p.Host{p.Host(v)}) }).Label("选择 AI 宿主").Style(picker, s.Width(110)).OnChange(inspect)
				ui.Text("检查范围")
				ui.SelectNamed(workspace, options, scopeName).Label("选择检查范围").Tooltip(func() string {
					if workspace.Get() == "" {
						return "仅个人范围"
					}
					return workspace.Get()
				}).Style(picker, s.MinWidth(126), s.MaxWidth(290)).OnChange(inspect)
			})
			expanded := ui.NewSignal(false)
			ui.ScrollView().Style(s.Grow(1), s.Gap(12), s.BreakAll(true)).Children(func() {
				ui.DynamicOn(func() *app.Inspection { return a.Model().Inspection }, func(v *app.Inspection) {
					if v == nil {
						return
					}
					if v.Loading {
						surfacePlaceholder()
						return
					}
					lost := v.SelectedResidue()
					if v.Detail.Problem != "" {
						ui.Text(v.Detail.Problem).Role(ui.RoleAlert).Selectable()
						if lost == nil {
							return
						}
					} else {
						surfaceSummary(v.Detail, v.Report.Scope, slices.Contains(ui.Untrack(a.Model).InstalledHosts, v.Report.Scope.Host))
					}
					ui.Column().Style(card, s.Padding(11, 12)).Children(func() {
						title := func() string {
							if expanded.Get() {
								return "收起技术详情"
							}
							return "查看技术详情"
						}
						ui.ButtonBase().Label(title).Expanded(expanded).OnClick(func() { expanded.Set(!expanded.Peek()) }).Style(line, s.Gap(6), s.Height(16), s.Width(s.Fill)).Children(func() {
							ui.Show(expanded, func() { symbol("chevron-down", 10) }, func() { symbol("chevron-right", 10) })
							ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium))
							ui.Box().Style(s.Grow(1))
							ui.Text("路径、软链接、宿主观测与依据").Style(muted, s.FontSize(10))
						})
						// 形态只解释本次请求。折叠保留选择，换记录或重查后重置。
						form := ui.NewSignal(v.AntigravityRuntime)
						ui.Show(expanded, func() { surfaceFacts(a, v, lost, form) })
					})
				})
			})
		})
	})
}

// 立即占住结果区，不保留上一次的证据或复制动作。等待提示仍由 waiting 计时。
func surfacePlaceholder() {
	bar := func(width float32) {
		ui.Box().Style(s.Width(width), s.Height(9), s.Radius(4), s.Background(s.Palette.Border))
	}
	ui.Column().Style(card, s.Padding(13), s.Gap(11)).Children(func() {
		ui.Column().Style(s.Height(36), s.Gap(8), s.Padding(4, 32)).Children(func() { bar(180); bar(290) })
		ui.Column().Style(s.Height(52), s.Padding(12), s.Gap(9), s.Background(inset()), s.Radius(8)).Children(func() { bar(112); bar(225) })
	})
	ui.Column().Style(card, s.Padding(3, 13)).Children(func() {
		for i, label := range []string{"生效范围", "当前用法", "当前状态"} {
			if i > 0 {
				hairline()
			}
			ui.Row().Style(line, s.MinHeight(31)).Children(func() {
				ui.Text(label).Style(s.FontSize(10))
				ui.Box().Style(s.Grow(1))
				bar(130)
			})
		}
	})
	ui.Row().Style(card, line, s.Padding(11, 12)).Children(func() {
		ui.Text("技术详情").Style(muted, s.FontSize(13))
	})
}

func inspectionReason(reason string) string {
	for _, action := range []string{"重新扫描。", "重新检测。"} {
		if cause, ok := strings.CutSuffix(reason, action); ok {
			return cause + "点「重查」。"
		}
	}
	return reason
}

// listed 表示主列表已有该宿主。重查不更新主列表，未列出时须先重新扫描。
func surfaceSummary(d readmodel.SurfaceDetail, scope p.SurfaceScope, listed bool) {
	host := hostNames([]p.Host{scope.Host})
	area, scopeText := "个人范围", "个人（全部项目通用）"
	if scope.Workspace != "" {
		area = "项目「" + filepath.Base(string(scope.Workspace)) + "」"
		scopeText = "仅" + area
	}
	headline := "尚未安装到 " + host
	hint := "在" + area + "没有找到这个技能，可关闭弹窗回主列表开启该 AI"
	if !listed {
		hint = "在" + area + "没有找到这个技能。主列表还没有 " + host + "，请关闭弹窗，在菜单「KitMesh」选「重新扫描」，再回主列表开启该 AI"
	}
	status := "未安装（当前范围无入口）"
	icon := "−"
	switch d.Status {
	case readmodel.SurfaceUnverified:
		headline = "检查受阻，暂时无法确认是否可用"
		hint = "部分路径未核实，请检查下方入口后重查。"
		status = "未知（部分路径未核实）"
		icon = "?"
		// 没有入口但读不到它读取的位置时，不能断定未安装。
		if d.EntryUnread {
			headline = "读不到技能位置，无法确认是否已安装"
			hint = "请先按下方提示处理，再点「重查」。"
			status = "未知（读不到技能位置）"
		}
	case readmodel.SurfaceConflict:
		headline = "检测到同名入口，可能读错版本"
		hint = "请在技术详情中核对实际读取位置。"
		status = "待核对（同名入口）"
		icon = "!"
	case readmodel.SurfacePresent:
		headline = "在 " + host + " 中找到入口"
		hint = "会话加载情况未知，请新开会话核对实际读取位置。"
		status = "已找到入口（会话未核实）"
		icon = "✓"
		if d.Command == "" {
			headline += "，但技能名称未核实"
			hint = "暂无法生成可直接复制的调用命令，请先核对真实技能名"
			icon = "!"
		}
	case readmodel.SurfaceMissing:
		if scope.Workspace != "" && listed {
			hint = "在" + area + "未找到该宿主的入口，请核对项目路径。"
		}
	case readmodel.SurfaceDisabled:
		headline, hint, status, icon = disabledSummary(d, host)
	}
	// 宿主受限时原因直接列在摘要下方，提示先处理它再重查。没有入口按受限写，已有入口保留找到的事实。
	if b := d.Blocked; b != nil {
		switch d.Status {
		case readmodel.SurfaceMissing:
			headline = host + " 受限，暂时无法使用"
			hint = "在" + area + "没有找到这个技能。请按下方提示处理后点「重查」。"
			status = "受限（当前范围无入口）"
			icon = "!"
		case readmodel.SurfacePresent:
			hint = "请先按下方提示处理，再点「重查」。"
			if d.Command == "" {
				hint = "技能名称未核实。" + hint
			}
			status = "已找到入口，" + host + " 受限"
		case readmodel.SurfaceUnverified:
			hint = "请先按下方提示处理，再点「重查」。"
			if !d.EntryUnread && slices.ContainsFunc(d.Gaps, func(path string) bool { return path != b.Path }) {
				hint = "请先按下方提示处理受限原因，再检查未核实的路径，然后点「重查」。"
			}
			status += "，" + host + " 受限"
			if slices.ContainsFunc(d.Entries, func(e p.Installation) bool { return slices.Contains(e.Hosts, scope.Host) }) {
				status = "已找到入口（部分路径未核实），" + host + " 受限"
			}
		case readmodel.SurfaceConflict:
			hint = "请先按下方提示处理受限原因，再在技术详情中核对实际读取位置。"
			status += "，" + host + " 受限"
		}
	}
	// 未核实时同名入口不改状态，只补一句提示，避免被读不到或受限盖住。
	if d.Status == readmodel.SurfaceUnverified && len(d.Conflicts) > 0 {
		hint += "检测到同名入口，请在技术详情中核对。"
	}
	stopped := false
	if u := d.Host.ProjectUse; u != nil && (u.Expected() == p.Disabled || u.Level == p.Disabled) {
		stopped = true
		title, note, state, mark := projectStopSummary(*u, host)
		// 受限、同名和未核实的说明接在停用后面；只是找到入口时由停用说明取代。
		if d.Status != readmodel.SurfacePresent || d.Blocked != nil {
			if !strings.HasSuffix(note, hint) {
				note += hint
			}
			state += "；" + status
		}
		headline, hint, status, icon = title, note, state, mark
	}
	ui.Column().Style(card, s.Padding(13), s.Gap(11)).Children(func() {
		ui.Row().Style(s.Gap(12)).Children(func() {
			ui.Text(icon).Style(s.AlignSelf(s.Start), s.Width(20), s.Height(20), s.TextAlign(s.Center), s.Background(s.Palette.TextMuted), s.TextColor(s.Palette.Background), s.Radius(10), s.FontSize(15))
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Basis(0)).Children(func() {
				ui.Text(headline).Style(s.FontSize(15), s.FontWeight(s.Semibold)).Selectable()
				ui.Text(hint).Style(s.FontSize(10)).Selectable()
			})
		})
		if stopped || d.Status == readmodel.SurfaceDisabled || d.Status == readmodel.SurfaceMissing {
			return
		}
		ui.Row().Style(line, s.Padding(7, 12), s.Height(52), s.Background(inset()), s.Radius(8)).Children(func() {
			command, note := d.Command, "仅复制命令。请在 "+host+" 新对话里核对实际调用。"
			if command == "" {
				command = "命令格式  " + d.Format
				note = "实际名称未核实，请先核对真实技能名，再按此格式输入"
			}
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(3)).Children(func() {
				ui.Text(command).Style(s.Font("Menlo, PingFang SC, monospace"), s.FontSize(14), s.FontWeight(s.Semibold)).Selectable()
				ui.Text(note).Style(s.FontSize(10)).Selectable()
			})
			if d.Command != "" {
				surfaceCopy("复制命令", command)
			}
		})
	})
	// 同一路径只出一张卡：受限与读取问题的原因都保留，未核实路径已有卡时不再重复。
	type issueCard struct {
		path    string
		reasons []string
	}
	var cards []issueCard
	add := func(issue p.Issue) {
		i := slices.IndexFunc(cards, func(c issueCard) bool { return c.path == issue.Path })
		if i < 0 {
			cards = append(cards, issueCard{path: issue.Path})
			i = len(cards) - 1
		}
		issue.Reason = inspectionReason(issue.Reason)
		if !slices.Contains(cards[i].reasons, issue.Reason) {
			cards[i].reasons = append(cards[i].reasons, issue.Reason)
		}
	}
	if b := d.Blocked; b != nil {
		add(b.Issue)
	}
	if d.Status == readmodel.SurfaceDisabled {
		for _, issue := range disabledPlaces(d, host) {
			add(issue)
		}
	}
	if stopped && d.Host.ProjectUse.Level == p.Unselected {
		add(d.Host.ProjectUse.Gap)
	}
	for _, issue := range d.Unread {
		add(issue)
	}
	for _, path := range d.Gaps {
		if !slices.ContainsFunc(cards, func(c issueCard) bool { return c.path == path }) {
			add(p.Issue{Path: path, Reason: "入口未核实。请检查目录和软链接后重查。"})
		}
	}
	for _, c := range cards {
		ui.Column().Style(card, s.Padding(12)).Children(func() {
			for _, reason := range c.reasons {
				ui.Text(reason).Selectable()
			}
			surfacePath(c.path)
		})
	}
	usage := map[p.ExposureLevel]string{p.Unselected: "未设置（默认由宿主自动加载）", p.Direct: "常驻自动（每次对话自动加载）", p.Indexed: "按需搜索（AI 需要时自动查找）", p.ManualOnly: "仅手动（输入命令才触发）", p.Disabled: "已停用"}[d.Host.Expected]
	ui.Column().Style(card, s.Padding(3, 13)).Children(func() {
		rows := [][2]string{{"生效范围", scopeText}}
		if scope.Workspace == "" {
			rows = append(rows, [2]string{"当前用法", usage})
		}
		rows = append(rows, [2]string{"当前状态", status})
		for i, item := range rows {
			if i > 0 {
				hairline()
			}
			ui.Row().Style(line, s.MinHeight(31)).Children(func() {
				ui.Text(item[0]).Style(s.FontSize(10))
				ui.Box().Style(s.Grow(1))
				ui.Text(item[1]).Style(s.FontSize(12), s.FontWeight(s.Medium), s.When(item[0] == "当前状态", s.TextColor(s.Palette.TextMuted))).Selectable()
			})
		}
		if u := d.Host.ProjectUse; u != nil {
			source, expected, actual := projectUsage(*u)
			hairline()
			ui.Column().Style(s.Padding(7, 0), s.Gap(5)).Children(func() {
				ui.Text(source + "用法：" + expected).Selectable()
				projectConfigText(*u, "实际配置："+actual)
			})
		} else if scope.Workspace != "" {
			hairline()
			projectConfigText(readmodel.ProjectUse{}, "实际配置：未知（所选目标缺少配置证据）")
		}
	})
}

// projectStopSummary 按登记和实际档位写项目停用。两者不一致时不断言已停用。
func projectStopSummary(u readmodel.ProjectUse, host string) (headline, hint, status, icon string) {
	switch {
	case u.Expected() != p.Disabled:
		return "实际配置已停用，" + host + " 当前不会加载", "登记与实际配置不一致。请回主列表重新选择用法。", "登记与实际配置不一致", "!"
	case u.Level == p.Unselected:
		return "无法确认是否已在 " + host + " 停用", "登记为停用，但读不到实际配置。请先按下方提示处理，再点「重查」。", "未知（读不到实际配置）", "?"
	case u.Level != p.Disabled:
		return "登记为停用，但 " + host + " 仍可能读取", "登记与实际配置不一致。请回主列表重新选择用法。", "登记与实际配置不一致", "!"
	}
	return "已在 " + host + " 停用", "项目文件仍保留，需要时可回主列表重新启用。", "已停用", "−"
}

// disabledSummary 写停用后的摘要。标题只写最要紧的一项，说明和状态列全。
func disabledSummary(d readmodel.SurfaceDetail, host string) (headline, hint, status, icon string) {
	h := d.Withdrawn
	var facts, notes []string
	if h.Entry != "" || h.Rule != "" || len(h.Rows) > 0 {
		facts = append(facts, "仍有残留")
		notes = append(notes, "KitMesh 的内容没有全部撤回。")
	}
	if len(d.Readable) > 0 {
		facts = append(facts, "仍可读到这个技能")
		notes = append(notes, host+" 还能从其他位置读到它。")
	}
	if len(d.Conflicts)+len(d.SameNameHints) > 0 {
		facts = append(facts, "仍可读到同名技能")
		notes = append(notes, host+" 还能读到同名技能。")
	}
	if d.EntryUnread {
		facts = append(facts, "部分位置无法确认")
		notes = append(notes, "有位置读不到，不能确认是否已全部撤回。")
	}
	headline, icon = "已在 "+host+" 停用", "−"
	if len(facts) == 0 {
		hint = "KitMesh 的入口已撤回。需要时可关闭弹窗，回主列表重新启用。"
		status = "已停用（入口已撤回）"
		if d.Blocked != nil {
			hint = "KitMesh 的入口已撤回。要重新启用，请先按下方提示处理，再点「重查」。"
		}
	} else {
		headline += "，但" + facts[0]
		hint = strings.Join(notes, "") + "请按下方提示处理，再点「重查」。"
		status = "已停用（" + strings.Join(facts, "、") + "）"
		icon = "!"
	}
	if d.Blocked != nil {
		status += "，" + host + " 受限"
	}
	return headline, hint, status, icon
}

// disabledPlaces 列出停用后的残留和仍可读的位置，以及各自的下一步。
func disabledPlaces(d readmodel.SurfaceDetail, host string) []p.Issue {
	h := d.Withdrawn
	var out []p.Issue
	if h.Entry != "" {
		out = append(out, p.Issue{Path: h.Entry, Reason: "KitMesh 的入口仍在这里。请移走这个目录，再点「重查」。"})
	}
	for _, row := range h.Rows {
		out = append(out, p.Issue{Path: row.File, Reason: fmt.Sprintf("索引里仍有这条记录：第 %d 条，路径 %s。请删除这条记录，再点「重查」。", row.Row, row.Path)})
	}
	if h.Rule != "" {
		out = append(out, p.Issue{Path: h.Rule, Reason: "KitMesh 的短指引仍在这里。请删除 KitMesh 标记及其中的指引，再点「重查」。"})
	}
	for _, e := range d.Readable {
		reason := host + " 仍会读取这里。不需要时请移走这个入口，再点「重查」。"
		others := slices.DeleteFunc(slices.Clone(e.Hosts), func(h p.Host) bool { return h == d.Host.Host })
		if len(others) > 0 {
			reason = host + " 仍会读取这里。" + hostNames(others) + " 也从这里读取，移走会影响它们。确认都不需要后再移走这个入口，然后点「重查」。"
		}
		if e.AsFound == string(d.Original) {
			reason = "这里是技能原件，" + host + " 仍会读取这里。移走原件会影响其他 AI，请先确认不再需要。"
		}
		out = append(out, p.Issue{Path: e.AsFound, Reason: reason})
	}
	for _, e := range slices.Concat(d.Conflicts, d.SameNameHints) {
		out = append(out, p.Issue{Path: e.AsFound, Reason: host + " 仍会读取这里的同名技能。请核对是否需要保留。"})
	}
	return out
}

func surfaceCopy(label, value string) {
	ctx := ui.Current()
	pill(label, false).OnClick(func() { ctx.WriteClipboard(value); ctx.Announce("已复制") })
}

// 项目范围未检测到程序时没有路径，不渲染空行和复制动作。
func surfacePath(path string) {
	if path == "" {
		return
	}
	ui.Row().Style(line).Children(func() {
		ui.Text(path).Style(s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
		surfaceCopy("复制路径", path)
	})
}
