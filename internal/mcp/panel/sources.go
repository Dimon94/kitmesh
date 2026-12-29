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

type sourcePanel struct {
	mcp.Panel
	discovery mcp.Discovery
	importer  mcp.SourceLibrary
}

var _ mcp.SourcePanel = sourcePanel{}

// NewSources 为每个窗口保留独立的扫描轮次，登记和分配共用同一个资源库。
func NewSources(loc personal.Locations) sourcePanel {
	p := projection.New(loc)
	lib := library.New(loc, p)
	return sourcePanel{New(lib), library.NewDiscovery(loc, p.(mcp.SourceProjection), lib), lib.(mcp.SourceLibrary)}
}

func (p sourcePanel) Sources() mcp.Report {
	var scope mcp.PersonalScope
	for _, h := range hosts {
		scope.Hosts = append(scope.Hosts, h.id)
	}
	return p.discovery.Sources(scope)
}

// Import 只接受本轮选择。视图不能提供定义或扩大扫描范围。
func (p sourcePanel) Import(selection mcp.ConfirmedGroup) (mcp.ImportResult, error) {
	group, err := p.discovery.Confirm(selection.Selection)
	if err != nil {
		return mcp.ImportResult{Status: mcp.Rejected}, err
	}
	return p.importer.Import(group)
}

func (v screen) sourcesPage() {
	initial := v.api.Sources()
	report := ui.NewSignal(&initial)
	scan := func() {
		next := v.api.Sources()
		report.Set(&next)
	}
	ui.DynamicOn(report.Get, func(r *mcp.Report) {
		picks := make(map[mcp.SelectionID]*ui.Signal[bool])
		done := make(map[mcp.SelectionID]*ui.Signal[bool])
		for _, row := range r.Rows {
			if row.Capability == mcp.Importable {
				picks[row.Selection] = ui.NewSignal(false)
				done[row.Selection] = ui.NewSignal(false)
			}
		}
		selected := func() []mcp.SourceRow {
			var rows []mcp.SourceRow
			for _, row := range r.Rows {
				if row.Capability == mcp.Importable && picks[row.Selection].Get() {
					rows = append(rows, row)
				}
			}
			return rows
		}
		filter := ui.NewSignal("")
		review := ui.NewSignal(false)
		feedback := ui.NewSignal("")
		ui.Row().Style(line).Children(func() {
			ui.TextInput(filter).Placeholder("按名称筛选").Label("按名称筛选").Key("mcp-filter").Style(s.Grow(1))
			ui.Button("重新扫描").Key("mcp-scan").OnClick(scan)
			ui.PrimaryButton("核对所选").Key("mcp-review").Disabled(func() bool { return len(selected()) == 0 }).OnClick(func() { review.Set(true) })
		})
		ui.Text("来源表示个人配置，不代表资源库分配。请在宿主新会话中验证调用。").Style(muted)
		ui.Show(func() bool { return feedback.Get() != "" }, func() {
			ui.ScrollView().Style(card, s.Height(92), s.Padding(12)).Children(func() {
				ui.Text(feedback.Get).Key("mcp-copy-results").Role(ui.RoleStatus).Style(s.BreakAll(true), s.NoShrink(true)).Selectable()
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.Gap(10), s.Padding(3, 3, 24)).Children(func() {
			for _, h := range r.Hosts {
				state := map[mcp.HostReadState]string{mcp.HostNotConfigured: "未配置", mcp.HostListed: "已读取", mcp.HostReadFailed: "读取失败"}[h.State]
				if h.Problem != nil {
					state += " · " + h.Problem.Reason + h.Problem.Remedy
				}
				ui.Text(hostName(h.Host)+" · "+state).Style(muted, s.BreakAll(true))
			}
			for _, row := range r.Rows {
				ui.Show(func() bool { return strings.Contains(strings.ToLower(row.Name), strings.ToLower(filter.Get())) }, func() {
					sourceCard(row, picks[row.Selection], done[row.Selection])
				})
			}
		})
		ui.Dialog(review, func(dialog ui.Element) {
			dialog.Label("核对所选定义").Style(s.Width(520), s.MaxWidth(s.Percent(96)), s.MaxHeight(s.Percent(90)))
			ui.Text("仅复制定义到资源库").Style(heading)
			ui.Text("不接管原入口，不改分配，不启动服务器。")
			rows := selected()
			ui.ScrollView().Style(s.Height(200), s.Gap(8)).Children(func() {
				for _, row := range rows {
					ui.Text(row.Name+" · "+sourceSummary(row, false)).Style(s.BreakAll(true), s.NoShrink(true))
				}
			})
			ui.Row().Style(line, s.Justify(s.End)).Children(func() {
				ui.Button("取消").Key("mcp-copy-cancel").OnClick(func() { review.Set(false) })
				ui.PrimaryButton("仅复制定义").Key("mcp-copy").OnClick(func() {
					review.Set(false)
					for _, row := range rows {
						done[row.Selection].Set(true)
						picks[row.Selection].Set(false)
					}
					feedback.Set(v.copyDefinitions(rows))
				})
			})
		})
	})
}

func hostName(id mcp.AgentHost) string {
	for _, h := range hosts {
		if h.id == id {
			return h.name
		}
	}
	return string(id)
}

var origins = map[mcp.SourceOrigin]string{
	mcp.DirectPersonal: "个人直连", mcp.KitMeshManaged: "KitMesh 受管", mcp.KitMeshDrifted: "受管入口已漂移",
	mcp.ExternalManager: "外部管理", mcp.RoutedSource: "路由", mcp.PluginSource: "插件", mcp.UnknownSource: "来源不明",
}

func sourceSummary(row mcp.SourceRow, detail bool) string {
	var parts []string
	for _, src := range row.Sources {
		label := hostName(src.Host) + " · " + origins[src.Origin]
		if detail && row.Capability == mcp.ReadOnlySource && src.Origin == mcp.DirectPersonal {
			label = hostName(src.Host) + " · 个人配置"
		}
		if !src.Enabled {
			label += "（已停用）"
		}
		if detail && src.Manager != "" {
			label += " · " + src.Manager
		}
		if detail && src.Plugin != "" {
			label += " · " + src.Plugin
		}
		parts = append(parts, label)
	}
	if row.Transport != "" {
		parts = append(parts, fmt.Sprintf("%s · 参数 %d · 引用 %d", row.Transport, row.Arguments, row.References))
	}
	return strings.Join(parts, " · ")
}

func sourceCard(row mcp.SourceRow, pick, done *ui.Signal[bool]) {
	ui.Column().Style(card, s.Padding(12), s.Gap(6)).Children(func() {
		if row.Capability == mcp.Importable {
			ui.Checkbox(pick, row.Name).Disabled(done.Get).Label("选择 " + row.Name).Key("mcp-source-" + row.Name)
		} else {
			status := "只读"
			if row.Capability == mcp.AlreadyInLibrary {
				status = "已在库中"
			}
			ui.Text(row.Name + " · " + status).Style(s.BreakAll(true))
		}
		summary := sourceSummary(row, true)
		if row.Headers > 0 {
			summary += fmt.Sprintf(" · 请求头 %d", row.Headers)
		}
		ui.Text(summary).Style(muted, s.BreakAll(true))
		if f := row.Reason; f != nil {
			ui.Text(strings.TrimSpace(f.Field + " " + f.Reason + f.Remedy)).Style(s.BreakAll(true))
		}
	})
}

// 只用逐组返回值报告结果。登记不可用时停止，单组失证不影响其他组。
func (v screen) copyDefinitions(rows []mcp.SourceRow) string {
	var lines []string
	stopped := false
	for _, row := range rows {
		status := "未执行，请处理资源库问题后重新扫描。"
		if !stopped {
			result, err := v.api.Import(mcp.ConfirmedGroup{Selection: row.Selection})
			switch result.Status {
			case mcp.Created:
				status = "已新增 · " + result.ServerID
			case mcp.Existing:
				status = "已在库中 · " + result.ServerID
			default:
				f := err.(*mcp.Failure)
				status = "未复制 · " + f.Reason + f.Remedy
				switch f.Code {
				case mcp.RegistrationBusy, mcp.RegistrationChanged, mcp.ReadFailed, mcp.WriteFailed:
					stopped = true
				}
			}
		}
		lines = append(lines, row.Name+" · "+status)
	}
	v.reload()
	return strings.Join(lines, "\n")
}
