package transport

import (
	"os"

	"golang.org/x/sys/unix"
)

func observeExit(p *os.Process) bool {
	q, err := unix.Kqueue()
	if err != nil {
		return false
	}
	defer unix.Close(q)
	change := unix.Kevent_t{Ident: uint64(p.Pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}
	var events [1]unix.Kevent_t
	for {
		n, err := unix.Kevent(q, []unix.Kevent_t{change}, events[:], nil)
		if err != unix.EINTR {
			return err == unix.ESRCH || err == nil && n == 1 && events[0].Fflags&unix.NOTE_EXIT != 0
		}
	}
}
