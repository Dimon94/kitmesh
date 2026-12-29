package main

import (
	"fmt"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func readable(text string) {
	ui.Text(text).Style(s.BreakAll(true), s.Radius(7)).Focusable().Selectable()
}

func historyAction(i audit.Item) string {
	switch i.Action {
	case "source-mapping":
		if i.Outcome == "deleted" {
			return "删除来源映射"
		}
		return "创建来源映射"
	case "one-click-takeover":
		if i.Takeover.IsUndo {
			return "撤销接管 · " + i.Takeover.ToolName
		}
		return "一键接管 · " + i.Takeover.ToolName
	case "update-run":
		return "更新 · " + mappingDir(i.Target)
	default:
		return "检查更新"
	}
}

var historyResults = map[string]string{
	"created": "已创建", "deleted": "已删除", "complete": "完成", "partial": "部分完成", "success": "成功",
	"failed": "失败", "cancelled": "已取消", "interrupted-unknown": "结果未知（已中断）",
}

func historyView(a *app.App) {
	ui.Row().Style(line).Children(func() {
		ui.Text("操作记录").Style(s.FontSize(21), s.FontWeight(s.Bold), s.Grow(1))
		ui.Button("完成").Key("close-history").OnClick(a.CloseHistory)
	})
	ui.Show(func() bool { return a.Model().Activity.ConfirmClear }, func() {
		ui.Column().Style(card, s.Padding(20), s.Gap(14)).Children(func() {
			ui.Text("确认清空历史？").Style(s.FontSize(18), s.FontWeight(s.Bold))
			ui.Text("只删除本机全部操作记录。技能、登记、宿主设置、索引、接管进度、备份和 Git 仓库都会保留。")
			ui.Row().Style(line, s.Justify(s.End)).Children(func() {
				ui.Button("取消").AutoFocus().Key("cancel-clear").OnClick(func() { a.ClearHistory(false) })
				ui.PrimaryButton("清空历史").Key("confirm-clear").OnClick(func() { a.ClearHistory(true) })
			})
		})
	}, func() {
		h := ui.Untrack(a.Model).Activity
		if h.Err != nil || len(h.Items) == 0 {
			ui.ScrollView().Style(s.Grow(1), s.Gap(10)).Children(func() {
				if h.Message != "" {
					readable(h.Message)
				}
				if h.Err != nil {
					readable(h.Err.Error())
				} else if h.Message == "" {
					emptyMessage("暂无记录")
				}
			})
			return
		}
		ui.Row().Style(card, s.Grow(1), s.Basis(0), s.NoShrink(false), s.Align(s.Stretch)).Children(func() {
			ui.ScrollView().Label("最近的操作").Style(s.Width(s.Percent(34)), s.Padding(8), s.Gap(4), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border)).Children(func() {
				for _, item := range h.Items {
					action := historyAction(item)
					when := item.RecordedAt.Local().Format("2006-01-02 15:04:05")
					result := historyResults[item.Outcome]
					selected := func() bool { return a.Model().Activity.Selected == item.ID }
					ui.ButtonBase().Key("record:"+item.ID).Label(action+" · "+when+" · "+result).Selected(selected).
						Style(s.Padding(10), s.Gap(4), s.Radius(7), s.Hover(s.Background(s.Palette.SurfaceHover))).
						OnClick(func() { a.SelectRecord(item.ID) }).Children(func() {
						ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(4)).Children(func() {
							ui.Text(action).Style(s.BreakAll(true), s.MaxLines(2), s.FontWeight(s.Semibold))
							ui.Text(when+" · "+result).Style(muted, s.When(selected, s.TextColor(s.Palette.AccentText)))
						})
					})
				}
			})
			ui.DynamicOn(func() *app.Activity { return a.Model().Activity }, func(h *app.Activity) {
				if h == nil {
					return
				}
				ui.ScrollView().Label("当时记录").Style(s.Grow(1), s.Basis(0), s.Padding(18), s.Gap(10)).Children(func() {
					historyDetail(a, h)
				})
			})
		})
		if ui.Untrack(a.Model).Blocked == nil {
			ui.Row().Style(line, s.PaddingBottom(18)).Children(func() {
				ui.Text("清空只删除操作记录。技能、登记、接管进度和 Git 仓库都会保留。").Style(muted, s.Grow(1), s.Basis(0))
				ui.Button("清空历史…").Key("clear-history").OnClick(a.RequestClear)
			})
		}
	})
}

func historyDetail(a *app.App, h *app.Activity) {
	i := h.Detail()
	ui.Text("当时记录").Style(s.FontSize(18), s.FontWeight(s.Bold))
	ui.Text("请回到技能列表核对当前状态。").Style(muted)
	if h.Message != "" {
		ui.Text(h.Message).Role(ui.RoleAlert).Style(s.BreakAll(true)).Selectable()
	}
	readable(historyAction(*i) + " · " + historyResults[i.Outcome] + " · " + i.RecordedAt.Local().Format("2006-01-02 15:04:05"))
	field := func(label, value string) {
		ui.Row().Style(s.Gap(10)).Children(func() {
			ui.Text(label).Style(muted, s.Width(76))
			ui.Text(value).Style(s.Grow(1), s.Basis(0), s.BreakAll(true), s.Radius(7)).Focusable().Selectable()
		})
	}
	if i.Target.Source != "" {
		field("技能", mappingTarget(i.Target))
	}
	if i.Path != "" {
		field("安装位置", string(i.Path))
	}
	if c := i.Scope; c != nil {
		field("检查范围", fmt.Sprintf("应查 %d · 成功 %d · 失败 %d · 跳过 %d", c.Checkable, c.Succeeded, c.Failed, c.Skipped))
	}
	if t := i.Takeover; t != nil {
		field("处理结果", fmt.Sprintf("成功 %d · 未完成 %d", t.Succeeded, t.Failed))
		field("备份位置", t.BackupPath)
	}
	if u := i.Update; u != nil {
		if i.Target.Source == p.SourceKey(u.Checkout) && i.Target.RelativeDir == "" {
			field("副本位置", string(u.Checkout))
			field("仓库", u.Branch)
			field("文件", u.Upstream)
		} else {
			field("检出位置", string(u.Checkout))
			field("分支与上游", u.Branch+" → "+u.Upstream)
		}
		if plan := u.Plan; plan != nil {
			field("原版本", plan.CurrentHeadSHA)
			field("目标版本", plan.TargetSHA)
			field("落后", fmt.Sprintf("%d 次提交", plan.BehindCount))
			for _, member := range plan.AffectedSkills {
				field("影响范围", mappingTarget(member))
			}
		}
		if u.Reason != "" {
			ui.Text(u.Reason).Style(s.FontWeight(s.Semibold))
			ui.Text(u.Recovery).Style(muted)
		}
	}
	if i.Target.Source != "" && ui.Untrack(a.Model).Blocked == nil {
		ui.Button("前往相关技能").Key("locate").Style(s.AlignSelf(s.Start)).OnClick(func() { a.LocateSkill(i.ID) })
	}
}

func currentSkill(a *app.App) {
	ui.DynamicOn(func() *readmodel.Location { return a.Model().Located }, func(loc *readmodel.Location) {
		if loc == nil {
			return
		}
		ui.Column().Style(card, s.Padding(14), s.Gap(8)).Children(func() {
			ui.Row().Style(line).Children(func() {
				ui.Text("当前状态 · "+loc.Skill.Name).Style(s.Grow(1), s.Basis(0), s.FontWeight(s.Bold), s.BreakAll(true))
				ui.Button("收起").Key("close-current").OnClick(a.CloseLocation)
			})
			readable(mappingTarget(loc.Skill.ID))
			if loc.IsCheckout {
				ui.Show(func() bool { return a.Model().ByRoot[loc.Root].Facts.Dirty }, func() {
					ui.Text("有本地修改。请先处理本地修改，再检查更新。").Role(ui.RoleStatus)
				})
				checkoutResult(a, loc.Root)
			} else {
				readable(string(loc.Skill.Dir))
				rowResults(a, readmodel.Entry{Row: loc.Skill.Row})
			}
		})
	})
}
