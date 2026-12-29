package transport

import (
	"os"

	"golang.org/x/sys/windows"
)

func observeExit(p *os.Process) bool {
	var status uint32
	err := p.WithHandle(func(handle uintptr) {
		status, _ = windows.WaitForSingleObject(windows.Handle(handle), windows.INFINITE)
	})
	return err == nil && status == windows.WAIT_OBJECT_0
}
