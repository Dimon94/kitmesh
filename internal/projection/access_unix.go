//go:build darwin || linux

package projection

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const searchLinkName = "search"

const noFollow = unix.O_NOFOLLOW | unix.O_NONBLOCK

func searchExecutable(info os.FileInfo, path string) bool {
	return info.Mode().IsRegular() && unix.Access(path, unix.X_OK) == nil
}

func singleLink(_ *os.File, info os.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Nlink == 1
}
