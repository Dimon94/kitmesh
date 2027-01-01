package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func surfaceFacts(a *app.App, v *app.Inspection, lost *readmodel.SurfacePath, form *ui.Signal[string]) {
	d := v.Detail
	ui.Column().Style(s.Gap(7), s.Padding(10, 0, 0), s.NoShrink(true)).Children(func() {
		hairline()
		heading := func(text string) { ui.Text(text).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.Margin(6, 0, 0)) }
		if lost != nil {
			heading("失联原件")
			surfacePath(filepath.Join(string(lost.Location.Dir), "SKILL.md"))
			for _, h := range lost.Residue {
				residueFacts(h)
			}
			ui.Text("仅列出本次检查结果，不能据此解除登记。").Style(muted)
			if d.Problem != "" {
				return
			}
		}
		heading("检查依据")
		for _, issue := range d.Unread {
			if issue.RawErr != "" {
				ui.Text("原文").Style(muted)
				ui.Text(issue.RawErr).Selectable()
			}
		}
		if b := d.Blocked; b != nil {
			ui.Text(inspectionReason(b.Reason)).Selectable()
			surfacePath(b.Path)
		} else {
			ui.Text("宿主版本未知，请在宿主中核对版本。")
		}
		if d.Host.Support.Limit != "" {
			ui.Text(d.Host.Support.Limit).Selectable()
		}
		if b := d.Host.Readback; b != nil {
			for _, issue := range b.Issues {
				ui.Text(issue.Detail()).Selectable()
				surfacePath(issue.Path)
			}
			state := map[p.Verification]string{p.Verified: "已核实", p.NotApplicable: "不适用", p.VerificationFailed: "未通过", p.Unchecked: "未知"}
			ui.Text("入口 " + state[b.Entry] + "　索引 " + state[b.Index] + "　规则 " + state[b.Rule]).Selectable()
		} else if u := d.Host.ProjectUse; u != nil {
			if u.Gap.Path != "" {
				ui.Text(projectGapDetail(u.Gap)).Selectable()
				surfacePath(u.Gap.Path)
			}
		} else if d.Withdrawn != nil {
			residueFacts(*d.Withdrawn)
		} else if v.Report.Scope.Workspace == "" {
			ui.Text("磁盘收录未知。没有该目标的索引读回。")
		}
		observation := func(label, expected, actual, check string) {
			ui.Row().Style(line).Children(func() {
				for i, text := range []string{label, expected, actual, check} {
					ui.Text(text).Style(s.Width([]int{80, 60, 80, 235}[i]), s.When(i == 3, s.TextColor(s.Palette.TextMuted))).Selectable()
				}
			})
		}
		hairline()
		observation("宿主观测", "期望", "实际", "复核方式")
		cells := d.Host.Cells
		if len(cells) == 0 {
			ui.Text("未知。所选范围没有对应目标，请核对入口后重查。")
		}
		for _, c := range cells {
			label := map[p.Dimension]string{p.FirstTurn: "首请求注入", p.OnDemand: "索引发现", p.Explicit: "原生点名"}[c.Dimension]
			check := map[p.Dimension]string{p.FirstTurn: "新会话看首请求", p.OnDemand: "不点名的业务任务", p.Explicit: "只输入点名命令"}[c.Dimension]
			if d.Command == "" && c.Dimension == p.Explicit {
				check = "先核实技能名"
			}
			level := d.Host.Expected
			expect := "否"
			if level == p.Unselected {
				expect = "未设档"
			} else if c.Dimension == p.FirstTurn && level == p.Direct || c.Dimension == p.OnDemand && level == p.Indexed || c.Dimension == p.Explicit && level != p.Disabled {
				expect = "是"
			}
			observation(label, expect, verdict(c.Verdict), check)
			if c.Reason != "" {
				ui.Text(c.Reason).Style(muted).Selectable()
			}
			for _, sample := range slices.Concat(c.Samples, c.Counter) {
				ui.Text(fmt.Sprintf("%s · %s · %s %s · %s · %s · %s", verdict(sample.Verdict), sample.Platform, sample.HostVersion, sample.Runtime, sample.Session, sample.At.Local().Format("2006-01-02 15:04:05"), sample.Evidence)).Selectable()
				if sample.Deviation != "" {
					ui.Text("反证 · 实际读取了其他目标，请核对路径。")
				}
				surfacePath(string(sample.Target.Dir))
			}
		}
		heading(fmt.Sprintf("入口 %d 个", len(d.Entries)))
		if len(d.Entries) == 0 {
			ui.Text("当前范围未发现入口").Style(muted)
		}
		for _, e := range d.Entries {
			surfacePath(e.AsFound)
			surfaceRoutes(v.Report, e)
			surfaceEvidence("完整路径、归属与依据", func() {
				ui.Text("实际去向").Style(muted)
				surfacePath(string(e.Dir))
				ui.Text("扫描根 " + e.Root).Selectable()
			})
		}
		if v.Report.Scope.Workspace == "" {
			relatedCandidates(v.Report, d.Entries)
		}
		if len(d.SameNameHints) > 0 {
			heading("同名线索")
			ui.Text("仅名称相同，尚未确认指向所选技能。").Style(muted)
			for _, e := range d.SameNameHints {
				surfacePath(e.AsFound)
			}
		}
		if len(d.Conflicts) > 0 {
			heading("同名入口 · 同范围歧义")
			for _, e := range d.Conflicts {
				surfacePath(e.AsFound)
			}
			ui.Text("请核对各宿主实际读取的路径。")
		}
		for _, pair := range v.Report.Collisions {
			if !pair.Shadows || !slices.ContainsFunc(d.Entries, func(e p.Installation) bool {
				return e.Workspace == pair.First.Workspace && e.Dir == pair.First.Dir || e.Workspace == pair.Second.Workspace && e.Dir == pair.Second.Dir
			}) {
				continue
			}
			heading("Claude Code · 个人入口遮蔽项目入口")
			surfacePath(string(pair.First.Dir))
			surfacePath(string(pair.Second.Dir))
		}
		if lost == nil {
			heading("原件")
			if d.Original == "" {
				ui.Text("无登记原件").Style(muted)
			} else {
				surfacePath(string(d.Original))
				if len(d.Checkouts) > 0 {
					surfaceEvidence(fmt.Sprintf("检出与发现位置 · %d 处", len(d.Checkouts)), func() {
						for _, c := range d.Checkouts {
							surfacePath(string(c.Root))
						}
					})
				}
			}
		}
		if len(v.HostHints) > 0 {
			heading("宿主级线索 · 不归属单个技能")
			for _, path := range v.HostHints {
				surfacePath(path)
			}
			ui.Text("逐技能分发来源未知。请在原工具核对实际目标。")
		}
		if v.Report.Scope.Host == p.Antigravity {
			heading("Antigravity 所选请求")
			surfaceRequest(a, v, form)
		}
	})
}

func residueFacts(h projection.HostResidue) {
	host := hostNames([]p.Host{h.Host})
	ui.Text(host + " · 残留核对").Style(s.FontWeight(s.Semibold))
	if h.Entry != "" {
		ui.Text("入口位置").Style(muted)
		surfacePath(h.Entry)
	}
	if h.Rule != "" {
		ui.Text("受管规则").Style(muted)
		surfacePath(h.Rule)
	}
	for _, row := range h.Rows {
		label := "索引残留"
		if row.Ambiguous {
			label = "归属歧义"
		}
		ui.Text(fmt.Sprintf("%s · 数据行 %d", label, row.Row)).Selectable()
		surfacePath(row.File)
		ui.Text("指向").Style(muted)
		surfacePath(row.Path)
	}
	for _, gap := range h.Gaps {
		ui.Text("检查缺口 · " + gap.Detail()).Selectable()
		surfacePath(gap.Path)
	}
	if h.Entry == "" && h.Rule == "" && len(h.Rows) == 0 && len(h.Gaps) == 0 {
		ui.Text("本次未发现残留。").Style(muted)
	}
}

// 项目入口只作版本候选。除实际目标相同外，同名还要与所选入口有共同宿主。
func relatedCandidates(report readmodel.SurfaceReport, entries []p.Installation) {
	type key struct {
		workspace p.CanonicalPath
		path      string
	}
	seen := map[key]bool{}
	for _, path := range report.Paths {
		for _, route := range path.Routes {
			k := key{route.Workspace, route.Path}
			if route.Kind != p.ReachCandidate || seen[k] {
				continue
			}
			if !slices.ContainsFunc(entries, func(e p.Installation) bool {
				return e.Dir == path.Location.Dir || strings.EqualFold(strings.TrimSpace(e.Name), strings.TrimSpace(path.Name)) && slices.Contains(e.Hosts, route.Host)
			}) {
				continue
			}
			if len(seen) == 0 {
				ui.Text("相关项目候选").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.Margin(6, 0, 0))
			}
			seen[k] = true
			surfacePath(route.Path)
			surfaceRoutes(report, p.Installation{Dir: path.Location.Dir, Workspace: route.Workspace, AsFound: route.Path})
		}
	}
}

// 同一实际目录可从多个入口读到。按原见路径和工作区分开，避免把共享读者算到独立入口。
func surfaceRoutes(report readmodel.SurfaceReport, entry p.Installation) {
	if entry.Workspace != "" {
		ui.Text("项目工作区 · 候选尚未核实实际读取").Style(muted)
		surfacePath(string(entry.Workspace))
	} else {
		ui.Text("个人范围").Style(muted)
	}
	for _, path := range report.Paths {
		if path.Location.Dir != entry.Dir {
			continue
		}
		for _, route := range path.Routes {
			if route.Path != entry.AsFound || route.Workspace != entry.Workspace {
				continue
			}
			kind := "独立入口"
			if route.Kind == p.ReachCandidate {
				kind = "项目候选"
			} else if len(entry.Hosts) > 1 {
				kind = "共享读者"
			}
			installed := "安装未知"
			if route.Installed {
				installed = "已安装"
			}
			ui.Text(hostNames([]p.Host{route.Host}) + " · " + kind + " · " + installed).Style(s.FontWeight(s.Semibold)).Selectable()
			var levels []string
			for _, level := range route.Support.Levels {
				levels = append(levels, levelNames[level])
			}
			support := "档位支持未知"
			if len(levels) > 0 {
				support = "支持" + strings.Join(levels, "、")
			} else if route.Support.Limit != "" {
				support = "不支持项目改档"
			}
			ui.Text(support).Style(muted).Selectable()
			if route.Support.Limit != "" {
				ui.Text(route.Support.Limit).Selectable()
			}
			if b := route.Blocked; b != nil {
				ui.Text("个人安装受限 · " + inspectionReason(b.Reason)).Selectable()
				surfacePath(b.Path)
			} else if route.Kind == p.ReachCandidate {
				ui.Text("项目入口写入权限未知。").Style(muted)
			} else {
				ui.Text("个人安装未发现限制，入口写入权限未知。").Style(muted)
			}
		}
	}
}

func surfaceEvidence(label string, body func()) {
	open := ui.NewSignal(false)
	ui.ButtonBase().Expanded(open).Label(label).OnClick(func() { open.Set(!open.Peek()) }).Style(s.AlignSelf(s.Start), s.Gap(6)).Children(func() {
		ui.Text(func() string { return arrow(open.Get()) })
		ui.Text(label).Style(muted)
	})
	ui.Show(open, body)
}

func verdict(v p.Verdict) string {
	return map[p.Verdict]string{p.Unknown: "未知", p.Yes: "是", p.No: "否"}[v]
}

func surfaceRequest(a *app.App, v *app.Inspection, form *ui.Signal[string]) {
	fail := ui.NewSignal("")
	r := v.Antigravity
	source, button := "尚未选择记录", "选择 Antigravity 会话记录…"
	at, rule, index := "未知", "未知", "未知"
	switch {
	case v.ReadingRequest:
		source = "正在读取所选记录…"
	case r != nil:
		button = "重新选择记录…"
		source = filepath.Base(r.Source)
		if r.Issue == nil {
			source += fmt.Sprintf(" · 请求 %d", r.Request)
			if !r.At.IsZero() {
				at = r.At.Local().Format("2006 年 1 月 2 日 15:04:05")
			}
			if r.Rule != p.Unknown {
				rule = "个人设置中提醒 AI 先查技能索引的那句话" + map[p.Verdict]string{p.Yes: "已进入请求", p.No: "未进入请求"}[r.Rule]
			}
			index = map[projection.IndexListing]string{
				projection.IndexIncluded:  "普通索引已列入技能列表",
				projection.IndexTrimmed:   "普通索引因请求长度限制被裁去",
				projection.IndexNotListed: "普通索引未列入技能列表",
			}[r.Index]
		}
	}
	ui.Row().Style(line).Children(func() {
		ui.Text(source).Style(muted, s.Grow(1), s.MaxLines(1), s.NoShrink(false))
		pill(button, false).Disabled(v.ReadingRequest).OnClick(func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: mygo.FocusedWindow(), Title: "选择 Antigravity 会话记录"})
			if err != nil {
				fail.Set("未能打开文件选择器，请重试。")
				return
			}
			if len(paths) > 0 && a.Model().Inspection == v {
				a.ObserveAntigravity(paths[0], "")
			}
		})
	})
	if r != nil && r.Issue != nil {
		ui.Text("未知 · " + r.Issue.Detail()).Role(ui.RoleAlert)
	}
	ui.Row().Style(line, s.Gap(7)).Children(func() {
		ui.Text("运行形态")
		ui.SelectNamed(form, []string{"", "app", "cli"}, func(value string) string {
			return map[string]string{"": "未知", "app": "桌面应用", "cli": "命令行"}[value]
		}).Label("选择运行形态").Disabled(r == nil || r.Issue != nil).Style(s.Width(116), s.Height(24), s.FontSize(12), s.Background(inset()), s.Radius(6), s.BorderWidth(0))
		ui.Text(func() string {
			if r == nil || r.Issue != nil {
				return "请选择这次请求的运行形态。"
			}
			if form.Get() == "" {
				return "未选运行形态，不能用于判断技能是否加载。"
			}
			return map[p.IndexMode]string{p.StaticIndex: "静态技能清单（catalog.tsv）", p.CLIIndex: "CLI Top-5"}[v.AntigravityMode]
		}).Style(muted, s.FontSize(11))
	})
	fact := func(label, value string) {
		ui.Row().Style(line).Children(func() {
			ui.Text(label).Style(muted, s.Width(78))
			ui.Text(value).Selectable()
		})
	}
	fact("请求时间", at)
	fact("个人指引", rule)
	fact("索引裁剪", index)
	ui.Text("仅解释所选请求，不代表技能已加载，也不改变上方三项观测。").Style(muted, s.FontSize(11))
	ui.Show(func() bool { return fail.Get() != "" }, func() { ui.Text(fail).Role(ui.RoleAlert) })
}
