package main

import (
	_ "embed"
	"log"
	"os"
	"runtime"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed icon.png
var iconPNG []byte

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal("无法定位个人目录。请检查用户环境后重启 KitMesh。", err)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		log.Fatal("无法定位用户配置目录。请检查用户环境后重启 KitMesh。", err)
	}
	mygo.App.SetName("KitMesh")
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	mygo.App.WhenReady(func() {
		loc := personal.Locations{Home: home, ConfigDir: config}
		a, state := startApp(loc)
		var window *mygo.Window
		window = mygo.NewWindow(mygo.WindowOptions{
			Title: "KitMesh", Width: 860, Height: 640, MinWidth: 860, MinHeight: 560,
			TitleBarStyle: mygo.TitleBarHiddenInset,
			Content: ui.View(func() {
				ui.Shortcut(ui.Cmd, ui.KeyW, window.Close)
				mainWindow(a, loc, state)
			}),
		})
		window.OnShow(a.WindowOpened)
		leave := func() {
			state.ctrl.Leave()
			a.WindowClosed()
		}
		window.OnHide(leave)
		window.OnClosed(leave)
		tray := attachDesktop(a, window)
		mygo.App.OnWillQuit(onWillQuit(a, state, tray))
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func startApp(loc personal.Locations) (*app.App, *windowState) {
	a := app.Open(loc)
	state := newWindowState(a)
	state.ctrl.StartRoute(loc)
	state.avatars = newAvatarStore(loc.ConfigDir)
	return a, state
}

func onWillQuit(a *app.App, state *windowState, tray *mygo.Tray) func(*mygo.QuitEvent) {
	return func(e *mygo.QuitEvent) {
		state.ctrl.Shutdown()
		a.TerminateInFlight()
		if tray != nil {
			tray.Destroy()
		}
		// Windows 会话结束时 MyGo 已销毁窗口，仍须通知原生消息循环退出。
		if runtime.GOOS == "windows" && e.SessionEnding {
			mygo.App.Quit()
		}
	}
}
