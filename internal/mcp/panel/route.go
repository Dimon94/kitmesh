package panel

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const routeBusyKey = "__route__"

// 只在队列内访问 Router。界面使用本次读回的地址，不在构建时等待路由锁。
func (v *screen) readEndpoints(r *result) {
	r.endpoints = make(map[mcp.AgentHost]string, len(hosts))
	for _, h := range hosts {
		r.endpoints[h.id] = v.ctrl.router.Endpoint(h.id)
	}
}

func (r *result) address() string {
	addr, _, _ := strings.Cut(strings.TrimPrefix(r.endpoints[personal.Claude], "http://"), "/")
	return addr
}

func (c *Controller) startRoute(route mcp.RouteSettings) *mcp.Failure {
	if err := c.router.Start(route); err != nil {
		return routeFailure(route, err)
	}
	return nil
}

func routeFailure(route mcp.RouteSettings, err error) *mcp.Failure {
	f := &mcp.Failure{Code: mcp.WriteFailed, Field: "routeStart", Reason: "共享路由启动失败。", Remedy: "请检查本机监听地址后重试。"}
	if cause, ok := err.(*mcp.Failure); ok {
		f.Code = cause.Code
		if cause.Code == mcp.PortInUse {
			f.Reason = fmt.Sprintf("共享路由启动失败：127.0.0.1:%d 已被占用。", route.Port)
			f.Remedy = "未自动更换端口，已保持原配置不变。请释放端口或修改端口号后重试。"
		} else {
			f.Reason += cause.Reason
			f.Remedy = cause.Remedy
		}
	}
	return f
}

func (v *screen) reconcileRoute(r *result) {
	router := v.ctrl.router
	v.readEndpoints(r)
	if !r.Route.On || r.address() != fmt.Sprintf("127.0.0.1:%d", r.Route.Port) {
		_ = router.Stop()
		if r.Route.On {
			r.startErr = v.ctrl.startRoute(r.Route)
		}
		v.readEndpoints(r)
	} else {
		router.Reload(r.Snapshot)
	}
}

// Start 会读登记，必须先于 Save 的登记锁。部分关闭以保存后的总开关为准。
func (v *screen) saveRoute(next mcp.RouteSettings, confirmed mcp.AgentHost, w *waitSlot, finish func(*result)) {
	before := v.current.Peek().Route
	v.write(routeBusyKey, w, func() (mcp.Snapshot, error) {
		router := v.ctrl.router
		if next.On && router.Endpoint(personal.Claude) == "" {
			if f := v.ctrl.startRoute(next); f != nil {
				return mcp.Snapshot{}, f
			}
		}
		snap, err := v.api.Submit(mcp.Action{Change: &mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &before, Route: next, ConfirmedDisconnect: confirmed}})
		if err == nil && !snap.Route.On {
			_ = router.Stop()
		}
		return snap, err
	}, finish)
}

func routePill(fg, bg func() s.Color) s.Attr {
	return s.Of(s.TextColor(fg), s.Background(bg), s.BorderWidth(1), s.BorderColor(bg), s.Radius(5), s.Padding(1, 6), s.FontSize(11), s.NoShrink(true))
}
func directBadge() {
	ui.Text("单项直连").Style(routePill(tone(s.Hex("#2458ce"), s.Hex("#88bcff")), tone(s.Hex("#e8efff"), s.Hex("#1e3454"))))
}
func amber() func() s.Color     { return tone(s.Hex("#aa4900"), s.Hex("#ffbd52")) }
func warningBG() func() s.Color { return tone(s.Hex("#fff2e6"), s.Hex("#392c20")) }
func green() func() s.Color     { return tone(s.Hex("#087d42"), s.Hex("#53df90")) }

func routeIcon(h hostChoice, off bool, size float32) {
	c := ui.Current()
	ui.Image(func() ui.ImageSource {
		key := h.key
		if c.Scale().Get() > 1 {
			key += "@2x"
		}
		return hostLogo(key, off, c.Theme().Dark && h.id == personal.Pi)
	}).Style(s.Width(size), s.Height(size), s.NoShrink(true), s.When(off, s.Opacity(0.3)))
}

func (r *result) routeState(h hostChoice) string {
	switch r.RouteHosts[h.id].State {
	case mcp.RouteVerified:
		if r.endpoints[h.id] != "" {
			return "已连"
		}
		return "未运行"
	case mcp.RouteDisconnected:
		return "未连"
	default:
		return "待核实"
	}
}

func (v *screen) routeSwitch(w *waitSlot, key, label string, checked func() bool, change func(*waitSlot)) {
	state := ui.NewSignal(checked())
	ui.Watch(checked, func(on, _ bool) { state.Set(on) })
	w.overlay(func() {
		ui.Switch(state, "").Key("mcp-route-" + key).Label(label).Style(s.When(w.visible.Get, s.Opacity(0))).
			AccessDisabled(v.blocked(routeBusyKey)).Disabled(func() bool { return v.reloading.Get() || v.current.Get().Pending != nil }).
			OnChange(func() {
				state.Set(checked())
				if !v.busy(routeBusyKey) && !w.visible.Peek() {
					change(w)
				}
			})
	}, func() { uimotion.SpinnerIcon(16, "正在更新"+label) })
}

func (v *screen) routeBar() {
	ui.Row().Style(card, line, s.Height(44), s.Padding(0, 12)).Children(func() {
		ui.Dynamic(func() {
			r := v.current.Get()
			summary := r.Route.Name + " · 未开启"
			dot := func() s.Color { return s.Palette.TextMuted }
			if r.address() != "" {
				summary = r.Route.Name + " · " + r.address()
				dot = green()
			} else if r.startErr != nil {
				summary = r.Route.Name + " · 启动失败"
				dot = func() s.Color { return s.Palette.Danger }
			}
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dot))
			ui.Text("共享路由").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.NoShrink(true))
			ui.Text(summary).Style(muted, s.MaxLines(1), s.MinWidth(0))
			for _, h := range hosts {
				if r.routeState(h) == "待核实" {
					ui.Text("⚠ " + h.name + " 待核实").Style(routePill(amber(), warningBG()))
					break
				}
			}
			ui.Box().Style(s.Grow(1))
			ui.Row().Style(s.Align(s.Center), s.Gap(5), s.Padding(4, 8), s.Background(insetColor()), s.Radius(7), s.NoShrink(true)).Children(func() {
				for _, h := range hosts {
					state := r.routeState(h)
					routeIcon(h, state == "未连", 13)
					ui.Text(state).Label(h.name+" "+state).Style(muted, s.When(state == "待核实", s.TextColor(amber())))
				}
			})
		})
		ui.Button("管理路由").Key("mcp-route-manage").Style(s.Height(26), s.NoShrink(true)).OnClick(func() { v.routeOpen.Set(true) })
		v.routeSwitch(v.waitSlot(ui.NewSignal(false)), "toggle", "共享路由开关", func() bool { return v.current.Get().Route.On }, func(w *waitSlot) {
			next := v.current.Peek().Route
			next.On = !next.On
			if !next.On {
				next.Connected = nil
			}
			v.saveRoute(next, "", w, nil)
		})
	})
	ui.Dynamic(func() {
		if f := v.current.Get().startErr; f != nil {
			ui.Text(f.Reason+f.Remedy).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
		}
	})
}

func (v *screen) routeDialog(dialog ui.Element) {
	initial := v.current.Peek().Route
	name, port := ui.NewSignal(initial.Name), ui.NewSignal(strconv.Itoa(initial.Port))
	message := ui.NewSignal("")
	copied := ui.NewSignal("")
	busy := v.blocked(routeBusyKey)
	// 外部刷新只更新未编辑字段。失败后保留输入。
	saved := initial
	ui.Watch(v.current.Get, func(r, _ *result) {
		if name.Peek() == saved.Name {
			name.Set(r.Route.Name)
		}
		if port.Peek() == strconv.Itoa(saved.Port) {
			port.Set(strconv.Itoa(r.Route.Port))
		}
		saved = r.Route
	})
	copyText := func(text string) {
		v.uiCtx.WriteClipboardThen(text, func(err error) {
			if err != nil {
				copied.Set("复制失败，请手动复制地址。")
				return
			}
			copied.Set("已复制到剪贴板")
		})
	}
	submit := func(w *waitSlot, mutate func(*mcp.RouteSettings)) {
		if busy() || w.visible.Peek() || v.current.Peek().Pending != nil {
			return
		}
		next := v.current.Peek().Route
		next.Connected = maps.Clone(next.Connected)
		next.Name = strings.TrimSpace(name.Peek())
		next.Port, _ = strconv.Atoi(port.Peek())
		if next.Port < 1 || next.Port > 65535 {
			message.Set("端口号必须是 1 到 65535 之间的整数。")
			return
		}
		if mutate != nil {
			mutate(&next)
		}
		message.Set("")
		copied.Set("")
		v.saveRoute(next, "", w, func(r *result) {
			if !v.routeOpen.Peek() {
				return
			}
			if f := r.problem; f != nil {
				if f.Code == mcp.NameConflict {
					for _, h := range hosts {
						if string(h.id) == f.Field {
							message.Set(fmt.Sprintf("名称「%s」在 %s 配置文件中已被其他工具占用（不会覆盖原文件）。请改名为如 %s-hub 后重新接入。", next.Name, h.name, next.Name))
							return
						}
					}
				}
				if f.Field != "routeStart" {
					message.Set(f.Reason + f.Remedy)
				}
			}
		})
	}
	dialog.Style(transition(uimotion.Detail), s.Width(610), s.MaxWidth(s.Percent(96)), s.Height(660), s.MaxHeight(s.Percent(96)), s.Gap(10)).Label("管理共享路由")
	ui.Row().Style(line, s.NoShrink(true)).Children(func() {
		ui.Text("管理共享路由").Style(heading, s.Grow(1))
		ui.Dynamic(func() {
			r := v.current.Get()
			if addr := r.address(); addr != "" {
				ui.Text("运行中 · " + addr).Style(routePill(green(), tone(s.Hex("#e7f8ef"), s.Hex("#143626"))))
			} else if r.startErr != nil {
				ui.Text("启动失败").Style(s.TextColor(s.Palette.Danger))
			} else {
				ui.Text("未开启").Style(muted)
			}
		})
		v.routeSwitch(v.waitSlot(ui.NewSignal(false)), "dialog-toggle", "管理共享路由开关", func() bool { return v.current.Get().Route.On }, func(w *waitSlot) {
			submit(w, func(n *mcp.RouteSettings) {
				n.On = !n.On
				if !n.On {
					n.Connected = nil
				}
			})
		})
	})
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(2, 16, 8, 4)).Children(func() {
		ui.Column().Style(card, s.Padding(10, 12), s.Gap(7)).Children(func() {
			ui.Row().Style(s.Align(s.End), s.Gap(8)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(4)).Children(func() {
					ui.Text("路由名称").Style(muted)
					ui.TextInput(name).Label("路由名称").Key("mcp-route-name").Disabled(busy).Style(s.Height(30))
				})
				ui.Column().Style(s.Width(144), s.Gap(4)).Children(func() {
					ui.Text(func() string {
						if v.current.Get().address() != "" {
							return "停用路由后可修改端口"
						}
						return "本机端口"
					}).Style(muted)
					ui.TextInput(port).Label("本机端口").Key("mcp-route-port").Disabled(func() bool { return busy() || v.current.Get().address() != "" }).Style(s.Height(30))
				})
				apply := v.waitSlot(ui.NewSignal(false))
				apply.overlay(func() {
					ui.PrimaryButton("").Label("应用路由设置").Key("mcp-route-apply").Style(s.Width(86), s.Height(30)).AccessDisabled(busy).OnClick(func() { submit(apply, nil) }).Children(func() { ui.Text("应用").Hidden(apply.visible.Get) })
				}, func() { waitSpinner(14, "正在保存", primaryWaitColor()) })
				ui.Button("复制配置").Key("mcp-route-copy").Style(s.Height(30)).Disabled(func() bool { return v.current.Get().address() == "" }).OnClick(func() {
					r := v.current.Peek()
					var sections []string
					for _, h := range hosts {
						snippet, err := projection.RouteConfig(h.id, r.Route.Name, r.endpoints[h.id])
						if err != nil {
							message.Set("无法生成 " + h.name + " 的路由配置。")
							return
						}
						sections = append(sections, h.name+"\n"+snippet)
					}
					copyText(strings.Join(sections, "\n\n"))
				})
			})
			ui.Show(func() bool { return message.Get() != "" }, func() {
				ui.Text(message.Get).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
			})
			ui.Text("运行提示：App 没运行或端口被占时，已连接的宿主用不了经路由的工具。仅绑定 127.0.0.1。").Style(muted, s.Background(insetColor()), s.Padding(7, 10), s.Radius(7), s.BreakAll(true))
		})
		ui.Show(func() bool { return v.current.Get().startErr != nil }, func() {
			w := v.waitSlot(ui.NewSignal(false))
			ui.Row().Style(line, card, s.Padding(8)).Children(func() {
				ui.Text(func() string {
					if f := v.current.Get().startErr; f != nil {
						return f.Reason + f.Remedy
					}
					return ""
				}).Role(ui.RoleAlert).Style(s.Grow(1), s.Basis(0), s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
				w.overlay(func() {
					ui.Button("重试").Key("mcp-route-retry-start").AccessDisabled(busy).Style(s.Width(64), s.When(w.visible.Get, s.Opacity(0))).OnClick(func() { submit(w, func(n *mcp.RouteSettings) { n.On = true }) })
				}, func() { uimotion.SpinnerIcon(16, "正在重试") })
			})
		})
		v.routeRecovery(message)
		v.routeHosts(submit, copyText)
		v.routeDirect(message)
	})
	ui.Row().Style(line, s.NoShrink(true)).Children(func() {
		ui.Text(func() string {
			if copied.Get() != "" {
				return copied.Get()
			}
			return "断开宿主后将按最新分配自动恢复直连入口"
		}).Style(muted, s.Grow(1))
		ui.PrimaryButton("完成").Key("mcp-route-close").OnClick(func() { v.routeOpen.Set(false) })
	})
}

// 两个动作只重新读盘，不提交表单、不重放上次写入。保留现场后仍显示待核实徽标。
func (v *screen) routeRecovery(message *ui.Signal[string]) {
	names := func(state mcp.RouteState) string {
		var names []string
		r := v.current.Get()
		for _, h := range hosts {
			if r.RouteHosts[h.id].State == state {
				names = append(names, h.name)
			}
		}
		return strings.Join(names, "、")
	}
	ui.Show(func() bool { return names(mcp.RouteUncertain) != "" }, func() {
		ui.Column().Style(card, s.Background(warningBG()), s.Gap(6), s.Padding(10)).Children(func() {
			ui.Text(func() string {
				title := names(mcp.RouteUncertain) + " 待核实"
				if names(mcp.RouteVerified) != "" {
					return "路由接入部分完成 · " + title
				}
				return title
			}).Style(s.TextColor(amber()), s.FontWeight(s.Semibold))
			ui.Text(func() string {
				text := names(mcp.RouteUncertain) + " 上次写入结果尚未确认，或配置文件在外部被改过，本次未改动原文件。请点「重新检查」确认当前状态，或点「保留现场」暂不处理。"
				if verified := names(mcp.RouteVerified); verified != "" {
					text = verified + " 已生效；" + text
				}
				r := v.current.Get()
				for h := range r.Route.Connected {
					if r.RouteHosts[h].State == mcp.RouteUncertain {
						return text + "点击「按当前文件断开」并确认后，KitMesh 会先核对路由条目未被外部改动，再仅移除该配置文件中由 KitMesh 写入的路由条目，保留其他内容，并按最新分配恢复直连入口。"
					}
				}
				return text
			}).Style(s.BreakAll(true), s.FontSize(12))
			ui.Row().Style(line, s.Wrap(true), s.Justify(s.Start)).Children(func() {
				for _, action := range []struct {
					label, key string
					keep       bool
				}{{"重新检查", "mcp-route-recheck", false}, {"保留现场", "mcp-route-keep", true}} {
					w := v.waitSlot(ui.NewSignal(false))
					w.overlay(func() {
						ui.Button(action.label).Key(action.key).Style(s.Width(94), s.When(w.visible.Get, s.Opacity(0))).AccessDisabled(v.blocked(routeBusyKey)).OnClick(func() {
							v.perform(routeBusyKey, w, v.api.Reload, func(r *result) {
								if r.problem != nil {
									message.Set(r.problem.Reason + r.problem.Remedy)
									return
								}
								if action.keep {
									v.routeOpen.Set(false)
								}
							}, "")
						})
					}, func() { uimotion.SpinnerIcon(14, "正在核对") })
				}
				for _, h := range hosts {
					ui.Show(func() bool {
						r := v.current.Get()
						_, connected := r.Route.Connected[h.id]
						return connected && r.RouteHosts[h.id].State == mcp.RouteUncertain
					}, func() {
						asking := ui.NewSignal(false)
						w := v.waitSlot(ui.NewSignal(false))
						blocked := v.blocked(routeBusyKey)
						w.overlay(func() {
							ui.Button("按当前文件断开 " + h.name).Key("mcp-route-disconnect-" + h.key).AccessDisabled(blocked).Style(s.When(w.visible.Get, s.Opacity(0))).OnClick(func() {
								if !blocked() {
									asking.Set(true)
								}
							})
						}, func() { uimotion.SpinnerIcon(14, "正在断开 "+h.name) })
						confirm(asking, blocked, "断开 "+h.name, "保留其他配置，移除 KitMesh 路由并按最新分配恢复直连。路由入口已被修改时不会写入。", func() {
							next := v.current.Peek().Route
							next.Connected = maps.Clone(next.Connected)
							delete(next.Connected, h.id)
							v.saveRoute(next, h.id, w, func(r *result) {
								if f := r.problem; f != nil {
									message.Set(f.Reason + f.Remedy)
								} else {
									message.Set("")
								}
							})
						})
					})
				}
			})
		})
	})
}

func (v *screen) routeDirect(message *ui.Signal[string]) {
	ui.Text("单项直连切换 · 开启后该服务器绕过共享路由，直连宿主").Style(muted, s.FontSize(12))
	ui.Column().Style(card).Children(func() {
		ui.ForStore(func() []mcp.Entry { return v.current.Get().Entries }, func(e mcp.Entry) string { return e.Server.ID }, func(item *ui.Store[mcp.Entry]) {
			id := item.Peek().Server.ID
			direct := func() bool { return item.Get().Server.Direct }
			state := ui.NewSignal(direct())
			ui.Watch(direct, func(on, _ bool) { state.Set(on) })
			w := v.waitSlot(ui.NewSignal(false))
			ui.Row().Style(line, s.MinHeight(34), s.Padding(4, 10)).Children(func() {
				ui.Text(func() string { return item.Get().Server.Name }).Style(s.MaxLines(1))
				ui.Show(direct, directBadge, func() {
					ui.Text(func() string {
						e := item.Get()
						if !e.Server.Enabled {
							return "已暂停"
						}
						return v.current.Get().routeSubtitle(e)
					}).Style(muted)
				})
				ui.Box().Style(s.Grow(1))
				w.overlay(func() {
					ui.Switch(state, "").Label("单项直连 · " + item.Peek().Server.Name).Key("mcp-route-direct-" + id).Style(s.When(w.visible.Get, s.Opacity(0))).AccessDisabled(v.blocked(id)).Disabled(func() bool { return v.reloading.Get() || v.current.Get().Pending != nil }).OnChange(func() {
						e := item.Peek()
						state.Set(e.Server.Direct)
						if w.visible.Peek() {
							return
						}
						v.submit(id, mcp.Action{Change: &mcp.Change{Kind: mcp.SetServerRoute, Before: &e, ServerID: id, Direct: !e.Server.Direct, KeepAlive: e.Server.KeepAlive}}, w, func(r *result) {
							if r.problem != nil {
								message.Set(r.problem.Reason + r.problem.Remedy)
							} else {
								message.Set("")
							}
						})
					})
				}, func() { uimotion.SpinnerIcon(16, "正在更新单项直连") })
			})
		})
	})
}

func (r *result) routeSubtitle(e mcp.Entry) string {
	if e.Server.Direct {
		return "直连时工具开关和默认值不生效"
	}
	p := e.Server.ToolPolicy
	if len(p.Tools) > 0 || p.ClientNameParam != "" {
		if reason := r.limitedHosts(e.Server); reason != "" {
			return reason + " · 直连时工具开关和默认值不生效"
		}
	}
	if !r.Route.On {
		return ""
	}
	if e.Server.Enabled {
		for h := range e.Server.Assignments {
			if r.RouteHosts[h].State == mcp.RouteVerified && r.endpoints[h] != "" {
				return "经共享路由"
			}
		}
	}
	return ""
}

func (v *screen) routeHosts(submit func(*waitSlot, func(*mcp.RouteSettings)), copyText func(string)) {
	ui.Text("宿主接入状态（逐宿主独立核实）").Style(muted, s.FontSize(12))
	ui.Column().Style(card).Children(func() {
		for i, h := range hosts {
			ui.Row().Style(line, s.Height(48), s.NoShrink(true), s.Padding(6, 10), s.When(i > 0, s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border))).Children(func() {
				routeIcon(h, false, 20)
				w := v.waitSlot(ui.NewSignal(false))
				var disconnecting bool
				ui.Dynamic(func() {
					r := v.current.Get()
					state := r.routeState(h)
					ep := r.endpoints[h.id]
					detail := ep
					if w.visible.Get() {
						state, detail = "正在接入", "正在写入路由配置并确认结果…"
						if disconnecting {
							state, detail = "正在断开", "正在移除路由配置并确认结果…"
						}
					}
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
						ui.Row().Style(line, s.Height(18)).Children(func() {
							ui.Text(h.name).Style(s.FontWeight(s.Medium), s.FontSize(13))
							switch state {
							case "已连":
								ui.Text("已连接").Style(muted, s.TextColor(green()))
							case "正在接入", "正在断开":
								ui.Text(state).Role(ui.RoleStatus).Style(muted)
							case "未连":
								ui.Text("未连接").Style(muted)
							default:
								ui.Text(state).Style(routePill(amber(), warningBG()))
							}
						})
						ui.Text(detail).Style(muted, s.Height(15), s.MaxLines(1)).Selectable()
					})
					ui.Box().Style(s.Width(56), s.NoShrink(true)).Children(func() {
						if ep != "" {
							ui.Button("复制").Label("复制 " + h.name + " 地址").Key("mcp-route-copy-" + h.key).Style(s.Height(26)).OnClick(func() { copyText(ep) })
						}
					})
				})
				ui.Show(func() bool { return v.current.Get().RouteHosts[h.id].State != mcp.RouteUncertain }, func() {
					v.routeSwitch(w, "host-"+h.key, "接入 "+h.name, func() bool { return v.current.Get().RouteHosts[h.id].State == mcp.RouteVerified }, func(w *waitSlot) {
						submit(w, func(n *mcp.RouteSettings) {
							_, disconnecting = n.Connected[h.id]
							if disconnecting {
								delete(n.Connected, h.id)
								return
							}
							if n.Connected == nil {
								n.Connected = map[mcp.AgentHost]struct{}{}
							}
							n.On = true
							n.Connected[h.id] = struct{}{}
						})
					})
				})
			})
		}
	})
}
