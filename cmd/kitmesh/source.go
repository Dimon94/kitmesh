package main

import (
	"fmt"
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func addSourceButton(a *app.App, title, key string) {
	ui.Button(title).Key(key).Style(s.Height(34)).Disabled(func() bool { return a.Model().Loading }).OnClick(func() { a.EditSource("") })
}

func retainedRows(a *app.App, row readmodel.Entry) {
	m := ui.Untrack(a.Model)
	for _, o := range readmodel.Retained(m.Catalog, m.Records.Originals, row.RowID) {
		ui.Row().Style(line, s.Padding(0, 16, 12, 44)).Children(func() {
			ui.Text(string(o.Path)).Style(muted, s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
			ui.Button("安装…").Key("retained:" + string(o.Path)).Label("预览安装　" + string(o.Path)).OnClick(func() { a.PreviewRetained(row.RowID, o.Path) })
		})
	}
}

func sourceView(a *app.App) {
	initial := ui.Untrack(a.Model).Preview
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
		ui.Show(func() bool { v := a.Model().Preview; return v != nil && v.Reading }, func() {
			ui.Text("正在读取来源…").Role(ui.RoleStatus).Style(muted)
		})
		ui.Show(func() bool { v := a.Model().Preview; return v != nil && v.Err != nil }, func() {
			ui.Text(func() string {
				if v := a.Model().Preview; v != nil && v.Err != nil {
					return v.Err.Error()
				}
				return ""
			}).Role(ui.RoleAlert).Style(s.BreakAll(true)).Selectable()
		})
		ui.Show(func() bool { v := a.Model().Preview; return v != nil && len(v.Candidates) > 0 }, func() {
			sourceCandidates(ui.Untrack(a.Model).Preview)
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
		ui.PrimaryButton("预览").Key("preview-source").Disabled(func() bool { return input.Get() == "" }).OnClick(submit)
	})
	ui.Show(func() bool { return failure.Get() != "" }, func() { ui.Text(failure).Role(ui.RoleAlert).Style(s.BreakAll(true)) })
}

func sourceCandidates(v *app.SourcePreview) {
	ui.Text(fmt.Sprintf("找到 %d 个原件", len(v.Candidates))).Role(ui.RoleStatus).Style(s.FontWeight(s.Semibold))
	if v.Destination != "" {
		ui.Text("确认后将保留完整仓库，当前只读取临时文件。").Style(muted)
		readable(string(v.Destination))
	}
	for _, c := range v.Candidates {
		ui.Column().Style(card, s.Padding(14), s.Gap(6), s.BreakAll(true)).Children(func() {
			ui.Row().Style(line).Children(func() {
				ui.Text(c.Name).Style(s.FontWeight(s.Semibold), s.Grow(1), s.Basis(0))
				if slices.Contains(v.Preselected, c.ID) {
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
