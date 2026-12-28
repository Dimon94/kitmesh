package panel

import (
	"fmt"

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
	var initial definition.DraftInput = definition.FormInput{Type: "stdio"}
	mode := ui.NewSignal(0)
	if editing {
		var err error
		initial, err = definition.Render(server.Definition, definition.Form)
		if err != nil {
			initial, err = definition.Render(server.Definition, definition.JSON)
			if err != nil {
				ui.Text("无法读取服务器定义。请取消后重新核对。").Role(ui.RoleAlert)
				ui.Button("取消").Key("mcp-dismiss").OnClick(func() { v.editing.Set(nil) })
				return
			}
			mode.Set(1)
		}
	}
	input := ui.NewSignalFunc(initial, nil)
	editor := editorInput{warning: ui.NewSignal[*mcp.Failure](nil)}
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
			editor.report(&message)
			return
		}
		closeEditor()
		v.show(snapshot, err)
	}
	dialog.Style(s.Width(560), s.MaxWidth(s.Percent(96)), s.Height(730), s.MaxHeight(s.Percent(96)), s.Gap(10)).Label(title)
	ui.Row().Style(line, s.NoShrink(true)).Children(func() {
		ui.Text(title).Style(heading, s.Grow(1), s.MinWidth(0), s.MaxLines(2))
		switcher := ui.Segmented(mode, "表单", "JSON")
		switcher.Label("编辑方式")
		switcher.Choice(0).Key("mcp-show-form")
		switcher.Choice(1).Key("mcp-show-json")
	})
	editor.switchMode(mode, input, editing)
	selection := hostNames(server.Assignments)
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(6), s.Padding(3, 5, 8)).Children(func() {
		ui.DynamicOnFunc(input.Get, editor.draw, nil)
		if editing {
			impact := "仅在资源库，保留当前开关。"
			if selection != "" {
				impact = "已启用，保留当前分配（" + selection + "）。"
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
		ui.Text("只添加可信命令和地址。普通文本会明文保存，令牌请用变量引用。").Style(muted, s.BreakAll(true))
	})
	ui.DynamicOn(editor.warning.Get, func(f *mcp.Failure) {
		if f == nil {
			return
		}
		where := ""
		if editor.raw != nil && f.Field != "" {
			where = f.Field + " · "
		}
		if f.Line > 0 {
			where += fmt.Sprintf("第 %d 行第 %d 列 · ", f.Line, f.Column)
		}
		alert := ui.Text(where+f.Reason+f.Remedy).Key("mcp-error").Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.BreakAll(true), s.NoShrink(true))
		if field, ok := editor.fields[editor.target(f)]; ok {
			field.ErrorMessage(alert)
		}
	})
	ui.Row().Style(line, s.NoShrink(true)).Children(func() {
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
			confirm(asking, "移除", impact+"其他服务器不变。未保存的编辑将丢弃。", func() {
				submit(mcp.Change{Kind: mcp.Remove, ServerID: server.ID})
			})
		}
		ui.Box().Style(s.Grow(1))
		ui.Button("取消").Key("mcp-dismiss").OnClick(closeEditor)
		ui.PrimaryButton(save).Key("mcp-save").OnClick(func() {
			assigned := map[mcp.AgentHost]struct{}{}
			if !editing {
				for _, h := range hosts {
					if picks[h.id].Peek() {
						assigned[h.id] = struct{}{}
					}
				}
			}
			submit(mcp.Change{Kind: kind, ServerID: server.ID, Draft: mcp.Draft{Input: editor.read(), Assigned: assigned}})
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
