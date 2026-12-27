package main

import (
	_ "embed"
	"log"
	"runtime"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed tray.png
var templatePNG []byte

func attachDesktop(a *app.App, window *mygo.Window) *mygo.Tray {
	open := func() { showMain(window) }
	menu := func() *mygo.Menu { return trayMenu(a.Model(), open, mygo.App.Quit) }
	opts := mygo.TrayOptions{Icon: iconPNG, ToolTip: "KitMesh", Menu: menu()}
	if runtime.GOOS == "darwin" {
		opts.Icon, opts.IconIsTemplate = templatePNG, true
	}
	tray, err := mygo.NewTray(opts)
	if err != nil {
		log.Print("系统托盘不可用，关闭主窗口将退出 KitMesh。", err)
		return nil
	}
	refresh := func() { tray.SetMenu(menu()) }
	if runtime.GOOS == "linux" {
		ui.Effect(refresh)
	}
	tray.OnMenuWillOpen(refresh)
	window.OnClose(func(e *mygo.CloseEvent) {
		if !e.Quitting && trayAvailable(tray) {
			e.PreventDefault()
			window.Hide()
		}
	})
	return tray
}

func showMain(window *mygo.Window) {
	if !window.IsVisible() {
		window.Show()
	}
	if window.IsMinimized() {
		window.Restore()
	}
	window.Focus()
}
