//go:build !windows

package router

import "syscall"

// alive 用空信号核对进程是否仍在运行。
func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
