package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var exitStatusOrder = []app.ExitStatus{
	app.ExitFailed,
	app.ExitNotRun,
	app.ExitRemoved,
	app.ExitPreserved,
	app.ExitMissing,
}

func exitSkillName(m app.SkillReadModel, id p.SkillID, original p.CanonicalPath, fallback string) string {
	if fallback != "" {
		return fallback
	}
	for _, skill := range m.Catalog.Skills {
		if skill.Workspace == "" && skill.ID == id && skill.Name != "" {
			return skill.Name
		}
	}
	for _, ms := range m.Records.Managed {
		if ms.ID == id && ms.DirectorySlug != "" {
			return ms.DirectorySlug
		}
	}
	if original != "" {
		return filepath.Base(string(original))
	}
	if id.RelativeDir != "" {
		return filepath.Base(id.RelativeDir)
	}
	return "所选技能"
}

func hasExitStatus(items []app.ExitItem, status app.ExitStatus) bool {
	return slices.ContainsFunc(items, func(item app.ExitItem) bool { return item.Status == status })
}

func hasExitKindStatus(items []app.ExitItem, kind app.ExitItemKind, status app.ExitStatus) bool {
	return slices.ContainsFunc(items, func(item app.ExitItem) bool { return item.Kind == kind && item.Status == status })
}

func exitPreviewBlocked(c *app.ExposureConfirm) bool {
	if c == nil || c.Exit == nil {
		return true
	}
	return c.Err != nil || (c.ID == 0 && !c.Saving) || hasExitStatus(c.Exit.Items, app.ExitFailed)
}

func exitPreviewStatusLabel(status app.ExitStatus) string {
	switch status {
	case app.ExitNotRun:
		return "将撤回"
	case app.ExitPreserved:
		return "保留"
	case app.ExitMissing:
		return "已缺失"
	case app.ExitFailed:
		return "阻断"
	case app.ExitRemoved:
		return "已撤回"
	default:
		return string(status)
	}
}

func exitReportStatusLabel(status app.ExitStatus) string {
	switch status {
	case app.ExitRemoved:
		return "已撤回"
	case app.ExitPreserved:
		return "保留"
	case app.ExitMissing:
		return "缺失"
	case app.ExitFailed:
		return "失败"
	case app.ExitNotRun:
		return "未执行"
	default:
		return string(status)
	}
}

func exitItemKindLabel(kind app.ExitItemKind) string {
	switch kind {
	case app.ExitEntry:
		return "入口"
	case app.ExitIndex:
		return "索引行"
	case app.ExitRule:
		return "个人指引"
	case app.ExitOriginal:
		return "原件"
	case app.ExitRegistry:
		return "管理记录"
	case app.ExitAuthorization:
		return "旧链接移除授权"
	case app.ExitHandoff:
		return "Magpie 交接"
	default:
		return string(kind)
	}
}

func exitStageSummary(stage app.ExitStage, registryUnknown bool) (string, string) {
	switch stage {
	case app.ExitWithdraw:
		return "撤回入口时中断", "撤回受管入口或索引时中断。当前状态未完全确认，请先重新检查实际目录，再决定下一步。"
	case app.ExitCommit:
		if registryUnknown {
			return "登记状态未知", "撤回入口后保存记录的结果未确认。当前状态未知，请先重新检查实际目录，再决定下一步。"
		}
		return "记录尚未保存", "撤回入口后保存记录时中断。当前状态未完全确认，请先重新检查实际目录，再决定下一步。"
	case app.ExitReadback:
		return "读回核实未完成", "操作已执行但读回核实中断。当前状态未完全确认，请先重新检查实际目录，再决定下一步。"
	case app.ExitComplete:
		return "已完成", ""
	default:
		return "状态待核实", "当前状态未完全确认，请先重新检查实际目录，再决定下一步。"
	}
}

func exitActionTitle(action app.ExitAction, name string, hosts []p.Host, recordOnly bool) string {
	switch action {
	case app.ExitStopHost:
		return "停用 " + name + " 在 " + hostNames(hosts) + " 上的入口"
	case app.ExitStopAll:
		return "停用 " + name + " 在全部 AI 上的入口"
	case app.ExitRelease:
		if recordOnly {
			return "解除失联技能 " + name + " 的管理"
		}
		return "解除 " + name + " 的管理"
	default:
		return "退出 " + name
	}
}

func exitBadge(text string, fg, bg, border func() s.Color) {
	ui.Box().Style(
		s.Padding(2, 8), s.Radius(6), s.BorderWidth(1),
		s.Background(bg), s.BorderColor(border),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(fg))
	})
}

func exitCallout(title, body string, danger bool) {
	fg := tone(s.Hex("#9a5b00"), s.Hex("#f5b851"))
	bg := tone(s.Hex("#fff8eb"), s.Hex("#2e2414"))
	border := tone(s.Hex("#e8c07a"), s.Hex("#6b4f1d"))
	if danger {
		fg = tone(s.Hex("#b42318"), s.Hex("#ff8078"))
		bg = tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
		border = tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	}
	ui.Column().Style(
		s.Padding(6, 10), s.Gap(2), s.Radius(8), s.BorderWidth(1),
		s.Background(bg), s.BorderColor(border), s.BreakAll(true),
	).Children(func() {
		t := ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(fg))
		if danger {
			t.Role(ui.RoleAlert)
		}
		if body != "" {
			ui.Text(body).Style(s.FontSize(12), s.TextColor(tone(s.Hex("#473720"), s.Hex("#d8d8da")))).Selectable()
		}
	})
}

func exitFactRow(label, value string, danger, okTone bool) {
	ui.Row().Style(s.Align(s.Start), s.Gap(12), s.BreakAll(true)).Children(func() {
		ui.Text(label).Style(s.Width(68), s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
		color := controlText()
		if danger {
			color = tone(s.Hex("#b42318"), s.Hex("#ff8078"))
		} else if okTone {
			color = tone(s.Hex("#16794c"), s.Hex("#5fd39a"))
		}
		txt := ui.Text(value).Style(s.Grow(1), s.Basis(0), s.FontSize(12), s.TextColor(color)).Selectable()
		if danger {
			txt.Role(ui.RoleAlert)
		}
	})
}

func exitItemTitle(item app.ExitItem) string {
	kind := exitItemKindLabel(item.Kind)
	if item.Host == "" {
		return kind
	}
	title := hostNames([]p.Host{item.Host}) + " · " + kind
	if item.Workspace != "" {
		title += " · 项目 " + filepath.Base(string(item.Workspace))
	}
	return title
}

func exitInspectButton(a *app.App, key string, id p.SkillID, original p.CanonicalPath, item app.ExitItem, name string) {
	if item.Host == "" {
		return
	}
	dir := cmp.Or(item.Dir, original)
	label := "使用位置　" + name + " · " + exitItemTitle(item)
	pill("使用位置", false).Key(key).Label(label).OnClick(func() {
		row, scope := resolveInspectTarget(a.Model(), id, dir, item.Workspace, item.Host, name)
		a.InspectSkill(row, scope)
	})
}

func exitActionButton(label, key string, destructive bool, disabled func() bool, onClick func()) ui.Element {
	bg := tone(s.Hex("#161616"), s.Hex("#e5e5e7"))
	fg := tone(s.Hex("#ffffff"), s.Hex("#161616"))
	hover := s.Hover(s.Opacity(0.88))
	if destructive {
		bg = tone(s.Hex("#b42318"), s.Hex("#c4382f"))
		fg = func() s.Color { return s.Hex("#ffffff") }
	}
	return ui.ButtonBase().Key(key).Label(label).Disabled(disabled).OnClick(onClick).Style(
		s.Height(30), s.Padding(0, 14), s.Radius(7), s.FontWeight(s.Medium),
		s.Background(bg), s.TextColor(fg), hover, disabledButton(),
	).Children(func() {
		ui.Text(label).Style(s.NoWrap(true), s.MaxLines(1))
	})
}

func exitStopScopeSummary(action app.ExitAction, hosts []p.Host, items []app.ExitItem) string {
	counts := map[p.Host]int{}
	rows := map[p.Host]int{}
	for _, item := range items {
		if item.Host == "" || item.Status != app.ExitNotRun {
			continue
		}
		if item.Kind == app.ExitIndex {
			rows[item.Host]++
		} else {
			counts[item.Host]++
		}
	}
	var ordered []p.Host
	for _, h := range hosts {
		if !slices.Contains(ordered, h) {
			ordered = append(ordered, h)
		}
	}
	for _, item := range items {
		if item.Host != "" && item.Status == app.ExitNotRun && !slices.Contains(ordered, item.Host) {
			ordered = append(ordered, item.Host)
		}
	}
	if len(ordered) == 0 {
		return "全部已启用 AI"
	}
	parts := make([]string, 0, len(ordered))
	for _, h := range ordered {
		label := hostNames([]p.Host{h})
		if n := counts[h]; n > 0 {
			label += fmt.Sprintf(" 撤 %d 项", n)
		} else if rows[h] == 0 {
			label += "（无待撤项）"
		}
		if rows[h] > 0 {
			label += fmt.Sprintf(" · 删除 %d 行索引", rows[h])
		}
		parts = append(parts, label)
	}
	summary := strings.Join(parts, " · ")
	if action == app.ExitStopHost {
		summary += "（单停时其余 AI 不变）"
	}
	return summary
}

func exitItemPath(item app.ExitItem) string {
	if item.FailedPath != "" {
		return item.FailedPath
	}
	return item.Path
}

func exitItemDetail(item app.ExitItem) string {
	return item.Reason + item.RawErr
}

const exitUnknownReason = "无法确认要移除哪些入口。请点「重新检查」后再确认。"

func exitBlockedReasons(c *app.ExposureConfirm) []string {
	type dedupKey struct {
		path   string
		reason string
		rawErr string
	}
	var failed []app.ExitItem
	indexByKey := map[dedupKey]int{}
	for _, item := range c.Exit.Items {
		if item.Status != app.ExitFailed {
			continue
		}
		k := dedupKey{exitItemPath(item), item.Reason, item.RawErr}
		if idx, exists := indexByKey[k]; exists {
			if failed[idx].Host == "" && item.Host != "" {
				failed[idx] = item
			}
			continue
		}
		indexByKey[k] = len(failed)
		failed = append(failed, item)
	}
	reasons := make([]string, 0, len(failed)+1)
	covered := map[string]bool{}
	for _, item := range failed {
		path := exitItemPath(item)
		itemDetail := exitItemDetail(item)
		addStructuredIssueCovered(covered, item.Path, item.Reason)
		addStructuredIssueCovered(covered, item.Path, itemDetail)
		addStructuredIssueCovered(covered, path, itemDetail)
		detail := strings.Join(nonEmpty(exitItemTitle(item), path, itemDetail), "：")
		if strings.TrimSpace(detail) != "" {
			covered[detail] = true
			reasons = append(reasons, detail)
		}
	}
	reasons = appendUniqueErrorEntries(reasons, c.Err, covered)
	if len(reasons) == 0 && !c.Stale {
		reasons = append(reasons, exitUnknownReason)
	}
	return reasons
}

func exitPreviewCard(a *app.App, window *windowState, edit editExposure) {
	ui.Show(func() bool {
		c := a.Model().ExposurePreview
		return c != nil && c.Exit != nil && !isBatchPreview(c)
	}, func() {
		ui.DynamicOn(func() *app.ExposureConfirm { return a.Model().ExposurePreview }, func(c *app.ExposureConfirm) {
			if c == nil || c.Exit == nil || isBatchPreview(c) {
				return
			}
			if c.Exit.Action == app.ExitRelease {
				window.trackModal(ui.NewSignal(true))
			}
			renderExitPreview(a, edit, c)
		})
	})
}

func renderExitPreview(a *app.App, edit editExposure, c *app.ExposureConfirm) {
	if c == nil || c.Exit == nil {
		return
	}
	ex := c.Exit
	m := ui.Untrack(a.Model)
	name := exitSkillName(m, ex.ID, ex.Original, c.SkillName)
	blocked := exitPreviewBlocked(c)
	lostBlocked := blocked && (ex.RecordOnly || (ex.Action == app.ExitRelease && hasExitKindStatus(ex.Items, app.ExitOriginal, app.ExitMissing)))

	amberFg := tone(s.Hex("#9a5b00"), s.Hex("#f5b851"))
	amberBg := tone(s.Hex("#fff8eb"), s.Hex("#2e2414"))
	amberBd := tone(s.Hex("#e8c07a"), s.Hex("#6b4f1d"))
	redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
	redBg := tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
	redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))

	ui.Column().Style(card, s.Padding(14), s.Gap(8), s.BreakAll(true)).Children(func() {
		switch {
		case blocked:
			title := "无法停用 " + name + " 的入口"
			badgeText := "无法确认 · 已保留"
			subtitle := "当前存在阻断条件或证据不足，已保留原有记录与入口。"
			disabledLabel := "确认停用（不可用）"
			if lostBlocked {
				title = "无法仅移除失联技能 " + name + " 的记录"
				badgeText = "仍有残留或无法核实 · 已保留"
				subtitle = "仅在核实原目录登记、全部宿主已停用，且入口、索引、独占指引与旧链接移除授权均已清空后，才可移除记录。"
				disabledLabel = "确认解除（不可用）"
			} else if ex.Action == app.ExitRelease {
				title = "无法解除 " + name + " 的管理"
				disabledLabel = "确认解除（不可用）"
			}
			if c.Stale {
				subtitle = "技能文件或管理记录已变化，上次确认已失效。"
			}
			ui.Row().Style(line, s.Wrap(true)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					ui.Text(title).Role(ui.RoleAlert).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(redFg))
					ui.Text(subtitle).Style(muted)
				})
				exitBadge(badgeText, redFg, redBg, redBd)
			})
			hairline()
			ui.ScrollView().Style(s.MaxHeight(340), s.Gap(8), s.Padding(0, scrollbarGutter, 0, 0)).Children(func() {
				reasons := exitBlockedReasons(c)
				for i, reason := range reasons {
					exitFactRow(fmt.Sprintf("阻断原因 %d", i+1), reason, true, false)
				}
				exitFactRow("保留内容", "已保留原管理记录和完整索引表，未删除任何文件。", false, false)
				next := "处理上述原因后，点「重新检查」。"
				if c.Stale {
					next = "请点「重新检查」，核对要移除的入口后再确认。"
					if slices.ContainsFunc(reasons, func(reason string) bool { return reason != exitUnknownReason }) {
						next = "先处理上述原因，再点「重新检查」，核对要移除的入口后再确认。"
					}
				}
				exitFactRow("下一步", next, false, false)
			})
			hairline()
			ui.Row().Style(line, s.Justify(s.End)).Children(func() {
				ui.Button("关闭").AutoFocus().Key("cancel-exit").Style(s.Radius(7)).OnClick(a.CancelPreview)
				ui.Button("重新检查").Key("recheck-exit").Style(s.Radius(7)).Disabled(func() bool { return a.Model().ExposureRechecking }).OnClick(a.RecheckExposure)
				ui.Button(disabledLabel).Key("confirm-exit-disabled").Style(disabledButton(), s.Radius(7)).Disabled(true)
			})

		case ex.RecordOnly:
			ui.Row().Style(line, s.Wrap(true)).Children(func() {
				ui.Text("解除失联技能 "+name+" 的管理").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1))
				exitBadge("已确认清空 · 仅移除记录", amberFg, amberBg, amberBd)
			})
			hairline()
			origText := string(ex.Original)
			if origText == "" {
				origText = "原目录"
			}
			ui.ScrollView().Style(s.MaxHeight(340), s.Gap(8), s.Padding(0, scrollbarGutter, 0, 0)).Children(func() {
				exitCallout(
					"确认后将失去原目录记录和自动维护",
					"原文件 "+origText+" 已找不到。本次只移除 KitMesh 记录，之后不再跟踪原路径或提示残留。",
					false,
				)
				exitFactRow("已核实清空", "仅存一条原目录记录 · 所有 AI 均已停用 · 无待撤入口、索引条目、独占指引或旧链接移除授权。", false, true)
				exitFactRow("保留内容", "独立旧入口（如有）保持原样，不修改任何磁盘目录或 AI 配置。", false, false)
				exitFactRow("下一步", "确认不再需要维护请点「确认仅移除记录」；若只是目录移走，请先恢复原目录再重查。", false, false)
				if len(ex.Items) > 0 {
					renderExitItems(ex.Items, exitPreviewStatusLabel)
				}
				if c.Stale {
					staleBanner(c)
				}
			})
			hairline()
			exitConfirmActions(a, edit, c, "确认仅移除记录", true)

		default:
			badgeText, confirmLabel := "全部停用", "确认停用"
			bFg, bBg, bBd := amberFg, amberBg, amberBd
			destructive := false
			switch ex.Action {
			case app.ExitStopHost:
				badgeText = "单个停用"
			case app.ExitRelease:
				badgeText, confirmLabel = "解除管理", "确认解除管理"
				bFg, bBg, bBd = redFg, redBg, redBd
				destructive = true
			}
			ui.Row().Style(line, s.Wrap(true)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					ui.Text(exitActionTitle(ex.Action, name, ex.Hosts, false)).Style(s.FontSize(15), s.FontWeight(s.Semibold))
					if ex.Action == app.ExitRelease {
						ui.Text("移出 KitMesh 管理记录，不删除原文件").Style(muted)
					}
				})
				exitBadge(badgeText, bFg, bBg, bBd)
			})
			hairline()
			ui.ScrollView().Style(s.MaxHeight(340), s.Gap(8), s.Padding(0, scrollbarGutter, 0, 0)).Children(func() {
				if ex.Action == app.ExitRelease {
					exitFactRow("解除后", "移除该技能的管理记录、各 AI 的档位和旧链接移除授权。", false, false)
					exitFactRow("执行顺序", "先撤回全部受管入口、该技能的索引行和独占指引，再删记录。", false, false)
					if ex.Original != "" {
						exitFactRow("原件保留", string(ex.Original)+" 原文件不变，不恢复旧链。", false, true)
					}
					ui.Column().Style(
						s.Padding(10, 12), s.Gap(4), s.Radius(8), s.BorderWidth(1),
						s.Background(inset()), s.BorderColor(s.Palette.Border),
					).Children(func() {
						ui.Text("以后可以重新交给 KitMesh 管理").Style(s.FontSize(13), s.FontWeight(s.Semibold))
						ui.Text("重扫若仍见原文件或独立入口，会显示为未管理，可随时再接管。").Style(muted)
					})
					if c.HasSharedReadable {
						exitSharedReaderCallout(c)
					}
					exitFactRow("保留内容", "原文件、其他技能的指引、共享入口和独立副本保留。", false, false)
					exitFactRow("用法统计", "解除后，新启动的会话不再按本技能的旧用法计算。之前的启动和近 30 天历史仍按当时用法计算，不会被清除。", false, false)
				} else {
					exitFactRow("停用后", "仍由 KitMesh 管理，保留列表条目和原文件。", false, false)
					exitFactRow("执行顺序", "先撤回受管入口和本技能的索引行，再保存停用。", false, false)
					exitFactRow("影响范围", exitStopScopeSummary(ex.Action, ex.Hosts, ex.Items), false, false)
					if c.HasSharedReadable {
						exitSharedReaderCallout(c)
					}
					exitFactRow("保留内容", "原文件、管理记录、历史用法和共享入口全部保留。", false, false)
					exitFactRow("下一步", "停用后随时可在原行直接重新开启。", false, false)
				}
				if len(ex.Items) > 0 {
					renderExitItems(ex.Items, exitPreviewStatusLabel)
				}
				if c.Stale {
					staleBanner(c)
				}
			})
			hairline()
			exitConfirmActions(a, edit, c, confirmLabel, destructive)
		}
	})
}

func exitConfirmActions(a *app.App, edit editExposure, c *app.ExposureConfirm, confirmLabel string, destructive bool) {
	ui.Row().Style(line, s.Justify(s.End)).Children(func() {
		savingStatus(c)
		ui.Button("取消").AutoFocus().Key("cancel-exit").Style(s.Radius(7)).Disabled(c.Saving).OnClick(a.CancelPreview)
		ui.Button("重查").Key("recheck-exit").Style(s.Radius(7)).Disabled(func() bool { return c.Saving || a.Model().ExposureRechecking }).OnClick(a.RecheckExposure)
		if !c.Stale && (c.ID != 0 || c.Saving) {
			exitActionButton(confirmLabel, "confirm-exit", destructive, func() bool {
				return a.Model().Loading || a.Model().Progress != nil || c.Saving
			}, func() {
				if edit != nil {
					_ = edit.confirm(c)
				} else {
					_ = a.ConfirmExposurePlan(c.ID)
				}
			})
		}
	})
}

func exitSharedReaderCallout(c *app.ExposureConfirm) {
	var parts []string
	for _, r := range c.SharedReaders {
		parts = append(parts, hostNames(r.Hosts)+" 仍可读 "+r.AsFound)
	}
	body := "共享入口保持原样；不改共享入口，不标彻底停用。"
	if len(parts) > 0 {
		body = strings.Join(parts, "；") + "；不改共享入口，不标彻底停用。"
	}
	exitCallout("独立旧入口仍可能被调用", body, false)
}

func renderExitItems(items []app.ExitItem, status func(app.ExitStatus) string) {
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text("本次核对项").Style(s.FontSize(12), s.FontWeight(s.Semibold))
		for _, item := range items {
			ui.Row().Style(line, s.Padding(6, 8), s.Radius(6), s.Background(inset()), s.Wrap(true)).Children(func() {
				ui.Text(status(item.Status)).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.Width(48))
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					ui.Text(strings.Join(nonEmpty(exitItemTitle(item), exitItemPath(item)), "　")).Style(s.FontSize(12), s.BreakAll(true)).Focusable().Selectable()
					if item.Status == app.ExitNotRun && item.IndexRow != "" {
						ui.Text("保留索引表，只删本技能的行。对应入口　" + item.IndexRow).Style(muted, s.BreakAll(true)).Selectable()
					}
					if detail := exitItemDetail(item); detail != "" {
						ui.Text(detail).Style(muted, s.BreakAll(true))
					}
				})
			})
		}
	})
}

func showExitReportCard(rep *app.ExposureOutcomeReport) bool {
	if rep == nil || rep.Exit == nil {
		return false
	}
	return rep.Exit.Stage != app.ExitComplete || rep.Err != nil || rep.UnlistedErr != nil || rep.Rechecked
}

func exitReportCard(a *app.App, window *windowState) {
	var dismissed *ui.Signal[*app.ExposureOutcomeReport]
	if window != nil && window.batch != nil {
		dismissed = window.batch.dismissedExitReport
	} else {
		dismissed = ui.NewSignal[*app.ExposureOutcomeReport](nil)
	}
	ui.Show(func() bool {
		m := a.Model()
		rep := m.ExposureReport
		return showExitReportCard(rep) && dismissed.Get() != rep &&
			(m.ExposurePreview == nil || rep.Exit.Disclosure.Action != app.ExitRelease)
	}, func() {
		ui.DynamicOn(func() *app.ExposureOutcomeReport { return a.Model().ExposureReport }, func(rep *app.ExposureOutcomeReport) {
			if !showExitReportCard(rep) || dismissed.Peek() == rep {
				return
			}
			if rep.Exit.Disclosure.Action == app.ExitRelease {
				window.trackModal(ui.NewSignal(true))
			}
			renderExitReport(a, rep, func() { dismissed.Set(rep) })
		})
	})
}

func renderExitReport(a *app.App, rep *app.ExposureOutcomeReport, dismiss func()) {
	if rep == nil || rep.Exit == nil {
		return
	}
	er := rep.Exit
	m := ui.Untrack(a.Model)
	name := exitSkillName(m, er.Disclosure.ID, er.Disclosure.Original, "")
	interrupted := er.Stage != app.ExitComplete || rep.Err != nil
	stageShort, stageDetail := exitStageSummary(er.Stage, er.RegistryUnknown)

	redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
	redBg := tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
	redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	okFg := tone(s.Hex("#16794c"), s.Hex("#5fd39a"))
	okBg := tone(s.Hex("#ecfdf3"), s.Hex("#152c21"))
	okBd := tone(s.Hex("#9ce0bc"), s.Hex("#24573e"))
	amberFg := tone(s.Hex("#9a5b00"), s.Hex("#f5b851"))
	amberBg := tone(s.Hex("#fff8eb"), s.Hex("#2e2414"))
	amberBd := tone(s.Hex("#e8c07a"), s.Hex("#6b4f1d"))
	neutralFg := controlMuted()
	neutralBg := inset()
	neutralBd := func() s.Color { return s.Palette.Border }

	counts := map[app.ExitStatus]int{}
	for _, item := range er.Items {
		counts[item.Status]++
	}
	var countParts []string
	for _, st := range exitStatusOrder {
		if interrupted || counts[st] > 0 {
			countParts = append(countParts, fmt.Sprintf("%s %d", exitReportStatusLabel(st), counts[st]))
		}
	}

	ui.Column().Style(card, s.Padding(10, 12), s.Gap(6), s.BreakAll(true)).Children(func() {
		actionTitle := exitActionTitle(er.Disclosure.Action, name, er.Disclosure.Hosts, er.Disclosure.RecordOnly)
		if rep.Rechecked {
			ui.Row().Style(line, s.Wrap(true)).Children(func() {
				ui.Text("重新检查完成 · 请按当前实际状态重新选择").Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1))
				ui.Text("上次确认已作废 · 不自动重跑").Style(muted)
			})
		} else {
			ui.Row().Style(line, s.Wrap(true)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					if interrupted {
						ui.Text("未完成："+actionTitle+" · "+stageShort).Role(ui.RoleAlert).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(redFg))
						if stageDetail != "" {
							ui.Text(stageDetail).Style(muted, s.FontSize(12))
						}
					} else {
						ui.Text("已完成："+actionTitle).Role(ui.RoleStatus).Style(s.FontSize(14), s.FontWeight(s.Semibold))
					}
				})
				if len(countParts) > 0 {
					badgeText := strings.Join(countParts, " · ")
					if interrupted {
						exitBadge(badgeText, redFg, redBg, redBd)
					} else {
						exitBadge(badgeText, okFg, okBg, okBd)
					}
				}
			})
		}

		var body ui.Element
		if er.Disclosure.Action == app.ExitRelease {
			body = ui.ScrollView().Style(s.MaxHeight(290))
		} else {
			body = ui.Column()
		}
		body.Style(s.Gap(6)).Children(func() {
			if rep.Rechecked {
				for _, lineText := range rep.RecheckSummary {
					readable(lineText)
				}
				hairline()
				ui.Text("上次操作结果（已作废，仅作对照）").Style(muted)
				ui.Row().Style(line, s.Wrap(true)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
						if interrupted {
							ui.Text("未完成："+actionTitle+" · "+stageShort).Role(ui.RoleAlert).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(redFg))
							if stageDetail != "" {
								ui.Text(stageDetail).Style(muted)
							}
						} else {
							ui.Text("已完成："+actionTitle).Role(ui.RoleStatus).Style(s.FontSize(14), s.FontWeight(s.Semibold))
						}
					})
					if len(countParts) > 0 {
						badgeText := strings.Join(countParts, " · ")
						if interrupted {
							exitBadge(badgeText, redFg, redBg, redBd)
						} else {
							exitBadge(badgeText, okFg, okBg, okBd)
						}
					}
				})
			}
			renderUnlistedErrors(rep.UnlistedErr, "copy-exit-unlisted")

			if er.MayRecreate || er.RemovalAuthorizationMayPersist || er.RegistryUnknown {
				riskTitle, riskBody := exitRiskCopy(er.Stage, er.RegistryUnknown, er.MayRecreate, er.RemovalAuthorizationMayPersist)
				exitCallout(riskTitle, riskBody, true)
			}

			if len(er.Items) > 0 {
				type indexedItem struct {
					idx  int
					item app.ExitItem
				}
				var failedItems, otherItems []indexedItem
				otherCounts := map[app.ExitStatus]int{}
				for i, item := range er.Items {
					if item.Status == app.ExitFailed {
						failedItems = append(failedItems, indexedItem{i, item})
					} else {
						otherItems = append(otherItems, indexedItem{i, item})
						otherCounts[item.Status]++
					}
				}
				if len(failedItems) > 0 {
					ui.Column().Style(s.Gap(4)).Children(func() {
						ui.Text(fmt.Sprintf("%s（%d）", exitReportStatusLabel(app.ExitFailed), len(failedItems))).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(redFg))
						for _, entry := range failedItems {
							item := entry.item
							key := fmt.Sprintf("inspect-exit:%d:%s:%s:%s", entry.idx, item.Workspace, item.Host, item.Dir)
							copyKey := fmt.Sprintf("copy-exit:%d:%s:%s", entry.idx, item.Host, item.Path)
							var inspectFn func()
							if item.Host != "" {
								it := item
								inspectFn = func() {
									exitInspectButton(a, key, er.Disclosure.ID, er.Disclosure.Original, it, name)
								}
							}
							renderFailureCard(failureCardFromExitItem(item, copyKey, inspectFn))
						}
					})
				}
				if len(otherItems) > 0 {
					var headingParts []string
					for _, st := range exitStatusOrder {
						if st == app.ExitFailed || otherCounts[st] == 0 {
							continue
						}
						headingParts = append(headingParts, fmt.Sprintf("%s（%d）", exitReportStatusLabel(st), otherCounts[st]))
					}
					ui.Column().Style(s.Gap(3)).Children(func() {
						ui.Text(strings.Join(headingParts, " · ")).Style(s.FontSize(11), s.FontWeight(s.Semibold), muted)
						for _, st := range exitStatusOrder {
							if st == app.ExitFailed || otherCounts[st] == 0 {
								continue
							}
							label := exitReportStatusLabel(st)
							stFg, stBg, stBd := neutralFg, neutralBg, neutralBd
							switch st {
							case app.ExitRemoved:
								stFg, stBg, stBd = okFg, okBg, okBd
							case app.ExitPreserved, app.ExitNotRun:
								stFg, stBg, stBd = amberFg, amberBg, amberBd
							}
							for _, entry := range otherItems {
								if entry.item.Status != st {
									continue
								}
								item := entry.item
								key := fmt.Sprintf("inspect-exit:%d:%s:%s:%s", entry.idx, item.Workspace, item.Host, item.Dir)
								ui.Row().Style(line, s.Padding(4, 8), s.Radius(6), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
									exitBadge(label, stFg, stBg, stBd)
									ui.Text(exitItemTitle(item)).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.NoShrink(true))
									ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(1)).Children(func() {
										if path := exitItemPath(item); path != "" {
											ui.Text(path).Style(muted, s.FontSize(11), s.BreakAll(true)).Selectable()
										}
										if detail := exitItemDetail(item); detail != "" {
											ui.Text(detail).Style(muted, s.FontSize(11), s.BreakAll(true)).Selectable()
										}
									})
									exitInspectButton(a, key, er.Disclosure.ID, er.Disclosure.Original, item, name)
								})
							}
						}
					})
				}
			}
		})

		hairline()
		ui.Row().Style(line, s.Wrap(true)).Children(func() {
			ui.Text("重新检查不改技能、登记和索引，会更新用量统计，不会自动重复执行上次操作").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(amberFg), s.Grow(1))
			if dismiss != nil {
				ui.Button("关闭").Key("dismiss-exit-report").Style(s.Radius(7)).OnClick(dismiss)
			}
			exitActionButton("重新检查", "recheck-exit-report", false, func() bool {
				return a.Model().ExposureRechecking
			}, a.RecheckExposure)
		})
	})
}

func exitRiskCopy(stage app.ExitStage, registryUnknown, mayRecreate, removalAuth bool) (string, string) {
	if registryUnknown {
		title := "登记状态未知 · 请重新读取后核对"
		body := "管理记录保存结果未知，请重新读取后核对；若旧登记仍在，后续执行更新或再次确认改档时可能重新生成入口。"
		if removalAuth {
			title = "请注意两项风险：登记状态未知，旧移除授权仍可能生效"
			body += "旧移除授权尚未结束，仍可能触发移除。"
		}
		return title, body
	}
	recreateReason := func() string {
		switch stage {
		case app.ExitWithdraw:
			return "撤回阶段中断，管理记录仍保留原启用设置；后续执行更新或再次确认改档时，可能按旧登记重新生成入口。"
		case app.ExitCommit:
			return "保存记录时中断，管理记录仍保留原启用设置；后续执行更新或再次确认改档时，可能按旧登记重新生成入口。"
		default:
			return "核对阶段发现异常，管理记录仍保留原启用设置；后续执行更新或再次确认改档时，可能按旧登记重新生成入口。"
		}
	}
	switch {
	case mayRecreate && removalAuth:
		return "请注意两项风险：后续更新或再次改档可能重建入口，旧移除授权仍可能生效",
			recreateReason() + "旧移除授权尚未结束，仍可能触发移除。"
	case mayRecreate:
		title := "旧登记尚未改写 · 后续更新或再次改档可能重建入口"
		if stage == app.ExitCommit {
			title = "保存中断 · 后续更新或再次改档可能重建入口"
		}
		return title, recreateReason()
	default:
		return "请注意风险：旧移除授权仍可能生效", "旧移除授权尚未结束，仍可能触发移除。"
	}
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	return out
}

type exitRegistryState int

const (
	exitRegUnsaved exitRegistryState = iota
	exitRegSaved
	exitRegUnknown
)

func exitRegistryStatus(er *app.ExitReport) exitRegistryState {
	if er == nil {
		return exitRegUnsaved
	}
	if er.RegistryUnknown {
		return exitRegUnknown
	}
	if er.Stage == app.ExitReadback || er.Stage == app.ExitComplete {
		return exitRegSaved
	}
	return exitRegUnsaved
}

type exitHostFacts struct {
	inDisclosure   bool
	failed         []app.ExitItem
	hasNotRun      bool
	hasRemoved     bool
	hasMissing     bool
	hasPreserved   bool
	removedEntry   bool
	removedIndex   bool
	removedRule    bool
	removedOther   []string
	missingEntry   bool
	missingIndex   bool
	missingRule    bool
	missingOther   []string
	preservedEntry bool
}

func exitEntryFactText(hf *exitHostFacts) string {
	var parts []string
	switch {
	case hf.removedEntry:
		parts = append(parts, "专属入口已撤回")
	case hf.missingEntry:
		parts = append(parts, "入口原本已缺失")
	case hf.preservedEntry:
		parts = append(parts, "共享入口已保留")
	}
	var removedExtra []string
	if hf.removedIndex {
		removedExtra = append(removedExtra, "索引")
	}
	if hf.removedRule {
		removedExtra = append(removedExtra, "个人指引")
	}
	removedExtra = append(removedExtra, hf.removedOther...)
	if len(removedExtra) > 0 {
		parts = append(parts, strings.Join(removedExtra, "、")+"已撤回")
	}
	if len(parts) == 0 {
		var missingExtra []string
		if hf.missingIndex {
			missingExtra = append(missingExtra, "索引")
		}
		if hf.missingRule {
			missingExtra = append(missingExtra, "个人指引")
		}
		missingExtra = append(missingExtra, hf.missingOther...)
		if len(missingExtra) > 0 {
			parts = append(parts, strings.Join(missingExtra, "、")+"原本已缺失")
		} else if hf.hasPreserved {
			parts = append(parts, "共享入口已保留")
		}
	}
	if len(parts) == 0 {
		return "入口未改动"
	}
	return strings.Join(parts, "，")
}

// exitRowOutcomes 仅按本次退出报告的事实，计算需清理旧结果的宿主范围与每个宿主的唯一行内结果。
func exitRowOutcomes(report *app.ExposureOutcomeReport, name string) (clearHosts []p.Host, entries []targetOutcome) {
	if report == nil || report.Exit == nil {
		return nil, nil
	}
	er := report.Exit
	d := er.Disclosure
	regState := exitRegistryStatus(er)

	sharedReadable := map[p.Host]bool{}
	for _, o := range report.Outcomes {
		if o.SharedReadable {
			sharedReadable[o.Host] = true
		}
	}

	var allHosts []p.Host
	byHost := map[p.Host]*exitHostFacts{}
	ensureHost := func(h p.Host) *exitHostFacts {
		hf := byHost[h]
		if hf == nil {
			hf = &exitHostFacts{}
			byHost[h] = hf
			allHosts = append(allHosts, h)
		}
		return hf
	}
	for _, h := range d.Hosts {
		if h != "" {
			ensureHost(h).inDisclosure = true
		}
	}
	var hostlessFailed []app.ExitItem
	for _, item := range er.Items {
		if item.Host == "" {
			if item.Status == app.ExitFailed {
				hostlessFailed = append(hostlessFailed, item)
			}
			continue
		}
		hf := ensureHost(item.Host)
		switch item.Status {
		case app.ExitFailed:
			hf.failed = append(hf.failed, item)
		case app.ExitNotRun:
			hf.hasNotRun = true
		case app.ExitRemoved:
			hf.hasRemoved = true
			switch item.Kind {
			case app.ExitEntry:
				hf.removedEntry = true
			case app.ExitIndex:
				hf.removedIndex = true
			case app.ExitRule:
				hf.removedRule = true
			default:
				if lbl := exitItemKindLabel(item.Kind); lbl != "" && !slices.Contains(hf.removedOther, lbl) {
					hf.removedOther = append(hf.removedOther, lbl)
				}
			}
		case app.ExitMissing:
			hf.hasMissing = true
			switch item.Kind {
			case app.ExitEntry:
				hf.missingEntry = true
			case app.ExitIndex:
				hf.missingIndex = true
			case app.ExitRule:
				hf.missingRule = true
			default:
				if lbl := exitItemKindLabel(item.Kind); lbl != "" && !slices.Contains(hf.missingOther, lbl) {
					hf.missingOther = append(hf.missingOther, lbl)
				}
			}
		case app.ExitPreserved:
			hf.hasPreserved = true
			if item.Kind == app.ExitEntry {
				hf.preservedEntry = true
			}
		}
	}

	for _, h := range allHosts {
		hf := byHost[h]
		if !hf.inDisclosure && len(hf.failed) == 0 && !hf.hasNotRun && !hf.hasRemoved && !hf.hasMissing {
			continue
		}
		clearHosts = append(clearHosts, h)
		base := exposureTarget{
			id:    d.ID,
			dir:   d.Original,
			host:  h,
			level: p.Disabled,
			name:  name,
		}
		prefix := name + " · " + hostNames([]p.Host{h})
		fact := exitEntryFactText(hf)
		switch {
		case len(hf.failed) > 0:
			failedCopy := slices.Clone(hf.failed)
			errMsg := hf.failed[0].Reason
			if errMsg == "" {
				errMsg = hf.failed[0].RawErr
			}
			if errMsg == "" {
				errMsg = "撤回失败"
			}
			entries = append(entries, targetOutcome{
				exposureTarget:  base,
				origin:          report.Origin,
				err:             errMsg,
				exitFailed:      &failedCopy,
				registryUnknown: er.RegistryUnknown,
			})
		case hf.hasNotRun:
			entries = append(entries, targetOutcome{
				exposureTarget: base,
				origin:         report.Origin,
				exitSummary:    prefix + " 未执行。",
			})
		case regState == exitRegUnknown:
			entries = append(entries, targetOutcome{
				exposureTarget: base,
				origin:         report.Origin,
				exitSummary:    prefix + " " + fact + "，登记状态未知。",
			})
		case regState == exitRegUnsaved:
			entries = append(entries, targetOutcome{
				exposureTarget: base,
				origin:         report.Origin,
				exitSummary:    prefix + " " + fact + "，登记未保存，仍按原用法登记。",
			})
		case sharedReadable[h]:
			if d.Action == app.ExitRelease {
				entries = append(entries, targetOutcome{
					exposureTarget: base,
					origin:         report.Origin,
					exitSummary:    prefix + " " + fact + "（共享入口仍可读）。",
				})
			} else {
				entries = append(entries, targetOutcome{
					exposureTarget: base,
					origin:         report.Origin,
					sharedReadable: true,
				})
			}
		default:
			if d.Action == app.ExitRelease {
				entries = append(entries, targetOutcome{
					exposureTarget: base,
					origin:         report.Origin,
					exitSummary:    prefix + " " + fact + "。",
				})
			} else if hf.hasRemoved || hf.hasMissing {
				entries = append(entries, targetOutcome{
					exposureTarget: base,
					origin:         report.Origin,
				})
			} else {
				entries = append(entries, targetOutcome{
					exposureTarget: base,
					origin:         report.Origin,
					exitSummary:    prefix + " " + fact + "。",
				})
			}
		}
	}

	if len(hostlessFailed) > 0 {
		failedCopy := slices.Clone(hostlessFailed)
		errMsg := hostlessFailed[0].Reason
		if errMsg == "" {
			errMsg = hostlessFailed[0].RawErr
		}
		if errMsg == "" {
			errMsg = "登记保存失败"
		}
		entries = append(entries, targetOutcome{
			exposureTarget: exposureTarget{
				id:    d.ID,
				dir:   d.Original,
				name:  name,
				level: p.Disabled,
			},
			origin:          report.Origin,
			err:             errMsg,
			exitFailed:      &failedCopy,
			registryUnknown: er.RegistryUnknown,
		})
	}
	return clearHosts, entries
}
