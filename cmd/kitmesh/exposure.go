package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const scrollbarGutter = 16

type exposureTarget struct {
	id        p.SkillID
	dir       p.CanonicalPath
	workspace p.CanonicalPath
	host      p.Host
	level     p.ExposureLevel
	name      string
}

type skillKey struct {
	workspace p.CanonicalPath
	dir       p.CanonicalPath
}

type targetOutcome struct {
	exposureTarget
	origin            string
	err               string
	outcome           *app.ExposureTargetOutcome
	exitFailed        *[]app.ExitItem
	exitSummary       string
	claimSaved        bool
	registryUnknown   bool
	compact           bool
	showUsage         bool
	stoppedAll        bool
	sharedReadable    bool
	ruleApplied       bool
	unverified        bool
	appliedProject    bool
	registryPending   bool
	projectConfigPath string
	registryPath      string
}

func joinDetailSections(parts ...string) string {
	var out []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return ""
	}
	var b strings.Builder
	for i, part := range out {
		if i > 0 {
			prev := out[i-1]
			if !strings.HasSuffix(prev, "\n") && !strings.HasSuffix(prev, "\r") {
				trimmed := strings.TrimRightFunc(prev, unicode.IsSpace)
				lastRune, _ := utf8.DecodeLastRuneInString(trimmed)
				hasTrailingSpace := len(trimmed) < len(prev)
				switch lastRune {
				case '。', '！', '？', '：', '…', '.', '!', '?', ';', ':':
					if !hasTrailingSpace {
						b.WriteString(" ")
					}
				case '；':
				default:
					b.WriteString("；")
				}
			}
		}
		b.WriteString(part)
	}
	return b.String()
}

// errorEntries 按 errors.Join 逐条展开错误原文，不按换行拆句也不裁剪首尾空白。
func errorEntries(err error) []string {
	if err == nil {
		return nil
	}
	var out []string
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if multi, ok := e.(interface{ Unwrap() []error }); ok {
			for _, sub := range multi.Unwrap() {
				walk(sub)
			}
			return
		}
		msg := e.Error()
		if strings.TrimSpace(msg) != "" {
			out = append(out, msg)
		}
	}
	walk(err)
	return out
}

func addStructuredIssueCovered(covered map[string]bool, path, reason string) {
	if path != "" && reason != "" {
		covered[path+"："+reason] = true
		covered[path+"　"+reason] = true
		covered[path+": "+reason] = true
		return
	}
	if reason != "" {
		covered[reason] = true
		covered["："+reason] = true
		covered["　"+reason] = true
		covered[": "+reason] = true
		return
	}
	if path != "" {
		covered[path] = true
	}
}

func appendUniqueErrorEntries(dst []string, err error, covered map[string]bool) []string {
	for _, msg := range errorEntries(err) {
		if covered[msg] {
			continue
		}
		covered[msg] = true
		dst = append(dst, msg)
	}
	return dst
}

func outcomeErrorDetails(o app.ExposureTargetOutcome) []string {
	var details []string
	seen := map[failureKey]bool{}
	add := func(text string) {
		if strings.TrimSpace(text) == "" || slices.Contains(details, text) {
			return
		}
		details = append(details, text)
	}
	for _, iss := range o.Readback.Issues {
		k := failureKey{path: iss.Path, reason: iss.Reason, rawErr: iss.RawErr}
		if seen[k] {
			continue
		}
		seen[k] = true
		add(strings.Join(nonEmpty(iss.Path, iss.Detail()), "："))
	}
	for _, f := range extraOutcomeErrors(o) {
		add(strings.Join(nonEmpty(f.path, f.reason+f.rawErr), "："))
	}
	if len(details) == 0 {
		if o.Readback.Entry == p.VerificationFailed && o.Target.Path != "" {
			add("入口位置：" + o.Target.Path)
		}
		if o.Readback.Index == p.VerificationFailed && o.Target.IndexPath != "" {
			add("索引位置：" + o.Target.IndexPath)
		}
		if o.Readback.Rule == p.VerificationFailed && o.Target.RulePath != "" {
			add("规则位置：" + o.Target.RulePath)
		}
	}
	return details
}

func uniqueNonEmpty(items []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, item := range items {
		if strings.TrimSpace(item) == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

func claimSavedFailureDetail(o app.ExposureTargetOutcome) string {
	status := "入口 " + verificationText(o.Readback.Entry) +
		" · 索引 " + verificationText(o.Readback.Index) +
		" · 规则 " + verificationText(o.Readback.Rule)
	details := outcomeErrorDetails(o)
	head := "已登记、未生效（登记档位：" + levelNames[o.Level] + "；宿主实际读取：未确认；" + status + "）"
	completed := uniqueNonEmpty(o.Readback.EntryCompleted)
	pending := uniqueNonEmpty(o.Readback.EntryPending)
	completedLine := ""
	if len(completed) > 0 {
		completedLine = "已完成：" + strings.Join(completed, "、")
	}
	pendingLine := ""
	if len(pending) > 0 {
		pendingLine = "未执行：" + strings.Join(pending, "、")
	}
	var sections []string
	seen := map[string]bool{}
	addSection := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		sections = append(sections, s)
	}
	for _, d := range details {
		addSection(d)
	}
	addSection(completedLine)
	addSection(pendingLine)
	if len(sections) == 0 {
		return head
	}
	return head + "：" + joinDetailSections(sections...)
}

func exposureTargets(m app.SkillReadModel, impact p.Impact) []exposureTarget {
	workspace := p.CanonicalPath("")
	if impact.Operation == p.ProjectLevel {
		workspace = impact.Scope.Workspace
	}
	targets := make([]exposureTarget, 0, len(impact.Targets))
	for _, t := range impact.Targets {
		dir := t.Original.Path
		id := t.Claim.ID
		if workspace != "" {
			dir = p.CanonicalPath(t.Path)
			id = p.SkillID{}
		}
		row, _ := resolveInspectTarget(m, id, dir, workspace, t.Claim.Host, "")
		targets = append(targets, exposureTarget{
			id:        id,
			dir:       dir,
			workspace: workspace,
			host:      t.Claim.Host,
			level:     t.Claim.Level,
			name:      row.Name,
		})
	}
	return targets
}

type editExposure = *exposureUI
type exposureUI struct {
	a          *app.App
	window     *windowState
	batch      *batchState
	dialogOpen *ui.Signal[bool]
	open       func(string, []p.Selection)
	openExit   func(string, p.SkillID, app.ExitAction, p.Host)
	confirm    func(*app.ExposureConfirm) error
	busy       map[string]*ui.Signal[bool]
	outcomes   *ui.Signal[[]targetOutcome]
	release    *ui.Signal[releaseNotice]
}

func (e *exposureUI) disabled(rows []member) bool {
	m := e.a.Model()
	if m.Loading || m.Updates.Busy() {
		return true
	}
	for _, pending := range m.PendingExposure {
		for _, r := range rows {
			if pending.Includes(r.id, r.Dir, r.Workspace != "") {
				return true
			}
		}
	}
	return false
}

func (e *exposureUI) indicator(key string) *ui.Signal[bool] {
	if e.busy[key] == nil {
		e.busy[key] = ui.NewSignal(false)
	}
	return e.busy[key]
}

func (e *exposureUI) rowOutcomes(workspace, dir p.CanonicalPath) {
	items := ui.NewMemoFunc(func() []targetOutcome {
		var out []targetOutcome
		rep := e.a.Model().ExposureReport
		for _, o := range e.outcomes.Get() {
			if o.workspace == workspace && o.dir == dir {
				if o.err != "" && e.batch != nil && e.batch.showingReportFor(rep, o.origin) {
					o.compact = true
				}
				out = append(out, o)
			}
		}
		return out
	}, slices.Equal)
	ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		ui.Dynamic(func() { renderOutcomeList(e.a, items.Get(), false) })
	})
}

func (e *exposureUI) orphanedOutcomes(visible func() map[skillKey]bool, scope windowScope, query string) {
	items := ui.NewMemoFunc(func() []targetOutcome {
		shown := visible()
		var out []targetOutcome
		rep := e.a.Model().ExposureReport
		for _, o := range e.outcomes.Get() {
			if shown[skillKey{o.workspace, o.dir}] {
				continue
			}
			if o.err != "" && e.batch != nil && e.batch.showingReportFor(rep, o.origin) {
				o.compact = true
			}
			if query == "" {
				if scope.Kind == app.Personal && o.workspace != "" {
					continue
				}
				if scope.Kind == app.Projects && (o.workspace == "" || scope.Project != "" && scope.Project != o.workspace) {
					continue
				}
			}
			out = append(out, o)
		}
		return out
	}, slices.Equal)
	ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		ui.Column().Style(card).Children(func() {
			ui.Dynamic(func() { renderOutcomeList(e.a, items.Get(), true) })
		})
	})
}

func usageFailed(m app.SkillReadModel) bool {
	return m.Load != nil && m.Load.Err != nil
}

func renderOutcomeList(a *app.App, items []targetOutcome, standalone bool) {
	left := float32(47)
	if standalone {
		left = 14
	}
	for i, o := range items {
		if !standalone || i > 0 {
			hairline()
		}
		key := "inspect-exposure:" + string(o.workspace) + ":" + string(o.host) + ":" + string(o.dir)
		if o.unverified && o.appliedProject && o.registryPending {
			rep := a.Model().ExposureReport
			prefix := "上次操作 · 状态待核实："
			bannerActive := rep != nil && rep.Exit == nil && rep.Origin == o.origin && !rep.Rechecked
			if rep != nil && rep.Rechecked {
				prefix = "上次操作结果（已作废）："
			}
			ui.Row().Style(line, s.Padding(6, 9, 6, left)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					statusText := " 本机设置已写入，个人记录未保存（未核实·不报成功）。"
					if o.registryUnknown {
						statusText = " 本机设置已写入，个人记录状态未知，请重新读取后核对（未核实·不报成功）。"
					}
					ui.Text(prefix+o.name+" · "+hostNames([]p.Host{o.host})+statusText).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.BreakAll(true))
					if bannerActive {
						ui.Text("详情见上方横幅").Style(muted)
					} else if o.err != "" {
						ui.Text(o.err).Style(muted, s.BreakAll(true))
					}
				})
				inspectResultButton(a, key, o.id, o.dir, o.workspace, o.host, o.name)
			})
			continue
		}
		if o.err != "" {
			if o.compact {
				redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
				redBg := tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
				redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
				badge := "未完成"
				switch {
				case o.registryUnknown:
					badge = "登记状态未知"
				case o.claimSaved:
					badge = "已登记、未生效"
				}
				ui.Row().Style(line, s.Padding(6, 9, 6, left), s.Gap(8)).Children(func() {
					exitBadge(badge, redFg, redBg, redBd)
					subject := o.name
					if o.host != "" {
						subject += " · " + hostNames([]p.Host{o.host})
					} else if o.exitFailed != nil && len(*o.exitFailed) > 0 {
						subject += " · " + exitItemTitle((*o.exitFailed)[0])
					}
					ui.Text(subject).Role(ui.RoleAlert).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Grow(1), s.Basis(0))
					ui.Text("详情见上方结果栏").Style(muted)
				})
				continue
			}
			inspectFn := func() {
				inspectResultButton(a, key, o.id, o.dir, o.workspace, o.host, o.name)
			}
			copyKey := "copy-exposure:" + string(o.workspace) + ":" + string(o.host) + ":" + string(o.dir)
			ui.Column().Style(s.Padding(6, 9, 6, left), s.Gap(6)).Children(func() {
				if o.exitFailed != nil && len(*o.exitFailed) > 0 {
					for idx, item := range *o.exitFailed {
						it := item
						itemCopyKey := fmt.Sprintf("%s:exit:%d", copyKey, idx)
						var itemInspect func()
						if it.Host != "" {
							itemInspect = inspectFn
						}
						renderFailureCard(failureCardFromExitItem(it, itemCopyKey, itemInspect))
					}
					return
				}
				if o.outcome != nil {
					renderFailureCard(failureCardFromOutcome(*o.outcome, copyKey, inspectFn))
					return
				}
				subject := o.name + " · " + hostNames([]p.Host{o.host})
				if o.workspace != "" {
					subject = "上次操作 · " + subject
				}
				renderFailureCard(failureCardData{
					statusLabel: "未完成",
					subject:     subject,
					reason:      o.err,
					copyKey:     copyKey,
					inspect:     inspectFn,
				})
			})
			continue
		}
		retained := "仍保留在列表中；以后可直接从这里恢复用法。"
		if o.stoppedAll && !slices.ContainsFunc(a.Model().Catalog.Skills, func(skill p.Skill) bool {
			return skill.Workspace == "" && skill.ID == o.id
		}) {
			retained = "仍保留在列表中。请先恢复原文件，再重新启用。"
		}
		if o.stoppedAll && o.exitSummary != "" {
			o.exitSummary += retained
		}
		if o.exitSummary != "" {
			ui.Row().Style(line, s.Padding(6, 9, 6, left)).Children(func() {
				ui.Text(o.exitSummary).Role(ui.RoleStatus).Style(s.FontSize(12), s.Grow(1), s.Basis(0), s.BreakAll(true))
				if o.host != "" {
					inspectResultButton(a, key, o.id, o.dir, o.workspace, o.host, o.name)
				}
			})
			continue
		}
		summary := o.name + " · " + hostNames([]p.Host{o.host})
		if o.workspace != "" {
			summary = "上次操作 · " + summary
		}
		switch {
		case o.sharedReadable && o.level == p.Disabled:
			summary += " 已更新专属入口（共享入口仍可读）。"
		case o.sharedReadable:
			summary += " 已改为" + levelNames[o.level] + "（仅改专属入口，共享入口仍可读）。"
		case o.level == p.Disabled:
			summary += " 已停用。"
		case o.ruleApplied:
			summary += " 已改为" + levelNames[o.level] + "（个人指引与索引已就绪）。"
		default:
			summary += " 已改为" + levelNames[o.level] + "。"
		}
		if o.outcome != nil {
			for _, link := range o.outcome.OldLinks {
				if slices.Contains(a.Model().EntryDiscrepancies[o.id], link) {
					summary += "另外，" + link.Host.DisplayName() + " 仍可通过旧链接 " + link.Path + " 读取（本次未改动）。"
				}
			}
		}
		if o.stoppedAll {
			summary += retained
		}
		ui.Row().Style(line, s.Padding(6, 9, 6, left)).Children(func() {
			ui.Row().Style(line, s.Gap(8), s.Wrap(true), s.Grow(1), s.Basis(0)).Children(func() {
				if o.showUsage {
					ui.Column().Style(s.Gap(4), s.Grow(1), s.Basis(0)).Children(func() {
						ui.Text(summary).Role(ui.RoleStatus).Style(s.FontSize(12), s.TextColor(tone(s.Hex("#16794c"), s.Hex("#5fd39a"))))
						ui.Show(func() bool { return !usageFailed(a.Model()) }, func() {
							ui.Text("用法统计按已核实的入口计算；有技能无法核实时，沿用上次记录。").Style(muted)
							ui.Text("之前启动的会话和近 30 天历史仍按原用法计算；重复刷新不多计。").Style(muted)
						})
					})
				} else {
					ui.Text(summary).Role(ui.RoleStatus).Style(s.FontSize(12), s.BreakAll(true)).Selectable()
				}
				if !o.stoppedAll {
					ui.Text("新会话调用尚未验证").Style(muted)
				}
			})
			inspectResultButton(a, key, o.id, o.dir, o.workspace, o.host, o.name)
		})
	}
}

func (r *member) bind(records p.Records) {
	if !slices.ContainsFunc(records.Managed, func(m p.ManagedSkill) bool { return m.ID == r.id }) {
		return
	}
	for _, o := range records.Originals {
		if o.Path == r.Dir {
			r.original = &o
			break
		}
	}
	// 已接管的档位单独绑定，宿主变化时保留整行及其键盘焦点。
	r.Hosts = nil
	r.claims = map[p.Host]p.Claim{}
}

func (v *listRow) bindControls(rows []member, hosts []p.Host, edit editExposure, perHost bool) {
	title, key := v.title, v.key
	// 搜索移除行后，退场绘制仍会读取最后一帧。行卸载只停止订阅，保留快照。
	live := ui.NewSignal[*listRow](nil)
	if rows[0].Workspace != "" {
		ui.WatchFunc(func() []readmodel.ProjectUse {
			m := edit.a.Model()
			var uses []readmodel.ProjectUse
			for _, r := range rows {
				for _, h := range hosts {
					u, _ := m.ProjectUse(r.Workspace, r.Dir, h)
					uses = append(uses, u)
				}
			}
			return uses
		}, func(uses, _ []readmodel.ProjectUse) {
			bound := slices.Clone(rows)
			for i := range bound {
				bound[i].projectUses = make(map[p.Host]readmodel.ProjectUse, len(hosts))
				for j, h := range hosts {
					bound[i].projectUses[h] = uses[i*len(hosts)+j]
				}
			}
			next := &listRow{key: key, title: title}
			next.controls(bound, hosts, edit)
			live.Set(next)
		}, slices.Equal)
		v.project = true
	} else {
		ui.WatchFunc(func() []p.Claim { return edit.a.Model().Records.Claims }, func(claims, _ []p.Claim) {
			bound := slices.Clone(rows)
			for i, r := range bound {
				if r.claims == nil {
					continue
				}
				bound[i].claims = map[p.Host]p.Claim{}
				for _, claim := range claims {
					if claim.ID == r.id {
						bound[i].claims[claim.Host] = claim
					}
				}
			}
			next := &listRow{key: key, title: title}
			if perHost {
				next.rows, next.edit = bound, edit
				next.level = levelNames[bound[0].level(hosts[0])]
				next.levels = levels(key, bound, hosts, edit, true)
			} else {
				next.controls(bound, hosts, edit)
			}
			live.Set(next)
		}, slices.Equal)
	}
	initial := live.Peek()
	v.edit, v.rows, v.level, v.levels, v.agents = initial.edit, initial.rows, initial.level, initial.levels, initial.agents
	v.live = live.Get
}

func (r member) level(h p.Host) p.ExposureLevel {
	if r.claims != nil {
		return cmp.Or(r.claims[h].Level, p.Disabled)
	}
	if slices.Contains(r.Hosts, h) {
		return r.projectUses[h].Expected()
	}
	return p.Disabled
}

func (r member) selection(h p.Host, l p.ExposureLevel) p.Selection {
	item := p.Selection{Location: p.Location{Workspace: r.Workspace, RowID: r.RowID, Dir: r.Dir, DirectoryID: r.DirectoryID}, ID: r.id, Host: h, Level: l}
	if r.Workspace == "" {
		item.Original = *r.original
	}
	return item
}

func (v *listRow) controls(rows []member, hosts []p.Host, edit editExposure) {
	v.edit, v.rows = edit, rows
	if rows[0].Workspace != "" {
		v.project = true
		v.projectControls(rows, hosts)
		return
	}
	writable := !slices.ContainsFunc(rows, func(r member) bool { return r.original == nil })
	active := map[p.ExposureLevel]bool{}
	for _, h := range hosts {
		count := 0
		for _, r := range rows {
			if l := r.level(h); l != p.Disabled {
				active[l] = true
				count++
			}
		}
		b := agentButton{name: string(h), label: v.title + " · " + hostNames([]p.Host{h}), on: count == len(rows), mixed: count > 0 && count < len(rows)}
		if writable {
			key := v.key + "@" + string(h)
			b.edit, b.rows, b.key = edit, rows, key
			b.toggle = func() {
				if len(rows) == 1 && b.on && edit.openExit != nil {
					edit.openExit(key, rows[0].id, app.ExitStopHost, h)
					return
				}
				var items []p.Selection
				for _, r := range rows {
					if (r.level(h) != p.Disabled) != b.on {
						continue
					}
					l := p.Disabled
					if !b.on {
						l = cmp.Or(r.claims[h].PreviousLevel, p.Indexed)
					}
					items = append(items, r.selection(h, l))
				}
				edit.open(key, items)
			}
		}
		v.agents = append(v.agents, b)
	}
	v.level = levelNames[p.Disabled]
	for l := range active {
		v.level = levelNames[l]
	}
	if len(active) > 1 {
		v.level = "各不相同"
	}
	if len(hosts) > 0 {
		v.levels = levels(v.key, rows, hosts, edit, false)
	}
}

func projectSupport(workspace p.CanonicalPath, h p.Host) p.Support {
	return hostprofile.Support(p.Profile{Host: h}, p.SurfaceScope{Workspace: workspace, Host: h})
}

// 项目聚合只计实际读者。混合开关只恢复停用项，保留其余技能的档位。
func (v *listRow) projectControls(rows []member, hosts []p.Host) {
	for _, h := range hosts {
		support := projectSupport(rows[0].Workspace, h)
		readable, enabled, unknown := 0, 0, false
		for _, r := range rows {
			if !slices.Contains(r.Hosts, h) {
				continue
			}
			readable++
			level := r.level(h)
			switch r.projectUses[h].Level {
			case p.Unselected:
				unknown = true
			case p.Disabled:
			default:
				enabled++
			}
			if len(support.Levels) > 0 {
				label := levelNames[level]
				if v.level == "" {
					v.level = label
				} else if v.level != label {
					v.level = "各不相同"
				}
			}
		}
		b := agentButton{name: string(h), label: v.title + " · " + hostNames([]p.Host{h}), on: !unknown && enabled > 0 && enabled == readable, mixed: !unknown && enabled > 0 && enabled < readable, unknown: unknown && len(support.Levels) > 0}
		switch {
		case readable == 0:
			b.opacity, b.reason = 0.2, hostNames([]p.Host{h})+" 不读取此项目技能目录。"
		case len(support.Levels) == 0:
			b.opacity, b.reason = 0.45, support.Limit
		default:
			b.edit, b.rows, b.key = v.edit, rows, v.key+"@"+string(h)
			b.toggle = func() {
				var items []p.Selection
				for _, r := range rows {
					if !slices.Contains(r.Hosts, h) || (r.projectUses[h].Level != p.Disabled) != b.on {
						continue
					}
					l := p.Direct
					if b.on {
						l = p.Disabled
					}
					items = append(items, r.selection(h, l))
				}
				v.edit.open(b.key, items)
			}
		}
		v.agents = append(v.agents, b)
	}
	if v.level != "" {
		v.levels = levels(v.key, rows, hosts, v.edit, false)
	}
}

var levelUsage = map[p.ExposureLevel]struct{ summary, example string }{
	p.Indexed:    {"用到时 AI 自己找，平时几乎不占 token。适合大多数技能", "例：处理 PDF、写周报"},
	p.Direct:     {"AI 每次启动都会看到。适合每次都要守的规矩", "例：提交代码的规矩"},
	p.ManualOnly: {"只有你点名才用。适合要你来决定时机的事", "例：发布上线、追问方案"},
	p.Disabled:   {"不给 AI 用，随时可以恢复", "例：暂时用不到的技能"},
}

func levels(key string, rows []member, hosts []p.Host, edit editExposure, perHost bool) []levelChoice {
	var choices []levelChoice
	project := rows[0].Workspace != ""
	if !project && slices.ContainsFunc(rows, func(r member) bool { return r.original == nil }) {
		rows = nil
	}
	directTokens := -1
	if !project && len(rows) > 0 {
		directTokens = 0
		for _, r := range rows {
			directTokens += loadreport.StartupTokens(r.Name, r.Description)
		}
	}
	for _, l := range []p.ExposureLevel{p.Direct, p.Indexed, p.ManualOnly, p.Disabled} {
		var items []p.Selection
		var limit string
		supported := false
		for _, r := range rows {
			allOff := !slices.ContainsFunc(hosts, func(h p.Host) bool { return r.level(h) != p.Disabled })
			for _, h := range hosts {
				if project {
					if !slices.Contains(r.Hosts, h) {
						continue
					}
					support := projectSupport(r.Workspace, h)
					if len(support.Levels) == 0 {
						continue
					}
					if !slices.Contains(support.Levels, l) {
						limit = support.Limit
						continue
					}
					supported = true
				} else if !allOff && r.level(h) == p.Disabled {
					continue
				}
				if r.level(h) == l && (!project || r.projectUses[h].Level == l) {
					continue
				}
				items = append(items, r.selection(h, l))
			}
		}
		choice := levelChoice{title: levelNames[l], summary: levelUsage[l].summary, example: levelUsage[l].example}
		if directTokens >= 0 {
			choice.occupancy = loadOccupancy(l, directTokens)
		}
		if !supported {
			choice.reason = limit
		}
		if len(items) > 0 {
			if !project && len(rows) == 1 && l == p.Disabled && edit != nil && edit.openExit != nil {
				skillID := rows[0].id
				if perHost && len(hosts) == 1 {
					h := hosts[0]
					choice.run = func() { edit.openExit(key, skillID, app.ExitStopHost, h) }
				} else {
					choice.run = func() { edit.openExit(key, skillID, app.ExitStopAll, "") }
				}
			} else {
				choice.run = func() { edit.open(key, items) }
			}
		}
		choices = append(choices, choice)
	}
	return choices
}

func hostRows(a *app.App, r member, indent float32, hosts []p.Host, edit editExposure) {
	hairline()
	ui.Column().Style(s.Padding(4, 9, 8, indent-1)).Children(func() {
		for _, h := range hosts {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinHeight(36)).Children(func() {
				ctx := ui.Current()
				ui.Image(func() ui.ImageSource { return logo(string(h)+"@2x", false, ctx.Theme().Dark && h == p.Pi) }).Style(s.Width(18), s.Height(18))
				name := hostNames([]p.Host{h})
				key := string(r.RowID) + "/" + string(h)
				row := listRow{title: r.Name + " · " + name, key: key}
				if edit != nil {
					row.window = edit.window
				}
				if r.Workspace != "" {
					support := projectSupport(r.Workspace, h)
					present := slices.Contains(r.Hosts, h)
					reason := support.Limit
					if !present {
						reason = "该宿主不读取此项目技能目录。"
					}
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
						ui.Text(name)
						if reason != "" {
							ui.Text(reason).Style(muted)
						}
					})
					if !present || len(support.Levels) == 0 {
						return
					}
				} else {
					ui.Text(name).Style(s.Grow(1))
				}
				row.bindControls([]member{r}, []p.Host{h}, edit, true)
				levelButton(row)
			})
		}
	})
	retainedRows(a, r.Entry)
	rowResults(a, r.Entry)
}

func savingStatus(c *app.ExposureConfirm) {
	if c.Saving {
		ui.Text("正在处理…").Role(ui.RoleStatus).Style(muted)
	}
}

func exposureDialog(a *app.App) editExposure {
	open := ui.NewSignal(false)
	e := &exposureUI{a: a, dialogOpen: open, release: ui.NewSignal(releaseNotice{}), busy: map[string]*ui.Signal[bool]{}, outcomes: ui.NewSignalFunc([]targetOutcome(nil), slices.Equal)}
	ctx := ui.Current()
	timers := map[string]*uimotion.Waiter{}
	finishes := map[string]func(){}
	ui.OnCleanup(func() {
		for _, w := range timers {
			w.Close()
		}
	})
	initial := ui.Untrack(a.Model).Exposure
	initialReport := ui.Untrack(a.Model).ExposureReport
	upsertOutcomes := func(entries []targetOutcome) {
		next := slices.Clone(e.outcomes.Peek())
		for _, entry := range entries {
			if i := slices.IndexFunc(next, func(old targetOutcome) bool {
				return old.workspace == entry.workspace && old.dir == entry.dir && old.host == entry.host
			}); i >= 0 {
				next[i] = entry
			} else {
				next = append(next, entry)
			}
		}
		e.outcomes.Set(next)
	}
	ui.Watch(func() *app.ExposureOutcomeReport { return a.Model().ExposureReport }, func(report, _ *app.ExposureOutcomeReport) {
		if report == nil || report == initialReport {
			return
		}
		key := report.Origin
		if done := finishes[key]; done != nil {
			done()
			delete(finishes, key)
		}
		if report.Exit != nil && report.Exit.Disclosure.Action == app.ExitRelease && report.Exit.Stage == app.ExitComplete && report.Err == nil {
			d := report.Exit.Disclosure
			name := exitSkillName(ui.Untrack(a.Model), d.ID, d.Original, "")
			next := slices.DeleteFunc(slices.Clone(e.outcomes.Peek()), func(old targetOutcome) bool {
				return old.workspace == "" && (old.id == d.ID || (d.Original != "" && old.dir == d.Original))
			})
			summary := "已解除 " + name + " 的管理 · 原文件已保留在 " + string(d.Original)
			if d.RecordOnly {
				summary = name + " 已仅移除管理记录（未改动磁盘目录或 AI 配置）。"
			}
			e.release.Set(releaseNotice{report: report, title: summary, id: d.ID, recordOnly: d.RecordOnly})
			e.outcomes.Set(next)
			return
		}
		if report.Exit != nil {
			d := report.Exit.Disclosure
			name := exitSkillName(ui.Untrack(a.Model), d.ID, d.Original, "")
			clearHosts, entries := exitRowOutcomes(report, name)
			if d.Action == app.ExitStopAll && report.Exit.Stage == app.ExitComplete && report.Err == nil && len(entries) > 0 {
				entries[0].stoppedAll = true
			}
			clearSet := make(map[p.Host]bool, len(clearHosts))
			for _, h := range clearHosts {
				clearSet[h] = true
			}
			next := slices.DeleteFunc(slices.Clone(e.outcomes.Peek()), func(old targetOutcome) bool {
				if old.workspace != "" {
					return false
				}
				sameSkill := old.id == d.ID || (d.Original != "" && old.dir == d.Original)
				if !sameSkill {
					return false
				}
				return old.host == "" || clearSet[old.host]
			})
			next = append(next, entries...)
			e.outcomes.Set(next)
			return
		}
		entries := make([]targetOutcome, 0, len(report.Outcomes))
		for _, o := range report.Outcomes {
			errMsg := ""
			claimSavedErr := false
			registryUnknownErr := false
			var outcomePtr *app.ExposureTargetOutcome
			if len(o.OldLinks) > 0 {
				outcomePtr = &o
			}
			if o.Err != nil || len(o.Readback.Issues) > 0 || o.Readback.RegistryUnknown {
				outcomePtr = &o
				registryUnknownErr = o.Readback.RegistryUnknown
				if report.Exit == nil && !registryUnknownErr && o.Level != p.Disabled && o.ClaimSaved && o.Err != nil {
					claimSavedErr = true
					errMsg = o.Name + " · " + hostNames([]p.Host{o.Host}) + "：" + claimSavedFailureDetail(o)
				} else {
					errMsg = joinDetailSections("未能更改档位。", joinDetailSections(outcomeErrorDetails(o)...), "请核对宿主入口后重试。")
				}
			}
			entries = append(entries, targetOutcome{
				exposureTarget: exposureTarget{
					id:        o.ID,
					dir:       o.Dir,
					workspace: o.Workspace,
					host:      o.Host,
					level:     o.Level,
					name:      o.Name,
				},
				origin:            report.Origin,
				showUsage:         o.Workspace == "" && !isBatchOrigin(report.Origin) && report.Kind == app.ExposureChangeConfirm,
				err:               errMsg,
				outcome:           outcomePtr,
				claimSaved:        claimSavedErr,
				registryUnknown:   registryUnknownErr,
				sharedReadable:    o.SharedReadable,
				ruleApplied:       o.RuleApplied,
				unverified:        o.Unverified,
				appliedProject:    o.AppliedProject,
				registryPending:   o.RegistryPending,
				projectConfigPath: o.ProjectConfigPath,
				registryPath:      o.RegistryPath,
			})
		}
		upsertOutcomes(entries)
	})
	ui.Watch(func() *app.ExposureResult { return a.Model().Exposure }, func(result, _ *app.ExposureResult) {
		if result == nil || result == initial {
			return
		}
		if rep := ui.Untrack(a.Model).ExposureReport; rep != nil && rep.Origin == result.Origin {
			return
		}
		key := result.Origin
		if done := finishes[key]; done != nil {
			done()
			delete(finishes, key)
		}
		targets := exposureTargets(ui.Untrack(a.Model), result.Impact)
		errMsg := ""
		if result.Err != nil {
			errMsg = joinDetailSections("未能更改档位。", result.Err.Error(), "请核对宿主入口后重试。")
		}
		entries := make([]targetOutcome, 0, len(targets))
		for _, t := range targets {
			entries = append(entries, targetOutcome{exposureTarget: t, err: errMsg})
		}
		upsertOutcomes(entries)
	})
	e.confirm = func(c *app.ExposureConfirm) error {
		if c == nil || c.ID == 0 || c.Stale {
			return nil
		}
		key := c.Origin
		if finishes[key] != nil {
			return nil
		}
		if timers[key] == nil {
			timers[key] = uimotion.NewWaiterWithClock(func(fn func()) { fn() }, e.indicator(key).Set, ctx.After)
		}
		finishes[key] = timers[key].Begin()
		err := a.ConfirmExposurePlan(c.ID)
		if err != nil {
			if done := finishes[key]; done != nil {
				done()
				delete(finishes, key)
			}
		}
		return err
	}
	inDialog := func(c *app.ExposureConfirm) bool {
		return c != nil && c.Kind == app.ExposureChangeConfirm && c.Exit == nil && !isInlineSharedPreview(c) && !isBatchPreview(c)
	}
	ui.Watch(func() *app.ExposureConfirm { return a.Model().ExposurePreview }, func(c, _ *app.ExposureConfirm) {
		// 扫描或提交结果会清空预览。未受理的提交仍有预览，错误留在弹窗内。
		if !inDialog(c) {
			open.Set(false)
		}
		if c == nil || !c.Stale {
			return
		}
		if done := finishes[c.Origin]; done != nil {
			done()
			delete(finishes, c.Origin)
		}
		if inDialog(c) {
			open.Set(true)
		}
	})
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			if c := ui.Untrack(a.Model).ExposurePreview; inDialog(c) && !c.Saving {
				a.CancelPreview()
			}
		}
	})
	mappingPanelWithMotion(a, open, "更改档位", 560, false, func(finish func(error)) {
		preview := func() *app.ExposureConfirm { return a.Model().ExposurePreview }
		var readingHeight float32
		ui.DynamicOn(preview, func(c *app.ExposureConfirm) {
			if !inDialog(c) {
				return
			}
			project := c.Impact.Operation == p.ProjectLevel && len(c.Impact.Targets) > 0
			showErrors := func() {
				for _, line := range confirmErrLines(c) {
					readable(line)
				}
			}
			if !project {
				showErrors()
			}
			if c.Stale {
				staleBanner(c)
			}
			body := ui.ScrollView().Style(s.MaxHeight(340), s.Gap(6), s.Padding(0, scrollbarGutter, 0, 0))
			if c.Reading {
				ui.AfterFrame(func() { readingHeight = body.LayoutBounds().H })
			} else if project && c.Err != nil && readingHeight > 0 {
				// 读取错误占用原有正文空间，避免把确认按钮推离原位。
				body.Style(s.Height(readingHeight))
			}
			body.Children(func() {
				if project {
					showErrors()
					renderProjectExposure(a, c)
				} else if len(c.Impact.Targets) > 0 {
					renderConflicts(c.Impact.Targets)
					renderExitGuidance(c.ExitGuidance)
					renderPreservedIndexRows(c.Impact.PreservedIndexRows)
					installImpact(&app.InstallReview{Impact: c.Impact, Version: c.Version, MigrationPath: c.MigrationPath})
				}
				for _, skip := range c.Impact.Skipped {
					readable(skipSummaryLine(skip))
				}
			})
		})
		// 重查后重新聚焦取消。项目配置读完时保留按钮和当前焦点。
		ui.DynamicOn(func() bool { c := preview(); return inDialog(c) && c.Stale }, func(stale bool) {
			ui.Row().Style(line, s.Justify(s.End)).Children(func() {
				ui.Button("取消").AutoFocus().Style(s.Radius(7)).OnClick(func() { a.CancelPreview(); open.Set(false) })
				if stale {
					ui.Button("重新检查").Key("recheck-exposure").Style(s.Radius(7)).Disabled(func() bool { return a.Model().ExposureRechecking }).OnClick(a.RecheckExposure)
					return
				}
				ui.Show(func() bool {
					c := preview()
					return inDialog(c) && hasExecutableTargets(c) && (c.Impact.Operation == p.ProjectLevel || c.Err == nil && c.ID != 0)
				}, func() {
					ui.PrimaryButton("确认更改").Style(disabledButton()).Disabled(func() bool {
						m := a.Model()
						c := m.ExposurePreview
						if c == nil || c.ID == 0 || m.Loading || m.Progress != nil {
							return true
						}
						for _, use := range c.ProjectUses {
							if use.BlocksConfirmation() {
								return true
							}
						}
						return false
					}).OnClick(func() {
						err := e.confirm(preview())
						if err != nil {
							if cur := preview(); cur != nil && cur.Stale {
								return
							}
						}
						finish(err)
					})
				})
			})
		})
	})
	e.open = func(key string, items []p.Selection) {
		c := a.PreviewExposurePlan(key, items)
		if inDialog(c) {
			open.Set(true)
		}
	}
	e.openExit = func(key string, id p.SkillID, action app.ExitAction, host p.Host) {
		open.Set(false)
		a.PreviewExit(key, id, action, host)
	}
	return e
}
