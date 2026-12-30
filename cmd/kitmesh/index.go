package main

import (
	"fmt"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 技能菜单发起不限定宿主和技能的检查。面板只展示这次读回的索引。
func indexPanel(a *app.App, panel ui.Element) {
	panel.Focusable().AutoFocus().FocusRing(false).Label("技能索引").Style(transition(uimotion.Dialog), s.Width(630), s.Height(495), s.MaxHeight(s.Percent(100)), s.Padding(20), s.Gap(14), s.Radius(24), s.Background(s.Palette.Background), s.FontSize(13))
	ui.Row().Style(line).Children(func() {
		ui.Text("技能索引").Style(s.Grow(1), s.FontSize(18), s.FontWeight(s.Bold))
		pill("完成", false).OnClick(a.CloseInspection)
	})
	ui.ScrollView().Style(s.Grow(1), s.Gap(12), s.BreakAll(true)).Children(func() {
		ui.DynamicOn(func() *app.Inspection { return a.Model().Inspection }, func(v *app.Inspection) {
			if v == nil {
				return
			}
			if v.Loading {
				ui.Text("正在读取…").Style(muted)
				return
			}
			if v.Detail.Problem != "" {
				ui.Text(v.Detail.Problem).Role(ui.RoleAlert)
				return
			}
			for _, host := range []p.Host{p.Codex, p.Claude, p.Pi, p.Antigravity} {
				for _, h := range v.Report.Indexes {
					if h.Host == host {
						if host != p.Codex {
							hairline()
						}
						indexHost(h)
					}
				}
			}
		})
	})
}

func indexHost(h p.IndexHealth) {
	mode := func(m p.IndexMode) string {
		switch m {
		case p.StaticIndex:
			return "静态 catalog.tsv"
		case p.CLIIndex:
			return "CLI Top-5"
		}
		return "未知"
	}
	count := func(c p.Count, unit string) string {
		if !c.Known {
			return "未知"
		}
		return fmt.Sprintf("%d %s", c.Value, unit)
	}
	actual := mode(h.Actual)
	command := map[p.Verification]string{p.Unchecked: "未知", p.Verified: "可执行", p.VerificationFailed: "不可用", p.NotApplicable: "无需使用"}[h.Command]
	if h.State == p.IndexNotGenerated {
		actual = "未生成索引"
		if h.Selected == p.CLIIndex {
			command = "未生成"
		}
	}
	ui.Column().Style(s.Gap(5), s.NoShrink(true)).Children(func() {
		ui.Row().Style(line).Children(func() {
			ui.Text(hostNames([]p.Host{h.Host})).Style(s.Grow(1), s.FontSize(15), s.FontWeight(s.Bold))
			ui.Text("已选 " + mode(h.Selected)).Style(muted)
		})
		ui.Text("实际：" + actual + " · 收录 " + count(h.Rows, "条") + " · CLI " + command)
		ui.Text("发现预算估算　L1 " + count(h.FirstTurn, "token") + " · L2 " + count(h.OnDemand, "token")).Style(muted)
		for _, issue := range h.Issues {
			prefix := ""
			if h.State != p.IndexHealthy {
				prefix = "静态索引未就绪。"
				if h.Selected == p.CLIIndex {
					prefix = "CLI 索引不可用。"
				}
			}
			ui.Text(prefix + issue.Detail()).Role(ui.RoleAlert).Selectable()
		}
		if h.SuggestCLI {
			ui.Text("已超过 50 条，建议使用 CLI Top-5。")
		}
	})
}
