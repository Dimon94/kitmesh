package panel

import (
	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (v screen) editor(entry *mcp.Entry, dialog ui.Element) {
	server := &entry.Server
	editing := server.ID != ""
	title, save, kind := "新的 MCP 服务器", "添加", mcp.Add
	if editing {
		title, save, kind = "编辑 "+server.Name, "保存", mcp.Edit
	}
	picks := map[mcp.AgentHost]*ui.Signal[bool]{}
	form := definition.FormInput{Type: "stdio"}
	var initialWarning *mcp.Failure
	if editing {
		rendered, err := definition.Render(server.Definition, definition.Form)
		if err == nil {
			form, _ = rendered.(definition.FormInput)
		} else {
			initialWarning = &mcp.Failure{Code: mcp.InvalidField, Reason: err.Error()}
		}
	}
	name := ui.NewSignal(server.Name)
	command := ui.NewSignal(form.CommandLine)
	env := ui.NewSignal(form.Environment)
	warning := ui.NewSignal(initialWarning)
	invalid := func(field string) func() bool {
		return func() bool { f := warning.Get(); return f != nil && f.Field == field }
	}
	closeEditor := func() { v.editing.Set(nil) }
	submit := func(change mcp.Change) {
		if editing {
			change.Before = entry
		}
		snapshot, err := v.api.Submit(mcp.Action{Change: &change})
		if f, ok := err.(*mcp.Failure); ok && snapshot.Pending == nil {
			message := *f
			if editing && f.Code == mcp.RegistrationChanged {
				message.Remedy = "请点「取消」退出编辑，再点「重新核对」，打开最新登记后重新确认。"
			}
			warning.Set(&message)
			return
		}
		closeEditor()
		v.show(snapshot, err)
	}
	dialog.Style(s.Width(550), s.MaxWidth(s.Percent(96)), s.Gap(9)).Label(title)
	ui.Text(title).Style(heading)
	ui.Text("名称")
	ui.TextInput(name).Placeholder("如 local-echo").Label("名称").Key("mcp-name").Invalid(invalid("name")).Style(s.Height(34))
	ui.Text("命令")
	ui.TextInput(command).Placeholder(`demo-mcp "blue sky" ""`).Label("命令").Key("mcp-command").Invalid(invalid("command")).Style(s.Height(34))
	ui.Text("环境变量引用（可选）")
	ui.TextArea(env).Placeholder("MODE=${TEST_MODE}").Label("环境变量引用").Key("mcp-env").Invalid(invalid("env")).Style(s.Height(62))
	selection := hostNames(server.Assignments)
	if editing {
		impact := "仅在资源库。"
		if selection != "" {
			impact = "保存将更新 " + selection + " 的个人入口。"
			if !server.Enabled {
				impact = "已暂停，保存只更新登记。恢复后将写入 " + selection + "。"
			}
		}
		ui.Text(impact+"请在列表中调整分配。").Style(muted, s.BreakAll(true))
	} else {
		ui.Text("个人分配 · 全部取消可仅入库").Style(muted)
		ui.Row().Style(line, s.Wrap(true)).Children(func() {
			for _, h := range hosts {
				picks[h.id] = ui.NewSignal(h.id == personal.Claude)
				ui.Checkbox(picks[h.id], h.name).Label(h.name + " · 个人").Key("mcp-assigned-" + string(h.id))
			}
		})
	}
	ui.Text("启用并分配后，宿主可在新会话中执行此命令。请只添加可信命令。").Style(muted)
	ui.DynamicOn(warning.Get, func(f *mcp.Failure) {
		if f == nil {
			return
		}
		if f.Field == "name" || f.Field == "command" || f.Field == "env" {
			ui.Text(f.Reason + f.Remedy).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger))
		} else {
			problem(f)
		}
	})
	ui.Row().Style(line).Children(func() {
		if editing {
			asking := ui.NewSignal(false)
			ui.Button("移除").Key("mcp-remove").Style(s.TextColor(s.Palette.Danger)).OnClick(func() { asking.Set(true) })
			impact := "只移除资源库中的 " + server.Name + "。"
			if selection != "" && !server.Enabled {
				impact += "已暂停的分配也将移除（" + selection + "）。"
			}
			if selection != "" && server.Enabled {
				impact = "将移除 " + server.Name + " 的资源库登记和 " + selection + " 个人入口。"
			}
			confirm(asking, "移除", impact+"命令原件和其他服务器不变。未保存的编辑将丢弃。", func() {
				submit(mcp.Change{Kind: mcp.Remove, ServerID: server.ID})
			})
		}
		ui.Box().Style(s.Grow(1))
		ui.Button("取消").Key("mcp-dismiss").OnClick(closeEditor)
		ui.PrimaryButton(save).Key("mcp-save").Disabled(initialWarning != nil).OnClick(func() {
			assigned := map[mcp.AgentHost]struct{}{}
			if !editing {
				for _, h := range hosts {
					if picks[h.id].Peek() {
						assigned[h.id] = struct{}{}
					}
				}
			}
			input := form
			input.Name, input.CommandLine, input.Environment = name.Peek(), command.Peek(), env.Peek()
			submit(mcp.Change{Kind: kind, ServerID: server.ID, Draft: mcp.Draft{Input: input, Assigned: assigned}})
		})
	})
}

func confirm(open *ui.Signal[bool], action, detail string, accept func()) {
	ui.Dialog(open, func(dialog ui.Element) {
		dialog.Style(s.Width(390), s.MaxWidth(s.Percent(96))).Label("确认" + action)
		ui.Text("确认" + action + "？").Style(heading)
		ui.Text(detail).Style(s.BreakAll(true))
		ui.Row().Style(line, s.Justify(s.End)).Children(func() {
			ui.Button("取消").Label("取消" + action).Key("mcp-back").OnClick(func() { open.Set(false) })
			ui.Button("确认" + action).Key("mcp-confirm").Style(s.TextColor(s.Palette.Danger)).OnClick(func() { open.Set(false); accept() })
		})
	})
}
