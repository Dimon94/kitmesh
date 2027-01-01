package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func canEnterMagpie(a *app.App, state *windowState) bool {
	return a.Model().CanOpenMagpie() && state.modals.Get() == 0 && !state.loadReport.Get() && !state.batch.active.Get()
}

func magpieNotice(a *app.App, state *windowState) {
	ui.Dynamic(func() {
		m := a.Model()
		b := m.Magpie
		if m.ActiveScope() != app.Personal && m.Query == "" || m.MagpieDismissed || !b.Detected && (b.BatchID == "" || b.Status == p.BatchUndone) && b.Err == nil {
			return
		}
		title, action := "Magpie 正在分发个人技能", "查看接管范围"
		open := func() { a.PreviewMagpie(p.MagpieSelection{}) }
		if b.BatchID != "" && b.Status != p.BatchUndone || b.Err != nil {
			title, action = magpieTitle(b), "查看接管结果"
			open = a.ShowMagpieResult
		}
		ui.Row().Style(card, line, s.Padding(10, 14)).Children(func() {
			ui.Text(title).Style(s.Grow(1), s.Basis(0), s.FontWeight(s.Semibold))
			ui.Button(action).Key("magpie-notice").Disabled(func() bool { return !canEnterMagpie(a, state) }).OnClick(open)
			ui.Button("关闭提示").Key("magpie-dismiss").OnClick(a.DismissMagpieNotice)
		})
	})
}

func magpieTitle(b app.MagpieProgress) string {
	if b.Err != nil {
		return "无法读取接管进度"
	}
	switch b.Status {
	case p.BatchInterrupted:
		return "接管待继续"
	case p.BatchUndoing:
		return "撤销待继续"
	case p.BatchUndone:
		return "已恢复原分发"
	case p.BatchCompleted:
		return "Magpie 接管结果"
	default:
		return "核对 Magpie 分发范围"
	}
}

// 接管占用主窗详情区。整页共用一个模态计数，切换选择和显示结果时不释放。
func magpiePage(a *app.App, state *windowState) {
	state.trackModal(ui.NewSignal(true))
	ui.Dynamic(func() {
		m := a.Model()
		v, b := m.MagpiePane, m.Magpie
		if v == nil {
			return
		}
		title, back := magpieTitle(b), "返回技能列表"
		if v.Reading || v.Review != nil {
			title, back = "核对 Magpie 分发范围", "以后再说"
		}
		if v.Working != "" {
			title = v.Working
		}
		ui.Row().Style(line).Children(func() {
			ui.Text(title).Style(s.Grow(1), s.FontSize(21), s.FontWeight(s.Bold))
			if !m.Loading {
				ui.Button(back).Key("magpie-close").OnClick(a.CancelPreview)
			}
		})
		if v.Reading || m.Loading {
			ui.Text(cmp.Or(v.Working, "正在核对清单和实际入口") + "…").Role(ui.RoleStatus)
			if v.Working != "" {
				ui.ScrollView().Style(s.Grow(1), s.Gap(8)).Children(func() {
					for _, d := range b.Skills {
						readable(string(d.SkillName) + " · " + magpiePhase(d, b.Status))
					}
				})
			}
			return
		}
		if err := cmp.Or(v.Err, b.Err); err != nil {
			ui.Text(err.Error()).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger), s.BreakAll(true), s.MaxLines(4)).Selectable()
		}
		switch {
		case b.Err != nil:
			return
		case v.Review != nil:
			magpieScope(a, v.Review, b.Status == p.BatchCompleted)
		case b.BatchID != "":
			magpieResults(a, b)
		default:
			ui.Button("重新选择").Key("magpie-retry").Style(s.AlignSelf(s.Start)).OnClick(func() { a.PreviewMagpie(p.MagpieSelection{}) })
		}
	})
}

func magpieScope(a *app.App, r *app.MagpieReview, replaces bool) {
	ui.Row().Style(line).Children(func() {
		ui.Text(fmt.Sprintf("%d 条原分发 · %d 个接管目标 · 本机停用 %d 条", len(r.Items), len(r.Impact.Targets), r.OffHere)).Style(s.Grow(1), s.FontWeight(s.Semibold))
		if r.ID != 0 {
			ui.PrimaryButton("一键接管").Key("magpie-confirm").OnClick(func() { a.ConfirmMagpie(r.ID) })
		} else if r.MissingChoice != "" {
			ui.Text("请先选择 " + r.MissingChoice + " 的来源").Role(ui.RoleStatus)
		} else {
			ui.Text("没有可接管的个人宿主").Role(ui.RoleStatus)
		}
	})
	ui.ScrollView().Label("本次影响").Style(s.Grow(1), s.Gap(10), s.Padding(2, scrollbarGutter, 24, 2), s.BreakAll(true)).Children(func() {
		ui.Column().Style(card, s.Padding(14), s.Gap(6)).Children(func() {
			readable("备份位置　" + r.BackupDirectory)
			ui.Text("先备份，再由 Magpie 停发所选入口。项目只读。可从接管结果整批撤销，恢复原分发。").Style(muted)
			if replaces {
				readable("确认新批后只能撤销新批。上批备份仍可从操作记录查找。")
			}
			if r.RulePath != "" {
				readable("Antigravity 首次按需搜索会添加个人指引，引导读取技能索引。撤销末项时移除这段指引，保留个人正文。")
				readable(r.RulePath)
			}
			if r.MigrationPath != "" {
				readable(fmt.Sprintf("登记将从 v%d 升级到 v3。原文件保留在 %s", r.Version, r.MigrationPath))
			}
		})
		for _, item := range r.Items {
			ui.Column().Style(card, s.Padding(14), s.Gap(7)).Children(func() { magpieItem(a, r, item) })
		}
	})
}

func magpieItem(a *app.App, r *app.MagpieReview, item p.MagpieItem) {
	name := string(item.SkillName)
	ui.Row().Style(line, s.Wrap(true)).Children(func() {
		ui.Text(name).Style(s.FontWeight(s.Semibold), s.FontSize(15))
		if item.OffHere {
			ui.Text("本机已停用，保留原分发").Style(muted)
			return
		}
		for _, host := range app.MagpieHosts(item) {
			selected := r.Selection.Hosts[item.SkillName]
			checked := ui.NewSignal(slices.Contains(selected, host))
			label := hostNames([]p.Host{host})
			ui.Checkbox(checked, label).Key("magpie-host:" + name + ":" + string(host)).Label(name + " · " + label).OnChange(func() {
				next := r.Selection
				next.Hosts = maps.Clone(next.Hosts)
				hosts := slices.Clone(selected)
				if checked.Peek() {
					hosts = append(hosts, host)
				} else {
					hosts = slices.DeleteFunc(hosts, func(h p.Host) bool { return h == host })
				}
				next.Hosts[item.SkillName] = hosts
				a.PreviewMagpie(next)
			})
		}
	})
	readable("原件　" + string(item.OriginalSourcePath))
	readable("原名单　" + strings.Join(item.OriginalAgents, "、") + "　·　" + levelNames[item.DefaultLevel])
	if item.GroupName != "" {
		readable("原名　" + item.GroupName + "　·　" + item.GitHubRepository)
		if len(item.GroupHosts) > 0 {
			readable("生效来源 · " + hostNames(item.GroupHosts))
		} else if len(item.RevokedHosts) > 0 {
			ui.Button("选用 " + cmp.Or(item.GitHubRepository, name)).Key("magpie-choose:" + name).Style(s.AlignSelf(s.Start)).OnClick(func() {
				next := r.Selection
				next.Sources = maps.Clone(next.Sources)
				next.Sources[item.Group] = item.OriginalSourcePath
				a.PreviewMagpie(next)
			})
		}
	}
	for _, target := range r.Impact.Targets {
		if target.Original.Path == item.OriginalSourcePath && slices.Contains(item.RevokedHosts, target.Claim.Host) {
			readable("目标　" + hostNames([]p.Host{target.Claim.Host}) + " · " + levelNames[target.Claim.Level] + "　" + target.Path)
		}
	}
	if item.WasRemovedFromMagpie {
		readable("停发后从 Magpie 库移除此项。")
	} else {
		readable("保留分发　" + cmp.Or(strings.Join(item.RemainingAgents, "、"), "保留库项"))
	}
	for _, reader := range item.Readers {
		label := "读者　" + hostNames([]p.Host{reader.Host})
		if reader.Kind == p.ReachCandidate {
			label = "项目或未核实读者（保留）"
		}
		ui.Text(label + "　" + reader.Path).Style(muted).Selectable()
	}
	for _, claim := range item.Claims {
		if claim.Level == p.Disabled {
			readable(hostNames([]p.Host{claim.Host}) + " 已停用 · 原档位 " + levelNames[claim.PreviousLevel])
		}
	}
	if item.FailureReason != "" && !item.OffHere {
		readable(item.FailureReason + "。请核对原件和入口后重新选择。")
	}
	for _, skip := range r.Impact.Skipped {
		if skip.Location.Dir == item.OriginalSourcePath && skip.Host != "" && !item.OffHere {
			readable(hostNames([]p.Host{skip.Host}) + " 保留原分发 · " + skip.Detail() + "　" + skip.Path)
		}
	}
}

func magpiePhase(d p.Distribution, status p.BatchStatus) string {
	if status == p.BatchUndoing || status == p.BatchUndone {
		if d.Phase == p.PhaseUndone {
			return "已恢复"
		}
		if d.Phase == p.PhasePlanned || d.Phase == p.PhaseFailed {
			return "原分发未改动"
		}
		return "尚未恢复"
	}
	switch d.Phase {
	case p.PhasePlanned:
		return "待备份原件"
	case p.PhaseOriginalSecured:
		return "已保全原件，待核实停发"
	case p.PhaseLegacyRevoked:
		return "已停发，待核对登记和安装"
	case p.PhaseProjectionInstalled:
		return "已有投影，待核对登记"
	case p.PhaseCompleted:
		if d.GroupName != "" && len(d.GroupHosts) == 0 {
			return "已保留候选"
		}
		return "已接管"
	case p.PhaseUndone:
		return "已恢复"
	default:
		return "未接管"
	}
}

func magpieResults(a *app.App, b app.MagpieProgress) {
	details := b.Details
	ui.Row().Style(line).Children(func() {
		ui.Text(fmt.Sprintf("成功 %d · 未完成 %d", details.SucceededCount, details.FailedCount)).Style(s.FontWeight(s.Semibold), s.Grow(1))
		ui.Button("操作记录").Key("magpie-history").OnClick(a.OpenMagpieHistory)
		if b.Status == p.BatchInterrupted {
			ui.PrimaryButton("继续接管").Key("magpie-resume").OnClick(func() { a.ResumeMagpie(b.BatchID) })
		}
		if b.Status != p.BatchUndone {
			label := "整批撤销"
			if b.Status == p.BatchUndoing {
				label = "继续撤销"
			}
			ui.Button(label).Key("magpie-undo").OnClick(func() { a.UndoMagpie(b.BatchID) })
		}
	})
	ui.ScrollView().Label("逐项结果").Style(s.Grow(1), s.Gap(10), s.Padding(2, scrollbarGutter, 24, 2), s.BreakAll(true)).Children(func() {
		if details.HistoryFailure != "" {
			ui.Text(details.HistoryFailure).Role(ui.RoleAlert).Style(s.TextColor(s.Palette.Danger)).Selectable()
		}
		readable("备份位置　" + b.BackupDirectory)
		ui.Text(fmt.Sprintf("本机停用 %d 条 · 未选 %d 条", details.Disabled, details.Unselected)).Style(muted)
		for _, d := range b.Skills {
			ui.Column().Style(card, s.Padding(14), s.Gap(6)).Children(func() {
				ui.Text(string(d.SkillName) + " · " + magpiePhase(d, b.Status)).Style(s.FontWeight(s.Semibold))
				if d.FailureReason != "" {
					readable(d.FailureReason)
				}
				if b.Status == p.BatchUndoing && d.FailureReason != "" && len(d.RevokedHosts) > 0 {
					readable("请排除该位置的阻塞，再继续撤销。")
				}
				readable("原件　" + string(d.OriginalSourcePath))
				readable("原名单　" + strings.Join(d.OriginalAgents, "、") + "　·　" + levelNames[d.DefaultLevel])
				if d.Phase != p.PhaseUndone && len(d.RevokedHosts) > 0 {
					readable("本批宿主　" + hostNames(d.RevokedHosts) + "　·　保留分发 " + cmp.Or(strings.Join(d.RemainingAgents, "、"), "无"))
					if d.RelocatedSourcePath != "" {
						readable("副本　" + string(d.RelocatedSourcePath))
					}
				}
				if d.BackupSourcePath != "" {
					readable("原件备份　" + d.BackupSourcePath)
				}
				for _, skip := range details.Skipped[d.SkillName] {
					readable(skipSummaryLine(skip))
				}
				if d.GroupName != "" && b.Status == p.BatchCompleted && d.Phase == p.PhaseCompleted {
					readable("原名　" + d.GroupName + "　·　" + d.GitHubRepository)
					if len(d.GroupHosts) > 0 {
						readable("当前生效　" + hostNames(d.GroupHosts))
					} else {
						ui.Button("切换到 " + cmp.Or(d.GitHubRepository, string(d.SkillName))).Key("magpie-switch:" + string(d.SkillName)).Style(s.AlignSelf(s.Start)).OnClick(func() {
							a.SelectMagpieSource(p.GroupID(d.GroupName), d.RelocatedSourcePath)
						})
					}
				}
			})
		}
	})
}
