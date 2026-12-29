package transport

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestExitEvent(t *testing.T) {
	event := unix.Kevent_t{Flags: unix.EV_ERROR, Fflags: unix.NOTE_EXIT, Data: int64(unix.ENOMEM)}
	if exitEvent(event) {
		t.Error("EV_ADD 返回 ENOMEM 时误判进程已退出")
	}
	event.Data = int64(unix.ESRCH)
	if !exitEvent(event) {
		t.Error("未识别 ESRCH")
	}
	if !exitEvent(unix.Kevent_t{Fflags: unix.NOTE_EXIT}) {
		t.Error("未识别正常退出通知")
	}
}
