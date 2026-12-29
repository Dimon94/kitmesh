//go:build windows

package router

import "golang.org/x/sys/windows"

// alive 打开进程句柄并核对是否仍在运行；Windows 不支持空信号探测。
func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	event, _ := windows.WaitForSingleObject(h, 0)
	return event == uint32(windows.WAIT_TIMEOUT)
}
