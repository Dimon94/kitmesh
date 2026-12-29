package main

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func checkMessage(m app.SkillReadModel) string {
	if m.CheckBlocked != "" {
		return m.CheckBlocked
	}
	if progress := m.Progress; progress != nil {
		if progress.Total == 0 {
			return "正在检查目录…"
		}
		return fmt.Sprintf("检查中 %d/%d", progress.Completed, progress.Total)
	}
	if summary := m.Summary; summary != nil {
		var parts []string
		if summary.Succeeded+summary.Failed > 0 {
			result := map[p.Outcome]string{p.RunComplete: "检查全部完成", p.RunFailed: "检查失败", p.RunPartial: "部分完成"}
			parts = append(parts, result[summary.Outcome], fmt.Sprintf("成功 %d · 失败 %d · 可更新 %d", summary.Succeeded, summary.Failed, len(m.Candidates())))
		} else if len(m.Copies) == 0 {
			parts = append(parts, "没有可检查的目录")
		}
		if summary.Skipped > 0 {
			parts = append(parts, fmt.Sprintf("跳过 %d", summary.Skipped))
		}
		if len(m.Copies) > 0 {
			parts = append(parts, fmt.Sprintf("已核对 %d 份本地副本", len(m.Copies)))
		}
		if m.HistoryError != nil {
			parts = append(parts, "操作记录未保存")
		}
		return strings.Join(parts, " · ")
	}
	if last := m.LastChecked(); !last.IsZero() {
		return "上次检查于 " + last.Local().Format("2006-01-02 15:04:05")
	}
	return ""
}

type banner struct {
	message, icon string
	color         s.Color
	dismiss       func()
}

func resultBanner(b banner) {
	ui.Column().Style(s.Padding(8, 10, 7), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Row().Style(
			s.Align(s.Center), s.Gap(8), s.Height(40), s.Padding(0, 9),
			s.Radius(9), s.Background(b.color.Alpha(0.12)), s.BorderWidth(1), s.BorderColor(b.color.Alpha(0.3))).
			Children(func() {
				symbol(b.icon, 15).Style(s.TextColor(b.color))
				ui.Text(b.message).Role(ui.RoleStatus).Style(s.Grow(1), s.FontSize(12), s.LetterSpacing(0.1))
				if b.dismiss != nil {
					ui.ButtonBase().Key("dismiss").Label("关闭").Style(s.Width(20), s.Height(24)).OnClick(b.dismiss).Children(func() { symbol("x", 16).Style(s.TextColor(s.Palette.Text)) })
				}
			})
	})
}

func checkStatus(a *app.App) {
	ui.Dynamic(func() {
		m := a.Model()
		if m.CheckBlocked != "" {
			resultBanner(banner{m.CheckBlocked, "circle-x", s.Hex("#ff3b30"), nil})
			return
		}
		count := len(m.Candidates())
		if count > 0 || m.Progress != nil {
			ui.Row().Style(line, s.Padding(0, 14, 6), s.NoShrink(true)).Children(func() {
				if count > 0 {
					pill("全部更新", true).Disabled(true)
					ui.Text(fmt.Sprintf("%d 个可更新", count)).Style(muted)
				}
				if m.Progress != nil {
					ui.Text(checkMessage(m)).Style(muted)
				}
			})
		}
		if v := m.Summary; v != nil {
			title, icon, color := "检查全部完成", "circle-check", s.Hex("#34c759")
			if v.Outcome == p.RunFailed {
				title, icon, color = "检查失败", "circle-x", s.Hex("#ff3b30")
			} else if v.Outcome == p.RunPartial {
				title, icon, color = "检查部分完成", "triangle-alert", s.Hex("#ff9500")
			}
			message := fmt.Sprintf("%s：成功 %d · 失败 %d · 不适用 %d", title, v.Succeeded, v.Failed, v.Skipped)
			if m.HistoryError != nil {
				message += " · 操作记录未保存"
			}
			resultBanner(banner{message, icon, color, a.DismissCheckSummary})
		}
	})
}

func rowResults(a *app.App, row readmodel.Entry) {
	for _, c := range row.Checkouts {
		ui.Show(func() bool {
			m := a.Model()
			return m.ByRoot[c.Root].Name != "" && (m.Progress != nil || m.Summary != nil || m.Errors[c.Root] != nil || len(m.Records.Observations) > 0)
		}, func() { checkoutResult(a, c.Root) })
	}
	ui.ForStore(func() []p.CopyAssessment {
		for _, copy := range a.Model().Copies {
			if copy.Dir == row.Dir {
				return []p.CopyAssessment{copy}
			}
		}
		return nil
	}, func(c p.CopyAssessment) p.CanonicalPath { return c.Dir }, func(store *ui.Store[p.CopyAssessment]) {
		ui.Column().Style(s.Padding(4, 16, 14, 36), s.Gap(4), s.BreakAll(true)).Children(func() {
			ui.Text(func() string {
				c := store.Get()
				name := map[p.CopyState]string{p.CopyUpdateAvailable: "可更新", p.CopyCurrent: "已是最新", p.CopyModified: "有本地修改", p.CopyDeleted: "上游已删除", p.CopyAmbiguous: "来源不明确", p.CopyCheckFailed: "核对失败"}
				return "本地副本 · " + name[c.State] + "　" + string(c.Dir)
			}).Selectable()
			ui.Text(func() string {
				c := store.Get()
				if c.State == p.CopyUpdateAvailable {
					return fmt.Sprintf("%s　%s → %s", path.Join(string(c.Source.Source), c.Source.RelativeDir), c.Base.Commit, c.Tip.Commit)
				}
				return c.Reason + c.Recovery
			}).Style(muted).Selectable()
		})
	})
}

func checkoutResult(a *app.App, root p.CanonicalPath) {
	ui.Column().Style(s.Padding(9, 16, 12, 36), s.Gap(4), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.BreakAll(true)).Children(func() {
		ui.Row().Style(line).Children(func() {
			ui.Text(string(root)).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
			ui.Text(func() string {
				m := a.Model()
				name := m.ByRoot[root].Name
				if m.Progress != nil && m.Progress.Pending[root] {
					return "检查中 · " + name
				}
				if m.Errors[root] != nil && m.ByRoot[root].Last == nil {
					return "检查失败"
				}
				return name
			}).Style(s.FontWeight(s.Semibold))
		})
		ui.Text(func() string {
			m := a.Model()
			v := m.ByRoot[root]
			if err := m.Errors[root]; err != nil {
				return checkFailure(err)
			}
			return v.Reason + v.Recovery
		}).Style(muted).Selectable()
		ui.Show(func() bool { return a.Model().ByRoot[root].Last != nil }, func() {
			ui.Text(func() string {
				if last := a.Model().ByRoot[root].Last; last != nil {
					return "上次检查于 " + last.CompletedAt.Local().Format("2006-01-02 15:04:05")
				}
				return ""
			}).Style(muted)
		})
		open := ui.NewSignal(false)
		ui.ButtonBase().Expanded(open).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			ui.Text(func() string { return arrow(open.Get()) + " 查看分支和版本" }).Style(muted)
		})
		inlineExpansion(open, func() {
			ui.Text(func() string {
				v := a.Model().ByRoot[root]
				f := v.Facts
				text := fmt.Sprintf("当前分支 %s · 上游 %s\n本地 %s", f.Identity.Branch, f.Identity.UpstreamRef, f.Head)
				if v.Last != nil && v.Last.Succeeded {
					text += "\n上游 " + v.Last.RemoteTipSHA
				}
				for _, candidate := range a.Model().Candidates() {
					if candidate.Target.Checkout.Root != root {
						continue
					}
					var members []string
					for _, id := range candidate.Skills {
						members = append(members, path.Join(string(id.Source), id.RelativeDir))
					}
					text += "\n技能 " + strings.Join(members, "、")
				}
				return text
			}).Style(muted).Selectable()
		})
	})
}

func checkFailure(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "检查上游版本超时。请确认网络连接后重新检查。"
	}
	return strings.TrimRight(err.Error(), "。") + "。处理后请重新检查。"
}
