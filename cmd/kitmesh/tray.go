package main

import (
	"fmt"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/egoist/mygo"
)

func trayMenu(m app.SkillReadModel, open, quit func()) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{ID: "status", Label: trayStatus(m), Disabled: true},
		mygo.Separator(),
		{ID: "open-main", Label: "打开 KitMesh", Click: func(*mygo.MenuItem, *mygo.Window) { open() }},
		mygo.Separator(),
		{ID: "quit-app", Label: "退出 KitMesh", Click: func(*mygo.MenuItem, *mygo.Window) { quit() }},
	})
}

func trayStatus(m app.SkillReadModel) string {
	switch {
	case m.Loading:
		return "正在读取个人技能…"
	case m.Blocked != nil:
		return "登记受限，请打开 KitMesh 查看详情"
	case m.Outcome == personal.Failed:
		return "扫描失败，请打开 KitMesh 查看详情"
	}
	status := fmt.Sprintf("个人 · %d 个技能", m.Library.Count)
	if m.Query != "" {
		status = fmt.Sprintf("找到 %d 个技能", m.Library.Count)
	}
	if m.Outcome == personal.Partial {
		status += " · 扫描不完整"
	}
	return status
}
