package main

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var agents = []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity}

type editExposure func([]p.Selection)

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
	r.claims = map[p.Host]p.Claim{}
	for _, c := range records.Claims {
		if c.ID == r.id {
			r.claims[c.Host] = c
		}
	}
}

func (r member) level(h p.Host) p.ExposureLevel {
	if r.claims != nil {
		return cmp.Or(r.claims[h].Level, p.Disabled)
	}
	if slices.Contains(r.Hosts, h) {
		return p.Direct
	}
	return p.Disabled
}

func (r member) selection(h p.Host, l p.ExposureLevel) p.Selection {
	return p.Selection{Location: p.Location{RowID: r.RowID, Dir: r.Dir, DirectoryID: r.DirectoryID}, ID: r.id, Original: *r.original, Host: h, Level: l}
}

func (v *listRow) controls(rows []member, edit editExposure) {
	writable := !slices.ContainsFunc(rows, func(r member) bool { return r.original == nil })
	active := map[p.ExposureLevel]bool{}
	for _, h := range agents {
		count := 0
		for _, r := range rows {
			if l := r.level(h); l != p.Disabled {
				active[l] = true
				count++
			}
		}
		b := agentButton{name: string(h), label: v.title + " · " + hostNames([]p.Host{h}), on: count == len(rows), mixed: count > 0 && count < len(rows)}
		if writable {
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
				edit(items)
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
	v.levels = levels(rows, "", edit)
}

var levelUsage = map[p.ExposureLevel]struct{ summary, example string }{
	p.Indexed:    {"用到时 AI 自己找，平时几乎不占 token。适合大多数技能", "例：处理 PDF、写周报"},
	p.Direct:     {"AI 每次启动都会看到。适合每次都要守的规矩", "例：提交代码的规矩"},
	p.ManualOnly: {"只有你点名才用。适合要你来决定时机的事", "例：发布上线、追问方案"},
	p.Disabled:   {"不给 AI 用，随时可以恢复", "例：暂时用不到的技能"},
}

func levels(rows []member, host p.Host, edit editExposure) []levelChoice {
	var choices []levelChoice
	if slices.ContainsFunc(rows, func(r member) bool { return r.original == nil }) {
		rows = nil
	}
	for _, l := range []p.ExposureLevel{p.Direct, p.Indexed, p.ManualOnly, p.Disabled} {
		var items []p.Selection
		for _, r := range rows {
			allOff := !slices.ContainsFunc(agents, func(h p.Host) bool { return r.level(h) != p.Disabled })
			for _, h := range agents {
				if host != "" && host != h || host == "" && !allOff && r.level(h) == p.Disabled || r.level(h) == l {
					continue
				}
				items = append(items, r.selection(h, l))
			}
		}
		choice := levelChoice{title: levelNames[l], summary: levelUsage[l].summary, example: levelUsage[l].example}
		if len(items) > 0 {
			choice.run = func() { edit(items) }
		}
		choices = append(choices, choice)
	}
	return choices
}

func hostRows(a *app.App, r member, indent float32, edit editExposure) {
	hairline()
	ui.Column().Style(s.Padding(4, 9, 8, indent-1)).Children(func() {
		for _, h := range agents {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinHeight(36)).Children(func() {
				ctx := ui.Current()
				ui.Image(func() ui.ImageSource { return logo(string(h)+"@2x", false, ctx.Theme().Dark && h == p.Pi) }).Style(s.Width(18), s.Height(18))
				name := hostNames([]p.Host{h})
				ui.Text(name).Style(s.Grow(1))
				row := listRow{title: r.Name + " · " + name, level: levelNames[r.level(h)]}
				row.levels = levels([]member{r}, h, edit)
				levelButton(row)
			})
		}
	})
	retainedRows(a, r.Entry)
	rowResults(a, r.Entry)
}

func exposureDialog(a *app.App) editExposure {
	open := ui.NewSignal(false)
	var impact p.Impact
	var problem error
	mappingPanel(a, open, "更改档位", 560, func(finish func(error)) {
		if problem != nil {
			readable(problem.Error())
		}
		ui.ScrollView().Style(s.MaxHeight(340), s.Gap(6)).Children(func() {
			if len(impact.Targets) > 0 {
				installImpact(&app.InstallReview{Impact: impact})
			}
			for _, skip := range impact.Skipped {
				readable(strings.Join([]string{hostNames([]p.Host{skip.Host}), skip.Path, skip.Reason}, "　"))
			}
		})
		ui.Row().Style(line, s.Justify(s.End)).Children(func() {
			ui.Button("取消").OnClick(func() { open.Set(false) })
			if problem == nil && len(impact.Targets) > 0 {
				ui.PrimaryButton("确认更改").Disabled(func() bool { return a.Model().Progress != nil }).OnClick(func() { finish(a.ConfirmExposure(impact)) })
			}
		})
	})
	return func(items []p.Selection) { impact, problem = a.PreviewExposure(items); open.Set(true) }
}
