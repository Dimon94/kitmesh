package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var levelNames = map[p.ExposureLevel]string{p.Indexed: "按需搜索", p.Direct: "常驻自动", p.ManualOnly: "仅手动", p.Disabled: "停用"}

func installChoices(a *app.App, v *app.SourcePreview) {
	for _, blocked := range v.BlockedHosts {
		if v.Retry == nil || blocked.Host == v.Retry.Claim.Host {
			ui.Text(hostNames([]p.Host{blocked.Host}) + " 当前无法安装").Style(muted)
			readable(blocked.Path)
			readable(blocked.Reason)
		}
	}
	if target := v.Retry; target != nil {
		readable("只补齐原目标　" + target.Path + "　·　" + levelNames[target.Claim.Level])
		return
	}
	ui.Column().Style(card, s.Padding(14), s.Gap(12)).Children(func() {
		only := ui.NewSignal(v.Targets != nil && len(v.Targets) == 0)
		ui.Checkbox(only, "仅入库").Key("library-only").OnChange(func() {
			var targets map[p.Host]p.ExposureLevel
			if only.Peek() {
				targets = map[p.Host]p.ExposureLevel{}
			}
			a.SelectInstall(v.Selected, targets)
		})
		if len(v.Profiles) == 0 {
			ui.Text("当前没有可写的宿主。可以先入库，之后从原条目安装。").Style(muted)
		}
		for _, profile := range v.Profiles {
			host := profile.Host
			label := hostNames([]p.Host{host})
			level, on := v.Targets[host]
			ui.Row().Style(line, s.Wrap(true)).Children(func() {
				checked := ui.NewSignal(on)
				ui.Checkbox(checked, label).Key("install-host:" + string(host)).OnChange(func() {
					targets := maps.Clone(v.Targets)
					if checked.Peek() {
						if targets == nil {
							targets = make(map[p.Host]p.ExposureLevel)
						}
						targets[host] = profile.Levels[0]
					} else {
						delete(targets, host)
						if len(targets) == 0 {
							targets = nil
						}
					}
					a.SelectInstall(v.Selected, targets)
				})
				if on {
					var labels []string
					for _, l := range profile.Levels {
						labels = append(labels, levelNames[l])
					}
					chosen := ui.NewSignal(slices.Index(profile.Levels, level))
					levels := ui.Segmented(chosen, labels...)
					levels.Label(label + " 的用法").OnChange(func() {
						targets := maps.Clone(v.Targets)
						targets[host] = profile.Levels[chosen.Peek()]
						a.SelectInstall(v.Selected, targets)
					})
					for i, l := range profile.Levels {
						levels.Choice(i).Key("level:" + string(host) + ":" + string(l))
					}
				}
			})
		}
	})
}

func installAction(a *app.App, v *app.SourcePreview) {
	ui.Row().Style(line, s.Padding(0, 0, 16)).Children(func() {
		if v.Reviewing {
			return
		}
		if v.Review == nil {
			if len(v.Selected) == 0 {
				ui.Text("请选择要入库的技能。").Style(muted)
				return
			}
			if v.Targets == nil {
				ui.Text("请选择仅入库，或选择要安装的宿主。").Style(muted)
				return
			}
			ui.PrimaryButton("核对本次影响").Key("review-install").OnClick(func() { a.SelectInstall(v.Selected, v.Targets) })
			return
		}
		plan := v.Review
		action := "确认安装"
		if len(plan.Impact.Targets) == 0 {
			action = "确认仅入库"
		}
		if v.Retry != nil {
			action = "确认补齐"
		}
		ui.Text(fmt.Sprintf("已选 %d 个技能 · %d 个安装位置", len(plan.Originals), len(plan.Impact.Targets))).Style(s.Grow(1)).Role(ui.RoleStatus)
		ui.Show(func() bool { return a.Model().Progress != nil }, func() { ui.Text("检查完成后可确认").Style(muted) })
		ui.PrimaryButton(action).Key("confirm-install").Style(disabledButton()).Disabled(func() bool { return a.Model().Progress != nil }).OnClick(func() { a.ConfirmInstall(plan.ID) })
	})
}

func indexFile(target p.InstallTarget) string {
	if target.IndexMode == "cliTop5" {
		return filepath.Join(target.IndexPath, "index.json")
	}
	return filepath.Join(target.IndexPath, "catalog.tsv")
}

func installImpact(plan *app.InstallReview) {
	ui.Text("本次影响").Style(s.FontSize(17), s.FontWeight(s.Semibold))
	if plan.MigrationPath != "" {
		readable(fmt.Sprintf("登记将从 v%d 升级到 v3。保留原有用法和停用状态，并在以下位置保留一份原文件。", plan.Version))
		readable(plan.MigrationPath)
	}
	if plan.Impact.Operation == p.ProjectLevel {
		readable("工作区　" + string(plan.Impact.Scope.Workspace))
		ui.Text("只更改本机宿主设置，保留项目文件。").Style(muted)
	}
	if len(plan.Impact.Targets) == 0 {
		ui.Text("仅将所选原件加入个人库，不修改宿主或安装偏好。")
	}
	for _, dir := range plan.Originals {
		readable("原件　" + string(dir))
	}
	for _, target := range plan.Impact.Targets {
		ui.Column().Style(card, s.Padding(14), s.Gap(6)).Children(func() {
			ui.Text(hostNames([]p.Host{target.Claim.Host}) + "　·　" + levelNames[target.Claim.Level]).Style(s.FontWeight(s.Semibold))
			if plan.Impact.Operation == p.ProjectLevel {
				readable("项目技能　" + target.Path)
				return
			}
			readable("安装位置　" + target.Path)
			for _, path := range target.Work.EntryFiles {
				if target.Claim.Level == p.Disabled {
					readable("待撤下入口或资源　" + path)
				} else {
					readable("待写入入口或资源　" + path)
				}
			}
			if target.Claim.Level == p.Indexed {
				readable("按需索引　" + indexFile(target))
				if target.Work.AddIndexRow {
					readable("待添加索引行　" + filepath.Join(target.Path, "SKILL.md"))
				}
				for _, path := range target.Work.IndexFiles {
					readable("待写入索引文件　" + path)
				}
			} else {
				ui.Text("不加入按需索引").Style(muted)
			}
			if target.RulePath != "" && target.Claim.Level == p.Indexed {
				label := "保留个人规则"
				if target.Work.AppendRule {
					label = "待添加个人指引"
				} else if target.Work.RuleIssue != nil {
					label = "个人规则"
				}
				readable(label + "　" + target.RulePath)
				readable(target.Guidance)
				readable(target.Undo)
			}
			if classifyTargetConflict(target) == targetBlockedBeforeCommit {
				ui.Text("需先处理以下冲突（不会保存登记，处理前不执行）：").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
			}
			renderTargetIssues(target)
			for _, entry := range target.Preserved {
				label := "保留个人入口"
				if entry.Workspace != "" {
					readable("项目候选工作区　" + string(entry.Workspace))
					label = "保留项目入口"
				}
				readable(label + "　" + hostNames(entry.Hosts) + "　" + entry.AsFound)
			}
		})
	}
}

func installResults(a *app.App, result *app.InstallResult) {
	surfaceDialog(a)
	title := "已入库"
	if len(result.Readbacks) > 0 {
		title = "磁盘安装完成"
		if slices.ContainsFunc(result.Readbacks, func(r p.Readback) bool { return !app.Installed(r) }) {
			title = "已入库，部分位置待处理"
		}
	}
	ui.Row().Style(line).Children(func() {
		ui.Text(title).Role(ui.RoleStatus).Style(s.FontSize(21), s.FontWeight(s.Bold), s.Grow(1))
		ui.Button("返回列表").Key("finish-install").OnClick(a.CancelPreview)
	})
	if len(result.Readbacks) > 0 {
		ui.Text("新会话调用尚未验证").Style(muted)
	}
	ui.ScrollView().Style(s.Grow(1), s.Gap(12), s.Padding(3, 3, 24)).Children(func() {
		if result.PreferenceError != nil {
			readable(result.PreferenceError.Error())
		}
		for _, path := range result.Originals {
			readable("已入库　" + string(path))
		}
		for i, r := range result.Readbacks {
			t := r.Target
			ui.Column().Style(card, s.Padding(14), s.Gap(8)).Children(func() {
				state := "待处理"
				if app.Installed(r) {
					state = "已安装"
				}
				row, _ := resolveInspectTarget(ui.Untrack(a.Model), t.Claim.ID, t.Original.Path, "", t.Claim.Host, "")
				ui.Row().Style(line).Children(func() {
					ui.Text(hostNames([]p.Host{t.Claim.Host})+"　"+state+"　·　"+levelNames[t.Claim.Level]).Style(s.FontWeight(s.Semibold), s.Grow(1))
					inspectResultButton(a, "inspect-install:"+string(t.Claim.Host)+":"+string(t.Original.Path), t.Claim.ID, t.Original.Path, "", t.Claim.Host, row.Name)
				})
				part := func(label, verified, path string, status p.Verification) {
					if status == p.NotApplicable {
						return
					}
					if status == p.Verified {
						label = verified
					} else {
						label += "未核实"
					}
					readable(label + "　" + path)
				}
				part("入口", "已核对档位和本次写入的内容", t.Path, r.Entry)
				part("索引", "索引已核实", indexFile(t), r.Index)
				if t.RulePath != "" {
					part("个人规则", "个人规则已核实", t.RulePath, r.Rule)
				}
				for _, problem := range r.Issues {
					readable(problem.Path + "　" + problem.Detail())
				}
				if !app.Installed(r) {
					ui.Button("处理后重新预览原目标").Key("retry:" + t.Path).Style(disabledButton()).Disabled(func() bool { return a.Model().Loading }).OnClick(func() { a.RetryInstall(i) })
				}
			})
		}
	})
}
