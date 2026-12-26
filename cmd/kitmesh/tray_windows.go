package main

import (
	"os"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

func trayAvailable(tray *mygo.Tray) bool {
	if !tray.Visible() {
		return false
	}
	// MyGo 的 Visible 不反映 Explorer 拒收，折叠区的图标也可能没有 Bounds。
	// beta.16 用本进程的 MyGoApp 窗口和从 1 起的编号注册图标。NIM_MODIFY 不带标志时不改变内容。
	user := syscall.NewLazyDLL("user32.dll")
	find := user.NewProc("FindWindowExW")
	owner := user.NewProc("GetWindowThreadProcessId")
	class, _ := syscall.UTF16PtrFromString("MyGoApp")
	var hwnd uintptr
	for {
		hwnd, _, _ = find.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return false
		}
		var pid uint32
		owner.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == uint32(os.Getpid()) {
			break
		}
	}
	var icon struct {
		Size               uint32
		Window             uintptr
		ID, Flags, Message uint32
		Icon               uintptr
		Tip                [64]uint16
	}
	icon.Size, icon.Window, icon.ID = uint32(unsafe.Sizeof(icon)), hwnd, 1
	accepted, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW").Call(1, uintptr(unsafe.Pointer(&icon)))
	return accepted != 0
}
