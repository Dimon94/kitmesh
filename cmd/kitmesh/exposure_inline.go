package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (v *listRow) unmanagedAction(a *app.App, r member, local bool) {
	if r.Workspace != "" || r.original != nil {
		return
	}
	m := ui.Untrack(a.Model)
	switch {
	case m.MagpieManaged(r.Dir):
		v.statusBadge = "由 Magpie 管理"
		v.actionLabel = "前往一键接管"
		v.actionRun = func() {
			if canEnterMagpie(a, v.window) {
				a.PreviewMagpie(p.MagpieSelection{})
			}
		}
	case local && r.id.Source == "":
		v.statusBadge = "来源不明"
		v.actionLabel = "绑定来源…"
		if len(r.BindableCopies) > 0 {
			open := ui.NewSignal(false)
			v.window.trackModal(open)
			copy := r.BindableCopies[0]
			v.actionRun = func() { open.Set(true) }
			mappingPanel(a, open, "设置来源绑定", 520, func(finish func(error)) { mappingChooser(a, copy, finish) })
		} else {
			v.actionRun = func() { a.PreviewTakeover(v.key, r.RowID) }
		}
	case r.id.Source != "" && (len(readmodel.Retained(m.Catalog, m.Records.Originals, r.RowID)) == 0 || len(r.Hosts) > 0):
		if unmanagedCandidateCount(m, r) > 1 {
			v.actionLabel = "选择原件接管"
		} else {
			v.actionLabel = "交给 KitMesh 接管"
		}
		v.actionRun = func() { a.PreviewTakeover(v.key, r.RowID) }
	}
}

func isInlineSharedPreview(c *app.ExposureConfirm) bool {
	return c != nil && c.Kind == app.ExposureChangeConfirm && c.Exit == nil && !isBatchPreview(c) && c.HasSharedReadable
}

func inlineSharedExposureCard(a *app.App, edit editExposure, r member) {
	matches := func(c *app.ExposureConfirm) bool {
		if !isInlineSharedPreview(c) {
			return false
		}
		if c.RowID != "" && c.RowID == r.RowID {
			return true
		}
		return len(c.Items) > 0 && c.Items[0].Location.Dir == r.Dir && c.Items[0].Location.Workspace == r.Workspace
	}
	ui.Show(func() bool { return matches(a.Model().ExposurePreview) }, func() {
		ui.DynamicOn(func() *app.ExposureConfirm { return a.Model().ExposurePreview }, func(c *app.ExposureConfirm) {
			if !matches(c) {
				return
			}
			hairline()
			ui.Column().Style(s.Padding(12, 16), s.Gap(10), s.BreakAll(true)).Children(func() {
				var hosts []p.Host
				for _, t := range c.Impact.Targets {
					if !slices.Contains(hosts, t.Claim.Host) {
						hosts = append(hosts, t.Claim.Host)
					}
				}
				title := "确认调整 " + c.SkillName + " 的入口"
				if len(hosts) > 0 {
					title = "确认调整 " + c.SkillName + " 在 " + hostNames(hosts) + " 的入口"
				}
				ui.Row().Style(line, s.Wrap(true)).Children(func() {
					ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1))
				})
				for _, line := range confirmErrLines(c) {
					readable(line)
				}
				if c.Stale {
					staleBanner(c)
				}
				ui.ScrollView().Style(s.MaxHeight(300), s.Gap(6), s.Padding(0, scrollbarGutter, 0, 0)).Children(func() {
					renderConflicts(c.Impact.Targets)
					renderExposureDetails(c)
					for _, skip := range c.Impact.Skipped {
						readable(skipSummaryLine(skip))
					}
				})
				ui.Row().Style(line, s.Justify(s.End)).Children(func() {
					savingStatus(c)
					ui.Button("取消").AutoFocus().Key("cancel-shared-exposure").Disabled(c.Saving).Style(s.Radius(7)).OnClick(a.CancelPreview)
					if c.Stale {
						ui.Button("重新检查").Key("recheck-shared-exposure").Style(s.Radius(7)).Disabled(func() bool { return a.Model().ExposureRechecking }).OnClick(a.RecheckExposure)
					}
					if c.Err == nil && !c.Stale && (c.ID != 0 || c.Saving) && hasExecutableTargets(c) {
						ui.PrimaryButton("确认（仅改专属）").Key("confirm-shared-exposure").Style(disabledButton()).Disabled(func() bool {
							return a.Model().Loading || a.Model().Progress != nil || c.Saving
						}).OnClick(func() {
							_ = edit.confirm(c)
						})
					}
				})
			})
		})
	})
}

type targetConflictKind int

const (
	targetExecutable targetConflictKind = iota
	targetBlockedBeforeCommit
	targetSavesClaimUnverified
)

func isPreservedRuleNotice(t p.InstallTarget) bool {
	return t.Claim.Level == p.Disabled &&
		t.Work.RuleIssue != nil &&
		!t.Work.AppendRule &&
		t.Work.RemoveRulePath == "" &&
		t.Work.ExitIssue == nil
}

func classifyTargetConflict(t p.InstallTarget) targetConflictKind {
	if t.Work.IndexExit != nil {
		if t.Work.IndexIssue != nil || (t.Work.IndexExit.Retire && t.Work.RuleIssue != nil) {
			return targetBlockedBeforeCommit
		}
	}
	if t.Claim.Level == p.Disabled {
		if t.Work.ExitIssue != nil || t.Work.IndexIssue != nil || (t.Work.RuleIssue != nil && !isPreservedRuleNotice(t)) {
			return targetBlockedBeforeCommit
		}
		return targetExecutable
	}
	if t.Work.IndexIssue != nil || t.Work.RuleIssue != nil {
		return targetSavesClaimUnverified
	}
	return targetExecutable
}

func hasExecutableTargets(c *app.ExposureConfirm) bool {
	if c == nil {
		return false
	}
	for _, t := range c.Impact.Targets {
		if classifyTargetConflict(t) != targetBlockedBeforeCommit {
			return true
		}
	}
	return false
}

// targetIssueLines 返回目标的冲突说明。「保留共用指引」不影响生效，不算冲突。
func targetIssueLines(t p.InstallTarget) []string {
	issues := []*p.Issue{t.Work.ExitIssue, t.Work.IndexIssue}
	if !isPreservedRuleNotice(t) {
		issues = append(issues, t.Work.RuleIssue)
	}
	var lines []string
	for _, iss := range issues {
		if iss == nil {
			continue
		}
		if text := strings.Join(nonEmpty(iss.Path, iss.Detail()), "："); text != "" && !slices.Contains(lines, text) {
			lines = append(lines, text)
		}
	}
	return lines
}

func renderIssueLine(text string) {
	ui.Text(text).Role(ui.RoleAlert).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.BreakAll(true)).Selectable()
}

func renderUnverifiedNote() {
	ui.Text("确认后会保存登记，但处理冲突前不会生效。").Style(muted, s.BreakAll(true)).Selectable()
}

func renderPreservedRuleNotice(t p.InstallTarget) {
	if iss := t.Work.RuleIssue; isPreservedRuleNotice(t) {
		ui.Text("保留共用指引　"+strings.Join(nonEmpty(iss.Path, iss.Detail()), "：")).Style(muted, s.BreakAll(true)).Selectable()
	}
}

func renderTargetIssues(t p.InstallTarget) {
	for _, text := range targetIssueLines(t) {
		renderIssueLine(text)
	}
	renderPreservedRuleNotice(t)
	if classifyTargetConflict(t) == targetSavesClaimUnverified {
		renderUnverifiedNote()
	}
}

// renderConflicts 在影响清单之前按 AI 写明冲突和后果，同一 AI 的相同冲突只写一次。
func renderConflicts(targets []p.InstallTarget) {
	type conflict struct {
		host  p.Host
		kind  targetConflictKind
		lines []string
	}
	var found []conflict
	for _, t := range targets {
		lines := targetIssueLines(t)
		if len(lines) == 0 {
			continue
		}
		kind := classifyTargetConflict(t)
		i := slices.IndexFunc(found, func(c conflict) bool { return c.host == t.Claim.Host && c.kind == kind })
		if i < 0 {
			i = len(found)
			found = append(found, conflict{host: t.Claim.Host, kind: kind})
		}
		for _, text := range lines {
			if !slices.Contains(found[i].lines, text) {
				found[i].lines = append(found[i].lines, text)
			}
		}
	}
	for _, c := range found {
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Text(hostNames([]p.Host{c.host})+" 有冲突").Style(s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
			if c.kind == targetBlockedBeforeCommit {
				ui.Text("需先处理以下冲突（不会保存登记，处理前不执行）：").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
			}
			for _, text := range c.lines {
				renderIssueLine(text)
			}
			if c.kind == targetSavesClaimUnverified {
				renderUnverifiedNote()
			}
		})
	}
}

func confirmErrLines(c *app.ExposureConfirm) []string {
	if c == nil || c.Err == nil {
		return nil
	}
	covered := map[string]bool{}
	for _, sk := range c.Impact.Skipped {
		addStructuredIssueCovered(covered, sk.Path, sk.Reason)
		addStructuredIssueCovered(covered, sk.Path, sk.Detail())
	}
	return appendUniqueErrorEntries(nil, c.Err, covered)
}

func skipSummaryLine(skip p.Skip) string {
	reason := skip.Detail()
	if reason == "" && skip.Unchanged {
		reason = "无需变化"
	}
	parts := make([]string, 0, 3)
	if skip.Host != "" {
		parts = append(parts, hostNames([]p.Host{skip.Host}))
	}
	if skip.Path != "" {
		parts = append(parts, skip.Path)
	}
	if reason != "" {
		parts = append(parts, reason)
	}
	return strings.Join(parts, "　")
}

func inlineTakeoverCard(a *app.App, r member) {
	ui.Show(func() bool {
		c := a.Model().ExposurePreview
		return c != nil && c.Kind == app.ExposureTakeoverConfirm && c.RowID == r.RowID
	}, func() {
		ui.DynamicOn(func() *app.ExposureConfirm { return a.Model().ExposurePreview }, func(c *app.ExposureConfirm) {
			if c == nil || c.Kind != app.ExposureTakeoverConfirm || c.RowID != r.RowID {
				return
			}
			hairline()
			ui.Column().Style(s.Padding(12, 16), s.Gap(10), s.BreakAll(true)).Children(func() {
				if c.MagpieHandoff {
					ui.Row().Style(line).Children(func() {
						ui.Text(c.SkillName+" · 由 Magpie 管理").Style(s.FontWeight(s.Semibold), s.Grow(1))
						ui.Button("关闭").Key("close-magpie-handoff").OnClick(a.CancelPreview)
					})
					ui.Text("当前由 Magpie 分发，请通过一键接管统一清理旧分发并留备份，不走单项改档。").Style(muted)
					return
				}
				if c.Unattributed {
					ui.Row().Style(line).Children(func() {
						ui.Text(c.SkillName+" · 来源不明").Style(s.FontWeight(s.Semibold), s.Grow(1))
						ui.Button("关闭").Key("close-unattributed").OnClick(a.CancelPreview)
					})
					ui.Text("缺少来源归属，调整用法前请先绑定来源或标记自建。").Style(muted)
					return
				}

				multi := len(c.Candidates) > 1
				heading := "确认接管并启用 " + c.SkillName
				if multi {
					heading = "选定要接管的原件目录与目标 AI"
				}
				ui.Row().Style(line, s.Wrap(true)).Children(func() {
					ui.Text(heading).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1))
					if len(c.FirstGuidance) > 0 && c.MigrationPath != "" {
						ui.Text("首次指引与记录升级合并确认一次").Style(muted)
					} else if c.MigrationPath != "" {
						ui.Text("同步升级本机记录格式（只提交一次）").Style(muted)
					}
				})
				ui.ScrollView().Style(s.MaxHeight(320), s.Gap(8), s.Padding(0, scrollbarGutter, 0, 0)).Children(func() {
					renderConflicts(c.Impact.Targets)
					if multi {
						ui.Text("系统不会替你二选一。请选定一份原件，再选择目标 AI 与档位。").Style(muted)
						selectedIdx := slices.IndexFunc(c.Candidates, func(cand app.TakeoverCandidate) bool {
							return cand.Original.Path == c.SelectedOriginal
						})
						chosen := ui.NewSignal(selectedIdx)
						ui.RadioGroup(func() {
							for i, cand := range c.Candidates {
								label := string(cand.Original.Path)
								if cand.SourceLabel != "" {
									label += "　·　" + cand.SourceLabel
								}
								if cand.Branch != "" {
									label += " · " + cand.Branch
								}
								idx := i
								dir := cand.Original.Path
								ui.Radio(chosen, idx, label).Key("takeover-original:" + string(dir)).Disabled(c.Saving).OnChange(func() {
									if chosen.Peek() == idx {
										a.SelectTakeover(dir, c.SelectedTargets)
									}
								})
							}
						}).Label("选择原件目录")
					} else if c.SelectedOriginal != "" {
						readable("原件　" + string(c.SelectedOriginal))
					}

					// 明确选择目标宿主与档位，多宿主不代猜。
					for _, blocked := range c.BlockedHosts {
						readable(hostNames([]p.Host{blocked.Host}) + " 当前不可写入　" + blocked.Path + "　" + blocked.Reason)
					}
					if len(c.Profiles) > 0 {
						ui.Column().Style(s.Gap(6)).Children(func() {
							for _, profile := range c.Profiles {
								host := profile.Host
								label := hostNames([]p.Host{host})
								level, on := c.SelectedTargets[host]
								ui.Row().Style(line, s.Wrap(true)).Children(func() {
									checked := ui.NewSignal(on)
									ui.Checkbox(checked, label).Key("takeover-host:" + string(host)).Disabled(c.Saving).OnChange(func() {
										targets := maps.Clone(c.SelectedTargets)
										if checked.Peek() {
											if targets == nil {
												targets = map[p.Host]p.ExposureLevel{}
											}
											targets[host] = profile.Levels[0]
										} else {
											delete(targets, host)
										}
										a.SelectTakeover(c.SelectedOriginal, targets)
									})
									if on {
										var labels []string
										for _, l := range profile.Levels {
											labels = append(labels, levelNames[l])
										}
										chosen := ui.NewSignal(slices.Index(profile.Levels, level))
										seg := ui.Segmented(chosen, labels...)
										seg.Label(label + " 接管档位").OnChange(func() {
											targets := maps.Clone(c.SelectedTargets)
											targets[host] = profile.Levels[chosen.Peek()]
											a.SelectTakeover(c.SelectedOriginal, targets)
										})
										for i, l := range profile.Levels {
											seg.Choice(i).Key("takeover-level:" + string(host) + ":" + string(l)).Disabled(c.Saving)
										}
									}
								})
							}
						})
					}

					if c.Stale {
						staleBanner(c)
					}
					if c.ExternalConflict != nil {
						ui.Column().Style(s.Gap(6)).Children(func() {
							ui.Text("已有外部目录 · 保留原目录不覆盖，请先处理冲突。").Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger))
							readable(c.ExternalConflict.Detail())
							ui.Row().Style(line).Children(func() {
								ui.Button("查看冲突处理").Key("inspect-conflict:" + string(r.RowID)).OnClick(func() {
									a.InspectSkill(r.Row, p.SurfaceScope{Host: c.ConflictHost})
								})
							})
						})
					} else if c.Err != nil {
						readable(c.Err.Error())
					}

					if len(c.Impact.Targets) > 0 {
						renderExposureDetails(c)
					}
				})

				ui.Row().Style(line, s.Justify(s.End)).Children(func() {
					savingStatus(c)
					ui.Button("取消").Key("cancel-takeover").Disabled(c.Saving).Style(s.Radius(7)).OnClick(a.CancelPreview)
					if c.Stale {
						ui.Button("重新检查").Key("recheck-takeover").Style(s.Radius(7)).Disabled(func() bool { return a.Model().ExposureRechecking }).OnClick(a.RecheckExposure)
					}
					if (c.ID != 0 || c.Saving) && !c.Stale && c.ExternalConflict == nil && len(c.Impact.Targets) > 0 {
						btnLabel := "确认接管并启用"
						if multi {
							btnLabel = "确认接管所选"
						}
						id := c.ID
						ui.PrimaryButton(btnLabel).Key("confirm-takeover").Style(disabledButton()).Disabled(func() bool {
							return c.Saving || a.Model().Loading || a.Model().Progress != nil
						}).OnClick(func() {
							_ = a.ConfirmExposurePlan(id)
						})
					}
				})
			})
		})
	})
}

func staleBanner(c *app.ExposureConfirm) {
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(c.StaleReason).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger))
		for _, r := range c.StaleReaders {
			if len(r.Added) > 0 {
				readable("新增读取方　" + r.AsFound + "　" + hostNames(r.Added))
			}
			if len(r.Removed) > 0 {
				readable("已移除读取方　" + r.AsFound + "　" + hostNames(r.Removed))
			}
		}
		ui.Text("上次确认已作废 · 不自动重跑，请重新检查并核对后确认。").Style(muted)
	})
}

func sharedExposureNote(c *app.ExposureConfirm) string {
	if slices.ContainsFunc(c.Impact.Targets, func(t p.InstallTarget) bool { return t.Claim.Level == p.Disabled }) {
		return "只改专属入口，共享入口仍可读，不会彻底停用。"
	}
	return "只改专属入口，共享入口仍可读。"
}

func renderExposureDetails(c *app.ExposureConfirm) {
	if c.HasSharedReadable {
		ui.Text(sharedExposureNote(c)).Style(s.FontWeight(s.Semibold))
	}
	if len(c.Impact.Targets) > 0 {
		ui.Text("本次改动的位置").Style(s.FontWeight(s.Semibold))
	}
	for _, t := range c.Impact.Targets {
		if c.Impact.Operation == p.ProjectLevel {
			readable("项目技能　" + t.Path)
			continue
		}
		readable("安装位置　" + t.Path)
		renderEntryFiles(t)
		if t.Claim.Level == p.Indexed {
			readable("按需索引　" + indexFile(t))
		}
		renderPreservedRuleNotice(t)
	}
	renderIndexCuts(c.Impact.Targets)
	for _, t := range c.FirstGuidance {
		ui.Text("首次为 " + hostNames([]p.Host{t.Claim.Host}) + " 启用按需搜索 · 个人指引").Style(s.FontWeight(s.Semibold))
		readable("写入文件　" + t.RulePath)
		readable(t.Guidance)
		readable(t.Undo)
	}
	renderExitGuidance(c.ExitGuidance)
	if c.MigrationPath != "" {
		ui.Text("需要同步升级本机记录格式（只提交一次）").Style(s.FontWeight(s.Semibold))
		readable(fmt.Sprintf("登记将从 v%d 升级到 v3。旧版记录文件只保留一份原备份，不会重复升级。", c.Version))
		readable(c.MigrationPath)
	}
	renderPreservedIndexRows(c.Impact.PreservedIndexRows)
	if len(c.SharedReaders) > 0 {
		ui.Text("关联入口（本次均不改动）").Style(s.FontWeight(s.Semibold))
		for _, r := range c.SharedReaders {
			kind := "个人目录"
			switch {
			case r.Workspace != "":
				kind = "项目 " + filepath.Base(string(r.Workspace))
			case len(r.Hosts) > 1:
				kind = "个人共享目录"
			case len(r.Hosts) == 1:
				kind = hostNames(r.Hosts) + " 个人目录"
			}
			readable(kind + "　" + r.AsFound + "　读取方：" + hostNames(r.Hosts))
		}
	}
}

func renderExitGuidance(targets []p.InstallTarget) {
	for _, t := range targets {
		ui.Text("将移除 " + hostNames([]p.Host{t.Claim.Host}) + " 的按需搜索 · 个人指引").Style(s.FontWeight(s.Semibold))
		readable("文件路径　" + t.RulePath)
		ui.Text("只移除 KitMesh 写入的那一段，文件其他内容保留。").Style(muted)
	}
}

func renderPreservedIndexRows(rows []p.PreservedIndexRow) {
	if len(rows) == 0 {
		return
	}
	type tableKey struct {
		host  p.Host
		table string
	}
	var order []tableKey
	namesByTable := map[tableKey][]string{}
	for _, row := range rows {
		k := tableKey{row.Host, row.TablePath}
		if _, exists := namesByTable[k]; !exists {
			order = append(order, k)
		}
		if row.Name != "" && !slices.Contains(namesByTable[k], row.Name) {
			namesByTable[k] = append(namesByTable[k], row.Name)
		}
	}
	for _, k := range order {
		readable(hostNames([]p.Host{k.host}) + " · " + k.table + "：保留 " + strings.Join(namesByTable[k], "、"))
	}
}

func renderUnverifiedReportBanner(a *app.App, window *windowState) {
	ui.Show(func() bool {
		rep := a.Model().ExposureReport
		if rep == nil || rep.Exit != nil {
			return false
		}
		if rep.Rechecked || showUnlistedInReportBanner(rep, window) {
			return true
		}
		return slices.ContainsFunc(rep.Outcomes, func(o app.ExposureTargetOutcome) bool {
			return o.AppliedProject && o.RegistryPending
		})
	}, func() {
		ui.DynamicOn(func() *app.ExposureOutcomeReport { return a.Model().ExposureReport }, func(rep *app.ExposureOutcomeReport) {
			renderUnverifiedReportBannerForReport(a, window, rep)
		})
	})
}

func showUnlistedInReportBanner(rep *app.ExposureOutcomeReport, window *windowState) bool {
	if rep == nil || rep.Exit != nil || rep.UnlistedErr == nil {
		return false
	}
	return window == nil || window.batch == nil || !window.batch.showingReport(rep)
}

func renderUnverifiedReportBannerForReport(a *app.App, window *windowState, rep *app.ExposureOutcomeReport) {
	if rep == nil || rep.Exit != nil {
		return
	}
	ui.Column().Style(card, s.Padding(12, 14), s.Gap(8), s.BreakAll(true)).Children(func() {
		if rep.Rechecked {
			ui.Row().Style(line).Children(func() {
				ui.Text("重新检查完成 · 请按当前实际状态重新选择").Style(s.FontWeight(s.Semibold), s.Grow(1))
				ui.Text("上次确认已作废 · 不自动重跑").Style(muted)
			})
			ui.Text("当前只读核查结果").Style(s.FontWeight(s.Semibold))
			for _, lineText := range rep.RecheckSummary {
				readable(lineText)
			}
			if rep.Err != nil {
				hairline()
				ui.Text("上次操作结果（已作废，仅作对照）").Style(muted)
				readable(rep.Err.Error())
			}
			return
		}
		if showUnlistedInReportBanner(rep, window) {
			renderUnlistedErrors(rep.UnlistedErr, "copy-report-unlisted")
		}
		for _, o := range rep.Outcomes {
			if !(o.AppliedProject && o.RegistryPending) {
				continue
			}
			titleSuffix := "设置已写入，个人记录未保存"
			regLineSuffix := " · 未写入本次例外"
			if o.Readback.RegistryUnknown {
				titleSuffix = "设置已写入，个人记录状态未知"
				regLineSuffix = " · 登记状态未知，请重新读取后核对"
			}
			ui.Row().Style(line).Children(func() {
				ui.Text("状态待核实："+o.Name+" 的 "+hostNames([]p.Host{o.Host})+" "+titleSuffix).Role(ui.RoleAlert).Style(s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger), s.Grow(1))
				ui.Text("未核实 · 不报成功").Style(muted)
			})
			readable("项目本机设置　" + o.ProjectConfigPath + " · 已写入「" + levelNames[o.Level] + "」")
			readable("KitMesh 记录　" + o.RegistryPath + regLineSuffix)
			if len(o.Readback.Issues) > 0 {
				for _, iss := range o.Readback.Issues {
					readable(iss.Detail())
				}
			} else if o.Err != nil {
				for _, f := range unlistedFailures(o.Err) {
					readable(f.reason + f.rawErr)
				}
			}
			nextStep := "处理上述异常后点「重新检查」；重查只读取差异，不会自动覆盖项目或记录。"
			switch {
			case o.Readback.RegistryUnknown:
				nextStep = "请重新读取登记后核对当前设置，再点「重新检查」；重查只读取差异，不会自动覆盖项目或记录。"
			case errors.Is(o.Err, fs.ErrPermission):
				nextStep = "解除记录目录限制后点「重新检查」；重查只读取差异，不会自动覆盖项目或记录。"
			}
			ui.Text(nextStep).Style(muted)
			ui.Row().Style(line, s.Justify(s.End)).Children(func() {
				inspectResultButton(a, "inspect-discrepancy:"+string(o.Workspace)+":"+string(o.Host)+":"+string(o.Dir), o.ID, o.Dir, o.Workspace, o.Host, o.Name)
				ui.PrimaryButton("重新检查").Key("recheck-discrepancy").Disabled(func() bool { return a.Model().ExposureRechecking }).OnClick(a.RecheckExposure)
			})
		}
	})
}

func unmanagedCandidateCount(m app.SkillReadModel, r member) int {
	if r.Workspace != "" || r.id.Source == "" || r.original != nil {
		return 0
	}
	seen := map[p.CanonicalPath]bool{}
	for _, s := range m.Catalog.Skills {
		if s.Workspace != "" || m.MagpieManaged(s.Dir) {
			continue
		}
		if slices.ContainsFunc(m.Records.Managed, func(ms p.ManagedSkill) bool { return ms.ID == s.ID }) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(s.Name), strings.TrimSpace(r.Name)) {
			continue
		}
		if len(s.Checkouts) > 0 {
			for _, co := range s.Checkouts {
				seen[p.CanonicalPath(filepath.Join(string(co.Root), filepath.FromSlash(s.ID.RelativeDir)))] = true
			}
		} else if s.Dir != "" {
			seen[s.Dir] = true
		}
	}
	return len(seen)
}
