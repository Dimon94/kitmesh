package main

import (
	"fmt"
	"math"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func hasLoadReport(m app.SkillReadModel) bool {
	return m.Loaded && m.Blocked == nil && m.Load != nil && m.Load.Err == nil && m.Load.Report.HasData()
}

func loadTokenAmount(n int) string {
	if n >= 10_000 {
		return fmt.Sprintf("%d 万", int(math.Round(float64(n)/10_000)))
	}
	return fmt.Sprintf("%d", n)
}

func loadOccupancy(l p.ExposureLevel, directTokens int) string {
	switch l {
	case p.Direct:
		return fmt.Sprintf("约 %d token", directTokens)
	case p.Indexed:
		return "几乎为 0"
	case p.ManualOnly, p.Disabled:
		return "0"
	default:
		return ""
	}
}

func canOpenLoadReport(a *app.App, state *windowState) bool {
	if state == nil {
		return false
	}
	m := a.Model()
	return state.tab.Peek() == 0 &&
		!m.Loading &&
		m.Reader == nil &&
		m.Preview == nil &&
		m.MagpiePane == nil &&
		m.Activity == nil &&
		!m.ConfirmReset &&
		m.Inspection == nil &&
		m.ExposurePreview == nil &&
		m.IndexActionPreview == nil &&
		m.Updates.Phase != app.UpdateShown &&
		!m.Updates.Busy() &&
		!state.settings.Peek() &&
		!state.loadReport.Peek() &&
		(state.batch == nil || !state.batch.active.Peek()) &&
		state.modals.Peek() == 0
}

func openLoadReport(a *app.App, state *windowState) {
	if canOpenLoadReport(a, state) {
		state.loadReport.Set(true)
	}
}

func loadReportEntry(a *app.App, state *windowState) {
	ui.Show(func() bool { return hasLoadReport(a.Model()) }, func() {
		text := func() string {
			m := a.Model()
			if !hasLoadReport(m) {
				return ""
			}
			return "近 30 天少加载约 " + loadTokenAmount(m.Load.Report.Saved) + " token"
		}
		ui.Column().Style(s.NoShrink(true)).Children(func() {
			ui.ButtonBase().Key("load-entry").Label(text).OnClick(func() { openLoadReport(a, state) }).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Padding(6, 14), s.Gap(6),
				s.FontSize(12), s.TextColor(s.Palette.TextMuted),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
			).Children(func() {
				ui.Text(text).Style(s.Grow(1))
				symbol("chevron-right", 13)
			})
			hairline()
		})
	})
}

func loadReportDialog(a *app.App, open *ui.Signal[bool]) {
	ui.DialogBase(open, func(back, panel ui.Element) {
		back.Style(s.Background(s.RGBA(0, 0, 0, 0.16)))
		panel.Focusable().AutoFocus().FocusRing(false).Key("load-report").Label("少加载了多少").Style(
			transition(uimotion.Dialog), s.Width(520), s.MaxHeight(s.Percent(92)),
			s.Padding(20), s.Gap(14), s.Radius(20), s.Background(s.Palette.Background),
		)
		ui.Row().Style(line, s.Gap(8)).Children(func() {
			ui.Text("少加载了多少").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1))
			pill("关闭", false).Key("load-report-close").Label("关闭").OnClick(func() { open.Set(false) })
		})
		type loadDialogState struct {
			blocked bool
			load    *app.LoadView
		}
		ui.DynamicOn(func() loadDialogState {
			m := a.Model()
			return loadDialogState{blocked: m.Blocked != nil, load: m.Load}
		}, func(st loadDialogState) {
			if st.blocked {
				ui.Column().Key("load-report-empty").Style(s.Gap(6)).Children(func() {
					ui.Text("登记当前受限，暂不显示少加载统计。").Role(ui.RoleAlert).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
					ui.Text("原历史文件未被改写。恢复登记并重新扫描后再查看。").Style(muted)
				})
				return
			}
			lv := st.load
			if lv != nil && lv.Err != nil {
				ui.Column().Key("load-report-empty").Style(s.Gap(8), s.BreakAll(true)).Children(func() {
					ui.Text("用法历史读取失败，当前不显示历史合计。").Role(ui.RoleAlert).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
					ui.Text(lv.Err.Error()).Style(muted).Selectable()
					ui.Text("原历史文件未被改写，技能读取不受影响。").Style(muted)
				})
				return
			}
			if lv == nil || !lv.Report.HasData() {
				ui.Column().Key("load-report-empty").Style(s.Gap(6)).Children(func() {
					ui.Text("还没有可计算的启动记录。用 AI 开几次会话后再来看。").Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})
				return
			}
			loadReportBody(lv.Report)
		})
	})
}

func barPixelHeight(value, maxVal int, chartH float32) float32 {
	if value <= 0 || maxVal <= 0 {
		return 0
	}
	h := float32(value) / float32(maxVal) * chartH
	if h < 2 {
		return 2
	}
	return h
}

func loadReportBody(report loadreport.Report) {
	amount := loadTokenAmount(report.Saved)
	ratio := int(math.Round(report.Ratio() * 100))
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text("近 30 天，AI 启动时少加载约 " + amount + " token").Style(s.FontSize(15), s.FontWeight(s.Semibold))
		ui.Text(fmt.Sprintf("比全部设为「常驻自动」少 %d%%", ratio)).Style(muted)
	})
	loadDailyChart(report.Days)
	ui.Column().Key("load-report-per-host").Style(s.Gap(8)).Children(func() {
		ui.Text("每次启动加载（全部常驻 → 现在）").Style(s.FontSize(12), s.FontWeight(s.Semibold))
		for _, row := range report.Hosts {
			loadHostRow(row)
		}
	})
	ui.Column().Style(s.Gap(3)).Children(func() {
		ui.Text("只算启动时那一次加载。会话内容只在本机读取，不保存、不上传。").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Text("有技能入口无法核实时，该 AI 沿用上次有效记录，恢复后刷新生效。").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
}

func loadDailyChart(days []loadreport.Day) {
	const chartH float32 = 112
	maxTotal := 0
	for _, d := range days {
		if total := d.Actual + d.Saved; total > maxTotal {
			maxTotal = total
		}
	}
	savedColor := tone(s.Hex("#16794c"), s.Hex("#5fd39a"))
	actualColor := tone(s.RGBA(0, 0, 0, 0.22), s.RGBA(255, 255, 255, 0.26))
	ui.Column().Key("load-report-daily").Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Height(chartH), s.Gap(2), s.Align(s.End)).Children(func() {
			for i, d := range days {
				savedH := barPixelHeight(d.Saved, maxTotal, chartH)
				actualH := barPixelHeight(d.Actual, maxTotal, chartH)
				if total := savedH + actualH; total > chartH {
					scale := chartH / total
					savedH *= scale
					actualH *= scale
				}
				dayStr := d.Day.Format("2006-01-02")
				label := fmt.Sprintf("%s 少加载 %d 实际加载 %d", dayStr, d.Saved, d.Actual)
				ui.Column().Key(fmt.Sprintf("daily-bar-%d", i)).Label(label).Style(
					s.Grow(1), s.Basis(0), s.Height(chartH), s.Justify(s.End),
				).Children(func() {
					if savedH > 0 {
						ui.Box().Key(fmt.Sprintf("daily-saved-%d", i)).Label(fmt.Sprintf("%s 少加载柱 %d", dayStr, d.Saved)).Style(
							s.Width(s.Fill), s.Height(savedH), s.Background(savedColor), s.Radius(2),
						)
					}
					if actualH > 0 {
						ui.Box().Key(fmt.Sprintf("daily-actual-%d", i)).Label(fmt.Sprintf("%s 实际加载柱 %d", dayStr, d.Actual)).Style(
							s.Width(s.Fill), s.Height(actualH), s.Background(actualColor), s.Radius(2),
						)
					}
				})
			}
		})
		hairline()
		ui.Row().Style(s.Align(s.Center), s.FontSize(11), s.TextColor(s.Palette.TextMuted)).Children(func() {
			firstLabel := "29 天前"
			if len(days) > 0 {
				firstLabel = fmt.Sprintf("%d 天前", len(days)-1)
			}
			ui.Text(firstLabel)
			ui.Box().Style(s.Grow(1))
			ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(2), s.Background(savedColor))
					ui.Text("少加载")
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(2), s.Background(actualColor))
					ui.Text("实际加载")
				})
			})
			ui.Box().Style(s.Grow(1))
			ui.Text("今天")
		})
	})
}

func loadHostRow(row loadreport.HostRow) {
	ctx := ui.Current()
	subtitle := "读不到启动次数，未计入合计"
	if row.Startups.Known {
		subtitle = fmt.Sprintf("近 30 天启动 %d 次", row.Startups.Value)
	}
	ui.Row().Key("per-host-" + string(row.Host)).Style(line, s.Gap(8)).Children(func() {
		ui.Image(func() ui.ImageSource {
			return logo(string(row.Host)+"@2x", false, ctx.Theme().Dark && row.Host == p.Pi)
		}).Style(s.Width(18), s.Height(18))
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
			ui.Text(hostNames([]p.Host{row.Host})).Style(s.FontSize(13))
			ui.Text(subtitle).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		ui.Column().Style(s.Align(s.End), s.Gap(2), s.NoShrink(true)).Children(func() {
			ui.Text(fmt.Sprintf("%d → %d", row.Baseline, row.Actual)).Style(s.FontSize(13))
			if !row.Startups.Known {
				ui.Text("每次少加载约 " + loadTokenAmount(row.Saved()) + " token").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		})
	})
}
