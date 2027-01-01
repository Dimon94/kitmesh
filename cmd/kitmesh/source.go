package main

import (
	"fmt"
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func addSourceButton(a *app.App, title, key string) {
	pill(title, false).Key(key).Disabled(func() bool {
		return a.Model().Updates.Busy() || a.Model().Loading || len(a.Model().PendingExposure) > 0
	}).OnClick(func() { a.EditSource("") })
}

func retainedRows(a *app.App, row readmodel.Entry) {
	m := ui.Untrack(a.Model)
	for _, o := range readmodel.Retained(m.Catalog, m.Records.Originals, row.RowID) {
		ui.Row().Style(line, s.Padding(0, 16, 12, 44)).Children(func() {
			ui.Text(string(o.Path)).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
			ui.Button("安装…").Key("retained:" + string(o.Path)).Label("预览安装　" + string(o.Path)).Style(disabledButton()).Disabled(func() bool {
				return a.Model().Updates.Busy() || a.Model().Loading || len(a.Model().PendingExposure) > 0
			}).OnClick(func() { a.PreviewRetained(row.RowID, o.Path) })
		})
	}
}

func sourceView(a *app.App) {
	preview := func() *app.SourcePreview { return a.Model().Preview }
	saving := waiting(func() bool { v := preview(); return v != nil && v.Saving })
	reading := waiting(func() bool { v := preview(); return v != nil && v.Reading })
	reviewing := waiting(func() bool { v := preview(); return v != nil && v.Reviewing })
	ui.Show(func() bool { v := preview(); return v != nil && v.Result != nil && !saving.Get() }, func() {
		installResults(a, ui.Untrack(preview).Result)
	}, func() {
		ui.Show(func() bool { v := preview(); return saving.Get() || v != nil && v.Saving }, func() {
			ui.Show(saving, func() { uimotion.Spinner(16, "正在保存选择并核对安装位置…") })
		}, func() {
			initial := ui.Untrack(preview)
			if initial == nil {
				return
			}
			title := "添加来源"
			if initial.Retained {
				title = "从原件安装"
			}
			ui.Row().Style(line).Children(func() {
				ui.Text(title).Style(s.FontSize(21), s.FontWeight(s.Bold), s.Grow(1))
				ui.Button("取消").Key("cancel-source").OnClick(a.CancelPreview)
			})
			if !initial.Retained {
				sourceInput(a, initial.Input)
			}
			ui.ScrollView().Style(s.Grow(1), s.Gap(12), s.Padding(3, 3, 24)).Children(func() {
				ui.Show(reading, func() { uimotion.Spinner(16, "正在读取来源…") })
				ui.DynamicOn(preview, func(v *app.SourcePreview) {
					if v == nil {
						return
					}
					if v.Err != nil {
						ui.Text(v.Err.Error()).Role(ui.RoleAlert).Style(s.BreakAll(true)).Selectable()
					}
					if len(v.Candidates) > 0 {
						sourceCandidates(a, v)
						installChoices(a, v)
						if v.Review != nil {
							renderConflicts(v.Review.Impact.Targets)
							installImpact(v.Review)
						}
					}
				})
			})
			ui.DynamicOn(preview, func(v *app.SourcePreview) {
				if v != nil && len(v.Candidates) > 0 {
					ui.Show(reviewing, func() { uimotion.Spinner(16, "正在核对安装位置…") }, func() { installAction(a, v) })
				}
			})
		})
	})
}

func sourceInput(a *app.App, initial string) {
	input := ui.NewSignal(initial)
	failure := ui.NewSignal("")
	submit := func() { failure.Set(""); a.PreviewSource(input.Peek()) }
	ui.Text("输入公开 HTTPS 仓库地址、GitHub 的 owner/repo 或本机文件夹路径。").Style(muted)
	ui.Row().Style(line, s.Wrap(true)).Children(func() {
		ui.TextInput(input).Placeholder("仓库地址或文件夹路径").
			OnSubmit(submit).OnChange(func() { failure.Set(""); a.EditSource(input.Peek()) }).Key("source-input").Label("仓库地址或文件夹路径").AutoFocus().Style(s.Grow(1), s.Basis(220))
		ui.Button("选择文件夹…").Key("source-folder").OnClick(func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: mygo.FocusedWindow(), Title: "选择技能文件夹", Directory: true})
			if err != nil {
				a.EditSource(input.Peek())
				failure.Set("无法选择文件夹。请输入完整路径。" + err.Error())
				return
			}
			if len(paths) > 0 {
				input.Set(paths[0])
				submit()
			}
		})
		ui.PrimaryButton("预览").Key("preview-source").Style(disabledButton()).Disabled(func() bool { return input.Get() == "" }).OnClick(submit)
	})
	ui.Show(func() bool { return failure.Get() != "" }, func() { ui.Text(failure).Role(ui.RoleAlert).Style(s.BreakAll(true)) })
}

func sourceCandidates(a *app.App, v *app.SourcePreview) {
	ui.Text(fmt.Sprintf("找到 %d 个原件", len(v.Candidates))).Role(ui.RoleStatus).Style(s.FontWeight(s.Semibold))
	if v.Destination != "" {
		ui.Text("确认后将保留完整仓库，当前只读取临时文件。").Style(muted)
		readable(string(v.Destination))
	}
	for _, c := range v.Candidates {
		ui.Column().Style(card, s.Padding(14), s.Gap(6), s.BreakAll(true)).Children(func() {
			ui.Row().Style(line).Children(func() {
				selected := ui.NewSignal(slices.Contains(v.Selected, c.ID))
				ui.Checkbox(selected, "").Key("choose:" + string(c.Original.Path)).Label("选择 " + c.Name + "　" + string(c.Original.Path)).Disabled(v.Retry != nil).OnChange(func() {
					ids := slices.Clone(v.Selected)
					if selected.Peek() {
						ids = append(ids, c.ID)
					} else {
						ids = slices.DeleteFunc(ids, func(id p.SkillID) bool { return id == c.ID })
					}
					a.SelectInstall(ids, v.Targets)
				})
				ui.Text(c.Name).Style(s.FontWeight(s.Semibold), s.Grow(1), s.Basis(0))
				if selected.Peek() && slices.Contains(v.Preselected, c.ID) {
					ui.Text("已预选").Style(muted)
				}
			})
			readable(c.Description)
			if c.Checkout != nil {
				readable(string(c.ID.Source) + "　·　" + mappingDir(c.ID))
				readable(v.Branch + "　" + c.Head)
			} else {
				ui.Text("本机文件夹").Style(muted)
			}
			readable(string(c.Original.Path))
		})
	}
}
