package main

import (
	"fmt"
	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"slices"
)

func projectGapDetail(gap p.Issue) string {
	gap.RawErr = ""
	return gap.Detail()
}

func projectUsage(u readmodel.ProjectUse) (source, expected, actual string) {
	source = "登记"
	if u.Registered == p.Unselected {
		source = "默认"
	}
	expected = levelNames[u.Expected()]
	actual = levelNames[u.Level]
	if u.Level == p.Unselected {
		actual = "未知"
		if detail := projectGapDetail(u.Gap); detail != "" {
			actual += "（" + detail + "）"
		}
	}
	return source, expected, actual
}

func projectConfigText(u readmodel.ProjectUse, text string) {
	amber := tone(s.Hex("#784600"), s.Hex("#ffc878"))
	ui.Row().Style(line, s.Gap(5)).Children(func() {
		switch {
		case u.Level == p.Unselected:
			ui.Text("?").Style(s.Width(13), s.Height(13), s.Radius(7), s.BorderWidth(1), s.BorderColor(amber), s.FontSize(9), s.TextAlign(s.Center), s.FontWeight(s.Semibold), s.TextColor(amber))
		case u.Level != u.Expected():
			symbol("triangle-alert", 13).Style(s.TextColor(amber))
		}
		ui.Text(text).Style(s.FontSize(11), s.When(u.Level != u.Expected(), s.TextColor(amber))).Selectable()
	})
}

func projectRowConfig(a *app.App, r member) {
	ui.Column().Style(s.Padding(0, 9, 6, 47), s.Gap(3)).Children(func() {
		for _, host := range []p.Host{p.Codex, p.Pi} {
			if len(projectSupport(r.Workspace, host).Levels) == 0 || !slices.Contains(r.Hosts, host) {
				continue
			}
			ui.DynamicOn(func() readmodel.ProjectUse {
				u, _ := a.Model().ProjectUse(r.Workspace, r.Dir, host)
				return u
			}, func(u readmodel.ProjectUse) {
				source, expected, actual := projectUsage(u)
				projectConfigText(u, hostNames([]p.Host{host})+" · "+source+"："+expected+" · 实际："+actual)
			})
		}
	})
}

func renderProjectExposure(a *app.App, c *app.ExposureConfirm) {
	ui.Text("本次影响").Style(s.FontWeight(s.Semibold))
	readable("工作区　" + string(c.Impact.Scope.Workspace))
	ui.Text("只更改本机宿主设置，保留项目文件。").Style(muted)
	if c.MigrationPath != "" {
		readable(fmt.Sprintf("登记将从 v%d 升级到 v3。保留原有用法和停用状态，并在以下位置保留一份原文件。", c.Version))
		readable(c.MigrationPath)
	}
	for _, t := range c.Impact.Targets {
		key := projection.ProjectTarget{SurfaceScope: p.SurfaceScope{Workspace: c.Impact.Scope.Workspace, Host: t.Claim.Host}, Dir: p.CanonicalPath(t.Path)}
		u := c.ProjectUses[key]
		if c.Reading {
			registered, _ := ui.Untrack(a.Model).ProjectUse(key.Workspace, key.Dir, key.Host)
			u.Registered = registered.Registered
		}
		source, expected, actual := projectUsage(u)
		hairline()
		ui.Text(hostNames([]p.Host{key.Host})).Style(s.FontWeight(s.Semibold))
		readable("项目技能　" + t.Path)
		readable(source + "用法：" + expected)
		if c.Reading {
			ui.Row().Style(line).Children(func() {
				ui.Text("正在读取项目配置").Role(ui.RoleStatus).Style(muted, s.FontSize(11))
			})
		} else {
			projectConfigText(u, "实际配置："+actual)
			if u.Malformed() {
				readable("请修复项目配置后重新选择。")
				readable("路径　" + u.Gap.Path)
				readable("原文　" + u.Gap.RawErr)
			}
		}
		readable("目标用法：" + levelNames[t.Claim.Level])
	}
}
