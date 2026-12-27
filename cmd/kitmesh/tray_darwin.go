package main

import "github.com/egoist/mygo"

func trayAvailable(tray *mygo.Tray) bool { return tray.Visible() }
