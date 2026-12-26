package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/egoist/mygo"
)

func trayAvailable(tray *mygo.Tray) bool {
	if !tray.Visible() {
		return false
	}
	// MyGo 在没有面板时也会导出 StatusNotifierItem。关窗时同时核对宿主与本进程的注册项。
	const watcher = "org.kde.StatusNotifierWatcher"
	output, err := exec.Command("busctl", "--user", "--auto-start=no", "--timeout=1s", "--json=short", "call",
		watcher, "/StatusNotifierWatcher", "org.freedesktop.DBus.Properties", "GetAll", "s", watcher).Output()
	if err != nil {
		return false
	}
	var result struct {
		Data []struct {
			IsStatusNotifierHostRegistered struct{ Data bool }
			RegisteredStatusNotifierItems  struct{ Data []string }
		}
	}
	if json.Unmarshal(output, &result) != nil || len(result.Data) != 1 || !result.Data[0].IsStatusNotifierHostRegistered.Data {
		return false
	}
	prefix := fmt.Sprintf("org.kde.StatusNotifierItem-%d-", os.Getpid())
	for _, item := range result.Data[0].RegisteredStatusNotifierItems.Data {
		if strings.HasPrefix(item, prefix) {
			return true
		}
	}
	return false
}
