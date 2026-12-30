package panel

import (
	"fmt"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (v *screen) editor(entry *mcp.Entry, dialog ui.Element) {
	currentEntry := ui.NewSignal(entry)
	importing := ui.NewSignal(false)
	closeEditor := func() { v.editing.Set(nil) }

	server := &entry.Server
	editing := server.ID != ""
	title, save, kind := "新的 MCP 服务器", "添加", mcp.Add
	if editing {
		title, save, kind = "编辑 "+server.Name, "保存", mcp.Edit
	}
	picks := map[mcp.AgentHost]*ui.Signal[bool]{}
	var initial definition.DraftInput = definition.FormInput{Type: "stdio"}
	initialMode := 0
	if editing {
		var err error
		initial, err = definition.Render(server.Definition, definition.Form)
		if err != nil {
			initial, err = definition.Render(server.Definition, definition.JSON)
			if err != nil {
				ui.Text("无法读取服务器定义。请取消后重新核对。").Role(ui.RoleAlert)
				ui.Button("取消").Key("mcp-dismiss").OnClick(closeEditor)
				return
			}
			initialMode = 1
		}
	}
	mode := ui.NewSignal(initialMode)
	input := ui.NewSignalFunc(initial, nil)
	editor := editorInput{warning: ui.NewSignal[*mcp.Failure](nil)}
	initialAuth := 0
	if server.OAuth.Enabled {
		initialAuth = 1
	}
	authMode := ui.NewSignal(initialAuth)
	client := ui.NewSignal(server.OAuth.ClientID)
	editor.httpAuth = func(address *ui.Signal[string]) { v.authEditor(entry, authMode, client, address) }
	enabledSig := ui.NewSignal(server.Enabled)
	directSig := ui.NewSignal(server.Direct)

	saveWait := v.waitSlot(ui.NewSignal(false))
	pauseWait := v.waitSlot(ui.NewSignal(false))
	directWait := v.waitSlot(ui.NewSignal(false))
	closeAfterSave := false
	ui.Watch(saveWait.visible.Get, func(on, _ bool) {
		if !on && closeAfterSave && v.editing.Peek() == entry {
			closeEditor()
		}
	})
	policyError := ui.NewSignal("")
	submit := func(change mcp.Change) {
		if pauseWait.visible.Peek() || saveWait.visible.Peek() || directWait.visible.Peek() {
			return
		}
		var wait *waitSlot
		switch change.Kind {
		case mcp.Pause, mcp.Resume:
			wait = pauseWait
		case mcp.SetServerRoute:
			wait = directWait
		case mcp.Add, mcp.Edit, mcp.SetToolPolicy:
			wait = saveWait
		}
		if editing {
			change.Before = currentEntry.Peek()
		}
		v.submit(server.ID, mcp.Action{Change: &change}, wait, func(r *result) {
			if v.editing.Peek() != entry {
				return
			}
			// 仅本次交付产生的待办转到列表。持锁失败和陈旧提交保留草稿。
			if r.problem != nil && (change.Kind == mcp.SetToolPolicy || r.Pending == nil || r.problem.Code == mcp.RegistrationChanged) {
				message := *r.problem
				if editing && message.Code == mcp.RegistrationChanged {
					message.Remedy = "请点「取消」退出编辑，再点「重新核对」，打开最新登记后重新确认。"
				}
				for _, updated := range v.current.Peek().Entries {
					if updated.Server.ID == server.ID {
						enabledSig.Set(updated.Server.Enabled)
						directSig.Set(updated.Server.Direct)
					}
				}
				if change.Kind == mcp.SetToolPolicy {
					policyError.Set(policyProblem(change, message))
					return
				}
				editor.report(&message)
				return
			}
			inPlace := change.Kind == mcp.Pause || change.Kind == mcp.Resume || change.Kind == mcp.SetServerRoute
			if !inPlace || r.Pending != nil {
				if saveWait.visible.Peek() {
					closeAfterSave = true
					return
				}
				closeEditor()
				return
			}
			editor.warning.Set(nil)
			for _, updated := range r.Entries {
				if updated.Server.ID == server.ID {
					currentEntry.Set(&updated)
					enabledSig.Set(updated.Server.Enabled)
					directSig.Set(updated.Server.Direct)
					break
				}
			}
		})
	}

	saving := func() bool {
		return v.busyKeys.Get()[server.ID] || saveWait.visible.Get() || pauseWait.visible.Get() || directWait.visible.Get()
	}
	page := ui.NewSignal(0)
	tools := func() bool { return page.Get() == 1 }
	dialog.Style(transition(uimotion.Detail), s.Width(640), s.MaxWidth(s.Percent(96)), s.Height(740), s.MaxHeight(s.Percent(96)), s.Gap(10)).Label(title)
	ui.Row().Disabled(saving).Style(line, s.NoShrink(true)).Children(func() {
		ui.Text(title).Style(heading, s.Grow(1), s.MinWidth(0), s.MaxLines(2))
		if !editing && v.discovery != nil && v.sourceLib != nil {
			ui.Button("从已有配置导入").Key("mcp-import-open").OnClick(func() { importing.Set(true) })
		}
		if editing {
			tabs := ui.Segmented(page, "连接与认证", "工具策略")
			tabs.Label("服务器设置")
			tabs.Choice(1).Key("mcp-tools")
		}
		ui.Row().Hidden(tools).Children(func() {
			switcher := ui.Segmented(mode, "表单", "JSON")
			switcher.Label("编辑方式")
			switcher.Choice(0).Key("mcp-show-form")
			switcher.Choice(1).Key("mcp-show-json")
		})
	})
	editor.switchMode(mode, input, editing)

	if editing {
		v.toolEditor(entry, currentEntry, tools, saving, saveWait, policyError, submit)
	}
	ui.Column().Hidden(tools).Style(s.Grow(1), s.MinHeight(0), s.Gap(10)).Children(func() {
		if editing {
			v.editorStatusStrip(currentEntry, enabledSig, directSig, pauseWait, directWait, submit)
		}

		ui.ScrollView().Disabled(func() bool { return saving() && v.logins[server.ID] == nil }).Style(s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(3, 5, 8)).Children(func() {
			if editing {
				v.editorTestResult(currentEntry)
			}
			ui.DynamicOnFunc(input.Get, editor.draw, nil)
			if editing {
				ui.Text(func() string {
					cur := currentEntry.Get()
					sel := hostNames(cur.Server.Assignments)
					impact := "仅在资源库，保留当前开关。"
					if sel != "" {
						impact = "已启用，保留当前分配（" + sel + "）。"
						if !cur.Server.Enabled {
							impact = "已暂停，保存只更新登记。恢复后将写入 " + sel + "。"
						}
					}
					return impact + "请在列表中调整分配。"
				}).Style(muted, s.BreakAll(true))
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
				// 异步回执可能早于表单解禁。每条错误只定位一次。
				focused := false
				ui.Watch(saving, func(busy, _ bool) {
					if !busy && !focused {
						field.Focus()
						field.ScrollIntoView(ui.ScrollIntoViewOptions{})
						focused = true
					}
				})
			}
		})

		ui.Row().Style(line, s.NoShrink(true)).Children(func() {
			if editing {
				asking := ui.NewSignal(false)
				ui.Button("移除").Key("mcp-remove").Disabled(v.blocked(server.ID)).Style(s.TextColor(s.Palette.Danger)).OnClick(func() { asking.Set(true) })
				confirmDynamic(asking, v.blocked(server.ID), "移除", func() string {
					cur := currentEntry.Peek()
					sel := hostNames(cur.Server.Assignments)
					impact := "只移除资源库中的 " + cur.Server.Name + "。"
					if sel != "" && !cur.Server.Enabled {
						impact += "已暂停的分配也将移除（" + sel + "）。"
					}
					if sel != "" && cur.Server.Enabled {
						impact = "将移除 " + cur.Server.Name + " 的资源库登记和 " + sel + " 个人入口。"
					}
					return impact + "其他服务器不变。未保存的编辑将丢弃。"
				}, func() {
					submit(mcp.Change{Kind: mcp.Remove, ServerID: server.ID})
				})
			}
			ui.Box().Style(s.Grow(1))
			ui.Button("取消").Key("mcp-dismiss").Disabled(saving).OnClick(closeEditor)
			saveWait.overlay(func() {
				ui.PrimaryButton("").Label(save).Style(s.Width(112)).Key("mcp-save").AccessDisabled(saving).Disabled(v.reloading.Get).OnClick(func() {
					assigned := map[mcp.AgentHost]struct{}{}
					if !editing {
						for _, h := range hosts {
							if picks[h.id].Peek() {
								assigned[h.id] = struct{}{}
							}
						}
					}
					if saving() {
						return
					}
					draft := mcp.Draft{Input: editor.read(), Assigned: assigned}
					settings := mcp.OAuthSettings{}
					if authMode.Peek() == 1 {
						settings = mcp.OAuthSettings{Enabled: true, ClientID: client.Peek()}
						if form, ok := draft.Input.(definition.FormInput); ok && form.Type != "http" {
							settings = mcp.OAuthSettings{}
						}
					}
					draft.OAuth = &settings
					submit(mcp.Change{Kind: kind, ServerID: server.ID, Draft: draft})
				}).Children(func() {
					ui.Text(save).Style(s.When(saveWait.visible.Get, s.Opacity(0)))
				})
			}, func() {
				waitSpinner(14, "正在保存", primaryWaitColor())
			})
		})

	})
	if !editing && v.discovery != nil && v.sourceLib != nil {
		instantDismiss(importing)
		ui.Dialog(importing, func(importDialog ui.Element) {
			importDialog.Style(transition(uimotion.Dialog), s.Width(540), s.MaxWidth(s.Percent(96)), s.Height(560), s.MaxHeight(s.Percent(96)), s.Gap(10)).Label("从已有配置导入")
			v.importView(func() { importing.Set(false) }, func() {
				importing.Set(false)
				closeEditor()
			})
		})
	}
}

func (v *screen) editorStatusStrip(currentEntry *ui.Signal[*mcp.Entry], enabledSig, directSig *ui.Signal[bool], pauseWait, directWait *waitSlot, submit func(mcp.Change)) {
	entry := currentEntry.Peek()
	server := entry.Server
	testErr := ui.NewSignal("")
	ui.Column().Style(card, s.Padding(8, 12), s.Gap(6), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					if enabledSig.Get() {
						return "状态 · 已启用"
					}
					return "状态 · 已暂停"
				}).Role(ui.RoleStatus).Style(s.FontSize(13), s.FontWeight(s.Semibold))
				ui.Text("暂停会撤下已分配宿主的入口并保留分配选择。").Style(muted)
			})
			if v.run != nil {
				ui.DynamicOn(func() uint64 {
					_ = currentEntry.Get()
					return v.runSeq.Get()
				}, func(uint64) {
					cur := currentEntry.Peek()
					if cur == nil {
						return
					}
					rr := v.runRowFor(cur.Server.ID)
					inFlight := rr.Phase == run.Queued || rr.Phase == run.Running || rr.Phase == run.Stopping || rr.Phase == run.Cleaning
					switch {
					case inFlight:
						ui.Button("取消测试").Key("mcp-test-cancel").OnClick(func() {
							testErr.Set("")
							v.run.Cancel()
							v.syncRunRows()
						})
					case rr.Phase == run.Blocked:
						ui.Button("重新检查清理").Key("mcp-test-check-" + cur.Server.ID).OnClick(func() {
							testErr.Set("")
							if err := v.run.CheckRelease(cur.Server.ID); err != nil {
								testErr.Set(err.Error())
							}
							v.syncRunRows()
						})
					default:
						btnLabel := "测试连接"
						if rr.Phase == run.Passed || rr.Phase == run.Failed || rr.Phase == run.Auth || rr.Phase == run.Canceled {
							btnLabel = "重新连接"
						}
						ui.Button(btnLabel).Key("mcp-test-" + cur.Server.ID).OnClick(func() {
							testErr.Set("")
							if err := v.startTest(*cur); err != nil {
								testErr.Set(err.Error())
							}
						})
					}
				})
			}
			pauseWait.overlay(func() {
				ui.Switch(enabledSig, "").Style(s.When(pauseWait.visible.Get, s.Opacity(0))).Key("mcp-enable-" + server.ID).Label("启用 " + server.Name).AccessDisabled(v.blocked(server.ID)).Disabled(v.reloading.Get).OnChange(func() {
					cur := currentEntry.Peek()
					enabledSig.Set(cur.Server.Enabled)
					kind := mcp.Pause
					if !cur.Server.Enabled {
						kind = mcp.Resume
					}
					submit(mcp.Change{Kind: kind, ServerID: cur.Server.ID})
				})
			}, func() { uimotion.SpinnerIcon(16, "正在更新启用状态") })
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.Padding(6, 0, 0, 0)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				ui.Text("单项直连").Style(s.FontSize(12), s.FontWeight(s.Semibold))
				ui.Text("直连时仅该服务器直接写入宿主配置").Style(muted)
			})
			directWait.overlay(func() {
				ui.Switch(directSig, "").Style(s.When(directWait.visible.Get, s.Opacity(0))).Key("mcp-direct-" + server.ID).Label("单项直连 " + server.Name).AccessDisabled(v.blocked(server.ID)).Disabled(v.reloading.Get).OnChange(func() {
					cur := currentEntry.Peek()
					directSig.Set(cur.Server.Direct)
					submit(mcp.Change{
						Kind:      mcp.SetServerRoute,
						ServerID:  cur.Server.ID,
						Direct:    !cur.Server.Direct,
						KeepAlive: cur.Server.KeepAlive,
					})
				})
			}, func() { uimotion.SpinnerIcon(16, "正在更新单项直连") })
		})
		ui.DynamicOn(testErr.Get, func(msg string) {
			if msg != "" {
				ui.Text(msg).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
			}
		})
	})
}

func (v *screen) editorTestResult(currentEntry *ui.Signal[*mcp.Entry]) {
	if v.run == nil {
		return
	}
	ui.DynamicOn(func() uint64 {
		_ = currentEntry.Get()
		return v.runSeq.Get()
	}, func(uint64) {
		cur := currentEntry.Peek()
		if cur == nil {
			return
		}
		rr := v.runRowFor(cur.Server.ID)
		if rr.Phase == "" || rr.Phase == run.Idle {
			return
		}
		ui.Column().Style(card, s.Padding(8, 12), s.Gap(4), s.NoShrink(true)).Children(func() {
			ui.Text(testPhaseSummary(rr)).Role(ui.RoleStatus).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.BreakAll(true))
			if rr.Problem != nil {
				ui.Text(rr.Problem.Error()).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
			}
			if rr.Phase == run.Passed {
				if len(rr.Tools) == 0 {
					ui.Text("未返回工具。").Style(muted)
				} else {
					for _, tool := range rr.Tools {
						lineText := tool.Name
						if tool.Description != "" {
							lineText += " — " + tool.Description
						}
						ui.Text(lineText).Style(s.FontSize(12), s.BreakAll(true))
					}
				}
			}
		})
	})
}

func testPhaseSummary(rr run.Row) string {
	switch rr.Phase {
	case run.Queued:
		return "排队中，等待测试槽位…"
	case run.Running:
		return "正在建立短会话并读取工具清单…"
	case run.Stopping:
		return "正在停止连接测试…"
	case run.Cleaning:
		return "正在清理临时会话资源…"
	case run.Blocked:
		return "清理受阻，请释放占用后重新检查。"
	case run.Passed:
		return fmt.Sprintf("测试通过 · 共 %d 个只读工具", len(rr.Tools))
	case run.Auth:
		return "需要认证"
	case run.Failed:
		if txt, _ := runStatusLabel(rr); txt != "" {
			return txt
		}
		return "连接失败"
	case run.Canceled:
		return "测试已取消"
	default:
		return "按需测试当前已保存配置，仅列举工具，不执行工具调用。"
	}
}

func confirm(open *ui.Signal[bool], blocked func() bool, action, detail string, accept func()) {
	confirmDynamic(open, blocked, action, func() string { return detail }, accept)
}

func confirmDynamic(open *ui.Signal[bool], blocked func() bool, action string, detail func() string, accept func()) {
	instantDismiss(open)
	ui.Dialog(open, func(dialog ui.Element) {
		dialog.Style(transition(uimotion.Dialog), s.Width(390), s.MaxWidth(s.Percent(96))).Label("确认" + action)
		ui.Text("确认" + action + "？").Style(heading)
		ui.Text(detail()).Style(s.BreakAll(true))
		ui.Row().Style(line, s.Justify(s.End)).Children(func() {
			ui.Button("取消").Label("取消" + action).Key("mcp-back").OnClick(func() { open.Set(false) })
			ui.Button("确认" + action).Key("mcp-confirm").Disabled(blocked).Style(s.TextColor(s.Palette.Danger)).OnClick(func() { open.Set(false); accept() })
		})
	})
}
