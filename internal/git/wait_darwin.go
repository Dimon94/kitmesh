package git

import "golang.org/x/sys/unix"

func waitForExit(pid int) error {
	kq, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(kq)
	change := unix.Kevent_t{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}
	var events [1]unix.Kevent_t
	for {
		_, err := unix.Kevent(kq, []unix.Kevent_t{change}, events[:], nil)
		if err == unix.EINTR {
			continue
		}
		if err == nil && events[0].Flags&unix.EV_ERROR != 0 {
			err = unix.Errno(events[0].Data)
		}
		// 注册监听前组长已退出。
		if err == unix.ESRCH {
			return nil
		}
		return err
	}
}
