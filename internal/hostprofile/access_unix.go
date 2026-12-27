//go:build !windows

package hostprofile

import (
	"os"

	"golang.org/x/sys/unix"
)

func canExecuteFile(path string) bool {
	// LookPath 已核对执行权，但也接受带执行位的特殊文件。
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func canCreateDirectory(dir string) bool {
	return unix.Faccessat(unix.AT_FDCWD, dir, unix.W_OK|unix.X_OK, unix.AT_EACCESS) == nil
}
