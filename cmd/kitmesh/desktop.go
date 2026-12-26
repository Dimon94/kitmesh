package main

import (
	_ "embed"
	"log"
	"runtime"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/egoist/mygo"
)

//go:embed tray.png
var templatePNG []byte

func attachDesktop(a *app.App, window *mygo.Window) {
	open := func() { showMain(window) }
	menu := func() *mygo.Menu { return trayMenu(a.Model(), open, mygo.App.Quit) }
	opts := mygo.TrayOptions{Icon: iconPNG, ToolTip: "KitMesh", Menu: menu()}
	if runtime.GOOS == "darwin" {
		opts.Icon, opts.IconIsTemplate = templatePNG, true
	}
	tray, err := mygo.NewTray(opts)
	if err != nil {
		log.Print("系统托盘不可用，关闭主窗口将退出 KitMesh。", err)
		return
	}
	tray.OnMenuWillOpen(func() { tray.SetMenu(menu()) })
	window.OnClose(func(e *mygo.CloseEvent) {
		if !e.Quitting && trayAvailable(tray) {
			e.PreventDefault()
			window.Hide()
		}
	})
	mygo.App.OnWillQuit(func(e *mygo.QuitEvent) {
		tray.Destroy()
		if runtime.GOOS == "windows" && e.SessionEnding {
			mygo.App.Quit()
		}
	})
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
