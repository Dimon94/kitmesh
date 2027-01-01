package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type updateTarget struct {
	path         p.CanonicalPath
	copy, direct bool
	plan         p.CheckoutPlan
}

func updateTargets(m app.SkillReadModel) []updateTarget {
	var items []updateTarget
	for _, c := range m.Candidates() {
		plan, direct := m.DisclosedCheckout(c)
		if !direct {
			plan.Candidate = c
		}
		items = append(items, updateTarget{path: c.Target.Checkout.Root, plan: plan, direct: direct})
	}
	for _, c := range m.Copies {
		if c.State == p.CopyUpdateAvailable {
			items = append(items, updateTarget{path: c.Dir, copy: true})
		}
	}
	return items
}

func (t updateTarget) includes(k p.Skill) bool {
	if t.copy {
		return k.Dir == t.path && k.ID.Source == p.SourceKey(t.path)
	}
	return slices.Contains(k.Checkouts, t.plan.Candidate.Target.Checkout) && slices.Contains(t.plan.Candidate.Skills, k.ID)
}

func (t updateTarget) selection() p.UpdateSelection {
	paths := []p.CanonicalPath{t.path}
	if t.copy {
		return p.UpdateSelection{Originals: paths}
	}
	return p.UpdateSelection{Roots: paths}
}

func updateBlocked(m app.SkillReadModel) bool {
	return m.Updates.Busy() || m.Progress != nil || m.Loading || len(m.PendingExposure) > 0 || m.CheckBlocked != ""
}

func updateControls(a *app.App, t updateTarget, open *ui.Signal[bool]) {
	path := string(t.path)
	disabled := func() bool { return updateBlocked(a.Model()) }
	selected := func() bool {
		v := a.Model().SelectedUpdates
		return slices.Contains(v.Roots, t.path) || slices.Contains(v.Originals, t.path)
	}
	checked := ui.NewSignal(ui.Untrack(selected))
	ui.Watch(selected, func(v, _ bool) { checked.Set(v) })
	ui.Checkbox(checked, "").Label("勾选 " + path).Key("choose-update:" + path).Disabled(disabled).OnChange(func() { a.ToggleUpdate(t.path) })
	pill("更新", false).Key("update:" + path).Label("更新 " + path).Disabled(disabled).OnClick(func() {
		sel := a.Model().SelectedUpdates
		if t.direct && open != nil && open.Peek() && len(sel.Roots)+len(sel.Originals) == 0 {
			a.UpdateCheckout(t.plan)
			return
		}
		a.ReviewUpdates(t.selection())
	})
}

func updateToolbar(a *app.App, state *windowState) {
	ui.Dynamic(func() {
		m := a.Model()
		all := m.AllUpdates()
		hasUpdates := len(all.Roots)+len(all.Originals) > 0 || m.Updates.Phase != ""
		if !hasUpdates && m.Progress == nil {
			return
		}
		ui.Row().Style(line, s.Height(34), s.NoShrink(true), s.Padding(0, 14), s.Gap(10)).Children(func() {
			if hasUpdates {
				visible := map[p.RowID]bool{}
				for _, g := range groups(m, state.current(m), state.filter.Get() == 1, state.skills.selection()) {
					for _, r := range g.visible {
						visible[r.RowID] = true
					}
				}
				hidden := readmodel.HiddenUpdates(m.Catalog, all, visible, m.Query != "")
				selected := m.SelectedUpdates
				n := len(selected.Roots) + len(selected.Originals)
				total := len(all.Roots) + len(all.Originals)
				pill("全部更新", false).Key("update-all").Disabled(updateBlocked(m) || total == 0).OnClick(func() { a.ReviewListUpdates(visible, true) })
				selectLabel := "全选"
				if m.AllUpdatesSelected() {
					selectLabel = "取消全选"
				}
				pill(selectLabel, false).Key("toggle-select-all").Disabled(updateBlocked(m) || total == 0).OnClick(a.ToggleSelectAllUpdates)
				label := fmt.Sprintf("%d 个仓库 · %d 份副本可更新", len(all.Roots), len(all.Originals))
				if m.Updates.Busy() {
					label += "　处理中仍可搜索和阅读"
				} else {
					if len(hidden.Roots) > 0 {
						label += fmt.Sprintf("　%d 份仓库在搜索和筛选外", len(hidden.Roots))
					}
					if len(hidden.Originals) > 0 {
						label += fmt.Sprintf("　%d 份副本在搜索和筛选外", len(hidden.Originals))
					}
				}
				ui.Text(label).Style(muted, s.Grow(1), s.MaxLines(1))
				if n > 0 {
					pill(fmt.Sprintf("更新所选 %d 项", n), true).Key("update-selected").Disabled(updateBlocked(m)).OnClick(func() { a.ReviewListUpdates(visible, false) })
				}
			}
			if m.Progress != nil {
				ui.Text(checkMessage(m)).Style(muted)
			}
		})
	})
}

func updateLine(text string) {
	ui.Text(text).Style(s.FontSize(12), s.BreakAll(true)).Selectable()
}

func versions(before, after string, full bool) {
	if full {
		updateLine("当前提交　" + before)
		updateLine("目标提交　" + after)
	} else {
		updateLine(fmt.Sprintf("%.7s → %.7s", before, after))
	}
}

func updateImpact(impact p.Impact, readers []p.Reach) {
	byPath := map[string][]p.Host{}
	var paths []string
	for _, r := range readers {
		if _, ok := byPath[r.Path]; !ok {
			paths = append(paths, r.Path)
		}
		if !slices.Contains(byPath[r.Path], r.Host) {
			byPath[r.Path] = append(byPath[r.Path], r.Host)
		}
	}
	for _, path := range paths {
		updateLine("读者　" + hostNames(byPath[path]) + "　" + path)
	}
	for _, t := range impact.Targets {
		updateLine("使用位置　" + hostNames([]p.Host{t.Claim.Host}) + " · " + levelNames[t.Claim.Level] + "　" + t.Path)
		if t.Claim.Level == p.Indexed {
			updateLine("索引　" + t.IndexMode + "　" + indexFile(t))
			if issue := t.Work.IndexIssue; issue != nil {
				updateLine("保留　" + issue.Path + "　" + issue.Detail())
			}
		}
	}
	keptUpdateEntries(impact)
	if len(impact.Targets) == 0 {
		updateLine("不单独刷新入口或索引，保留现有档位。")
	}
}

func keptUpdateEntries(impact p.Impact) {
	for _, t := range impact.Targets {
		for _, i := range t.Preserved {
			updateLine("保留共享入口　" + i.AsFound + "　" + hostNames(i.Hosts))
		}
	}
	for _, skip := range impact.Skipped {
		updateLine(strings.Join(nonEmpty("保留", hostNames([]p.Host{skip.Host}), skip.Path, skip.Detail()), "　"))
	}
}

func checkoutDisclosure(m app.SkillReadModel, plan p.CheckoutPlan, full bool) {
	c := plan.Candidate
	id := c.Target.Identity
	updateLine("仓库　" + string(c.Target.Checkout.Root))
	updateLine(fmt.Sprintf("%s　·　%s → %s　·　%d 个新提交", c.Target.Checkout.Source, id.Branch, id.UpstreamRef, plan.Behind))
	versions(c.Head, c.Tip, full)
	var members []string
	for _, skill := range c.Skills {
		name := mappingDir(skill)
		for _, r := range m.Catalog.Skills {
			if r.ID == skill && slices.Contains(r.Checkouts, c.Target.Checkout) {
				name = r.Name + "（" + mappingDir(skill) + "）"
				if m.Query != "" && !slices.ContainsFunc(m.Library.Groups, func(g readmodel.Group) bool {
					return slices.ContainsFunc(g.Rows, func(row readmodel.Entry) bool { return row.RowID == r.RowID })
				}) {
					name += "（搜索外）"
				}
				break
			}
		}
		members = append(members, name)
	}
	updateLine("一起更新　" + strings.Join(members, "、"))
	updateImpact(plan.Impact, plan.Readers)
}

func updatePanel(a *app.App) {
	ui.DynamicOn(func() p.ReviewID { return a.Model().Updates.Review.ID }, func(_ p.ReviewID) {
		details := ui.NewSignal(false)
		ui.Dynamic(func() {
			m := a.Model()
			v := m.Updates
			if v.Phase == "" {
				return
			}
			ui.Column().Style(card, s.Padding(16), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.Text(updateTitle(m)).Role(ui.RoleStatus).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				if v.Err != nil {
					updateLine(v.Err.Error())
				}
				if v.Phase == app.UpdateChecking || v.Phase == app.UpdateShown {
					updateLine("核对不改技能文件和使用位置。Git 跟踪引用和操作记录可能变化。未选目录保持原样。")
					for _, path := range slices.Concat(v.Hidden.Roots, v.Hidden.Originals) {
						updateLine("搜索和筛选外　" + string(path))
					}
				}
				if v.Phase == app.UpdateChecking {
					for _, path := range slices.Concat(v.Requested.Roots, v.Requested.Originals) {
						updateLine("核对范围　" + string(path))
					}
					return
				}
				if v.Phase == app.UpdateShown {
					for _, r := range v.Review.Roots {
						hairline()
						checkoutDisclosure(m, r, details.Get() || len(v.Review.Roots) == 1)
					}
					for _, c := range v.Review.Originals {
						hairline()
						updateLine("受管副本　" + string(c.Copy.Dir))
						updateLine(c.Upstream.Repository + " / " + c.Upstream.File + "　·　整目录替换正文、脚本和资源，保留原件位置与档位。")
						versions(c.Copy.Base.Commit, c.Copy.Tip.Commit, details.Get() || len(v.Review.Originals) == 1)
						if details.Get() {
							updateLine("完整树　" + c.Copy.Base.Tree + " → " + c.Copy.Tip.Tree)
						}
						updateImpact(c.Impact, c.Readers)
					}
				}
				for _, r := range v.Review.Excluded {
					updateResult(r, "")
				}
				for _, r := range v.Kept {
					updateResult(r, "")
				}
				if v.Phase == app.UpdateShown {
					hairline()
					ui.Row().Style(line, s.Gap(8)).Children(func() {
						title := "查看完整提交与入口详情"
						if details.Get() {
							title = "收起完整提交"
						}
						pill(title, false).Key("update-details").OnClick(func() { details.Set(!details.Peek()) })
						ui.Box().Style(s.Grow(1))
						id := v.Review.ID
						pill("取消", false).Key("cancel-updates").OnClick(func() { a.CancelUpdates(id) })
						pill(fmt.Sprintf("确认更新 %d 项", len(v.Review.Roots)+len(v.Review.Originals)), true).Key("confirm-updates").OnClick(func() { a.ConfirmUpdates(id) })
					})
					return
				}
				updateReport(a, m)
			})
		})
	})
}

func updateTitle(m app.SkillReadModel) string {
	v := m.Updates
	n := len(v.Review.Roots) + len(v.Review.Originals)
	switch v.Phase {
	case app.UpdateChecking:
		return fmt.Sprintf("正在核对 %d 项", len(v.Requested.Roots)+len(v.Requested.Originals))
	case app.UpdateShown:
		if len(v.Previous) > 0 {
			return "只确认上次失败的目录"
		}
		if n == 1 && len(v.Review.Originals) == 1 {
			return "只更新这份受管副本"
		}
		if v.All {
			return fmt.Sprintf("核对全部更新 · %d 项", n)
		}
		return fmt.Sprintf("核对所选更新 · %d 项", n)
	case app.UpdateApplying:
		return fmt.Sprintf("正在更新第 %d 项，共 %d 项", len(v.Results)+1, n)
	case app.UpdateRefreshing:
		return "正在刷新使用位置并重新扫描"
	case app.UpdateCancelled:
		return "已取消本次更新"
	}
	if n == 0 {
		return "本次没有可更新项"
	}
	ok, failed := 0, 0
	for _, r := range v.Results {
		if r.Stage == p.UpdateRefresh {
			if r.Outcome == p.UpdateFailed {
				return "内容已更新 · 使用位置待核实"
			}
			continue
		}
		if r.Outcome == p.UpdateSuccess {
			ok++
		} else if r.Outcome == p.UpdateFailed {
			failed++
		}
	}
	if m.Summary != nil && failed > 0 {
		return "重新检查完成 · 请核对仍可更新的目录"
	}
	if ok > 0 && failed > 0 {
		return fmt.Sprintf("部分完成 · %d 项成功，%d 项失败", ok, failed)
	}
	return fmt.Sprintf("更新结果 · %d 项成功，%d 项失败，%d 项跳过", ok, failed, n-ok-failed)
}

func verificationText(v p.Verification) string {
	switch v {
	case p.Verified:
		return "已核实"
	case p.NotApplicable:
		return "不适用"
	case p.VerificationFailed:
		return "失败"
	case p.Unchecked:
		return "未核对"
	}
	return "未确认"
}

func updateResult(r p.Result, prefix string) {
	hairline()
	if r.Stage == p.UpdateRefresh {
		for _, b := range r.Readbacks {
			updateLine(prefix + hostNames([]p.Host{b.Target.Claim.Host}) + " 入口 · " + verificationText(b.Entry) + "　" + b.Target.Path)
			if b.Index != p.NotApplicable {
				updateLine("索引 · " + verificationText(b.Index) + "　" + indexFile(b.Target))
			}
			for _, issue := range b.Issues {
				updateLine(issue.Path + "　" + issue.Detail())
			}
		}
	} else {
		status := "已保留"
		if r.Outcome == p.UpdateSuccess {
			status = "内容已更新"
		} else if r.FailureReason == p.InterruptedUnknown {
			status = "结果未知"
		} else if r.Outcome == p.UpdateFailed && r.Stage != p.UpdateReview {
			status = "更新失败"
		}
		color := s.Palette.TextMuted
		if r.Outcome == p.UpdateSuccess {
			color = s.Hex("#248b53")
		} else if r.Outcome == p.UpdateFailed {
			color = s.Palette.Danger
		}
		ui.Row().Style(line, s.Gap(8)).Children(func() {
			ui.Text(prefix+status).Style(s.FontWeight(s.Semibold), s.TextColor(color))
			ui.Text(string(r.Path)).Style(s.Grow(1), s.Basis(0), s.FontSize(12), s.BreakAll(true)).Selectable()
		})
		if r.Facts != nil {
			updateLine("实际提交　" + r.Facts.Head)
		}
	}
	if r.Reason != "" {
		updateLine(r.Reason + r.Recovery)
	}
	if r.HistoryErr != nil {
		updateLine("历史未确认　" + r.HistoryErr.Error())
	}
}

func updateReport(a *app.App, m app.SkillReadModel) {
	v := m.Updates
	for _, r := range v.Results {
		updateResult(r, "")
		if r.Outcome != p.UpdateSuccess {
			continue
		}
		switch r.Stage {
		case p.UpdateForward:
			for _, plan := range v.Review.Roots {
				if plan.Candidate.Target.Checkout.Root == r.Path {
					keptUpdateEntries(plan.Impact)
				}
			}
		case p.UpdateReplace:
			for _, plan := range v.Review.Originals {
				if plan.Copy.Dir == r.Path {
					updateLine("已核实整份目录　" + plan.Copy.Tip.Commit)
					keptUpdateEntries(plan.Impact)
				}
			}
		}
	}
	for _, r := range v.Previous {
		updateResult(r, "上次 · ")
	}
	if v.Busy() {
		paths := []p.CanonicalPath{}
		for _, r := range v.Review.Roots {
			paths = append(paths, r.Candidate.Target.Checkout.Root)
		}
		for _, c := range v.Review.Originals {
			paths = append(paths, c.Copy.Dir)
		}
		for i, path := range paths {
			if i >= len(v.Results) {
				status := "等待更新"
				if i == len(v.Results) {
					status = "正在更新"
				}
				updateLine(status + "　" + string(path))
			}
		}
		return
	}
	if v.HistoryErr != nil {
		updateLine("历史未确认　" + v.HistoryErr.Error())
	}
	switch {
	case v.Phase == app.UpdateCancelled:
		updateLine("已清除选择，旧确认已失效。请重新检查后再选。")
		for _, root := range v.Review.Roots {
			updateLine("未更新　" + string(root.Candidate.Target.Checkout.Root))
		}
		for _, copy := range v.Review.Originals {
			updateLine("未替换　" + string(copy.Copy.Dir))
		}
	case len(v.Results) == 0:
		updateLine("技能文件、使用位置和索引均未改动。Git 跟踪引用和操作记录可能变化。")
	case v.ScanErr != nil:
		updateLine("完整扫描失败　" + v.ScanErr.Error())
	default:
		updateLine("完整扫描已完成。")
	}
	if m.Summary != nil {
		updateLine(checkMessage(m))
		for _, r := range v.Results {
			if r.Outcome != p.UpdateFailed || r.Stage == p.UpdateRefresh {
				continue
			}
			for _, t := range updateTargets(m) {
				if t.path == r.Path {
					updateLine("可重新核对　" + string(t.path))
					pill("重新核对", true).Label("重新核对 " + string(r.Path)).Key("review-again:" + string(r.Path)).Disabled(updateBlocked(m)).OnClick(func() { a.ReviewUpdates(t.selection()) })
				}
			}
		}
	}
	hairline()
	ui.Row().Style(line, s.Gap(8)).Children(func() {
		pill("查看最近活动", false).Key("update-history").OnClick(a.OpenHistory)
		ui.Text("重新检查不会重试更新").Style(muted, s.Grow(1))
		pill("收起结果", false).Key("dismiss-updates").OnClick(a.DismissUpdates)
		pill("重新检查", true).Key("recheck-updates").Disabled(updateBlocked(m)).OnClick(a.CheckNow)
	})
}
