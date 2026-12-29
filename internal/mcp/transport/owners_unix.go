//go:build !windows && !linux

package transport

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// 只取本用户进程的工作目录设备号和 inode，避免读取命令行或环境变量。
func workOwners(work os.FileInfo) ([]int, error) {
	stat := work.Sys().(*syscall.Stat_t)
	dev, ino := fmt.Sprintf("D%#x", stat.Dev), fmt.Sprintf("i%d", stat.Ino)
	data, err := exec.Command("/usr/sbin/lsof", "-nP", "-a", "-d", "cwd", "-u", strconv.Itoa(os.Getuid()), "-FpDi").Output()
	if err != nil {
		return nil, err
	}
	var owners []int
	var pid int
	var match bool
	for field := range strings.Lines(string(data)) {
		field = strings.TrimSpace(field)
		switch {
		case strings.HasPrefix(field, "p"):
			pid, err = strconv.Atoi(field[1:])
			if err != nil {
				return nil, err
			}
			match = false
		case field == dev:
			match = true
		case field == ino && match:
			owners = append(owners, pid)
		}
	}
	return owners, nil
}
