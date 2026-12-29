//go:build !windows

package transport_test

import "syscall"

// alive 只看进程号是否仍被占用。合成子进程已脱离测试进程，退出后由系统回收。
func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
