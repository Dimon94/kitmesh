package transport

import (
	"os"

	"golang.org/x/sys/windows"
)

func observeExit(p *os.Process) {
	_ = p.WithHandle(func(handle uintptr) { _, _ = windows.WaitForSingleObject(windows.Handle(handle), windows.INFINITE) })
}
