package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type indexPanelSnapshot struct {
	inspection *app.Inspection
	preview    *app.IndexActionPreview
	result     *app.IndexActionResult
	loading    bool
}

// 技能菜单发起不限定宿主和技能的检查。面板展示各宿主索引状态并提供逐宿主切换、修复与手动查询核实。
func indexPanel(a *app.App, panel ui.Element) {
	staleResult := ui.Untrack(func() *app.IndexActionResult { return a.Model().IndexActionResult })
	panel.Focusable().AutoFocus().FocusRing(false).Label("技能索引").Style(
		transition(uimotion.Dialog),
		s.Width(680), s.Height(560), s.MaxHeight(s.Percent(100)),
		s.Padding(18), s.Gap(10), s.Radius(24), s.Background(s.Palette.Background), s.FontSize(13),
	)
	ui.Row().Style(line, s.Gap(10)).Children(func() {
		ui.Text("技能索引").Style(s.FontSize(18), s.FontWeight(s.Bold))
		ui.Text("按各 AI 分别管理静态索引或 CLI Top-5").Style(muted, s.FontSize(12), s.Grow(1))
		pill("完成", false).OnClick(a.CloseInspection)
	})
	ui.ScrollView().Style(s.Grow(1), s.Gap(10), s.Padding(0, 16, 4, 0), s.BreakAll(true)).Children(func() {
		ui.DynamicOn(func() indexPanelSnapshot {
			m := a.Model()
			return indexPanelSnapshot{
				inspection: m.Inspection,
				preview:    m.IndexActionPreview,
				result:     m.IndexActionResult,
				loading:    m.Loading,
			}
		}, func(snap indexPanelSnapshot) {
			v := snap.inspection
			if v == nil {
				return
			}
			if v.Loading {
				ui.Text("正在读取…").Style(muted)
				return
			}
			if v.Detail.Problem != "" {
				ui.Text(v.Detail.Problem).Role(ui.RoleAlert).Selectable()
				return
			}
			activeResult := snap.result
			if activeResult == staleResult {
				activeResult = nil
			}
			busy := snap.loading || (activeResult != nil && (activeResult.Saving || activeResult.Verifying))
			first := true
			for _, host := range []p.Host{p.Codex, p.Claude, p.Pi, p.Antigravity} {
				for _, h := range v.Report.Indexes {
					if h.Host != host {
						continue
					}
					if !first {
						hairline()
					}
					first = false
					var hostPreview *app.IndexActionPreview
					if snap.preview != nil && snap.preview.Host == host {
						hostPreview = snap.preview
					}
					var hostResult *app.IndexActionResult
					if activeResult != nil && activeResult.Host == host {
						hostResult = activeResult
					}
					indexHostCard(a, h, hostPreview, hostResult, busy)
				}
			}
			hairline()
			ui.Column().Style(s.Gap(3), s.NoShrink(true)).Children(func() {
				ui.Text("提示：切换模式与修复只影响当前这一个 AI；点取消不写入记录或索引文件。").Style(muted, s.FontSize(11))
				ui.Text("范围：只修改当前 AI 的 kitmesh-skill-index 目录；遇到外部文件占用或未知内容时保留原表不覆盖，不提供一键全修。").Style(muted, s.FontSize(11))
			})
		})
	})
}

func indexModeLabel(m p.IndexMode) string {
	switch m {
	case p.StaticIndex:
		return "静态 catalog.tsv"
	case p.CLIIndex:
		return "CLI Top-5"
	}
	return "未知"
}

func indexCountText(c p.Count, unit string) string {
	if !c.Known {
		return "未知"
	}
	return fmt.Sprintf("%d %s", c.Value, unit)
}

func isIndexQueryFailed(q p.IndexQueryResult) bool {
	switch q.Outcome {
	case p.Verified, p.NotApplicable:
		return false
	case p.Unchecked:
		return strings.TrimSpace(q.Issue.Reason) != ""
	default:
		return true
	}
}

// indexHost 保留供静态字段单测直接渲染单个宿主健康概览。
func indexHost(h p.IndexHealth) {
	indexHostCard(nil, h, nil, nil, false)
}

func indexHostCard(a *app.App, h p.IndexHealth, preview *app.IndexActionPreview, result *app.IndexActionResult, busy bool) {
	hostName := hostNames([]p.Host{h.Host})
	actual := indexModeLabel(h.Actual)
	command := map[p.Verification]string{
		p.Unchecked:          "未知",
		p.Verified:           "可执行",
		p.VerificationFailed: "不可用",
		p.NotApplicable:      "无需使用",
	}[h.Command]
	zeroCLIKept := h.Selected == p.CLIIndex && h.State == p.IndexNotGenerated && h.Rows.Known && h.Rows.Value == 0
	if h.State == p.IndexNotGenerated {
		actual = "未生成索引"
		if h.Selected == p.CLIIndex {
			command = "未生成"
		}
	}

	amberFg := tone(s.Hex("#9a5b00"), s.Hex("#f5b961"))
	amberBg := tone(s.Hex("#fff8ec"), s.Hex("#302514"))
	amberBd := tone(s.Hex("#f0c67a"), s.Hex("#6b4f1d"))
	redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
	redBg := tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
	redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	greenFg := tone(s.Hex("#157347"), s.Hex("#6fd39c"))
	greenBg := tone(s.Hex("#edf9f1"), s.Hex("#172e21"))
	greenBd := tone(s.Hex("#9ad7b4"), s.Hex("#28593d"))
	blueFg := tone(s.Hex("#175cd3"), s.Hex("#7fb3ff"))

	hasWriteFailure := result != nil && !result.Saving && !result.Verifying && result.Err != nil && !result.RegistryUnknown
	hasQueryFailure := result != nil && !result.Saving && !result.Verifying && !result.RegistryUnknown && isIndexQueryFailed(result.QueryResult)
	hasSkipped := result != nil && !result.Saving && !result.Verifying && len(result.Skipped) > 0
	unhealthy := h.State != p.IndexHealthy && h.State != p.IndexNotGenerated

	ui.Column().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
		// 第一行：宿主名 + 状态徽标 + 右侧已选模式
		ui.Row().Style(line, s.Wrap(true), s.Gap(8)).Children(func() {
			ui.Text(hostName).Style(s.FontSize(15), s.FontWeight(s.Bold))
			switch {
			case result != nil && result.Saving:
				exitBadge("正在保存…", amberFg, amberBg, amberBd)
			case result != nil && result.Verifying:
				exitBadge("正在检查…", amberFg, amberBg, amberBd)
			case result != nil && result.RegistryUnknown:
				exitBadge("登记状态未知", redFg, redBg, redBd)
			case hasWriteFailure:
				if result.Operation == p.RepairIndex {
					exitBadge("修复失败 · 保留 "+indexModeLabel(h.Selected)+" 偏好", redFg, redBg, redBd)
				} else {
					exitBadge("写入失败 · 保留 "+indexModeLabel(h.Selected)+" 偏好", redFg, redBg, redBd)
				}
			case result != nil && result.WriteSucceeded && hasQueryFailure:
				exitBadge("已写入、查询未通过", redFg, redBg, redBd)
			case hasQueryFailure:
				exitBadge("查询未通过", redFg, redBg, redBd)
			case result != nil && result.WriteSucceeded && result.QueryResult.Outcome == p.Verified && hasSkipped:
				exitBadge(fmt.Sprintf("CLI Top-5 · %s可用 · %d 条异常已单列", indexCountText(h.Rows, "条"), len(result.Skipped)), amberFg, amberBg, amberBd)
			case result != nil && result.QueryResult.Outcome == p.Verified:
				if result.Operation == p.RepairIndex {
					exitBadge("已修复 · 实际查询通过", greenFg, greenBg, greenBd)
				} else {
					exitBadge("实际查询通过", greenFg, greenBg, greenBd)
				}
			case h.ToolUnavailable:
				exitBadge("CLI 不可用", redFg, redBg, redBd)
			case unhealthy && h.Protected:
				exitBadge("包含未知内容 · 已保留原文件", redFg, redBg, redBd)
			case unhealthy && h.Selected == p.CLIIndex && h.Command == p.VerificationFailed:
				exitBadge("CLI 不可用 · 可修复", amberFg, amberBg, amberBd)
			case unhealthy:
				exitBadge("索引异常 · 可修复", amberFg, amberBg, amberBd)
			}
			ui.Box().Style(s.Grow(1))
			selectedText := "已选 " + indexModeLabel(h.Selected)
			selectedStyle := muted
			switch {
			case zeroCLIKept:
				selectedText = "已选 CLI Top-5（0 条也保留偏好）"
				selectedStyle = s.Of(s.TextColor(blueFg), s.FontWeight(s.Semibold))
			case (hasWriteFailure || hasQueryFailure) && h.Selected == p.CLIIndex:
				selectedText = "已选 CLI Top-5（未自动切回）"
				selectedStyle = s.Of(s.TextColor(redFg), s.FontWeight(s.Semibold))
			case h.Selected == p.CLIIndex && h.State == p.IndexHealthy:
				selectedStyle = s.Of(s.TextColor(greenFg), s.FontWeight(s.Semibold))
			}
			ui.Text(selectedText).Style(selectedStyle, s.FontSize(12))
		})

		// 第二行：盘面状态与预算估算 + 操作按钮
		ui.Row().Style(s.Align(s.Start), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(3)).Children(func() {
				rowCount := indexCountText(h.Rows, "条")
				if h.Protected {
					rowCount = "未知"
				}
				ui.Text("实际：" + actual + " · 收录 " + rowCount + " · CLI " + command)
				ui.Text("发现预算估算　L1 " + indexCountText(h.FirstTurn, "token") + " · L2 " + indexCountText(h.OnDemand, "token")).Style(muted, s.FontSize(12))
				if zeroCLIKept {
					ui.Text("新增按需技能后将直接按 CLI Top-5 生成").Style(muted, s.FontSize(12))
				}
				if h.SuggestCLI {
					ui.Text("已超过 50 条，建议使用 CLI Top-5。").Style(s.TextColor(amberFg), s.FontWeight(s.Semibold), s.FontSize(12))
				}
			})
			if a != nil {
				ui.Row().Style(line, s.Wrap(true), s.Gap(6), s.NoShrink(true)).Children(func() {
					if h.Selected == p.CLIIndex {
						pill("重新检查查询", false).
							Key("index-recheck-" + string(h.Host)).
							Label(hostName + " 重新检查查询").
							Disabled(busy).
							OnClick(func() { _ = a.RecheckIndexQuery(h.Host) })
					}
					if !h.ToolUnavailable && (unhealthy || hasWriteFailure || hasQueryFailure || hasSkipped) {
						repairLabel := indexRepairButtonLabel(h.Protected, hasWriteFailure, hasQueryFailure, hasSkipped, result != nil && result.WriteSucceeded)
						primary := !(h.Protected && !hasWriteFailure)
						pill(repairLabel, primary).
							Key("index-repair-" + string(h.Host)).
							Label(hostName + " " + repairLabel).
							Disabled(busy).
							OnClick(func() { a.PreviewIndexRepair(h.Host) })
					}
					if h.Selected == p.CLIIndex {
						pill("切回静态", false).
							Key("index-mode-" + string(h.Host)).
							Label(hostName + " 切回静态").
							Disabled(busy).
							OnClick(func() { a.PreviewIndexMode(h.Host, p.StaticIndex) })
					} else {
						pill("使用 CLI Top-5", h.SuggestCLI).
							Key("index-mode-" + string(h.Host)).
							Label(hostName + " 使用 CLI Top-5").
							Disabled(busy).
							OnClick(func() { a.PreviewIndexMode(h.Host, p.CLIIndex) })
					}
				})
			}
		})

		// 当前宿主内联确认区（紧邻操作按钮下方，避免被长诊断块挤出首屏）
		if preview != nil && a != nil {
			renderIndexPreview(a, hostName, preview, busy, amberFg, amberBg, amberBd, redFg, redBg, redBd)
		}

		// 盘面既有问题（当前无新的操作结果覆盖时展示）
		if len(h.Issues) > 0 && (result == nil || result.Saving || result.Verifying) {
			if h.Protected && !h.ToolUnavailable {
				ui.Column().Style(s.Gap(4), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(amberBd), s.Background(amberBg)).Children(func() {
					ui.Text("已保留原索引表和外部文件，不会直接覆盖").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(amberFg))
					if strings.TrimSpace(h.TablePath) != "" {
						ui.Text("位置：" + h.TablePath).Style(s.FontSize(11)).Selectable()
					}
					renderProtectedIndexIssues(h.Issues, h.TablePath, h.Selected, h.State)
					ui.Text("下一步：手动核对或移走异常内容后点「重查并重建」；其他目录保持不变。").Style(muted, s.FontSize(11))
				})
			} else {
				renderIndexIssues(h.Issues, h.Selected, h.State)
			}
		}

		// 执行中加载反馈
		if result != nil && (result.Saving || result.Verifying) {
			statusText := "正在保存并核实…"
			if result.Saving {
				statusText = "正在保存偏好并写入索引…"
			} else if result.WriteSucceeded {
				statusText = "索引已写入，正在运行实际查询核实…"
			} else {
				statusText = "正在检查索引并运行实际查询…"
			}
			ui.Row().Style(line, s.Gap(8), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(amberBd), s.Background(amberBg)).Children(func() {
				uimotion.SpinnerIcon(15, statusText)
				ui.Text(statusText).Style(s.FontSize(12), s.TextColor(amberFg))
			})
		}

		// 本次操作结果区
		if result != nil && !result.Saving && !result.Verifying {
			renderIndexResult(hostName, h, result, redFg, redBg, redBd, amberFg, amberBg, amberBd, greenFg, greenBg, greenBd)
		}
	})
}

func renderProtectedIndexIssues(issues []p.Issue, tablePath string, selected p.IndexMode, state p.IndexState) {
	for _, issue := range issues {
		prefix := ""
		if state != p.IndexHealthy {
			prefix = "静态索引未就绪。"
			if selected == p.CLIIndex {
				prefix = "CLI 索引不可用。"
			}
		}
		reason := dedupFailureReason(issue.Reason, []string{issue.Path, tablePath})
		ui.Column().Style(s.Gap(2)).Children(func() {
			if strings.TrimSpace(issue.Path) != "" && issue.Path != tablePath {
				if strings.TrimSpace(tablePath) != "" {
					lbl := "异常位置："
					if filepath.Base(issue.Path) == "SKILL.md" && filepath.Dir(issue.Path) != filepath.Dir(tablePath) {
						lbl = "异常来源行："
					}
					ui.Text(lbl + issue.Path).Style(muted, s.FontSize(11)).Selectable()
				} else {
					ui.Text("位置：" + issue.Path).Style(muted, s.FontSize(11)).Selectable()
				}
			}
			if reason != "" {
				ui.Text(prefix + reason).Role(ui.RoleAlert).Style(s.FontSize(12)).Selectable()
			}
			if strings.TrimSpace(issue.RawErr) != "" {
				ui.Text("原文：" + issue.RawErr).Style(muted, s.FontSize(11)).Selectable()
			}
		})
	}
}

func renderIndexIssues(issues []p.Issue, selected p.IndexMode, state p.IndexState) {
	for _, issue := range issues {
		prefix := ""
		if state != p.IndexHealthy {
			prefix = "静态索引未就绪。"
			if selected == p.CLIIndex {
				prefix = "CLI 索引不可用。"
			}
		}
		reason := dedupFailureReason(issue.Reason, []string{issue.Path})
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(prefix + reason).Role(ui.RoleAlert).Style(s.FontSize(12)).Selectable()
			if strings.TrimSpace(issue.Path) != "" {
				ui.Text("位置：" + issue.Path).Style(muted, s.FontSize(11)).Selectable()
			}
			if strings.TrimSpace(issue.RawErr) != "" {
				ui.Text("原文：" + issue.RawErr).Style(muted, s.FontSize(11)).Selectable()
			}
		})
	}
}

func renderIndexPreview(
	a *app.App,
	hostName string,
	preview *app.IndexActionPreview,
	busy bool,
	amberFg, amberBg, amberBd, redFg, redBg, redBd func() s.Color,
) {
	if preview.ID == 0 {
		ui.Column().Style(s.Gap(6), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(redBd), s.Background(redBg)).Children(func() {
			heading := "当前无法执行该索引操作"
			if preview.RegistryUnknown {
				heading = "当前无法确认：登记状态未知"
			}
			ui.Text(heading).Role(ui.RoleAlert).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(redFg))
			for _, iss := range preview.Issues {
				renderIndexIssueBlock(iss)
			}
			ui.Text("未写入任何记录或索引文件。请先处理上述问题后再试。").Style(muted, s.FontSize(11))
			ui.Row().Style(line, s.Gap(8)).Children(func() {
				ui.Box().Style(s.Grow(1))
				pill("取消", false).Key("index-preview-cancel").Disabled(busy).OnClick(a.CancelIndexAction)
			})
		})
		return
	}

	title := ""
	confirmLabel := ""
	switch preview.Operation {
	case p.SelectIndexMode:
		if preview.TargetMode == p.CLIIndex {
			title = fmt.Sprintf("确认切换 %s 索引模式（先保存偏好，再生成并实际运行一次查询核实）", hostName)
			confirmLabel = "确认切至 CLI Top-5"
		} else {
			title = fmt.Sprintf("确认将 %s 切回静态索引（先保存偏好，再生成 catalog.tsv）", hostName)
			confirmLabel = "确认切回静态"
		}
	case p.RepairIndex:
		title = fmt.Sprintf("确认修复 %s 索引（沿用当前已选 %s，不改动其他 AI）", hostName, indexModeLabel(preview.TargetMode))
		confirmLabel = "确认修复索引"
	default:
		title = fmt.Sprintf("确认执行 %s 索引操作", hostName)
		confirmLabel = "确认执行"
	}

	ui.Column().Style(s.Gap(6), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(amberBd), s.Background(amberBg)).Children(func() {
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(amberFg))
		ui.Text(fmt.Sprintf("仅影响 %s，索引目录：%s；其他 AI 索引不变，点取消零写入。", hostName, preview.IndexPath)).Style(s.FontSize(12)).Selectable()
		if preview.WillMigrateRegistry {
			ui.Text("将同步升级记录格式以保存索引偏好（旧记录原备份只留一份）。").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(amberFg))
			if strings.TrimSpace(preview.MigrationPath) != "" {
				ui.Text("旧记录原备份位置：" + preview.MigrationPath).Style(muted, s.FontSize(11)).Selectable()
			}
		}
		if len(preview.Skipped) > 0 {
			ui.Text(fmt.Sprintf("预览发现 %d 条无效路径将跳过，其余有效条目仍可正常写入：", len(preview.Skipped))).Style(s.FontSize(12), s.TextColor(redFg))
			for _, sk := range preview.Skipped {
				ui.Text(fmt.Sprintf("· %s — %s", sk.Path, sk.Reason)).Style(muted, s.FontSize(11)).Selectable()
			}
		}
		ui.Row().Style(line, s.Gap(8)).Children(func() {
			ui.Box().Style(s.Grow(1))
			pill("取消", false).Key("index-preview-cancel").Disabled(busy).OnClick(a.CancelIndexAction)
			pill(confirmLabel, true).Key("index-preview-confirm").Disabled(busy).OnClick(func() { _ = a.ConfirmIndexAction(preview.ID) })
		})
	})
}

func renderIndexResult(
	hostName string,
	h p.IndexHealth,
	result *app.IndexActionResult,
	redFg, redBg, redBd, amberFg, amberBg, amberBd, greenFg, greenBg, greenBd func() s.Color,
) {
	switch {
	case result.RegistryUnknown:
		ui.Column().Style(s.Gap(6), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(redBd), s.Background(redBg)).Children(func() {
			heading := "登记状态未知"
			note := "无法确认本机登记是否已保存，请勿按已保存或确定未保存处理；已停止索引写入，请恢复登记并重新读取后核对。"
			if result.RegistryReason == registry.ExternallyModified && !result.ModeSaved {
				heading = "登记已在外部更改，未写入索引"
				note = "确认前本机登记已被外部修改，已保留外部内容，未写入索引。请重新读取后再选择。"
			}
			ui.Text(heading).Role(ui.RoleAlert).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(redFg))
			ui.Text(note).Style(s.FontSize(12))
			for _, iss := range result.Issues {
				renderIndexIssueBlock(iss)
			}
		})

	case result.Err != nil:
		ui.Column().Style(s.Gap(6), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(redBd), s.Background(redBg)).Children(func() {
			heading := fmt.Sprintf("未能写入 %s 的技能索引", hostName)
			if result.Operation == p.RepairIndex {
				heading = fmt.Sprintf("未能修复 %s 的技能索引", hostName)
			}
			ui.Text(heading).Role(ui.RoleAlert).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(redFg))
			ui.Text("已保留原索引表和外部文件，不会直接覆盖").Style(s.FontSize(12), s.FontWeight(s.Semibold))
			if result.ModeSaved {
				ui.Text("模式偏好已保存，索引写入未完成。").Style(s.FontSize(12))
			}
			for _, iss := range result.Issues {
				renderIndexIssueBlock(iss)
			}
			ui.Text(fmt.Sprintf("保留内容：保留你的「%s」选择与当前失败原因，不会静默切回。", indexModeLabel(h.Selected))).Style(s.FontSize(12))
			if !h.ToolUnavailable {
				ui.Text("下一步：按上方提示处理后点「重新检查并修复」。").Style(muted, s.FontSize(11))
			}
		})

	case result.WriteSucceeded && result.QueryResult.Outcome == p.Verified:
		ui.Column().Style(s.Gap(4), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(greenBd), s.Background(greenBg)).Children(func() {
			ui.Text(result.QueryMessage()).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(greenFg))
			ui.Text(fmt.Sprintf("实际：%s · 收录 %s，本次查询探测已通过。", indexModeLabel(h.Actual), indexCountText(h.Rows, "条"))).Style(s.FontSize(12))
		})

	case result.WriteSucceeded && isIndexQueryFailed(result.QueryResult):
		ui.Column().Style(s.Gap(6), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(redBd), s.Background(redBg)).Children(func() {
			ui.Text("已写入、查询未通过").Role(ui.RoleAlert).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(redFg))
			ui.Text(fmt.Sprintf("已保留所选「%s」模式，未静默切回。", indexModeLabel(h.Selected))).Style(s.FontSize(12))
			renderIndexQueryFailure(result.QueryResult)
		})

	case result.WriteSucceeded && result.QueryResult.Outcome == p.NotApplicable:
		ui.Column().Style(s.Gap(4), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(greenBd), s.Background(greenBg)).Children(func() {
			switch {
			case h.State == p.IndexNotGenerated && h.Selected == p.CLIIndex:
				ui.Text("已保存 CLI Top-5 偏好（0 条也保留偏好），新增按需技能后将直接按 CLI Top-5 生成。").Style(s.FontSize(12), s.TextColor(greenFg))
			case h.State == p.IndexNotGenerated:
				ui.Text(fmt.Sprintf("已保存%s偏好；当前 0 条按需技能，尚未生成索引。", indexModeLabel(h.Selected))).Style(s.FontSize(12), s.TextColor(greenFg))
			default:
				ui.Text(fmt.Sprintf("已完成并生成 %s（收录 %s）。", indexModeLabel(h.Actual), indexCountText(h.Rows, "条"))).Style(s.FontSize(12), s.TextColor(greenFg))
			}
		})

	case !result.WriteSucceeded && result.QueryResult.Outcome == p.Verified:
		ui.Column().Style(s.Gap(4), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(greenBd), s.Background(greenBg)).Children(func() {
			ui.Text(result.QueryMessage()).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(greenFg))
		})

	case !result.WriteSucceeded && isIndexQueryFailed(result.QueryResult):
		ui.Column().Style(s.Gap(6), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(redBd), s.Background(redBg)).Children(func() {
			ui.Text("查询未通过").Role(ui.RoleAlert).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(redFg))
			ui.Text(fmt.Sprintf("已保留所选「%s」模式，未静默切回。", indexModeLabel(h.Selected))).Style(s.FontSize(12))
			renderIndexQueryFailure(result.QueryResult)
		})

	case !result.WriteSucceeded && result.QueryResult.Outcome == p.NotApplicable:
		ui.Column().Style(s.Gap(4), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(amberBd), s.Background(amberBg)).Children(func() {
			if strings.TrimSpace(result.QueryResult.Issue.Reason) != "" {
				ui.Text(result.QueryResult.Issue.Reason).Style(s.FontSize(12), s.TextColor(amberFg))
			}
			if strings.TrimSpace(result.QueryResult.Next) != "" {
				ui.Text("下一步：" + result.QueryResult.Next).Style(muted, s.FontSize(11))
			}
		})
	}

	if len(result.Skipped) > 0 {
		queryFailed := isIndexQueryFailed(result.QueryResult)
		writeFailed := result.Err != nil && !result.RegistryUnknown
		repairLabel := indexRepairButtonLabel(h.Protected, writeFailed, queryFailed, true, result.WriteSucceeded)
		ui.Column().Style(s.Gap(4), s.Padding(10, 12), s.Radius(10), s.BorderWidth(1), s.BorderColor(redBd), s.Background(redBg)).Children(func() {
			head := fmt.Sprintf("有 %d 条无效路径未写入索引", len(result.Skipped))
			if h.Rows.Known && h.Rows.Value > 0 {
				if queryFailed {
					head = fmt.Sprintf("有 %d 条无效路径未写入索引（其余 %d 条已写入，但查询未通过）", len(result.Skipped), h.Rows.Value)
				} else {
					head = fmt.Sprintf("有 %d 条无效路径未写入索引（其余 %d 条正常可用）", len(result.Skipped), h.Rows.Value)
				}
			}
			ui.Text(head).Role(ui.RoleAlert).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(redFg))
			for _, sk := range result.Skipped {
				ui.Column().Style(s.Gap(2)).Children(func() {
					if strings.TrimSpace(sk.Path) != "" {
						ui.Text("位置：" + sk.Path).Style(s.FontSize(11)).Selectable()
					}
					if reason := dedupFailureReason(sk.Reason, []string{sk.Path}); reason != "" {
						ui.Text("原因：" + reason).Style(muted, s.FontSize(11)).Selectable()
					}
				})
			}
			if queryFailed {
				ui.Text("保留内容：已有记录和其余有效索引条目已保留，但查询尚未通过。").Style(s.FontSize(11))
			} else {
				ui.Text("保留内容：已有记录和其余有效索引保持可用，不会整份作废。").Style(s.FontSize(11))
			}
			next := fmt.Sprintf("下一步：修复或移走该失效路径后点「%s」。", repairLabel)
			if h.Selected == p.CLIIndex {
				next = fmt.Sprintf("下一步：修复或移走该失效路径后点「%s」；也可随时切回静态索引。", repairLabel)
			}
			ui.Text(next).Style(muted, s.FontSize(11))
		})
	}
}

func indexRepairButtonLabel(protected, hasWriteFailure, hasQueryFailure, hasSkipped, writeSucceeded bool) string {
	switch {
	case hasWriteFailure:
		return "重新检查并修复"
	case protected:
		return "重查并重建"
	case hasSkipped && writeSucceeded && !hasQueryFailure:
		return "重新生成"
	default:
		return "修复索引"
	}
}

func renderIndexIssueBlock(iss p.Issue) {
	ui.Column().Style(s.Gap(2), s.Padding(6, 8), s.Radius(6), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
		if strings.TrimSpace(iss.Path) != "" {
			ui.Text("失败位置：" + iss.Path).Style(s.FontSize(11)).Selectable()
		}
		if reason := dedupFailureReason(iss.Reason, []string{iss.Path}); reason != "" {
			ui.Text("原因：" + reason).Style(s.FontSize(11)).Selectable()
		}
		if strings.TrimSpace(iss.RawErr) != "" {
			ui.Text("原文：" + iss.RawErr).Style(muted, s.FontSize(11)).Selectable()
		}
	})
}

func renderIndexQueryFailure(q p.IndexQueryResult) {
	ui.Column().Style(s.Gap(2), s.Padding(6, 8), s.Radius(6), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
		if strings.TrimSpace(q.Issue.Path) != "" {
			ui.Text("失败位置：" + q.Issue.Path).Style(s.FontSize(11)).Selectable()
		}
		reason := dedupFailureReason(q.Issue.Reason, []string{q.Issue.Path})
		if q.Outcome == p.IndexQueryExit && q.ExitCode != 0 && !strings.Contains(reason, fmt.Sprintf("%d", q.ExitCode)) {
			reason = fmt.Sprintf("%s（退出码 %d）", reason, q.ExitCode)
		}
		if reason != "" {
			ui.Text("原因：" + reason).Style(s.FontSize(11)).Selectable()
		}
		if strings.TrimSpace(q.Issue.RawErr) != "" {
			ui.Text("原文：" + q.Issue.RawErr).Style(muted, s.FontSize(11)).Selectable()
		}
		if strings.TrimSpace(q.Next) != "" {
			ui.Text("下一步：" + q.Next).Style(muted, s.FontSize(11)).Selectable()
		}
	})
}
