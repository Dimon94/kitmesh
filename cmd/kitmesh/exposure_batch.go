package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const batchOriginPrefix = "batch-exposure:"

type batchTargetKey struct {
	id   p.SkillID
	host p.Host
}

type batchState struct {
	active           *ui.Signal[bool]
	seq              uint64
	currentOrigin    *ui.Signal[string]
	previewItems     *ui.Signal[[]p.Selection]
	scopeInvalidated *ui.Signal[bool]
	lastReport          *ui.Signal[string]
	dismissedReport     *ui.Signal[*app.ExposureOutcomeReport]
	dismissedExitReport *ui.Signal[*app.ExposureOutcomeReport]
	confirmedBlocked    map[string]map[batchTargetKey]bool
	selected         *ui.Signal[map[p.SkillID]bool]
	hosts            *ui.Signal[map[p.Host]p.ExposureLevel]
	overrides        *ui.Signal[map[p.SkillID]map[p.Host]p.ExposureLevel]
	editing          *ui.Signal[map[p.SkillID]bool]
}

func newBatchState() *batchState {
	return &batchState{
		active:           ui.NewSignal(false),
		currentOrigin:    ui.NewSignal(""),
		previewItems:     ui.NewSignalFunc([]p.Selection(nil), nil),
		scopeInvalidated: ui.NewSignal(false),
		lastReport:          ui.NewSignal(""),
		dismissedReport:     ui.NewSignal[*app.ExposureOutcomeReport](nil),
		dismissedExitReport: ui.NewSignal[*app.ExposureOutcomeReport](nil),
		confirmedBlocked:    map[string]map[batchTargetKey]bool{},
		selected:         ui.NewSignalFunc(map[p.SkillID]bool{}, nil),
		hosts:            ui.NewSignalFunc(map[p.Host]p.ExposureLevel{}, nil),
		overrides:        ui.NewSignalFunc(map[p.SkillID]map[p.Host]p.ExposureLevel{}, nil),
		editing:          ui.NewSignalFunc(map[p.SkillID]bool{}, nil),
	}
}

func (b *batchState) recordConfirmedBlocked(origin string, targets []p.InstallTarget) {
	if b == nil || origin == "" {
		return
	}
	if b.confirmedBlocked == nil {
		b.confirmedBlocked = map[string]map[batchTargetKey]bool{}
	}
	blocked := make(map[batchTargetKey]bool, len(targets))
	for _, t := range targets {
		blocked[batchTargetKey{id: t.Claim.ID, host: t.Claim.Host}] = true
	}
	b.confirmedBlocked[origin] = blocked
}

func (b *batchState) blockedForOrigin(origin string) map[batchTargetKey]bool {
	if b == nil || origin == "" {
		return nil
	}
	return b.confirmedBlocked[origin]
}

func (b *batchState) showingReport(rep *app.ExposureOutcomeReport) bool {
	if b == nil || rep == nil || rep.Exit != nil || (len(rep.Outcomes) == 0 && rep.UnlistedErr == nil) {
		return false
	}
	allowed := b.lastReport.Get()
	return allowed != "" && rep.Origin == allowed && b.dismissedReport.Get() != rep
}

func (b *batchState) showingExitReport(rep *app.ExposureOutcomeReport) bool {
	return b != nil && showExitReportCard(rep) && b.dismissedExitReport.Get() != rep
}

func (b *batchState) showingReportFor(rep *app.ExposureOutcomeReport, origin string) bool {
	return origin != "" && (b.showingReport(rep) || b.showingExitReport(rep)) && rep.Origin == origin
}

func isBatchOrigin(origin string) bool {
	return strings.HasPrefix(origin, batchOriginPrefix)
}

func isBatchPreview(c *app.ExposureConfirm) bool {
	return c != nil && isBatchOrigin(c.Origin)
}

func sameBatchSelections(a, b []p.Selection) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Host != b[i].Host || a[i].Level != b[i].Level || a[i].Original.Path != b[i].Original.Path || a[i].Location.Dir != b[i].Location.Dir {
			return false
		}
	}
	return true
}

func (b *batchState) enter(visible []member) {
	sel := make(map[p.SkillID]bool, len(visible))
	for _, r := range visible {
		sel[r.id] = true
	}
	b.currentOrigin.Set("")
	b.previewItems.Set(nil)
	b.scopeInvalidated.Set(false)
	b.lastReport.Set("")
	b.selected.Set(sel)
	b.hosts.Set(map[p.Host]p.ExposureLevel{})
	b.overrides.Set(map[p.SkillID]map[p.Host]p.ExposureLevel{})
	b.editing.Set(map[p.SkillID]bool{})
	b.active.Set(true)
}

func (b *batchState) preview(a *app.App, items []p.Selection) {
	b.seq++
	origin := fmt.Sprintf("%s%d", batchOriginPrefix, b.seq)
	b.currentOrigin.Set(origin)
	b.previewItems.Set(slices.Clone(items))
	b.scopeInvalidated.Set(false)
	b.lastReport.Set("")
	a.PreviewExposurePlan(origin, items)
}

func (b *batchState) invalidateScope(a *app.App) {
	if c := ui.Untrack(a.Model).ExposurePreview; c != nil && c.Origin == b.currentOrigin.Peek() && !c.Saving {
		a.CancelPreview()
	}
	b.currentOrigin.Set("")
	b.previewItems.Set(nil)
	b.scopeInvalidated.Set(true)
}

func (b *batchState) close(a *app.App) {
	if c := ui.Untrack(a.Model).ExposurePreview; isBatchPreview(c) && !c.Saving {
		a.CancelPreview()
	}
	b.currentOrigin.Set("")
	b.previewItems.Set(nil)
	b.scopeInvalidated.Set(false)
	b.active.Set(false)
	b.selected.Set(map[p.SkillID]bool{})
	b.hosts.Set(map[p.Host]p.ExposureLevel{})
	b.overrides.Set(map[p.SkillID]map[p.Host]p.ExposureLevel{})
	b.editing.Set(map[p.SkillID]bool{})
}

func visibleManagedPersonal(m app.SkillReadModel, state *windowState) (visible []member, hiddenCount int) {
	scope := state.current(m)
	updates := state.filter.Get() == 1
	sel := state.skills.selection()
	seen := map[p.SkillID]bool{}
	for _, g := range groups(m, scope, updates, sel) {
		if g.project || g.local {
			continue
		}
		for _, r := range g.visible {
			if r.Workspace != "" || r.original == nil || r.lost {
				continue
			}
			if !seen[r.id] {
				seen[r.id] = true
				visible = append(visible, r)
			}
		}
	}
	slices.SortStableFunc(visible, func(a, b member) int { return cmp.Compare(a.Name, b.Name) })
	for _, ms := range m.Records.Managed {
		if !seen[ms.ID] {
			hiddenCount++
		}
	}
	return visible, hiddenCount
}

func (b *batchState) effectiveLevel(id p.SkillID, host p.Host, defaults map[p.Host]p.ExposureLevel, overrides map[p.SkillID]map[p.Host]p.ExposureLevel) (p.ExposureLevel, bool) {
	def, on := defaults[host]
	if !on {
		return p.Unselected, false
	}
	if ov, ok := overrides[id][host]; ok && ov != def {
		return ov, true
	}
	return def, false
}

func (b *batchState) hasOverride(id p.SkillID, defaults map[p.Host]p.ExposureLevel, overrides map[p.SkillID]map[p.Host]p.ExposureLevel) bool {
	for h, def := range defaults {
		if ov, ok := overrides[id][h]; ok && ov != def {
			return true
		}
	}
	return false
}

func (b *batchState) buildSelections(visible []member, installedHosts []p.Host) []p.Selection {
	sel := b.selected.Peek()
	defaults := b.hosts.Peek()
	overrides := b.overrides.Peek()
	var items []p.Selection
	for _, r := range visible {
		if !sel[r.id] {
			continue
		}
		for _, h := range installedHosts {
			if _, on := defaults[h]; !on {
				continue
			}
			lvl, _ := b.effectiveLevel(r.id, h, defaults, overrides)
			items = append(items, r.selection(h, lvl))
		}
	}
	return items
}

func batchEntryBar(a *app.App, state *windowState) {
	ui.Show(func() bool {
		if state.batch == nil || state.batch.active.Get() {
			return false
		}
		m := a.Model()
		if m.Blocked != nil || !m.Loaded {
			return false
		}
		visible, _ := visibleManagedPersonal(m, state)
		return len(visible) >= 2
	}, func() {
		ui.Row().Style(line, s.Height(30), s.NoShrink(true), s.Padding(0, 14), s.Justify(s.End)).Children(func() {
			pill("批量调整", false).Key("enter-batch").Disabled(func() bool {
				m := a.Model()
				return m.Loading || m.Progress != nil || m.Updates.Busy() || len(m.PendingExposure) > 0
			}).OnClick(func() {
				visible, _ := visibleManagedPersonal(ui.Untrack(a.Model), state)
				state.batch.enter(visible)
			})
		})
	})
}

func batchOutcomeBanner(a *app.App, state *windowState) {
	ui.Show(func() bool {
		return state.batch != nil && state.batch.showingReport(a.Model().ExposureReport)
	}, func() {
		ui.DynamicOn(func() *app.ExposureOutcomeReport { return a.Model().ExposureReport }, func(rep *app.ExposureOutcomeReport) {
			batchOutcomeBannerForReport(a, state, rep)
		})
	})
}

func batchOutcomeBannerForReport(a *app.App, state *windowState, rep *app.ExposureOutcomeReport) {
	if rep == nil || rep.Exit != nil || (len(rep.Outcomes) == 0 && rep.UnlistedErr == nil) {
		return
	}
			blockedSet := state.batch.blockedForOrigin(rep.Origin)
			skills := map[p.SkillID]bool{}
			okCount, failCount, claimSavedCount, unknownCount := 0, 0, 0, 0
			hasPartialFiles := false
			var failed, preBlocked []app.ExposureTargetOutcome
			for _, o := range rep.Outcomes {
				if blockedSet[batchTargetKey{id: o.ID, host: o.Host}] {
					preBlocked = append(preBlocked, o)
					continue
				}
				skills[o.ID] = true
				if o.Err != nil || len(o.Readback.Issues) > 0 || o.Readback.RegistryUnknown {
					failCount++
					failed = append(failed, o)
					if o.Readback.RegistryUnknown {
						unknownCount++
					} else if o.Level != p.Disabled && o.ClaimSaved && o.Err != nil {
						claimSavedCount++
					}
					if len(o.Readback.EntryCompleted) > 0 {
						hasPartialFiles = true
					}
				} else {
					okCount++
				}
			}
			execTotal := okCount + failCount
			countLabel := batchCountText(len(skills), execTotal)
			redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
			redBg := tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
			redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
			okFg := tone(s.Hex("#16794c"), s.Hex("#5fd39a"))
			okBg := tone(s.Hex("#ecfdf3"), s.Hex("#152c21"))
			okBd := tone(s.Hex("#9ce0bc"), s.Hex("#24573e"))
			amberFg := tone(s.Hex("#9a5b00"), s.Hex("#f5b851"))
			amberBg := tone(s.Hex("#fff8eb"), s.Hex("#2e2414"))
			amberBd := tone(s.Hex("#e8c07a"), s.Hex("#6b4f1d"))

			ui.Column().Style(card, s.Padding(12, 14), s.Gap(8)).Children(func() {
				ui.Row().Style(line, s.Wrap(true), s.Gap(8)).Children(func() {
					switch {
					case (failCount > 0 || (rep.UnlistedErr != nil && len(preBlocked) == 0)) && okCount == 0:
						title := "批量调整未生效"
						if execTotal > 0 {
							title = fmt.Sprintf("批量调整未生效（%s）", countLabel)
						}
						ui.Text(title).Role(ui.RoleAlert).Style(s.FontSize(14), s.FontWeight(s.Semibold))
						if failCount > 0 {
							exitBadge(fmt.Sprintf("成功 0 处 · 失败 %d 处", failCount), redFg, redBg, redBd)
						}
						switch {
						case claimSavedCount > 0 && claimSavedCount == failCount && unknownCount == 0:
							exitBadge("登记已保存", amberFg, amberBg, amberBd)
						case claimSavedCount > 0:
							exitBadge(fmt.Sprintf("登记已保存 %d/%d 处", claimSavedCount, failCount), amberFg, amberBg, amberBd)
						}
						if unknownCount > 0 {
							exitBadge(fmt.Sprintf("登记状态未知 %d 处", unknownCount), amberFg, amberBg, amberBd)
						}
					case failCount > 0:
						ui.Text(fmt.Sprintf("批量调整部分完成（%s）", countLabel)).Role(ui.RoleAlert).Style(s.FontSize(14), s.FontWeight(s.Semibold))
						exitBadge(fmt.Sprintf("成功 %d 处", okCount), okFg, okBg, okBd)
						exitBadge(fmt.Sprintf("失败 %d 处", failCount), redFg, redBg, redBd)
						if claimSavedCount > 0 {
							exitBadge(fmt.Sprintf("登记已保存 %d 处", claimSavedCount), amberFg, amberBg, amberBd)
						}
						if unknownCount > 0 {
							exitBadge(fmt.Sprintf("登记状态未知 %d 处", unknownCount), amberFg, amberBg, amberBd)
						}
					case rep.UnlistedErr != nil:
						ui.Text(fmt.Sprintf("批量调整未完全确认（%s）", countLabel)).Role(ui.RoleAlert).Style(s.FontSize(14), s.FontWeight(s.Semibold))
						exitBadge(fmt.Sprintf("成功 %d 处", okCount), okFg, okBg, okBd)
						exitBadge("存在未归项错误", redFg, redBg, redBd)
					case len(preBlocked) > 0:
						msg := fmt.Sprintf("批量调整已执行（%s）：成功 %d 处；另有 %d 处需先处理，未改动。", countLabel, okCount, len(preBlocked))
						ui.Text(msg).Role(ui.RoleStatus).Style(s.FontSize(13), s.FontWeight(s.Semibold))
					default:
						msg := fmt.Sprintf("批量调整已完成：%s 全部生效。", countLabel)
						ui.Text(msg).Role(ui.RoleStatus).Style(s.FontSize(13), s.FontWeight(s.Semibold))
					}
					ui.Box().Style(s.Grow(1))
					ui.Button("关闭").Key("dismiss-batch-report").Style(s.Radius(7)).OnClick(func() { state.batch.dismissedReport.Set(rep) })
				})
				if failCount > 0 {
					var subParts []string
					if okCount == 0 {
						switch {
						case unknownCount > 0 && claimSavedCount == 0:
							subParts = append(subParts, "登记保存状态未知，请重新读取后核对当前设置。")
						case claimSavedCount > 0 && hasPartialFiles:
							subParts = append(subParts, "已保存目标档位登记，部分文件已更新但入口未能完成生效。")
						case claimSavedCount > 0:
							subParts = append(subParts, "已保存目标档位登记，但磁盘入口未能完成更新。")
						case hasPartialFiles:
							subParts = append(subParts, "部分文件已更新，但调整未能完成。")
						default:
							subParts = append(subParts, fmt.Sprintf("%d 处改动失败，请按各项提示分别处理后重新选择。", failCount))
						}
						if unknownCount > 0 && claimSavedCount > 0 {
							subParts = append(subParts, fmt.Sprintf("另有 %d 处登记状态未知，请重新读取后核对。", unknownCount))
						}
					} else {
						subParts = append(subParts, fmt.Sprintf("成功 %d 处，失败 %d 处；请按下方失败项提示处理后重新选择。", okCount, failCount))
						if hasPartialFiles {
							subParts = append(subParts, "部分文件已更新，失败项入口未能完成生效。")
						}
						if unknownCount > 0 {
							subParts = append(subParts, fmt.Sprintf("其中 %d 处登记状态未知，请重新读取后核对。", unknownCount))
						}
					}
					if len(preBlocked) > 0 {
						subParts = append(subParts, fmt.Sprintf("另有 %d 处需先处理，未改动。", len(preBlocked)))
					}
					ui.Text(strings.Join(subParts, " ")).Style(s.FontSize(12), muted)
				}
				renderUnlistedErrors(rep.UnlistedErr, "copy-batch-unlisted")
				for i, o := range failed {
					out := o
					copyKey := fmt.Sprintf("copy-batch-fail:%d:%s:%s", i, out.Host, out.Dir)
					inspectFn := func() {
						inspectResultButton(a, "inspect-batch-fail:"+string(out.Host)+":"+string(out.Dir), out.ID, out.Dir, out.Workspace, out.Host, out.Name)
					}
					renderFailureCard(failureCardFromOutcome(out, copyKey, inspectFn))
				}
				for _, o := range preBlocked {
					detail := joinDetailSections(outcomeErrorDetails(o)...)
					ui.Row().Style(line, s.Wrap(true)).Children(func() {
						ui.Text("需先处理（未改动）："+o.Name+" · "+hostNames([]p.Host{o.Host})+"："+detail).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
						inspectResultButton(a, "inspect-batch-blocked:"+string(o.Host)+":"+string(o.Dir), o.ID, o.Dir, o.Workspace, o.Host, o.Name)
					})
				}
			})
}

func batchPanel(a *app.App, state *windowState, edit editExposure) {
	b := state.batch
	ui.Watch(func() *app.ExposureOutcomeReport { return a.Model().ExposureReport }, func(rep, prev *app.ExposureOutcomeReport) {
		cur := b.currentOrigin.Peek()
		if rep != nil && rep != prev && cur != "" && rep.Origin == cur {
			b.lastReport.Set(rep.Origin)
			b.currentOrigin.Set("")
			b.previewItems.Set(nil)
			b.active.Set(false)
		}
	})
	ui.WatchFunc(func() []p.Selection {
		m := a.Model()
		visible, _ := visibleManagedPersonal(m, state)
		return b.buildSelections(visible, m.InstalledHosts)
	}, func(liveItems, _ []p.Selection) {
		cur := b.currentOrigin.Peek()
		if cur == "" {
			return
		}
		c := ui.Untrack(a.Model).ExposurePreview
		if c == nil || c.Origin != cur || c.Saving {
			return
		}
		if !sameBatchSelections(liveItems, b.previewItems.Peek()) {
			b.invalidateScope(a)
		}
	}, sameBatchSelections)
	ui.Dynamic(func() {
		c := a.Model().ExposurePreview
		cur := b.currentOrigin.Get()
		if c != nil && cur != "" && c.Origin == cur {
			if c.Exit != nil {
				ui.Column().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
					ui.Row().Style(card, line, s.Padding(8, 12), s.Wrap(true)).Children(func() {
						ui.Text("批量调整 · 当前仅剩 1 项停用").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.Grow(1))
						ui.Button("取消批选").Key("batch-cancel").Style(s.Radius(7)).Disabled(func() bool { return c.Saving }).OnClick(func() { b.close(a) })
					})
					renderExitPreview(a, edit, c)
				})
				return
			}
			renderBatchConfirm(a, b, edit, c)
			return
		}
		renderBatchSelector(a, state, b)
	})
}

var batchLevelOptions = []string{string(p.Indexed), string(p.Direct), string(p.ManualOnly), string(p.Disabled)}

func batchLevelLabel(v string) string {
	return levelNames[p.ExposureLevel(v)]
}

func renderBatchSelector(a *app.App, state *windowState, b *batchState) {
	m := a.Model()
	visible, hiddenCount := visibleManagedPersonal(m, state)
	sel := b.selected.Get()
	defaults := b.hosts.Get()
	overrides := b.overrides.Get()
	editing := b.editing.Get()

	selectedCount := 0
	for _, r := range visible {
		if sel[r.id] {
			selectedCount++
		}
	}
	var checkedHosts, uncheckedHosts []p.Host
	for _, h := range m.InstalledHosts {
		if _, on := defaults[h]; on {
			checkedHosts = append(checkedHosts, h)
		} else {
			uncheckedHosts = append(uncheckedHosts, h)
		}
	}
	canPreview := selectedCount > 0 && len(checkedHosts) > 0 && !m.Loading && m.Progress == nil && !m.Updates.Busy()

	amberFg := tone(s.Hex("#9a5b00"), s.Hex("#f5b851"))
	amberBg := tone(s.Hex("#fff8eb"), s.Hex("#2e2414"))
	amberBd := tone(s.Hex("#e8c07a"), s.Hex("#6b4f1d"))

	ui.Column().Style(s.Gap(8), s.NoShrink(true), s.BreakAll(true)).Children(func() {
		// 顶部批选栏（04）
		ui.Row().Style(card, line, s.Padding(8, 12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				ui.Text(fmt.Sprintf("批量调整 · 已选 %d 项（只改当前可见的已管理技能）", selectedCount)).Style(s.FontSize(14), s.FontWeight(s.Semibold))
				ui.Text("未显示技能与未选 AI 保持不变").Style(muted)
			})
			ui.Button("取消批选").Key("batch-cancel").Style(s.Radius(7)).OnClick(func() { b.close(a) })
			exitActionButton("预览本次批量调整", "batch-preview", false, func() bool { return !canPreview }, func() {
				items := b.buildSelections(visible, m.InstalledHosts)
				if len(items) == 0 {
					return
				}
				b.preview(a, items)
			})
		})

		if b.scopeInvalidated.Get() {
			exitCallout("可见范围已变化，上次预览已作废", "搜索、筛选、范围或列表已更新。请核对当前可见项后重新预览。", false)
		}

		// 各 AI 默认目标卡片
		ui.Column().Style(card, s.Padding(9, 12), s.Gap(6)).Children(func() {
			ui.Row().Style(line, s.Wrap(true)).Children(func() {
				ui.Text("各 AI 默认目标（套用到下面选中的技能，单项可单独覆盖）").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.Grow(1))
				ui.Text("未勾选的 AI 不会改动").Style(muted)
			})
			hairline()
			ui.Row().Style(line, s.Wrap(true), s.Gap(12)).Children(func() {
				for _, h := range m.InstalledHosts {
					host := h
					name := hostNames([]p.Host{host})
					lvl, on := defaults[host]
					ui.Row().Style(line, s.Gap(6)).Children(func() {
						checked := ui.NewSignal(on)
						ui.Checkbox(checked, name).Key("batch-host:" + string(host)).OnChange(func() {
							next := maps.Clone(b.hosts.Peek())
							if checked.Peek() {
								next[host] = p.Indexed
							} else {
								delete(next, host)
							}
							b.hosts.Set(next)
						})
						if on {
							choice := ui.NewSignal(string(lvl))
							ui.SelectNamed(choice, batchLevelOptions, batchLevelLabel).
								Label(name+" 默认目标").
								Key("batch-default:"+string(host)).
								Style(s.Width(104), s.Height(26), s.FontSize(12), s.Background(inset()), s.Radius(6), s.BorderWidth(0)).
								OnChange(func() {
									next := maps.Clone(b.hosts.Peek())
									next[host] = p.ExposureLevel(choice.Peek())
									b.hosts.Set(next)
								})
						} else {
							ui.Text("（未选 · 不动）").Style(muted)
						}
					})
				}
			})
		})

		// 可见技能计数与筛选外说明
		scopeLine := fmt.Sprintf("当前可见的已管理技能（已选 %d / %d", selectedCount, len(visible))
		if hiddenCount > 0 {
			scopeLine += fmt.Sprintf(" · 另有 %d 项在搜索筛选外，不参与", hiddenCount)
		} else {
			scopeLine += " · 筛选外 0 项"
		}
		scopeLine += "）"
		ui.Text(scopeLine).Style(muted)

		if len(visible) == 0 {
			ui.Column().Style(card, s.Padding(16)).Children(func() {
				ui.Text("当前筛选下没有可批选的已管理技能。").Style(muted)
			})
		}

		for _, r := range visible {
			row := r
			isSelected := sel[row.id]
			hasOv := b.hasOverride(row.id, defaults, overrides)
			isEditing := editing[row.id] || hasOv

			ui.Column().Style(card, s.Padding(9, 12), s.Gap(5)).Children(func() {
				ui.Row().Style(line, s.Wrap(true)).Children(func() {
					checked := ui.NewSignal(isSelected)
					ui.Checkbox(checked, row.Name).Key("batch-skill:" + string(row.RowID)).OnChange(func() {
						next := maps.Clone(b.selected.Peek())
						if checked.Peek() {
							next[row.id] = true
						} else {
							delete(next, row.id)
						}
						b.selected.Set(next)
					})
					if hasOv {
						exitBadge("单独覆盖", amberFg, amberBg, amberBd)
					}
					ui.Box().Style(s.Grow(1))
					if hasOv {
						ui.Button("恢复默认").Key("batch-reset:" + string(row.RowID)).Label("恢复默认 " + row.Name).Style(s.Radius(7)).OnClick(func() {
							nextOv := maps.Clone(b.overrides.Peek())
							delete(nextOv, row.id)
							b.overrides.Set(nextOv)
							nextEd := maps.Clone(b.editing.Peek())
							delete(nextEd, row.id)
							b.editing.Set(nextEd)
						})
					} else if len(checkedHosts) > 0 {
						btnText := "跟随默认"
						if isEditing {
							btnText = "收起覆盖"
						}
						ui.Button(btnText).Key("batch-override:" + string(row.RowID)).Label("单独覆盖 " + row.Name).Style(s.Radius(7)).OnClick(func() {
							nextEd := maps.Clone(b.editing.Peek())
							if nextEd[row.id] {
								delete(nextEd, row.id)
							} else {
								nextEd[row.id] = true
							}
							b.editing.Set(nextEd)
						})
					}
				})

				// 目标摘要与未选 AI 保留说明
				if len(checkedHosts) > 0 {
					var parts []string
					for _, h := range checkedHosts {
						lvl, overridden := b.effectiveLevel(row.id, h, defaults, overrides)
						label := hostNames([]p.Host{h}) + " " + levelNames[lvl]
						if overridden {
							label = hostNames([]p.Host{h}) + " 单独改为 " + levelNames[lvl]
						} else if hasOv {
							label += "（默认）"
						}
						parts = append(parts, label)
					}
					prefix := "按默认目标："
					if hasOv {
						prefix = ""
					}
					ui.Text(prefix + strings.Join(parts, " · ")).Style(s.FontSize(12))
				} else {
					ui.Text("请先在上方勾选至少一个 AI 及默认目标。").Style(muted)
				}
				if len(uncheckedHosts) > 0 {
					ui.Text("保留：" + hostNames(uncheckedHosts) + " 与其他索引条目不变").Style(muted)
				}

				// 展开单项覆盖控件
				if isEditing && len(checkedHosts) > 0 {
					ui.Row().Style(line, s.Wrap(true), s.Gap(12), s.Padding(4, 0, 0, 24)).Children(func() {
						for _, h := range checkedHosts {
							host := h
							lvl, _ := b.effectiveLevel(row.id, host, defaults, overrides)
							name := hostNames([]p.Host{host})
							ui.Row().Style(line, s.Gap(6)).Children(func() {
								ui.Text(name + " 用法：").Style(muted)
								choice := ui.NewSignal(string(lvl))
								ui.SelectNamed(choice, batchLevelOptions, batchLevelLabel).
									Label(row.Name+" · "+name+" 覆盖用法").
									Key("batch-override-level:"+string(row.RowID)+":"+string(host)).
									Style(s.Width(104), s.Height(26), s.FontSize(12), s.Background(inset()), s.Radius(6), s.BorderWidth(0)).
									OnChange(func() {
										picked := p.ExposureLevel(choice.Peek())
										nextOv := maps.Clone(b.overrides.Peek())
										perSkill := maps.Clone(nextOv[row.id])
										if perSkill == nil {
											perSkill = map[p.Host]p.ExposureLevel{}
										}
										if picked == b.hosts.Peek()[host] {
											delete(perSkill, host)
										} else {
											perSkill[host] = picked
										}
										if len(perSkill) == 0 {
											delete(nextOv, row.id)
										} else {
											nextOv[row.id] = perSkill
										}
										b.overrides.Set(nextOv)
									})
							})
						}
					})
				}
			})
		}

		// 底部范围说明
		ui.Column().Style(card, s.Padding(10, 14), s.Gap(2)).Children(func() {
			ui.Text("调整范围说明").Style(s.FontSize(12), s.FontWeight(s.Semibold))
			ui.Text("只调整上面勾选的可见技能；未显示的技能、未管理的技能、未选的 AI 以及索引中的其他条目均保持原样。").Style(muted)
		})
	})
}

type batchReasonGroup struct {
	hosts  []p.Host
	paths  []string
	reason string
}

type batchSkippedSkill struct {
	name     string
	dir      p.CanonicalPath
	hosts    []p.Host
	paths    []string
	reasons  []string
	byReason []batchReasonGroup
}

func (s *batchSkippedSkill) addReasonGroup(host p.Host, path, reason string) {
	idx := slices.IndexFunc(s.byReason, func(g batchReasonGroup) bool { return g.reason == reason })
	if idx < 0 {
		idx = len(s.byReason)
		s.byReason = append(s.byReason, batchReasonGroup{reason: reason})
	}
	g := &s.byReason[idx]
	if host != "" && !slices.Contains(g.hosts, host) {
		g.hosts = append(g.hosts, host)
	}
	if path != "" && !slices.Contains(g.paths, path) {
		g.paths = append(g.paths, path)
	}
}

type batchSummary struct {
	skillCount         int
	changeCount        int
	enableTargets      []p.InstallTarget
	disableTargets     []p.InstallTarget
	blockedTargets     []p.InstallTarget
	skipped            []batchSkippedSkill
	skippedWholeSkills int
	unchanged          []batchSkippedSkill
}

func summarizeBatchConfirm(m app.SkillReadModel, c *app.ExposureConfirm) batchSummary {
	var out batchSummary
	targetSkills := map[p.SkillID]bool{}
	targetHostBySkill := map[p.SkillID]map[p.Host]bool{}
	for _, t := range c.Impact.Targets {
		if classifyTargetConflict(t) == targetBlockedBeforeCommit {
			out.blockedTargets = append(out.blockedTargets, t)
			continue
		}
		out.changeCount++
		targetSkills[t.Claim.ID] = true
		if targetHostBySkill[t.Claim.ID] == nil {
			targetHostBySkill[t.Claim.ID] = map[p.Host]bool{}
		}
		targetHostBySkill[t.Claim.ID][t.Claim.Host] = true
		if t.Claim.Level == p.Disabled {
			out.disableTargets = append(out.disableTargets, t)
		} else {
			out.enableTargets = append(out.enableTargets, t)
		}
	}
	out.skillCount = len(targetSkills)

	// 按技能汇总本次选中的宿主，便于整技能跳过（未绑定单一宿主）时写全涉及的 AI。
	selectedHostsByDir := map[p.CanonicalPath][]p.Host{}
	selectedIDByDir := map[p.CanonicalPath]p.SkillID{}
	for _, item := range c.Items {
		dir := cmp.Or(item.Original.Path, item.Location.Dir)
		selectedIDByDir[dir] = item.ID
		if item.Host != "" && !slices.Contains(selectedHostsByDir[dir], item.Host) {
			selectedHostsByDir[dir] = append(selectedHostsByDir[dir], item.Host)
		}
	}

	skipIndex := map[p.CanonicalPath]int{}
	noopIndex := map[p.CanonicalPath]int{}
	unchangedHostsByDir := map[p.CanonicalPath]map[p.Host]bool{}
	for _, sk := range c.Impact.Skipped {
		if !sk.Unchanged {
			continue
		}
		dir := sk.Location.Dir
		if dir == "" {
			dir = p.CanonicalPath(sk.Path)
		}
		id := selectedIDByDir[dir]
		idx, ok := noopIndex[dir]
		if !ok {
			idx = len(out.unchanged)
			noopIndex[dir] = idx
			out.unchanged = append(out.unchanged, batchSkippedSkill{name: exitSkillName(m, id, dir, ""), dir: dir})
		}
		entry := &out.unchanged[idx]
		if sk.Host != "" {
			if unchangedHostsByDir[dir] == nil {
				unchangedHostsByDir[dir] = map[p.Host]bool{}
			}
			unchangedHostsByDir[dir][sk.Host] = true
			if !slices.Contains(entry.hosts, sk.Host) {
				entry.hosts = append(entry.hosts, sk.Host)
			}
		}
		detail := sk.Detail()
		if detail != "" && !slices.Contains(entry.reasons, detail) {
			entry.reasons = append(entry.reasons, detail)
		}
		entry.addReasonGroup(sk.Host, "", detail)
	}
	for _, sk := range c.Impact.Skipped {
		if sk.Unchanged {
			continue
		}
		dir := sk.Location.Dir
		if dir == "" {
			dir = p.CanonicalPath(sk.Path)
		}
		id := selectedIDByDir[dir]
		idx, ok := skipIndex[dir]
		if !ok {
			name := exitSkillName(m, id, dir, "")
			idx = len(out.skipped)
			skipIndex[dir] = idx
			out.skipped = append(out.skipped, batchSkippedSkill{name: name, dir: dir})
		}
		entry := &out.skipped[idx]
		if sk.Host != "" && !slices.Contains(entry.hosts, sk.Host) {
			entry.hosts = append(entry.hosts, sk.Host)
		}
		if !targetSkills[id] {
			for _, h := range selectedHostsByDir[dir] {
				if unchangedHostsByDir[dir][h] || targetHostBySkill[id][h] {
					continue
				}
				if !slices.Contains(entry.hosts, h) {
					entry.hosts = append(entry.hosts, h)
				}
			}
		}
		if sk.Path != "" && !slices.Contains(entry.paths, sk.Path) {
			entry.paths = append(entry.paths, sk.Path)
		}
		detail := sk.Detail()
		if detail != "" && !slices.Contains(entry.reasons, detail) {
			entry.reasons = append(entry.reasons, detail)
		}
		entry.addReasonGroup(sk.Host, sk.Path, detail)
	}
	for _, sk := range out.skipped {
		if !targetSkills[selectedIDByDir[sk.dir]] {
			out.skippedWholeSkills++
		}
	}
	return out
}

func formatHostsAnd(hosts []p.Host) string {
	if len(hosts) == 0 {
		return "所选 AI"
	}
	names := make([]string, 0, len(hosts))
	for _, h := range hosts {
		names = append(names, hostNames([]p.Host{h}))
	}
	if len(names) == 1 {
		return names[0]
	}
	if len(names) == 2 {
		return names[0] + " 和 " + names[1]
	}
	return strings.Join(names[:len(names)-1], "、") + " 和 " + names[len(names)-1]
}

// joinSentences 拼接语句时保留各段原文不裁剪，只在非中文句号结尾处补「。」。
func joinSentences(parts ...string) string {
	var out []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return ""
	}
	var b strings.Builder
	for i, part := range out {
		if i > 0 {
			if !strings.HasSuffix(out[i-1], "。") {
				b.WriteString("。")
			}
		}
		b.WriteString(part)
	}
	return b.String()
}

func batchCountText(skills, changes int) string {
	return fmt.Sprintf("%d 个技能，%d 处改动", skills, changes)
}

func batchTargetLine(m app.SkillReadModel, t p.InstallTarget) (title, detail string) {
	name := exitSkillName(m, t.Claim.ID, t.Original.Path, "")
	host := hostNames([]p.Host{t.Claim.Host})
	oldLevel := p.Disabled
	for _, cl := range m.Records.Claims {
		if cl.ID == t.Claim.ID && cl.Host == t.Claim.Host {
			oldLevel = cl.Level
			break
		}
	}
	title = name + " · " + host
	if oldLevel == t.Claim.Level {
		work := "补齐入口"
		switch oldLevel {
		case p.Indexed:
			work += "和索引"
		case p.Disabled:
			work = "撤回残留入口"
		}
		return title, fmt.Sprintf("档位不变（%s），%s　%s", levelNames[oldLevel], work, t.Path)
	}
	if t.Claim.Level == p.Disabled {
		detail = fmt.Sprintf("%s → 停用 · 撤回 %s，仍保留在 KitMesh 中管理", levelNames[oldLevel], t.Path)
		return title, detail
	}
	detail = fmt.Sprintf("%s → %s · 更新 %s", levelNames[oldLevel], levelNames[t.Claim.Level], t.Path)
	if t.Claim.Level == p.Indexed {
		detail += " 并写入 " + host + " 索引"
	}
	return title, detail
}

func renderBatchTargetRow(m app.SkillReadModel, t p.InstallTarget) {
	title, detail := batchTargetLine(m, t)
	ui.Column().Style(s.Gap(3)).Children(func() {
		ui.Row().Style(s.Align(s.Start), s.Gap(10), s.Wrap(true)).Children(func() {
			ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.MinWidth(120))
			ui.Text(detail).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
		})
		renderTargetIssues(t)
	})
}

// renderBatchConflictCount 在首屏写明冲突数和涉及的 AI。行数多时，行内明细会落在首屏外。
func renderBatchConflictCount(targets []p.InstallTarget) {
	var hosts []p.Host
	count := 0
	for _, t := range targets {
		if len(targetIssueLines(t)) == 0 {
			continue
		}
		count++
		if !slices.Contains(hosts, t.Claim.Host) {
			hosts = append(hosts, t.Claim.Host)
		}
	}
	if count > 0 {
		ui.Text(fmt.Sprintf("%d 处改动有冲突 · 涉及 %s。原因和后果见下方对应条目。", count, hostNames(hosts))).Style(s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
	}
}

func renderBatchConfirm(a *app.App, b *batchState, edit editExposure, c *app.ExposureConfirm) {
	if c == nil {
		return
	}
	m := a.Model()
	summary := summarizeBatchConfirm(m, c)
	showPaths := ui.NewSignal(false)
	origin := c.Origin
	rechecking := waiting(func() bool { return a.Model().ExposureRechecking })
	saving := waiting(func() bool {
		m := a.Model()
		return c.Saving || len(m.PendingExposure) > 0 || (edit != nil && edit.indicator(origin).Get())
	})
	confirmDisabled := func() bool {
		m := a.Model()
		return m.Loading || m.Progress != nil || c.Saving || len(m.PendingExposure) > 0 || (edit != nil && edit.indicator(origin).Get())
	}

	countLabel := batchCountText(summary.skillCount, summary.changeCount)
	heading := "核对本次批量调整 · 将执行 " + countLabel
	if summary.skippedWholeSkills > 0 {
		heading += fmt.Sprintf("，跳过 %d 个技能", summary.skippedWholeSkills)
	}

	ui.Column().Style(card, s.Padding(14), s.Gap(8), s.BreakAll(true)).Children(func() {
		// 顶部标题（按 05 改动：去掉右上角「确认一次即生效」徽标）
		ui.Row().Style(line, s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				ui.Text(heading).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				subtitle := "核对无误后确认执行；取消或重复点击不会产生多余改动，完成后可逐项查看「使用位置」。"
				if c.Stale {
					subtitle = "上次确认已失效，执行前请先重新检查并核对最新结果。"
				}
				ui.Text(subtitle).Style(muted)
			})
			ui.Show(func() bool { return rechecking.Get() || saving.Get() }, func() {
				ui.Row().Style(line, s.Gap(6)).Children(func() {
					uimotion.SpinnerIcon(15, "正在处理批量调整")
					ui.Text("正在处理批量调整…").Style(muted)
				})
			})
		})
		hairline()

		// 中间滚动区：860×640 及窄窗均保证头尾始终可见
		ui.ScrollView().Style(s.MaxHeight(340), s.Gap(8), s.Padding(0, scrollbarGutter, 0, 0)).Children(func() {
			for _, line := range confirmErrLines(c) {
				readable(line)
			}
			// 仅在确有旧确认作废时显示「上次确认已失效」，首次预览不显示。
			if c.Stale {
				staleBanner(c)
			}
			renderBatchConflictCount(c.Impact.Targets)
			if c.HasSharedReadable {
				ui.Text(sharedExposureNote(c)).Style(s.FontWeight(s.Semibold))
			}

			// 跳过项高亮块（仅因手改、冲突等真实原因跳过才显示原因与处理提示；不同原因按 AI 分组）
			for _, sk := range summary.skipped {
				hostScope := formatHostsAnd(sk.hosts)
				title := fmt.Sprintf("已跳过 %s · 本次选中的 %s 均不改动", sk.name, hostScope)
				var segments []string
				if len(sk.byReason) > 1 {
					for _, g := range sk.byReason {
						prefix := hostNames(g.hosts)
						if prefix == "" {
							prefix = hostScope
						}
						var detail []string
						if len(g.paths) > 0 {
							detail = append(detail, "位置："+strings.Join(g.paths, "、"))
						}
						if g.reason != "" {
							detail = append(detail, g.reason)
						}
						segments = append(segments, prefix+"："+strings.Join(detail, "　"))
					}
					segments = append(segments, fmt.Sprintf("%s 在 %s 上保持原样不覆盖，请先检查改动再单独处理。", sk.name, hostScope))
					exitCallout(title, strings.Join(segments, "\n"), false)
				} else {
					var bodyParts []string
					if len(sk.paths) > 0 {
						bodyParts = append(bodyParts, "位置："+strings.Join(sk.paths, "、"))
					}
					var reasonParts []string
					if len(sk.reasons) > 0 {
						reasonParts = append(reasonParts, sk.reasons...)
					}
					reasonParts = append(reasonParts, fmt.Sprintf("%s 在 %s 上保持原样不覆盖，请先检查改动再单独处理。", sk.name, hostScope))
					bodyParts = append(bodyParts, joinSentences(reasonParts...))
					exitCallout(title, strings.Join(bodyParts, "　"), false)
				}
			}

			// 无需变化的项按原因归属宿主并直接显示后端原因，不套用「已符合所选档位」，也不计入跳过数。
			if len(summary.unchanged) > 0 {
				var parts []string
				for _, u := range summary.unchanged {
					for _, g := range u.byReason {
						hosts := g.hosts
						if len(hosts) == 0 {
							hosts = u.hosts
						}
						reason := g.reason
						if reason == "" {
							reason = "无需变化。"
						}
						parts = append(parts, fmt.Sprintf("%s（%s）：%s", u.name, hostNames(hosts), reason))
					}
				}
				exitFactRow("无需变化", strings.Join(parts, " "), false, false)
			}

			// 确认前已知会被整项拒绝的目标移入「需先处理」，不计入「将执行」。
			if len(summary.blockedTargets) > 0 {
				ui.Column().Style(s.Gap(4)).Children(func() {
					ui.Text(fmt.Sprintf("需先处理 · %d 处冲突（不会保存登记，处理前不执行）", len(summary.blockedTargets))).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
					ui.Column().Style(s.Padding(8, 10), s.Gap(6), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
						for _, t := range summary.blockedTargets {
							renderBatchTargetRow(m, t)
						}
					})
				})
			}

			// 启停分列
			if len(summary.enableTargets) > 0 {
				ui.Column().Style(s.Gap(4)).Children(func() {
					ui.Text(fmt.Sprintf("启用与改档 · %d 处改动（先保存启用设置，再更新入口与索引）", len(summary.enableTargets))).Style(s.FontSize(12), s.FontWeight(s.Semibold))
					ui.Column().Style(s.Padding(8, 10), s.Gap(6), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
						for _, t := range summary.enableTargets {
							renderBatchTargetRow(m, t)
						}
					})
				})
			}

			if len(summary.disableTargets) > 0 {
				ui.Column().Style(s.Gap(4)).Children(func() {
					ui.Text(fmt.Sprintf("停用撤回 · %d 处改动（先撤回入口与索引条目，再保存停用状态）", len(summary.disableTargets))).Style(s.FontSize(12), s.FontWeight(s.Semibold))
					ui.Column().Style(s.Padding(8, 10), s.Gap(6), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
						for _, t := range summary.disableTargets {
							renderBatchTargetRow(m, t)
						}
					})
				})
			}

			// 首次指引与移除指引披露（复用同一组件，无重复文案）
			if len(c.FirstGuidance) > 0 {
				for _, t := range c.FirstGuidance {
					ui.Text("首次为 " + hostNames([]p.Host{t.Claim.Host}) + " 启用按需搜索 · 个人指引").Style(s.FontWeight(s.Semibold))
					readable("写入文件　" + t.RulePath)
					readable(t.Guidance)
					readable(t.Undo)
				}
			}
			renderExitGuidance(c.ExitGuidance)
			if c.MigrationPath != "" {
				ui.Text("需要同步升级本机记录格式（只提交一次）").Style(s.FontWeight(s.Semibold))
				readable(fmt.Sprintf("登记将从 v%d 升级到 v3。旧版记录文件只保留一份原备份，不会重复升级。", c.Version))
				readable(c.MigrationPath)
			}

			// 按 05 改动：保留「索引与范围」「遇到新冲突」，去掉「保留内容」「下一步」
			exitFactRow("索引与范围", "受影响索引中的其他有效条目保持不变；隐藏技能、未选 AI 与跳过项均保持原样。", false, false)
			renderPreservedIndexRows(c.Impact.PreservedIndexRows)
			exitFactRow("遇到新冲突", "若写入时发现新的外部文件占用，只标出冲突位置并保留已完成项，后续只补缺项。", false, false)

			// 展开全部路径详情
			ui.Show(showPaths, func() {
				targetPaths := map[string]bool{}
				for _, t := range c.Impact.Targets {
					if t.Path != "" {
						targetPaths[t.Path] = true
					}
				}
				seenPreserved := map[string]bool{}
				ui.Column().Style(s.Gap(4), s.Padding(4, 0, 0)).Children(func() {
					ui.Text("全部路径详情").Style(s.FontSize(12), s.FontWeight(s.Semibold))
					for _, t := range c.Impact.Targets {
						readable(hostNames([]p.Host{t.Claim.Host}) + "　" + t.Path)
						renderEntryFiles(t)
						if t.Claim.Level == p.Indexed {
							readable("按需索引　" + indexFile(t))
						}
					}
					renderIndexCuts(c.Impact.Targets)
					for _, t := range c.Impact.Targets {
						for _, kept := range t.Preserved {
							if kept.AsFound == "" || targetPaths[kept.AsFound] || seenPreserved[kept.AsFound] {
								continue
							}
							seenPreserved[kept.AsFound] = true
							readable("保留入口　" + hostNames(kept.Hosts) + "　" + kept.AsFound)
						}
					}
					for _, row := range c.Impact.PreservedIndexRows {
						readable("保留索引行　" + hostNames([]p.Host{row.Host}) + "　" + row.TablePath + "　" + row.Name + "　" + row.SkillPath)
					}
				})
			})
		})

		hairline()
		// 底部栏（按 05 改动：去掉「每次确认只执行一次」页脚文案）
		ui.Row().Style(line, s.Wrap(true)).Children(func() {
			ui.ButtonBase().Key("batch-toggle-paths").Label(func() string {
				if showPaths.Get() {
					return "收起全部路径详情"
				}
				return "展开全部路径详情"
			}).Expanded(showPaths).OnClick(func() { showPaths.Set(!showPaths.Peek()) }).Style(s.Gap(4), s.Padding(4, 6), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover))).Children(func() {
				ui.Text(func() string { return arrow(showPaths.Get()) }).Style(muted)
				ui.Text(func() string {
					if showPaths.Get() {
						return "收起全部路径详情"
					}
					return "展开全部路径详情"
				}).Style(muted)
			})
			ui.Box().Style(s.Grow(1))
			ui.Button("取消").AutoFocus().Key("cancel-batch").Style(s.Radius(7)).Disabled(func() bool { return c.Saving }).OnClick(func() {
				b.currentOrigin.Set("")
				b.previewItems.Set(nil)
				a.CancelPreview()
			})
			if (c.Stale || c.ID == 0) && !c.Saving {
				exitActionButton("重新检查", "recheck-batch", false, func() bool {
					return a.Model().ExposureRechecking
				}, a.RecheckExposure)
			}
			if c.Err == nil && !c.Stale && (c.ID != 0 || c.Saving) && summary.changeCount > 0 {
				confirmLabel := fmt.Sprintf("确认批量调整（%s）", countLabel)
				if len(summary.disableTargets) > 0 && len(summary.enableTargets) == 0 {
					confirmLabel = fmt.Sprintf("确认停用（%s）", countLabel)
				}
				exitActionButton(confirmLabel, "confirm-batch", false, confirmDisabled, func() {
					if confirmDisabled() {
						return
					}
					b.recordConfirmedBlocked(c.Origin, summary.blockedTargets)
					if edit != nil {
						_ = edit.confirm(c)
					} else {
						_ = a.ConfirmExposurePlan(c.ID)
					}
				})
			}
		})
	})
}
