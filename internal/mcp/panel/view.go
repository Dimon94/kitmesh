package panel

import (
	"fmt"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	line    = s.Of(s.Align(s.Center), s.Gap(10))
	card    = s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(1), s.Radius(10), s.NoShrink(true))
	muted   = s.Of(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
	heading = s.Of(s.FontSize(18), s.FontWeight(s.Bold), s.BreakAll(true))
)

type result struct {
	mcp.Snapshot
	problem *mcp.Failure
}

type screen struct {
	api     mcp.Panel
	current *ui.Signal[*result]
	editing *ui.Signal[*mcp.Entry]
}

// View 在主窗口的 MCP 分区内构建。每次进入都从同一份个人目录重新核对。
func View(loc personal.Locations) {
	api := New(library.New(loc, projection.New(loc)))
	v := screen{
		api:     api,
		current: ui.NewSignal(newResult(api.Reload())),
		editing: ui.NewSignal[*mcp.Entry](nil),
	}
	ui.Row().Style(line).Children(func() {
		ui.Text("资源库中").Style(heading)
		ui.Text(func() string {
			r := v.current.Get()
			if r.problem != nil && len(r.Entries) == 0 && r.Pending == nil {
				return "读取失败"
			}
			return fmt.Sprintf("%d 台", len(r.Entries))
		}).Key("mcp-count").Role(ui.RoleStatus).Style(muted)
		ui.Box().Style(s.Grow(1))
		ui.Button("重新核对").Key("mcp-reload").OnClick(v.reload)
		ui.Show(func() bool {
			r := v.current.Get()
			return r.Pending == nil && (r.problem == nil || len(r.Entries) > 0)
		}, func() {
			ui.PrimaryButton("＋ 添加服务器").Label("添加服务器").Key("mcp-create").OnClick(func() { v.editing.Set(&mcp.Entry{}) })
		})
	})
	ui.ScrollView().Style(s.Grow(1), s.Gap(12), s.Padding(3, 3, 24)).Children(func() {
		ui.Text("点宿主名称分配或撤回。勾选表示分配，暂停会保留选择。下方显示个人配置，请在宿主新会话中验证调用。").Style(muted)
		ui.Text("Codex 只转发同名变量。Pi 需要内置 MCP，连字符和下划线等价，项目可覆盖个人设置。Antigravity 仅支持无引用命令，调用可能需要允许。").Style(muted)
		ui.DynamicOn(v.current.Get, v.list)
	})
	ui.DialogFor(v.editing, v.editor)
}

func newResult(snapshot mcp.Snapshot, err error) *result {
	f, _ := err.(*mcp.Failure)
	return &result{snapshot, f}
}

func (v screen) show(snapshot mcp.Snapshot, err error) {
	v.current.Set(newResult(snapshot, err))
}

func (v screen) reload() { v.show(v.api.Reload()) }

func (v screen) resolve(kind mcp.ResolutionKind, op mcp.OperationID, host mcp.AgentHost) {
	v.show(v.api.Submit(mcp.Action{Resolution: &mcp.Resolution{Kind: kind, Operation: op, Host: host}}))
}

func problem(f *mcp.Failure) {
	where := strings.TrimSpace(f.Path + " " + f.Field)
	if where != "" {
		ui.Text(where).Style(muted, s.BreakAll(true)).Selectable()
	}
	ui.Text(f.Reason+f.Remedy).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.BreakAll(true))
}

func (v screen) list(r *result) {
	reported := false
	if r.Pending != nil {
		v.pending(r.Pending, r.Entries)
		for _, d := range r.Pending.Hosts {
			reported = reported || d.Problem == r.problem
		}
	}
	for _, e := range r.Entries {
		for _, fact := range e.Hosts {
			reported = reported || fact.Problem == r.problem
		}
	}
	if r.problem != nil && !reported {
		problem(r.problem)
	}
	if len(r.Entries) == 0 && r.problem == nil && r.Pending == nil {
		ui.Text("还没有服务器。点「添加服务器」配置本地命令。").Style(card, s.Padding(36), s.TextAlign(s.Center), muted)
	}
	if len(r.Entries) > 0 {
		ui.Column().Style(card).Children(func() {
			for i, e := range r.Entries {
				if i > 0 {
					ui.Box().Style(s.Height(1), s.Background(s.Palette.Border))
				}
				v.row(e, r.Pending)
			}
		})
	}
	if r.LastWrite != nil && r.Pending == nil {
		last := r.LastWrite
		asking := ui.NewSignal(false)
		ui.Row().Style(line).Children(func() {
			ui.Text("上次写入 · "+names(last)).Style(muted, s.Grow(1), s.BreakAll(true))
			ui.Button("恢复到上次写入前").Key("mcp-restore").OnClick(func() { asking.Set(true) })
		})
		scope := hostNames(last.Targets)
		if len(last.Targets) == 0 {
			// 旧登记的单槽只对应 Claude Code。
			scope = "Claude Code"
		}
		confirm(asking, "恢复", "将恢复 "+names(last)+" 上次写入前的关联登记和以下个人配置原件（"+scope+"）。其他服务器的登记不变。", func() {
			v.resolve(mcp.Restore, last.Operation, "")
		})
	}
}

func names(c *mcp.RegistrationChange) string {
	if c.Before == nil {
		return c.After.Server.Name
	}
	if c.After == nil || c.After.Server.Name == c.Before.Server.Name {
		return c.Before.Server.Name
	}
	return c.Before.Server.Name + " → " + c.After.Server.Name
}

func changeID(c *mcp.RegistrationChange) string {
	if c.Before != nil {
		return c.Before.Server.ID
	}
	return c.After.Server.ID
}

func pendingTitle(c *mcp.RegistrationChange) string {
	switch {
	case c.Operation.RestoreOf != "":
		return "恢复未完成"
	case c.After == nil:
		return "移除未完成"
	case c.Before == nil:
		return "添加未完成"
	case c.Before.Server.Enabled && !c.After.Server.Enabled:
		return "暂停未完成"
	case !c.Before.Server.Enabled && c.After.Server.Enabled:
		return "启用未完成"
	case c.Before.Server.Name != c.After.Server.Name:
		return "改名未完成"
	default:
		return "变更未完成"
	}
}

func (v screen) pending(p *mcp.Pending, entries []mcp.Entry) {
	c := &p.Change
	id := changeID(c)
	var facts map[mcp.AgentHost]mcp.HostStatus
	for _, e := range entries {
		if e.Server.ID == id {
			facts = e.Hosts
		}
	}
	ui.Column().Style(card, s.Padding(14), s.Gap(6)).Children(func() {
		ui.Text(pendingTitle(c)+" · "+names(c)).Style(s.FontWeight(s.Bold), s.BreakAll(true))
		ui.Text("请先处理以下宿主，再修改资源库。").Style(muted)
		cancel := false
		for _, h := range hosts {
			d, ok := p.Hosts[h.id]
			if !ok {
				continue
			}
			detail := h.name + " · " + names(c)
			switch {
			case d.Evidence == mcp.Written:
				detail += " · 只需完成登记"
			case d.Evidence == mcp.WriteUnknown:
				detail += " · 入口未核实，仍可能调用。结束后保留现场，不再认领争议入口。"
			case facts[h.id].State == mcp.Managed:
				detail = h.name + " · " + d.Target.Name + " 入口仍在，仍可能调用"
			default:
				detail += " · 尚未写入"
			}
			ui.Text(detail).Role(ui.RoleStatus).Style(s.BreakAll(true))
			if h.id == personal.Pi && d.Problem != nil && d.Problem.Code == mcp.NameConflict {
				ui.Text("Pi 将连字符和下划线视作相同。请同时核对等价名称。").Style(muted)
			}
			if d.Problem != nil {
				problem(d.Problem)
			}
			ui.Row().Style(line).Children(func() {
				for _, kind := range d.Actions {
					if kind == mcp.Cancel {
						cancel = true
						continue
					}
					label := map[mcp.ResolutionKind]string{
						mcp.Retry: "重试", mcp.CompleteRegistration: "完成登记", mcp.KeepHost: "保留现场并结束",
					}[kind]
					ui.Button(label + " · " + h.name).Key("mcp-" + string(kind) + "-" + id + "-" + string(h.id)).OnClick(func() {
						v.resolve(kind, d.Target.Operation, h.id)
					})
				}
			})
		}
		if cancel {
			ui.Button("取消操作").Key("mcp-cancel").OnClick(func() { v.resolve(mcp.Cancel, c.Operation, "") })
		}
	})
}

func (v screen) row(e mcp.Entry, pending *mcp.Pending) {
	server := e.Server
	affected := pending != nil && changeID(&pending.Change) == server.ID
	globalBlocked := pending != nil
	for _, fact := range e.Hosts {
		globalBlocked = globalBlocked || fact.Problem != nil || fact.Unverified
	}
	apply := func(kind mcp.ChangeKind, host mcp.AgentHost) {
		v.show(v.api.Submit(mcp.Action{Change: &mcp.Change{Kind: kind, ServerID: server.ID, Before: &e, Host: host}}))
	}
	ui.Column().Role(ui.RoleListItem).Style(s.Padding(14), s.Gap(9)).Children(func() {
		ui.Row().Style(line).Children(func() {
			ui.Text(">_").Style(s.Background(s.Palette.SurfaceHover), s.Padding(10), s.Radius(8), s.FontWeight(s.Bold))
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(4), s.Align(s.Start)).Children(func() {
				ui.ButtonBase().Label("编辑 " + server.Name).Key("mcp-edit-" + server.ID).Disabled(globalBlocked).OnClick(func() { v.editing.Set(&e) }).Children(func() {
					ui.Text(server.Name).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.BreakAll(true))
				})
				ui.Text(fmt.Sprintf("直连 · %s · %d 个参数 · %d 个环境变量引用", server.Command, len(server.Arguments), len(server.Environment))).Style(muted, s.BreakAll(true))
			})
			summary := fmt.Sprintf("已分配给 %d 个宿主", len(server.Assignments))
			switch {
			case affected:
				summary = pendingTitle(&pending.Change)
			case globalBlocked && pending == nil:
				summary = "需要处理"
			case !server.Enabled:
				summary = "已暂停"
			case len(server.Assignments) == 0:
				summary = "仅在资源库"
			}
			ui.Text(summary).Role(ui.RoleStatus).Style(muted)
			ui.Switch(ui.NewSignal(server.Enabled), "").Key("mcp-enable-" + server.ID).Label("启用 " + server.Name).Disabled(globalBlocked).OnChange(func() {
				if server.Enabled {
					apply(mcp.Pause, "")
				} else {
					for _, h := range hosts {
						if _, selected := server.Assignments[h.id]; selected {
							if reason := referenceLimit(h.id, environmentText(&server)); reason != "" {
								v.show(v.current.Peek().Snapshot, &mcp.Failure{Code: mcp.InvalidField, Field: server.Name, Reason: reason})
								return
							}
						}
					}
					apply(mcp.Resume, "")
				}
			})
		})
		env := environmentText(&server)
		ui.Row().Style(line, s.Wrap(true)).Children(func() {
			for _, h := range hosts {
				fact := e.Hosts[h.id]
				_, assigned := server.Assignments[h.id]
				kind := mcp.Assign
				label := "分配给 "
				if fact.Unverified {
					label = "重新分配给 "
				} else if assigned {
					kind = mcp.Revoke
				}
				ui.Column().Style(s.Gap(4), s.Align(s.Center), s.Grow(1)).Children(func() {
					toggle := ui.Toggle(ui.NewSignal(assigned), "").Label(label + h.name + " · " + server.Name).Key("mcp-assign-" + server.ID + "-" + string(h.id))
					toggle.Disabled(pending != nil || fact.Problem != nil && !fact.Unverified).OnChange(func() {
						if reason := referenceLimit(h.id, env); kind == mcp.Assign && reason != "" {
							v.show(v.current.Peek().Snapshot, &mcp.Failure{Code: mcp.InvalidField, Field: server.Name, Reason: reason})
							return
						}
						apply(kind, h.id)
					}).Children(func() {
						if h.id == personal.Pi {
							ui.Icon(h.icon).Style(s.Width(16), s.Height(16))
						} else {
							ui.Image(h.icon).Style(s.Width(16), s.Height(16))
						}
						text := h.name
						if assigned {
							text = "✓ " + text
						}
						ui.Text(text)
					})
					text := configuration(fact, assigned, server.Enabled)
					if fact.Unverified {
						text = "清空争议入口后点此重新分配"
					}
					if affected {
						d, waiting := pending.Hosts[h.id]
						switch {
						case waiting && d.Evidence == mcp.Written:
							text = "待完成登记"
						case waiting && d.Evidence == mcp.WriteUnknown:
							text = "入口未核实"
						case waiting && fact.State == mcp.Managed:
							text = d.Target.Name + " 入口仍在"
						case waiting:
							text = "需要处理"
						case assigned && fact.State == mcp.Missing && pending.Change.After == nil:
							text = "已撤下"
						case fact.State == mcp.Managed:
							text = "已写入 " + server.Name
						}
					}
					ui.Text(text).Role(ui.RoleStatus).Style(muted, s.BreakAll(true))
				})
			}
		})
		for _, h := range hosts {
			fact := e.Hosts[h.id]
			if affected {
				if _, waiting := pending.Hosts[h.id]; waiting {
					continue
				}
			}
			if fact.Problem != nil {
				ui.Text(h.name + " · " + server.Name).Style(s.FontWeight(s.Semibold))
				problem(fact.Problem)
			}
		}
	})
}
