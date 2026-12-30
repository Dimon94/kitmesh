package panel

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library/policy"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 只在本次挂载内复用同一来源的原始清单。路由返回的清单已过滤禁用项。
type toolCatalog struct {
	definition definition.Definition
	auth       mcp.OAuthSettings
	tools      []transport.Tool
}

func (v *screen) catalog(server mcp.LocalServer) []transport.Tool {
	c := v.catalogs[server.ID]
	if c.auth == server.OAuth && reflect.DeepEqual(c.definition, server.Definition) {
		return c.tools
	}
	return nil
}

func (v *screen) toolBadges(server mcp.LocalServer) {
	tools := v.catalog(server)
	enabled, disabled, defaults := len(tools), 0, 0
	changed := false
	for _, rule := range server.ToolPolicy.Tools {
		if rule.Disabled {
			disabled++
		}
		defaults += len(rule.Defaults)
	}
	for _, tool := range tools {
		rule := server.ToolPolicy.Tools[tool.Name]
		if rule.Disabled {
			enabled--
		}
		schema := policy.Parse(tool.InputSchema)
		for key, value := range rule.Defaults {
			if !schema.Accepts(key, value) {
				changed = true
			}
		}
	}
	if len(tools) > 0 {
		ui.Text(fmt.Sprintf("%d/%d 工具", enabled, len(tools))).Style(muted, s.Background(insetColor()), s.Padding(1, 6), s.Radius(5))
	} else if disabled > 0 {
		ui.Text(fmt.Sprintf("已禁用 %d 个工具", disabled)).Style(muted)
	}
	if changed {
		ui.Text("工具参数有变化").Style(routePill(amber(), warningBG()))
	} else if defaults > 0 {
		ui.Text(fmt.Sprintf("已设 %d 项默认值", defaults)).Style(muted)
	}
}

func (r *result) limitedHosts(server mcp.LocalServer) string {
	switch {
	case server.Direct:
		return "已开启单项直连"
	case !r.Route.On:
		return "共享路由已关闭"
	case !server.Enabled:
		return "服务器已暂停"
	case len(server.Assignments) == 0:
		return "尚未分配宿主"
	}
	var names []string
	for _, h := range hosts {
		if _, ok := server.Assignments[h.id]; ok && (server.DirectLimited(r.Route, h.id) || r.RouteHosts[h.id].State != mcp.RouteVerified || r.endpoints[h.id] == "") {
			names = append(names, h.name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, "、") + " 未接入可用的共享路由"
}

func (v *screen) toolEditor(entry *mcp.Entry, current *ui.Signal[*mcp.Entry], active, saving func() bool, save *waitSlot, problem *ui.Signal[string], submit func(mcp.Change)) {
	server := entry.Server
	wait := v.waitSlot(ui.NewSignal(false))
	loading := ui.NewSignal(false)
	locked := func() bool { return saving() || loading.Get() || wait.visible.Get() || v.reloading.Get() }
	draft := ui.NewSignal(newToolDraft(server.ToolPolicy, v.catalog(server), nil))
	var runner *run.Run
	ui.OnCleanup(func() {
		if runner != nil {
			runner.Cancel()
		}
	})
	refresh := func() {
		if locked() {
			return
		}
		target := current.Peek()
		open := transport.Open
		if target.Server.OAuth.Enabled {
			open = func(ctx context.Context, d definition.Definition, lookup func(string) (string, bool)) (transport.Session, error) {
				return transport.OpenOAuth(ctx, d, lookup, v.authLib.OAuthSession(target.Server))
			}
		}
		runner = run.New(v.api.Reload, open, os.LookupEnv)
		v.toolRun = runner
		loading.Set(true)
		done := wait.waiter.Begin()
		go func() {
			err := runner.Start(run.Selection{Targets: []run.Target{{Server: target.Server, Version: target.Version}}})
			<-runner.Done()
			done()
			v.publish(func() {
				if v.editing.Peek() != entry {
					return
				}
				loading.Set(false)
				if err != nil {
					problem.Set(err.Error())
					return
				}
				row := runner.Rows()[0]
				if row.Phase != run.Passed {
					problem.Set(testPhaseSummary(row) + "。请检查连接与认证后刷新工具。")
					return
				}
				if row.Tools == nil {
					row.Tools = []transport.Tool{}
				}
				v.catalogs[server.ID] = toolCatalog{server.Definition, server.OAuth, row.Tools}
				v.runSeq.Set(v.runSeq.Peek() + 1)
				draft.Set(newToolDraft(server.ToolPolicy, row.Tools, draft.Peek()))
				problem.Set("")
			})
		}()
	}
	ui.Show(active, func() {
		ui.Column().Style(transition(uimotion.Segment), s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
			ui.Row().Style(line, s.NoShrink(true)).Children(func() {
				ui.Text(func() string { return draft.Get().count() }).Style(s.Grow(1), s.FontWeight(s.Semibold))
				wait.overlay(func() {
					ui.Button("刷新工具").Key("mcp-tools-refresh").Style(s.Width(100), s.When(wait.visible.Get, s.Opacity(0))).Disabled(locked).OnClick(refresh)
				}, func() { uimotion.SpinnerIcon(15, "正在刷新工具") })
			})
			ui.ScrollView().Disabled(locked).Style(s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(2, 4, 8)).Children(func() {
				ui.Dynamic(func() {
					if reason := v.current.Get().limitedHosts(current.Get().Server); reason != "" {
						ui.Column().Style(card, s.Background(warningBG()), s.Padding(7, 10)).Children(func() {
							ui.Text("直连时工具开关和默认值不生效").Style(s.TextColor(amber()), s.FontSize(12))
							ui.Text(reason+"。设置会保留，只有经共享路由的调用才应用策略。").Style(muted, s.BreakAll(true))
						})
					}
				})
				ui.DynamicOn(draft.Get, func(d *toolDraft) { d.draw() })
			})
			ui.Show(func() bool { return problem.Get() != "" }, func() {
				ui.Text(problem.Get).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.BreakAll(true), s.NoShrink(true))
			})
			ui.Row().Style(line, s.NoShrink(true)).Children(func() {
				ui.Text("保存后对下一次路由请求生效").Style(muted, s.Grow(1))
				ui.Button("取消").Disabled(saving).OnClick(func() { v.editing.Set(nil) })
				save.overlay(func() {
					ui.PrimaryButton("").Label("保存策略").Key("mcp-tools-save").Style(s.Width(112)).AccessDisabled(locked).Disabled(func() bool { return !draft.Get().loaded }).OnClick(func() {
						if locked() {
							return
						}
						submit(draft.Peek().change(server.ID))
					}).Children(func() { ui.Text("保存策略").Style(s.When(save.visible.Get, s.Opacity(0))) })
				}, func() { waitSpinner(14, "正在保存", primaryWaitColor()) })
			})
		})
	})
}
