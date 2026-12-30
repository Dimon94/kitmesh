package main

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type editExposure = *exposureUI
type exposureUI struct {
	a        *app.App
	open     func(string, []p.Selection)
	busy     map[string]*ui.Signal[bool]
	failures *ui.Signal[map[string]string]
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

func (e *exposureUI) failure(key string) {
	msg := func() string { return e.failures.Get()[key] }
	ui.Show(func() bool { return msg() != "" }, func() {
		ui.Text(msg).Role(ui.RoleAlert).Style(s.Padding(6, 9), s.TextColor(s.Palette.Danger), s.BreakAll(true))
	})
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
		ui.WatchFunc(func() []p.ProjectClaim { return edit.a.Model().Records.ProjectClaims }, func(claims, _ []p.ProjectClaim) {
			bound := slices.Clone(rows)
			for i, r := range bound {
				bound[i].projectLevels = map[p.Host]p.ExposureLevel{}
				for _, claim := range claims {
					if claim.Path == r.Dir {
						bound[i].projectLevels[claim.Host] = claim.Level
					}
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
				next.levels = levels(key, bound, hosts, edit)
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
		return cmp.Or(r.projectLevels[h], p.Direct)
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
		v.levels = levels(v.key, rows, hosts, edit)
	}
}

func projectSupport(workspace p.CanonicalPath, h p.Host) p.Support {
	return hostprofile.Support(p.Profile{Host: h}, p.SurfaceScope{Workspace: workspace, Host: h})
}

// 项目聚合只计实际读者。混合开关只恢复停用项，保留其余技能的档位。
func (v *listRow) projectControls(rows []member, hosts []p.Host) {
	for _, h := range hosts {
		support := projectSupport(rows[0].Workspace, h)
		readable, enabled := 0, 0
		for _, r := range rows {
			if !slices.Contains(r.Hosts, h) {
				continue
			}
			readable++
			level := r.level(h)
			if level != p.Disabled {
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
		b := agentButton{name: string(h), label: v.title + " · " + hostNames([]p.Host{h}), on: enabled > 0 && enabled == readable, mixed: enabled > 0 && enabled < readable}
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
					if !slices.Contains(r.Hosts, h) || (r.level(h) != p.Disabled) != b.on {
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
		v.levels = levels(v.key, rows, hosts, v.edit)
	}
}

var levelUsage = map[p.ExposureLevel]struct{ summary, example string }{
	p.Indexed:    {"用到时 AI 自己找，平时几乎不占 token。适合大多数技能", "例：处理 PDF、写周报"},
	p.Direct:     {"AI 每次启动都会看到。适合每次都要守的规矩", "例：提交代码的规矩"},
	p.ManualOnly: {"只有你点名才用。适合要你来决定时机的事", "例：发布上线、追问方案"},
	p.Disabled:   {"不给 AI 用，随时可以恢复", "例：暂时用不到的技能"},
}

func levels(key string, rows []member, hosts []p.Host, edit editExposure) []levelChoice {
	var choices []levelChoice
	project := rows[0].Workspace != ""
	if !project && slices.ContainsFunc(rows, func(r member) bool { return r.original == nil }) {
		rows = nil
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
				if r.level(h) == l {
					continue
				}
				items = append(items, r.selection(h, l))
			}
		}
		choice := levelChoice{title: levelNames[l], summary: levelUsage[l].summary, example: levelUsage[l].example}
		if !supported {
			choice.reason = limit
		}
		if len(items) > 0 {
			choice.run = func() { edit.open(key, items) }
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
			edit.failure(string(r.RowID) + "/" + string(h))
		}
	})
	retainedRows(a, r.Entry)
	rowResults(a, r.Entry)
}

func exposureDialog(a *app.App) editExposure {
	open := ui.NewSignal(false)
	e := &exposureUI{a: a, busy: map[string]*ui.Signal[bool]{}, failures: ui.NewSignalFunc(map[string]string{}, maps.Equal)}
	ctx := ui.Current()
	timers := map[string]*uimotion.Waiter{}
	finishes := map[string]func(){}
	ui.OnCleanup(func() {
		for _, w := range timers {
			w.Close()
		}
	})
	ui.Watch(func() *app.ExposureResult { return a.Model().Exposure }, func(result, _ *app.ExposureResult) {
		if result == nil {
			return
		}
		key := result.Origin
		if done := finishes[key]; done != nil {
			done()
			delete(finishes, key)
		}
		if result.Err != nil {
			errors := maps.Clone(e.failures.Peek())
			errors[key] = "未能更改档位。" + result.Err.Error() + " 请核对宿主入口后重试。"
			e.failures.Set(errors)
		}
	})
	var impact app.ExposureReview
	var problem error
	mappingPanel(a, open, "更改档位", 560, func(finish func(error)) {
		if problem != nil {
			readable(problem.Error())
		}
		ui.ScrollView().Style(s.MaxHeight(340), s.Gap(6)).Children(func() {
			if len(impact.Targets) > 0 {
				installImpact(&app.InstallReview{Impact: impact.Impact, Version: ui.Untrack(a.Model).Records.SchemaVersion, MigrationPath: impact.MigrationPath})
			}
			for _, skip := range impact.Skipped {
				readable(strings.Join([]string{hostNames([]p.Host{skip.Host}), skip.Path, skip.Reason}, "　"))
			}
		})
		ui.Row().Style(line, s.Justify(s.End)).Children(func() {
			ui.Button("取消").AutoFocus().Style(s.Radius(7)).OnClick(func() { open.Set(false) })
			if problem == nil && len(impact.Targets) > 0 {
				ui.PrimaryButton("确认更改").Style(disabledButton()).Disabled(func() bool { return a.Model().Loading || a.Model().Progress != nil }).OnClick(func() {
					key := impact.Origin
					if finishes[key] != nil {
						return
					}
					if timers[key] == nil {
						timers[key] = uimotion.NewWaiterWithClock(func(fn func()) { fn() }, e.indicator(key).Set, ctx.After)
					}
					finishes[key] = timers[key].Begin()
					errors := maps.Clone(e.failures.Peek())
					delete(errors, key)
					e.failures.Set(errors)
					err := a.ConfirmExposure(impact)
					if err != nil {
						if done := finishes[key]; done != nil {
							done()
							delete(finishes, key)
						}
					}
					finish(err)
				})
			}
		})
	})
	e.open = func(key string, items []p.Selection) {
		impact, problem = a.PreviewExposure(items)
		impact.Origin = key
		open.Set(true)
	}
	return e
}
