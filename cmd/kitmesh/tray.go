package main

import (
	"fmt"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/egoist/mygo"
)

func trayMenu(m app.SkillReadModel, open, quit func()) *mygo.Menu {
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: "status", Label: trayStatus(m), Disabled: true},
		mygo.Separator(),
		{ID: "open-main", Label: "打开 KitMesh", Click: func(*mygo.MenuItem, *mygo.Window) { open() }},
		mygo.Separator(),
		{ID: "quit-app", Label: "退出 KitMesh", Click: func(*mygo.MenuItem, *mygo.Window) { quit() }},
	})
	if !m.Loading && m.Blocked == nil && (m.Progress != nil || m.Summary != nil) {
		label := checkMessage(m)
		if p := m.Progress; p != nil && p.Total > 0 {
			label = fmt.Sprintf("正在检查 · 已完成 %d / %d 个目录", p.Completed, p.Total)
		}
		menu.Insert(1, &mygo.MenuItem{ID: "progress", Label: label, Disabled: true})
	}
	return menu
}

func trayStatus(m app.SkillReadModel) string {
	switch {
	case m.Loading:
		return "正在读取技能…"
	case m.Blocked != nil:
		return "登记受限，请打开 KitMesh 查看详情"
	}
	outcome := m.Outcome
	var status string
	switch {
	case m.Query != "":
		status = fmt.Sprintf("找到 %d 个技能", m.Library.Count)
		if m.Outcome != m.Projects.Outcome {
			outcome = personal.Partial
		}
	case m.ActiveScope() == app.Projects:
		outcome = m.Projects.Outcome
		status = fmt.Sprintf("%d 个项目 · %d 个技能", len(m.Library.Groups), m.Library.Count)
	default:
		status = fmt.Sprintf("个人 · %d 个技能", m.Library.Count)
	}
	switch outcome {
	case personal.Failed:
		return "扫描失败，请打开 KitMesh 查看详情"
	case personal.Partial:
		status += " · 扫描不完整"
	}
	return status
}
