package panel

import (
	"fmt"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var personalScope = mcp.PersonalScope{
	Hosts: []mcp.AgentHost{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity},
}

func (v *screen) importView(back func(), closeDialog func()) {
	report := ui.NewSignal(v.scanSources())
	feedback := ui.NewSignal("")
	alert := ui.NewSignal[*mcp.Failure](nil)

	rescan := func() {
		alert.Set(nil)
		report.Set(v.scanSources())
	}

	ui.Row().Style(line, s.NoShrink(true)).Children(func() {
		ui.Text("从已有配置导入").Style(heading, s.Grow(1), s.MinWidth(0))
		ui.Button("重新扫描").Key("mcp-import-scan").OnClick(rescan)
	})
	ui.Text("只读扫描本机四端个人配置，仅把可核实的定义登记进资源库，不自动修改宿主文件。").Style(muted, s.BreakAll(true))

	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(3, 5, 8)).Children(func() {
		ui.DynamicOn(report.Get, func(rep *mcp.Report) {
			if rep == nil {
				return
			}
			for _, hr := range rep.Hosts {
				if hr.State == mcp.HostReadFailed && hr.Problem != nil {
					ui.Text(hostLabel(hr.Host)+" 读取失败 · "+hr.Problem.Reason).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
				}
			}
			if len(rep.Rows) == 0 {
				ui.Text("未发现可导入的个人配置。").Style(card, s.Padding(24), s.TextAlign(s.Center), muted)
				return
			}
			for _, row := range rep.Rows {
				row := row
				ui.Row().Style(card, s.Padding(10, 12), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
						ui.Text(row.Name).Style(s.FontWeight(s.Semibold), s.BreakAll(true))
						ui.Text(importRowSummary(row)).Style(muted, s.BreakAll(true))
						if row.Capability == mcp.ReadOnlySource && row.Reason != nil {
							ui.Text(row.Reason.Reason).Style(s.TextColor(s.Palette.Danger), s.FontSize(12), s.BreakAll(true))
						}
					})
					switch row.Capability {
					case mcp.Importable:
						ui.Button("导入").Key("mcp-import-" + string(row.Selection)).OnClick(func() {
							alert.Set(nil)
							feedback.Set("")
							group, err := v.discovery.Confirm(row.Selection)
							if err != nil {
								if f, ok := err.(*mcp.Failure); ok {
									alert.Set(f)
								} else {
									alert.Set(&mcp.Failure{Reason: err.Error()})
								}
								return
							}
							res, err := v.sourceLib.Import(group)
							if err != nil {
								if f, ok := err.(*mcp.Failure); ok {
									alert.Set(f)
								} else {
									alert.Set(&mcp.Failure{Reason: err.Error()})
								}
								return
							}
							v.reload()
							report.Set(v.scanSources())
							if res.Status == mcp.Existing {
								feedback.Set(row.Name + " 已在资源库中。")
							} else {
								feedback.Set("已导入 " + row.Name + "（仅入库，可在列表中分配宿主）。")
							}
						})
					case mcp.AlreadyInLibrary:
						ui.Text("已在资源库").Style(muted)
					default:
						ui.Text("只读").Style(muted)
					}
				})
			}
		})
	})

	ui.DynamicOn(feedback.Get, func(msg string) {
		if msg != "" {
			ui.Text(msg).Role(ui.RoleStatus).Style(muted, s.BreakAll(true), s.NoShrink(true))
		}
	})
	ui.DynamicOn(alert.Get, func(f *mcp.Failure) {
		if f != nil {
			ui.Text(f.Reason+f.Remedy).Key("mcp-import-error").Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.BreakAll(true), s.NoShrink(true))
		}
	})

	ui.Row().Style(line, s.NoShrink(true)).Children(func() {
		ui.Button("返回表单").Key("mcp-import-back").OnClick(back)
		ui.Box().Style(s.Grow(1))
		ui.Button("关闭").Key("mcp-dismiss").OnClick(closeDialog)
	})
}

func (v *screen) scanSources() *mcp.Report {
	if v.discovery == nil {
		return &mcp.Report{}
	}
	rep := v.discovery.Sources(personalScope)
	return &rep
}

func importRowSummary(row mcp.SourceRow) string {
	var parts []string
	var sourceHosts []string
	for _, src := range row.Sources {
		sourceHosts = append(sourceHosts, hostLabel(src.Host))
	}
	if len(sourceHosts) > 0 {
		parts = append(parts, strings.Join(sourceHosts, "、"))
	}
	switch row.Transport {
	case "http":
		parts = append(parts, "远程地址 · HTTP")
	case "sse":
		parts = append(parts, "远程地址 · SSE")
	default:
		parts = append(parts, "本机命令")
	}
	if row.Arguments > 0 {
		parts = append(parts, fmt.Sprintf("%d 个参数", row.Arguments))
	}
	if row.References > 0 {
		parts = append(parts, fmt.Sprintf("%d 个引用", row.References))
	}
	if row.Headers > 0 {
		parts = append(parts, fmt.Sprintf("%d 个请求头", row.Headers))
	}
	return strings.Join(parts, " · ")
}

func hostLabel(id mcp.AgentHost) string {
	for _, h := range hosts {
		if h.id == id {
			return h.name
		}
	}
	return string(id)
}
