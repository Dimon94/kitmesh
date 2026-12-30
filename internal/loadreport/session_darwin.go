package loadreport

import "golang.org/x/sys/unix"

const sessionOpenFlags = unix.O_NONBLOCK | unix.O_NOFOLLOW
