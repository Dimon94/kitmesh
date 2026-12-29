package transport

import (
	"os"

	"golang.org/x/sys/unix"
)

func observeExit(p *os.Process) {
	var info unix.Siginfo
	for unix.Waitid(unix.P_PID, p.Pid, &info, unix.WEXITED|unix.WNOWAIT, nil) == unix.EINTR {
	}
}
