package panel

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type diagnostics struct {
	tests   *run.Run
	review  *ui.Signal[*run.Selection]
	warning *ui.Signal[string]
	busy    *ui.Signal[bool]
	rows    *ui.Signal[map[string]run.Row]
	summary *ui.Signal[string]
	round   []run.Target
	frames  *ui.FrameLoop
}

func newDiagnostics(tests *run.Run) *diagnostics {
	d := &diagnostics{tests: tests, review: ui.NewSignal[*run.Selection](nil), warning: ui.NewSignal(""), busy: ui.NewSignal(false), summary: ui.NewSignal(""), rows: ui.NewSignalFunc(map[string]run.Row{}, nil)}
	d.frames = ui.OnFrame(func(ui.Frame) bool { return d.refresh() })
	d.frames.Stop()
	ui.OnCleanup(tests.Cancel)
	return d
}

func selection(entries []mcp.Entry, id string) *run.Selection {
	shown := &run.Selection{All: id == ""}
	for _, e := range entries {
		if shown.All || e.Server.ID == id {
			shown.Targets = append(shown.Targets, run.Target{Server: e.Server, Version: e.Version})
		}
	}
	return shown
}

func (d *diagnostics) changed(snapshot mcp.Snapshot, err error) {
	d.warning.Set("")
	if shown := d.review.Peek(); shown != nil {
		id := ""
		if !shown.All {
			id = shown.Targets[0].Server.ID
		}
		if err != nil || !reflect.DeepEqual(shown, selection(snapshot.Entries, id)) {
			d.review.Set(nil)
			d.warning.Set(run.ErrChanged.Error())
			if err != nil {
				d.warning.Set(run.ErrUnreadable.Error())
			}
		}
	}
	d.refresh()
}

func (v screen) batchButton() {
	ui.DynamicOn(v.busy.Get, func(busy bool) {
		if busy {
			ui.Button("取消测试").Key("mcp-test-cancel").OnClick(func() { v.tests.Cancel(); v.refresh() })
			return
		}
		ui.Button("全部测试").Key("mcp-test-all").Disabled(func() bool { return len(v.current.Get().Entries) == 0 }).OnClick(func() { v.review.Set(selection(v.current.Peek().Entries, "")) })
	})
}

func targetText(server mcp.LocalServer) string {
	link, action := "HTTP", "将访问远端"
	switch server.Link.(type) {
	case definition.Stdio:
		link, action = "stdio", "将执行本地命令"
	case definition.SSE:
		link = "旧版 SSE"
	}
	state := "已暂停"
	if server.Enabled {
		state = "已启用"
	}
	scope := hostNames(server.Assignments)
	if scope == "" {
		scope = "仅入库"
	}
	return strings.Join([]string{server.Name, link, state, scope, action}, " · ")
}

func (d *diagnostics) checklist(shown *run.Selection, dialog ui.Element) {
	dialog.Label("核对测试范围").Style(s.Width(540), s.MaxWidth(s.Percent(96)), s.MaxHeight(s.Percent(90)), s.Gap(12))
	ui.Text("核对测试范围").Style(heading)
	ui.ScrollView().Style(s.MaxHeight(330), s.Gap(8)).Children(func() {
		for _, t := range shown.Targets {
			ui.Text(targetText(t.Server)).Key("mcp-target-" + t.Server.ID).Style(s.BreakAll(true))
		}
	})
	ui.Text("测试只列举工具。通过仅代表本次列举完成，无法确认持续在线、宿主可用或调用成功。").Style(muted)
	ui.Row().Style(line).Children(func() {
		ui.Button("返回").Key("mcp-test-back").OnClick(func() { d.review.Set(nil) })
		ui.PrimaryButton("开始测试").Key("mcp-test-start").OnClick(func() {
			d.review.Set(nil)
			if err := d.tests.Start(*shown); err != nil {
				d.warning.Set(err.Error())
				return
			}
			d.warning.Set("")
			d.round = shown.Targets
			if d.refresh() {
				d.frames.Start()
			}
		})
	})
}

// 先读 Done 再取行，避免最后一次刷新漏掉刚刚提交的终态。
func (d *diagnostics) refresh() bool {
	busy := true
	select {
	case <-d.tests.Done():
		busy = false
	default:
	}
	rows := map[string]run.Row{}
	for _, row := range d.tests.Rows() {
		rows[row.Target.Server.ID] = row
	}
	d.busy.Set(busy)
	if !reflect.DeepEqual(rows, d.rows.Peek()) {
		d.rows.Set(rows)
	}
	if len(d.round) > 0 {
		counts := map[run.Phase]int{}
		for _, target := range d.round {
			row, ok := rows[target.Server.ID]
			if !ok {
				if !busy {
					counts[run.Canceled]++
				}
				continue
			}
			counts[row.Phase]++
		}
		passed, failed, auth, canceled := counts[run.Passed], counts[run.Failed], counts[run.Auth], counts[run.Canceled]
		d.summary.Set(fmt.Sprintf("已结束 %d/%d · 通过 %d · 失败 %d · 需要授权 %d · 取消 %d", passed+failed+auth+canceled, len(d.round), passed, failed, auth, canceled))
	}
	return busy
}

func (d *diagnostics) progress() {
	ui.Show(func() bool { return d.warning.Get() != "" }, func() { ui.Text(d.warning.Get).Key("mcp-test-warning").Role(ui.RoleAlert) })
	ui.Show(func() bool { return d.summary.Get() != "" }, func() { ui.Text(d.summary.Get).Key("mcp-test-progress").Role(ui.RoleStatus) })
}

func (d *diagnostics) diagnosis(e mcp.Entry) {
	id := e.Server.ID
	ui.DynamicOnFunc(func() run.Row {
		row, ok := d.rows.Get()[id]
		if !ok || row.Target.Version != e.Version {
			return run.Row{Phase: run.Idle}
		}
		return row
	}, func(row run.Row) {
		expanded := ui.NewSignal(false)
		ui.Row().Style(line, s.Wrap(true)).Children(func() {
			if row.Phase == run.Passed {
				ui.Button(fmt.Sprintf("测试通过 · %d 个工具", len(row.Tools))).Key("mcp-tools-" + id).OnClick(func() { expanded.Set(!expanded.Peek()) })
			} else {
				ui.Text(status(row)).Key("mcp-status-"+id).Role(ui.RoleStatus).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true))
			}
			switch row.Phase {
			case run.Blocked:
				ui.Button("重新检查清理").Key("mcp-check-" + id).OnClick(func() { d.tests.CheckRelease(id); d.refresh() })
			case run.Idle, run.Passed, run.Auth, run.Failed, run.Canceled:
				action := "重新连接"
				if row.Phase == run.Idle {
					action = "测试"
				}
				ui.Button(action).Key("mcp-test-" + id).Disabled(d.busy.Get).OnClick(func() { d.review.Set(selection([]mcp.Entry{e}, id)) })
			}
		})
		if row.Phase == run.Passed {
			ui.Show(expanded.Get, func() {
				for i, t := range row.Tools {
					showTool(fmt.Sprintf("mcp-tool-%s-%d", id, i), t)
				}
			})
		}
	}, func(a, b run.Row) bool { return reflect.DeepEqual(a, b) })
}

func status(row run.Row) string {
	switch row.Phase {
	case run.Queued:
		return "排队中"
	case run.Running:
		return "测试中"
	case run.Stopping:
		return "正在取消"
	case run.Canceled:
		return "已取消"
	case run.Cleaning:
		return "清理中"
	case run.Blocked:
		names := map[string]string{transport.ResourceProcessTree: "进程树", transport.ResourceStream: "流", transport.ResourceRequest: "请求", transport.ResourceDirectory: "临时目录"}
		var held []string
		for _, resource := range row.Cleanup.Resources {
			held = append(held, names[resource])
		}
		return "清理未完成 · " + strings.Join(held, "、")
	case run.Auth:
		return "需要授权 · 请核对服务权限和变量引用，在外部处理后重新连接"
	case run.Failed:
		return advice(row.Target.Server, row.Problem)
	}
	return "未测试"
}

func advice(server mcp.LocalServer, f *transport.Failure) string {
	if f == nil || server.Link == nil {
		return "配置错误 · 请编辑服务器定义"
	}
	_, local := server.Link.(definition.Stdio)
	switch {
	case f.Category == transport.Timeout:
		stage := map[transport.Stage]string{transport.StageLookup: "变量查询", transport.StageConnect: "连接", transport.StageInitialize: "协议握手", transport.StageList: "列举"}[f.Stage]
		ms := int64(30000)
		if server.TimeoutMS != nil {
			ms = *server.TimeoutMS
		}
		return fmt.Sprintf("%s超时 · 请核对服务响应或超时配置（%d 毫秒）", stage, ms)
	case f.Category == transport.IsolationConflict:
		return "配置错误 · 请移除隔离目录变量 " + f.Variable
	case f.Category == transport.MissingVariable:
		return "配置错误 · 请补齐变量 " + f.Variable + " 或编辑服务器定义"
	case f.Stage == transport.StageLookup:
		return "配置错误 · 请编辑服务器定义"
	case local && f.Stage == transport.StageConnect:
		return "启动失败 · 请核对命令路径和执行权限"
	case f.Stage == transport.StageList:
		return "列举失败 · 请核对工具响应和分页"
	case f.Stage == transport.StageConnect || f.Category == transport.Redirect || f.Category == transport.MissingEndpoint || f.Category == transport.ConnectionFailed && !local:
		return "连接失败 · 请核对地址、网络和同源消息端点"
	default:
		return "协议握手失败 · 请核对版本、工具能力、初始化响应和就绪通知"
	}
}
